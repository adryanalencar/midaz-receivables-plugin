-- 000013_add_sale_customer.up.sql
-- Who bought, when the acquirer tells it. payer_name is only the name on the card or on the Pix account,
-- which may be of somebody else.

ALTER TABLE acquirer_sales
ADD COLUMN IF NOT EXISTS customer_name TEXT NOT NULL DEFAULT '',
ADD COLUMN IF NOT EXISTS customer_document TEXT NOT NULL DEFAULT '',
ADD COLUMN IF NOT EXISTS customer_email TEXT NOT NULL DEFAULT '',
ADD COLUMN IF NOT EXISTS customer_phone TEXT NOT NULL DEFAULT '',
ADD COLUMN IF NOT EXISTS payer_name TEXT NOT NULL DEFAULT '';
