package pagbank

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const order = `{
	"id": "ORDE_1",
	"customer": {"name": " Rita  Alves", "email": "rita@example.com", "tax_id": "529.982.247-25",
		"phones": [{"country": "55", "area": "11", "number": "999999999", "type": "MOBILE"}]},
	"charges": [
		{"id": "CHAR_1", "status": "DECLINED", "amount": {"value": 9000}},
		{"id": "CHAR_2", "status": "PAID", "paid_at": "2026-06-01T15:00:00Z", "amount": {"value": 9000},
		 "payment_method": {"type": "CREDIT_CARD", "installments": 1, "card": {"brand": "visa", "holder": {"name": "RITA A SILVA"}}},
		 "payment_response": {"reference": "NSU_2"}}
	]
}`

var rita = &domain.Customer{Name: "Rita Alves", Document: "52998224725", Email: "rita@example.com", Phone: "11 999999999"}

func parse(t *testing.T, body string) *domain.WebhookEvent {
	t.Helper()
	sum := sha256.Sum256([]byte("token-" + body))
	event, err := NewAdapter("", nil).ParseWebhook(context.Background(), &domain.ConnectionCredentials{Token: "token"},
		map[string]string{"X-Authenticity-Token": hex.EncodeToString(sum[:])}, []byte(body))
	require.NoError(t, err)
	return event
}

func TestWebhookWithTheWholeOrder(t *testing.T) {
	event := parse(t, order)
	assert.Equal(t, domain.WebhookEventSaleCreated, event.Type)
	assert.Equal(t, "NSU_2", event.Sale.NSU)
	assert.Equal(t, "90", event.Sale.GrossAmount.String())
	assert.Equal(t, rita, event.Sale.Customer)
	assert.Equal(t, "RITA A SILVA", event.Sale.PayerName)
}

func TestWebhookOfAnUnpaidOrderHasNoSale(t *testing.T) {
	event := parse(t, `{"id": "ORDE_2", "charges": [{"id": "CHAR_3", "status": "DECLINED", "amount": {"value": 100}}]}`)
	assert.Equal(t, domain.WebhookEventIgnored, event.Type)
	assert.Nil(t, event.Sale)
}

func TestCompleteSaleReadsTheCustomerFromTheOrder(t *testing.T) {
	answers := map[string]string{"CHAR_1": order, "CHAR_2": `{"orders": [` + order + `]}`, "CHAR_BAD": `<html>`}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/orders", r.URL.Path)
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		body, ok := answers[r.URL.Query().Get("charge_id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()

	for charge, want := range map[string]*domain.Customer{"CHAR_1": rita, "CHAR_2": rita, "CHAR_BAD": nil, "CHAR_POS": nil} {
		sale := &domain.Sale{TID: charge}
		require.NoError(t, NewAdapter(ts.URL, ts.Client()).CompleteSale(context.Background(), &domain.ConnectionCredentials{Token: "token"}, sale))
		assert.Equal(t, want, sale.Customer, charge)
	}
}
