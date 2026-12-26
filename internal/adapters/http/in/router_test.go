package in

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type MockRepo struct {
	mock.Mock
}

func (m *MockRepo) CreateReceivablesAccount(ctx context.Context, account *domain.ReceivablesAccount) error {
	return nil
}
func (m *MockRepo) FindReceivablesAccountByID(ctx context.Context, id string) (*domain.ReceivablesAccount, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.ReceivablesAccount), args.Error(1)
}
func (m *MockRepo) FindReceivablesAccountByAlias(ctx context.Context, alias string) (*domain.ReceivablesAccount, error) {
	return nil, nil
}
func (m *MockRepo) ListReceivablesAccounts(ctx context.Context, companyID string) ([]domain.ReceivablesAccount, error) {
	args := m.Called(ctx, companyID)
	return args.Get(0).([]domain.ReceivablesAccount), args.Error(1)
}
func (m *MockRepo) CreateAcquirerConnection(ctx context.Context, conn *domain.AcquirerConnection) error {
	return nil
}
func (m *MockRepo) FindAcquirerConnectionByID(ctx context.Context, id string) (*domain.AcquirerConnection, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.AcquirerConnection), args.Error(1)
}
func (m *MockRepo) ListConnectionsByAccountID(ctx context.Context, accountID string) ([]domain.AcquirerConnection, error) {
	args := m.Called(ctx, accountID)
	return args.Get(0).([]domain.AcquirerConnection), args.Error(1)
}
func (m *MockRepo) ListActiveConnectionsForSync(ctx context.Context) ([]domain.AcquirerConnection, error) {
	return nil, nil
}
func (m *MockRepo) UpdateConnectionSyncState(ctx context.Context, id string, syncStatus string, syncError *string, lastSyncAt time.Time) error {
	return nil
}
func (m *MockRepo) UpdateConnectionStatus(ctx context.Context, id string, status domain.ConnectionStatus) error {
	return nil
}
func (m *MockRepo) ListConnectionOverviews(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	args := m.Called(ctx, companyID)
	return args.Get(0).([]domain.ConnectionOverview), args.Error(1)
}
func (m *MockRepo) UpdateConnectionCredentials(ctx context.Context, id, credentialsEncrypted string, status domain.ConnectionStatus) error {
	return nil
}
func (m *MockRepo) ReplaceReversalRule(ctx context.Context, id string, rule domain.ReversalRule) error {
	return m.Called(ctx, id, rule).Error(0)
}

func (m *MockRepo) MarkDebitTaken(ctx context.Context, installmentID, reconciliationID string, day time.Time) error {
	return m.Called(ctx, installmentID, reconciliationID, day).Error(0)
}

func (m *MockRepo) ReplaceAgreedRates(ctx context.Context, id string, rates []domain.AgreedRate) error {
	return m.Called(ctx, id, rates).Error(0)
}
func (m *MockRepo) SaveSaleWithInstallments(ctx context.Context, sale *domain.Sale) error {
	return nil
}
func (m *MockRepo) FindSaleByNSU(ctx context.Context, connectionID, nsu string) (*domain.Sale, error) {
	return nil, nil
}
func (m *MockRepo) FindInstallmentByReceivableCode(ctx context.Context, connectionID string, acquirer domain.AcquirerType, nsu string, installmentNumber int) (*domain.Installment, error) {
	return nil, nil
}
func (m *MockRepo) UpdateInstallmentFundingTxID(ctx context.Context, installmentID, txID string) error {
	return nil
}
func (m *MockRepo) UpdateInstallmentReceivableTxID(ctx context.Context, installmentID, txID string) error {
	return nil
}
func (m *MockRepo) MarkInstallmentReconciled(ctx context.Context, installmentID, midazSettlementTxID, reconciliationID string, settlementDate time.Time) error {
	return nil
}
func (m *MockRepo) GetReceivablesCalendar(ctx context.Context, filter domain.CalendarFilter) ([]domain.Installment, error) {
	args := m.Called(ctx, filter)
	return args.Get(0).([]domain.Installment), args.Error(1)
}

type MockMidazClient struct {
	mock.Mock
}

func (m *MockMidazClient) EnsureAcquirerInternalAccount(ctx context.Context, organizationID, ledgerID string, acquirer domain.AcquirerType) (string, error) {
	return "", nil
}
func (m *MockMidazClient) CreateAccount(ctx context.Context, organizationID, ledgerID, alias, name, accountType string, parentAccountID *string, companyID string) (string, error) {
	return "", nil
}
func (m *MockMidazClient) FindAccount(ctx context.Context, organizationID, ledgerID, idOrAlias string) (*domain.MidazAccount, error) {
	return nil, nil
}
func (m *MockMidazClient) CheckAccountExists(ctx context.Context, organizationID, ledgerID, alias string) (bool, error) {
	return false, nil
}
func (m *MockMidazClient) PostTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MidazTransactionPayload) (string, error) {
	return "", nil
}
func (m *MockMidazClient) CommitTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	return nil
}
func (m *MockMidazClient) PostMultiSourceTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MultiSourceTransactionPayload) (string, error) {
	return "", nil
}

func TestRouter_HealthAndManifest(t *testing.T) {
	cfg := &bootstrap.Config{
		PluginHost: "http://localhost:8082",
	}

	manifestHandler := NewManifestHandler(cfg)
	repo := new(MockRepo)
	accountHandler := NewAccountHandler(cfg, repo, nil, nil, nil)
	connectionHandler := NewConnectionHandler(cfg, repo, nil, nil, nil, nil)

	app := NewRouter(manifestHandler, accountHandler, connectionHandler, nil, nil, "s3cret", testGatewayToken)

	t.Run("GET /health", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("GET /ready", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ready", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("GET /api/manifest", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/manifest", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var manifest map[string]any
		err = json.NewDecoder(resp.Body).Decode(&manifest)
		require.NoError(t, err)
		assert.Equal(t, "midaz-plugin-receivables", manifest["name"])
		assert.Equal(t, "reconciliation", manifest["category"])
	})
}

func TestRouter_AccountEndpoints(t *testing.T) {
	cfg := &bootstrap.Config{
		MidazOrganizationID: "org_1",
		MidazLedgerID:       "led_1",
	}

	repo := new(MockRepo)
	midazClient := new(MockMidazClient)
	manifestHandler := NewManifestHandler(cfg)
	accountHandler := NewAccountHandler(cfg, repo, nil, nil, midazClient)
	connectionHandler := NewConnectionHandler(cfg, repo, nil, nil, nil, nil)

	app := NewRouter(manifestHandler, accountHandler, connectionHandler, nil, nil, "s3cret", testGatewayToken)

	t.Run("GET /v1/external-accounts is not exposed (Midaz owns @external/BRL)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/external-accounts", nil)
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("GET /v1/accounts/receivables - List", func(t *testing.T) {
		repo.On("ListReceivablesAccounts", mock.Anything, "").
			Return([]domain.ReceivablesAccount{
				{ID: "acc_1", AccountAlias: "@m1/receivables", Name: "Merchant 1"},
			}, nil)

		req := httptest.NewRequest(http.MethodGet, "/v1/accounts/receivables", nil)
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	const accountID = "5f0c2c1e-7b0d-4b7c-9a3e-2d1f0a9b8c7d"

	t.Run("GET /v1/accounts/receivables/:id - Found", func(t *testing.T) {
		repo.On("FindReceivablesAccountByID", mock.Anything, accountID).
			Return(&domain.ReceivablesAccount{ID: accountID, AccountAlias: "@m1/receivables"}, nil)

		req := httptest.NewRequest(http.MethodGet, "/v1/accounts/receivables/"+accountID, nil)
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("GET /v1/accounts/receivables/:id - Not Found", func(t *testing.T) {
		repo.On("FindReceivablesAccountByID", mock.Anything, "missing").
			Return(nil, nil)

		req := httptest.NewRequest(http.MethodGet, "/v1/accounts/receivables/missing", nil)
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

func TestRouter_InternalSettlementEndpoint(t *testing.T) {
	cfg := &bootstrap.Config{
		MidazOrganizationID: "org_1",
		MidazLedgerID:       "led_1",
	}

	repo := new(MockRepo)
	manifestHandler := NewManifestHandler(cfg)
	accountHandler := NewAccountHandler(cfg, repo, nil, nil, nil)
	connectionHandler := NewConnectionHandler(cfg, repo, nil, nil, nil, nil)
	settlementHandler := NewSettlementHandler(cfg, repo, nil)

	body, _ := json.Marshal(map[string]any{
		"bankTransactionId": "OFP-TX-1",
		"reconciliationId":  "rec_1",
		"items":             []map[string]any{{"receivableCode": "REC-SUMUP-NSU1-1"}},
	})

	t.Run("closed when no token is configured", func(t *testing.T) {
		app := NewRouter(manifestHandler, accountHandler, connectionHandler, settlementHandler, nil, "", "")
		req := httptest.NewRequest(http.MethodPost, "/v1/internal/settlements", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})

	t.Run("rejects wrong token", func(t *testing.T) {
		app := NewRouter(manifestHandler, accountHandler, connectionHandler, settlementHandler, nil, "s3cret", testGatewayToken)
		req := httptest.NewRequest(http.MethodPost, "/v1/internal/settlements", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer wrong")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})

	t.Run("accepts valid token", func(t *testing.T) {
		app := NewRouter(manifestHandler, accountHandler, connectionHandler, settlementHandler, nil, "s3cret", testGatewayToken)
		req := httptest.NewRequest(http.MethodPost, "/v1/internal/settlements", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		// No settlement service wired in this test: the request passes auth and reaches the handler.
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})

	t.Run("webhook route for the reconciliation engine no longer exists", func(t *testing.T) {
		app := NewRouter(manifestHandler, accountHandler, connectionHandler, settlementHandler, nil, "s3cret", testGatewayToken)
		req := httptest.NewRequest(http.MethodPost, "/v1/webhooks/matcher", bytes.NewBuffer([]byte("{}")))
		req.Header.Set("Authorization", "Bearer s3cret")
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

func (m *MockRepo) ListInstallmentsBySale(ctx context.Context, connectionID, nsu string) ([]domain.Installment, error) {
	return nil, nil
}
func (m *MockRepo) MarkInstallmentReversed(ctx context.Context, installmentID string, reversal domain.InstallmentReversal) error {
	return nil
}
func (m *MockMidazClient) CancelTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	return nil
}
func (m *MockMidazClient) RevertTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error) {
	return "", nil
}
