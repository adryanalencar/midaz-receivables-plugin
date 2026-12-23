package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

// Sync status values written to acquirer_connections.last_sync_status.
const (
	SyncStatusSuccess    = "SUCCESS"
	SyncStatusInProgress = "IN_PROGRESS"
	SyncStatusError      = "ERROR"
)

var (
	ErrSyncConnectionNotFound = errors.New("sync_acquirer_sales: connection not found")
	ErrSyncConnectionInactive = errors.New("sync_acquirer_sales: connection is not active")
	ErrSyncAlreadyRunning     = errors.New("sync_acquirer_sales: a sync is already running for this connection")
	ErrSyncNoEncryptor        = errors.New("sync_acquirer_sales: credentials encryptor is not configured")
)

// saleIngestor is the part of IngestAcquirerSaleHandler the sync needs.
type saleIngestor interface {
	Execute(ctx context.Context, input IngestAcquirerSaleInput) error
}

// SyncWindow is a half-open time interval [Start, End) of sales requested from an acquirer.
type SyncWindow struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// SaleSyncFailure records a sale that could not be ingested.
type SaleSyncFailure struct {
	NSU   string `json:"nsu"`
	Error string `json:"error"`
}

// SyncAcquirerSalesResult summarizes one sync run of a connection.
type SyncAcquirerSalesResult struct {
	ConnectionID string            `json:"connectionId"`
	Status       string            `json:"status"`
	Window       SyncWindow        `json:"window"`
	SyncedUntil  *time.Time        `json:"syncedUntil,omitempty"`
	Fetched      int               `json:"fetched"`
	Ingested     int               `json:"ingested"`
	Skipped      int               `json:"skipped"` // already ingested and posted in Midaz
	Failed       []SaleSyncFailure `json:"failed,omitempty"`
	Error        string            `json:"error,omitempty"`
}

// SyncAcquirerSalesHandler pulls sales from an acquirer for one connection over an
// incremental date window and ingests the ones not yet booked.
//
// Watermark: acquirer_connections.last_sync_at is the end of the last window that was
// fully fetched AND fully ingested. It only moves forward on success, so a failed fetch
// or a failed ingestion makes the next run request the same window again. Each run starts
// SalesSyncOverlapHours before the watermark to catch sales the acquirer reports late,
// and the window is split into SalesSyncWindowHours slices so a long outage is caught up
// slice by slice, with the watermark saved after each one.
type SyncAcquirerSalesHandler struct {
	repo            domain.IReceivablesRepository
	providerFactory *providers.Factory
	encryptor       crypto.Encryptor
	ingestor        saleIngestor
	cfg             *bootstrap.Config
	now             func() time.Time

	mu      sync.Mutex
	running map[string]bool
}

func NewSyncAcquirerSalesHandler(
	repo domain.IReceivablesRepository,
	providerFactory *providers.Factory,
	encryptor crypto.Encryptor,
	ingestor saleIngestor,
	cfg *bootstrap.Config,
) *SyncAcquirerSalesHandler {
	return &SyncAcquirerSalesHandler{
		repo:            repo,
		providerFactory: providerFactory,
		encryptor:       encryptor,
		ingestor:        ingestor,
		cfg:             cfg,
		now:             func() time.Time { return time.Now().UTC() },
		running:         make(map[string]bool),
	}
}

// WithClock overrides the clock (tests).
func (h *SyncAcquirerSalesHandler) WithClock(now func() time.Time) *SyncAcquirerSalesHandler {
	h.now = now
	return h
}

// Execute syncs one connection by id. It returns a result even when the sync fails, so
// callers can show what was done; the error says why it stopped.
func (h *SyncAcquirerSalesHandler) Execute(ctx context.Context, connectionID string) (*SyncAcquirerSalesResult, error) {
	if !h.acquire(connectionID) {
		return nil, ErrSyncAlreadyRunning
	}
	defer h.release(connectionID)

	conn, err := h.repo.FindAcquirerConnectionByID(ctx, connectionID)
	if err != nil {
		return nil, fmt.Errorf("sync_acquirer_sales: failed looking up connection %s: %w", connectionID, err)
	}
	if conn == nil {
		return nil, fmt.Errorf("%w: %s", ErrSyncConnectionNotFound, connectionID)
	}
	if !conn.IsActive() {
		return nil, fmt.Errorf("%w: %s is %s", ErrSyncConnectionInactive, conn.ID, conn.Status)
	}

	return h.syncConnection(ctx, conn)
}

func (h *SyncAcquirerSalesHandler) syncConnection(ctx context.Context, conn *domain.AcquirerConnection) (*SyncAcquirerSalesResult, error) {
	now := h.now()
	window := h.windowFor(conn, now)
	result := &SyncAcquirerSalesResult{
		ConnectionID: conn.ID,
		Status:       SyncStatusInProgress,
		Window:       window,
		SyncedUntil:  conn.LastSyncAt,
	}

	fail := func(err error) (*SyncAcquirerSalesResult, error) {
		result.Status = SyncStatusError
		result.Error = err.Error()
		h.recordState(ctx, conn, result)
		return result, err
	}

	if len(conn.AgreedRates) == 0 {
		return fail(fmt.Errorf("sync_acquirer_sales: %w", domain.ErrNoAgreedRates))
	}

	creds, err := h.decryptCredentials(conn)
	if err != nil {
		return fail(err)
	}

	provider, err := h.providerFactory.Get(conn.AcquirerType)
	if err != nil {
		return fail(fmt.Errorf("sync_acquirer_sales: %w", err))
	}

	for _, slice := range splitWindow(window, h.sliceSize()) {
		if err := ctx.Err(); err != nil {
			return fail(fmt.Errorf("sync_acquirer_sales: stopped before %s: %w", slice.Start.Format(time.RFC3339), err))
		}

		sales, err := provider.FetchSales(ctx, creds, domain.SalesFilter{
			StartDate: slice.Start,
			EndDate:   slice.End,
			Limit:     h.pageSize(),
		})
		notReady := errors.Is(err, domain.ErrSalesNotReady)
		if err != nil && !notReady {
			return fail(fmt.Errorf("sync_acquirer_sales: fetching %s sales for %s..%s: %w",
				conn.AcquirerType, slice.Start.Format(time.RFC3339), slice.End.Format(time.RFC3339), err))
		}
		result.Fetched += len(sales)

		sliceFailures := 0
		for i := range sales {
			sale := &sales[i]
			ingested, err := h.ingestIfNeeded(ctx, conn, provider, creds, sale)
			if err != nil {
				sliceFailures++
				result.Failed = append(result.Failed, SaleSyncFailure{NSU: sale.NSU, Error: err.Error()})
				continue
			}
			if ingested {
				result.Ingested++
			} else {
				result.Skipped++
			}
		}

		if sliceFailures > 0 {
			// Keep the watermark before this slice so the failed sales are retried next run.
			return fail(fmt.Errorf("sync_acquirer_sales: %d of %d sales failed to ingest for %s..%s (first: NSU %s: %s)",
				sliceFailures, len(sales), slice.Start.Format(time.RFC3339), slice.End.Format(time.RFC3339),
				result.Failed[len(result.Failed)-sliceFailures].NSU, result.Failed[len(result.Failed)-sliceFailures].Error))
		}

		if notReady {
			break // the watermark stays before this slice, so the next run asks for it again
		}
		syncedUntil := slice.End
		result.SyncedUntil = &syncedUntil
		h.recordState(ctx, conn, result)
	}

	result.Status = SyncStatusSuccess
	h.recordState(ctx, conn, result)
	return result, nil
}

// ingestIfNeeded books a sale unless every one of its installments is already stored
// with a Midaz receivable transaction. It returns true when the sale was ingested.
func (h *SyncAcquirerSalesHandler) ingestIfNeeded(ctx context.Context, conn *domain.AcquirerConnection, provider domain.AcquirerProvider, creds *domain.ConnectionCredentials, sale *domain.Sale) (bool, error) {
	if strings.TrimSpace(sale.NSU) == "" {
		return false, errors.New("sale has no NSU")
	}
	sale.ConnectionID = conn.ID
	sale.ReceivablesAccountID = conn.ReceivablesAccountID
	if sale.Acquirer == "" {
		sale.Acquirer = conn.AcquirerType
	}

	posted, err := h.allInstallmentsPosted(ctx, sale)
	if err != nil {
		return false, err
	}
	if posted {
		return false, nil
	}

	if err := CompleteSale(ctx, provider, creds, sale); err != nil {
		return false, err
	}
	if err := h.ingestor.Execute(ctx, IngestAcquirerSaleInput{
		OrganizationID: h.cfg.MidazOrganizationID,
		LedgerID:       h.cfg.MidazLedgerID,
		Sale:           sale,
	}); err != nil {
		return false, err
	}
	return true, nil
}

// CompleteSale asks the acquirer for what its listing or webhook left out of the sale, if anything.
func CompleteSale(ctx context.Context, provider domain.AcquirerProvider, creds *domain.ConnectionCredentials, sale *domain.Sale) error {
	completer, ok := provider.(domain.SaleCompleter)
	if !ok || !sale.FeeMissing {
		return nil
	}
	return completer.CompleteSale(ctx, creds, sale)
}

func (h *SyncAcquirerSalesHandler) allInstallmentsPosted(ctx context.Context, sale *domain.Sale) (bool, error) {
	if len(sale.Installments) == 0 {
		return false, nil
	}
	for _, inst := range sale.Installments {
		stored, err := h.repo.FindInstallmentByReceivableCode(ctx, sale.ConnectionID, sale.Acquirer, sale.NSU, inst.InstallmentNumber)
		if errors.Is(err, domain.ErrInstallmentNotFound) || (err == nil && stored == nil) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("checking installment %d: %w", inst.InstallmentNumber, err)
		}
		if stored.MidazReceivableTxID == nil || *stored.MidazReceivableTxID == "" {
			return false, nil
		}
	}
	return true, nil
}

func (h *SyncAcquirerSalesHandler) decryptCredentials(conn *domain.AcquirerConnection) (*domain.ConnectionCredentials, error) {
	return decryptConnectionCredentials(h.encryptor, conn)
}

// decryptConnectionCredentials decrypts and parses a connection's stored credentials.
func decryptConnectionCredentials(encryptor crypto.Encryptor, conn *domain.AcquirerConnection) (*domain.ConnectionCredentials, error) {
	if encryptor == nil {
		return nil, ErrSyncNoEncryptor
	}
	plain, err := encryptor.Decrypt(conn.CredentialsEncrypted)
	if err != nil {
		return nil, fmt.Errorf("failed decrypting credentials of connection %s: %w", conn.ID, err)
	}
	var creds domain.ConnectionCredentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return nil, fmt.Errorf("failed parsing credentials of connection %s: %w", conn.ID, err)
	}
	return &creds, nil
}

// recordState persists the watermark and status. A failure to save is folded into the
// result so it is not lost, but does not stop the sync.
func (h *SyncAcquirerSalesHandler) recordState(ctx context.Context, conn *domain.AcquirerConnection, result *SyncAcquirerSalesResult) {
	var syncErr *string
	if result.Error != "" {
		msg := result.Error
		syncErr = &msg
	}

	// last_sync_at is the watermark: keep the previous value until a slice succeeds.
	var watermark time.Time
	switch {
	case result.SyncedUntil != nil:
		watermark = *result.SyncedUntil
	case conn.LastSyncAt != nil:
		watermark = *conn.LastSyncAt
	default:
		// Never synced and nothing succeeded. The next run starts at watermark - overlap,
		// so store Start + overlap to make it request the same backfill window again
		// (storing Start would push the window back by one overlap on every failure).
		watermark = result.Window.Start.Add(h.overlap())
	}

	// Use a context that survives cancellation of the sync itself, so a timeout is recorded.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := h.repo.UpdateConnectionSyncState(saveCtx, conn.ID, result.Status, syncErr, watermark); err != nil {
		saveErr := fmt.Sprintf("failed saving sync state: %v", err)
		if result.Error == "" {
			result.Error = saveErr
		} else {
			result.Error += "; " + saveErr
		}
	}
}

// windowFor returns [watermark - overlap, now), or [now - backfill, now) on the first sync.
func (h *SyncAcquirerSalesHandler) windowFor(conn *domain.AcquirerConnection, now time.Time) SyncWindow {
	backfill := time.Duration(positiveOr(h.cfg.SalesSyncInitialBackfillDays, 30)) * 24 * time.Hour
	overlap := h.overlap()

	start := now.Add(-backfill)
	if conn.LastSyncAt != nil && !conn.LastSyncAt.IsZero() {
		start = conn.LastSyncAt.UTC().Add(-overlap)
	}
	if start.After(now) {
		start = now
	}
	return SyncWindow{Start: start, End: now}
}

func (h *SyncAcquirerSalesHandler) overlap() time.Duration {
	return time.Duration(nonNegativeOr(h.cfg.SalesSyncOverlapHours, 24)) * time.Hour
}

func (h *SyncAcquirerSalesHandler) sliceSize() time.Duration {
	return time.Duration(positiveOr(h.cfg.SalesSyncWindowHours, 24)) * time.Hour
}

func (h *SyncAcquirerSalesHandler) pageSize() int {
	return positiveOr(h.cfg.SalesSyncPageSize, 100)
}

func (h *SyncAcquirerSalesHandler) acquire(connectionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running[connectionID] {
		return false
	}
	h.running[connectionID] = true
	return true
}

func (h *SyncAcquirerSalesHandler) release(connectionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.running, connectionID)
}

// splitWindow cuts [Start, End) into consecutive slices of at most size.
func splitWindow(w SyncWindow, size time.Duration) []SyncWindow {
	if !w.End.After(w.Start) {
		return []SyncWindow{w}
	}
	slices := make([]SyncWindow, 0)
	for start := w.Start; start.Before(w.End); start = start.Add(size) {
		end := start.Add(size)
		if end.After(w.End) {
			end = w.End
		}
		slices = append(slices, SyncWindow{Start: start, End: end})
	}
	return slices
}

func positiveOr(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}

func nonNegativeOr(v, fallback int) int {
	if v >= 0 {
		return v
	}
	return fallback
}
