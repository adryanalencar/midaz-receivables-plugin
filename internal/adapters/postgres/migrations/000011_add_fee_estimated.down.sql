-- 000011_add_fee_estimated.down.sql

ALTER TABLE acquirer_sales
DROP COLUMN IF EXISTS fee_estimated;
