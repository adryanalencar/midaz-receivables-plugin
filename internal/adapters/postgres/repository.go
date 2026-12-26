package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

var (
	ErrAccountNotFound     = domain.ErrAccountNotFound
	ErrConnectionNotFound  = domain.ErrConnectionNotFound
	ErrSaleNotFound        = domain.ErrSaleNotFound
	ErrInstallmentNotFound = domain.ErrInstallmentNotFound
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// CreateReceivablesAccount inserts a new receivables account record with subaccount hierarchy.
func (r *Repository) CreateReceivablesAccount(ctx context.Context, account *domain.ReceivablesAccount) error {
	if account.ID == "" {
		account.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	account.CreatedAt = now
	account.UpdatedAt = now

	var motherAliasVal, mdrAliasVal, feeAliasVal *string
	if account.MotherAccountAlias != "" {
		motherAliasVal = &account.MotherAccountAlias
	}
	if account.MDRRevenueAccountAlias != "" {
		mdrAliasVal = &account.MDRRevenueAccountAlias
	}
	if account.FeeAccountAlias != "" {
		feeAliasVal = &account.FeeAccountAlias
	}

	query := `
		INSERT INTO receivables_accounts (
			id, organization_id, ledger_id, midaz_account_id, parent_account_id,
			mother_account_alias, account_alias, mdr_revenue_account_alias, fee_account_alias, checking_account_alias,
			name, status, created_at, updated_at, company_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	`

	_, err := r.db.ExecContext(ctx, query,
		account.ID, account.OrganizationID, account.LedgerID, account.MidazAccountID, account.ParentAccountID,
		motherAliasVal, account.AccountAlias, mdrAliasVal, feeAliasVal, account.CheckingAccountAlias,
		account.Name, account.Status, account.CreatedAt, account.UpdatedAt,
		sql.NullString{String: account.CompanyID, Valid: account.CompanyID != ""},
	)
	if err != nil {
		return fmt.Errorf("repository: failed to insert receivables account: %w", err)
	}

	return nil
}

const receivablesAccountColumns = `id, organization_id, ledger_id, midaz_account_id, parent_account_id,
		       mother_account_alias, account_alias, mdr_revenue_account_alias, fee_account_alias, checking_account_alias,
		       name, status, created_at, updated_at, company_id`

// scanReceivablesAccount reads receivablesAccountColumns from a *sql.Row or *sql.Rows.
func scanReceivablesAccount(row interface{ Scan(dest ...any) error }) (*domain.ReceivablesAccount, error) {
	var acc domain.ReceivablesAccount
	var parentID, motherAlias, mdrAlias, feeAlias, companyID sql.NullString

	if err := row.Scan(
		&acc.ID, &acc.OrganizationID, &acc.LedgerID, &acc.MidazAccountID, &parentID,
		&motherAlias, &acc.AccountAlias, &mdrAlias, &feeAlias, &acc.CheckingAccountAlias,
		&acc.Name, &acc.Status, &acc.CreatedAt, &acc.UpdatedAt, &companyID,
	); err != nil {
		return nil, err
	}

	if parentID.Valid {
		acc.ParentAccountID = &parentID.String
	}
	acc.MotherAccountAlias = motherAlias.String
	acc.MDRRevenueAccountAlias = mdrAlias.String
	acc.FeeAccountAlias = feeAlias.String
	acc.CompanyID = companyID.String

	return &acc, nil
}

// FindReceivablesAccountByID retrieves an account by primary key UUID.
func (r *Repository) FindReceivablesAccountByID(ctx context.Context, id string) (*domain.ReceivablesAccount, error) {
	return r.findReceivablesAccount(ctx, "id", id)
}

// FindReceivablesAccountByAlias retrieves an account by its unique Midaz alias.
func (r *Repository) FindReceivablesAccountByAlias(ctx context.Context, alias string) (*domain.ReceivablesAccount, error) {
	return r.findReceivablesAccount(ctx, "account_alias", alias)
}

func (r *Repository) findReceivablesAccount(ctx context.Context, column, value string) (*domain.ReceivablesAccount, error) {
	query := `SELECT ` + receivablesAccountColumns + ` FROM receivables_accounts WHERE ` + column + ` = $1`

	acc, err := scanReceivablesAccount(r.db.QueryRowContext(ctx, query, value))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query receivables account by %s: %w", column, err)
	}

	return acc, nil
}

// ListReceivablesAccounts lists the accounts of a company, or every account when companyID is empty.
func (r *Repository) ListReceivablesAccounts(ctx context.Context, companyID string) ([]domain.ReceivablesAccount, error) {
	query := `SELECT ` + receivablesAccountColumns + ` FROM receivables_accounts`
	var args []any
	if companyID != "" {
		query += ` WHERE company_id = $1`
		args = append(args, companyID)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list receivables accounts: %w", err)
	}
	defer rows.Close()

	var accounts []domain.ReceivablesAccount
	for rows.Next() {
		acc, err := scanReceivablesAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("repository: failed to scan account row: %w", err)
		}
		accounts = append(accounts, *acc)
	}

	return accounts, rows.Err()
}

// CreateAcquirerConnection stores a new connection with encrypted credentials.
func (r *Repository) CreateAcquirerConnection(ctx context.Context, conn *domain.AcquirerConnection) error {
	if conn.ID == "" {
		conn.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	conn.CreatedAt = now
	conn.UpdatedAt = now

	query := `
		INSERT INTO acquirer_connections (
			id, receivables_account_id, acquirer_type, display_name,
			credentials_encrypted, status, auto_sync_enabled, sync_interval_minutes,
			created_at, updated_at, agreed_rates
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`

	rates, err := agreedRatesJSON(conn.AgreedRates)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, query,
		conn.ID, conn.ReceivablesAccountID, conn.AcquirerType, conn.DisplayName,
		conn.CredentialsEncrypted, conn.Status, conn.AutoSyncEnabled, conn.SyncIntervalMinutes,
		conn.CreatedAt, conn.UpdatedAt, rates,
	)
	if err != nil {
		return fmt.Errorf("repository: failed to insert acquirer connection: %w", err)
	}

	return nil
}

// FindAcquirerConnectionByID retrieves a connection including encrypted credentials.
func (r *Repository) FindAcquirerConnectionByID(ctx context.Context, id string) (*domain.AcquirerConnection, error) {
	query := `
		SELECT id, receivables_account_id, acquirer_type, display_name,
		       credentials_encrypted, status, auto_sync_enabled, sync_interval_minutes,
		       last_sync_at, last_sync_status, last_sync_error,
		       created_at, updated_at, agreed_rates, reversal_rule
		FROM acquirer_connections
		WHERE id = $1
	`

	var conn domain.AcquirerConnection
	var lastSyncAt sql.NullTime
	var lastSyncStatus, lastSyncError sql.NullString
	var rates, rule []byte

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&conn.ID, &conn.ReceivablesAccountID, &conn.AcquirerType, &conn.DisplayName,
		&conn.CredentialsEncrypted, &conn.Status, &conn.AutoSyncEnabled, &conn.SyncIntervalMinutes,
		&lastSyncAt, &lastSyncStatus, &lastSyncError,
		&conn.CreatedAt, &conn.UpdatedAt, &rates, &rule,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrConnectionNotFound
		}
		return nil, fmt.Errorf("repository: failed to query acquirer connection by id: %w", err)
	}
	if err := json.Unmarshal(rates, &conn.AgreedRates); err != nil {
		return nil, fmt.Errorf("repository: failed to read agreed rates: %w", err)
	}
	if err := json.Unmarshal(rule, &conn.ReversalRule); err != nil {
		return nil, fmt.Errorf("repository: failed to read reversal rule: %w", err)
	}

	if lastSyncAt.Valid {
		conn.LastSyncAt = &lastSyncAt.Time
	}
	if lastSyncStatus.Valid {
		conn.LastSyncStatus = lastSyncStatus.String
	}
	if lastSyncError.Valid {
		conn.LastSyncError = &lastSyncError.String
	}

	return &conn, nil
}

// ListConnectionsByAccountID retrieves all connections bound to a receivables account.
func (r *Repository) ListConnectionsByAccountID(ctx context.Context, accountID string) ([]domain.AcquirerConnection, error) {
	query := `
		SELECT id, receivables_account_id, acquirer_type, display_name,
		       credentials_encrypted, status, auto_sync_enabled, sync_interval_minutes,
		       last_sync_at, last_sync_status, last_sync_error,
		       created_at, updated_at
		FROM acquirer_connections
		WHERE receivables_account_id = $1
		ORDER BY created_at DESC
	`

	rows, err := r.db.QueryContext(ctx, query, accountID)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list connections by account: %w", err)
	}
	defer rows.Close()

	var connections []domain.AcquirerConnection
	for rows.Next() {
		var conn domain.AcquirerConnection
		var lastSyncAt sql.NullTime
		var lastSyncStatus, lastSyncError sql.NullString

		if err := rows.Scan(
			&conn.ID, &conn.ReceivablesAccountID, &conn.AcquirerType, &conn.DisplayName,
			&conn.CredentialsEncrypted, &conn.Status, &conn.AutoSyncEnabled, &conn.SyncIntervalMinutes,
			&lastSyncAt, &lastSyncStatus, &lastSyncError,
			&conn.CreatedAt, &conn.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan connection row: %w", err)
		}

		if lastSyncAt.Valid {
			conn.LastSyncAt = &lastSyncAt.Time
		}
		if lastSyncStatus.Valid {
			conn.LastSyncStatus = lastSyncStatus.String
		}
		if lastSyncError.Valid {
			conn.LastSyncError = &lastSyncError.String
		}

		connections = append(connections, conn)
	}

	return connections, rows.Err()
}

// ListActiveConnectionsForSync retrieves all active connections with auto-sync enabled.
func (r *Repository) ListActiveConnectionsForSync(ctx context.Context) ([]domain.AcquirerConnection, error) {
	query := `
		SELECT id, receivables_account_id, acquirer_type, display_name,
		       credentials_encrypted, status, auto_sync_enabled, sync_interval_minutes,
		       last_sync_at, last_sync_status, last_sync_error,
		       created_at, updated_at
		FROM acquirer_connections
		WHERE status = 'ACTIVE' AND auto_sync_enabled = true
	`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list active connections: %w", err)
	}
	defer rows.Close()

	var connections []domain.AcquirerConnection
	for rows.Next() {
		var conn domain.AcquirerConnection
		var lastSyncAt sql.NullTime
		var lastSyncStatus, lastSyncError sql.NullString

		if err := rows.Scan(
			&conn.ID, &conn.ReceivablesAccountID, &conn.AcquirerType, &conn.DisplayName,
			&conn.CredentialsEncrypted, &conn.Status, &conn.AutoSyncEnabled, &conn.SyncIntervalMinutes,
			&lastSyncAt, &lastSyncStatus, &lastSyncError,
			&conn.CreatedAt, &conn.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan active connection: %w", err)
		}

		if lastSyncAt.Valid {
			conn.LastSyncAt = &lastSyncAt.Time
		}
		if lastSyncStatus.Valid {
			conn.LastSyncStatus = lastSyncStatus.String
		}
		if lastSyncError.Valid {
			conn.LastSyncError = &lastSyncError.String
		}

		connections = append(connections, conn)
	}

	return connections, rows.Err()
}

// UpdateConnectionSyncState updates the last sync outcome.
func (r *Repository) UpdateConnectionSyncState(ctx context.Context, id string, syncStatus string, syncError *string, lastSyncAt time.Time) error {
	query := `
		UPDATE acquirer_connections
		SET last_sync_status = $2,
		    last_sync_error = $3,
		    last_sync_at = $4,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, id, syncStatus, syncError, lastSyncAt)
	if err != nil {
		return fmt.Errorf("repository: failed to update connection sync state: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrConnectionNotFound
	}

	return nil
}

// UpdateConnectionStatus updates the status enum.
func (r *Repository) UpdateConnectionStatus(ctx context.Context, id string, status domain.ConnectionStatus) error {
	query := `
		UPDATE acquirer_connections
		SET status = $2,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, id, status)
	if err != nil {
		return fmt.Errorf("repository: failed to update connection status: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrConnectionNotFound
	}

	return nil
}

// UpdateConnectionCredentials replaces the encrypted credentials and the status that goes with them.
func (r *Repository) UpdateConnectionCredentials(ctx context.Context, id, credentialsEncrypted string, status domain.ConnectionStatus) error {
	query := `
		UPDATE acquirer_connections
		SET credentials_encrypted = $2,
		    status = $3,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, id, credentialsEncrypted, status)
	if err != nil {
		return fmt.Errorf("repository: failed to update connection credentials: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("repository: failed to update connection credentials: %w", err)
	}
	if rows == 0 {
		return ErrConnectionNotFound
	}

	return nil
}

// SaveSaleWithInstallments atomically records a sale and its corresponding installment schedules.
func (r *Repository) SaveSaleWithInstallments(ctx context.Context, sale *domain.Sale) error {
	if sale.ID == "" {
		sale.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	sale.CreatedAt = now

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("repository: failed to begin sale transaction: %w", err)
	}
	defer tx.Rollback()

	saleQuery := `
		INSERT INTO acquirer_sales (
			id, connection_id, receivables_account_id, acquirer,
			nsu, tid, authorization_code, sale_date,
			gross_amount, total_mdr_fee, total_net_amount,
			installments_count, payment_method, card_brand, created_at, fee_estimated,
			customer_name, customer_document, customer_email, customer_phone, payer_name
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
		ON CONFLICT (connection_id, nsu) DO UPDATE SET
			fee_estimated = EXCLUDED.fee_estimated,
			gross_amount = EXCLUDED.gross_amount,
			total_mdr_fee = EXCLUDED.total_mdr_fee,
			total_net_amount = EXCLUDED.total_net_amount,
			customer_name = COALESCE(NULLIF(EXCLUDED.customer_name, ''), acquirer_sales.customer_name),
			customer_document = COALESCE(NULLIF(EXCLUDED.customer_document, ''), acquirer_sales.customer_document),
			customer_email = COALESCE(NULLIF(EXCLUDED.customer_email, ''), acquirer_sales.customer_email),
			customer_phone = COALESCE(NULLIF(EXCLUDED.customer_phone, ''), acquirer_sales.customer_phone),
			payer_name = COALESCE(NULLIF(EXCLUDED.payer_name, ''), acquirer_sales.payer_name),
			updated_at = NOW()
		RETURNING id
	`

	var customer domain.Customer
	if sale.Customer != nil {
		customer = *sale.Customer
	}
	var saleID string
	err = tx.QueryRowContext(ctx, saleQuery,
		sale.ID, sale.ConnectionID, sale.ReceivablesAccountID, sale.Acquirer,
		sale.NSU, sale.TID, sale.AuthorizationCode, sale.SaleDate,
		sale.GrossAmount, sale.TotalMDRFee, sale.TotalNetAmount,
		sale.InstallmentsCount, sale.PaymentMethod, sale.CardBrand, sale.CreatedAt, sale.FeeEstimated,
		customer.Name, customer.Document, customer.Email, customer.Phone, sale.PayerName,
	).Scan(&saleID)
	if err != nil {
		return fmt.Errorf("repository: failed to insert/update sale: %w", err)
	}
	sale.ID = saleID

	instQuery := `
		INSERT INTO receivables_installments (
			id, sale_id, connection_id, receivables_account_id,
			acquirer, nsu, installment_number,
			gross_amount, mdr_fee, net_amount,
			expected_settlement_date, status,
			midaz_receivable_tx_id, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (connection_id, nsu, installment_number) DO UPDATE SET
			gross_amount = EXCLUDED.gross_amount,
			mdr_fee = EXCLUDED.mdr_fee,
			net_amount = EXCLUDED.net_amount,
			expected_settlement_date = EXCLUDED.expected_settlement_date,
			midaz_receivable_tx_id = COALESCE(receivables_installments.midaz_receivable_tx_id, EXCLUDED.midaz_receivable_tx_id),
			updated_at = NOW()
		RETURNING id, status, midaz_funding_tx_id, midaz_receivable_tx_id
	`

	for idx := range sale.Installments {
		inst := &sale.Installments[idx]
		if inst.ID == "" {
			inst.ID = uuid.NewString()
		}
		inst.SaleID = sale.ID
		inst.ConnectionID = sale.ConnectionID
		inst.ReceivablesAccountID = sale.ReceivablesAccountID
		inst.Acquirer = sale.Acquirer
		inst.NSU = sale.NSU
		inst.CreatedAt = now
		inst.UpdatedAt = now
		if inst.Status == "" {
			inst.Status = domain.InstallmentStatusPendingSettlement
		}

		// RETURNING gives back the row as persisted: on a reprocessed sale this is the existing
		// installment (its real ID, status and the Midaz transactions already posted for it),
		// which lets the caller skip what was already booked.
		var (
			persistedID           string
			persistedStatus       string
			persistedFundingTx    sql.NullString
			persistedReceivableTx sql.NullString
		)
		err = tx.QueryRowContext(ctx, instQuery,
			inst.ID, inst.SaleID, inst.ConnectionID, inst.ReceivablesAccountID,
			inst.Acquirer, inst.NSU, inst.InstallmentNumber,
			inst.GrossAmount, inst.MDRFee, inst.NetAmount,
			inst.ExpectedSettlementDate, inst.Status,
			inst.MidazReceivableTxID, inst.CreatedAt, inst.UpdatedAt,
		).Scan(&persistedID, &persistedStatus, &persistedFundingTx, &persistedReceivableTx)
		if err != nil {
			return fmt.Errorf("repository: failed to insert installment %d: %w", inst.InstallmentNumber, err)
		}
		inst.ID = persistedID
		inst.Status = domain.InstallmentStatus(persistedStatus)
		inst.MidazFundingTxID = nullStringPtr(persistedFundingTx)
		inst.MidazReceivableTxID = nullStringPtr(persistedReceivableTx)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("repository: failed to commit sale transaction: %w", err)
	}

	return nil
}

// FindSaleByNSU finds a sale by connection and unique NSU.
func (r *Repository) FindSaleByNSU(ctx context.Context, connectionID, nsu string) (*domain.Sale, error) {
	query := `
		SELECT id, connection_id, receivables_account_id, acquirer,
		       nsu, tid, authorization_code, sale_date,
		       gross_amount, total_mdr_fee, total_net_amount,
		       installments_count, payment_method, card_brand, created_at, fee_estimated
		FROM acquirer_sales
		WHERE connection_id = $1 AND nsu = $2
	`

	var sale domain.Sale
	var tid, authCode, cardBrand sql.NullString

	err := r.db.QueryRowContext(ctx, query, connectionID, nsu).Scan(
		&sale.ID, &sale.ConnectionID, &sale.ReceivablesAccountID, &sale.Acquirer,
		&sale.NSU, &tid, &authCode, &sale.SaleDate,
		&sale.GrossAmount, &sale.TotalMDRFee, &sale.TotalNetAmount,
		&sale.InstallmentsCount, &sale.PaymentMethod, &cardBrand, &sale.CreatedAt, &sale.FeeEstimated,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSaleNotFound
		}
		return nil, fmt.Errorf("repository: failed to query sale: %w", err)
	}

	if tid.Valid {
		sale.TID = tid.String
	}
	if authCode.Valid {
		sale.AuthorizationCode = authCode.String
	}
	if cardBrand.Valid {
		sale.CardBrand = cardBrand.String
	}

	return &sale, nil
}

// FindInstallmentByReceivableCode queries an installment by acquirer, NSU, and installment index.
// Without connectionID, ErrInstallmentAmbiguous is returned when several connections have it.
func (r *Repository) FindInstallmentByReceivableCode(ctx context.Context, connectionID string, acquirer domain.AcquirerType, nsu string, installmentNumber int) (*domain.Installment, error) {
	query := `
		SELECT id, sale_id, connection_id, receivables_account_id,
		       acquirer, nsu, installment_number,
		       gross_amount, mdr_fee, net_amount,
		       expected_settlement_date, actual_settlement_date, status,
		       midaz_receivable_tx_id, midaz_settlement_tx_id,
		       reconciliation_id, acquirer_debit_amount, debit_reconciliation_id,
		       created_at, updated_at
		FROM receivables_installments
		WHERE acquirer = $1 AND nsu = $2 AND installment_number = $3 AND ($4 = '' OR connection_id = NULLIF($4, '')::uuid)
		LIMIT 2
	`

	var inst domain.Installment
	var actualSettlementDate sql.NullTime
	var midazRecTxID, midazSettleTxID, reconciliationID sql.NullString

	rows, err := r.db.QueryContext(ctx, query, acquirer, nsu, installmentNumber, connectionID)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query installment by code: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("repository: failed to query installment by code: %w", err)
		}
		return nil, ErrInstallmentNotFound
	}
	err = rows.Scan(
		&inst.ID, &inst.SaleID, &inst.ConnectionID, &inst.ReceivablesAccountID,
		&inst.Acquirer, &inst.NSU, &inst.InstallmentNumber,
		&inst.GrossAmount, &inst.MDRFee, &inst.NetAmount,
		&inst.ExpectedSettlementDate, &actualSettlementDate, &inst.Status,
		&midazRecTxID, &midazSettleTxID,
		&reconciliationID, &inst.AcquirerDebitAmount, &inst.DebitReconciliationID,
		&inst.CreatedAt, &inst.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query installment by code: %w", err)
	}
	if rows.Next() {
		return nil, domain.ErrInstallmentAmbiguous
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repository: failed to query installment by code: %w", err)
	}

	if actualSettlementDate.Valid {
		inst.ActualSettlementDate = &actualSettlementDate.Time
	}
	if midazRecTxID.Valid {
		inst.MidazReceivableTxID = &midazRecTxID.String
	}
	if midazSettleTxID.Valid {
		inst.MidazSettlementTxID = &midazSettleTxID.String
	}
	if reconciliationID.Valid {
		inst.ReconciliationID = &reconciliationID.String
	}

	return &inst, nil
}

// UpdateInstallmentFundingTxID links the D+0 funding Midaz transaction ID to the installment.
func (r *Repository) UpdateInstallmentFundingTxID(ctx context.Context, installmentID, txID string) error {
	query := `
		UPDATE receivables_installments
		SET midaz_funding_tx_id = $2,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, installmentID, txID)
	if err != nil {
		return fmt.Errorf("repository: failed to update installment funding tx id: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrInstallmentNotFound
	}

	return nil
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid || v.String == "" {
		return nil
	}
	s := v.String
	return &s
}

// UpdateInstallmentReceivableTxID links the initial D+0 Midaz transaction ID to the installment.
func (r *Repository) UpdateInstallmentReceivableTxID(ctx context.Context, installmentID, txID string) error {
	query := `
		UPDATE receivables_installments
		SET midaz_receivable_tx_id = $2,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, installmentID, txID)
	if err != nil {
		return fmt.Errorf("repository: failed to update installment receivable tx id: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrInstallmentNotFound
	}

	return nil
}

// MarkInstallmentReconciled flags the installment as reconciled and links the settlement transaction.
func (r *Repository) MarkInstallmentReconciled(ctx context.Context, installmentID, midazSettlementTxID, reconciliationID string, settlementDate time.Time) error {
	query := `
		UPDATE receivables_installments
		SET status = 'RECONCILED',
		    midaz_settlement_tx_id = $2,
		    reconciliation_id = $3,
		    actual_settlement_date = $4,
		    updated_at = NOW()
		WHERE id = $1
	`

	res, err := r.db.ExecContext(ctx, query, installmentID, midazSettlementTxID, reconciliationID, settlementDate)
	if err != nil {
		return fmt.Errorf("repository: failed to mark installment reconciled: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrInstallmentNotFound
	}

	return nil
}

// ListInstallmentsBySale lists every installment of a sale, identified by connection and NSU.
func (r *Repository) ListInstallmentsBySale(ctx context.Context, connectionID, nsu string) ([]domain.Installment, error) {
	query := `
		SELECT id, sale_id, connection_id, receivables_account_id,
		       acquirer, nsu, installment_number,
		       gross_amount, mdr_fee, net_amount,
		       expected_settlement_date, actual_settlement_date, status,
		       midaz_receivable_tx_id, midaz_settlement_tx_id,
		       reconciliation_id,
		       midaz_funding_tx_id, reversal_reason, reversed_at, acquirer_debit_amount,
		       lost_fee, debit_reconciliation_id, debited_at,
		       created_at, updated_at
		FROM receivables_installments
		WHERE connection_id = $1 AND nsu = $2
		ORDER BY installment_number ASC
	`

	rows, err := r.db.QueryContext(ctx, query, connectionID, nsu)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list installments by sale: %w", err)
	}
	defer rows.Close()

	var installments []domain.Installment
	for rows.Next() {
		var inst domain.Installment
		var actualSettlementDate, reversedAt sql.NullTime
		var midazRecTxID, midazSettleTxID, reconciliationID, fundingTxID, reversalReason sql.NullString
		var debitAmount decimal.NullDecimal

		if err := rows.Scan(
			&inst.ID, &inst.SaleID, &inst.ConnectionID, &inst.ReceivablesAccountID,
			&inst.Acquirer, &inst.NSU, &inst.InstallmentNumber,
			&inst.GrossAmount, &inst.MDRFee, &inst.NetAmount,
			&inst.ExpectedSettlementDate, &actualSettlementDate, &inst.Status,
			&midazRecTxID, &midazSettleTxID,
			&reconciliationID,
			&fundingTxID, &reversalReason, &reversedAt, &debitAmount,
			&inst.LostFee, &inst.DebitReconciliationID, &inst.DebitedAt,
			&inst.CreatedAt, &inst.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan installment: %w", err)
		}

		if actualSettlementDate.Valid {
			inst.ActualSettlementDate = &actualSettlementDate.Time
		}
		if midazRecTxID.Valid {
			inst.MidazReceivableTxID = &midazRecTxID.String
		}
		if midazSettleTxID.Valid {
			inst.MidazSettlementTxID = &midazSettleTxID.String
		}
		if reconciliationID.Valid {
			inst.ReconciliationID = &reconciliationID.String
		}
		if fundingTxID.Valid {
			inst.MidazFundingTxID = &fundingTxID.String
		}
		if reversalReason.Valid {
			inst.ReversalReason = &reversalReason.String
		}
		if reversedAt.Valid {
			inst.ReversedAt = &reversedAt.Time
		}
		if debitAmount.Valid {
			inst.AcquirerDebitAmount = &debitAmount.Decimal
		}

		installments = append(installments, inst)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repository: failed iterating installments: %w", err)
	}

	return installments, nil
}

// MarkInstallmentReversed records a cancellation or chargeback on the installment.
func (r *Repository) MarkInstallmentReversed(ctx context.Context, installmentID string, reversal domain.InstallmentReversal) error {
	query := `
		UPDATE receivables_installments
		SET status = $2,
		    reversal_reason = $3,
		    reversed_at = $4,
		    acquirer_debit_amount = $5,
		    lost_fee = $6,
		    updated_at = NOW()
		WHERE id = $1
	`

	var debitAmount decimal.NullDecimal
	if reversal.AcquirerDebitAmount != nil {
		debitAmount = decimal.NullDecimal{Decimal: *reversal.AcquirerDebitAmount, Valid: true}
	}

	res, err := r.db.ExecContext(ctx, query, installmentID, reversal.Status, reversal.Reason, reversal.ReversedAt, debitAmount, reversal.LostFee)
	if err != nil {
		return fmt.Errorf("repository: failed to mark installment reversed: %w", err)
	}

	rows, err := res.RowsAffected()
	if err != nil || rows == 0 {
		return ErrInstallmentNotFound
	}

	return nil
}

// MarkDebitTaken records the deposit the acquirer took AcquirerDebitAmount from.
func (r *Repository) MarkDebitTaken(ctx context.Context, installmentID, reconciliationID string, day time.Time) error {
	res, err := r.db.ExecContext(ctx, `UPDATE receivables_installments
		SET debit_reconciliation_id = $2, debited_at = $3, updated_at = NOW() WHERE id = $1`, installmentID, reconciliationID, day)
	if err != nil {
		return fmt.Errorf("repository: failed to mark debit taken: %w", err)
	}
	if rows, err := res.RowsAffected(); err != nil || rows == 0 {
		return ErrInstallmentNotFound
	}
	return nil
}

// GetReceivablesCalendar queries the installment agenda with dynamic filters.
func (r *Repository) GetReceivablesCalendar(ctx context.Context, filter domain.CalendarFilter) ([]domain.Installment, error) {
	var conditions []string
	var args []any
	argID := 1

	if filter.ReceivablesAccountID != "" {
		conditions = append(conditions, fmt.Sprintf("receivables_account_id = $%d", argID))
		args = append(args, filter.ReceivablesAccountID)
		argID++
	}

	if filter.CompanyID != "" {
		conditions = append(conditions, fmt.Sprintf("receivables_account_id IN (SELECT id FROM receivables_accounts WHERE company_id = $%d)", argID))
		args = append(args, filter.CompanyID)
		argID++
	}

	if filter.ConnectionID != "" {
		conditions = append(conditions, fmt.Sprintf("connection_id = $%d", argID))
		args = append(args, filter.ConnectionID)
		argID++
	}

	if filter.Acquirer != nil {
		conditions = append(conditions, fmt.Sprintf("acquirer = $%d", argID))
		args = append(args, *filter.Acquirer)
		argID++
	}

	if filter.Status != nil {
		conditions = append(conditions, fmt.Sprintf("status = $%d", argID))
		args = append(args, *filter.Status)
		argID++
	}

	if filter.StartDate != nil {
		conditions = append(conditions, fmt.Sprintf("expected_settlement_date >= $%d", argID))
		args = append(args, *filter.StartDate)
		argID++
	}

	if filter.EndDate != nil {
		conditions = append(conditions, fmt.Sprintf("expected_settlement_date <= $%d", argID))
		args = append(args, *filter.EndDate)
		argID++
	}

	limit := 100
	if filter.Limit > 0 {
		limit = filter.Limit
	}
	offset := 0
	if filter.Offset > 0 {
		offset = filter.Offset
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT i.id, i.sale_id, i.connection_id, i.receivables_account_id,
		       i.acquirer, i.nsu, i.installment_number,
		       i.gross_amount, i.mdr_fee, i.net_amount,
		       i.expected_settlement_date, i.actual_settlement_date, i.status,
		       i.midaz_receivable_tx_id, i.midaz_settlement_tx_id,
		       i.reconciliation_id, i.reversal_reason, i.reversed_at, i.acquirer_debit_amount, i.lost_fee, i.debit_reconciliation_id, i.debited_at,
		       i.created_at, i.updated_at,
		       s.sale_date, s.payment_method, s.card_brand, s.installments_count, s.fee_estimated
		FROM (
			SELECT * FROM receivables_installments
			%s
			ORDER BY expected_settlement_date ASC, id ASC
			LIMIT $%d OFFSET $%d
		) i
		LEFT JOIN acquirer_sales s ON s.id = i.sale_id
		ORDER BY i.expected_settlement_date ASC, i.id ASC
	`, whereClause, argID, argID+1)

	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query receivables calendar: %w", err)
	}
	defer rows.Close()

	var installments []domain.Installment
	for rows.Next() {
		var inst domain.Installment
		var actualSettlementDate sql.NullTime
		var midazRecTxID, midazSettleTxID, reconciliationID, reversalReason sql.NullString
		var reversedAt sql.NullTime
		var acquirerDebit decimal.NullDecimal
		var saleDate sql.NullTime
		var paymentMethod, cardBrand sql.NullString
		var installmentsCount sql.NullInt64
		var feeEstimated sql.NullBool

		if err := rows.Scan(
			&inst.ID, &inst.SaleID, &inst.ConnectionID, &inst.ReceivablesAccountID,
			&inst.Acquirer, &inst.NSU, &inst.InstallmentNumber,
			&inst.GrossAmount, &inst.MDRFee, &inst.NetAmount,
			&inst.ExpectedSettlementDate, &actualSettlementDate, &inst.Status,
			&midazRecTxID, &midazSettleTxID,
			&reconciliationID, &reversalReason, &reversedAt, &acquirerDebit, &inst.LostFee, &inst.DebitReconciliationID, &inst.DebitedAt,
			&inst.CreatedAt, &inst.UpdatedAt,
			&saleDate, &paymentMethod, &cardBrand, &installmentsCount, &feeEstimated,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan calendar installment: %w", err)
		}

		if actualSettlementDate.Valid {
			inst.ActualSettlementDate = &actualSettlementDate.Time
		}
		if midazRecTxID.Valid {
			inst.MidazReceivableTxID = &midazRecTxID.String
		}
		if midazSettleTxID.Valid {
			inst.MidazSettlementTxID = &midazSettleTxID.String
		}
		if reconciliationID.Valid {
			inst.ReconciliationID = &reconciliationID.String
		}
		if reversalReason.Valid {
			inst.ReversalReason = &reversalReason.String
		}
		if reversedAt.Valid {
			inst.ReversedAt = &reversedAt.Time
		}
		if acquirerDebit.Valid {
			inst.AcquirerDebitAmount = &acquirerDebit.Decimal
		}
		if saleDate.Valid {
			inst.SaleDate = &saleDate.Time
		}
		inst.PaymentMethod, inst.CardBrand, inst.InstallmentsCount = paymentMethod.String, cardBrand.String, int(installmentsCount.Int64)
		inst.FeeEstimated = feeEstimated.Bool

		installments = append(installments, inst)
	}

	return installments, rows.Err()
}
