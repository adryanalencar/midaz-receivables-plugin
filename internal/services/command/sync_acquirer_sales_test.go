package command

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// fakeProvider records the windows it was asked for and returns sales per call.
type fakeProvider struct {
	acquirer domain.AcquirerType
	calls    []domain.SalesFilter
	sales    func(call int, f domain.SalesFilter) ([]domain.Sale, error)
}

func (p *fakeProvider) Type() domain.AcquirerType { return p.acquirer }
func (p *fakeProvider) ValidateCredentials(context.Context, *domain.ConnectionCredentials) error {
	return nil
}
func (p *fakeProvider) FetchSales(_ context.Context, _ *domain.ConnectionCredentials, f domain.SalesFilter) ([]domain.Sale, error) {
	p.calls = append(p.calls, f)
	if p.sales == nil {
		return nil, nil
	}
	return p.sales(len(p.calls)-1, f)
}
func (p *fakeProvider) FetchPayoutSchedule(context.Context, *domain.ConnectionCredentials, domain.PayoutFilter) ([]domain.PayoutSchedule, error) {
	return nil, nil
}
func (p *fakeProvider) ParseWebhook(context.Context, *domain.ConnectionCredentials, map[string]string, []byte) (*domain.WebhookEvent, error) {
	return nil, nil
}

type fakeIngestor struct {
	ingested []string
	failNSU  map[string]error
}

func (f *fakeIngestor) Execute(_ context.Context, input IngestAcquirerSaleInput) error {
	if err := f.failNSU[input.Sale.NSU]; err != nil {
		return err
	}
	f.ingested = append(f.ingested, input.Sale.NSU)
	return nil
}

func testEncryptor(t *testing.T) crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewGCMEncryptor("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	return enc
}

func encryptedCreds(t *testing.T, enc crypto.Encryptor, creds domain.ConnectionCredentials) string {
	t.Helper()
	raw, err := json.Marshal(creds)
	require.NoError(t, err)
	ct, err := enc.Encrypt(raw)
	require.NoError(t, err)
	return ct
}

func syncTestConfig() *bootstrap.Config {
	return &bootstrap.Config{
		MidazOrganizationID:          "org",
		MidazLedgerID:                "ledger",
		SalesSyncInitialBackfillDays: 3,
		SalesSyncOverlapHours:        24,
		SalesSyncWindowHours:         24,
		SalesSyncPageSize:            50,
	}
}

func oneInstallmentSale(nsu string) domain.Sale {
	return domain.Sale{
		Acquirer:          domain.AcquirerSumUp,
		NSU:               nsu,
		GrossAmount:       decimal.NewFromInt(100),
		InstallmentsCount: 1,
		Installments:      []domain.Installment{{InstallmentNumber: 1, GrossAmount: decimal.NewFromInt(100)}},
	}
}

func TestSyncAcquirerSales_FirstRunBackfillsInDailySlices(t *testing.T) {
	enc := testEncryptor(t)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", ReceivablesAccountID: "acc-1", AcquirerType: domain.AcquirerSumUp,
		Status: domain.ConnectionStatusActive, AutoSyncEnabled: true,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{APIKey: "k"}),
		AgreedRates:          testRates,
	}

	provider := &fakeProvider{acquirer: domain.AcquirerSumUp, sales: func(call int, _ domain.SalesFilter) ([]domain.Sale, error) {
		if call == 1 {
			return []domain.Sale{oneInstallmentSale("NEW-1"), oneInstallmentSale("OLD-1")}, nil
		}
		return nil, nil
	}}
	factory := providers.NewFactory()
	factory.Register(provider)

	posted := "tx-old"
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "NEW-1", 1).Return(nil, domain.ErrInstallmentNotFound)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "OLD-1", 1).
		Return(&domain.Installment{MidazReceivableTxID: &posted}, nil)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	ingestor := &fakeIngestor{}
	h := NewSyncAcquirerSalesHandler(repo, factory, enc, ingestor, syncTestConfig()).WithClock(func() time.Time { return now })

	result, err := h.Execute(context.Background(), "conn-1")
	require.NoError(t, err)

	require.Len(t, provider.calls, 3, "3 days of backfill in 24h slices")
	assert.Equal(t, now.Add(-72*time.Hour), provider.calls[0].StartDate)
	assert.Equal(t, now.Add(-48*time.Hour), provider.calls[0].EndDate)
	assert.Equal(t, now, provider.calls[2].EndDate)
	assert.Equal(t, 50, provider.calls[0].Limit)

	assert.Equal(t, []string{"NEW-1"}, ingestor.ingested)
	assert.Equal(t, SyncStatusSuccess, result.Status)
	assert.Equal(t, 2, result.Fetched)
	assert.Equal(t, 1, result.Ingested)
	assert.Equal(t, 1, result.Skipped)

	repo.AssertCalled(t, "UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusSuccess, (*string)(nil), now)
}

func TestSyncAcquirerSales_IncrementalWindowStartsAtWatermarkMinusOverlap(t *testing.T) {
	enc := testEncryptor(t)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	watermark := now.Add(-2 * time.Hour)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive,
		LastSyncAt:           &watermark,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{APIKey: "k"}),
		AgreedRates:          testRates,
	}
	provider := &fakeProvider{acquirer: domain.AcquirerSumUp}
	factory := providers.NewFactory()
	factory.Register(provider)

	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	h := NewSyncAcquirerSalesHandler(repo, factory, enc, &fakeIngestor{}, syncTestConfig()).WithClock(func() time.Time { return now })
	_, err := h.Execute(context.Background(), "conn-1")
	require.NoError(t, err)

	require.Len(t, provider.calls, 2)
	assert.Equal(t, watermark.Add(-24*time.Hour), provider.calls[0].StartDate)
	assert.Equal(t, now, provider.calls[1].EndDate)
}

func TestSyncAcquirerSales_IngestFailureKeepsWatermarkBeforeFailedSlice(t *testing.T) {
	enc := testEncryptor(t)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{APIKey: "k"}),
		AgreedRates:          testRates,
	}
	provider := &fakeProvider{acquirer: domain.AcquirerSumUp, sales: func(call int, _ domain.SalesFilter) ([]domain.Sale, error) {
		if call == 1 {
			return []domain.Sale{oneInstallmentSale("BAD-1")}, nil
		}
		return nil, nil
	}}
	factory := providers.NewFactory()
	factory.Register(provider)

	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "BAD-1", 1).Return(nil, domain.ErrInstallmentNotFound)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	ingestor := &fakeIngestor{failNSU: map[string]error{"BAD-1": errors.New("midaz down")}}
	h := NewSyncAcquirerSalesHandler(repo, factory, enc, ingestor, syncTestConfig()).WithClock(func() time.Time { return now })

	result, err := h.Execute(context.Background(), "conn-1")
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, SyncStatusError, result.Status)
	require.Len(t, result.Failed, 1)
	assert.Equal(t, "BAD-1", result.Failed[0].NSU)
	assert.Contains(t, result.Error, "midaz down")
	assert.Len(t, provider.calls, 2, "stops at the failed slice")

	// The first slice succeeded, so the watermark is its end; the failed slice is retried next run.
	firstSliceEnd := now.Add(-48 * time.Hour)
	repo.AssertCalled(t, "UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusError, mock.Anything, firstSliceEnd)
	repo.AssertNotCalled(t, "UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusSuccess, mock.Anything, mock.Anything)
}

func TestSyncAcquirerSales_FetchErrorOnFirstRunKeepsBackfillWindow(t *testing.T) {
	enc := testEncryptor(t)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{APIKey: "k"}),
		AgreedRates:          testRates,
	}
	provider := &fakeProvider{acquirer: domain.AcquirerSumUp, sales: func(int, domain.SalesFilter) ([]domain.Sale, error) {
		return nil, errors.New("HTTP 503")
	}}
	factory := providers.NewFactory()
	factory.Register(provider)

	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	h := NewSyncAcquirerSalesHandler(repo, factory, enc, &fakeIngestor{}, syncTestConfig()).WithClock(func() time.Time { return now })
	result, err := h.Execute(context.Background(), "conn-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 503")
	assert.Equal(t, SyncStatusError, result.Status)

	// Stored watermark = backfill start + overlap, so the next window starts at the same backfill start.
	backfillStart := now.Add(-72 * time.Hour)
	repo.AssertCalled(t, "UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusError, mock.Anything, backfillStart.Add(24*time.Hour))
}

func TestSyncAcquirerSales_RejectsInactiveAndConcurrentRuns(t *testing.T) {
	enc := testEncryptor(t)
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-off").
		Return(&domain.AcquirerConnection{ID: "conn-off", Status: domain.ConnectionStatusInactive}, nil)

	h := NewSyncAcquirerSalesHandler(repo, providers.NewFactory(), enc, &fakeIngestor{}, syncTestConfig())

	_, err := h.Execute(context.Background(), "conn-off")
	assert.ErrorIs(t, err, ErrSyncConnectionInactive)

	require.True(t, h.acquire("conn-busy"))
	_, err = h.Execute(context.Background(), "conn-busy")
	assert.ErrorIs(t, err, ErrSyncAlreadyRunning)
}

// testRates covers debit only, so a credit sale without fee cannot be estimated.
var testRates = []domain.AgreedRate{{CardBrand: "visa", PaymentMethod: "DEBIT_CARD", InstallmentsFrom: 1, InstallmentsTo: 1, Rate: decimal.RequireFromString("1.49")}}

// completingProvider is an acquirer whose listing leaves the fee out.
type completingProvider struct {
	fakeProvider
	completed []string
}

func (p *completingProvider) CompleteSale(_ context.Context, _ *domain.ConnectionCredentials, sale *domain.Sale) error {
	p.completed = append(p.completed, sale.NSU)
	sale.FeeMissing = false
	return nil
}

func TestSyncAcquirerSales_CompletesOnlyNewSales(t *testing.T) {
	enc := testEncryptor(t)
	synced := time.Now().UTC().Add(-time.Hour)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive, LastSyncAt: &synced,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{APIKey: "k"}), AgreedRates: testRates,
	}
	provider := &completingProvider{fakeProvider: fakeProvider{acquirer: domain.AcquirerSumUp, sales: func(call int, _ domain.SalesFilter) ([]domain.Sale, error) {
		if call > 0 {
			return nil, nil
		}
		booked, fresh := oneInstallmentSale("OLD"), oneInstallmentSale("NEW")
		booked.FeeMissing, fresh.FeeMissing = true, true
		return []domain.Sale{booked, fresh}, nil
	}}}
	factory := providers.NewFactory()
	factory.Register(provider)

	posted := "tx"
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, mock.Anything, "OLD", 1).Return(&domain.Installment{MidazReceivableTxID: &posted}, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, mock.Anything, "NEW", 1).Return(nil, domain.ErrInstallmentNotFound)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	ingestor := &fakeIngestor{}
	_, err := NewSyncAcquirerSalesHandler(repo, factory, enc, ingestor, syncTestConfig()).Execute(context.Background(), "conn-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"NEW"}, provider.completed)
	assert.Equal(t, []string{"NEW"}, ingestor.ingested)
}

func TestSyncAcquirerSales_RequiresAgreedRates(t *testing.T) {
	provider := &fakeProvider{acquirer: domain.AcquirerSumUp}
	factory := providers.NewFactory()
	factory.Register(provider)
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(&domain.AcquirerConnection{ID: "conn-1", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive}, nil)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusError, mock.Anything, mock.Anything).Return(nil)

	_, err := NewSyncAcquirerSalesHandler(repo, factory, testEncryptor(t), &fakeIngestor{}, syncTestConfig()).Execute(context.Background(), "conn-1")
	assert.ErrorIs(t, err, domain.ErrNoAgreedRates)
	assert.Empty(t, provider.calls)
}

// The acquirer has not closed the last day: what it has is booked, and the watermark waits for the rest.
func TestSyncAcquirerSales_StopsAtADayNotReady(t *testing.T) {
	enc := testEncryptor(t)
	now := time.Now().UTC()
	synced := now.Add(-24 * time.Hour)
	conn := &domain.AcquirerConnection{
		ID: "conn-1", AcquirerType: domain.AcquirerPagBank, Status: domain.ConnectionStatusActive, LastSyncAt: &synced,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{Token: "k"}), AgreedRates: testRates,
	}
	provider := &fakeProvider{acquirer: domain.AcquirerPagBank, sales: func(int, domain.SalesFilter) ([]domain.Sale, error) {
		return []domain.Sale{oneInstallmentSale("A")}, domain.ErrSalesNotReady
	}}
	factory := providers.NewFactory()
	factory.Register(provider)
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-1").Return(conn, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, mock.Anything, "A", 1).Return(nil, domain.ErrInstallmentNotFound)
	repo.On("UpdateConnectionSyncState", mock.Anything, "conn-1", SyncStatusSuccess, (*string)(nil), synced).Return(nil).Once()

	ingestor := &fakeIngestor{}
	_, err := NewSyncAcquirerSalesHandler(repo, factory, enc, ingestor, syncTestConfig()).Execute(context.Background(), "conn-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"A"}, ingestor.ingested)
	assert.Len(t, provider.calls, 1)
	repo.AssertExpectations(t)
}
