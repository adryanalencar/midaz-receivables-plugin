package out

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// externalAliasPrefix marks the external accounts Midaz creates per asset (@external/BRL).
	externalAliasPrefix = "@external/"
	// transactionStatusApproved is the Midaz status of a committed / posted transaction.
	transactionStatusApproved = "APPROVED"
	transactionStatusPending  = "PENDING"
	// statusSettleTimeout bounds how long a repeated commit waits for Midaz to publish the status.
	statusSettleTimeout = 10 * time.Second
	// headerIdempotencyKey is read by Midaz (lib-commons constants.IdempotencyKey) on transaction creation.
	headerIdempotencyKey = "X-Idempotency"
	// headerIdempotencyTTL sets, in seconds, how long Midaz keeps the key in Redis.
	headerIdempotencyTTL = "X-TTL"
	// defaultIdempotencyTTLSeconds is used when MIDAZ_IDEMPOTENCY_TTL_SECONDS is not set (24h).
	defaultIdempotencyTTLSeconds = 86400
)

// MidazClient handles outbound communication with Midaz Onboarding and Transaction APIs.
type MidazClient struct {
	cfg        *bootstrap.Config
	httpClient *http.Client
}

// NewMidazClient constructs a new Midaz API client.
func NewMidazClient(cfg *bootstrap.Config, httpClient *http.Client) *MidazClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	watched := *httpClient
	watched.Transport = availability{next: httpClient.Transport}
	return &MidazClient{
		cfg:        cfg,
		httpClient: &watched,
	}
}

// availability turns the 5xx answers of Midaz into domain.ErrMidazUnavailable.
type availability struct{ next http.RoundTripper }

func (a availability) RoundTrip(req *http.Request) (*http.Response, error) {
	next := a.next
	if next == nil {
		next = http.DefaultTransport
	}
	resp, err := next.RoundTrip(req)
	if err != nil || resp.StatusCode < http.StatusInternalServerError {
		return resp, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return nil, fmt.Errorf("%w (HTTP %d): %s", domain.ErrMidazUnavailable, resp.StatusCode, body)
}

// EnsureAcquirerInternalAccount verifies or provisions the internal liquidity account (e.g. @acquirer_sumup) in Midaz.
func (c *MidazClient) EnsureAcquirerInternalAccount(ctx context.Context, organizationID, ledgerID string, acquirer domain.AcquirerType) (string, error) {
	alias := domain.AcquirerInternalAccountAlias(acquirer)

	exists, err := c.CheckAccountExists(ctx, organizationID, ledgerID, alias)
	if err != nil {
		return "", fmt.Errorf("midaz: failed checking acquirer internal account: %w", err)
	}
	if exists {
		return alias, nil
	}

	name := fmt.Sprintf("%s Acquirer Liquidity Account", acquirer)
	if _, err := c.CreateAccount(ctx, organizationID, ledgerID, alias, name, "deposit", nil, ""); err != nil {
		return "", err
	}

	// Callers use the alias in transactions; CreateAccount returns the account id.
	return alias, nil
}

// CheckAccountExists verifies whether an account alias is registered in Midaz.
func (c *MidazClient) CheckAccountExists(ctx context.Context, organizationID, ledgerID, alias string) (bool, error) {
	status, _, body, err := c.getAccountByAlias(ctx, organizationID, ledgerID, alias)
	if err != nil {
		return false, fmt.Errorf("midaz: check account request failed: %w", err)
	}

	switch status {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}

	return false, fmt.Errorf("midaz: unexpected check account status HTTP %d: %s", status, string(body))
}

// getAccountByAlias looks an account up by alias and returns the HTTP status and, on 200, its id.
//
// GET /accounts?alias= must NOT be used: Midaz v3.4.8 ignores that filter and answers 200 with
// every account. The real lookup is GET /accounts/alias/{alias} (404 when missing). External
// accounts (@external/<ASSET>) are not reachable by alias and have their own route,
// GET /accounts/external/{asset}.
func (c *MidazClient) getAccountByAlias(ctx context.Context, organizationID, ledgerID, alias string) (int, string, []byte, error) {
	path := "/alias/" + url.PathEscape(alias)
	if asset, ok := strings.CutPrefix(alias, externalAliasPrefix); ok {
		path = "/external/" + url.PathEscape(asset)
	}

	status, body, err := c.getAccount(ctx, organizationID, ledgerID, path)
	if err != nil {
		return 0, "", nil, err
	}

	var acc struct {
		ID string `json:"id"`
	}
	if status == http.StatusOK {
		_ = json.Unmarshal(body, &acc)
	}

	return status, acc.ID, body, nil
}

// getAccount reads one account; path is what follows /accounts.
func (c *MidazClient) getAccount(ctx context.Context, organizationID, ledgerID, path string) (int, []byte, error) {
	endpoint := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/accounts%s", c.cfg.MidazOnboardingURL, organizationID, ledgerID, path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, nil, err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// FindAccount retrieves an account by id or by alias. Returns nil when it does not exist.
func (c *MidazClient) FindAccount(ctx context.Context, organizationID, ledgerID, idOrAlias string) (*domain.MidazAccount, error) {
	var status int
	var body []byte
	var err error
	_, parseErr := uuid.Parse(idOrAlias)
	byID := parseErr == nil
	if byID {
		status, body, err = c.getAccount(ctx, organizationID, ledgerID, "/"+url.PathEscape(idOrAlias))
	} else {
		status, _, body, err = c.getAccountByAlias(ctx, organizationID, ledgerID, idOrAlias)
	}
	if err != nil {
		return nil, fmt.Errorf("midaz: find account request failed: %w", err)
	}

	switch status {
	case http.StatusOK:
		var acc domain.MidazAccount
		if err := json.Unmarshal(body, &acc); err != nil {
			return nil, fmt.Errorf("midaz: invalid account response: %w", err)
		}
		if !byID { // Midaz omits the metadata when reading by alias
			if _, err := uuid.Parse(acc.ID); err != nil {
				return nil, fmt.Errorf("midaz: account %s has an invalid id: %w", idOrAlias, err)
			}
			return c.FindAccount(ctx, organizationID, ledgerID, acc.ID)
		}
		return &acc, nil
	case http.StatusNotFound:
		return nil, nil
	}

	return nil, fmt.Errorf("midaz: unexpected find account status HTTP %d: %s", status, string(body))
}

// CreateAccount provisions an account in Midaz, supporting native parentAccountId hierarchy.
func (c *MidazClient) CreateAccount(ctx context.Context, organizationID, ledgerID, alias, name, accountType string, parentAccountID *string, companyID string) (string, error) {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/accounts",
		c.cfg.MidazOnboardingURL, organizationID, ledgerID)

	metadata := map[string]string{"source": "midaz-plugin-receivables"}
	if companyID != "" {
		metadata[domain.MetadataCompanyID] = companyID
	}
	payload := map[string]any{
		"name":      name,
		"assetCode": "BRL",
		"type":      accountType,
		"alias":     alias,
		"metadata":  metadata,
	}
	if parentAccountID != nil && *parentAccountID != "" {
		payload["parentAccountId"] = *parentAccountID
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("midaz: failed to marshal account payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("midaz: failed creating account request: %w", err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("midaz: create account request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusConflict {
		// Alias already taken: return the existing account id (callers use it as parentAccountId).
		status, id, _, err := c.getAccountByAlias(ctx, organizationID, ledgerID, alias)
		if err == nil && status == http.StatusOK && id != "" {
			return id, nil
		}
		return alias, nil
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("midaz: account creation rejected (HTTP %d): %s", resp.StatusCode, string(body))
	}

	var createdAcc struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &createdAcc); err == nil && createdAcc.ID != "" {
		return createdAcc.ID, nil
	}

	return alias, nil
}

// PostTransaction executes a double-entry transaction in Midaz (supports pending: true).
func (c *MidazClient) PostTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MidazTransactionPayload) (string, error) {
	if tx == nil {
		return "", fmt.Errorf("midaz: nil transaction payload")
	}

	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/json",
		c.cfg.MidazTransactionURL, organizationID, ledgerID)

	asset := tx.AssetCode
	if asset == "" {
		asset = "BRL"
	}

	// Prepare distribution legs
	var toLegs []map[string]any
	if tx.FeeAmount.GreaterThan(decimal.Zero) && tx.FeeAccountAlias != "" {
		netAmount := tx.Amount.Sub(tx.FeeAmount)
		toLegs = []map[string]any{
			{
				"accountAlias": tx.DestinationAccountAlias,
				"amount": map[string]any{
					"asset": asset,
					"value": netAmount.StringFixed(2),
				},
				"description": "Net receivable allocation",
			},
			{
				"accountAlias": tx.FeeAccountAlias,
				"amount": map[string]any{
					"asset": asset,
					"value": tx.FeeAmount.StringFixed(2),
				},
				"description": "MDR fee deduction",
			},
		}
	} else {
		toLegs = []map[string]any{
			{
				"accountAlias": tx.DestinationAccountAlias,
				"amount": map[string]any{
					"asset": asset,
					"value": tx.Amount.StringFixed(2),
				},
				"description": "Full transfer amount",
			},
		}
	}

	payload := map[string]any{
		"description": tx.Description,
		"code":        tx.Code,
		"pending":     tx.Pending,
		"send": map[string]any{
			"asset": asset,
			"value": tx.Amount.StringFixed(2),
			"source": map[string]any{
				"from": []map[string]any{
					{
						"accountAlias": tx.SourceAccountAlias,
						"amount": map[string]any{
							"asset": asset,
							"value": tx.Amount.StringFixed(2),
						},
						"description": "Source debit",
					},
				},
			},
			"distribute": map[string]any{
				"to": toLegs,
			},
		},
	}

	setOptionalTransactionFields(payload, tx.ChartOfAccountsGroupName, tx.Metadata)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("midaz: failed to marshal transaction payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("midaz: failed creating transaction request: %w", err)
	}
	c.setHeaders(req)
	c.setIdempotencyHeaders(req, tx.Code)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("midaz: post transaction request failed: %w", err)
	}
	defer resp.Body.Close()

	// Midaz has no uniqueness on "code"; deduplication comes from X-Idempotency. A replay of a
	// transaction already created with this key returns 201 with the original body (and
	// X-Idempotency-Replayed: true), so it flows through the success path below.
	if resp.StatusCode == http.StatusConflict {
		return "", idempotencyConflictError(resp, tx.Code)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("midaz: transaction rejected (HTTP %d): %s", resp.StatusCode, string(body))
	}

	var respData struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&respData)
	if respData.ID != "" {
		return respData.ID, nil
	}

	return tx.Code, nil
}

// CommitTransaction confirms a pending transaction in Midaz, moving funds to available balance.
func (c *MidazClient) CommitTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/%s/commit",
		c.cfg.MidazTransactionURL, organizationID, ledgerID, transactionID)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer([]byte(`{}`)))
	if err != nil {
		return fmt.Errorf("midaz: failed creating commit request: %w", err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("midaz: commit transaction request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return nil
	}

	body, _ := io.ReadAll(resp.Body)

	// Midaz answers 422/0099 to a commit of a transaction that is no longer PENDING, and also
	// while another commit/cancel holds its lock (kept for 300s after success). A retry after a
	// commit that succeeded (e.g. response lost) lands here: it is only a success once the
	// transaction really is APPROVED (a CANCELED one must still be reported).
	if errors.Is(mapMidazStateError(body), domain.ErrMidazTransactionNotPending) {
		status, err := c.settledTransactionStatus(ctx, organizationID, ledgerID, transactionID)
		if err == nil && status == transactionStatusApproved {
			return nil
		}
		if err == nil {
			return fmt.Errorf("%w: transaction %s is %s", domain.ErrMidazTransactionNotPending, transactionID, status)
		}
		return fmt.Errorf("%w: %s", domain.ErrMidazTransactionNotPending, strings.TrimSpace(string(body)))
	}

	return fmt.Errorf("midaz: commit transaction rejected (HTTP %d): %s", resp.StatusCode, string(body))
}

// settledTransactionStatus waits for a transaction to leave PENDING. Midaz writes the new status
// of a commit/cancel asynchronously, so right after one the transaction can still read PENDING.
func (c *MidazClient) settledTransactionStatus(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error) {
	delay := 100 * time.Millisecond
	deadline := time.Now().Add(statusSettleTimeout)
	for {
		status, err := c.transactionStatus(ctx, organizationID, ledgerID, transactionID)
		if err != nil || status != transactionStatusPending || time.Now().After(deadline) {
			return status, err
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(delay):
		}
		if delay < time.Second {
			delay *= 2
		}
	}
}

// transactionStatus reads the status code (PENDING, APPROVED, CANCELED...) of a Midaz transaction.
func (c *MidazClient) transactionStatus(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/%s",
		c.cfg.MidazTransactionURL, organizationID, ledgerID, transactionID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("midaz: get transaction rejected (HTTP %d): %s", resp.StatusCode, string(body))
	}

	var tx struct {
		Status struct {
			Code string `json:"code"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &tx); err != nil {
		return "", fmt.Errorf("midaz: failed parsing transaction: %w", err)
	}

	return tx.Status.Code, nil
}

// setOptionalTransactionFields adds fields Midaz rejects when empty: an empty
// chartOfAccountsGroupName is reported as an unexpected field (0053).
func setOptionalTransactionFields(payload map[string]any, chartOfAccountsGroupName string, metadata map[string]any) {
	if chartOfAccountsGroupName != "" {
		payload["chartOfAccountsGroupName"] = chartOfAccountsGroupName
	}
	if len(metadata) > 0 {
		payload["metadata"] = metadata
	}
}

// CancelTransaction cancels a PENDING transaction in Midaz (POST .../transactions/{id}/cancel).
// Midaz releases the on-hold amount back to the source accounts; nothing reaches the destinations.
func (c *MidazClient) CancelTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/%s/cancel",
		c.cfg.MidazTransactionURL, organizationID, ledgerID, transactionID)

	status, body, err := c.postEmpty(ctx, url)
	if err != nil {
		return fmt.Errorf("midaz: cancel transaction request failed: %w", err)
	}

	if status == http.StatusOK || status == http.StatusCreated {
		return nil
	}

	if mapped := mapMidazStateError(body); mapped != nil {
		return mapped
	}

	return fmt.Errorf("midaz: cancel transaction rejected (HTTP %d): %s", status, string(body))
}

// RevertTransaction reverts an APPROVED transaction in Midaz (POST .../transactions/{id}/revert) and
// returns the ID of the mirrored transaction Midaz creates.
func (c *MidazClient) RevertTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error) {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/%s/revert",
		c.cfg.MidazTransactionURL, organizationID, ledgerID, transactionID)

	status, body, err := c.postEmpty(ctx, url)
	if err != nil {
		return "", fmt.Errorf("midaz: revert transaction request failed: %w", err)
	}

	if status == http.StatusOK || status == http.StatusCreated {
		var respData struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(body, &respData)
		return respData.ID, nil
	}

	if mapped := mapMidazStateError(body); mapped != nil {
		return "", mapped
	}

	return "", fmt.Errorf("midaz: revert transaction rejected (HTTP %d): %s", status, string(body))
}

func (c *MidazClient) postEmpty(ctx context.Context, url string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer([]byte(`{}`)))
	if err != nil {
		return 0, nil, err
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body, nil
}

// mapMidazStateError translates Midaz business error codes about transaction state into domain errors.
func mapMidazStateError(body []byte) error {
	var midazErr struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &midazErr); err != nil {
		return nil
	}

	switch midazErr.Code {
	case "0099":
		return domain.ErrMidazTransactionNotPending
	case "0087", "0088":
		return domain.ErrMidazTransactionAlreadyReverted
	}

	return nil
}

// PostMultiSourceTransaction posts an atomic N:1 transaction transferring from N receivables sources to 1 destination.
func (c *MidazClient) PostMultiSourceTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MultiSourceTransactionPayload) (string, error) {
	if tx == nil {
		return "", fmt.Errorf("midaz: nil multi-source transaction payload")
	}

	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/json",
		c.cfg.MidazTransactionURL, organizationID, ledgerID)

	asset := tx.AssetCode
	if asset == "" {
		asset = "BRL"
	}

	fromLegs := make([]map[string]any, len(tx.Sources))
	for i, src := range tx.Sources {
		fromLegs[i] = map[string]any{
			"accountAlias": src.AccountAlias,
			"amount": map[string]any{
				"asset": asset,
				"value": src.Amount.StringFixed(2),
			},
			"description": src.Description,
		}
		if len(src.Metadata) > 0 {
			fromLegs[i]["metadata"] = src.Metadata
		}
	}

	toLegs := make([]map[string]any, 0, 1+len(tx.Deductions))
	primaryAmount := tx.TotalAmount
	for _, ded := range tx.Deductions {
		primaryAmount = primaryAmount.Sub(ded.Amount)
	}

	toLegs = append(toLegs, map[string]any{
		"accountAlias": tx.DestinationAccountAlias,
		"amount": map[string]any{
			"asset": asset,
			"value": primaryAmount.StringFixed(2),
		},
		"description": tx.Description,
	})

	for _, ded := range tx.Deductions {
		leg := map[string]any{
			"accountAlias": ded.AccountAlias,
			"amount": map[string]any{
				"asset": asset,
				"value": ded.Amount.StringFixed(2),
			},
			"description": ded.Description,
		}
		if len(ded.Metadata) > 0 {
			leg["metadata"] = ded.Metadata
		}
		toLegs = append(toLegs, leg)
	}

	payload := map[string]any{
		"description": tx.Description,
		"code":        tx.Code,
		"send": map[string]any{
			"asset": asset,
			"value": tx.TotalAmount.StringFixed(2),
			"source": map[string]any{
				"from": fromLegs,
			},
			"distribute": map[string]any{
				"to": toLegs,
			},
		},
	}

	setOptionalTransactionFields(payload, tx.ChartOfAccountsGroupName, tx.Metadata)

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("midaz: failed marshaling multi-source transaction: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("midaz: failed creating multi-source transaction request: %w", err)
	}
	c.setHeaders(req)
	c.setIdempotencyHeaders(req, tx.Code)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("midaz: multi-source transaction request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusConflict {
		return "", idempotencyConflictError(resp, tx.Code)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("midaz: multi-source transaction rejected (HTTP %d): %s", resp.StatusCode, string(body))
	}

	var respData struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&respData)
	if respData.ID != "" {
		return respData.ID, nil
	}

	return tx.Code, nil
}

// setIdempotencyHeaders sends a deterministic X-Idempotency key derived from the transaction code.
func (c *MidazClient) setIdempotencyHeaders(req *http.Request, code string) {
	key := domain.MidazIdempotencyKey(code)
	if key == "" {
		// Without X-Idempotency Midaz deduplicates identical bodies by hash, so two distinct
		// movements with the same content would collapse into one. No code means no retry
		// identity, so use a unique key.
		key = "rec:auto:" + uuid.NewString()
	}
	ttl := c.cfg.MidazIdempotencyTTLSeconds
	if ttl <= 0 {
		ttl = defaultIdempotencyTTLSeconds
	}
	req.Header.Set(headerIdempotencyKey, key)
	req.Header.Set(headerIdempotencyTTL, strconv.Itoa(ttl))
}

func idempotencyConflictError(resp *http.Response, code string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("%w: key %s: %s", domain.ErrMidazIdempotencyKeyInUse, domain.MidazIdempotencyKey(code), strings.TrimSpace(string(body)))
}

func (c *MidazClient) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.MidazAuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.MidazAuthToken)
	}
}
