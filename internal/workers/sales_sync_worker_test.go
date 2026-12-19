package workers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubLister struct{ conns []domain.AcquirerConnection }

func (s *stubLister) ListActiveConnectionsForSync(context.Context) ([]domain.AcquirerConnection, error) {
	return s.conns, nil
}

type stubSyncer struct{ calls []string }

func (s *stubSyncer) Execute(_ context.Context, id string) (*command.SyncAcquirerSalesResult, error) {
	s.calls = append(s.calls, id)
	return &command.SyncAcquirerSalesResult{ConnectionID: id, Status: command.SyncStatusSuccess}, nil
}

func TestSalesSyncWorker_SyncsEachConnectionOnItsOwnInterval(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-10 * time.Minute)
	old := now.Add(-2 * time.Hour)

	lister := &stubLister{conns: []domain.AcquirerConnection{
		{ID: "never", AcquirerType: domain.AcquirerSumUp, SyncIntervalMinutes: 60},
		{ID: "recent", AcquirerType: domain.AcquirerSumUp, SyncIntervalMinutes: 60, LastSyncAt: &recent, LastSyncStatus: "SUCCESS"},
		{ID: "old", AcquirerType: domain.AcquirerPagBank, SyncIntervalMinutes: 60, LastSyncAt: &old, LastSyncStatus: "SUCCESS"},
		{ID: "failed", AcquirerType: domain.AcquirerPagBank, SyncIntervalMinutes: 60, LastSyncAt: &recent, LastSyncStatus: "ERROR"},
	}}
	syncer := &stubSyncer{}
	w := NewSalesSyncWorker(&bootstrap.Config{}, lister, syncer, nil)
	w.now = func() time.Time { return now }

	w.RunCycle(context.Background())
	assert.Equal(t, []string{"never", "old", "failed"}, syncer.calls)

	// Next tick a minute later: nothing is due until each interval passes again.
	w.now = func() time.Time { return now.Add(time.Minute) }
	w.RunCycle(context.Background())
	assert.Len(t, syncer.calls, 3)

	w.now = func() time.Time { return now.Add(61 * time.Minute) }
	w.RunCycle(context.Background())
	assert.Len(t, syncer.calls, 7, "recent is due too: 71 minutes since its last sync")
}

func TestSalesSyncWorker_ImportsEdiInboxAndMovesFiles(t *testing.T) {
	inbox := t.TempDir()
	connDir := filepath.Join(inbox, "conn-a")
	require.NoError(t, os.MkdirAll(connDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(connDir, "a.txt"), []byte("ok"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(connDir, "b.txt"), []byte("bad"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(connDir, "notes.md"), []byte("ignored"), 0o640))

	imported := make([]string, 0)
	importer := func(_ context.Context, connID, name string, data []byte) (*command.EdiImportResult, error) {
		imported = append(imported, name)
		if string(data) == "bad" {
			return &command.EdiImportResult{ConnectionID: connID}, errors.New("broken file")
		}
		return &command.EdiImportResult{ConnectionID: connID, Records: 1}, nil
	}

	recent := time.Now().UTC()
	lister := &stubLister{conns: []domain.AcquirerConnection{
		{ID: "conn-a", AcquirerType: domain.AcquirerAditum, SyncIntervalMinutes: 60, LastSyncAt: &recent, LastSyncStatus: "SUCCESS"},
	}}
	w := NewSalesSyncWorker(&bootstrap.Config{AditumEdiInboxDir: inbox}, lister, &stubSyncer{}, importer)
	w.RunCycle(context.Background())

	assert.Equal(t, []string{"a.txt", "b.txt"}, imported)
	assert.FileExists(t, filepath.Join(connDir, "processed", "a.txt"))
	assert.FileExists(t, filepath.Join(connDir, "processed", "a.txt.result.json"))
	assert.FileExists(t, filepath.Join(connDir, "failed", "b.txt"))
	report, err := os.ReadFile(filepath.Join(connDir, "failed", "b.txt.result.json"))
	require.NoError(t, err)
	assert.Contains(t, string(report), "broken file")
	assert.FileExists(t, filepath.Join(connDir, "notes.md"))
	assert.NoFileExists(t, filepath.Join(connDir, "a.txt"))
}

func TestSalesSyncWorker_StopEndsLoop(t *testing.T) {
	w := NewSalesSyncWorker(&bootstrap.Config{SalesSyncTickSeconds: 3600}, &stubLister{}, &stubSyncer{}, nil)
	w.Start(context.Background())
	done := make(chan struct{})
	go func() { w.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}
}
