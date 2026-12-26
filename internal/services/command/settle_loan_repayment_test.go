package command

import (
	"context"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// What pays back a loan of the acquirer is not a fee. The external account is never on both sides, which Midaz refuses.
func TestLoanRepaymentLeavesThroughTheExternalAccount(t *testing.T) {
	for name, c := range map[string]struct{ deposit, surplus string }{
		"exact":                 {"85.00", "0"},
		"with cents of surplus": {"85.02", "0.02"},
	} {
		t.Run(name, func(t *testing.T) {
			repo, midazClient := new(MockRepository), new(MockMidazClient)
			repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerSumUp, "NSU", 1).Return(&domain.Installment{ID: "inst",
				ReceivablesAccountID: "acc", Acquirer: domain.AcquirerSumUp, NSU: "NSU", InstallmentNumber: 1, NetAmount: decimal.NewFromInt(100),
				Status: domain.InstallmentStatusPendingSettlement}, nil)
			repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@x_receivables",
				FeeAccountAlias: "@x_fees", CheckingAccountAlias: "@bank"}, nil)
			midazClient.On("PostMultiSourceTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MultiSourceTransactionPayload) bool {
				return len(tx.Sources) == 1 && len(tx.Deductions) == 1 && tx.Deductions[0].AccountAlias == domain.ExternalBRLAccountAlias &&
					tx.Deductions[0].Amount.Equal(decimal.NewFromInt(15)) && tx.DestinationAccountAlias == domain.ExternalBRLAccountAlias
			})).Return("TX", nil).Once()
			repo.On("MarkInstallmentReconciled", mock.Anything, mock.Anything, "TX", mock.Anything, mock.Anything).Return(nil).Once()

			err := NewSettleMatchedReceivableHandler(repo, midazClient).Execute(context.Background(), SettleMatchedReceivableInput{
				OrganizationID: "org_1", LedgerID: "led_1", ReconciliationID: "run", BankTransactionID: "BANK",
				TotalDepositAmount: decimal.RequireFromString(c.deposit), Surplus: decimal.RequireFromString(c.surplus), SettlementDate: time.Now(),
				Items:      []MatchedReceivableItem{{ReceivableCode: "REC-SUMUP-NSU-1", Amount: decimal.NewFromInt(100)}},
				Deductions: []SettlementDeductionItem{{FeeType: FeeTypeLoanRepayment, ChargedBy: "SUMUP", Amount: decimal.NewFromInt(15)}},
			})
			require.NoError(t, err)
			midazClient.AssertExpectations(t)
		})
	}
}
