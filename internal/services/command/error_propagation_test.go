package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCreateReceivablesAccount_PropagatesSubaccountErrors(t *testing.T) {
	repo := new(MockRepository)
	midazClient := new(MockMidazClient)

	midazClient.On("CreateAccount", mock.Anything, "org_1", "led_1", "@merchant_b/receivables", "Merchant B", "creditCard", mock.Anything).
		Return("rec-uuid", nil)
	midazClient.On("CreateAccount", mock.Anything, "org_1", "led_1", "@merchant_b/receivables/mdr_revenue", mock.Anything, "revenue", mock.Anything).
		Return("", errors.New("midaz down"))

	handler := NewCreateReceivablesAccountHandler(repo, midazClient, nil)
	acc, err := handler.Execute(context.Background(), CreateReceivablesAccountInput{
		OrganizationID: "org_1",
		LedgerID:       "led_1",
		Alias:          "merchant_b",
		Name:           "Merchant B",
	})

	require.Error(t, err)
	assert.Nil(t, acc)
	assert.Contains(t, err.Error(), "mdr_revenue")
	repo.AssertNotCalled(t, "CreateReceivablesAccount", mock.Anything, mock.Anything)
}

func TestCreateReceivablesAccount_MatcherFailureIsNotFatal(t *testing.T) {
	repo := new(MockRepository)
	midazClient := new(MockMidazClient)
	matcherClient := new(MockMatcherClient)

	midazClient.On("CreateAccount", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return("some-uuid", nil)
	matcherClient.On("EnsureContextAndSources", mock.Anything).
		Return("", "", "", errors.New("matcher unreachable"))
	repo.On("CreateReceivablesAccount", mock.Anything, mock.MatchedBy(func(acc *domain.ReceivablesAccount) bool {
		return acc.MatcherContextID == ""
	})).Return(nil)

	handler := NewCreateReceivablesAccountHandler(repo, midazClient, matcherClient)
	_, err := handler.Execute(context.Background(), CreateReceivablesAccountInput{
		OrganizationID: "org_1",
		LedgerID:       "led_1",
		Alias:          "merchant_c",
		Name:           "Merchant C",
	})

	require.NoError(t, err)
	repo.AssertExpectations(t)
}

func TestSettleMatchedReceivable_ReportsFollowUpFailures(t *testing.T) {
	repo := new(MockRepository)
	midazClient := new(MockMidazClient)
	notifier := new(MockOpenFinanceNotifier)

	pendingTx := "TX-PENDING-1"
	inst := &domain.Installment{
		ID:                   "inst_1",
		ReceivablesAccountID: "acc_1",
		Acquirer:             domain.AcquirerSumUp,
		NSU:                  "NSU_1",
		InstallmentNumber:    1,
		NetAmount:            decimal.NewFromFloat(100),
		Status:               domain.InstallmentStatusPendingSettlement,
		MidazReceivableTxID:  &pendingTx,
	}
	acc := &domain.ReceivablesAccount{
		ID:                   "acc_1",
		AccountAlias:         "@m/receivables",
		CheckingAccountAlias: "@m/bank",
	}

	repo.On("FindInstallmentByReceivableCode", mock.Anything, domain.AcquirerSumUp, "NSU_1", 1).Return(inst, nil)
	repo.On("FindReceivablesAccountByID", mock.Anything, "acc_1").Return(acc, nil)
	midazClient.On("CommitTransaction", mock.Anything, "org_1", "led_1", pendingTx).Return(nil)
	midazClient.On("PostMultiSourceTransaction", mock.Anything, "org_1", "led_1", mock.Anything).Return("SETTLE-TX", nil)
	repo.On("MarkInstallmentReconciled", mock.Anything, "inst_1", "SETTLE-TX", "run_1", mock.Anything).
		Return(errors.New("db write failed"))
	notifier.On("MarkTransactionProcessed", mock.Anything, "BANK-TX-1", "SETTLE-TX").
		Return(errors.New("openfinance HTTP 500"))

	handler := NewSettleMatchedReceivableHandler(repo, midazClient).WithOpenFinanceNotifier(notifier)
	err := handler.Execute(context.Background(), SettleMatchedReceivableInput{
		OrganizationID:    "org_1",
		LedgerID:          "led_1",
		MatcherRunID:      "run_1",
		BankTransactionID: "BANK-TX-1",
		SettlementDate:    time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC),
		Items:             []MatchedReceivableItem{{SourceARecordID: "REC-SUMUP-NSU_1-1", Amount: decimal.NewFromFloat(100)}},
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSettlementFollowUpFailed)
	assert.Contains(t, err.Error(), "db write failed")
	assert.Contains(t, err.Error(), "openfinance HTTP 500")
	// Notification is still attempted even though marking the installment failed.
	notifier.AssertExpectations(t)
}
