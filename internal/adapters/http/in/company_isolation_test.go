package in

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/query"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	testGatewayToken = "gateway-token"

	companyA = "aaaaaaaa-0000-4000-8000-000000000001"
	companyB = "bbbbbbbb-0000-4000-8000-000000000001"

	accountA   = "aaaaaaaa-0000-4000-8000-000000000002"
	accountB   = "bbbbbbbb-0000-4000-8000-000000000002"
	accountOld = "cccccccc-0000-4000-8000-000000000002" // created before companies existed

	connectionA = "aaaaaaaa-0000-4000-8000-000000000003"
	connectionB = "bbbbbbbb-0000-4000-8000-000000000003"
)

// twoCompaniesApp has one account and one connection per company. Handlers that are not wired answer
// 503, which proves the request got past the ownership check.
func twoCompaniesApp(repo *MockRepo) *fiber.App {
	cfg := &bootstrap.Config{}
	for id, company := range map[string]string{accountA: companyA, accountB: companyB, accountOld: ""} {
		repo.On("FindReceivablesAccountByID", mock.Anything, id).Return(&domain.ReceivablesAccount{ID: id, CompanyID: company}, nil)
	}
	repo.On("FindReceivablesAccountByID", mock.Anything, mock.Anything).Return(nil, domain.ErrAccountNotFound)
	for id, account := range map[string]string{connectionA: accountA, connectionB: accountB} {
		repo.On("FindAcquirerConnectionByID", mock.Anything, id).Return(&domain.AcquirerConnection{ID: id, ReceivablesAccountID: account}, nil)
	}
	repo.On("FindAcquirerConnectionByID", mock.Anything, mock.Anything).Return(nil, domain.ErrConnectionNotFound)
	repo.On("ListConnectionsByAccountID", mock.Anything, mock.Anything).Return([]domain.AcquirerConnection{}, nil)

	app := NewRouter(
		NewManifestHandler(cfg),
		NewAccountHandler(cfg, repo, nil, query.NewGetCalendarHandler(repo), nil),
		NewConnectionHandler(cfg, repo, nil, nil, nil, nil),
		NewSettlementHandler(cfg, repo, nil),
		nil, "s3cret", testGatewayToken,
	)
	RegisterSaleReversalRoutes(app, NewSaleReversalHandler(cfg, nil))
	return app
}

func call(t *testing.T, app *fiber.App, method, path, token, company string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if company != "" {
		req.Header.Set(headerCompanyID, company)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var raw json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	return resp.StatusCode, string(raw)
}

func TestCompanyIsolation_ResourceRoutes(t *testing.T) {
	repo := new(MockRepo)
	app := twoCompaniesApp(repo)
	repo.On("GetReceivablesCalendar", mock.Anything, mock.Anything).Return([]domain.Installment{}, nil)

	routes := []struct {
		method, path string // %s is the account or connection
		connection   bool
		own          int
	}{
		{"GET", "/v1/accounts/receivables/%s", false, http.StatusOK},
		{"GET", "/v1/accounts/receivables/%s/connections", false, http.StatusOK},
		{"GET", "/v1/accounts/receivables/%s/calendar", false, http.StatusOK},
		{"POST", "/v1/connections/%s/sync", true, http.StatusServiceUnavailable},
		{"PUT", "/v1/connections/%s/secret", true, http.StatusServiceUnavailable},
		{"DELETE", "/v1/connections/%s", true, http.StatusServiceUnavailable},
		{"PUT", "/v1/connections/%s/rates", true, http.StatusBadRequest},         // no rates in the body
		{"PUT", "/v1/connections/%s/reversal-rule", true, http.StatusBadRequest}, // no answers in the body
		{"POST", "/v1/connections/%s/edi", true, http.StatusServiceUnavailable},
		{"POST", "/v1/connections/%s/sales/NSU1/cancel", true, http.StatusServiceUnavailable},
		{"POST", "/v1/connections/%s/sales/NSU1/chargeback", true, http.StatusServiceUnavailable},
		{"PUT", "/v1/connections/%s/sales/NSU1/fee-returned", true, http.StatusServiceUnavailable},
	}
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			idA, idB := accountA, accountB
			if r.connection {
				idA, idB = connectionA, connectionB
			}
			at := func(id string) string { return strings.Replace(r.path, "%s", id, 1) }

			status, _ := call(t, app, r.method, at(idA), testGatewayToken, companyA)
			assert.Equal(t, r.own, status, "own resource")
			for name, id := range map[string]string{
				"other company": idB, "account without company": accountOld,
				"missing": "dddddddd-0000-4000-8000-000000000009", "not a uuid": "1",
			} {
				status, _ = call(t, app, r.method, at(id), testGatewayToken, companyA)
				assert.Equal(t, http.StatusNotFound, status, name)
			}
			status, _ = call(t, app, r.method, at(idB), "s3cret", "")
			assert.Equal(t, r.own, status, "internal service sees every company")
			status, _ = call(t, app, r.method, at(idA), "", companyA)
			assert.Equal(t, http.StatusUnauthorized, status, "no token")
		})
	}

	t.Run("connection list is limited to the company", func(t *testing.T) {
		repo.On("ListConnectionOverviews", mock.Anything, companyA).Return([]domain.ConnectionOverview{{}}, nil)
		repo.On("ListConnectionOverviews", mock.Anything, "").Return([]domain.ConnectionOverview{{}, {}}, nil)
		_, body := call(t, app, "GET", "/v1/connections", testGatewayToken, companyA)
		assert.Contains(t, body, `"count":1`)
		_, body = call(t, app, "GET", "/v1/connections", "s3cret", companyA)
		assert.Contains(t, body, `"count":2`)
	})

	t.Run("cannot create a connection in another company's account", func(t *testing.T) {
		status, _ := call(t, app, "POST", "/v1/accounts/receivables/"+accountB+"/connections", testGatewayToken, companyA)
		assert.Equal(t, http.StatusNotFound, status)
	})
}

func TestCompanyIsolation_Lists(t *testing.T) {
	repo := new(MockRepo)
	app := twoCompaniesApp(repo)
	repo.On("ListReceivablesAccounts", mock.Anything, companyA).Return([]domain.ReceivablesAccount(nil), nil).Once()
	repo.On("ListReceivablesAccounts", mock.Anything, "").Return([]domain.ReceivablesAccount{{ID: accountB}}, nil).Once()
	repo.On("GetReceivablesCalendar", mock.Anything, domain.CalendarFilter{CompanyID: companyA, ReceivablesAccountID: accountB}).
		Return([]domain.Installment{}, nil).Once()

	status, body := call(t, app, "GET", "/v1/accounts/receivables", testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "[]", body)

	// The trailing slash is how the reconciler calls it. The company header means nothing without the gateway token.
	status, body = call(t, app, "GET", "/v1/accounts/receivables/", "s3cret", companyA)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, accountB)

	status, _ = call(t, app, "GET", "/v1/installments?accountId="+accountB, testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	repo.AssertNumberOfCalls(t, "ListReceivablesAccounts", 2)
	repo.AssertNumberOfCalls(t, "GetReceivablesCalendar", 1)
}

func TestRequireCaller(t *testing.T) {
	app := twoCompaniesApp(new(MockRepo))
	path := "/v1/accounts/receivables/" + accountA

	for name, tc := range map[string]struct {
		token, company string
		want           int
	}{
		"no token":                {"", companyA, http.StatusUnauthorized},
		"wrong token":             {"wrong", companyA, http.StatusUnauthorized},
		"gateway without company": {testGatewayToken, "", http.StatusBadRequest},
		"gateway invalid company": {testGatewayToken, "x", http.StatusBadRequest},
		"gateway other casing":    {testGatewayToken, strings.ToUpper(companyA), http.StatusOK},
	} {
		status, _ := call(t, app, "GET", path, tc.token, tc.company)
		assert.Equal(t, tc.want, status, name)
	}

	status, _ := call(t, app, "POST", "/v1/internal/settlements", testGatewayToken, companyA)
	assert.Equal(t, http.StatusUnauthorized, status, "the gateway token does not open the internal API")

	cfg := &bootstrap.Config{}
	closed := NewRouter(NewManifestHandler(cfg), NewAccountHandler(cfg, new(MockRepo), nil, nil, nil),
		NewConnectionHandler(cfg, new(MockRepo), nil, nil, nil, nil), nil, nil, "", "")
	status, _ = call(t, closed, "GET", path, "", companyA)
	assert.Equal(t, http.StatusUnauthorized, status, "no configured token means closed")
}
