package in

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// SalesHandler serves the receivables screens: what is to be paid by day, and the sales behind it.
type SalesHandler struct {
	repo domain.SalesQueryRepository
}

// NewSalesHandler creates the handler. repo is nil when the database is unavailable.
func NewSalesHandler(repo domain.SalesQueryRepository) *SalesHandler {
	return &SalesHandler{repo: repo}
}

// RegisterSalesRoutes adds the routes to the app.
func RegisterSalesRoutes(app *fiber.App, h *SalesHandler) {
	app.Get("/v1/internal/sales/changes", h.ready, h.ListSaleChanges) // the router guards /v1/internal
	app.Get("/v1/agenda", h.ready, h.ListAgenda)
	app.Get("/v1/sales", h.ready, h.ListSales)
	app.Get("/v1/sales/:id", h.ready, h.GetSale)
	app.Get("/v1/reports/sales", h.ready, h.ReportSales)
	app.Get("/v1/reports/losses", h.ready, h.ReportLosses)
}

func (h *SalesHandler) ready(c *fiber.Ctx) error {
	if h.repo == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database repository is not available"})
	}
	return c.Next()
}

func badRequest(c *fiber.Ctx, message string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": message})
}

// ListAgenda returns the unpaid installments by expected day and connection. Query params: connectionId.
func (h *SalesHandler) ListAgenda(c *fiber.Ctx) error {
	connectionID, ok := queryUUID(c, "connectionId")
	if !ok {
		return badRequest(c, "connectionId must be a UUID")
	}
	items, err := h.repo.ListAgenda(c.Context(), callerCompany(c), connectionID)
	if err != nil {
		return queryError(c, err)
	}
	return c.JSON(fiber.Map{"items": items, "count": len(items)})
}

// ListSales returns one page of sales, newest first.
// Query params: connectionId, status (one or more, comma separated), nsu, from, to, reversedFrom, reversedTo (YYYY-MM-DD), limit, offset.
func (h *SalesHandler) ListSales(c *fiber.Ctx) error {
	filter := domain.SaleListFilter{CompanyID: callerCompany(c), NSU: strings.TrimSpace(c.Query("nsu"))}

	var ok bool
	if filter.ConnectionID, ok = queryUUID(c, "connectionId"); !ok {
		return badRequest(c, "connectionId must be a UUID")
	}
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		for _, value := range strings.Split(raw, ",") {
			status := domain.SaleStatus(strings.ToUpper(strings.TrimSpace(value)))
			if !status.Valid() {
				return badRequest(c, "unknown status "+value)
			}
			filter.Statuses = append(filter.Statuses, status)
		}
	}
	if name := queryDays(c, map[string]**time.Time{"from": &filter.From, "to": &filter.To,
		"reversedFrom": &filter.ReversedFrom, "reversedTo": &filter.ReversedTo}); name != "" {
		return badRequest(c, name+" must be YYYY-MM-DD")
	}
	for name, target := range map[string]*int{"limit": &filter.Limit, "offset": &filter.Offset} {
		if raw := c.Query(name); raw != "" {
			n, err := strconv.ParseUint(raw, 10, 31)
			if err != nil {
				return badRequest(c, name+" must be a non-negative integer")
			}
			*target = int(n)
		}
	}

	items, totals, err := h.repo.ListSales(c.Context(), filter)
	if err != nil {
		return queryError(c, err)
	}
	return c.JSON(fiber.Map{"items": items, "count": len(items), "total": totals.Count, "totals": totals})
}

// ReportSales returns the sales summed by month, connection and kind, with the fee charged and the agreed one.
// Query params: connectionId, from, to (YYYY-MM-DD).
func (h *SalesHandler) ReportSales(c *fiber.Ctx) error {
	return report(c, h.repo.ReportSales)
}

// ReportLosses returns the sales undone summed by month, connection and reason, with the fees lost.
// Query params: connectionId, from, to (YYYY-MM-DD, of the day they were undone).
func (h *SalesHandler) ReportLosses(c *fiber.Ctx) error {
	return report(c, h.repo.ReportLosses)
}

func report[T any](c *fiber.Ctx, read func(context.Context, domain.SalesReportFilter) ([]T, error)) error {
	filter := domain.SalesReportFilter{CompanyID: callerCompany(c)}
	var ok bool
	if filter.ConnectionID, ok = queryUUID(c, "connectionId"); !ok {
		return badRequest(c, "connectionId must be a UUID")
	}
	if name := queryDays(c, map[string]**time.Time{"from": &filter.From, "to": &filter.To}); name != "" {
		return badRequest(c, name+" must be YYYY-MM-DD")
	}
	items, err := read(c.Context(), filter)
	if err != nil {
		return queryError(c, err)
	}
	return c.JSON(fiber.Map{"items": items})
}

// ListSaleChanges returns the sales of every company that changed after a position, oldest change first.
// Query params: since (RFC 3339) and afterId, both from the last sale received; limit.
func (h *SalesHandler) ListSaleChanges(c *fiber.Ctx) error {
	var cursor domain.SaleChangeCursor
	if raw := c.Query("since"); raw != "" {
		since, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return badRequest(c, "since must be an RFC 3339 time")
		}
		cursor.Since = since
	}
	var ok bool
	if cursor.AfterID, ok = queryUUID(c, "afterId"); !ok {
		return badRequest(c, "afterId must be a UUID")
	}
	items, err := h.repo.ListSaleChanges(c.Context(), cursor, c.QueryInt("limit"))
	if err != nil {
		return queryError(c, err)
	}
	return c.JSON(fiber.Map{"items": items, "count": len(items)})
}

// GetSale returns a sale with its installments.
func (h *SalesHandler) GetSale(c *fiber.Ctx) error {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": domain.ErrSaleNotFound.Error()})
	}
	sale, err := h.repo.GetSale(c.Context(), callerCompany(c), id)
	if errors.Is(err, domain.ErrSaleNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return queryError(c, err)
	}
	return c.JSON(sale)
}

// queryDays reads optional days, and returns the name of one that is not a day.
func queryDays(c *fiber.Ctx, targets map[string]**time.Time) string {
	for name, target := range targets {
		if raw := strings.TrimSpace(c.Query(name)); raw != "" {
			day, err := time.Parse("2006-01-02", raw)
			if err != nil {
				return name
			}
			*target = &day
		}
	}
	return ""
}

// queryUUID returns an optional UUID parameter, and false when it is not one.
func queryUUID(c *fiber.Ctx, name string) (string, bool) {
	value := strings.TrimSpace(c.Query(name))
	if value == "" {
		return "", true
	}
	id, err := uuid.Parse(value)
	return id.String(), err == nil
}

// queryInstallmentStatus returns the optional status parameter, and false when there is no such status.
func queryInstallmentStatus(c *fiber.Ctx) (*domain.InstallmentStatus, bool) {
	value := strings.TrimSpace(c.Query("status"))
	if value == "" {
		return nil, true
	}
	status := domain.InstallmentStatus(strings.ToUpper(value))
	return &status, status.Valid()
}
