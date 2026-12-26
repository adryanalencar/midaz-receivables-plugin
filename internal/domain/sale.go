package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type InstallmentStatus string

const (
	InstallmentStatusPendingSettlement InstallmentStatus = "PENDING_SETTLEMENT"
	InstallmentStatusReconciled        InstallmentStatus = "RECONCILED"
	InstallmentStatusCancelled         InstallmentStatus = "CANCELLED"
	InstallmentStatusChargeback        InstallmentStatus = "CHARGEBACK"
	InstallmentStatusOverdue           InstallmentStatus = "OVERDUE"
)

// Valid reports whether s is a known status.
func (s InstallmentStatus) Valid() bool {
	switch s {
	case InstallmentStatusPendingSettlement, InstallmentStatusReconciled, InstallmentStatusCancelled,
		InstallmentStatusChargeback, InstallmentStatusOverdue:
		return true
	}
	return false
}

// Sale represents a confirmed card sale captured by an acquirer.
type Sale struct {
	ID                   string          `json:"id"`
	ConnectionID         string          `json:"connectionId"`
	ReceivablesAccountID string          `json:"receivablesAccountId"`
	Acquirer             AcquirerType    `json:"acquirer"`
	NSU                  string          `json:"nsu"`
	TID                  string          `json:"tid,omitempty"`
	AuthorizationCode    string          `json:"authorizationCode,omitempty"`
	SaleDate             time.Time       `json:"saleDate"`
	GrossAmount          decimal.Decimal `json:"grossAmount"`
	TotalMDRFee          decimal.Decimal `json:"totalMdrFee"`
	TotalNetAmount       decimal.Decimal `json:"totalNetAmount"`
	InstallmentsCount    int             `json:"installmentsCount"`
	PaymentMethod        string          `json:"paymentMethod"` // "CREDIT_CARD", "DEBIT_CARD", "PIX"
	CardBrand            string          `json:"cardBrand,omitempty"`
	Installments         []Installment   `json:"installments"`
	Customer             *Customer       `json:"customer,omitempty"`  // nil when the acquirer does not tell who bought
	PayerName            string          `json:"payerName,omitempty"` // on the card or Pix account: may not be the customer
	CreatedAt            time.Time       `json:"createdAt"`

	// FeeMissing is set by the adapters when the acquirer did not send the fee. Such a sale must not be
	// booked before the fee is found, with SaleCompleter or in the agreed rates.
	FeeMissing bool `json:"-"`
	// FeeEstimated tells that the fee comes from the agreed rates, not from the acquirer.
	FeeEstimated bool `json:"feeEstimated,omitempty"`
}

// SetFee changes the fee and the net amounts, of the sale and of each installment. The cents that do not
// divide go to the first installment, as in the adapters.
func (s *Sale) SetFee(fee decimal.Decimal) {
	s.TotalMDRFee = fee
	s.TotalNetAmount = s.GrossAmount.Sub(fee)
	if len(s.Installments) == 0 {
		return
	}
	count := decimal.NewFromInt(int64(len(s.Installments)))
	share := fee.DivRound(count, 2)
	for i := range s.Installments {
		inst := &s.Installments[i]
		inst.MDRFee = share
		if i == 0 {
			inst.MDRFee = fee.Sub(share.Mul(count)).Add(share)
		}
		inst.NetAmount = inst.GrossAmount.Sub(inst.MDRFee)
	}
}

// Installment represents a single installment line belonging to a Sale.
type Installment struct {
	ID                     string            `json:"id"`
	SaleID                 string            `json:"saleId"`
	ConnectionID           string            `json:"connectionId"`
	ReceivablesAccountID   string            `json:"receivablesAccountId"`
	Acquirer               AcquirerType      `json:"acquirer"`
	NSU                    string            `json:"nsu"`
	InstallmentNumber      int               `json:"installmentNumber"`
	GrossAmount            decimal.Decimal   `json:"grossAmount"`
	MDRFee                 decimal.Decimal   `json:"mdrFee"`
	NetAmount              decimal.Decimal   `json:"netAmount"`
	ExpectedSettlementDate time.Time         `json:"expectedSettlementDate"`
	ActualSettlementDate   *time.Time        `json:"actualSettlementDate,omitempty"`
	Status                 InstallmentStatus `json:"status"`
	MidazFundingTxID       *string           `json:"midazFundingTxId,omitempty"`
	MidazReceivableTxID    *string           `json:"midazReceivableTxId,omitempty"`
	MidazSettlementTxID    *string           `json:"midazSettlementTxId,omitempty"`
	ReversalReason         *string           `json:"reversalReason,omitempty"`
	ReversedAt             *time.Time        `json:"reversedAt,omitempty"`
	AcquirerDebitAmount    *decimal.Decimal  `json:"acquirerDebitAmount,omitempty"`
	LostFee                decimal.Decimal   `json:"lostFee"`                         // fee the acquirer kept of an installment that was undone
	DebitReconciliationID  *string           `json:"debitReconciliationId,omitempty"` // decision on the deposit AcquirerDebitAmount was taken from
	DebitedAt              *time.Time        `json:"debitedAt,omitempty"`
	ReconciliationID       *string           `json:"reconciliationId,omitempty"` // Reference supplied by the external reconciler when the installment was settled
	CreatedAt              time.Time         `json:"createdAt"`
	UpdatedAt              time.Time         `json:"updatedAt"`

	// About the sale of the installment. Only the receivables calendar fills them in.
	SaleDate          *time.Time `json:"saleDate,omitempty"`
	PaymentMethod     string     `json:"paymentMethod,omitempty"`
	CardBrand         string     `json:"cardBrand,omitempty"`
	InstallmentsCount int        `json:"installmentsCount,omitempty"`
	FeeEstimated      bool       `json:"feeEstimated,omitempty"` // the fee comes from the agreed rates, not from the acquirer
}

// Codes have the form <PREFIX>-<ACQUIRER>-<NSU>-<INSTALLMENT_NUMBER>@<connection id without dashes>.
// The NSU is only unique inside an acquirer connection. Every company shares one Midaz ledger, so
// without the connection two merchants with the same NSU would share the idempotency key and the
// second sale would replay the first one's transaction.
const codeConnectionSeparator = "@"

// DeterministicCode generates the idempotent Midaz transaction code of an installment.
func (i *Installment) DeterministicCode(prefix string) string {
	code := prefix + "-" + string(i.Acquirer) + "-" + i.NSU + "-" + strconv.Itoa(i.InstallmentNumber)
	if i.ConnectionID != "" {
		code += codeConnectionSeparator + strings.ReplaceAll(i.ConnectionID, "-", "")
	}
	return code
}

// DeterministicReceivableCode generates the idempotent Midaz transaction code for D+0 agenda booking.
func (i *Installment) DeterministicReceivableCode() string { return i.DeterministicCode("REC") }

// DeterministicFundingCode generates the idempotent Midaz transaction code for the D+0 funding step.
func (i *Installment) DeterministicFundingCode() string { return i.DeterministicCode("FUND") }

// DeterministicSettlementCode generates the idempotent Midaz transaction code for D+X settlement extinguishment.
func (i *Installment) DeterministicSettlementCode() string { return i.DeterministicCode("SETTLE") }

// ReceivableRef identifies an installment by the parts of its receivable code.
type ReceivableRef struct {
	ConnectionID      string // empty in codes issued before the connection was part of them
	Acquirer          AcquirerType
	NSU               string
	InstallmentNumber int
}

// ParseDeterministicReceivableCode splits a REC- transaction code.
func ParseDeterministicReceivableCode(code string) (ReceivableRef, error) {
	var ref ReceivableRef
	if !strings.HasPrefix(code, "REC-") {
		return ref, fmt.Errorf("invalid receivable code prefix: %s", code)
	}

	body := code
	if at := strings.LastIndex(code, codeConnectionSeparator); at >= 0 {
		// An NSU may contain the separator, so only a valid id counts as the connection.
		if id, err := uuid.Parse(code[at+1:]); err == nil {
			ref.ConnectionID, body = id.String(), code[:at]
		}
	}

	parts := strings.Split(body, "-")
	if len(parts) < 4 {
		return ref, fmt.Errorf("invalid receivable code structure: %s", code)
	}

	number, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return ref, fmt.Errorf("invalid installment number in code %s: %w", code, err)
	}

	ref.Acquirer = AcquirerType(parts[1])
	ref.NSU = strings.Join(parts[2:len(parts)-1], "-") // the NSU can contain dashes
	ref.InstallmentNumber = number
	return ref, nil
}
