package command

import (
	"context"
	"errors"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func settleInput(codes ...string) SettleMatchedReceivableInput {
	in := SettleMatchedReceivableInput{
		OrganizationID: "org", LedgerID: "led", ReconciliationID: "group-1",
		BankTransactionID: "BANK-1",
	}
	for _, c := range codes {
		in.Items = append(in.Items, MatchedReceivableItem{ReceivableCode: c})
	}
	return in
}

func installment(nsu string, status domain.InstallmentStatus, reconciliationID, settlementTx string) *domain.Installment {
	i := &domain.Installment{ID: "inst_" + nsu, ReceivablesAccountID: "acc", Acquirer: domain.AcquirerSumUp, NSU: nsu,
		InstallmentNumber: 1, NetAmount: decimal.NewFromInt(50), Status: status, MidazReceivableTxID: strPtr("rec_" + nsu)}
	if reconciliationID != "" {
		i.ReconciliationID, i.MidazSettlementTxID = &reconciliationID, &settlementTx
	}
	return i
}

// A previous call posted the settlement but only marked one of the installments. Repeating it must
// finish the bookkeeping, not post the remaining installment as a second deposit.
func TestSettle_ResumesPartialFollowUpWithoutPostingAgain(t *testing.T) {
	repo, midaz, notifier := new(MockRepository), new(MockMidazClient), new(MockOpenFinanceNotifier)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "A", 1).
		Return(installment("A", domain.InstallmentStatusReconciled, "group-1", "MIDAZ-1"), nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "B", 1).
		Return(installment("B", domain.InstallmentStatusPendingSettlement, "", ""), nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@rec"}, nil)
	repo.On("MarkInstallmentReconciled", mock.Anything, "inst_B", "MIDAZ-1", "group-1", mock.Anything).Return(nil).Once()
	notifier.On("MarkTransactionProcessed", mock.Anything, "BANK-1", "MIDAZ-1").Return(nil).Once()

	res, err := NewSettleMatchedReceivableHandler(repo, midaz).WithOpenFinanceNotifier(notifier).
		Settle(context.Background(), settleInput("REC-SUMUP-A-1", "REC-SUMUP-B-1"))

	require.NoError(t, err)
	require.True(t, res.AlreadySettled)
	require.Equal(t, "MIDAZ-1", res.MidazTransactionID)
	repo.AssertExpectations(t)
	notifier.AssertExpectations(t)
	midaz.AssertNotCalled(t, "PostMultiSourceTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

// The whole request is validated before Midaz is touched, so a bad second item leaves nothing committed.
func TestSettle_ConflictsCommitNothing(t *testing.T) {
	for name, second := range map[string]*domain.Installment{
		"settled by another reconciliation": installment("B", domain.InstallmentStatusReconciled, "group-0", "MIDAZ-0"),
		"charged back":                      installment("B", domain.InstallmentStatusChargeback, "", ""),
		"not found":                         nil,
	} {
		t.Run(name, func(t *testing.T) {
			repo, midaz := new(MockRepository), new(MockMidazClient)
			repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "A", 1).
				Return(installment("A", domain.InstallmentStatusPendingSettlement, "", ""), nil)
			repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "B", 1).Return(second, nil)
			repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@rec"}, nil)

			_, err := NewSettleMatchedReceivableHandler(repo, midaz).Settle(context.Background(), settleInput("REC-SUMUP-A-1", "REC-SUMUP-B-1"))

			require.True(t, errors.Is(err, ErrSettlementConflict), "%v", err)
			midaz.AssertNotCalled(t, "CommitTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestSettle_RejectsAmountsThatDoNotAddUp(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "A", 1).
		Return(installment("A", domain.InstallmentStatusPendingSettlement, "", ""), nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@rec"}, nil)
	in := settleInput("REC-SUMUP-A-1")
	in.TotalDepositAmount = decimal.NewFromInt(49)

	_, err := NewSettleMatchedReceivableHandler(repo, midaz).Settle(context.Background(), in)

	require.True(t, errors.Is(err, ErrSettlementConflict))
	midaz.AssertNotCalled(t, "CommitTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

// Cents above the receivables came in the deposit and pay nothing: the receivables keep their own amount.
func TestSettle_SurplusWritesNothingOff(t *testing.T) {
	newInput := func(surplus string) SettleMatchedReceivableInput {
		in := settleInput("REC-SUMUP-A-1")
		in.TotalDepositAmount, in.Surplus = decimal.RequireFromString("50.03"), decimal.RequireFromString(surplus)
		return in
	}
	repo, midaz := new(MockRepository), new(MockMidazClient)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "A", 1).
		Return(installment("A", domain.InstallmentStatusPendingSettlement, "", ""), nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@rec"}, nil)
	handler := NewSettleMatchedReceivableHandler(repo, midaz)

	for _, wrong := range []string{"0", "0.02", "-0.03"} {
		_, err := handler.Settle(context.Background(), newInput(wrong))
		require.ErrorIs(t, err, ErrSettlementConflict)
	}
	midaz.AssertNotCalled(t, "CommitTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)

	midaz.On("CommitTransaction", mock.Anything, "org", "led", "rec_A").Return(nil).Once()
	midaz.On("PostMultiSourceTransaction", mock.Anything, "org", "led", mock.MatchedBy(func(tx *domain.MultiSourceTransactionPayload) bool {
		return tx.TotalAmount.Equal(decimal.NewFromInt(50)) && len(tx.Sources) == 1 && tx.Sources[0].AccountAlias == "@rec" &&
			tx.DestinationAccountAlias == domain.ExternalBRLAccountAlias &&
			tx.Metadata["receivables_count"] == 1
	})).Return("MIDAZ-1", nil).Once()
	repo.On("MarkInstallmentReconciled", mock.Anything, "inst_A", "MIDAZ-1", "group-1", mock.Anything).Return(nil).Once()
	_, err := handler.Settle(context.Background(), newInput("0.03"))
	require.NoError(t, err)
	midaz.AssertExpectations(t)
}

// The fee booked from the agreed rates was a guess; the deposit shows the real one, above or below it.
func TestSettle_CorrectsEstimatedFeesInTheMDRAccount(t *testing.T) {
	adjustment := SettlementDeductionItem{FeeType: FeeTypeMDRAdjustment, ChargedBy: "PAGBANK", Amount: decimal.NewFromInt(2)}
	run := func(deposit, excess string, deductions ...SettlementDeductionItem) (*domain.MultiSourceTransactionPayload, error) {
		repo, midaz := new(MockRepository), new(MockMidazClient)
		repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "A", 1).
			Return(installment("A", domain.InstallmentStatusPendingSettlement, "", ""), nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@rec"}, nil)
		repo.On("MarkInstallmentReconciled", mock.Anything, "inst_A", "MIDAZ-1", "group-1", mock.Anything).Return(nil)
		midaz.On("CommitTransaction", mock.Anything, "org", "led", "rec_A").Return(nil)
		var posted *domain.MultiSourceTransactionPayload
		midaz.On("PostMultiSourceTransaction", mock.Anything, "org", "led", mock.Anything).
			Run(func(args mock.Arguments) { posted = args.Get(3).(*domain.MultiSourceTransactionPayload) }).Return("MIDAZ-1", nil)

		in := settleInput("REC-SUMUP-A-1")
		in.TotalDepositAmount, in.FeeExcess, in.Deductions = decimal.RequireFromString(deposit), decimal.RequireFromString(excess), deductions
		_, err := NewSettleMatchedReceivableHandler(repo, midaz).Settle(context.Background(), in)
		return posted, err
	}

	tx, err := run("48", "0", adjustment)
	require.NoError(t, err)
	require.Len(t, tx.Deductions, 1)
	require.Equal(t, domain.MDRAccountAlias("@rec"), tx.Deductions[0].AccountAlias)

	tx, err = run("51.50", "1.50")
	require.NoError(t, err)
	require.Len(t, tx.Sources, 2)
	require.Equal(t, domain.MDRAccountAlias("@rec"), tx.Sources[1].AccountAlias)
	require.Equal(t, "51.5", tx.TotalAmount.String())

	for _, wrong := range []func() (*domain.MultiSourceTransactionPayload, error){
		func() (*domain.MultiSourceTransactionPayload, error) { return run("49", "1", adjustment) },
		func() (*domain.MultiSourceTransactionPayload, error) { return run("49", "-1") },
		func() (*domain.MultiSourceTransactionPayload, error) { return run("51", "2") },
		func() (*domain.MultiSourceTransactionPayload, error) { // the deductions leave nothing to write off
			return run("0", "0", SettlementDeductionItem{FeeType: "MACHINE_RENTAL", Amount: decimal.NewFromInt(50)})
		},
	} {
		tx, err := wrong()
		require.ErrorIs(t, err, ErrSettlementConflict)
		require.Nil(t, tx)
	}
}
