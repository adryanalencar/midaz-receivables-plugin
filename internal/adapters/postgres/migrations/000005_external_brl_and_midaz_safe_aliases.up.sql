-- 000005_external_brl_and_midaz_safe_aliases.up.sql
-- Every external counterpart is now Midaz's single auto-created @external/BRL account,
-- so the per-account external alias is no longer stored.
ALTER TABLE receivables_accounts
DROP COLUMN IF EXISTS external_account_alias;

-- Midaz only accepts aliases matching ^[a-zA-Z0-9@:_-]+$; rewrite legacy "/" aliases.
-- Hierarchy is kept through parent_account_id (Midaz parentAccountId), not through the alias.
UPDATE receivables_accounts
SET mdr_revenue_account_alias = REPLACE(REPLACE(mdr_revenue_account_alias, '/mdr_revenue', '_mdr'), '/', '_')
WHERE mdr_revenue_account_alias LIKE '%/%';

UPDATE receivables_accounts
SET fee_account_alias = REPLACE(fee_account_alias, '/', '_')
WHERE fee_account_alias LIKE '%/%';

UPDATE receivables_accounts
SET account_alias = REPLACE(account_alias, '/', '_')
WHERE account_alias LIKE '%/%';

UPDATE receivables_accounts
SET mother_account_alias = REPLACE(mother_account_alias, '/', '_')
WHERE mother_account_alias LIKE '%/%';

UPDATE receivables_accounts
SET checking_account_alias = REPLACE(checking_account_alias, '/', '_')
WHERE checking_account_alias LIKE '%/%';
