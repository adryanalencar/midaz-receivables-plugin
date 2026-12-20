-- 000005_add_installment_funding_tx_id.down.sql

ALTER TABLE receivables_installments
DROP COLUMN IF EXISTS midaz_funding_tx_id;
