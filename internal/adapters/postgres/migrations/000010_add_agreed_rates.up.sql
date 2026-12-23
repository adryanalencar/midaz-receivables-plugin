-- 000010_add_agreed_rates.up.sql
-- Rates the merchant agreed with the acquirer, typed in by the merchant: a list of domain.AgreedRate.
-- The acquirers do not send them.

ALTER TABLE acquirer_connections
ADD COLUMN IF NOT EXISTS agreed_rates JSONB NOT NULL DEFAULT '[]';
