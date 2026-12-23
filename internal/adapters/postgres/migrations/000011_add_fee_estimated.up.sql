-- 000011_add_fee_estimated.up.sql
-- The acquirer did not send the fee of the sale: it was worked out from acquirer_connections.agreed_rates.

ALTER TABLE acquirer_sales
ADD COLUMN IF NOT EXISTS fee_estimated BOOLEAN NOT NULL DEFAULT false;
