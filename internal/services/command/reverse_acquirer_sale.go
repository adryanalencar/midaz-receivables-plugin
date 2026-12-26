package command

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

var (
	ErrReverseInvalidKind      = errors.New("reverse_acquirer_sale: kind must be CANCELLATION or CHARGEBACK")
	ErrReverseMissingSale      = errors.New("reverse_acquirer_sale: connection_id and nsu are required")
	ErrReverseSaleNotFound     = errors.New("reverse_acquirer_sale: sale has no installments for this connection and nsu")
	ErrReverseNothingUndone    = errors.New("reverse_acquirer_sale: no installment of this sale was cancelled or charged back")
	ErrReverseDebitTaken       = errors.New("reverse_acquirer_sale: the acquirer already took the amount back from a deposit")
	ErrReverseUnknownInstallmt = errors.New("reverse_acquirer_sale: requested installment does not exist on this sale")
)

// Reversal actions reported per installment.
const (
	ReversalActionMidazCancelled = "MIDAZ_PENDING_CANCELLED" // pending D+0 booking cancelled and its funding undone in Midaz
	ReversalActionDebtRecorded   = "ACQUIRER_DEBT_RECORDED"  // already settled: amount owed recorded locally, nothing posted to Midaz
	ReversalActionAlreadyDone    = "ALREADY_REVERSED"        // installment was already cancelled / charged back
)

// ReverseAcquirerSaleInput describes a cancellation or chargeback reported for a sale.
type ReverseAcquirerSaleInput struct {
	OrganizationID string              `json:"organizationId"`
	LedgerID       string              `json:"ledgerId"`
	ConnectionID   string              `json:"connectionId"`
	NSU            string              `json:"nsu"`
	Kind           domain.ReversalKind `json:"kind"`
	Reason         string              `json:"reason,omitempty"`
	// InstallmentNumbers limits the reversal to these installments; empty means the whole sale.
	InstallmentNumbers []int `json:"installmentNumbers,omitempty"`
	// FeeReturned is what the merchant saw in the acquirer. nil follows the rule of the connection.
	FeeReturned *bool `json:"feeReturned,omitempty"`
}

// InstallmentReversalResult reports what happened to one installment.
type InstallmentReversalResult struct {
	InstallmentID     string                   `json:"installmentId"`
	InstallmentNumber int                      `json:"installmentNumber"`
	PreviousStatus    domain.InstallmentStatus `json:"previousStatus"`
	Status            domain.InstallmentStatus `json:"status"`
	Action            string                   `json:"action"`
}

// ReverseAcquirerSaleHandler undoes the D+0 receivable booking of a cancelled or charged-back sale.
//
// Before settlement the pending REC-* transaction is cancelled in Midaz (POST /transactions/{id}/cancel) and
// the FUND-* transaction that fed @acquirer/<name> is reverted (POST /transactions/{id}/revert), so both the
// receivables account and the acquirer liquidity account return to where they were before the sale.
//
// The fee comes back or is lost according to the rule of the connection (domain.ReversalRule).
//
// After settlement the money has already moved to the merchant's bank account. Per the user's decision
// (2026-12-19) nothing is posted to Midaz at that moment: the installment is flagged and the amount owed to
// the acquirer is recorded; the ledger only changes when the acquirer nets it in a future settlement
// (CHARGEBACK deduction in SettleMatchedReceivable).
type ReverseAcquirerSaleHandler struct {
	repo        domain.IReceivablesRepository
	midazClient domain.IMidazLedgerClient
	cfg         *bootstrap.Config
	now         func() time.Time
}

func NewReverseAcquirerSaleHandler(repo domain.IReceivablesRepository, midazClient domain.IMidazLedgerClient, cfg *bootstrap.Config) *ReverseAcquirerSaleHandler {
	return &ReverseAcquirerSaleHandler{
		repo:        repo,
		midazClient: midazClient,
		cfg:         cfg,
		now:         func() time.Time { return time.Now().UTC() },
	}
}

func (h *ReverseAcquirerSaleHandler) Execute(ctx context.Context, input ReverseAcquirerSaleInput) ([]InstallmentReversalResult, error) {
	if !input.Kind.Valid() {
		return nil, ErrReverseInvalidKind
	}
	if strings.TrimSpace(input.ConnectionID) == "" || strings.TrimSpace(input.NSU) == "" {
		return nil, ErrReverseMissingSale
	}

	installments, err := h.repo.ListInstallmentsBySale(ctx, input.ConnectionID, input.NSU)
	if err != nil {
		return nil, fmt.Errorf("reverse_acquirer_sale: failed listing installments: %w", err)
	}
	if len(installments) == 0 {
		return nil, ErrReverseSaleNotFound
	}

	selected, err := selectInstallments(installments, input.InstallmentNumbers)
	if err != nil {
		return nil, err
	}

	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		reason = string(input.Kind)
	}

	var acc *domain.ReceivablesAccount
	var conn *domain.AcquirerConnection
	results := make([]InstallmentReversalResult, 0, len(selected))

	for _, inst := range selected {
		result := InstallmentReversalResult{
			InstallmentID:     inst.ID,
			InstallmentNumber: inst.InstallmentNumber,
			PreviousStatus:    inst.Status,
			Status:            inst.Status,
		}

		if inst.Status == domain.InstallmentStatusCancelled || inst.Status == domain.InstallmentStatusChargeback {
			result.Action = ReversalActionAlreadyDone
			results = append(results, result)
			continue
		}

		reversal := domain.InstallmentReversal{
			Status:     input.Kind.TargetStatus(),
			Reason:     reason,
			ReversedAt: h.now(),
		}

		feeReturned := false
		if input.FeeReturned != nil {
			feeReturned = *input.FeeReturned
		} else {
			if conn == nil {
				if conn, err = h.repo.FindAcquirerConnectionByID(ctx, input.ConnectionID); err != nil {
					return results, fmt.Errorf("reverse_acquirer_sale: connection lookup failed: %w", err)
				}
			}
			feeReturned = conn.ReversalRule.ReturnsFee(input.Kind, inst.Deposited())
		}
		reversal.LostFee, reversal.AcquirerDebitAmount = inst.ReversalCost(feeReturned)

		if inst.Deposited() {
			result.Action = ReversalActionDebtRecorded
		} else {
			if acc == nil {
				acc, err = h.repo.FindReceivablesAccountByID(ctx, inst.ReceivablesAccountID)
				if err != nil {
					return results, fmt.Errorf("reverse_acquirer_sale: account lookup failed: %w", err)
				}
				if acc == nil {
					return results, fmt.Errorf("reverse_acquirer_sale: receivables account %s not found", inst.ReceivablesAccountID)
				}
			}

			if err := h.undoReceivableBooking(ctx, input, acc, inst); err != nil {
				return results, err
			}
			result.Action = ReversalActionMidazCancelled
		}

		if err := h.repo.MarkInstallmentReversed(ctx, inst.ID, reversal); err != nil {
			return results, fmt.Errorf("reverse_acquirer_sale: failed recording reversal of installment %d: %w", inst.InstallmentNumber, err)
		}

		result.Status = reversal.Status
		results = append(results, result)
	}

	return results, nil
}

// undoReceivableBooking removes the D+0 booking of an unsettled installment from Midaz. Every step is
// idempotent, so a failed call can simply be retried.
func (h *ReverseAcquirerSaleHandler) undoReceivableBooking(ctx context.Context, input ReverseAcquirerSaleInput, acc *domain.ReceivablesAccount, inst domain.Installment) error {
	// 1. REC-*: @acquirer_<name> -> receivables + mdr (pending). Cancel releases the hold back to @acquirer.
	if inst.MidazReceivableTxID != nil && *inst.MidazReceivableTxID != "" {
		if err := h.cancelOrRevert(ctx, input, *inst.MidazReceivableTxID); err != nil {
			return fmt.Errorf("reverse_acquirer_sale: failed undoing receivable booking of installment %d: %w", inst.InstallmentNumber, err)
		}
	}

	// 2. FUND-*: @external/BRL -> @acquirer_<name> (committed). Revert it so the acquirer account goes back to zero.
	if inst.MidazFundingTxID != nil && *inst.MidazFundingTxID != "" {
		_, err := h.midazClient.RevertTransaction(ctx, input.OrganizationID, input.LedgerID, *inst.MidazFundingTxID)
		if err != nil && !errors.Is(err, domain.ErrMidazTransactionAlreadyReverted) {
			return fmt.Errorf("reverse_acquirer_sale: failed reverting funding of installment %d: %w", inst.InstallmentNumber, err)
		}
		return nil
	}

	// Installments booked before the funding transaction ID was stored: post the mirrored entry instead.
	unfund := &domain.MidazTransactionPayload{
		ChartOfAccountsGroupName: "ACQUIRER_FUNDING",
		Description: fmt.Sprintf("Reversal of %s Acquirer Liquidity for Sale NSU %s (Installment %d)",
			inst.Acquirer, inst.NSU, inst.InstallmentNumber),
		Code:                    inst.DeterministicCode("UNFUND"),
		Amount:                  inst.GrossAmount,
		SourceAccountAlias:      domain.AcquirerInternalAccountAlias(inst.Acquirer),
		DestinationAccountAlias: domain.ExternalBRLAccountAlias,
		Pending:                 false,
		Metadata: map[string]any{
			"origin":             "acquirer",
			"acquirer":           string(inst.Acquirer),
			"nsu":                inst.NSU,
			"installment_number": inst.InstallmentNumber,
			"reversal_kind":      string(input.Kind),
		},
	}
	if _, err := h.midazClient.PostTransaction(ctx, input.OrganizationID, input.LedgerID, unfund); err != nil {
		return fmt.Errorf("reverse_acquirer_sale: failed posting funding reversal of installment %d: %w", inst.InstallmentNumber, err)
	}

	return nil
}

// cancelOrRevert cancels a pending transaction. If Midaz says it is no longer pending, the settlement flow
// may already have committed it, so it is reverted instead. Both refusing means it was already cancelled.
func (h *ReverseAcquirerSaleHandler) cancelOrRevert(ctx context.Context, input ReverseAcquirerSaleInput, txID string) error {
	err := h.midazClient.CancelTransaction(ctx, input.OrganizationID, input.LedgerID, txID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, domain.ErrMidazTransactionNotPending) {
		return err
	}

	_, err = h.midazClient.RevertTransaction(ctx, input.OrganizationID, input.LedgerID, txID)
	if err == nil ||
		errors.Is(err, domain.ErrMidazTransactionAlreadyReverted) ||
		errors.Is(err, domain.ErrMidazTransactionNotPending) {
		return nil
	}

	return err
}

// SetFeeReturned corrects what became of the fee of a sale already undone, once the merchant sees it in the
// acquirer. After the acquirer took the amount from a deposit, that deposit is what says how much it was.
func (h *ReverseAcquirerSaleHandler) SetFeeReturned(ctx context.Context, connectionID, nsu string, returned bool) error {
	installments, err := h.repo.ListInstallmentsBySale(ctx, connectionID, nsu)
	if err != nil {
		return fmt.Errorf("reverse_acquirer_sale: failed listing installments: %w", err)
	}
	if len(installments) == 0 {
		return ErrReverseSaleNotFound
	}
	var undone []domain.Installment
	for _, inst := range installments {
		if inst.Status != domain.InstallmentStatusCancelled && inst.Status != domain.InstallmentStatusChargeback {
			continue
		}
		if inst.DebitReconciliationID != nil {
			return ErrReverseDebitTaken
		}
		undone = append(undone, inst)
	}
	if len(undone) == 0 {
		return ErrReverseNothingUndone
	}
	for _, inst := range undone {
		reversal := domain.InstallmentReversal{Status: inst.Status, ReversedAt: inst.UpdatedAt}
		if inst.ReversalReason != nil {
			reversal.Reason = *inst.ReversalReason
		}
		if inst.ReversedAt != nil {
			reversal.ReversedAt = *inst.ReversedAt
		}
		reversal.LostFee, reversal.AcquirerDebitAmount = inst.ReversalCost(returned)
		if err := h.repo.MarkInstallmentReversed(ctx, inst.ID, reversal); err != nil {
			return fmt.Errorf("reverse_acquirer_sale: failed correcting the fee of installment %d: %w", inst.InstallmentNumber, err)
		}
	}
	return nil
}

func selectInstallments(all []domain.Installment, numbers []int) ([]domain.Installment, error) {
	if len(numbers) == 0 {
		return all, nil
	}

	byNumber := make(map[int]domain.Installment, len(all))
	for _, inst := range all {
		byNumber[inst.InstallmentNumber] = inst
	}

	selected := make([]domain.Installment, 0, len(numbers))
	seen := make(map[int]bool, len(numbers))
	for _, n := range numbers {
		if seen[n] {
			continue
		}
		inst, ok := byNumber[n]
		if !ok {
			return nil, fmt.Errorf("%w: %d", ErrReverseUnknownInstallmt, n)
		}
		seen[n] = true
		selected = append(selected, inst)
	}

	return selected, nil
}
