package in

import (
	"context"
	"net/http"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

const saleA = "aaaaaaaa-0000-4000-8000-000000000009"

// salesRepoStub records what the handler asked for. saleA belongs to company A.
type salesRepoStub struct {
	company string
	filter  domain.SaleListFilter
	cursor  domain.SaleChangeCursor
}

func (s *salesRepoStub) ListSaleChanges(_ context.Context, cursor domain.SaleChangeCursor, _ int) ([]domain.SaleChange, error) {
	s.cursor = cursor
	return []domain.SaleChange{{SaleView: domain.SaleView{ID: saleA}, CompanyID: companyA}}, nil
}

func (s *salesRepoStub) ListAgenda(_ context.Context, companyID, connectionID string) ([]domain.AgendaEntry, error) {
	s.company, s.filter.ConnectionID = companyID, connectionID
	return []domain.AgendaEntry{}, nil
}

func (s *salesRepoStub) ListSales(_ context.Context, filter domain.SaleListFilter) ([]domain.SaleView, *domain.SalesTotals, error) {
	s.company, s.filter = filter.CompanyID, filter
	return []domain.SaleView{}, &domain.SalesTotals{}, nil
}

func (s *salesRepoStub) ReportLosses(context.Context, domain.SalesReportFilter) ([]domain.LossSlice, error) {
	return []domain.LossSlice{}, nil
}

func (s *salesRepoStub) ReportSales(_ context.Context, filter domain.SalesReportFilter) ([]domain.SalesSlice, error) {
	s.company = filter.CompanyID
	return []domain.SalesSlice{}, nil
}

func (s *salesRepoStub) GetSale(_ context.Context, companyID, id string) (*domain.SaleDetail, error) {
	if id != saleA || (companyID != "" && companyID != companyA) {
		return nil, domain.ErrSaleNotFound
	}
	return &domain.SaleDetail{SaleView: domain.SaleView{ID: id}}, nil
}

func salesApp(repo domain.SalesQueryRepository) *fiber.App {
	app := twoCompaniesApp(new(MockRepo))
	RegisterSalesRoutes(app, NewSalesHandler(repo))
	return app
}

func TestSalesRoutesAreLimitedToTheCompany(t *testing.T) {
	repo := &salesRepoStub{}
	app := salesApp(repo)
	for _, path := range []string{"/v1/agenda", "/v1/sales", "/v1/reports/sales"} {
		status, _ := call(t, app, http.MethodGet, path, "", "")
		assert.Equal(t, fiber.StatusUnauthorized, status, path)

		status, body := call(t, app, http.MethodGet, path, testGatewayToken, companyA)
		assert.Equal(t, fiber.StatusOK, status, path)
		assert.Contains(t, body, `"items":[]`, path)
		assert.Equal(t, companyA, repo.company, path)
	}

	for company, want := range map[string]int{companyA: fiber.StatusOK, companyB: fiber.StatusNotFound} {
		status, _ := call(t, app, http.MethodGet, "/v1/sales/"+saleA, testGatewayToken, company)
		assert.Equal(t, want, status, company)
	}
	status, _ := call(t, app, http.MethodGet, "/v1/sales/not-a-uuid", testGatewayToken, companyA)
	assert.Equal(t, fiber.StatusNotFound, status)
}

func TestListSalesFilters(t *testing.T) {
	repo := &salesRepoStub{}
	app := salesApp(repo)
	status, _ := call(t, app, http.MethodGet,
		"/v1/sales?connectionId="+connectionA+"&status=cancelled,CHARGEBACK&nsu=98&from=2026-12-01&to=2026-12-31&limit=20&offset=40", testGatewayToken, companyA)
	assert.Equal(t, fiber.StatusOK, status)
	assert.Equal(t, connectionA, repo.filter.ConnectionID)
	assert.Equal(t, []domain.SaleStatus{domain.SaleStatusCancelled, domain.SaleStatusChargeback}, repo.filter.Statuses)
	assert.Equal(t, "98", repo.filter.NSU)
	assert.Equal(t, "2026-12-01", repo.filter.From.Format("2006-01-02"))
	assert.Equal(t, "2026-12-31", repo.filter.To.Format("2006-01-02"))
	assert.Equal(t, 20, repo.filter.Limit)
	assert.Equal(t, 40, repo.filter.Offset)

	for _, q := range []string{"connectionId=x", "status=PAID", "from=01/12/2026", "limit=-1", "offset=abc"} {
		status, _ := call(t, app, http.MethodGet, "/v1/sales?"+q, testGatewayToken, companyA)
		assert.Equal(t, fiber.StatusBadRequest, status, q)
	}
}

func TestSaleChangesAreOnlyForInternalServices(t *testing.T) {
	repo := &salesRepoStub{}
	app := salesApp(repo)
	const path = "/v1/internal/sales/changes"
	for _, token := range []string{"", testGatewayToken} {
		status, _ := call(t, app, http.MethodGet, path, token, companyA)
		assert.Equal(t, fiber.StatusUnauthorized, status)
	}

	status, body := call(t, app, http.MethodGet, path+"?since=2026-12-23T10:00:00.123456Z&afterId="+saleA, "s3cret", "")
	assert.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"companyId":"`+companyA+`"`)
	assert.Equal(t, 123456000, repo.cursor.Since.Nanosecond())
	assert.Equal(t, saleA, repo.cursor.AfterID)

	for _, q := range []string{"since=yesterday", "afterId=1"} {
		status, _ := call(t, app, http.MethodGet, path+"?"+q, "s3cret", "")
		assert.Equal(t, fiber.StatusBadRequest, status, q)
	}
}

func TestSalesRoutesWithoutDatabase(t *testing.T) {
	status, _ := call(t, salesApp(nil), http.MethodGet, "/v1/sales", testGatewayToken, companyA)
	assert.Equal(t, fiber.StatusServiceUnavailable, status)
}
