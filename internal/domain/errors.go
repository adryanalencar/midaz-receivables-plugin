package domain

import "errors"

// ErrInstallmentNotFound is returned by repositories when no receivable installment matches the lookup.
var ErrInstallmentNotFound = errors.New("repository: receivable installment not found")
