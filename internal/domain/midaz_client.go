package domain

import (
	"context"
	"errors"

	"github.com/shopspring/decimal"
)

// ErrMidazIdempotencyKeyInUse is returned when Midaz answers 409 (error 0084) to a transaction
// creation. In Midaz v3 this means the X-Idempotency key is locked without a stored transaction:
// the first request is still in flight, or it failed before being persisted and the key is only
// released when its TTL expires. It is NOT proof the transaction exists.
var ErrMidazIdempotencyKeyInUse = errors.New("midaz: idempotency key already in use (request in flight or previous attempt failed)")

// MidazIdempotencyKey returns the deterministic X-Idempotency key sent with a transaction code.
// Codes are deterministic per acquirer/NSU/installment (FUND-, REC-, SETTLE-), so reprocessing
// the same sale always reuses the same key.
func MidazIdempotencyKey(code string) string {
	if code == "" {
		return ""
	}
	return "rec:" + code
}

// MidazTransactionPayload encapsulates the fields needed to post double-entry transactions to Midaz.
type MidazTransactionPayload struct {
	ChartOfAccountsGroupName string          `json:"chartOfAccountsGroupName"`
	Description              string          `json:"description"`
	Code                     string          `json:"code"`
	Amount                   decimal.Decimal `json:"amount"`
	AssetCode                string          `json:"assetCode"`
	SourceAccountAlias       string          `json:"sourceAccountAlias"`
	DestinationAccountAlias  string          `json:"destinationAccountAlias"`
	FeeAmount                decimal.Decimal `json:"feeAmount,omitempty"`
	FeeAccountAlias          string          `json:"feeAccountAlias,omitempty"`
	Pending                  bool            `json:"pending"`
	Metadata                 map[string]any  `json:"metadata"`
}

// TransactionSourceLeg represents an individual origin leg in an N:M multi-source transaction.
type TransactionSourceLeg struct {
	AccountAlias string          `json:"accountAlias"`
	Amount       decimal.Decimal `json:"amount"`
	Description  string          `json:"description"`
	Metadata     map[string]any  `json:"metadata,omitempty"`
}

// TransactionDestinationLeg represents an individual distribution leg (e.g. bank credit or fee deduction).
type TransactionDestinationLeg struct {
	AccountAlias string          `json:"accountAlias"`
	Amount       decimal.Decimal `json:"amount"`
	Description  string          `json:"description"`
	Metadata     map[string]any  `json:"metadata,omitempty"`
}

// MultiSourceTransactionPayload encapsulates an N:M transfer from multiple receivables sources to destinations (bank + fee subaccounts).
type MultiSourceTransactionPayload struct {
	ChartOfAccountsGroupName string                      `json:"chartOfAccountsGroupName"`
	Description              string                      `json:"description"`
	Code                     string                      `json:"code"`
	TotalAmount              decimal.Decimal             `json:"totalAmount"`
	AssetCode                string                      `json:"assetCode"`
	Sources                  []TransactionSourceLeg      `json:"sources"`
	DestinationAccountAlias  string                      `json:"destinationAccountAlias"`
	Deductions               []TransactionDestinationLeg `json:"deductions,omitempty"`
	Metadata                 map[string]any              `json:"metadata"`
}

// ExternalAccount represents an external clearing account in Midaz.
type ExternalAccount struct {
	ID        string `json:"id"`
	Alias     string `json:"alias"`
	Name      string `json:"name"`
	AssetCode string `json:"assetCode"`
	Type      string `json:"type"`
}

// IMidazLedgerClient defines the outbound port to Midaz Onboarding and Transaction APIs.
type IMidazLedgerClient interface {
	// ListExternalAccounts retrieves all accounts with type="external" from Midaz.
	ListExternalAccounts(ctx context.Context, organizationID, ledgerID string) ([]ExternalAccount, error)
	// EnsureClearingAccount verifies or creates the universal @external/BRL:universal account.
	EnsureClearingAccount(ctx context.Context, organizationID, ledgerID string, acquirer AcquirerType) (string, error)

	// EnsureAcquirerInternalAccount verifies or creates the internal liquidity account for an acquirer (e.g. @acquirer/sumup).
	EnsureAcquirerInternalAccount(ctx context.Context, organizationID, ledgerID string, acquirer AcquirerType) (string, error)

	// CreateAccount provisions an internal account in Midaz, supporting native parentAccountId hierarchy.
	CreateAccount(ctx context.Context, organizationID, ledgerID, alias, name, accountType string, parentAccountID *string) (string, error)

	// CheckAccountExists verifies whether an account alias exists in Midaz.
	CheckAccountExists(ctx context.Context, organizationID, ledgerID, alias string) (bool, error)

	// PostTransaction executes a double-entry transaction in Midaz (can be pending or committed).
	PostTransaction(ctx context.Context, organizationID, ledgerID string, tx *MidazTransactionPayload) (string, error)

	// CommitTransaction transitions a pending transaction to committed, realizing the credit in the account.
	CommitTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error

	// CancelTransaction cancels a PENDING transaction (POST .../transactions/{id}/cancel), releasing the
	// on-hold amount back to its source. Returns ErrMidazTransactionNotPending when it is not pending.
	CancelTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error

	// RevertTransaction reverts an APPROVED transaction (POST .../transactions/{id}/revert), creating the
	// mirrored transaction and returning its ID. Returns ErrMidazTransactionAlreadyReverted when a revert
	// already exists and ErrMidazTransactionNotPending when the transaction is not APPROVED.
	RevertTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error)

	// PostMultiSourceTransaction executes an atomic N:M transaction transferring from N receivables sources to destinations.
	PostMultiSourceTransaction(ctx context.Context, organizationID, ledgerID string, tx *MultiSourceTransactionPayload) (string, error)
}
