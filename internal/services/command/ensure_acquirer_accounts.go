package command

import (
	"context"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

type EnsureAcquirerAccountsHandler struct {
	midazClient domain.IMidazLedgerClient
}

func NewEnsureAcquirerAccountsHandler(midazClient domain.IMidazLedgerClient) *EnsureAcquirerAccountsHandler {
	return &EnsureAcquirerAccountsHandler{
		midazClient: midazClient,
	}
}

// Execute ensures the internal acquirer liquidity accounts exist in Midaz.
// The external counterpart (@external/BRL) is created by Midaz itself and is never provisioned here.
func (h *EnsureAcquirerAccountsHandler) Execute(ctx context.Context, organizationID, ledgerID string) error {
	acquirers := []domain.AcquirerType{
		domain.AcquirerSumUp,
		domain.AcquirerPagBank,
		domain.AcquirerAditum,
	}

	// Ensure internal liquidity accounts for each acquirer: @acquirer_<name>
	for _, acquirer := range acquirers {
		if _, err := h.midazClient.EnsureAcquirerInternalAccount(ctx, organizationID, ledgerID, acquirer); err != nil {
			return fmt.Errorf("ensure_acquirer_accounts: failed ensuring internal account for %s: %w", acquirer, err)
		}
	}

	return nil
}
