package sumup

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestWebhookEventType(t *testing.T) {
	assert.Equal(t, domain.WebhookEventSaleCreated, webhookEventType("SUCCESSFUL"))
	assert.Equal(t, domain.WebhookEventSaleCancelled, webhookEventType("CANCELLED"))
	assert.Equal(t, domain.WebhookEventSaleCancelled, webhookEventType("refunded"))
	assert.Equal(t, domain.WebhookEventChargeback, webhookEventType("CHARGE_BACK"))
}
