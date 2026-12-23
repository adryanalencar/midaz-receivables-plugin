package in

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// SettlementHandler exposes what the external reconciler needs from this plugin:
// the expected installments (to compare against bank deposits) and the settlement
// posting once a deposit has been paired with receivables.
type SettlementHandler struct {
	cfg           *bootstrap.Config
	repo          domain.IReceivablesRepository
	settleHandler *command.SettleMatchedReceivableHandler
}

func NewSettlementHandler(
	cfg *bootstrap.Config,
	repo domain.IReceivablesRepository,
	settleHandler *command.SettleMatchedReceivableHandler,
) *SettlementHandler {
	return &SettlementHandler{
		cfg:           cfg,
		repo:          repo,
		settleHandler: settleHandler,
	}
}

// ListInstallments returns installments across all receivables accounts.
// Query params: accountId, connectionId, status, acquirer, from, to (YYYY-MM-DD), limit, offset.
func (h *SettlementHandler) ListInstallments(c *fiber.Ctx) error {
	if h.repo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "database repository is not available",
		})
	}

	filter := domain.CalendarFilter{
		CompanyID:            callerCompany(c),
		ReceivablesAccountID: strings.TrimSpace(c.Query("accountId")),
	}

	connectionID, ok := queryUUID(c, "connectionId")
	if !ok {
		return badRequest(c, "connectionId must be a UUID")
	}
	filter.ConnectionID = connectionID

	if v := strings.TrimSpace(c.Query("status")); v != "" {
		status := domain.InstallmentStatus(strings.ToUpper(v))
		filter.Status = &status
	}
	if v := strings.TrimSpace(c.Query("acquirer")); v != "" {
		acquirer := domain.AcquirerType(strings.ToUpper(v))
		filter.Acquirer = &acquirer
	}
	if v := strings.TrimSpace(c.Query("from")); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "from must be YYYY-MM-DD"})
		}
		filter.StartDate = &t
	}
	if v := strings.TrimSpace(c.Query("to")); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "to must be YYYY-MM-DD"})
		}
		filter.EndDate = &t
	}
	filter.Limit, _ = strconv.Atoi(c.Query("limit"))
	filter.Offset, _ = strconv.Atoi(c.Query("offset"))

	items, err := h.repo.GetReceivablesCalendar(c.Context(), filter)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if items == nil {
		items = []domain.Installment{}
	}

	type installmentView struct {
		domain.Installment
		ReceivableCode string `json:"receivableCode"`
	}
	views := make([]installmentView, 0, len(items))
	for i := range items {
		views = append(views, installmentView{Installment: items[i], ReceivableCode: items[i].DeterministicReceivableCode()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"items": views,
		"count": len(views),
	})
}

// SettleDeposit posts a bank deposit in Midaz with the matched receivables as its source.
// Called by the external reconciler (protected by RequireInternalToken).
func (h *SettlementHandler) SettleDeposit(c *fiber.Ctx) error {
	if h.settleHandler == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "settlement service is not available",
		})
	}

	var input command.SettleMatchedReceivableInput
	if err := c.BodyParser(&input); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body JSON"})
	}

	if strings.TrimSpace(input.BankTransactionID) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "bankTransactionId is required"})
	}
	if len(input.Items) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "items must contain at least one receivable"})
	}

	if input.OrganizationID == "" {
		input.OrganizationID = h.cfg.MidazOrganizationID
	}
	if input.LedgerID == "" {
		input.LedgerID = h.cfg.MidazLedgerID
	}

	// 409: decide again, repeating cannot work. 502: temporary failure, repeat the same request.
	result, err := h.settleHandler.Settle(c.Context(), input)
	if err != nil {
		status := fiber.StatusBadGateway
		if errors.Is(err, command.ErrSettlementConflict) {
			status = fiber.StatusConflict
		}
		return c.Status(status).JSON(fiber.Map{"error": err.Error(), "settlement": result})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status":            "settled",
		"bankTransactionId": input.BankTransactionID,
		"reconciliationId":  input.ReconciliationID,
		"receivablesCount":  len(input.Items),
		"settlement":        result,
	})
}
