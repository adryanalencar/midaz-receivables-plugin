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
	"github.com/lib/pq"
)

const (
	defaultSalesLimit = 50
	maxSalesLimit     = 200

	// todayInBrazil is the day the acquirers count from.
	todayInBrazil = `(NOW() AT TIME ZONE 'America/Sao_Paulo')::date`
)

// ListAgenda sums the unpaid installments by expected day and connection.
func (r *Repository) ListAgenda(ctx context.Context, companyID, connectionID string) ([]domain.AgendaEntry, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT to_char(i.expected_settlement_date, 'YYYY-MM-DD'), i.connection_id, i.acquirer, COUNT(*),
		       SUM(i.gross_amount), SUM(i.mdr_fee), SUM(i.net_amount),
		       i.expected_settlement_date < `+todayInBrazil+`
		FROM receivables_installments i
		JOIN receivables_accounts a ON a.id = i.receivables_account_id
		WHERE i.status IN ('PENDING_SETTLEMENT', 'OVERDUE')
		  AND ($1::uuid IS NULL OR a.company_id = $1::uuid)
		  AND ($2::uuid IS NULL OR i.connection_id = $2::uuid)
		GROUP BY i.expected_settlement_date, i.connection_id, i.acquirer
		ORDER BY i.expected_settlement_date, i.acquirer, i.connection_id
	`, optional(companyID), optional(connectionID))
	if err != nil {
		return nil, fmt.Errorf("repository: failed to query agenda: %w", err)
	}
	defer rows.Close()

	items := []domain.AgendaEntry{}
	for rows.Next() {
		var e domain.AgendaEntry
		if err := rows.Scan(&e.Date, &e.ConnectionID, &e.Acquirer, &e.Count, &e.GrossAmount, &e.FeeAmount, &e.NetAmount, &e.Overdue); err != nil {
			return nil, fmt.Errorf("repository: failed to scan agenda: %w", err)
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

// salesCTE names every sale of a company ($1) with its day in Brazil and its status. Some acquirer files
// bring the day without the time, stored as midnight UTC: converting it would move the sale to the day before.
const salesCTE = `
	WITH sales AS (
		SELECT s.id, s.connection_id, s.acquirer, s.nsu, COALESCE(s.authorization_code, '') AS authorization_code,
		       s.sale_date, day.value AS sale_day, s.gross_amount, s.total_mdr_fee, s.total_net_amount,
		       s.installments_count, s.payment_method, COALESCE(s.card_brand, '') AS card_brand, s.fee_estimated,
		       s.customer_name, s.customer_document, s.customer_email, s.customer_phone, s.payer_name,
		       COALESCE(a.company_id::text, '') AS company_id,
		       GREATEST(s.updated_at, a.updated_at, i.updated_at) AS updated_at,
		       CASE WHEN i.chargeback > 0 THEN 'CHARGEBACK'
		            WHEN i.cancelled > 0 THEN 'CANCELLED'
		            WHEN i.settled = i.total AND i.total > 0 THEN 'SETTLED'
		            WHEN i.next_date < ` + todayInBrazil + ` THEN 'OVERDUE'
		            ELSE 'OPEN' END AS status,
		       i.settled, i.next_date, COALESCE(to_char(i.reversed_at AT TIME ZONE 'America/Sao_Paulo', 'YYYY-MM-DD'), '') AS reversed_day,
		       i.reversed_amount, i.returned_fee, i.lost_fee, i.pending_debit
		FROM acquirer_sales s
		JOIN receivables_accounts a ON a.id = s.receivables_account_id
		CROSS JOIN LATERAL (
			SELECT CASE WHEN (s.sale_date AT TIME ZONE 'UTC')::time = '00:00'
			            THEN (s.sale_date AT TIME ZONE 'UTC')::date
			            ELSE (s.sale_date AT TIME ZONE 'America/Sao_Paulo')::date END AS value
		) day
		CROSS JOIN LATERAL (
			SELECT COUNT(*) AS total,
			       MAX(updated_at) AS updated_at,
			       COUNT(*) FILTER (WHERE status = 'RECONCILED') AS settled,
			       COUNT(*) FILTER (WHERE status = 'CANCELLED') AS cancelled,
			       COUNT(*) FILTER (WHERE status = 'CHARGEBACK') AS chargeback,
			       MIN(COALESCE(reversed_at, updated_at)) FILTER (WHERE status IN ('CANCELLED', 'CHARGEBACK')) AS reversed_at,
			       SUM(gross_amount) FILTER (WHERE status IN ('CANCELLED', 'CHARGEBACK')) AS reversed_amount,
			       SUM(mdr_fee - lost_fee) FILTER (WHERE status IN ('CANCELLED', 'CHARGEBACK')) AS returned_fee,
			       SUM(lost_fee) FILTER (WHERE status IN ('CANCELLED', 'CHARGEBACK')) AS lost_fee,
			       SUM(CASE WHEN debit_reconciliation_id IS NULL THEN COALESCE(acquirer_debit_amount, 0) ELSE 0 END)
			           FILTER (WHERE status IN ('CANCELLED', 'CHARGEBACK')) AS pending_debit,
			       MIN(expected_settlement_date) FILTER (WHERE status IN ('PENDING_SETTLEMENT', 'OVERDUE')) AS next_date
			FROM receivables_installments
			WHERE connection_id = s.connection_id AND nsu = s.nsu -- indexed, sale_id is not
		) i
		WHERE $1::uuid IS NULL OR a.company_id = $1::uuid
	)`

const saleColumns = `id, connection_id, acquirer, nsu, authorization_code, sale_date, to_char(sale_day, 'YYYY-MM-DD'),
	gross_amount, total_mdr_fee, total_net_amount, installments_count, payment_method, card_brand,
	status, settled, next_date, fee_estimated, customer_name, customer_document, customer_email, customer_phone, payer_name,
	reversed_day, reversed_amount, returned_fee, lost_fee, pending_debit`

// scanSale reads saleColumns; first receives the columns selected before them.
func scanSale(row interface{ Scan(...any) error }, first ...any) (*domain.SaleView, error) {
	var s domain.SaleView
	var c domain.Customer
	err := row.Scan(append(first, &s.ID, &s.ConnectionID, &s.Acquirer, &s.NSU, &s.AuthorizationCode, &s.SaleDate, &s.SaleDay,
		&s.GrossAmount, &s.FeeAmount, &s.NetAmount, &s.InstallmentsCount, &s.PaymentMethod, &s.CardBrand,
		&s.Status, &s.SettledCount, &s.NextDate, &s.FeeEstimated, &c.Name, &c.Document, &c.Email, &c.Phone, &s.PayerName,
		&s.ReversedDay, &s.ReversedAmount, &s.ReturnedFee, &s.LostFee, &s.PendingDebit)...)
	if c != (domain.Customer{}) {
		s.Customer = &c
	}
	return &s, err
}

// ListSales returns one page of sales, newest first, and the totals of every page.
func (r *Repository) ListSales(ctx context.Context, filter domain.SaleListFilter) ([]domain.SaleView, *domain.SalesTotals, error) {
	args := []any{optional(filter.CompanyID)}
	where := "TRUE"
	add := func(condition string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(condition, len(args))
	}
	if filter.ConnectionID != "" {
		add("connection_id = $%d::uuid", filter.ConnectionID)
	}
	if filter.NSU != "" {
		add("starts_with(nsu, $%d)", filter.NSU)
	}
	if len(filter.Statuses) > 0 {
		add("status = ANY($%d)", pq.Array(filter.Statuses))
	}
	if filter.From != nil {
		add("sale_day >= $%d::date", filter.From.Format("2006-01-02"))
	}
	if filter.To != nil {
		add("sale_day <= $%d::date", filter.To.Format("2006-01-02"))
	}
	if filter.ReversedFrom != nil {
		add("NULLIF(reversed_day, '')::date >= $%d::date", filter.ReversedFrom.Format("2006-01-02"))
	}
	if filter.ReversedTo != nil {
		add("NULLIF(reversed_day, '')::date <= $%d::date", filter.ReversedTo.Format("2006-01-02"))
	}

	const reversed = `status IN ('CANCELLED', 'CHARGEBACK')`
	var t domain.SalesTotals
	err := r.db.QueryRowContext(ctx, salesCTE+strings.ReplaceAll(`
		SELECT COUNT(*),
		       COALESCE(SUM(gross_amount) FILTER (WHERE NOT @reversed), 0),
		       COALESCE(SUM(total_mdr_fee) FILTER (WHERE NOT @reversed), 0),
		       COALESCE(SUM(total_net_amount) FILTER (WHERE NOT @reversed), 0),
		       COUNT(*) FILTER (WHERE @reversed),
		       COALESCE(SUM(gross_amount) FILTER (WHERE @reversed), 0)
		FROM sales WHERE `, "@reversed", reversed)+where, args...,
	).Scan(&t.Count, &t.GrossAmount, &t.FeeAmount, &t.NetAmount, &t.ReversedCount, &t.ReversedAmount)
	if err != nil {
		return nil, nil, fmt.Errorf("repository: failed to total sales: %w", err)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = defaultSalesLimit
	}
	args = append(args, min(limit, maxSalesLimit), max(filter.Offset, 0))
	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`%s SELECT %s FROM sales WHERE %s
		ORDER BY sale_date DESC, id LIMIT $%d OFFSET $%d`, salesCTE, saleColumns, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, nil, fmt.Errorf("repository: failed to list sales: %w", err)
	}
	defer rows.Close()

	items := []domain.SaleView{}
	for rows.Next() {
		s, err := scanSale(rows)
		if err != nil {
			return nil, nil, fmt.Errorf("repository: failed to scan sale: %w", err)
		}
		items = append(items, *s)
	}
	return items, &t, rows.Err()
}

// ReportSales sums the sales by month, connection and kind.
func (r *Repository) ReportSales(ctx context.Context, filter domain.SalesReportFilter) ([]domain.SalesSlice, error) {
	rows, err := r.db.QueryContext(ctx, salesCTE+`, kinds AS (
			SELECT to_char(sale_day, 'YYYY-MM') AS month, connection_id, acquirer, payment_method, card_brand, installments_count, fee_estimated,
			       COUNT(*) FILTER (WHERE NOT reversed) AS count,
			       COALESCE(SUM(gross_amount) FILTER (WHERE NOT reversed), 0) AS gross,
			       COALESCE(SUM(total_mdr_fee) FILTER (WHERE NOT reversed), 0) AS fee,
			       COUNT(*) FILTER (WHERE reversed) AS reversed_count,
			       COALESCE(SUM(gross_amount) FILTER (WHERE reversed), 0) AS reversed_gross
			FROM (SELECT *, status IN ('CANCELLED', 'CHARGEBACK') AS reversed FROM sales) s
			WHERE ($2::uuid IS NULL OR connection_id = $2::uuid)
			  AND ($3::date IS NULL OR sale_day >= $3::date) AND ($4::date IS NULL OR sale_day <= $4::date)
			GROUP BY 1, 2, 3, 4, 5, 6, 7
		)
		SELECT k.*, c.agreed_rates FROM kinds k JOIN acquirer_connections c ON c.id = k.connection_id
		ORDER BY k.month, k.connection_id, k.gross DESC, k.payment_method, k.card_brand, k.installments_count, k.fee_estimated`,
		optional(filter.CompanyID), optional(filter.ConnectionID), day(filter.From), day(filter.To))
	if err != nil {
		return nil, fmt.Errorf("repository: failed to report sales: %w", err)
	}
	defer rows.Close()

	items := []domain.SalesSlice{}
	for rows.Next() {
		var s domain.SalesSlice
		var table []byte
		if err := rows.Scan(&s.Month, &s.ConnectionID, &s.Acquirer, &s.PaymentMethod, &s.CardBrand, &s.InstallmentsCount, &s.FeeEstimated,
			&s.Count, &s.GrossAmount, &s.FeeAmount, &s.ReversedCount, &s.ReversedAmount, &table); err != nil {
			return nil, fmt.Errorf("repository: failed to scan sales report: %w", err)
		}
		var rates []domain.AgreedRate
		if err := json.Unmarshal(table, &rates); err != nil {
			return nil, fmt.Errorf("repository: failed to read agreed rates: %w", err)
		}
		// The whole sum counts as one sale: the cents may differ a little from the sum of each fee.
		fee, err := domain.EstimateFee(rates, &domain.Sale{GrossAmount: s.GrossAmount, PaymentMethod: s.PaymentMethod, CardBrand: s.CardBrand, InstallmentsCount: s.InstallmentsCount})
		if err == nil {
			s.AgreedFee = &fee
		} else if !errors.Is(err, domain.ErrNoAgreedRate) {
			return nil, err
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

// ReportLosses sums the sales undone, by the month in which that happened.
func (r *Repository) ReportLosses(ctx context.Context, filter domain.SalesReportFilter) ([]domain.LossSlice, error) {
	rows, err := r.db.QueryContext(ctx, salesCTE+`
		SELECT left(reversed_day, 7), connection_id, acquirer, status, COUNT(*), SUM(reversed_amount), SUM(lost_fee), SUM(pending_debit)
		FROM sales
		WHERE reversed_day <> '' AND ($2::uuid IS NULL OR connection_id = $2::uuid)
		  AND ($3::text IS NULL OR reversed_day >= $3::text) AND ($4::text IS NULL OR reversed_day <= $4::text)
		GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 4`,
		optional(filter.CompanyID), optional(filter.ConnectionID), day(filter.From), day(filter.To))
	if err != nil {
		return nil, fmt.Errorf("repository: failed to report losses: %w", err)
	}
	defer rows.Close()

	items := []domain.LossSlice{}
	for rows.Next() {
		var s domain.LossSlice
		if err := rows.Scan(&s.Month, &s.ConnectionID, &s.Acquirer, &s.Status, &s.Count, &s.ReversedAmount, &s.LostFee, &s.PendingDebit); err != nil {
			return nil, fmt.Errorf("repository: failed to scan losses report: %w", err)
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

func day(at *time.Time) sql.NullString {
	if at == nil {
		return sql.NullString{}
	}
	return optional(at.Format("2006-01-02"))
}

// ListSaleChanges pages by position (moment of the change, then id) instead of offset: a sale that changes
// while the caller reads moves to the end of the list and does not push another one out of the next page.
func (r *Repository) ListSaleChanges(ctx context.Context, cursor domain.SaleChangeCursor, limit int) ([]domain.SaleChange, error) {
	if limit <= 0 {
		limit = maxSalesLimit
	}
	rows, err := r.db.QueryContext(ctx, salesCTE+` SELECT company_id, updated_at, `+saleColumns+` FROM sales
		WHERE (updated_at, id) > ($2::timestamptz, COALESCE($3::uuid, '00000000-0000-0000-0000-000000000000'))
		ORDER BY updated_at, id LIMIT $4`,
		sql.NullString{}, cursor.Since, optional(cursor.AfterID), min(limit, maxSalesLimit))
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list sale changes: %w", err)
	}
	defer rows.Close()

	items := []domain.SaleChange{}
	for rows.Next() {
		var change domain.SaleChange
		sale, err := scanSale(rows, &change.CompanyID, &change.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("repository: failed to scan sale change: %w", err)
		}
		change.SaleView = *sale
		items = append(items, change)
	}
	return items, rows.Err()
}

// GetSale returns a sale of the company with its installments.
func (r *Repository) GetSale(ctx context.Context, companyID, id string) (*domain.SaleDetail, error) {
	sale, err := scanSale(r.db.QueryRowContext(ctx,
		salesCTE+` SELECT `+saleColumns+` FROM sales WHERE id = $2::uuid`, optional(companyID), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrSaleNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("repository: failed to get sale: %w", err)
	}

	installments, err := r.ListInstallmentsBySale(ctx, sale.ConnectionID, sale.NSU)
	if err != nil {
		return nil, err
	}
	return &domain.SaleDetail{SaleView: *sale, Installments: installments}, nil
}

func optional(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}
