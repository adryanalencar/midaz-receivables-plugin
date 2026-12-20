-- 000008_remove_reconciliation_engine_columns.up.sql
-- The plugin no longer talks to any reconciliation engine directly. The external Arcv
-- reconciler only hands back an opaque reference when it settles a deposit.

DROP INDEX IF EXISTS idx_receivables_accounts_context;

ALTER TABLE receivables_accounts
DROP COLUMN IF EXISTS matcher_context_id;

ALTER TABLE receivables_installments
DROP COLUMN IF EXISTS matcher_record_id;

ALTER TABLE receivables_installments
RENAME COLUMN matcher_run_id TO reconciliation_id;

ALTER TABLE receivables_installments
ALTER COLUMN reconciliation_id TYPE VARCHAR(255) USING reconciliation_id::text;
