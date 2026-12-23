package domain

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func TestValidateAgreedRates(t *testing.T) {
	rate := func(brand, method string, from, to int, value string) AgreedRate {
		return AgreedRate{CardBrand: brand, PaymentMethod: method, InstallmentsFrom: from, InstallmentsTo: to, Rate: decimal.RequireFromString(value)}
	}

	assert.NoError(t, ValidateAgreedRates(nil))
	assert.NoError(t, ValidateAgreedRates([]AgreedRate{
		rate("visa", "DEBIT_CARD", 1, 1, "1.49"), rate("visa", "CREDIT_CARD", 1, 1, "2.89"),
		rate("visa", "CREDIT_CARD", 2, 6, "4.59"), rate("elo", "CREDIT_CARD", 2, 6, "4.59"), rate("", "PIX", 1, 1, "0"),
	}))

	for name, rates := range map[string][]AgreedRate{
		"card without brand":  {rate("", "CREDIT_CARD", 1, 1, "1")},
		"pix with brand":      {rate("visa", "PIX", 1, 1, "1")},
		"unknown method":      {rate("visa", "CARD", 1, 1, "1")},
		"zero installments":   {rate("visa", "CREDIT_CARD", 0, 1, "1")},
		"inverted range":      {rate("visa", "CREDIT_CARD", 6, 2, "1")},
		"range too long":      {rate("visa", "CREDIT_CARD", 1, 100, "1")},
		"negative rate":       {rate("visa", "CREDIT_CARD", 1, 1, "-1")},
		"rate of 100 percent": {rate("visa", "CREDIT_CARD", 1, 1, "100")},
		"overlapping ranges":  {rate("visa", "CREDIT_CARD", 2, 6, "1"), rate("VISA", "CREDIT_CARD", 6, 12, "2")},
		"too many":            make([]AgreedRate, maxAgreedRates+1),
	} {
		assert.ErrorIs(t, ValidateAgreedRates(rates), ErrInvalidAgreedRates, name)
	}
}
