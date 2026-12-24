package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
)

// MatchedReceivableItem identifies one expected installment that the external reconciler
// paired with the bank deposit.
type MatchedReceivableItem struct {
	ReceivableCode string          `json:"receivableCode"` // Deterministic code, e.g. "REC-SUMUP-987654321-1"
	Amount         decimal.Decimal `json:"amount"`         // e.g. 97.00 (defaults to the installment net amount)
}

type SettlementDeductionItem struct {
	FeeType     string          `json:"feeType"`     // e.g. "MACHINE_RENTAL", "CHARGEBACK", "ANTICIPATION_FEE"
	ChargedBy   string          `json:"chargedBy"`   // e.g. "SUMUP", "PAGBANK"
	Description string          `json:"description"` // e.g. "Monthly POS Terminal Rental"
	Amount      decimal.Decimal `json:"amount"`
}

// SettleMatchedReceivableInput is sent by the external reconciler once it has decided that a
// bank deposit corresponds to one or more receivables. The deposit is then posted in Midaz with
// the receivables account as its source (never from the external clearing account).
type SettleMatchedReceivableInput struct {
	OrganizationID           string                    `json:"organizationId"`
	LedgerID                 string                    `json:"ledgerId"`
	ReconciliationID         string                    `json:"reconciliationId"`         // Reference of the reconciler's decision
	BankTransactionID        string                    `json:"bankTransactionId"`        // e.g. "OFP-SICREDI-998877"
	TargetOpenFinanceAccount string                    `json:"targetOpenFinanceAccount"` // e.g. "@contadomeucliente_of_sicredi"
	TotalDepositAmount       decimal.Decimal           `json:"totalDepositAmount"`       // Net amount deposited in bank
	SettlementDate           time.Time                 `json:"settlementDate"`
	Items                    []MatchedReceivableItem   `json:"items"`
	Deductions               []SettlementDeductionItem `json:"deductions,omitempty"` // Tariffs/deductions deducted by acquirer
	// Surplus is what the deposit has above the receivables, such as cents of rounding. It belongs to
	// no installment, so it comes from the external account.
	Surplus decimal.Decimal `json:"surplus"`
	// FeeExcess is how much the fees booked from the agreed rates were above what the acquirer kept. It
	// goes back from the MDR account to the deposit.
	FeeExcess decimal.Decimal `json:"feeExcess"`
}

// FeeTypeMDRAdjustment is a deduction for sales fees above the ones booked from the agreed rates. It
// belongs with the other sales fees, in the MDR account.
const FeeTypeMDRAdjustment = "MDR_ADJUSTMENT"

// FeeTypeLoanRepayment is what the acquirer kept to pay back a loan it gave. It is not a fee: the money
// leaves the ledger the same way the loan came in, through the external account.
const FeeTypeLoanRepayment = "LOAN_REPAYMENT"

// ErrSettlementFollowUpFailed signals that the settlement was posted to Midaz but at least one
// follow-up step (marking installments as reconciled or notifying Open Finance) failed.
// Callers can use errors.Is to tell it apart from a settlement that was not posted at all.
var ErrSettlementFollowUpFailed = errors.New("settle_matched_receivable: settlement posted to Midaz but follow-up steps failed")

// ErrSettlementConflict signals that nothing was posted because the request no longer fits the
// installments' state: one of them was cancelled, charged back or settled by another decision, does
// not exist, or the amounts do not add up. Retrying the same request cannot succeed; the reconciler
// must decide again.
var ErrSettlementConflict = errors.New("settle_matched_receivable: settlement conflicts with the current receivables")

// SettlementResult describes a settlement that exists in Midaz.
type SettlementResult struct {
	MidazTransactionID string `json:"midazTransactionId,omitempty"`
	AlreadySettled     bool   `json:"alreadySettled"` // posted by an earlier call with the same reconciliationId
}

type IOpenFinanceNotifier interface {
	MarkTransactionProcessed(ctx context.Context, bankTxID, midazTxCode string) error
}

type SettleMatchedReceivableHandler struct {
	repo                domain.IReceivablesRepository
	midazClient         domain.IMidazLedgerClient
	openFinanceNotifier IOpenFinanceNotifier
}

func NewSettleMatchedReceivableHandler(
	repo domain.IReceivablesRepository,
	midazClient domain.IMidazLedgerClient,
) *SettleMatchedReceivableHandler {
	return &SettleMatchedReceivableHandler{
		repo:        repo,
		midazClient: midazClient,
	}
}

func (h *SettleMatchedReceivableHandler) WithOpenFinanceNotifier(notifier IOpenFinanceNotifier) *SettleMatchedReceivableHandler {
	h.openFinanceNotifier = notifier
	return h
}

// Execute settles the deposit, discarding the resulting Midaz transaction. See Settle.
func (h *SettleMatchedReceivableHandler) Execute(ctx context.Context, input SettleMatchedReceivableInput) error {
	_, err := h.Settle(ctx, input)
	return err
}

// Settle posts a bank deposit in Midaz with the matched receivables as its source.
//
// It is safe to repeat with the same input: every item is validated before anything is posted, and
// when a previous call already posted the settlement (some items carry this reconciliationId) only
// the missing follow-up steps run. It never posts the remaining items as a second settlement.
func (h *SettleMatchedReceivableHandler) Settle(ctx context.Context, input SettleMatchedReceivableInput) (*SettlementResult, error) {
	if len(input.Items) == 0 {
		return nil, fmt.Errorf("settle_matched_receivable: no matched items provided")
	}
	if input.Surplus.IsNegative() || input.FeeExcess.IsNegative() {
		return nil, fmt.Errorf("%w: the surplus and the fee excess cannot be negative", ErrSettlementConflict)
	}

	settlementDate := input.SettlementDate
	if settlementDate.IsZero() {
		settlementDate = time.Now().UTC()
	}

	// 1. Resolve and validate every item before touching Midaz
	var sourceLegs []domain.TransactionSourceLeg
	var resolvedInstallments []*domain.Installment
	var parentAccount *domain.ReceivablesAccount
	postedTxID := ""
	alreadyReconciled := 0

	for _, item := range input.Items {
		ref, err := domain.ParseDeterministicReceivableCode(item.ReceivableCode)
		if err != nil {
			return nil, fmt.Errorf("%w: failed parsing receivable code %s: %w", ErrSettlementConflict, item.ReceivableCode, err)
		}

		inst, err := h.repo.FindInstallmentByReceivableCode(ctx, ref.ConnectionID, ref.Acquirer, ref.NSU, ref.InstallmentNumber)
		if errors.Is(err, domain.ErrInstallmentNotFound) || errors.Is(err, domain.ErrInstallmentAmbiguous) {
			return nil, fmt.Errorf("%w: %s: %w", ErrSettlementConflict, item.ReceivableCode, err)
		}
		if err != nil {
			return nil, fmt.Errorf("settle_matched_receivable: database query failed: %w", err)
		}
		if inst == nil {
			return nil, fmt.Errorf("%w: installment not found for code %s", ErrSettlementConflict, item.ReceivableCode)
		}

		if inst.Status == domain.InstallmentStatusReconciled {
			settledBy := ""
			if inst.ReconciliationID != nil {
				settledBy = *inst.ReconciliationID
			}
			if settledBy != input.ReconciliationID {
				return nil, fmt.Errorf("%w: installment %s was already settled by reconciliation %q", ErrSettlementConflict, item.ReceivableCode, settledBy)
			}
			if inst.MidazSettlementTxID != nil {
				postedTxID = *inst.MidazSettlementTxID
			}
			alreadyReconciled++
			continue
		}

		// A cancelled / charged-back installment no longer has a pending booking to commit, so it cannot be
		// the source of a deposit. Fail loudly so the match is reviewed instead of posting a wrong entry.
		if inst.Status == domain.InstallmentStatusCancelled || inst.Status == domain.InstallmentStatusChargeback {
			return nil, fmt.Errorf("%w: installment %s is %s and cannot be settled", ErrSettlementConflict, item.ReceivableCode, inst.Status)
		}

		acc, err := h.repo.FindReceivablesAccountByID(ctx, inst.ReceivablesAccountID)
		if err != nil {
			return nil, fmt.Errorf("settle_matched_receivable: account lookup failed: %w", err)
		}
		if acc == nil {
			return nil, fmt.Errorf("settle_matched_receivable: parent receivables account %s not found", inst.ReceivablesAccountID)
		}
		if parentAccount != nil && parentAccount.CompanyID != acc.CompanyID {
			return nil, fmt.Errorf("%w: the receivables belong to different companies", ErrSettlementConflict)
		}
		parentAccount = acc

		itemAmount := item.Amount
		if itemAmount.IsZero() {
			itemAmount = inst.NetAmount
		}

		sourceLegs = append(sourceLegs, domain.TransactionSourceLeg{
			AccountAlias: acc.AccountAlias,
			Amount:       itemAmount,
			Description:  fmt.Sprintf("Receivable %s (NSU: %s)", item.ReceivableCode, inst.NSU),
			Metadata: map[string]any{
				"receivable_code":    item.ReceivableCode,
				"nsu":                inst.NSU,
				"installment_number": inst.InstallmentNumber,
				"acquirer":           string(inst.Acquirer),
				"receivable_id":      inst.ID,
			},
		})

		resolvedInstallments = append(resolvedInstallments, inst)
	}

	// The settlement is already in Midaz: finish whatever a previous call left undone.
	if alreadyReconciled > 0 {
		return h.finishSettlement(ctx, input, &SettlementResult{MidazTransactionID: postedTxID, AlreadySettled: true}, resolvedInstallments, settlementDate)
	}

	mdrAccountAlias := parentAccount.MDRRevenueAccountAlias
	if mdrAccountAlias == "" {
		mdrAccountAlias = domain.MDRAccountAlias(parentAccount.AccountAlias)
	}

	receivablesCount := len(sourceLegs)
	if input.FeeExcess.IsPositive() {
		// Midaz refuses an account on both sides of a transaction, and the two cancel each other out.
		for _, ded := range input.Deductions {
			if ded.FeeType == FeeTypeMDRAdjustment {
				return nil, fmt.Errorf("%w: the fees cannot be both above and below the agreed rates", ErrSettlementConflict)
			}
		}
		sourceLegs = append(sourceLegs, domain.TransactionSourceLeg{
			AccountAlias: mdrAccountAlias,
			Amount:       input.FeeExcess,
			Description:  "Fees below the agreed rates",
			Metadata:     map[string]any{"reason": FeeTypeMDRAdjustment, "bank_tx_id": input.BankTransactionID},
		})
	}
	surplus := input.Surplus
	if surplus.IsPositive() {
		// Both would use the external account, on opposite sides, so the loan takes the surplus.
		input.Deductions = append([]SettlementDeductionItem(nil), input.Deductions...)
		for i := range input.Deductions {
			if ded := &input.Deductions[i]; ded.FeeType == FeeTypeLoanRepayment {
				taken := decimal.Min(surplus, ded.Amount)
				ded.Amount, surplus = ded.Amount.Sub(taken), surplus.Sub(taken)
			}
		}
	}
	if surplus.IsPositive() {
		sourceLegs = append(sourceLegs, domain.TransactionSourceLeg{
			AccountAlias: domain.ExternalBRLAccountAlias,
			Amount:       surplus,
			Description:  "Deposit above the receivables",
			Metadata:     map[string]any{"reason": "ROUNDING", "bank_tx_id": input.BankTransactionID},
		})
	}

	totalSourcesAmount := decimal.Zero
	for _, leg := range sourceLegs {
		totalSourcesAmount = totalSourcesAmount.Add(leg.Amount)
	}

	targetOpenFinanceAccount := input.TargetOpenFinanceAccount
	if targetOpenFinanceAccount == "" && parentAccount != nil && parentAccount.CheckingAccountAlias != "" {
		targetOpenFinanceAccount = parentAccount.CheckingAccountAlias
	}
	if targetOpenFinanceAccount == "" {
		return nil, fmt.Errorf("settle_matched_receivable: targetOpenFinanceAccount is required and no default checking account alias is set")
	}

	feeAccountAlias := ""
	if parentAccount != nil {
		feeAccountAlias = parentAccount.FeeAccountAlias
		if feeAccountAlias == "" && parentAccount.AccountAlias != "" {
			feeAccountAlias = domain.FeeAccountAlias(parentAccount.AccountAlias)
		}
	}

	// Build optional deduction legs
	var deductionLegs []domain.TransactionDestinationLeg
	totalDeductions := decimal.Zero
	for _, ded := range input.Deductions {
		if ded.Amount.IsPositive() && feeAccountAlias != "" {
			totalDeductions = totalDeductions.Add(ded.Amount)
			alias := feeAccountAlias
			switch ded.FeeType {
			case FeeTypeMDRAdjustment:
				alias = mdrAccountAlias
			case FeeTypeLoanRepayment:
				alias = domain.ExternalBRLAccountAlias
			}
			deductionLegs = append(deductionLegs, domain.TransactionDestinationLeg{
				AccountAlias: alias,
				Amount:       ded.Amount,
				Description:  fmt.Sprintf("%s Deduction: %s", ded.ChargedBy, ded.Description),
				Metadata: map[string]any{
					"fee_type":   ded.FeeType,
					"charged_by": ded.ChargedBy,
					"reason":     ded.Description,
					"bank_tx_id": input.BankTransactionID,
				},
			})
		}
	}

	if !input.TotalDepositAmount.IsZero() && !totalSourcesAmount.Sub(totalDeductions).Equal(input.TotalDepositAmount) {
		return nil, fmt.Errorf("%w: receivables, surplus and fee excess %s minus deductions %s do not equal the deposit %s", ErrSettlementConflict,
			totalSourcesAmount.StringFixed(2), totalDeductions.StringFixed(2), input.TotalDepositAmount.StringFixed(2))
	}

	// 2. COMMIT the pending transactions in Midaz (releases on-hold in @acquirer_<name> and credits @receivables)
	for _, inst := range resolvedInstallments {
		if inst.MidazReceivableTxID == nil || *inst.MidazReceivableTxID == "" {
			continue
		}
		if err := h.midazClient.CommitTransaction(ctx, input.OrganizationID, input.LedgerID, *inst.MidazReceivableTxID); err != nil {
			return nil, fmt.Errorf("settle_matched_receivable: failed committing pending receivable %s: %w", inst.DeterministicReceivableCode(), err)
		}
	}

	// 3. Post atomic N:M transfer: N sources (@XPTO_receivables) -> Bank Account + Fee Subaccounts
	settlePayload := &domain.MultiSourceTransactionPayload{
		ChartOfAccountsGroupName: "OPEN_FINANCE_SYNC",
		Description: fmt.Sprintf("Open Finance Deposit %s (Conciliated with %d Receivables)",
			input.BankTransactionID, receivablesCount),
		Code:                    input.BankTransactionID,
		TotalAmount:             totalSourcesAmount,
		AssetCode:               "BRL",
		Sources:                 sourceLegs,
		DestinationAccountAlias: targetOpenFinanceAccount,
		Deductions:              deductionLegs,
		Metadata: map[string]any{
			"reconciliation_id":       input.ReconciliationID,
			"bank_tx_id":              input.BankTransactionID,
			"receivables_count":       receivablesCount,
			"deductions_count":        len(deductionLegs),
			"settlement_date":         settlementDate.Format("2006-01-02"),
			"reconciliation_strategy": "MULTI_SOURCE_SETTLEMENT",
		},
	}

	settleTxID, err := h.midazClient.PostMultiSourceTransaction(ctx, input.OrganizationID, input.LedgerID, settlePayload)
	if err != nil {
		return nil, fmt.Errorf("settle_matched_receivable: failed posting multi-source settlement to Midaz: %w", err)
	}

	return h.finishSettlement(ctx, input, &SettlementResult{MidazTransactionID: settleTxID}, resolvedInstallments, settlementDate)
}

// finishSettlement runs the steps that follow the Midaz posting: marking installments as reconciled
// and telling Open Finance that the deposit is already in the ledger.
func (h *SettleMatchedReceivableHandler) finishSettlement(ctx context.Context, input SettleMatchedReceivableInput, result *SettlementResult, installments []*domain.Installment, settlementDate time.Time) (*SettlementResult, error) {
	settleTxID := result.MidazTransactionID

	// 4. Mark each installment as RECONCILED in repository.
	// The settlement is already posted, so every installment is attempted and failures are collected.
	var followUpErrs []error
	for _, inst := range installments {
		if err := h.repo.MarkInstallmentReconciled(ctx, inst.ID, settleTxID, input.ReconciliationID, settlementDate); err != nil {
			followUpErrs = append(followUpErrs, fmt.Errorf("mark installment %s as reconciled (settlement tx %s): %w", inst.ID, settleTxID, err))
		}
	}

	// 5. Inter-plugin notification: notify Open Finance that this bank deposit was settled via reconciliation
	if h.openFinanceNotifier != nil && input.BankTransactionID != "" {
		if err := h.openFinanceNotifier.MarkTransactionProcessed(ctx, input.BankTransactionID, settleTxID); err != nil {
			followUpErrs = append(followUpErrs, fmt.Errorf("notify open finance that bank transaction %s was processed (settlement tx %s): %w", input.BankTransactionID, settleTxID, err))
		}
	}

	if len(followUpErrs) > 0 {
		return result, errors.Join(append([]error{ErrSettlementFollowUpFailed}, followUpErrs...)...)
	}

	return result, nil
}
