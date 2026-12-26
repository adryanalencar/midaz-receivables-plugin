package domain

import (
	"context"
	"time"
)

// CalendarFilter specifies query options for retrieving installment schedules.
type CalendarFilter struct {
	CompanyID            string // Optional: only accounts of this company
	ReceivablesAccountID string // Optional: empty lists installments across all receivables accounts
	ConnectionID         string // Optional
	Acquirer             *AcquirerType
	Status               *InstallmentStatus
	StartDate            *time.Time
	EndDate              *time.Time
	Limit                int
	Offset               int
}

// IReceivablesRepository defines the database persistence operations.
type IReceivablesRepository interface {
	// ReceivablesAccount operations
	CreateReceivablesAccount(ctx context.Context, account *ReceivablesAccount) error
	FindReceivablesAccountByID(ctx context.Context, id string) (*ReceivablesAccount, error)
	FindReceivablesAccountByAlias(ctx context.Context, alias string) (*ReceivablesAccount, error)
	// ListReceivablesAccounts lists the accounts of a company, or every account when companyID is empty.
	ListReceivablesAccounts(ctx context.Context, companyID string) ([]ReceivablesAccount, error)

	// AcquirerConnection operations
	CreateAcquirerConnection(ctx context.Context, conn *AcquirerConnection) error
	FindAcquirerConnectionByID(ctx context.Context, id string) (*AcquirerConnection, error)
	ListConnectionsByAccountID(ctx context.Context, accountID string) ([]AcquirerConnection, error)
	// ListConnectionOverviews lists the connections of a company, or every connection when companyID is empty.
	ListConnectionOverviews(ctx context.Context, companyID string) ([]ConnectionOverview, error)
	ListActiveConnectionsForSync(ctx context.Context) ([]AcquirerConnection, error)
	UpdateConnectionSyncState(ctx context.Context, id string, syncStatus string, syncError *string, lastSyncAt time.Time) error
	UpdateConnectionStatus(ctx context.Context, id string, status ConnectionStatus) error
	// UpdateConnectionCredentials replaces the encrypted credentials and the status that goes with them.
	UpdateConnectionCredentials(ctx context.Context, id, credentialsEncrypted string, status ConnectionStatus) error
	// ReplaceAgreedRates stores the whole table of rates agreed with the acquirer.
	ReplaceAgreedRates(ctx context.Context, id string, rates []AgreedRate) error
	ReplaceReversalRule(ctx context.Context, id string, rule ReversalRule) error

	// Sales & Installments operations
	SaveSaleWithInstallments(ctx context.Context, sale *Sale) error
	FindSaleByNSU(ctx context.Context, connectionID, nsu string) (*Sale, error)
	// FindInstallmentByReceivableCode looks an installment up. The NSU is only unique inside a connection:
	// an empty connectionID (codes issued before the connection was part of them) returns
	// ErrInstallmentAmbiguous when more than one connection has it.
	FindInstallmentByReceivableCode(ctx context.Context, connectionID string, acquirer AcquirerType, nsu string, installmentNumber int) (*Installment, error)
	UpdateInstallmentFundingTxID(ctx context.Context, installmentID, txID string) error
	UpdateInstallmentReceivableTxID(ctx context.Context, installmentID, txID string) error
	MarkInstallmentReconciled(ctx context.Context, installmentID, midazSettlementTxID, reconciliationID string, settlementDate time.Time) error
	ListInstallmentsBySale(ctx context.Context, connectionID, nsu string) ([]Installment, error)
	MarkInstallmentReversed(ctx context.Context, installmentID string, reversal InstallmentReversal) error
	// MarkDebitTaken records the deposit the acquirer took AcquirerDebitAmount from.
	MarkDebitTaken(ctx context.Context, installmentID, reconciliationID string, day time.Time) error
	GetReceivablesCalendar(ctx context.Context, filter CalendarFilter) ([]Installment, error)
}
