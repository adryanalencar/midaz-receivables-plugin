package domain

import "errors"

// ErrInstallmentNotFound is returned by repositories when no receivable installment matches the lookup.
var ErrInstallmentNotFound = errors.New("repository: receivable installment not found")

var (
	// ErrAccountNotFound is returned by repositories when the receivables account does not exist.
	ErrAccountNotFound = errors.New("repository: receivables account not found")
	// ErrConnectionNotFound is returned by repositories when the acquirer connection does not exist.
	ErrConnectionNotFound = errors.New("repository: acquirer connection not found")
	// ErrInstallmentAmbiguous is returned when a lookup without connection matches the installments
	// of more than one acquirer connection.
	ErrInstallmentAmbiguous = errors.New("repository: more than one connection has this receivable installment")
)
