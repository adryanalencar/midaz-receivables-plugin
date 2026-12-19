-- 000005_add_installment_funding_tx_id.up.sql
-- Stores the Midaz transaction ID of the D+0 funding step (FUND-...), so reprocessing the same
-- sale (manual Sync or a re-delivered webhook) does not fund the acquirer account twice.

ALTER TABLE receivables_installments
ADD COLUMN IF NOT EXISTS midaz_funding_tx_id UUID;
