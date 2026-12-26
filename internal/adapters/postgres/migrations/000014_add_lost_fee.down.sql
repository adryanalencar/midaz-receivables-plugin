-- 000014_add_lost_fee.down.sql

ALTER TABLE receivables_installments
DROP COLUMN IF EXISTS debited_at,
DROP COLUMN IF EXISTS debit_reconciliation_id,
DROP COLUMN IF EXISTS lost_fee;

ALTER TABLE acquirer_connections
DROP COLUMN IF EXISTS reversal_rule;
