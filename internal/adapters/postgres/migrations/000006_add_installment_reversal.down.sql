-- 000006_add_installment_reversal.down.sql

ALTER TABLE receivables_installments
DROP COLUMN IF EXISTS acquirer_debit_amount,
DROP COLUMN IF EXISTS reversed_at,
DROP COLUMN IF EXISTS reversal_reason;
