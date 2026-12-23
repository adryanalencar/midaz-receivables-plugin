package command

import (
	"context"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	companyA = "aaaaaaaa-0000-4000-8000-000000000001"
	companyB = "bbbbbbbb-0000-4000-8000-000000000001"
	motherID = "aaaaaaaa-0000-4000-8000-00000000000a"
)

func midazAccount(id, alias, company, role string) *domain.MidazAccount {
	return &domain.MidazAccount{ID: id, Alias: alias, Metadata: map[string]any{
		domain.MetadataCompanyID: company, domain.MetadataRole: role,
	}}
}

func TestCreateReceivablesAccount_ForCompany(t *testing.T) {
	input := CreateReceivablesAccountInput{
		CompanyID: companyA, OrganizationID: "org", LedgerID: "led", Alias: "loja", Name: "Loja",
		MotherAccountAlias: "@mae", DefaultCheckingAccountAlias: "@mae_of_sicredi",
	}
	// find registers what Midaz answers for each lookup.
	find := func(m *MockMidazClient, accounts map[string]*domain.MidazAccount) {
		for ref, acc := range accounts {
			m.On("FindAccount", mock.Anything, "org", "led", ref).Return(acc, nil)
		}
		m.On("FindAccount", mock.Anything, "org", "led", mock.Anything).Return(nil, nil)
	}

	t.Run("uses its own accounts and records the company", func(t *testing.T) {
		repo, midaz := new(MockRepository), new(MockMidazClient)
		find(midaz, map[string]*domain.MidazAccount{
			"@mae":                   midazAccount(motherID, "@mae", companyA, domain.RoleMotherAccount),
			"@mae_of_sicredi":        midazAccount("of", "@mae_of_sicredi", companyA, ""),
			"@loja_receivables":      midazAccount("rec", "@loja_receivables", companyA, ""),
			"@loja_receivables_mdr":  midazAccount("mdr", "@loja_receivables_mdr", companyA, ""),
			"@loja_receivables_fees": midazAccount("fee", "@loja_receivables_fees", companyA, ""),
		})
		midaz.On("CreateAccount", mock.Anything, "org", "led", mock.Anything, mock.Anything, mock.Anything, mock.Anything, companyA).Return("rec", nil)
		repo.On("CreateReceivablesAccount", mock.Anything, mock.Anything).Return(nil)

		acc, err := NewCreateReceivablesAccountHandler(repo, midaz).Execute(context.Background(), input)
		require.NoError(t, err)
		assert.Equal(t, companyA, acc.CompanyID)
		assert.Equal(t, motherID, *acc.ParentAccountID)
		assert.Equal(t, "@mae", acc.MotherAccountAlias)
	})

	motherOfB := motherID
	for name, tc := range map[string]struct {
		change   func(*CreateReceivablesAccountInput)
		accounts map[string]*domain.MidazAccount
		want     error
	}{
		"no mother account": {
			func(in *CreateReceivablesAccountInput) { in.MotherAccountAlias = "" }, nil, ErrMotherAccountRequired,
		},
		"mother account does not exist": {nil, nil, ErrAccountNotFromCompany},
		"mother account of another company": {
			nil, map[string]*domain.MidazAccount{"@mae": midazAccount(motherID, "@mae", companyB, domain.RoleMotherAccount)}, ErrAccountNotFromCompany,
		},
		"the id wins over an alias of its own": {
			func(in *CreateReceivablesAccountInput) { in.ParentAccountID = &motherOfB },
			map[string]*domain.MidazAccount{
				"@mae":    midazAccount("x", "@mae", companyA, domain.RoleMotherAccount),
				motherOfB: midazAccount(motherOfB, "@outra", companyB, domain.RoleMotherAccount),
			}, ErrAccountNotFromCompany,
		},
		"own account that is not a mother account": {
			nil, map[string]*domain.MidazAccount{"@mae": midazAccount(motherID, "@mae", companyA, "")}, ErrAccountNotFromCompany,
		},
		"checking account of another company": {
			nil, map[string]*domain.MidazAccount{
				"@mae":            midazAccount(motherID, "@mae", companyA, domain.RoleMotherAccount),
				"@mae_of_sicredi": midazAccount("of", "@mae_of_sicredi", companyB, ""),
			}, ErrAccountNotFromCompany,
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo, midaz := new(MockRepository), new(MockMidazClient)
			find(midaz, tc.accounts)
			in := input
			if tc.change != nil {
				tc.change(&in)
			}
			_, err := NewCreateReceivablesAccountHandler(repo, midaz).Execute(context.Background(), in)
			require.ErrorIs(t, err, tc.want)
			midaz.AssertNotCalled(t, "CreateAccount", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}

	t.Run("does not take over an existing alias of another company", func(t *testing.T) {
		repo, midaz := new(MockRepository), new(MockMidazClient)
		find(midaz, map[string]*domain.MidazAccount{
			"@mae":              midazAccount(motherID, "@mae", companyA, domain.RoleMotherAccount),
			"@mae_of_sicredi":   midazAccount("of", "@mae_of_sicredi", companyA, ""),
			"@loja_receivables": midazAccount("rec-b", "@loja_receivables", companyB, ""),
		})
		midaz.On("CreateAccount", mock.Anything, "org", "led", "@loja_receivables", mock.Anything, mock.Anything, mock.Anything, companyA).Return("rec-b", nil)

		_, err := NewCreateReceivablesAccountHandler(repo, midaz).Execute(context.Background(), input)
		require.ErrorIs(t, err, ErrAliasTaken)
		repo.AssertNotCalled(t, "CreateReceivablesAccount", mock.Anything, mock.Anything)
	})
}

func TestSettle_RefusesReceivablesOfTwoCompanies(t *testing.T) {
	repo, midaz := new(MockRepository), new(MockMidazClient)
	connA, connB := "aaaaaaaa-0000-4000-8000-000000000003", "bbbbbbbb-0000-4000-8000-000000000003"
	var codes []string
	for conn, company := range map[string]string{connA: companyA, connB: companyB} {
		inst := &domain.Installment{ID: conn, ConnectionID: conn, ReceivablesAccountID: "acc-" + conn, Acquirer: domain.AcquirerSumUp, NSU: "1", InstallmentNumber: 1, Status: domain.InstallmentStatusPendingSettlement}
		repo.On("FindInstallmentByReceivableCode", mock.Anything, conn, domain.AcquirerSumUp, "1", 1).Return(inst, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc-"+conn).Return(&domain.ReceivablesAccount{ID: "acc-" + conn, CompanyID: company}, nil)
		codes = append(codes, inst.DeterministicReceivableCode())
	}

	_, err := NewSettleMatchedReceivableHandler(repo, midaz).Settle(context.Background(), settleInput(codes...))
	require.ErrorIs(t, err, ErrSettlementConflict)
	midaz.AssertExpectations(t) // nothing was posted
}
