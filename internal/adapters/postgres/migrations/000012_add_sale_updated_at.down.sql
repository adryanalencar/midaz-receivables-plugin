-- 000012_add_sale_updated_at.down.sql

ALTER TABLE acquirer_sales
DROP COLUMN IF EXISTS updated_at;
