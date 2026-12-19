package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
)

// salesSyncer is the part of SyncAcquirerSalesHandler the worker needs.
type salesSyncer interface {
	Execute(ctx context.Context, connectionID string) (*command.SyncAcquirerSalesResult, error)
}

// connectionLister lists the connections eligible for automatic sync.
type connectionLister interface {
	ListActiveConnectionsForSync(ctx context.Context) ([]domain.AcquirerConnection, error)
}

// SalesSyncWorker pulls sales from every active connection with auto-sync enabled, each on
// its own interval (acquirer_connections.sync_interval_minutes), and imports Aditum EDI
// files dropped in the inbox directory.
//
// It runs in a single goroutine and syncs connections one after the other, so one
// connection never runs twice at the same time inside this process. Running several
// replicas of the plugin would sync the same connection more than once; ingestion skips
// sales already booked, but replicas should still run with SALES_SYNC_ENABLED=false on
// all but one instance.
type SalesSyncWorker struct {
	cfg      *bootstrap.Config
	repo     connectionLister
	syncer   salesSyncer
	importer EdiInboxImporter
	now      func() time.Time

	lastAttempt map[string]time.Time
	stopOnce    sync.Once
	stopChan    chan struct{}
	done        chan struct{}
}

// EdiInboxImporter imports one EDI file for a connection.
type EdiInboxImporter func(ctx context.Context, connectionID, fileName string, data []byte) (*command.EdiImportResult, error)

func NewSalesSyncWorker(cfg *bootstrap.Config, repo connectionLister, syncer salesSyncer, importer EdiInboxImporter) *SalesSyncWorker {
	return &SalesSyncWorker{
		cfg:         cfg,
		repo:        repo,
		syncer:      syncer,
		importer:    importer,
		now:         func() time.Time { return time.Now().UTC() },
		lastAttempt: make(map[string]time.Time),
		stopChan:    make(chan struct{}),
		done:        make(chan struct{}),
	}
}

// Start launches the worker loop. The first cycle runs immediately.
func (w *SalesSyncWorker) Start(ctx context.Context) {
	tick := time.Duration(w.cfg.SalesSyncTickSeconds) * time.Second
	if tick <= 0 {
		tick = time.Minute
	}

	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(w.done)
		defer cancel()

		ticker := time.NewTicker(tick)
		defer ticker.Stop()

		go func() {
			select {
			case <-w.stopChan:
				cancel()
			case <-ctx.Done():
			}
		}()

		w.RunCycle(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.RunCycle(ctx)
			}
		}
	}()
}

// Stop cancels the running cycle and waits for the loop to exit.
func (w *SalesSyncWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopChan) })
	<-w.done
}

// RunCycle syncs every connection that is due and processes the EDI inbox.
func (w *SalesSyncWorker) RunCycle(ctx context.Context) {
	connections, err := w.repo.ListActiveConnectionsForSync(ctx)
	if err != nil {
		log.Printf("[SalesSyncWorker] failed listing connections: %v", err)
		return
	}

	for i := range connections {
		if ctx.Err() != nil {
			return
		}
		conn := &connections[i]

		if w.isDue(conn) {
			w.syncOne(ctx, conn)
		}
		if conn.AcquirerType == domain.AcquirerAditum {
			w.processEdiInbox(ctx, conn)
		}
	}
}

func (w *SalesSyncWorker) isDue(conn *domain.AcquirerConnection) bool {
	interval := time.Duration(conn.SyncIntervalMinutes) * time.Minute
	if interval <= 0 {
		interval = time.Duration(w.cfg.SyncIntervalMinutes) * time.Minute
	}
	if interval <= 0 {
		interval = time.Hour
	}

	now := w.now()
	if last, ok := w.lastAttempt[conn.ID]; ok {
		return now.Sub(last) >= interval
	}
	// First time this process sees the connection: due if never synced, if the last
	// sync failed, or if the watermark is older than the interval.
	if conn.LastSyncAt == nil || conn.LastSyncStatus != command.SyncStatusSuccess {
		return true
	}
	return now.Sub(*conn.LastSyncAt) >= interval
}

func (w *SalesSyncWorker) syncOne(ctx context.Context, conn *domain.AcquirerConnection) {
	w.lastAttempt[conn.ID] = w.now()

	timeout := time.Duration(w.cfg.SalesSyncTimeoutMinutes) * time.Minute
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	syncCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result, err := w.syncer.Execute(syncCtx, conn.ID)
	if err != nil {
		if errors.Is(err, command.ErrSyncAlreadyRunning) {
			log.Printf("[SalesSyncWorker] connection %s (%s): skipped, a manual sync is running", conn.ID, conn.AcquirerType)
			return
		}
		log.Printf("[SalesSyncWorker] connection %s (%s): sync failed: %v", conn.ID, conn.AcquirerType, err)
		return
	}
	if result.Ingested > 0 || result.Fetched > 0 {
		log.Printf("[SalesSyncWorker] connection %s (%s): fetched %d, ingested %d, already booked %d (window %s..%s)",
			conn.ID, conn.AcquirerType, result.Fetched, result.Ingested, result.Skipped,
			result.Window.Start.Format(time.RFC3339), result.Window.End.Format(time.RFC3339))
	}
}

// processEdiInbox imports <inbox>/<connection_id>/*.txt|*.edi|*.ret files, oldest name
// first, then moves each one to processed/ or failed/ with a .result.json beside it.
func (w *SalesSyncWorker) processEdiInbox(ctx context.Context, conn *domain.AcquirerConnection) {
	if w.importer == nil || strings.TrimSpace(w.cfg.AditumEdiInboxDir) == "" {
		return
	}

	dir := filepath.Join(w.cfg.AditumEdiInboxDir, conn.ID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[SalesSyncWorker] connection %s: failed reading EDI inbox %s: %v", conn.ID, dir, err)
		}
		return
	}

	names := make([]string, 0)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".txt", ".edi", ".ret":
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		w.importEdiFile(ctx, conn, dir, name)
	}
}

func (w *SalesSyncWorker) importEdiFile(ctx context.Context, conn *domain.AcquirerConnection, dir, name string) {
	path := filepath.Join(dir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("[SalesSyncWorker] connection %s: failed reading EDI file %s: %v", conn.ID, path, err)
		return
	}

	result, importErr := w.importer(ctx, conn.ID, name, data)
	if importErr != nil && ctx.Err() != nil {
		// Interrupted (shutdown or timeout): leave the file in the inbox to retry.
		log.Printf("[SalesSyncWorker] connection %s: EDI import of %s interrupted: %v", conn.ID, name, importErr)
		return
	}

	target := "processed"
	if importErr != nil {
		target = "failed"
		log.Printf("[SalesSyncWorker] connection %s: EDI file %s failed: %v", conn.ID, name, importErr)
	} else {
		log.Printf("[SalesSyncWorker] connection %s: EDI file %s imported: %d records, %d booked, %d rescheduled, %d divergences",
			conn.ID, name, result.Records, result.Ingested, result.Rescheduled, len(result.Divergences))
	}

	if err := moveWithReport(dir, target, name, result, importErr); err != nil {
		log.Printf("[SalesSyncWorker] connection %s: failed moving EDI file %s to %s/: %v", conn.ID, name, target, err)
	}
}

func moveWithReport(dir, target, name string, result *command.EdiImportResult, importErr error) error {
	targetDir := filepath.Join(dir, target)
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return err
	}

	report := struct {
		ImportedAt time.Time                `json:"importedAt"`
		Error      string                   `json:"error,omitempty"`
		Result     *command.EdiImportResult `json:"result,omitempty"`
	}{ImportedAt: time.Now().UTC(), Result: result}
	if importErr != nil {
		report.Error = importErr.Error()
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal report: %w", err)
	}

	dest := filepath.Join(targetDir, name)
	if _, err := os.Stat(dest); err == nil {
		dest = filepath.Join(targetDir, fmt.Sprintf("%s.%d", name, time.Now().UnixNano()))
	}
	if err := os.WriteFile(dest+".result.json", body, 0o640); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return os.Rename(filepath.Join(dir, name), dest)
}
