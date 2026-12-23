-- 000009_add_company_id.down.sql

DROP INDEX IF EXISTS idx_receivables_accounts_company;

ALTER TABLE receivables_accounts
DROP COLUMN IF EXISTS company_id;
