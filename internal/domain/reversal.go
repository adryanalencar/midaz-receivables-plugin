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
	// AcquirerDebitAmount is set only when the installment had already been settled: it is the amount
	// the acquirer is expected to net from a future settlement. Nothing is posted to Midaz for it
	// until that deduction actually happens (user decision, 2026-12-19).
	AcquirerDebitAmount *decimal.Decimal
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
