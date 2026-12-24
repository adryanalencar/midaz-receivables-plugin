-- 000013_add_sale_customer.down.sql

ALTER TABLE acquirer_sales
DROP COLUMN IF EXISTS customer_name,
DROP COLUMN IF EXISTS customer_document,
DROP COLUMN IF EXISTS customer_email,
DROP COLUMN IF EXISTS customer_phone,
DROP COLUMN IF EXISTS payer_name;
