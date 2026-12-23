package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

var (
	ErrNilSalePayload    = errors.New("ingest_acquirer_sale: nil sale payload")
	ErrEmptyConnectionID = errors.New("ingest_acquirer_sale: connection_id is required")
	ErrZeroGrossAmount   = errors.New("ingest_acquirer_sale: gross amount must be greater than zero")
	ErrZeroInstallments  = errors.New("ingest_acquirer_sale: installments count must be at least 1")
)

type IngestAcquirerSaleInput struct {
	OrganizationID string       `json:"organizationId"`
	LedgerID       string       `json:"ledgerId"`
	Sale           *domain.Sale `json:"sale"`
}

type IngestAcquirerSaleHandler struct {
	repo        domain.IReceivablesRepository
	midazClient domain.IMidazLedgerClient
	cfg         *bootstrap.Config
}

func NewIngestAcquirerSaleHandler(repo domain.IReceivablesRepository, midazClient domain.IMidazLedgerClient, cfg ...*bootstrap.Config) *IngestAcquirerSaleHandler {
	var config *bootstrap.Config
	if len(cfg) > 0 {
		config = cfg[0]
	}
	return &IngestAcquirerSaleHandler{
		repo:        repo,
		midazClient: midazClient,
		cfg:         config,
	}
}

// estimateFee fills in the fee the acquirer did not send, from the agreed rates. A sale already stored keeps
// its fee: the rates may have changed since, and its transactions may already be in Midaz.
func (h *IngestAcquirerSaleHandler) estimateFee(ctx context.Context, conn *domain.AcquirerConnection, sale *domain.Sale) error {
	stored, err := h.repo.FindSaleByNSU(ctx, conn.ID, sale.NSU)
	if err != nil && !errors.Is(err, domain.ErrSaleNotFound) {
		return fmt.Errorf("failed looking up sale: %w", err)
	}
	if err == nil && stored != nil {
		sale.SetFee(stored.TotalMDRFee)
		sale.FeeEstimated = stored.FeeEstimated
		return nil
	}
	fee, err := domain.EstimateFee(conn.AgreedRates, sale)
	if err != nil {
		return err
	}
	sale.SetFee(fee)
	sale.FeeEstimated = true
	return nil
}

func (h *IngestAcquirerSaleHandler) Execute(ctx context.Context, input IngestAcquirerSaleInput) error {
	sale := input.Sale
	if sale == nil {
		return ErrNilSalePayload
	}
	if strings.TrimSpace(sale.ConnectionID) == "" {
		return ErrEmptyConnectionID
	}
	if sale.GrossAmount.IsZero() || sale.GrossAmount.IsNegative() {
		return ErrZeroGrossAmount
	}
	if sale.InstallmentsCount <= 0 || len(sale.Installments) == 0 {
		return ErrZeroInstallments
	}

	// 1. Look up parent connection and receivables account to obtain Midaz target alias
	conn, err := h.repo.FindAcquirerConnectionByID(ctx, sale.ConnectionID)
	if err != nil {
		return fmt.Errorf("ingest_acquirer_sale: failed looking up connection: %w", err)
	}
	if conn == nil {
		return fmt.Errorf("ingest_acquirer_sale: connection %s not found", sale.ConnectionID)
	}

	acc, err := h.repo.FindReceivablesAccountByID(ctx, conn.ReceivablesAccountID)
	if err != nil {
		return fmt.Errorf("ingest_acquirer_sale: failed looking up account: %w", err)
	}
	if acc == nil {
		return fmt.Errorf("ingest_acquirer_sale: parent receivables account %s not found", conn.ReceivablesAccountID)
	}

	sale.ReceivablesAccountID = acc.ID
	for i := range sale.Installments {
		sale.Installments[i].ReceivablesAccountID = acc.ID
		sale.Installments[i].ConnectionID = conn.ID
		sale.Installments[i].Acquirer = sale.Acquirer
		sale.Installments[i].NSU = sale.NSU
	}

	if sale.FeeMissing {
		if err := h.estimateFee(ctx, conn, sale); err != nil {
			return fmt.Errorf("ingest_acquirer_sale: %w", err)
		}
	}

	// 2. Persist sale and installments to local database. The upsert returns each installment as
	//    persisted, so on a reprocessed sale (manual Sync or re-delivered webhook) we know which
	//    Midaz transactions were already posted and skip them below.
	if err := h.repo.SaveSaleWithInstallments(ctx, sale); err != nil {
		return fmt.Errorf("ingest_acquirer_sale: failed saving sale and installments: %w", err)
	}

	// 3. Post D+0 two-step double-entry in Midaz for each installment:
	//    Step A: Fund the internal acquirer account from @external/BRL (immediate); the origin
	//            is identified by metadata ("origin", "acquirer"), not by a dedicated external account
	//    Step B: Allocate from internal acquirer account to receivables account as PENDING (on-hold)
	acquirerInternalAlias := domain.AcquirerInternalAccountAlias(sale.Acquirer)

	for i := range sale.Installments {
		inst := &sale.Installments[i]

		// Already booked: the pending receivable exists in Midaz (and therefore its funding too).
		// Covers installments already settled/reconciled as well.
		if hasTxID(inst.MidazReceivableTxID) {
			continue
		}

		code := inst.DeterministicReceivableCode()
		fundingCode := inst.DeterministicFundingCode()

		// Step A: Immediate Funding to Internal Acquirer Account (skipped if a previous run
		// already funded it but failed before posting Step B)
		if !hasTxID(inst.MidazFundingTxID) {
			fundTx := &domain.MidazTransactionPayload{
				ChartOfAccountsGroupName: "ACQUIRER_FUNDING",
				Description: fmt.Sprintf("Funding %s Acquirer Liquidity for Sale NSU %s (Installment %d/%d)",
					sale.Acquirer, sale.NSU, inst.InstallmentNumber, sale.InstallmentsCount),
				Code:                    fundingCode,
				Amount:                  inst.GrossAmount,
				SourceAccountAlias:      domain.ExternalBRLAccountAlias,
				DestinationAccountAlias: acquirerInternalAlias,
				Pending:                 false,
				Metadata: map[string]any{
					"origin":             "acquirer",
					"acquirer":           string(sale.Acquirer),
					"nsu":                sale.NSU,
					"installment_number": inst.InstallmentNumber,
				},
			}

			fundTxID, err := h.midazClient.PostTransaction(ctx, input.OrganizationID, input.LedgerID, fundTx)
			if err != nil {
				return fmt.Errorf("ingest_acquirer_sale: failed posting funding transaction for installment %d: %w", inst.InstallmentNumber, err)
			}
			inst.MidazFundingTxID = &fundTxID
			if err := h.repo.UpdateInstallmentFundingTxID(ctx, inst.ID, fundTxID); err != nil {
				return fmt.Errorf("ingest_acquirer_sale: funding transaction %s posted but not recorded for installment %d: %w", fundTxID, inst.InstallmentNumber, err)
			}
		}

		// Step B: Post Pending Transaction from internal acquirer account (puts funds on-hold in @acquirer_<name>)
		mdrAccountAlias := acc.MDRRevenueAccountAlias
		if mdrAccountAlias == "" {
			mdrAccountAlias = domain.MDRAccountAlias(acc.AccountAlias)
		}

		metadata := map[string]any{
			"acquirer":                 string(sale.Acquirer),
			"connection_id":            conn.ID,
			"receivables_account_id":   acc.ID,
			"nsu":                      sale.NSU,
			"tid":                      sale.TID,
			"installment_number":       inst.InstallmentNumber,
			"total_installments":       sale.InstallmentsCount,
			"gross_amount":             inst.GrossAmount.StringFixed(2),
			"mdr_fee":                  inst.MDRFee.StringFixed(2),
			"net_amount":               inst.NetAmount.StringFixed(2),
			"expected_settlement_date": inst.ExpectedSettlementDate.Format("2006-01-02"),
			"reason":                   "mdr_discount",
			"charged_by":               string(sale.Acquirer),
		}

		tx := &domain.MidazTransactionPayload{
			ChartOfAccountsGroupName: "ACQUIRER_RECEIVABLES",
			Description: fmt.Sprintf("%s Card Receivable - Installment %d/%d (NSU: %s)",
				sale.Acquirer, inst.InstallmentNumber, sale.InstallmentsCount, sale.NSU),
			Code:                    code,
			Amount:                  inst.GrossAmount,
			FeeAmount:               inst.MDRFee,
			FeeAccountAlias:         mdrAccountAlias,
			SourceAccountAlias:      acquirerInternalAlias,
			DestinationAccountAlias: acc.AccountAlias,
			Pending:                 true,
			Metadata:                metadata,
		}

		txID, err := h.midazClient.PostTransaction(ctx, input.OrganizationID, input.LedgerID, tx)
		if err != nil {
			return fmt.Errorf("ingest_acquirer_sale: failed posting D+0 pending transaction for installment %d: %w", inst.InstallmentNumber, err)
		}

		inst.MidazReceivableTxID = &txID
		if err := h.repo.UpdateInstallmentReceivableTxID(ctx, inst.ID, txID); err != nil {
			return fmt.Errorf("ingest_acquirer_sale: pending transaction %s posted but not recorded for installment %d: %w", txID, inst.InstallmentNumber, err)
		}
	}

	return nil
}

func hasTxID(id *string) bool {
	return id != nil && strings.TrimSpace(*id) != ""
}
