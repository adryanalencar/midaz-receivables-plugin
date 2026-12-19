-- 000007_external_brl_and_midaz_safe_aliases.down.sql
-- Alias rewrites are not reverted: "/" aliases are rejected by Midaz.
ALTER TABLE receivables_accounts
ADD COLUMN IF NOT EXISTS external_account_alias VARCHAR(255);
