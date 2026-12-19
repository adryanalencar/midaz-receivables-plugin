package aditum

import (
	"fmt"
	"sort"
	"strings"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
)

// EdiSale is one sale rebuilt from the CV records of an EDI 3.2 file.
//
// A daily file usually lists only the installments that move on that day, so a sale can
// be partial. Complete is true when the file holds every installment 1..InstallmentsCount,
// which is the only case where the sale can be booked from the EDI alone.
type EdiSale struct {
	Sale     domain.Sale
	Complete bool
}

// EdiRecordError describes a CV record (or group of records) that could not be used.
type EdiRecordError struct {
	NSU               string `json:"nsu"`
	InstallmentNumber int    `json:"installmentNumber,omitempty"`
	Error             string `json:"error"`
}

// ConvertEdiToSales groups the CV records of an EDI 3.2 file by transaction NSU and turns
// them into domain sales with one installment per CV record. Records that cannot be used
// are returned as errors instead of being dropped.
func ConvertEdiToSales(edi *EdiFile32) ([]EdiSale, []EdiRecordError) {
	if edi == nil {
		return nil, nil
	}

	type group struct {
		sale  domain.Sale
		seen  map[int]bool
		order int
	}
	groups := make(map[string]*group)
	errs := make([]EdiRecordError, 0)

	for idx, rec := range edi.SalesRecords {
		nsu := strings.TrimSpace(rec.TransactionNSU)
		if nsu == "" {
			errs = append(errs, EdiRecordError{Error: fmt.Sprintf("CV record %d has no transaction NSU", idx+1)})
			continue
		}

		count := rec.InstallmentCount
		if count <= 0 {
			count = 1
		}
		number := rec.InstallmentNumber
		if number <= 0 && count == 1 {
			number = 1
		}
		if number <= 0 || number > count {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number,
				Error: fmt.Sprintf("invalid installment %d of %d", rec.InstallmentNumber, count)})
			continue
		}
		if rec.TransactionDate.IsZero() {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number, Error: "missing transaction date"})
			continue
		}
		if rec.SettlementDate.IsZero() {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number, Error: "missing settlement date"})
			continue
		}

		gross, fee, net := rec.InstallmentGrossAmount, rec.InstallmentFeeAmount, rec.InstallmentNetAmount
		if gross.IsZero() && count == 1 {
			gross, fee, net = rec.GrossAmount, rec.FeeAmount, rec.NetAmount
		}
		if !gross.IsPositive() {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number, Error: "installment gross amount must be positive"})
			continue
		}
		if net.IsZero() && !fee.IsZero() {
			net = gross.Sub(fee)
		}

		g, ok := groups[nsu]
		if !ok {
			g = &group{
				seen:  make(map[int]bool),
				order: idx,
				sale: domain.Sale{
					Acquirer:          domain.AcquirerAditum,
					NSU:               nsu,
					AuthorizationCode: rec.AuthorizationCode,
					SaleDate:          rec.TransactionDate,
					GrossAmount:       rec.GrossAmount,
					TotalMDRFee:       rec.FeeAmount,
					TotalNetAmount:    rec.NetAmount,
					InstallmentsCount: count,
					// The EDI product type (position 53) is not mapped yet.
					PaymentMethod: "CARD",
					CardBrand:     rec.BrandCode,
				},
			}
			groups[nsu] = g
		}

		if g.sale.InstallmentsCount != count {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number,
				Error: fmt.Sprintf("installment count %d disagrees with %d in another record of the same sale", count, g.sale.InstallmentsCount)})
			continue
		}
		if g.seen[number] {
			errs = append(errs, EdiRecordError{NSU: nsu, InstallmentNumber: number, Error: "duplicate CV record for this installment"})
			continue
		}
		g.seen[number] = true

		g.sale.Installments = append(g.sale.Installments, domain.Installment{
			Acquirer:               domain.AcquirerAditum,
			NSU:                    nsu,
			InstallmentNumber:      number,
			GrossAmount:            gross,
			MDRFee:                 fee,
			NetAmount:              net,
			ExpectedSettlementDate: rec.SettlementDate,
			Status:                 domain.InstallmentStatusPendingSettlement,
		})
	}

	ordered := make([]*group, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].order < ordered[j].order })

	sales := make([]EdiSale, 0, len(ordered))
	for _, g := range ordered {
		sort.Slice(g.sale.Installments, func(i, j int) bool {
			return g.sale.Installments[i].InstallmentNumber < g.sale.Installments[j].InstallmentNumber
		})
		complete := len(g.sale.Installments) == g.sale.InstallmentsCount
		if complete && g.sale.GrossAmount.IsZero() {
			total := decimal.Zero
			for _, inst := range g.sale.Installments {
				total = total.Add(inst.GrossAmount)
			}
			g.sale.GrossAmount = total
		}
		sales = append(sales, EdiSale{Sale: g.sale, Complete: complete})
	}

	return sales, errs
}
