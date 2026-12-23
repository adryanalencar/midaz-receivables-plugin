package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
)

// ListConnectionOverviews returns the connections, oldest first, with their totals. The credentials are
// not read. Dates are compared with today in Brazil, where the acquirers schedule the payments.
func (r *Repository) ListConnectionOverviews(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	query := `
		WITH today AS (SELECT (NOW() AT TIME ZONE 'America/Sao_Paulo')::date AS day)
		SELECT c.id, c.receivables_account_id, c.acquirer_type, c.display_name, c.status,
		       c.auto_sync_enabled, c.sync_interval_minutes, c.last_sync_at, COALESCE(c.last_sync_status, ''),
		       c.last_sync_error, c.created_at, c.updated_at,
		       open.amount, open.overdue, upcoming.day, upcoming.amount,
		       recent.count, recent.gross, recent.fee
		FROM acquirer_connections c
		JOIN receivables_accounts a ON a.id = c.receivables_account_id
		CROSS JOIN today
		CROSS JOIN LATERAL (
			SELECT COALESCE(SUM(i.net_amount), 0) AS amount,
			       COALESCE(SUM(i.net_amount) FILTER (WHERE i.expected_settlement_date < today.day), 0) AS overdue
			FROM receivables_installments i
			WHERE i.connection_id = c.id AND i.status IN ('PENDING_SETTLEMENT', 'OVERDUE')
		) open
		LEFT JOIN LATERAL (
			SELECT i.expected_settlement_date AS day, SUM(i.net_amount) AS amount
			FROM receivables_installments i
			WHERE i.connection_id = c.id AND i.status IN ('PENDING_SETTLEMENT', 'OVERDUE')
			  AND i.expected_settlement_date >= today.day
			GROUP BY i.expected_settlement_date
			ORDER BY i.expected_settlement_date
			LIMIT 1
		) upcoming ON true
		CROSS JOIN LATERAL (
			SELECT COUNT(*) AS count, COALESCE(SUM(s.gross_amount), 0) AS gross, COALESCE(SUM(s.total_mdr_fee), 0) AS fee
			FROM acquirer_sales s
			WHERE s.connection_id = c.id AND s.sale_date >= NOW() - make_interval(days => $2)
			  AND NOT EXISTS (SELECT 1 FROM receivables_installments i WHERE i.sale_id = s.id AND i.status = 'CANCELLED')
		) recent
		WHERE $1::uuid IS NULL OR a.company_id = $1::uuid
		ORDER BY c.created_at, c.id
	`

	rows, err := r.db.QueryContext(ctx, query, sql.NullString{String: companyID, Valid: companyID != ""}, domain.SalesFeeWindowDays)
	if err != nil {
		return nil, fmt.Errorf("repository: failed to list connection overviews: %w", err)
	}
	defer rows.Close()

	items := []domain.ConnectionOverview{}
	for rows.Next() {
		var o domain.ConnectionOverview
		var nextAmount decimal.NullDecimal
		if err := rows.Scan(
			&o.ID, &o.ReceivablesAccountID, &o.AcquirerType, &o.DisplayName, &o.Status,
			&o.AutoSyncEnabled, &o.SyncIntervalMinutes, &o.LastSyncAt, &o.LastSyncStatus,
			&o.LastSyncError, &o.CreatedAt, &o.UpdatedAt,
			&o.Receivable.Amount, &o.Receivable.OverdueAmount, &o.Receivable.NextDate, &nextAmount,
			&o.RecentSales.Count, &o.RecentSales.GrossAmount, &o.RecentSales.FeeAmount,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan connection overview: %w", err)
		}
		if nextAmount.Valid {
			o.Receivable.NextAmount = &nextAmount.Decimal
		}
		items = append(items, o)
	}

	return items, rows.Err()
}
