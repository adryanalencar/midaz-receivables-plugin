-- 000008_remove_reconciliation_engine_columns.down.sql

ALTER TABLE receivables_installments
RENAME COLUMN reconciliation_id TO matcher_run_id;

-- Values that are not UUIDs cannot be restored into the old UUID column.
ALTER TABLE receivables_installments
ALTER COLUMN matcher_run_id TYPE UUID USING (
    CASE WHEN matcher_run_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
         THEN matcher_run_id::uuid END
);

ALTER TABLE receivables_installments
ADD COLUMN IF NOT EXISTS matcher_record_id VARCHAR(255);

ALTER TABLE receivables_accounts
ADD COLUMN IF NOT EXISTS matcher_context_id VARCHAR(255);

CREATE INDEX IF NOT EXISTS idx_receivables_accounts_context ON receivables_accounts(matcher_context_id);
