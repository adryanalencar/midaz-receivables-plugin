package in

import (
	"errors"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// SaleReversalHandler exposes manual cancellation and chargeback of a sale, for acquirers or cases that do
// not arrive by webhook (e.g. a chargeback notice read in the acquirer portal).
type SaleReversalHandler struct {
	cfg            *bootstrap.Config
	reverseHandler *command.ReverseAcquirerSaleHandler
}

func NewSaleReversalHandler(cfg *bootstrap.Config, reverseHandler *command.ReverseAcquirerSaleHandler) *SaleReversalHandler {
	return &SaleReversalHandler{cfg: cfg, reverseHandler: reverseHandler}
}

type saleReversalRequest struct {
	Reason             string `json:"reason"`
	InstallmentNumbers []int  `json:"installmentNumbers"`
	FeeReturned        *bool  `json:"feeReturned"`
}

// CancelSale handles POST /v1/connections/:id/sales/:nsu/cancel.
func (h *SaleReversalHandler) CancelSale(c *fiber.Ctx) error {
	return h.reverse(c, domain.ReversalKindCancellation)
}

// ChargebackSale handles POST /v1/connections/:id/sales/:nsu/chargeback.
func (h *SaleReversalHandler) ChargebackSale(c *fiber.Ctx) error {
	return h.reverse(c, domain.ReversalKindChargeback)
}

func (h *SaleReversalHandler) reverse(c *fiber.Ctx, kind domain.ReversalKind) error {
	if h.reverseHandler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "sale reversal is not available (database not connected)",
		})
	}

	var req saleReversalRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}
	}

	results, err := h.reverseHandler.Execute(c.Context(), command.ReverseAcquirerSaleInput{
		OrganizationID:     h.cfg.MidazOrganizationID,
		LedgerID:           h.cfg.MidazLedgerID,
		ConnectionID:       c.Params("id"),
		NSU:                c.Params("nsu"),
		Kind:               kind,
		Reason:             req.Reason,
		InstallmentNumbers: req.InstallmentNumbers,
		FeeReturned:        req.FeeReturned,
	})
	switch {
	case errors.Is(err, command.ErrReverseSaleNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, command.ErrReverseUnknownInstallmt), errors.Is(err, command.ErrReverseMissingSale):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		status, message := failure(c, err, fiber.StatusInternalServerError)
		return c.Status(status).JSON(fiber.Map{
			"error":        message,
			"installments": results,
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"kind":         kind,
		"installments": results,
	})
}

// SetFeeReturned handles PUT /v1/connections/:id/sales/:nsu/fee-returned, for a sale already undone.
func (h *SaleReversalHandler) SetFeeReturned(c *fiber.Ctx) error {
	if h.reverseHandler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "sale reversal is not available (database not connected)"})
	}
	var req struct {
		Returned *bool `json:"returned"`
	}
	if err := c.BodyParser(&req); err != nil || req.Returned == nil {
		return badRequest(c, "returned must be true or false")
	}
	err := h.reverseHandler.SetFeeReturned(c.Context(), c.Params("id"), c.Params("nsu"), *req.Returned)
	switch {
	case errors.Is(err, command.ErrReverseSaleNotFound):
		return notFound(c, err.Error())
	case errors.Is(err, command.ErrReverseDebitTaken), errors.Is(err, command.ErrReverseNothingUndone):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	case err != nil:
		return queryError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// RegisterSaleReversalRoutes adds the manual cancellation / chargeback routes to the app.
func RegisterSaleReversalRoutes(app *fiber.App, handler *SaleReversalHandler) {
	if app == nil || handler == nil {
		return
	}
	app.Post("/v1/connections/:id/sales/:nsu/cancel", handler.CancelSale)
	app.Post("/v1/connections/:id/sales/:nsu/chargeback", handler.ChargebackSale)
	app.Put("/v1/connections/:id/sales/:nsu/fee-returned", handler.SetFeeReturned)
}
