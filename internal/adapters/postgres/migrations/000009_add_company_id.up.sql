-- 000009_add_company_id.up.sql
-- Company (tenant) that owns the receivables account. The id comes from the Arcv gateway.
-- Accounts created before this column have no company and are only visible to internal services.

ALTER TABLE receivables_accounts
ADD COLUMN IF NOT EXISTS company_id UUID;

CREATE INDEX IF NOT EXISTS idx_receivables_accounts_company ON receivables_accounts(company_id);
