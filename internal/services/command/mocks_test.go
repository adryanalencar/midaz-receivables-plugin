package command

import (
	"context"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/mock"
)

type MockRepository struct {
	mock.Mock
}

func (m *MockRepository) CreateReceivablesAccount(ctx context.Context, account *domain.ReceivablesAccount) error {
	args := m.Called(ctx, account)
	return args.Error(0)
}

func (m *MockRepository) FindReceivablesAccountByID(ctx context.Context, id string) (*domain.ReceivablesAccount, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.ReceivablesAccount), args.Error(1)
}

func (m *MockRepository) FindReceivablesAccountByAlias(ctx context.Context, alias string) (*domain.ReceivablesAccount, error) {
	args := m.Called(ctx, alias)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.ReceivablesAccount), args.Error(1)
}

func (m *MockRepository) ListReceivablesAccounts(ctx context.Context, companyID string) ([]domain.ReceivablesAccount, error) {
	args := m.Called(ctx, companyID)
	return args.Get(0).([]domain.ReceivablesAccount), args.Error(1)
}

func (m *MockRepository) CreateAcquirerConnection(ctx context.Context, conn *domain.AcquirerConnection) error {
	args := m.Called(ctx, conn)
	return args.Error(0)
}

func (m *MockRepository) FindAcquirerConnectionByID(ctx context.Context, id string) (*domain.AcquirerConnection, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.AcquirerConnection), args.Error(1)
}

func (m *MockRepository) ListConnectionsByAccountID(ctx context.Context, accountID string) ([]domain.AcquirerConnection, error) {
	args := m.Called(ctx, accountID)
	return args.Get(0).([]domain.AcquirerConnection), args.Error(1)
}

func (m *MockRepository) ListActiveConnectionsForSync(ctx context.Context) ([]domain.AcquirerConnection, error) {
	args := m.Called(ctx)
	return args.Get(0).([]domain.AcquirerConnection), args.Error(1)
}

func (m *MockRepository) UpdateConnectionSyncState(ctx context.Context, id string, syncStatus string, syncError *string, lastSyncAt time.Time) error {
	args := m.Called(ctx, id, syncStatus, syncError, lastSyncAt)
	return args.Error(0)
}

func (m *MockRepository) UpdateConnectionStatus(ctx context.Context, id string, status domain.ConnectionStatus) error {
	args := m.Called(ctx, id, status)
	return args.Error(0)
}

func (m *MockRepository) ListConnectionOverviews(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	args := m.Called(ctx, companyID)
	return args.Get(0).([]domain.ConnectionOverview), args.Error(1)
}

func (m *MockRepository) UpdateConnectionCredentials(ctx context.Context, id, credentialsEncrypted string, status domain.ConnectionStatus) error {
	args := m.Called(ctx, id, credentialsEncrypted, status)
	return args.Error(0)
}

func (m *MockRepository) ReplaceReversalRule(ctx context.Context, id string, rule domain.ReversalRule) error {
	return m.Called(ctx, id, rule).Error(0)
}

func (m *MockRepository) MarkDebitTaken(ctx context.Context, installmentID, reconciliationID string, day time.Time) error {
	return m.Called(ctx, installmentID, reconciliationID, day).Error(0)
}

func (m *MockRepository) ReplaceAgreedRates(ctx context.Context, id string, rates []domain.AgreedRate) error {
	return m.Called(ctx, id, rates).Error(0)
}
func (m *MockRepository) SaveSaleWithInstallments(ctx context.Context, sale *domain.Sale) error {
	args := m.Called(ctx, sale)
	return args.Error(0)
}

func (m *MockRepository) FindSaleByNSU(ctx context.Context, connectionID, nsu string) (*domain.Sale, error) {
	args := m.Called(ctx, connectionID, nsu)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.Sale), args.Error(1)
}

func (m *MockRepository) FindInstallmentByReceivableCode(ctx context.Context, connectionID string, acquirer domain.AcquirerType, nsu string, installmentNumber int) (*domain.Installment, error) {
	args := m.Called(ctx, connectionID, acquirer, nsu, installmentNumber)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.Installment), args.Error(1)
}

func (m *MockRepository) UpdateInstallmentFundingTxID(ctx context.Context, installmentID, txID string) error {
	args := m.Called(ctx, installmentID, txID)
	return args.Error(0)
}

func (m *MockRepository) UpdateInstallmentReceivableTxID(ctx context.Context, installmentID, txID string) error {
	args := m.Called(ctx, installmentID, txID)
	return args.Error(0)
}

func (m *MockRepository) MarkInstallmentReconciled(ctx context.Context, installmentID, midazSettlementTxID, reconciliationID string, settlementDate time.Time) error {
	args := m.Called(ctx, installmentID, midazSettlementTxID, reconciliationID, settlementDate)
	return args.Error(0)
}

func (m *MockRepository) GetReceivablesCalendar(ctx context.Context, filter domain.CalendarFilter) ([]domain.Installment, error) {
	args := m.Called(ctx, filter)
	return args.Get(0).([]domain.Installment), args.Error(1)
}

type MockMidazClient struct {
	mock.Mock
}

func (m *MockMidazClient) EnsureAcquirerInternalAccount(ctx context.Context, organizationID, ledgerID string, acquirer domain.AcquirerType) (string, error) {
	args := m.Called(ctx, organizationID, ledgerID, acquirer)
	return args.String(0), args.Error(1)
}

func (m *MockMidazClient) CreateAccount(ctx context.Context, organizationID, ledgerID, alias, name, accountType string, parentAccountID *string, companyID string) (string, error) {
	args := m.Called(ctx, organizationID, ledgerID, alias, name, accountType, parentAccountID, companyID)
	return args.String(0), args.Error(1)
}

func (m *MockMidazClient) FindAccount(ctx context.Context, organizationID, ledgerID, idOrAlias string) (*domain.MidazAccount, error) {
	args := m.Called(ctx, organizationID, ledgerID, idOrAlias)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.MidazAccount), args.Error(1)
}

func (m *MockMidazClient) CheckAccountExists(ctx context.Context, organizationID, ledgerID, alias string) (bool, error) {
	args := m.Called(ctx, organizationID, ledgerID, alias)
	return args.Bool(0), args.Error(1)
}

func (m *MockMidazClient) PostTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MidazTransactionPayload) (string, error) {
	args := m.Called(ctx, organizationID, ledgerID, tx)
	return args.String(0), args.Error(1)
}

func (m *MockMidazClient) CommitTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	args := m.Called(ctx, organizationID, ledgerID, transactionID)
	return args.Error(0)
}

func (m *MockMidazClient) PostMultiSourceTransaction(ctx context.Context, organizationID, ledgerID string, tx *domain.MultiSourceTransactionPayload) (string, error) {
	args := m.Called(ctx, organizationID, ledgerID, tx)
	return args.String(0), args.Error(1)
}

func (m *MockRepository) ListInstallmentsBySale(ctx context.Context, connectionID, nsu string) ([]domain.Installment, error) {
	args := m.Called(ctx, connectionID, nsu)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.Installment), args.Error(1)
}

func (m *MockRepository) MarkInstallmentReversed(ctx context.Context, installmentID string, reversal domain.InstallmentReversal) error {
	args := m.Called(ctx, installmentID, reversal)
	return args.Error(0)
}

func (m *MockMidazClient) CancelTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) error {
	args := m.Called(ctx, organizationID, ledgerID, transactionID)
	return args.Error(0)
}

func (m *MockMidazClient) RevertTransaction(ctx context.Context, organizationID, ledgerID, transactionID string) (string, error) {
	args := m.Called(ctx, organizationID, ledgerID, transactionID)
	return args.String(0), args.Error(1)
}
