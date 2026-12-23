package pagbank

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ediLine has the fields and values of PagBank's own test scenarios.
func ediLine(event, code, nsu string, total, payment, net, buyerFee float64, number, count, expected, method, brand string) string {
	return fmt.Sprintf(`{"data_inicial_transacao":"2024-04-09","hora_inicial_transacao":"22:04:42","tipo_evento":%q,"tipo_transacao":"1",
		"codigo_transacao":%q,"valor_total_transacao":%.2f,"valor_parcela":%.2f,"valor_liquido_transacao":%.2f,"taxa_parcela_comprador":%.2f,
		"parcela":%q,"quantidade_parcelas":%q,"data_prevista_pagamento":%q,"meio_pagamento":%q,"instituicao_financeira":%q,"nsu":%q,"codigo_autorizacao":"180442"}`,
		event, code, total, payment, net, buyerFee, number, count, expected, method, brand, nsu)
}

func ediServer(t *testing.T, days map[string][]string, open map[string]bool) *Adapter {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, token, _ := r.BasicAuth(); user != "128523125" || token != "edi" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		date := strings.TrimPrefix(r.URL.Path, "/movement/v3.00/transactional/")
		pages := days[date]
		number := 1
		_, _ = fmt.Sscan(r.URL.Query().Get("pageNumber"), &number)
		body := ""
		if number <= len(pages) {
			body = pages[number-1]
		}
		w.Header().Set("VALIDADO", map[bool]string{true: "FALSE", false: "TRUE"}[open[date]])
		_, _ = fmt.Fprintf(w, `{"detalhes":[%s],"pagination":{"elements":1000,"totalPages":%d,"page":%d}}`, body, len(pages), number)
	}))
	t.Cleanup(ts.Close)
	return NewAdapter("http://unused.invalid", ts.Client()).WithEDIURL(ts.URL)
}

var ediCreds = &domain.ConnectionCredentials{MerchantCode: "128523125", Token: "edi"}

func day(s string) time.Time {
	d, _ := time.ParseInLocation(time.DateOnly, s, brazil)
	return d
}

func TestEDI_FetchSales(t *testing.T) {
	adapter := ediServer(t, map[string][]string{
		"2024-04-09": {
			ediLine("01", "B140EE618E6E4428852EE4B474D05DB0", "410021514006", 300, 96.34, 289.03, 0, "1", "3", "2024-05-09", "3", "VISA") + "," +
				ediLine("01", "B140EE618E6E4428852EE4B474D05DB0", "410021514006", 300, 96.34, 289.03, 0, "2", "3", "2024-06-09", "3", "VISA"),
			ediLine("01", "B140EE618E6E4428852EE4B474D05DB0", "410021514006", 300, 96.35, 289.03, 0, "3", "3", "2024-07-09", "3", "VISA") + "," +
				ediLine("1", "76C4327C1B414A119CDD2BF2CFC2849D", "", 108.96, 107.88, 107.88, 0, "1", "0", "2024-07-29", "11", "BACEN") + "," +
				ediLine("6", "45EB85052C6B419AA20E74DA36101263", "1", 111.80, 107.34, 107.34, 0, "1", "1", "2024-08-06", "3", "VISA"),
		},
		"2024-04-10": {
			ediLine("1", "7C75E047BA3840EA99E96564EBC44A6B", "000004", 100, 98.45, 98.45, 0, "1", "0", "2024-07-29", "8", "BANRICOMPRAS") + "," +
				ediLine("1", "873642B4BFD94C56A968116BA9E2249B", "000004", 134.87, 94.41, 94.41, 34.87, "1", "10", "2024-08-05", "3", "VISA"),
		},
	}, nil)

	sales, err := adapter.FetchSales(context.Background(), ediCreds, domain.SalesFilter{StartDate: day("2024-04-09"), EndDate: day("2024-04-10")})
	require.NoError(t, err)
	require.Len(t, sales, 4)

	var got []string
	for _, s := range sales {
		assert.False(t, s.FeeMissing)
		gross, fee, net := decimal.Zero, decimal.Zero, decimal.Zero
		for _, i := range s.Installments {
			gross, fee, net = gross.Add(i.GrossAmount), fee.Add(i.MDRFee), net.Add(i.NetAmount)
		}
		assert.True(t, gross.Equal(s.GrossAmount) && fee.Equal(s.TotalMDRFee) && net.Equal(s.TotalNetAmount), "%s: payments do not add up", s.NSU)
		got = append(got, fmt.Sprintf("%s %s %s %s-%s %dx/%d", s.NSU, s.PaymentMethod, s.CardBrand, s.GrossAmount, s.TotalMDRFee, s.InstallmentsCount, len(s.Installments)))
	}
	assert.Equal(t, []string{
		"410021514006-B140EE61 CREDIT_CARD VISA 300-10.97 3x/3",
		"76C4327C1B414A119CDD2BF2CFC2849D PIX  108.96-1.08 1x/1",
		"000004-7C75E047 DEBIT_CARD BANRICOMPRAS 100-1.55 1x/1", // same NSU as the next one
		"000004-873642B4 CREDIT_CARD VISA 100-5.59 10x/1",       // the interest the buyer pays is not a fee of the merchant
	}, got)
	assert.Equal(t, "2024-04-10T01:04:42Z", sales[0].SaleDate.Format(time.RFC3339))
	assert.Equal(t, "2024-07-09", sales[0].Installments[2].ExpectedSettlementDate.Format(time.DateOnly))
	assert.Equal(t, "96.35", sales[0].Installments[2].NetAmount.String())
}

func TestEDI_DaysNotReady(t *testing.T) {
	line := ediLine("1", "7C75E047BA3840EA99E96564EBC44A6B", "000004", 100, 98.45, 98.45, 0, "1", "0", "2024-07-29", "8", "ELO")
	adapter := ediServer(t, map[string][]string{"2024-04-09": {line}, "2024-04-10": {line}}, map[string]bool{"2024-04-10": true})

	sales, err := adapter.FetchSales(context.Background(), ediCreds, domain.SalesFilter{StartDate: day("2024-04-09"), EndDate: day("2024-04-11")})
	require.ErrorIs(t, err, domain.ErrSalesNotReady)
	assert.Len(t, sales, 1)

	now := time.Now()
	sales, err = adapter.FetchSales(context.Background(), ediCreds, domain.SalesFilter{StartDate: now, EndDate: now})
	require.ErrorIs(t, err, domain.ErrSalesNotReady, "the statement of today is never complete")
	assert.Empty(t, sales)
}

func TestEDI_RefusesWhatItCannotAccountFor(t *testing.T) {
	split := ediLine("1", "E628F72E7BA74D5EB2797F29283C8306", "", 1.50, 0.74, 1.49, 0, "1", "0", "2024-07-31", "11", "BACEN")
	adapter := ediServer(t, map[string][]string{"2024-04-09": {split}}, nil)
	_, err := adapter.FetchSales(context.Background(), ediCreds, domain.SalesFilter{StartDate: day("2024-04-09"), EndDate: day("2024-04-09")})
	require.ErrorContains(t, err, "do not add up")
}

func TestEDI_ValidateCredentials(t *testing.T) {
	adapter := ediServer(t, nil, nil)
	require.NoError(t, adapter.ValidateCredentials(context.Background(), ediCreds))
	err := adapter.ValidateCredentials(context.Background(), &domain.ConnectionCredentials{MerchantCode: "128523125", Token: "account"})
	require.ErrorContains(t, err, "invalid credentials (HTTP 401)")
}
