package in

import (
	"bytes"
	"errors"
	"io"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

type ConnectionHandler struct {
	cfg               *bootstrap.Config
	repo              domain.IReceivablesRepository
	createConnHandler *command.CreateAcquirerConnectionHandler
	ingestSaleHandler *command.IngestAcquirerSaleHandler
	providerFactory   *providers.Factory
	encryptor         crypto.Encryptor
	logger            libLog.Logger
	syncHandler       *command.SyncAcquirerSalesHandler
	ediHandler        *command.ImportAditumEdiHandler

	replaceSecretHandler *command.ReplaceConnectionSecretHandler
}

func NewConnectionHandler(
	cfg *bootstrap.Config,
	repo domain.IReceivablesRepository,
	createConnHandler *command.CreateAcquirerConnectionHandler,
	ingestSaleHandler *command.IngestAcquirerSaleHandler,
	providerFactory *providers.Factory,
	encryptor crypto.Encryptor,
) *ConnectionHandler {
	return &ConnectionHandler{
		cfg:               cfg,
		repo:              repo,
		createConnHandler: createConnHandler,
		ingestSaleHandler: ingestSaleHandler,
		providerFactory:   providerFactory,
		encryptor:         encryptor,
		logger:            &libLog.NoneLogger{},
	}
}

// WithLogger sets the logger used to record sync failures.
func (h *ConnectionHandler) WithLogger(logger libLog.Logger) *ConnectionHandler {
	if logger != nil {
		h.logger = logger
	}
	return h
}

// CreateConnection registers and validates an Acquirer connection bound to a ReceivablesAccount.
func (h *ConnectionHandler) CreateConnection(c *fiber.Ctx) error {
	accountID := c.Params("id")

	var input command.CreateAcquirerConnectionInput
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid request body JSON",
		})
	}
	input.ReceivablesAccountID = accountID

	conn, err := h.createConnHandler.Execute(c.Context(), input)
	if errors.Is(err, command.ErrDuplicateConnection) || errors.Is(err, command.ErrDisconnectedConnection) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return fail(c, err, fiber.StatusUnprocessableEntity)
	}

	return c.Status(fiber.StatusCreated).JSON(conn)
}

// ListOverviews lists the acquirer connections of the caller with what each one still has to pay.
func (h *ConnectionHandler) ListOverviews(c *fiber.Ctx) error {
	if h.repo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database repository is not available"})
	}

	items, err := h.repo.ListConnectionOverviews(c.Context(), callerCompany(c))
	if err != nil {
		return queryError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items, "count": len(items)})
}

// ReplaceSecret swaps the key of a connection, for when the acquirer revoked or expired it.
func (h *ConnectionHandler) ReplaceSecret(c *fiber.Ctx) error {
	if h.replaceSecretHandler == nil {
		return credentialsUnavailable(c)
	}

	var input struct {
		Secret string `json:"secret"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body JSON"})
	}

	return credentialsChanged(c, h.replaceSecretHandler.Execute(c.Context(), c.Params("id"), input.Secret))
}

// Disconnect stops reading an acquirer and erases its key. The sales already booked stay.
func (h *ConnectionHandler) Disconnect(c *fiber.Ctx) error {
	if h.replaceSecretHandler == nil {
		return credentialsUnavailable(c)
	}
	return credentialsChanged(c, h.replaceSecretHandler.Disconnect(c.Context(), c.Params("id")))
}

func credentialsUnavailable(c *fiber.Ctx) error {
	return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
		"error": "credentials cannot be changed (database or credentials encryptor not configured)",
	})
}

func credentialsChanged(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, domain.ErrConnectionNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		return fail(c, err, fiber.StatusUnprocessableEntity)
	}

	return c.SendStatus(fiber.StatusNoContent)
}

// ReplaceAgreedRates stores the table of rates the merchant agreed with the acquirer, replacing the old one.
func (h *ConnectionHandler) ReplaceAgreedRates(c *fiber.Ctx) error {
	if h.repo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database repository is not available"})
	}

	var input struct {
		Rates []domain.AgreedRate `json:"rates"`
	}
	if err := c.BodyParser(&input); err != nil {
		return badRequest(c, "invalid request body JSON")
	}
	if err := domain.ValidateAgreedRates(input.Rates); err != nil {
		return badRequest(c, err.Error())
	}

	err := h.repo.ReplaceAgreedRates(c.Context(), c.Params("id"), input.Rates)
	switch {
	case errors.Is(err, domain.ErrConnectionNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		return queryError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ReplaceReversalRule stores when the acquirer gives the fee of an undone sale back.
func (h *ConnectionHandler) ReplaceReversalRule(c *fiber.Ctx) error {
	if h.repo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database repository is not available"})
	}
	var rule domain.ReversalRule
	if err := c.BodyParser(&rule); err != nil {
		return badRequest(c, "invalid request body JSON")
	}
	if err := rule.Validate(); err != nil {
		return badRequest(c, err.Error())
	}
	err := h.repo.ReplaceReversalRule(c.Context(), c.Params("id"), rule)
	switch {
	case errors.Is(err, domain.ErrConnectionNotFound):
		return notFound(c, err.Error())
	case err != nil:
		return queryError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// WithSecretReplacement wires the credentials change. Without it, the endpoint answers 503.
func (h *ConnectionHandler) WithSecretReplacement(handler *command.ReplaceConnectionSecretHandler) *ConnectionHandler {
	h.replaceSecretHandler = handler
	return h
}

// ListConnections lists all acquirer connections bound to a receivables account.
func (h *ConnectionHandler) ListConnections(c *fiber.Ctx) error {
	accountID := c.Params("id")
	connections, err := h.repo.ListConnectionsByAccountID(c.Context(), accountID)
	if err != nil {
		return queryError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(connections)
}

// WithSalesSync wires the incremental sales sync and the Aditum EDI import. Without it,
// the sync and EDI endpoints answer 503.
func (h *ConnectionHandler) WithSalesSync(syncHandler *command.SyncAcquirerSalesHandler, ediHandler *command.ImportAditumEdiHandler) *ConnectionHandler {
	h.syncHandler = syncHandler
	h.ediHandler = ediHandler
	return h
}

// SyncConnection runs the same incremental sync as the background worker, right now.
func (h *ConnectionHandler) SyncConnection(c *fiber.Ctx) error {
	if h.syncHandler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "sales sync is not available (database or credentials encryptor not configured)",
		})
	}

	connID := c.Params("id")
	result, err := h.syncHandler.Execute(c.UserContext(), connID)
	if err != nil {
		h.logger.Errorf("connection %s: manual sales sync failed: %v", connID, err)
		status := fiber.StatusBadGateway
		switch {
		case errors.Is(err, command.ErrSyncConnectionNotFound):
			status = fiber.StatusNotFound
		case errors.Is(err, command.ErrSyncConnectionInactive):
			status = fiber.StatusUnprocessableEntity
		case errors.Is(err, command.ErrSyncAlreadyRunning):
			status = fiber.StatusConflict
		case result == nil:
			status = fiber.StatusInternalServerError
		}
		status, message := failure(c, err, status)
		body := fiber.Map{"error": message, "connection_id": connID}
		if result != nil {
			body["result"] = result
		}
		return c.Status(status).JSON(body)
	}

	resp := fiber.Map{
		"status":         "success",
		"connection_id":  result.ConnectionID,
		"sales_fetched":  result.Fetched,
		"sales_ingested": result.Ingested,
		"sales_skipped":  result.Skipped,
		"window_start":   result.Window.Start.Format(time.RFC3339),
		"window_end":     result.Window.End.Format(time.RFC3339),
	}
	if result.SyncedUntil != nil {
		resp["last_sync_at"] = result.SyncedUntil.Format(time.RFC3339)
	}
	return c.Status(fiber.StatusOK).JSON(resp)
}

// ImportAditumEdi applies an Aditum EDI 3.2 file to the connection. The file is sent as
// the raw request body, or as the "file" field of a multipart form.
func (h *ConnectionHandler) ImportAditumEdi(c *fiber.Ctx) error {
	if h.ediHandler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "EDI import is not available (database or credentials encryptor not configured)",
		})
	}

	connID := c.Params("id")
	fileName := "upload"
	var data []byte

	if fh, err := c.FormFile("file"); err == nil {
		fileName = fh.Filename
		f, err := fh.Open()
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "failed opening uploaded file: " + err.Error()})
		}
		defer f.Close()
		if data, err = io.ReadAll(f); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "failed reading uploaded file: " + err.Error()})
		}
	} else {
		data = c.Body()
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "empty EDI file"})
	}

	result, err := h.ediHandler.Execute(c.UserContext(), connID, fileName, bytes.NewReader(data))
	if err != nil {
		status := fiber.StatusInternalServerError
		switch {
		case errors.Is(err, command.ErrSyncConnectionNotFound):
			status = fiber.StatusNotFound
		case errors.Is(err, command.ErrEdiNotAditumConnection), errors.Is(err, command.ErrSyncConnectionInactive),
			errors.Is(err, command.ErrEdiInvalidFile), errors.Is(err, command.ErrEdiMerchantMismatch),
			errors.Is(err, command.ErrEdiHasErrors):
			status = fiber.StatusUnprocessableEntity
		}
		status, message := failure(c, err, status)
		body := fiber.Map{"error": message, "connection_id": connID}
		if result != nil {
			body["result"] = result
		}
		return c.Status(status).JSON(body)
	}

	return c.Status(fiber.StatusOK).JSON(result)
}
