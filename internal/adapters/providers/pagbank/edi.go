package pagbank

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
)

// The EDI statement (https://developer.pagbank.com.br/docs/edi) is where PagBank tells the fee of each sale,
// including the ones of the card machine. It is served per day, from the next day on, to an establishment
// number and a token that is not the one of the account.

const (
	defaultEDIURL = "https://edi.api.pagbank.com.br"
	ediVersion    = "v3.00"
	ediPageSize   = 1000
	// ediMaxPages stops a response that never ends its pagination.
	ediMaxPages = 1000

	ediEventSale       = "1"
	ediTransactionSale = "1"
)

// brazil has had no daylight saving time since 2019.
var brazil = time.FixedZone("BRT", -3*60*60)

var errEDIUnauthorized = errors.New("pagbank: invalid credentials")

type ediPage struct {
	Details    []ediMovement `json:"detalhes"`
	Pagination struct {
		TotalPages int `json:"totalPages"`
	} `json:"pagination"`
}

// ediMovement is a line of the transactional statement: one payment of a sale. The amounts of the whole
// sale are repeated in each of its lines.
type ediMovement struct {
	Date            string          `json:"data_inicial_transacao"`
	Time            string          `json:"hora_inicial_transacao"`
	Event           string          `json:"tipo_evento"`
	TransactionType string          `json:"tipo_transacao"`
	TransactionCode string          `json:"codigo_transacao"`
	Total           decimal.Decimal `json:"valor_total_transacao"`
	Payment         decimal.Decimal `json:"valor_parcela"` // net
	PaymentNumber   string          `json:"parcela"`
	Installments    string          `json:"quantidade_parcelas"`
	Expected        string          `json:"data_prevista_pagamento"`
	BuyerFee        decimal.Decimal `json:"taxa_parcela_comprador"` // interest paid by the buyer, not a cost of the merchant
	Net             decimal.Decimal `json:"valor_liquido_transacao"`
	Method          string          `json:"meio_pagamento"`
	Institution     string          `json:"instituicao_financeira"`
	NSU             string          `json:"nsu"`
	Authorization   string          `json:"codigo_autorizacao"`
}

// usesEDI tells the credentials of the EDI statement from the ones of the account.
func usesEDI(creds *domain.ConnectionCredentials) bool { return creds.MerchantCode != "" }

// fetchEDISales reads the statement of each day of the filter. When it reaches a day PagBank has not
// closed yet, it returns the sales found so far and domain.ErrSalesNotReady.
func (a *Adapter) fetchEDISales(ctx context.Context, creds *domain.ConnectionCredentials, filter domain.SalesFilter) ([]domain.Sale, error) {
	var sales []domain.Sale
	today := time.Now().In(brazil).Format(time.DateOnly)
	for day := filter.StartDate.In(brazil); ; day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		if date > filter.EndDate.In(brazil).Format(time.DateOnly) {
			return sales, nil
		}
		if date >= today {
			return sales, domain.ErrSalesNotReady
		}
		movements, err := a.fetchEDIDay(ctx, creds, date)
		if err != nil {
			return sales, err
		}
		found, err := ediSales(movements)
		if err != nil {
			return nil, err
		}
		sales = append(sales, found...)
	}
}

func (a *Adapter) fetchEDIDay(ctx context.Context, creds *domain.ConnectionCredentials, date string) ([]ediMovement, error) {
	var movements []ediMovement
	for number := 1; number <= ediMaxPages; number++ {
		page, ready, err := a.fetchEDIPage(ctx, creds, date, number, ediPageSize)
		if err != nil {
			return nil, err
		}
		if !ready {
			return nil, domain.ErrSalesNotReady
		}
		movements = append(movements, page.Details...)
		if number >= page.Pagination.TotalPages {
			return movements, nil
		}
	}
	return nil, fmt.Errorf("pagbank: the EDI statement of %s has more than %d pages", date, ediMaxPages)
}

// fetchEDIPage returns a page and whether PagBank has finished processing its day.
func (a *Adapter) fetchEDIPage(ctx context.Context, creds *domain.ConnectionCredentials, date string, number, size int) (*ediPage, bool, error) {
	endpoint := fmt.Sprintf("%s/movement/%s/transactional/%s?pageNumber=%d&pageSize=%d", a.ediURL, ediVersion, date, number, size)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, fmt.Errorf("pagbank: failed to create EDI request: %w", err)
	}
	req.SetBasicAuth(creds.MerchantCode, a.getToken(creds))
	req.Header.Set("Accept", "application/json")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("pagbank: EDI request failed: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, false, fmt.Errorf("%w (HTTP %d)", errEDIUnauthorized, resp.StatusCode)
	default:
		return nil, false, fmt.Errorf("pagbank: EDI returned HTTP %d for %s", resp.StatusCode, date)
	}
	var page ediPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, false, fmt.Errorf("pagbank: failed to decode the EDI statement of %s: %w", date, err)
	}
	// Only an explicit TRUE is safe: a sale missing from an open day would never be looked for again.
	return &page, strings.EqualFold(resp.Header.Get("VALIDADO"), "true"), nil
}

// ediSales groups the lines of a statement into sales. Other events, such as cancellations, are left out.
func ediSales(movements []ediMovement) ([]domain.Sale, error) {
	byCode := map[string][]ediMovement{}
	var codes []string
	for _, m := range movements {
		if trimCode(m.Event) != ediEventSale || trimCode(m.TransactionType) != ediTransactionSale {
			continue
		}
		if m.TransactionCode == "" {
			return nil, errors.New("pagbank: EDI sale without codigo_transacao")
		}
		if _, known := byCode[m.TransactionCode]; !known {
			codes = append(codes, m.TransactionCode)
		}
		byCode[m.TransactionCode] = append(byCode[m.TransactionCode], m)
	}
	sales := make([]domain.Sale, 0, len(codes))
	for _, code := range codes {
		sale, err := normalizeEDISale(byCode[code])
		if err != nil {
			return nil, fmt.Errorf("pagbank: EDI sale %s: %w", code, err)
		}
		sales = append(sales, *sale)
	}
	return sales, nil
}

func normalizeEDISale(lines []ediMovement) (*domain.Sale, error) {
	first := lines[0]
	soldAt, err := time.ParseInLocation(time.DateTime, first.Date+" "+first.Time, brazil)
	if err != nil {
		return nil, fmt.Errorf("invalid date: %w", err)
	}
	gross, net := first.Total.Sub(first.BuyerFee), decimal.Zero
	for _, line := range lines {
		net = net.Add(line.Payment)
	}
	// A split sale pays part of it to someone else, which is neither a fee nor a receivable of the merchant.
	if !net.Equal(first.Net) || net.GreaterThan(gross) {
		return nil, fmt.Errorf("payments of %s do not add up to the net amount %s of a sale of %s", net, first.Net, gross)
	}

	method, brand := ediMethod(first)
	sale := &domain.Sale{
		Acquirer:          domain.AcquirerPagBank,
		NSU:               ediNSU(first),
		TID:               first.TransactionCode,
		AuthorizationCode: strings.TrimSpace(first.Authorization),
		SaleDate:          soldAt.UTC(),
		GrossAmount:       gross,
		TotalMDRFee:       gross.Sub(net),
		TotalNetAmount:    net,
		// It may be more than the payments: PagBank can pay at once a sale the buyer pays in installments.
		InstallmentsCount: max(atoi(first.Installments), len(lines)),
		PaymentMethod:     method,
		CardBrand:         brand,
		CreatedAt:         time.Now().UTC(),
	}

	// Only the net is sent for each payment. The fee is split evenly, with the leftover cents in the first.
	count := decimal.NewFromInt(int64(len(lines)))
	share := sale.TotalMDRFee.DivRound(count, 2)
	seen := map[int]bool{}
	for i, line := range lines {
		number := atoi(line.PaymentNumber)
		if number <= 0 || seen[number] {
			return nil, fmt.Errorf("invalid or repeated parcela %q", line.PaymentNumber)
		}
		seen[number] = true
		expected, err := time.Parse(time.DateOnly, line.Expected)
		if err != nil {
			return nil, fmt.Errorf("invalid payment date: %w", err)
		}
		fee := share
		if i == 0 {
			fee = sale.TotalMDRFee.Sub(share.Mul(count.Sub(decimal.NewFromInt(1))))
		}
		sale.Installments = append(sale.Installments, domain.Installment{
			Acquirer:               domain.AcquirerPagBank,
			NSU:                    sale.NSU,
			InstallmentNumber:      number,
			GrossAmount:            line.Payment.Add(fee),
			MDRFee:                 fee,
			NetAmount:              line.Payment,
			ExpectedSettlementDate: expected,
			Status:                 domain.InstallmentStatusPendingSettlement,
		})
	}
	return sale, nil
}

// ediNSU identifies the sale. The NSU alone does not: machines start it over, and Pix and boleto have none.
func ediNSU(m ediMovement) string {
	nsu := strings.TrimSpace(m.NSU)
	if nsu == "" {
		return m.TransactionCode
	}
	return nsu + "-" + m.TransactionCode[:min(8, len(m.TransactionCode))]
}

func ediMethod(m ediMovement) (method, brand string) {
	switch trimCode(m.Method) {
	case "2":
		return "BOLETO", ""
	case "3":
		return "CREDIT_CARD", strings.TrimSpace(m.Institution)
	case "8":
		return "DEBIT_CARD", strings.TrimSpace(m.Institution)
	case "11":
		return "PIX", ""
	default:
		return "OTHER", strings.TrimSpace(m.Institution)
	}
}

// atoi returns zero when the statement leaves the number out.
func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// trimCode makes "01" and "1" the same: the documentation uses both.
func trimCode(code string) string { return strings.TrimLeft(strings.TrimSpace(code), "0") }
