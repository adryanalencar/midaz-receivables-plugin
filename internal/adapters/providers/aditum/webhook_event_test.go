package aditum

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestWebhookEventType(t *testing.T) {
	assert.Equal(t, domain.WebhookEventSaleCreated, webhookEventType([]byte(`{"ChargeStatus":"Authorized","Transactions":[{"isCapture":true}]}`)))
	assert.Equal(t, domain.WebhookEventSaleCancelled, webhookEventType([]byte(`{"chargeStatus":"Canceled"}`)))
	assert.Equal(t, domain.WebhookEventSaleCancelled, webhookEventType([]byte(`{"ChargeStatus":"Authorized","Transactions":[{"isCanceled":true}]}`)))
	assert.Equal(t, domain.WebhookEventChargeback, webhookEventType([]byte(`{"ChargeStatus":"Chargeback"}`)))
	assert.Equal(t, domain.WebhookEventSaleCreated, webhookEventType([]byte(`not json`)))
}
