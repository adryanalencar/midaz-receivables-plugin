-- 000010_add_agreed_rates.down.sql

ALTER TABLE acquirer_connections
DROP COLUMN IF EXISTS agreed_rates;
