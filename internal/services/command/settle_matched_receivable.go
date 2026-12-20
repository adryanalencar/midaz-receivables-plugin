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
}

// ErrSettlementFollowUpFailed signals that the settlement was posted to Midaz but at least one
// follow-up step (marking installments as reconciled or notifying Open Finance) failed.
// Callers can use errors.Is to tell it apart from a settlement that was not posted at all.
var ErrSettlementFollowUpFailed = errors.New("settle_matched_receivable: settlement posted to Midaz but follow-up steps failed")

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

func (h *SettleMatchedReceivableHandler) Execute(ctx context.Context, input SettleMatchedReceivableInput) error {
	if len(input.Items) == 0 {
		return fmt.Errorf("settle_matched_receivable: no matched items provided")
	}

	settlementDate := input.SettlementDate
	if settlementDate.IsZero() {
		settlementDate = time.Now().UTC()
	}

	// 1. Resolve and Commit each pending receivable transaction in Midaz
	var sourceLegs []domain.TransactionSourceLeg
	var resolvedInstallments []*domain.Installment
	var parentAccount *domain.ReceivablesAccount

	for _, item := range input.Items {
		acquirer, nsu, installmentNum, err := domain.ParseDeterministicReceivableCode(item.ReceivableCode)
		if err != nil {
			return fmt.Errorf("settle_matched_receivable: failed parsing receivable code %s: %w", item.ReceivableCode, err)
		}

		inst, err := h.repo.FindInstallmentByReceivableCode(ctx, acquirer, nsu, installmentNum)
		if err != nil {
			return fmt.Errorf("settle_matched_receivable: database query failed: %w", err)
		}
		if inst == nil {
			return fmt.Errorf("settle_matched_receivable: installment not found for code %s", item.ReceivableCode)
		}

		// Idempotency: skip already reconciled installments
		if inst.Status == domain.InstallmentStatusReconciled {
			continue
		}

		// A cancelled / charged-back installment no longer has a pending booking to commit, so it cannot be
		// the source of a deposit. Fail loudly so the match is reviewed instead of posting a wrong entry.
		if inst.Status == domain.InstallmentStatusCancelled || inst.Status == domain.InstallmentStatusChargeback {
			return fmt.Errorf("settle_matched_receivable: installment %s is %s and cannot be settled", item.ReceivableCode, inst.Status)
		}

		acc, err := h.repo.FindReceivablesAccountByID(ctx, inst.ReceivablesAccountID)
		if err != nil {
			return fmt.Errorf("settle_matched_receivable: account lookup failed: %w", err)
		}
		if acc == nil {
			return fmt.Errorf("settle_matched_receivable: parent receivables account %s not found", inst.ReceivablesAccountID)
		}
		parentAccount = acc

		// COMMIT the pending transaction in Midaz (releases on-hold in @acquirer_<name> and credits @receivables)
		if inst.MidazReceivableTxID != nil && *inst.MidazReceivableTxID != "" {
			if err := h.midazClient.CommitTransaction(ctx, input.OrganizationID, input.LedgerID, *inst.MidazReceivableTxID); err != nil {
				return fmt.Errorf("settle_matched_receivable: failed committing pending receivable %s: %w", item.ReceivableCode, err)
			}
		}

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

	// If all items were already reconciled, exit cleanly
	if len(sourceLegs) == 0 {
		return nil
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
		return fmt.Errorf("settle_matched_receivable: targetOpenFinanceAccount is required and no default checking account alias is set")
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
			deductionLegs = append(deductionLegs, domain.TransactionDestinationLeg{
				AccountAlias: feeAccountAlias,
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

	// 2. Post atomic N:M transfer: N sources (@XPTO_receivables) -> Bank Account + Fee Subaccounts
	settlePayload := &domain.MultiSourceTransactionPayload{
		ChartOfAccountsGroupName: "OPEN_FINANCE_SYNC",
		Description: fmt.Sprintf("Open Finance Deposit %s (Conciliated with %d Receivables)",
			input.BankTransactionID, len(sourceLegs)),
		Code:                    input.BankTransactionID,
		TotalAmount:             totalSourcesAmount,
		AssetCode:               "BRL",
		Sources:                 sourceLegs,
		DestinationAccountAlias: targetOpenFinanceAccount,
		Deductions:              deductionLegs,
		Metadata: map[string]any{
			"reconciliation_id":       input.ReconciliationID,
			"bank_tx_id":              input.BankTransactionID,
			"receivables_count":       len(sourceLegs),
			"deductions_count":        len(deductionLegs),
			"settlement_date":         settlementDate.Format("2006-01-02"),
			"reconciliation_strategy": "MULTI_SOURCE_SETTLEMENT",
		},
	}

	settleTxID, err := h.midazClient.PostMultiSourceTransaction(ctx, input.OrganizationID, input.LedgerID, settlePayload)
	if err != nil {
		return fmt.Errorf("settle_matched_receivable: failed posting multi-source settlement to Midaz: %w", err)
	}

	// 3. Mark each installment as RECONCILED in repository.
	// The settlement is already posted, so every installment is attempted and failures are collected.
	var followUpErrs []error
	for _, inst := range resolvedInstallments {
		if err := h.repo.MarkInstallmentReconciled(ctx, inst.ID, settleTxID, input.ReconciliationID, settlementDate); err != nil {
			followUpErrs = append(followUpErrs, fmt.Errorf("mark installment %s as reconciled (settlement tx %s): %w", inst.ID, settleTxID, err))
		}
	}

	// 4. Inter-plugin notification: notify Open Finance that this bank deposit was settled via reconciliation
	if h.openFinanceNotifier != nil && input.BankTransactionID != "" {
		if err := h.openFinanceNotifier.MarkTransactionProcessed(ctx, input.BankTransactionID, settleTxID); err != nil {
			followUpErrs = append(followUpErrs, fmt.Errorf("notify open finance that bank transaction %s was processed (settlement tx %s): %w", input.BankTransactionID, settleTxID, err))
		}
	}

	if len(followUpErrs) > 0 {
		return errors.Join(append([]error{ErrSettlementFollowUpFailed}, followUpErrs...)...)
	}

	return nil
}
