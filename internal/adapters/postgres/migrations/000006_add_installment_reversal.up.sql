-- 000006_add_installment_reversal.up.sql
-- Cancellation / chargeback bookkeeping for installments.
-- (midaz_funding_tx_id, needed to revert the FUND-* step, comes from 000005.)

ALTER TABLE receivables_installments
ADD COLUMN IF NOT EXISTS reversal_reason TEXT,                   -- Why the installment was cancelled / charged back
ADD COLUMN IF NOT EXISTS reversed_at TIMESTAMP WITH TIME ZONE,   -- When the cancellation / chargeback was processed
ADD COLUMN IF NOT EXISTS acquirer_debit_amount NUMERIC(18, 4);   -- Amount owed to the acquirer when reversed after settlement
