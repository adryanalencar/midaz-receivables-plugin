package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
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
		       recent.count, recent.gross, recent.fee, recent.fees, c.agreed_rates, c.reversal_rule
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
			SELECT COALESCE(SUM(kind.count), 0) AS count, COALESCE(SUM(kind.gross), 0) AS gross, COALESCE(SUM(kind.fee), 0) AS fee,
			       COALESCE(jsonb_agg(jsonb_build_object(
			           'cardBrand', kind.brand, 'paymentMethod', kind.method, 'installmentsCount', kind.installments,
			           'count', kind.count, 'grossAmount', kind.gross, 'feeAmount', kind.fee
			       ) ORDER BY kind.brand, kind.method, kind.installments) FILTER (WHERE NOT kind.estimated), '[]') AS fees
			FROM (
				SELECT COALESCE(s.card_brand, '') AS brand, s.payment_method AS method, s.installments_count AS installments,
				       s.fee_estimated AS estimated,
				       COUNT(*) AS count, SUM(s.gross_amount) AS gross, SUM(s.total_mdr_fee) AS fee
				FROM acquirer_sales s
				WHERE s.connection_id = c.id AND s.sale_date >= NOW() - make_interval(days => $2)
				  AND NOT EXISTS (SELECT 1 FROM receivables_installments i WHERE i.sale_id = s.id AND i.status = 'CANCELLED')
				GROUP BY 1, 2, 3, 4
			) kind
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
		var fees, agreed, rule []byte
		if err := rows.Scan(
			&o.ID, &o.ReceivablesAccountID, &o.AcquirerType, &o.DisplayName, &o.Status,
			&o.AutoSyncEnabled, &o.SyncIntervalMinutes, &o.LastSyncAt, &o.LastSyncStatus,
			&o.LastSyncError, &o.CreatedAt, &o.UpdatedAt,
			&o.Receivable.Amount, &o.Receivable.OverdueAmount, &o.Receivable.NextDate, &nextAmount,
			&o.RecentSales.Count, &o.RecentSales.GrossAmount, &o.RecentSales.FeeAmount, &fees, &agreed, &rule,
		); err != nil {
			return nil, fmt.Errorf("repository: failed to scan connection overview: %w", err)
		}
		if err := json.Unmarshal(fees, &o.Fees); err != nil {
			return nil, fmt.Errorf("repository: failed to read connection fees: %w", err)
		}
		if err := json.Unmarshal(agreed, &o.AgreedRates); err != nil {
			return nil, fmt.Errorf("repository: failed to read agreed rates: %w", err)
		}
		if err := json.Unmarshal(rule, &o.Reversal); err != nil {
			return nil, fmt.Errorf("repository: failed to read reversal rule: %w", err)
		}
		if nextAmount.Valid {
			o.Receivable.NextAmount = &nextAmount.Decimal
		}
		items = append(items, o)
	}

	return items, rows.Err()
}

// ReplaceAgreedRates stores the whole table of rates agreed with the acquirer.
func (r *Repository) ReplaceAgreedRates(ctx context.Context, id string, rates []domain.AgreedRate) error {
	table, err := agreedRatesJSON(rates)
	if err != nil {
		return err
	}
	return r.replaceSetting(ctx, id, "agreed_rates", table)
}

// ReplaceReversalRule stores when the acquirer gives the fee back. It holds for the next sales undone.
func (r *Repository) ReplaceReversalRule(ctx context.Context, id string, rule domain.ReversalRule) error {
	value, err := json.Marshal(rule)
	if err != nil {
		return fmt.Errorf("repository: failed to serialize reversal rule: %w", err)
	}
	return r.replaceSetting(ctx, id, "reversal_rule", string(value))
}

// replaceSetting writes a JSON column of a connection. column is never what a caller of the API sent.
func (r *Repository) replaceSetting(ctx context.Context, id, column, value string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE acquirer_connections SET `+column+` = $2, updated_at = NOW() WHERE id = $1`, id, value)
	if err != nil {
		return fmt.Errorf("repository: failed to update %s: %w", column, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("repository: failed to update %s: %w", column, err)
	}
	if rows == 0 {
		return ErrConnectionNotFound
	}
	return nil
}

func agreedRatesJSON(rates []domain.AgreedRate) (string, error) {
	if rates == nil {
		return "[]", nil // null would break the reading
	}
	table, err := json.Marshal(rates)
	if err != nil {
		return "", fmt.Errorf("repository: failed to serialize agreed rates: %w", err)
	}
	return string(table), nil
}
