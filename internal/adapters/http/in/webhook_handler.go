package in

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

type AcquirerWebhookHandler struct {
	cfg               *bootstrap.Config
	repo              domain.IReceivablesRepository
	ingestSaleHandler *command.IngestAcquirerSaleHandler
	providerFactory   *providers.Factory
	encryptor         crypto.Encryptor
	reverseHandler    *command.ReverseAcquirerSaleHandler
}

func NewAcquirerWebhookHandler(
	cfg *bootstrap.Config,
	repo domain.IReceivablesRepository,
	ingestSaleHandler *command.IngestAcquirerSaleHandler,
	providerFactory *providers.Factory,
	encryptor crypto.Encryptor,
) *AcquirerWebhookHandler {
	return &AcquirerWebhookHandler{
		cfg:               cfg,
		repo:              repo,
		ingestSaleHandler: ingestSaleHandler,
		providerFactory:   providerFactory,
		encryptor:         encryptor,
	}
}

// WithReverseSaleHandler enables processing of cancellation and chargeback webhooks.
func (h *AcquirerWebhookHandler) WithReverseSaleHandler(reverseHandler *command.ReverseAcquirerSaleHandler) *AcquirerWebhookHandler {
	h.reverseHandler = reverseHandler
	return h
}

// HandleSumUpWebhook processes incoming SumUp sale events.
func (h *AcquirerWebhookHandler) HandleSumUpWebhook(c *fiber.Ctx) error {
	return h.handleAcquirerWebhook(c, domain.AcquirerSumUp)
}

// HandlePagBankWebhook processes incoming PagBank charge notifications.
func (h *AcquirerWebhookHandler) HandlePagBankWebhook(c *fiber.Ctx) error {
	return h.handleAcquirerWebhook(c, domain.AcquirerPagBank)
}

// HandleAditumWebhook processes incoming Aditum charge webhooks.
func (h *AcquirerWebhookHandler) HandleAditumWebhook(c *fiber.Ctx) error {
	return h.handleAcquirerWebhook(c, domain.AcquirerAditum)
}

func (h *AcquirerWebhookHandler) handleAcquirerWebhook(c *fiber.Ctx, acquirer domain.AcquirerType) error {
	connID := c.Params("connection_id")

	// 1. Fetch connection
	conn, err := h.repo.FindAcquirerConnectionByID(c.Context(), connID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	// A connection only accepts webhooks on its own acquirer route, so that one
	// acquirer's (weaker) auth scheme can never be used to post another's events.
	if conn == nil || conn.AcquirerType != acquirer || conn.Status == domain.ConnectionStatusInactive {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "connection not found",
		})
	}
	if h.encryptor == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "credentials encryption is not configured",
		})
	}

	// 2. Decrypt credentials
	decryptedBytes, err := h.encryptor.Decrypt(conn.CredentialsEncrypted)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed decrypting credentials",
		})
	}

	var creds domain.ConnectionCredentials
	if err := json.Unmarshal(decryptedBytes, &creds); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed parsing decrypted credentials",
		})
	}

	// 3. Resolve provider adapter
	provider, err := h.providerFactory.Get(acquirer)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("unsupported acquirer: %s", acquirer),
		})
	}

	// Extract headers
	headers := make(map[string]string)
	c.Request().Header.VisitAll(func(key, val []byte) {
		headers[string(key)] = string(val)
	})

	body := c.Body()

	// 4. Parse webhook through provider
	event, err := provider.ParseWebhook(c.Context(), &creds, headers, body)
	if errors.Is(err, domain.ErrWebhookUnauthorized) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "invalid webhook signature",
		})
	}
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("failed parsing webhook: %s", err.Error()),
		})
	}

	// 5a. Cancellation / chargeback: undo the receivable booking instead of ingesting a new sale
	if event != nil && event.Sale != nil &&
		(event.Type == domain.WebhookEventSaleCancelled || event.Type == domain.WebhookEventChargeback) {
		if h.reverseHandler == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "sale reversal is not available (database not connected)",
			})
		}

		kind := domain.ReversalKindCancellation
		if event.Type == domain.WebhookEventChargeback {
			kind = domain.ReversalKindChargeback
		}

		results, err := h.reverseHandler.Execute(c.Context(), command.ReverseAcquirerSaleInput{
			OrganizationID: h.cfg.MidazOrganizationID,
			LedgerID:       h.cfg.MidazLedgerID,
			ConnectionID:   conn.ID,
			NSU:            event.Sale.NSU,
			Kind:           kind,
			Reason:         fmt.Sprintf("%s webhook (%s)", acquirer, event.Type),
		})
		if errors.Is(err, command.ErrReverseSaleNotFound) {
			// Cancelled before we ever booked it: nothing to undo, and it must not be ingested as a sale.
			return c.Status(fiber.StatusOK).JSON(fiber.Map{
				"status": "ignored",
				"event":  event.Type,
				"reason": "sale not booked",
			})
		}
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fmt.Sprintf("failed reversing sale: %s", err.Error()),
			})
		}

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status":       "processed",
			"event":        event.Type,
			"installments": results,
		})
	}

	// 5b. If event is a sale, ingest and book agenda in Midaz
	if event != nil && event.Sale != nil {
		event.Sale.ConnectionID = conn.ID
		event.Sale.ReceivablesAccountID = conn.ReceivablesAccountID

		if err := command.CompleteSale(c.Context(), provider, &creds, event.Sale); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fmt.Sprintf("failed completing sale: %s", err.Error()),
			})
		}

		err := h.ingestSaleHandler.Execute(c.Context(), command.IngestAcquirerSaleInput{
			OrganizationID: h.cfg.MidazOrganizationID,
			LedgerID:       h.cfg.MidazLedgerID,
			Sale:           event.Sale,
		})
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fmt.Sprintf("failed ingesting sale: %s", err.Error()),
			})
		}
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status": "processed",
		"event":  event.Type,
	})
}
