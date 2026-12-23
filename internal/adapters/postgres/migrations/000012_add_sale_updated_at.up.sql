-- 000012_add_sale_updated_at.up.sql
-- Lets other services read only the sales that changed since their last visit.

ALTER TABLE acquirer_sales
ADD COLUMN IF NOT EXISTS updated_at TIMESTAMP WITH TIME ZONE;

UPDATE acquirer_sales
SET updated_at = created_at
WHERE updated_at IS NULL;

ALTER TABLE acquirer_sales
ALTER COLUMN updated_at SET DEFAULT NOW(),
ALTER COLUMN updated_at SET NOT NULL;
