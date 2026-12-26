-- 000014_add_lost_fee.up.sql
-- What a cancelled or charged-back installment cost: the fee the acquirer did not give back.

ALTER TABLE acquirer_connections
ADD COLUMN IF NOT EXISTS reversal_rule JSONB NOT NULL DEFAULT '{"cancellation": "BEFORE_DEPOSIT", "chargeback": "BEFORE_DEPOSIT"}'; -- when the acquirer gives the fee back, a domain.ReversalRule

ALTER TABLE receivables_installments
ADD COLUMN IF NOT EXISTS lost_fee NUMERIC(18, 4) NOT NULL DEFAULT 0, -- part of mdr_fee
ADD COLUMN IF NOT EXISTS debit_reconciliation_id VARCHAR(255),       -- decision of the reconciler on the deposit acquirer_debit_amount was taken from
ADD COLUMN IF NOT EXISTS debited_at TIMESTAMP WITH TIME ZONE;

-- Until here the fee was lost whenever the installment had already been deposited.
UPDATE receivables_installments
SET lost_fee = mdr_fee
WHERE status IN ('CANCELLED', 'CHARGEBACK') AND acquirer_debit_amount IS NOT NULL;
