package command

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/google/uuid"
)

var (
	ErrEmptyAccountAlias = errors.New("create_receivables_account: alias is required")
	ErrEmptyAccountName  = errors.New("create_receivables_account: name is required")
	// ErrMotherAccountRequired, ErrAccountNotFromCompany and ErrAliasTaken only apply to requests
	// made for a company. They never tell whether the account exists for someone else.
	ErrMotherAccountRequired = errors.New("create_receivables_account: parentAccountId or motherAccountAlias is required")
	ErrAccountNotFromCompany = errors.New("create_receivables_account: account not found in this company")
	ErrAliasTaken            = errors.New("create_receivables_account: alias is not available")
)

type CreateReceivablesAccountInput struct {
	CompanyID                   string         `json:"-"` // set from the authenticated request, never from the body
	OrganizationID              string         `json:"organizationId"`
	LedgerID                    string         `json:"ledgerId"`
	ParentAccountID             *string        `json:"parentAccountId,omitempty"`    // Mother Account ID in Midaz (CNPJ Master)
	MotherAccountAlias          string         `json:"motherAccountAlias,omitempty"` // e.g. "@merchant_alpha"
	Alias                       string         `json:"alias"`                        // stable client identifier, e.g. "merchant_alpha" -> "@merchant_alpha_receivables"
	Name                        string         `json:"name"`
	CNPJ                        string         `json:"cnpj"`
	DefaultCheckingAccountAlias string         `json:"defaultCheckingAccountAlias"`
	Metadata                    map[string]any `json:"metadata"`
}

type CreateReceivablesAccountHandler struct {
	repo        domain.IReceivablesRepository
	midazClient domain.IMidazLedgerClient
	cfg         *bootstrap.Config
}

func NewCreateReceivablesAccountHandler(
	repo domain.IReceivablesRepository,
	midazClient domain.IMidazLedgerClient,
	cfg ...*bootstrap.Config,
) *CreateReceivablesAccountHandler {
	var config *bootstrap.Config
	if len(cfg) > 0 {
		config = cfg[0]
	}
	return &CreateReceivablesAccountHandler{
		repo:        repo,
		midazClient: midazClient,
		cfg:         config,
	}
}

func (h *CreateReceivablesAccountHandler) Execute(ctx context.Context, input CreateReceivablesAccountInput) (*domain.ReceivablesAccount, error) {
	if strings.TrimSpace(input.Alias) == "" {
		return nil, ErrEmptyAccountAlias
	}
	if strings.TrimSpace(input.Name) == "" {
		return nil, ErrEmptyAccountName
	}

	base, err := domain.NormalizeAliasBase(input.Alias)
	if err != nil {
		return nil, fmt.Errorf("create_receivables_account: %w", err)
	}

	alias, mdrAlias, feeAlias, err := domain.ReceivablesAccountAliases(base)
	if err != nil {
		return nil, fmt.Errorf("create_receivables_account: %w", err)
	}

	checkingAlias := domain.NormalizeAccountAlias(input.DefaultCheckingAccountAlias)
	motherAlias := domain.NormalizeAccountAlias(input.MotherAccountAlias)

	if input.CompanyID != "" {
		mother, err := h.companyMotherAccount(ctx, input, motherAlias)
		if err != nil {
			return nil, err
		}
		input.ParentAccountID, motherAlias = &mother.ID, mother.Alias

		if checkingAlias != "" {
			if err := h.requireOwned(ctx, input, checkingAlias, ErrAccountNotFromCompany); err != nil {
				return nil, err
			}
		}
	}

	// 1. Provision Receivables Subaccount in Midaz with native parentAccountId (Mother Account)
	midazAccountID, err := h.provision(ctx, input, alias, input.Name, "creditCard", input.ParentAccountID)
	if err != nil {
		return nil, fmt.Errorf("create_receivables_account: failed to provision receivables account in Midaz: %w", err)
	}

	// Determine parent UUID for subaccounts (prefer receivables account if UUID returned, fallback to mother account)
	var subParentID *string
	if midazAccountID != "" && midazAccountID != alias {
		subParentID = &midazAccountID
	} else if input.ParentAccountID != nil {
		subParentID = input.ParentAccountID
	}

	// 2. Provision MDR Revenue Subaccount in Midaz (@<merchant>_receivables_mdr, child via parentAccountId)
	if _, err := h.provision(ctx, input, mdrAlias, input.Name+" - MDR Revenue", "revenue", subParentID); err != nil {
		return nil, fmt.Errorf("create_receivables_account: failed to provision MDR revenue subaccount %s in Midaz: %w", mdrAlias, err)
	}

	// 3. Provision Tariff/Fee Subaccount in Midaz (@<merchant>_receivables_fees, child via parentAccountId)
	if _, err := h.provision(ctx, input, feeAlias, input.Name+" - Tariffs & Deductions", "deposit", subParentID); err != nil {
		return nil, fmt.Errorf("create_receivables_account: failed to provision fees subaccount %s in Midaz: %w", feeAlias, err)
	}

	now := time.Now().UTC()
	account := &domain.ReceivablesAccount{
		ID:                     uuid.NewString(),
		CompanyID:              input.CompanyID,
		OrganizationID:         input.OrganizationID,
		LedgerID:               input.LedgerID,
		MidazAccountID:         midazAccountID,
		ParentAccountID:        input.ParentAccountID,
		MotherAccountAlias:     motherAlias,
		AccountAlias:           alias,
		MDRRevenueAccountAlias: mdrAlias,
		FeeAccountAlias:        feeAlias,
		CheckingAccountAlias:   checkingAlias,
		Name:                   input.Name,
		Status:                 "ACTIVE",
		CreatedAt:              now,
		UpdatedAt:              now,
	}

	if err := h.repo.CreateReceivablesAccount(ctx, account); err != nil {
		return nil, fmt.Errorf("create_receivables_account: failed to persist in repository: %w", err)
	}

	return account, nil
}

// provision creates a Midaz account. The alias is chosen by the user and Midaz answers with the
// existing account when it is taken, so for a company the result is only accepted if it is its own.
func (h *CreateReceivablesAccountHandler) provision(ctx context.Context, input CreateReceivablesAccountInput, alias, name, accountType string, parentID *string) (string, error) {
	id, err := h.midazClient.CreateAccount(ctx, input.OrganizationID, input.LedgerID, alias, name, accountType, parentID, input.CompanyID)
	if err != nil {
		return "", err
	}
	if input.CompanyID != "" {
		if err := h.requireOwned(ctx, input, alias, ErrAliasTaken); err != nil {
			return "", err
		}
	}
	return id, nil
}

// companyMotherAccount resolves the mother account of the request and checks it is the company's.
func (h *CreateReceivablesAccountHandler) companyMotherAccount(ctx context.Context, input CreateReceivablesAccountInput, motherAlias string) (*domain.MidazAccount, error) {
	ref := motherAlias
	if input.ParentAccountID != nil && *input.ParentAccountID != "" {
		if _, err := uuid.Parse(*input.ParentAccountID); err != nil {
			return nil, fmt.Errorf("mother account: %w", ErrAccountNotFromCompany)
		}
		ref = *input.ParentAccountID
	}
	if ref == "" {
		return nil, ErrMotherAccountRequired
	}

	acc, err := h.midazClient.FindAccount(ctx, input.OrganizationID, input.LedgerID, ref)
	if err != nil {
		return nil, fmt.Errorf("create_receivables_account: failed looking up mother account: %w", err)
	}
	if !acc.OwnedBy(input.CompanyID) || acc.Metadata[domain.MetadataRole] != domain.RoleMotherAccount {
		return nil, fmt.Errorf("mother account: %w", ErrAccountNotFromCompany)
	}
	return acc, nil
}

func (h *CreateReceivablesAccountHandler) requireOwned(ctx context.Context, input CreateReceivablesAccountInput, alias string, notOwned error) error {
	acc, err := h.midazClient.FindAccount(ctx, input.OrganizationID, input.LedgerID, alias)
	if err != nil {
		return fmt.Errorf("create_receivables_account: failed looking up %s: %w", alias, err)
	}
	if !acc.OwnedBy(input.CompanyID) {
		return fmt.Errorf("%s: %w", alias, notOwned)
	}
	return nil
}
