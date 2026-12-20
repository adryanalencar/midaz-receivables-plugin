package out

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenFinanceClient_SendsInternalToken(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/internal/transactions/mark-processed", r.URL.Path)
		assert.Equal(t, "Bearer internal-token-0123456789abcdef0123", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := &bootstrap.Config{OpenFinancePluginURL: ts.URL, InternalAPIToken: "internal-token-0123456789abcdef0123"}
	require.NoError(t, NewOpenFinanceClient(cfg, ts.Client()).MarkTransactionProcessed(context.Background(), "btx_1", "MDZ_1"))
}

func TestOpenFinanceClient_RefusesWithoutToken(t *testing.T) {
	called := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer ts.Close()

	cfg := &bootstrap.Config{OpenFinancePluginURL: ts.URL}
	assert.Error(t, NewOpenFinanceClient(cfg, ts.Client()).MarkTransactionProcessed(context.Background(), "btx_1", "MDZ_1"))
	assert.False(t, called)
}
