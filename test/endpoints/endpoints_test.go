package endpoints

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rates = `"agreedRates":[{"paymentMethod":"PIX","installmentsFrom":1,"installmentsTo":1,"rate":"1"},{"paymentMethod":"CREDIT_CARD","cardBrand":"VISA","installmentsFrom":1,"installmentsTo":12,"rate":"3"}]`

// shop is a company with a wallet and one connection of each acquirer.
type shop struct {
	*env
	company, account       string
	sumup, pagbank, aditum string
}

func (e *env) shop() *shop {
	e.t.Helper()
	s := &shop{env: e, company: uuid.NewString()}
	e.mu.Lock()
	for _, alias := range []string{"mother", "bank"} {
		id := uuid.NewString()
		e.accounts[id] = map[string]any{"id": id, "alias": "@" + alias + s.company[:8], "metadata": map[string]any{"arcv_company_id": s.company, "arcv_role": "mother_account"}}
	}
	e.mu.Unlock()
	s.account = field(e.call(s.company, "POST", "/v1/accounts/receivables",
		quoted(`{"alias":"loja_%[1]s","name":"Loja","motherAccountAlias":"@mother%[1]s","defaultCheckingAccountAlias":"@bank%[1]s"}`, s.company[:8]), 201), "id")
	s.sumup = s.connect("SUMUP", quoted(`"api_key":%q,"webhook_secret":%q`, acquirerKey, webhookSecret))
	s.pagbank = s.connect("PAGBANK", quoted(`"token":%q`, acquirerKey))
	s.aditum = s.connect("ADITUM", quoted(`"merchant_code":"1","token":%q`, acquirerKey))
	return s
}

func (s *shop) connect(acquirer, credentials string) string {
	s.t.Helper()
	return field(s.call(s.company, "POST", "/v1/accounts/receivables/"+s.account+"/connections",
		quoted(`{"acquirer":%q,"credentials":{%s},%s}`, acquirer, credentials, rates), 201), "id")
}

func transaction(nsu, status string) map[string]any {
	return map[string]any{"id": "id-" + nsu, "transaction_code": nsu, "amount": 100, "fee_amount": 3, "net_amount": 97, "currency": "BRL",
		"timestamp": time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339), "status": status, "payment_type": "POS", "process_as": "CREDIT",
		"installments_count": 1, "card": map[string]any{"type": "VISA"}}
}

func (s *shop) sync() any {
	s.t.Helper()
	return s.call(s.company, "POST", "/v1/connections/"+s.sumup+"/sync", "", 200)
}

func items(answer any) []any {
	list, _ := answer.(map[string]any)["items"].([]any)
	return list
}

// TestEveryRouteWorks goes through what a merchant does and fails when a route was left out.
func TestEveryRouteWorks(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/health", "/ready", "/api/manifest"} {
		e.call("", "GET", path, "", 200)
	}
	s := e.shop()
	account, sumup := "/v1/accounts/receivables/"+s.account, "/v1/connections/"+s.sumup

	require.Len(t, e.call(s.company, "GET", "/v1/accounts/receivables", "", 200), 1)
	require.Equal(t, s.account, field(e.call(s.company, "GET", account, "", 200), "id"))
	require.Len(t, e.call(s.company, "GET", account+"/connections", "", 200), 3)
	require.Len(t, items(e.call(s.company, "GET", "/v1/connections", "", 200)), 3)

	for _, nsu := range []string{"S1", "S2", "S3"} {
		e.sales = append(e.sales, transaction(nsu, "SUCCESSFUL"))
	}
	require.EqualValues(t, 3, s.sync().(map[string]any)["sales_ingested"])

	require.NotEmpty(t, e.call(s.company, "GET", account+"/calendar?status=pending_settlement&acquirer=sumup", "", 200))
	require.NotEmpty(t, items(e.call(s.company, "GET", "/v1/agenda?connectionId="+s.sumup, "", 200)))
	sales := items(e.call(s.company, "GET", "/v1/sales?status=OPEN&limit=2", "", 200))
	require.Len(t, sales, 2)
	sale := e.call(s.company, "GET", "/v1/sales/"+field(sales[0], "id"), "", 200)
	require.Len(t, sale.(map[string]any)["installments"], 1)
	require.Len(t, items(e.call("", "GET", "/v1/internal/sales/changes?limit=10", "", 200)), 3)

	report := items(e.call(s.company, "GET", "/v1/reports/sales?connectionId="+s.sumup+"&from=2020-01-01", "", 200))
	require.Len(t, report, 1)
	kind := report[0].(map[string]any)
	require.EqualValues(t, []any{3.0, "300", "9", "9", false}, []any{kind["count"], kind["grossAmount"], kind["feeAmount"], kind["agreedFeeAmount"], kind["feeEstimated"]})

	e.call(s.company, "POST", sumup+"/sales/S1/cancel", `{"reason":"desistência"}`, 200)
	e.call(s.company, "POST", sumup+"/sales/S2/chargeback", "", 200)
	kind = items(e.call(s.company, "GET", "/v1/reports/sales", "", 200))[0].(map[string]any)
	require.EqualValues(t, []any{1.0, "100", 2.0, "200"}, []any{kind["count"], kind["grossAmount"], kind["reversedCount"], kind["reversedAmount"]})
	require.Empty(t, items(e.call(s.company, "GET", "/v1/reports/sales?to=2020-01-01", "", 200)))
	left := items(e.call(s.company, "GET", "/v1/installments?status=PENDING_SETTLEMENT&connectionId="+s.sumup, "", 200))
	require.Len(t, left, 1)
	settlement := quoted(`{"bankTransactionId":"BANK-1","reconciliationId":%q,"totalDepositAmount":"97","settlementDate":%q,"items":[{"receivableCode":%q}]}`,
		uuid.NewString(), time.Now().UTC().Format(time.RFC3339), field(left[0], "receivableCode"))
	e.call("", "POST", "/v1/internal/settlements", settlement, 200)
	e.call("", "POST", "/v1/internal/settlements", settlement, 200) // repeating is safe
	require.Empty(t, items(e.call(s.company, "GET", "/v1/installments?status=PENDING_SETTLEMENT&connectionId="+s.sumup, "", 200)))

	// A sale undone after its deposit owes what the buyer got back plus the fee the acquirer kept, once.
	e.call(s.company, "PUT", sumup+"/reversal-rule", `{"cancellation":"NEVER","chargeback":"BEFORE_DEPOSIT"}`, 204)
	rule := items(e.call(s.company, "GET", "/v1/connections", "", 200))[0].(map[string]any)["reversalRule"]
	require.Equal(t, map[string]any{"cancellation": "NEVER", "chargeback": "BEFORE_DEPOSIT"}, rule)
	losses := func(status string) []any {
		t.Helper()
		for _, item := range items(e.call(s.company, "GET", "/v1/reports/losses?connectionId="+s.sumup+"&from=2020-01-01", "", 200)) {
			if loss := item.(map[string]any); loss["status"] == status {
				return []any{loss["count"], loss["reversedAmount"], loss["lostFee"], loss["pendingDebit"]}
			}
		}
		return nil
	}
	require.EqualValues(t, []any{1.0, "100", "0", "0"}, losses("CANCELLED"), "S1 was undone before its deposit")
	e.call(s.company, "POST", sumup+"/sales/S3/cancel", "", 200)
	require.EqualValues(t, []any{2.0, "200", "3", "100"}, losses("CANCELLED"))
	e.call(s.company, "PUT", sumup+"/sales/S3/fee-returned", `{"returned":true}`, 204)
	require.EqualValues(t, []any{2.0, "200", "0", "97"}, losses("CANCELLED"))
	e.call(s.company, "PUT", sumup+"/sales/S3/fee-returned", `{"returned":false}`, 204)
	require.Len(t, items(e.call(s.company, "GET", "/v1/sales?reversedFrom=2020-01-01", "", 200)), 3)
	require.Empty(t, items(e.call(s.company, "GET", "/v1/sales?reversedTo=2020-01-01", "", 200)))

	e.sales = append(e.sales, transaction("S4", "SUCCESSFUL"), transaction("S5", "SUCCESSFUL"))
	s.sync()
	var paid []string
	for _, item := range items(e.call(s.company, "GET", "/v1/installments?status=PENDING_SETTLEMENT&connectionId="+s.sumup, "", 200)) {
		paid = append(paid, quoted(`{"receivableCode":%q}`, field(item, "receivableCode")))
	}
	require.Len(t, paid, 2)
	netted := func(deposit, debit string) string {
		return quoted(`{"bankTransactionId":"BANK-2","reconciliationId":"R2","totalDepositAmount":%q,"settlementDate":"2026-12-20T00:00:00Z","items":[%s],
			"deductions":[{"feeType":"CHARGEBACK","chargedBy":"SUMUP","description":"S3","amount":%q,"receivableCode":%q}]}`, deposit, strings.Join(paid, ","), debit, field(left[0], "receivableCode"))
	}
	e.call("", "POST", "/v1/internal/settlements", netted("97", "97"), 409) // not what it owes
	e.call("", "POST", "/v1/internal/settlements", netted("94", "100"), 200)
	e.call("", "POST", "/v1/internal/settlements", netted("94", "100"), 200)
	require.EqualValues(t, []any{2.0, "200", "3", "0"}, losses("CANCELLED"))
	e.call(s.company, "PUT", sumup+"/sales/S3/fee-returned", `{"returned":true}`, 409)

	hook := func(acquirer, id, body string, headers map[string]string) {
		t.Helper()
		e.with(request{method: "POST", path: "/v1/webhooks/" + acquirer + "/" + id, body: body, headers: headers}, 200)
	}
	sold := `{"id":"id-W1","transaction_code":"W1","amount":10,"fee_amount":1,"net_amount":9,"timestamp":"2026-12-01T10:00:00Z","status":"SUCCESSFUL","installments_count":1}`
	hook("sumup", s.sumup, sold, map[string]string{"X-Payload-Signature": signed(sold)})
	charge := `{"id":"CHAR_1","status":"PAID","created_at":"2026-12-01T10:00:00Z","amount":{"value":1000,"currency":"BRL"},"payment_method":{"type":"PIX"}}`
	hook("pagbank", s.pagbank, charge, map[string]string{"X-Authenticity-Token": digest(acquirerKey + "-" + charge)})
	hook("aditum", s.aditum, `{"Id":"A1","ChargeStatus":"Captured","Amount":1000,"Nsu":"A1","Transactions":[{"Nsu":"A1","Amount":1000,"PaymentType":"pix","TransactionStatus":"Captured"}]}`,
		map[string]string{"Authorization": basic(acquirerKey)})

	e.call(s.company, "PUT", sumup+"/rates", strings.Replace(`{`+rates+`}`, "agreedRates", "rates", 1), 204)
	e.call(s.company, "PUT", sumup+"/secret", quoted(`{"secret":%q}`, acquirerKey), 204)
	e.with(request{method: "POST", path: "/v1/connections/" + s.aditum + "/edi", company: s.company, body: ediFile()}, 200)
	e.call(s.company, "DELETE", sumup, "", 204)

	for _, route := range e.routes() {
		assert.True(t, e.called[route], "no successful call to %s", route)
	}
}

// ediFile has no sales, which is what a day without sales looks like.
func ediFile() string {
	return "A0" + "000000" + "20260320" + "120000" + "000001" + strings.Repeat(" ", 30) + "0001" + "000000001" + "1" + "000001\n"
}

func TestRoutesRefuseWhatIsNotTheirs(t *testing.T) {
	e := newEnv(t)
	s, other := e.shop(), e.shop()
	e.sales = append(e.sales, transaction("S1", "SUCCESSFUL"))
	s.sync()
	sale := field(items(e.call(s.company, "GET", "/v1/sales", "", 200))[0], "id")
	ids := map[string]string{"/v1/accounts/": s.account, "/v1/connections/": s.sumup, "/v1/sales/": sale}

	for _, route := range e.routes() {
		method, pattern, _ := strings.Cut(route, " ")
		if !strings.HasPrefix(pattern, "/v1/") || strings.HasPrefix(pattern, "/v1/webhooks/") {
			continue
		}
		path := strings.ReplaceAll(pattern, ":nsu", "S1")
		for prefix, id := range ids {
			if strings.HasPrefix(path, prefix) {
				path = strings.ReplaceAll(path, ":id", id)
			}
		}
		status, _ := e.send(request{method: method, path: path, body: "{}", headers: map[string]string{"Authorization": "Bearer nope"}})
		assert.Equal(t, http.StatusUnauthorized, status, "%s without a token", route)
		if strings.HasPrefix(pattern, "/v1/internal/") {
			status, _ = e.send(request{method: method, path: path, body: "{}", company: s.company})
			assert.Equal(t, http.StatusUnauthorized, status, "%s with the gateway token", route)
		} else if path != pattern {
			status, body := e.send(request{method: method, path: path, body: "{}", company: other.company})
			assert.Equal(t, http.StatusNotFound, status, "%s of another company: %s", route, body)
		}
	}
	assert.Empty(t, items(e.call(other.company, "GET", "/v1/sales", "", 200)))
	assert.Empty(t, items(e.call(other.company, "GET", "/v1/agenda", "", 200)))
	assert.Empty(t, items(e.call(other.company, "GET", "/v1/reports/sales", "", 200)))
	assert.Empty(t, items(e.call(other.company, "GET", "/v1/reports/losses", "", 200)))
	assert.Empty(t, items(e.call(other.company, "GET", "/v1/installments", "", 200)))
}

// TestBadInputIsNeverAServerError sends each route what a broken or hostile client would. A 5xx means the plugin did not
// check something before using it.
func TestBadInputIsNeverAServerError(t *testing.T) {
	e := newEnv(t)
	s := e.shop()
	e.sales = append(e.sales, transaction("S1", "SUCCESSFUL"))
	s.sync()

	ids := []string{"x", uuid.NewString(), "%00", "%ff", strings.Repeat("9", 300)}
	values := append([]string{"-1", "99999999999999999999", "0000-00-00", "0000-01-01", "9999-12-31", "2026-02-30", "'"}, ids...)
	params := []string{"accountId", "connectionId", "status", "acquirer", "from", "to", "start_date", "end_date", "limit", "offset", "nsu", "since", "afterId", "reversedFrom", "reversedTo"}
	bodies := []string{"", "{", "[]", "null", `"x"`, "{}", `{"secret":"\u0000"}`, `{"rates":[{"paymentMethod":"CREDIT_CARD","cardBrand":"\u0000","installmentsFrom":1,"installmentsTo":1,"rate":"1"}]}`,
		`{"alias":"\u0000","name":"\u0000"}`, `{"alias":"nova","name":"\u0000","motherAccountAlias":"@mother` + s.company[:8] + `"}`,
		`{"reason":"\u0000"}`, `{"installmentNumbers":[99]}`, `{"returned":true}`, `{"cancellation":"\u0000","chargeback":"x"}`,
		quoted(`{"acquirer":"SUMUP","displayName":"\u0000","anotherAccount":true,"credentials":{"api_key":%q},%s}`, acquirerKey, rates),
		quoted(`{"acquirer":"SUMUP","displayName":%q,"anotherAccount":true,"credentials":{"api_key":%q},%s}`, strings.Repeat("a", 1000), acquirerKey, rates),
		`{"bankTransactionId":"\u0000","items":[{"receivableCode":"\u0000"}]}`,
		`{"bankTransactionId":"B","totalDepositAmount":"1e40","items":[{"receivableCode":"REC-SUMUP-NOPE-1","amount":"1e40"}]}`}

	check := func(r request) {
		t.Helper()
		if status, body := e.send(r); status >= 500 {
			t.Errorf("%s %s %.80s: %d %s", r.method, r.path, r.body, status, body)
		}
	}
	for _, route := range e.routes() {
		method, pattern, _ := strings.Cut(route, " ")
		company := s.company
		if strings.HasPrefix(pattern, "/v1/internal/") {
			company = ""
		}
		real := strings.ReplaceAll(pattern, ":nsu", "S1")
		if strings.HasPrefix(real, "/v1/accounts/") {
			real = strings.ReplaceAll(real, ":id", s.account)
		}
		real = strings.NewReplacer(":id", s.sumup, "/:connection_id", "/"+s.sumup).Replace(real)
		if strings.Contains(pattern, ":") {
			for _, id := range ids {
				bad := strings.NewReplacer(":id", id, ":connection_id", id, ":nsu", id).Replace(pattern)
				check(request{method: method, path: bad, company: company, body: "{}"})
				check(request{method: method, path: bad, body: "{}"}) // an internal service skips the ownership check
			}
			check(request{method: method, path: strings.NewReplacer(":id", s.sumup, ":nsu", "%00").Replace(pattern), company: company})
		}
		if method == http.MethodGet {
			for _, name := range params {
				for _, value := range values {
					check(request{method: method, path: fmt.Sprintf("%s?%s=%s", real, name, value), company: company})
				}
			}
			continue
		}
		if method == http.MethodDelete {
			continue // it would take the connection from the next ones
		}
		for _, body := range bodies {
			check(request{method: method, path: real, company: company, body: body})
		}
	}
	check(request{method: "GET", path: "/v1/sales?nsu=" + url.QueryEscape("é%_"), company: s.company})

	for _, body := range []string{"", "{", "[]", "null", "{}", `{"transaction_code":"\u0000","amount":1}`, `{"transaction_code":"X","amount":1e30}`,
		`{"transaction_code":"X","amount":-1}`, `{"transaction_code":"X","amount":1,"installments_count":-5}`, `{"id":"\u0000","status":"PAID","amount":{"value":100}}`,
		`{"id":"Y","status":"PAID","amount":{"value":-100}}`, `{"Nsu":"\u0000","Amount":100}`} {
		check(request{method: "POST", path: "/v1/webhooks/sumup/" + s.sumup, body: body, headers: map[string]string{"X-Payload-Signature": signed(body)}})
		check(request{method: "POST", path: "/v1/webhooks/pagbank/" + s.pagbank, body: body, headers: map[string]string{"X-Authenticity-Token": digest(acquirerKey + "-" + body)}})
		check(request{method: "POST", path: "/v1/webhooks/aditum/" + s.aditum, body: body, headers: map[string]string{"Authorization": basic(acquirerKey)}})
	}
}

// TestLedgerDownIsABadGateway tells "try again" apart from a defect of the plugin, without saying what is behind it.
func TestLedgerDownIsABadGateway(t *testing.T) {
	e := newEnv(t)
	s := e.shop()
	e.sales = append(e.sales, transaction("S1", "SUCCESSFUL"))
	s.sync()
	cancel := "/v1/connections/" + s.sumup + "/sales/S1/cancel"

	e.setDown(true)
	for path, body := range map[string]string{
		cancel:                     "",
		"/v1/accounts/receivables": quoted(`{"alias":"outra","name":"Outra","motherAccountAlias":"@mother%s"}`, s.company[:8]),
	} {
		answer := e.call(s.company, "POST", path, body, http.StatusBadGateway)
		assert.NotContains(t, strings.ToLower(field(answer, "error")), "midaz")
	}
	e.setDown(false)
	e.call(s.company, "POST", cancel, "", 200)
}
