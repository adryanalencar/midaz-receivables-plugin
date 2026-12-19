package command

import (
	"context"
	"strings"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCreateReceivablesAccountHandler_Execute(t *testing.T) {
	t.Run("Success with Subaccounts and Parent Account Hierarchy", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)
		matcherClient := new(MockMatcherClient)

		parentID := "01948df2-mother-0001"
		receivablesUUID := "01948df2-receivables-0002"

		// Expect creation of Receivables Subaccount
		midazClient.On("CreateAccount", mock.Anything, "org_1", "led_1", "@merchant_a_receivables", "Merchant Alpha", "creditCard", &parentID).
			Return(receivablesUUID, nil)

		// Expect creation of MDR Revenue Subaccount
		midazClient.On("CreateAccount", mock.Anything, "org_1", "led_1", "@merchant_a_receivables_mdr", "Merchant Alpha - MDR Revenue", "revenue", &receivablesUUID).
			Return("01948df2-mdr-0003", nil)

		// Expect creation of Fee/Tariff Subaccount
		midazClient.On("CreateAccount", mock.Anything, "org_1", "led_1", "@merchant_a_receivables_fees", "Merchant Alpha - Tariffs & Deductions", "deposit", &receivablesUUID).
			Return("01948df2-fees-0004", nil)

		// Expect Matcher Context Provisioning
		matcherClient.On("EnsureContextAndSources", mock.Anything).
			Return("ctx_merchant_a", "src_a", "src_b", nil)

		repo.On("CreateReceivablesAccount", mock.Anything, mock.MatchedBy(func(acc *domain.ReceivablesAccount) bool {
			return acc.AccountAlias == "@merchant_a_receivables" &&
				acc.MDRRevenueAccountAlias == "@merchant_a_receivables_mdr" &&
				acc.FeeAccountAlias == "@merchant_a_receivables_fees" &&
				acc.MotherAccountAlias == "@merchant_a" &&
				acc.ParentAccountID != nil && *acc.ParentAccountID == parentID &&
				acc.MatcherContextID == "ctx_merchant_a" &&
				acc.Name == "Merchant Alpha" &&
				acc.CheckingAccountAlias == "@merchant_a_of_sicredi"
		})).Return(nil)

		handler := NewCreateReceivablesAccountHandler(repo, midazClient, matcherClient)

		acc, err := handler.Execute(context.Background(), CreateReceivablesAccountInput{
			OrganizationID:              "org_1",
			LedgerID:                    "led_1",
			ParentAccountID:             &parentID,
			MotherAccountAlias:          "@merchant_a",
			Alias:                       "merchant_a",
			Name:                        "Merchant Alpha",
			CNPJ:                        "12345678000199",
			DefaultCheckingAccountAlias: "merchant_a/of_sicredi",
		})

		require.NoError(t, err)
		assert.Equal(t, "@merchant_a_receivables", acc.AccountAlias)
		assert.Equal(t, "@merchant_a_receivables_mdr", acc.MDRRevenueAccountAlias)
		assert.Equal(t, "@merchant_a_receivables_fees", acc.FeeAccountAlias)
		assert.Equal(t, "@merchant_a_of_sicredi", acc.CheckingAccountAlias)
		assert.Equal(t, "ctx_merchant_a", acc.MatcherContextID)
		midazClient.AssertExpectations(t)
		matcherClient.AssertExpectations(t)
		repo.AssertExpectations(t)
	})

	t.Run("Validation Errors", func(t *testing.T) {
		handler := NewCreateReceivablesAccountHandler(nil, nil, nil)

		_, err := handler.Execute(context.Background(), CreateReceivablesAccountInput{})
		assert.ErrorIs(t, err, ErrEmptyAccountAlias)

		_, err = handler.Execute(context.Background(), CreateReceivablesAccountInput{Alias: "valid"})
		assert.ErrorIs(t, err, ErrEmptyAccountName)

		_, err = handler.Execute(context.Background(), CreateReceivablesAccountInput{Alias: "bad alias!", Name: "X"})
		assert.ErrorIs(t, err, domain.ErrInvalidAliasBase)

		_, err = handler.Execute(context.Background(), CreateReceivablesAccountInput{Alias: strings.Repeat("a", 90), Name: "X"})
		assert.ErrorIs(t, err, domain.ErrAliasTooLong)
	})
}
