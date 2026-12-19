package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

var fixedNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func newReverseHandler(repo *MockRepository, midaz *MockMidazClient) *ReverseAcquirerSaleHandler {
	h := NewReverseAcquirerSaleHandler(repo, midaz, &bootstrap.Config{})
	h.now = func() time.Time { return fixedNow }
	return h
}

func pendingInstallment(n int, recTx, fundTx *string) domain.Installment {
	return domain.Installment{
		ID:                   "inst_" + string(rune('0'+n)),
		ConnectionID:         "conn_1",
		ReceivablesAccountID: "acc_1",
		Acquirer:             domain.AcquirerSumUp,
		NSU:                  "NSU1",
		InstallmentNumber:    n,
		GrossAmount:          decimal.NewFromInt(100),
		MDRFee:               decimal.NewFromInt(3),
		NetAmount:            decimal.NewFromInt(97),
		Status:               domain.InstallmentStatusPendingSettlement,
		MidazReceivableTxID:  recTx,
		MidazFundingTxID:     fundTx,
	}
}

func baseInput(kind domain.ReversalKind) ReverseAcquirerSaleInput {
	return ReverseAcquirerSaleInput{OrganizationID: "org", LedgerID: "led", ConnectionID: "conn_1", NSU: "NSU1", Kind: kind}
}

func TestReverseAcquirerSale_PendingCancellation(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	inst := pendingInstallment(1, strPtr("rec_tx"), strPtr("fund_tx"))

	repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{inst}, nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(&domain.ReceivablesAccount{ID: "acc_1"}, nil)
	midaz.On("CancelTransaction", mock.Anything, "org", "led", "rec_tx").Return(nil)
	midaz.On("RevertTransaction", mock.Anything, "org", "led", "fund_tx").Return("fund_rev", nil)
	repo.On("MarkInstallmentReversed", mock.Anything, "inst_1", domain.InstallmentReversal{
		Status: domain.InstallmentStatusCancelled, Reason: "cliente desistiu", ReversedAt: fixedNow,
	}).Return(nil)

	in := baseInput(domain.ReversalKindCancellation)
	in.Reason = "cliente desistiu"
	results, err := newReverseHandler(repo, midaz).Execute(context.Background(), in)

	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, ReversalActionMidazCancelled, results[0].Action)
	assert.Equal(t, domain.InstallmentStatusCancelled, results[0].Status)
	repo.AssertExpectations(t)
	midaz.AssertExpectations(t)
}

func TestReverseAcquirerSale_PendingChargebackAlreadyCommittedFallsBackToRevert(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	inst := pendingInstallment(1, strPtr("rec_tx"), strPtr("fund_tx"))

	repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{inst}, nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(&domain.ReceivablesAccount{ID: "acc_1"}, nil)
	midaz.On("CancelTransaction", mock.Anything, "org", "led", "rec_tx").Return(domain.ErrMidazTransactionNotPending)
	midaz.On("RevertTransaction", mock.Anything, "org", "led", "rec_tx").Return("rec_rev", nil)
	midaz.On("RevertTransaction", mock.Anything, "org", "led", "fund_tx").Return("", domain.ErrMidazTransactionAlreadyReverted)
	repo.On("MarkInstallmentReversed", mock.Anything, "inst_1", mock.MatchedBy(func(r domain.InstallmentReversal) bool {
		return r.Status == domain.InstallmentStatusChargeback && r.AcquirerDebitAmount == nil && r.Reason == "CHARGEBACK"
	})).Return(nil)

	results, err := newReverseHandler(repo, midaz).Execute(context.Background(), baseInput(domain.ReversalKindChargeback))

	require.NoError(t, err)
	assert.Equal(t, domain.InstallmentStatusChargeback, results[0].Status)
	midaz.AssertExpectations(t)
}

func TestReverseAcquirerSale_LegacyInstallmentWithoutFundingIDPostsMirrorEntry(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	inst := pendingInstallment(2, strPtr("rec_tx"), nil)

	repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{inst}, nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(&domain.ReceivablesAccount{ID: "acc_1", ExternalAccountAlias: "@external/BRL"}, nil)
	midaz.On("CancelTransaction", mock.Anything, "org", "led", "rec_tx").Return(nil)
	midaz.On("PostTransaction", mock.Anything, "org", "led", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
		return tx.Code == "UNFUND-SUMUP-NSU1-2" &&
			tx.SourceAccountAlias == "@acquirer/sumup" &&
			tx.DestinationAccountAlias == "@external/BRL" &&
			tx.Amount.Equal(decimal.NewFromInt(100)) && !tx.Pending
	})).Return("unfund_tx", nil)
	repo.On("MarkInstallmentReversed", mock.Anything, "inst_2", mock.Anything).Return(nil)

	_, err := newReverseHandler(repo, midaz).Execute(context.Background(), baseInput(domain.ReversalKindCancellation))

	require.NoError(t, err)
	midaz.AssertExpectations(t)
}

func TestReverseAcquirerSale_SettledChargebackRecordsDebtOnly(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	inst := pendingInstallment(1, strPtr("rec_tx"), strPtr("fund_tx"))
	inst.Status = domain.InstallmentStatusReconciled
	inst.MidazSettlementTxID = strPtr("settle_tx")

	repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{inst}, nil)
	repo.On("MarkInstallmentReversed", mock.Anything, "inst_1", mock.MatchedBy(func(r domain.InstallmentReversal) bool {
		return r.Status == domain.InstallmentStatusChargeback &&
			r.AcquirerDebitAmount != nil && r.AcquirerDebitAmount.Equal(decimal.NewFromInt(100))
	})).Return(nil)

	results, err := newReverseHandler(repo, midaz).Execute(context.Background(), baseInput(domain.ReversalKindChargeback))

	require.NoError(t, err)
	assert.Equal(t, ReversalActionDebtRecorded, results[0].Action)
	midaz.AssertNotCalled(t, "CancelTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	midaz.AssertNotCalled(t, "RevertTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	midaz.AssertNotCalled(t, "PostTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestReverseAcquirerSale_SelectedInstallmentsAndIdempotency(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	done := pendingInstallment(1, strPtr("rec_1"), strPtr("fund_1"))
	done.Status = domain.InstallmentStatusCancelled
	untouched := pendingInstallment(2, strPtr("rec_2"), strPtr("fund_2"))
	other := pendingInstallment(3, strPtr("rec_3"), strPtr("fund_3"))

	repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{done, untouched, other}, nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(&domain.ReceivablesAccount{ID: "acc_1"}, nil)
	midaz.On("CancelTransaction", mock.Anything, "org", "led", "rec_3").Return(nil)
	midaz.On("RevertTransaction", mock.Anything, "org", "led", "fund_3").Return("r", nil)
	repo.On("MarkInstallmentReversed", mock.Anything, "inst_3", mock.Anything).Return(nil)

	in := baseInput(domain.ReversalKindCancellation)
	in.InstallmentNumbers = []int{1, 3}
	results, err := newReverseHandler(repo, midaz).Execute(context.Background(), in)

	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, ReversalActionAlreadyDone, results[0].Action)
	assert.Equal(t, ReversalActionMidazCancelled, results[1].Action)
	midaz.AssertNotCalled(t, "CancelTransaction", mock.Anything, "org", "led", "rec_2")
	repo.AssertExpectations(t)
}

func TestReverseAcquirerSale_Errors(t *testing.T) {
	t.Run("invalid kind", func(t *testing.T) {
		_, err := newReverseHandler(new(MockRepository), new(MockMidazClient)).Execute(context.Background(), baseInput("REFUND"))
		assert.ErrorIs(t, err, ErrReverseInvalidKind)
	})

	t.Run("sale not booked", func(t *testing.T) {
		repo := new(MockRepository)
		repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").Return([]domain.Installment{}, nil)
		_, err := newReverseHandler(repo, new(MockMidazClient)).Execute(context.Background(), baseInput(domain.ReversalKindCancellation))
		assert.ErrorIs(t, err, ErrReverseSaleNotFound)
	})

	t.Run("unknown installment", func(t *testing.T) {
		repo := new(MockRepository)
		repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").
			Return([]domain.Installment{pendingInstallment(1, nil, nil)}, nil)
		in := baseInput(domain.ReversalKindCancellation)
		in.InstallmentNumbers = []int{4}
		_, err := newReverseHandler(repo, new(MockMidazClient)).Execute(context.Background(), in)
		assert.ErrorIs(t, err, ErrReverseUnknownInstallmt)
	})

	t.Run("midaz failure leaves installment untouched", func(t *testing.T) {
		repo, midaz := new(MockRepository), new(MockMidazClient)
		repo.On("ListInstallmentsBySale", mock.Anything, "conn_1", "NSU1").
			Return([]domain.Installment{pendingInstallment(1, strPtr("rec_tx"), strPtr("fund_tx"))}, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(&domain.ReceivablesAccount{ID: "acc_1"}, nil)
		midaz.On("CancelTransaction", mock.Anything, "org", "led", "rec_tx").Return(errors.New("boom"))

		_, err := newReverseHandler(repo, midaz).Execute(context.Background(), baseInput(domain.ReversalKindCancellation))
		require.Error(t, err)
		repo.AssertNotCalled(t, "MarkInstallmentReversed", mock.Anything, mock.Anything, mock.Anything)
	})
}
