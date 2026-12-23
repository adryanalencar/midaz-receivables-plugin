package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

const (
	maxAgreedRates        = 200
	maxAgreedInstallments = 99
	maxCardBrandLength    = 50 // same as acquirer_sales.card_brand
)

// ErrInvalidAgreedRates wraps every reason to refuse a table of agreed rates.
var ErrInvalidAgreedRates = errors.New("invalid agreed rates")

// AgreedRate is what the merchant agreed to pay the acquirer on one kind of sale.
type AgreedRate struct {
	CardBrand        string          `json:"cardBrand,omitempty"` // empty for PIX and BOLETO
	PaymentMethod    string          `json:"paymentMethod"`       // CREDIT_CARD, DEBIT_CARD, PIX or BOLETO
	InstallmentsFrom int             `json:"installmentsFrom"`
	InstallmentsTo   int             `json:"installmentsTo"` // included
	Rate             decimal.Decimal `json:"rate"`           // percent: 2.89 is 2.89%
}

// ValidateAgreedRates checks a whole table. Two rates must never apply to the same sale.
func ValidateAgreedRates(rates []AgreedRate) error {
	if len(rates) > maxAgreedRates {
		return fmt.Errorf("%w: at most %d are allowed", ErrInvalidAgreedRates, maxAgreedRates)
	}
	for i, r := range rates {
		if err := r.validate(); err != nil {
			return fmt.Errorf("%w: item %d: %w", ErrInvalidAgreedRates, i, err)
		}
		for _, other := range rates[:i] {
			if r.overlaps(other) {
				return fmt.Errorf("%w: item %d repeats an earlier one", ErrInvalidAgreedRates, i)
			}
		}
	}
	return nil
}

func (r AgreedRate) validate() error {
	switch r.PaymentMethod {
	case "CREDIT_CARD", "DEBIT_CARD":
		if strings.TrimSpace(r.CardBrand) == "" || len(r.CardBrand) > maxCardBrandLength {
			return errors.New("cardBrand is required")
		}
	case "PIX", "BOLETO":
		if r.CardBrand != "" {
			return errors.New("cardBrand is only for cards")
		}
	default:
		return errors.New("unknown paymentMethod")
	}
	if r.InstallmentsFrom < 1 || r.InstallmentsTo < r.InstallmentsFrom || r.InstallmentsTo > maxAgreedInstallments {
		return fmt.Errorf("installments must be a range inside 1 to %d", maxAgreedInstallments)
	}
	if r.Rate.IsNegative() || r.Rate.GreaterThanOrEqual(decimal.NewFromInt(100)) {
		return errors.New("rate must be a percentage from 0 to less than 100")
	}
	return nil
}

func (r AgreedRate) overlaps(other AgreedRate) bool {
	return r.PaymentMethod == other.PaymentMethod && strings.EqualFold(r.CardBrand, other.CardBrand) &&
		r.InstallmentsFrom <= other.InstallmentsTo && other.InstallmentsFrom <= r.InstallmentsTo
}
