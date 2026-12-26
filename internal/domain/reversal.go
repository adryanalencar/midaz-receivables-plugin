package domain

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// ReversalKind identifies why a sale (or some of its installments) is being undone.
type ReversalKind string

const (
	// ReversalKindCancellation is a sale cancelled/refunded by the merchant or the acquirer.
	ReversalKindCancellation ReversalKind = "CANCELLATION"
	// ReversalKindChargeback is a sale contested by the cardholder.
	ReversalKindChargeback ReversalKind = "CHARGEBACK"
)

// Valid reports whether the kind is one of the supported reversal kinds.
func (k ReversalKind) Valid() bool {
	return k == ReversalKindCancellation || k == ReversalKindChargeback
}

// TargetStatus returns the installment status an installment ends in after this reversal.
func (k ReversalKind) TargetStatus() InstallmentStatus {
	if k == ReversalKindChargeback {
		return InstallmentStatusChargeback
	}
	return InstallmentStatusCancelled
}

// InstallmentReversal holds the local bookkeeping written when an installment is cancelled or charged back.
type InstallmentReversal struct {
	Status     InstallmentStatus
	Reason     string
	ReversedAt time.Time
	// AcquirerDebitAmount is what the acquirer is expected to net from a future settlement: what the buyer
	// got back of an installment already settled, and a fee it kept. Nothing is posted to Midaz for it
	// until that deduction actually happens (user decision, 2026-12-19).
	AcquirerDebitAmount *decimal.Decimal
	LostFee             decimal.Decimal // the fee of the installment, when the acquirer did not give it back
}

// FeeReturn tells when an acquirer gives back the fee of a sale that was undone.
type FeeReturn string

const (
	FeeReturnAlways        FeeReturn = "ALWAYS"
	FeeReturnBeforeDeposit FeeReturn = "BEFORE_DEPOSIT" // only while the installment was not deposited
	FeeReturnNever         FeeReturn = "NEVER"
)

// ReversalRule is what the merchant knows about an acquirer: they do not publish it nor send it with the event.
type ReversalRule struct {
	Cancellation FeeReturn `json:"cancellation"`
	Chargeback   FeeReturn `json:"chargeback"`
}

// ErrInvalidReversalRule is returned when a rule does not say what happens in both cases.
var ErrInvalidReversalRule = errors.New("cancellation and chargeback must be ALWAYS, BEFORE_DEPOSIT or NEVER")

// Validate checks both answers.
func (r ReversalRule) Validate() error {
	for _, answer := range []FeeReturn{r.Cancellation, r.Chargeback} {
		if answer != FeeReturnAlways && answer != FeeReturnBeforeDeposit && answer != FeeReturnNever {
			return ErrInvalidReversalRule
		}
	}
	return nil
}

// ReturnsFee tells whether the fee comes back, for an installment already deposited or not.
func (r ReversalRule) ReturnsFee(kind ReversalKind, deposited bool) bool {
	answer := r.Cancellation
	if kind == ReversalKindChargeback {
		answer = r.Chargeback
	}
	return answer == FeeReturnAlways || (answer != FeeReturnNever && !deposited)
}

// Deposited tells whether the acquirer already paid the installment, even if it was undone afterwards.
func (i *Installment) Deposited() bool {
	return i.Status == InstallmentStatusReconciled || (i.MidazSettlementTxID != nil && *i.MidazSettlementTxID != "")
}

// ReversalCost returns the fee lost with the installment and what the acquirer still has to take back,
// which is nil when there is nothing.
func (i *Installment) ReversalCost(feeReturned bool) (lost decimal.Decimal, debit *decimal.Decimal) {
	if !feeReturned {
		lost = i.MDRFee
	}
	owed := lost
	if i.Deposited() {
		owed = i.NetAmount.Add(lost)
	}
	if owed.IsPositive() {
		debit = &owed
	}
	return lost, debit
}

// Midaz transaction state errors surfaced by IMidazLedgerClient cancel/revert calls.
var (
	// ErrMidazTransactionNotPending maps Midaz error 0099: the transaction is not in the state the
	// operation needs (cancel needs PENDING, revert needs APPROVED) or is locked by a concurrent commit/cancel.
	ErrMidazTransactionNotPending = errors.New("midaz: transaction is not in a state that allows this operation (0099)")
	// ErrMidazTransactionAlreadyReverted maps Midaz errors 0087/0088: the transaction already has a revert,
	// or is itself a revert.
	ErrMidazTransactionAlreadyReverted = errors.New("midaz: transaction was already reverted (0087/0088)")
)
