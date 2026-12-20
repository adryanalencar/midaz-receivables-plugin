package pagbank

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestWebhookEventType(t *testing.T) {
	assert.Equal(t, domain.WebhookEventSaleCreated, webhookEventType("PAID"))
	assert.Equal(t, domain.WebhookEventSaleCancelled, webhookEventType("CANCELED"))
	assert.Equal(t, domain.WebhookEventChargeback, webhookEventType("CHARGEBACK"))
}
