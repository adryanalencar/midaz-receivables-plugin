package command

import (
	"context"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestSettleMatchedReceivable_RejectsCancelledInstallment(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "NSU_X", 1).Return(&domain.Installment{
		ID: "inst_x", Acquirer: domain.AcquirerSumUp, NSU: "NSU_X", InstallmentNumber: 1,
		Status: domain.InstallmentStatusCancelled, MidazReceivableTxID: strPtr("rec_x"),
	}, nil)

	err := NewSettleMatchedReceivableHandler(repo, midaz).Execute(context.Background(), SettleMatchedReceivableInput{
		OrganizationID: "org", LedgerID: "led", BankTransactionID: "OFP-1",
		TotalDepositAmount: decimal.NewFromInt(97),
		Items:              []MatchedReceivableItem{{ReceivableCode: "REC-SUMUP-NSU_X-1", Amount: decimal.NewFromInt(97)}},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "CANCELLED")
	midaz.AssertNotCalled(t, "CommitTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	midaz.AssertNotCalled(t, "PostMultiSourceTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}
