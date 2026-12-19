package aditum

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cv(nsu string, n, count int, gross, fee int64, settle time.Time) EdiRecordCV {
	return EdiRecordCV{
		MerchantDocument:       "12345678000195",
		TransactionNSU:         nsu,
		TransactionDate:        time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC),
		SettlementDate:         settle,
		GrossAmount:            decimal.NewFromInt(gross * int64(count)),
		FeeAmount:              decimal.NewFromInt(fee * int64(count)),
		NetAmount:              decimal.NewFromInt((gross - fee) * int64(count)),
		InstallmentNumber:      n,
		InstallmentCount:       count,
		InstallmentGrossAmount: decimal.NewFromInt(gross),
		InstallmentFeeAmount:   decimal.NewFromInt(fee),
		InstallmentNetAmount:   decimal.NewFromInt(gross - fee),
		AuthorizationCode:      "AUTH1",
		BrandCode:              "001",
	}
}

func TestConvertEdiToSales_GroupsInstallmentsAndFlagsPartialSales(t *testing.T) {
	apr := time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC)
	may := time.Date(2026, 5, 20, 0, 0, 0, 0, time.UTC)

	edi := &EdiFile32{SalesRecords: []EdiRecordCV{
		cv("000000000001", 2, 2, 50, 2, may),
		cv("000000000001", 1, 2, 50, 2, apr),
		cv("000000000002", 2, 3, 30, 1, may), // only 1 of 3 installments in this file
	}}

	sales, errs := ConvertEdiToSales(edi)
	require.Empty(t, errs)
	require.Len(t, sales, 2)

	full := sales[0]
	assert.True(t, full.Complete)
	assert.Equal(t, "000000000001", full.Sale.NSU)
	assert.Equal(t, 2, full.Sale.InstallmentsCount)
	require.Len(t, full.Sale.Installments, 2)
	assert.Equal(t, 1, full.Sale.Installments[0].InstallmentNumber, "sorted by installment")
	assert.Equal(t, apr, full.Sale.Installments[0].ExpectedSettlementDate)
	assert.True(t, decimal.NewFromInt(48).Equal(full.Sale.Installments[0].NetAmount))
	assert.True(t, decimal.NewFromInt(100).Equal(full.Sale.GrossAmount))

	assert.False(t, sales[1].Complete)
}

func TestConvertEdiToSales_ReportsUnusableRecords(t *testing.T) {
	settle := time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC)
	noSettlement := cv("000000000003", 1, 1, 10, 1, time.Time{})
	badNumber := cv("000000000004", 5, 2, 10, 1, settle)
	dup := cv("000000000005", 1, 1, 10, 1, settle)

	sales, errs := ConvertEdiToSales(&EdiFile32{SalesRecords: []EdiRecordCV{
		noSettlement, badNumber, dup, dup, {TransactionNSU: ""},
	}})

	require.Len(t, sales, 1)
	assert.Equal(t, "000000000005", sales[0].Sale.NSU)
	require.Len(t, errs, 4)
	assert.Contains(t, errs[0].Error, "settlement date")
	assert.Contains(t, errs[1].Error, "invalid installment")
	assert.Contains(t, errs[2].Error, "duplicate")
	assert.Contains(t, errs[3].Error, "no transaction NSU")
}
