package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers/aditum"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

var (
	ErrEdiNotAditumConnection = errors.New("import_aditum_edi: connection is not an Aditum connection")
	ErrEdiInvalidFile         = errors.New("import_aditum_edi: not an EDI 3.2 file (no A0 header and no CV records)")
	ErrEdiMerchantMismatch    = errors.New("import_aditum_edi: EDI file belongs to another merchant document")
	ErrEdiHasErrors           = errors.New("import_aditum_edi: some EDI records could not be applied")
)

// EdiImportIssue is a record-level problem or divergence found while importing an EDI file.
type EdiImportIssue struct {
	NSU               string `json:"nsu"`
	InstallmentNumber int    `json:"installmentNumber,omitempty"`
	Message           string `json:"message"`
}

// EdiImportResult summarizes the import of one EDI 3.2 file.
type EdiImportResult struct {
	ConnectionID   string           `json:"connectionId"`
	FileName       string           `json:"fileName,omitempty"`
	MovementID     string           `json:"movementId,omitempty"`
	GenerationDate *time.Time       `json:"generationDate,omitempty"`
	Records        int              `json:"records"`
	Sales          int              `json:"sales"`
	Ingested       int              `json:"ingested"`    // sales booked from the EDI (unknown before)
	Rescheduled    int              `json:"rescheduled"` // installments whose settlement date was updated
	Unchanged      int              `json:"unchanged"`
	Divergences    []EdiImportIssue `json:"divergences,omitempty"` // EDI amount differs from what was booked
	Errors         []EdiImportIssue `json:"errors,omitempty"`
}

// ImportAditumEdiHandler applies an Aditum EDI 3.2 file (ArquivoDoDia) to a connection.
//
// The EDI is the acquirer's settlement agenda, so for each CV record:
//   - installment already booked, same gross amount: its expected settlement date is set
//     to the EDI date (if different);
//   - installment already booked, different gross amount: reported as a divergence and
//     left untouched, because the Midaz pending transaction was posted with the old value;
//   - sale unknown and every installment present in the file: the sale is booked from
//     the EDI through the normal ingestion (local record + Midaz D+0 postings);
//   - sale unknown and only some installments in the file: reported as an error, since a
//     partial sale cannot be booked; the charges sync must bring it first.
//
// Re-importing the same file is safe: everything then counts as unchanged.
type ImportAditumEdiHandler struct {
	repo      domain.IReceivablesRepository
	encryptor crypto.Encryptor
	ingestor  saleIngestor
	cfg       *bootstrap.Config
}

func NewImportAditumEdiHandler(
	repo domain.IReceivablesRepository,
	encryptor crypto.Encryptor,
	ingestor saleIngestor,
	cfg *bootstrap.Config,
) *ImportAditumEdiHandler {
	return &ImportAditumEdiHandler{repo: repo, encryptor: encryptor, ingestor: ingestor, cfg: cfg}
}

// Execute imports one EDI file. It returns ErrEdiHasErrors (with the full result) when the
// file was processed but some records could not be applied.
func (h *ImportAditumEdiHandler) Execute(ctx context.Context, connectionID, fileName string, r io.Reader) (*EdiImportResult, error) {
	conn, err := h.repo.FindAcquirerConnectionByID(ctx, connectionID)
	if err != nil {
		return nil, fmt.Errorf("import_aditum_edi: failed looking up connection %s: %w", connectionID, err)
	}
	if conn == nil {
		return nil, fmt.Errorf("%w: %s", ErrSyncConnectionNotFound, connectionID)
	}
	if conn.AcquirerType != domain.AcquirerAditum {
		return nil, fmt.Errorf("%w: %s is %s", ErrEdiNotAditumConnection, conn.ID, conn.AcquirerType)
	}
	if !conn.IsActive() {
		return nil, fmt.Errorf("%w: %s is %s", ErrSyncConnectionInactive, conn.ID, conn.Status)
	}

	edi, err := aditum.ParseEdiLayout32(r)
	if err != nil {
		return nil, fmt.Errorf("import_aditum_edi: %w", err)
	}
	if edi.GenerationDate.IsZero() && len(edi.SalesRecords) == 0 {
		return nil, ErrEdiInvalidFile
	}

	if err := h.checkMerchant(conn, edi); err != nil {
		return nil, err
	}

	result := &EdiImportResult{
		ConnectionID: conn.ID,
		FileName:     fileName,
		MovementID:   edi.MovementID,
		Records:      len(edi.SalesRecords),
	}
	if !edi.GenerationDate.IsZero() {
		generated := edi.GenerationDate
		result.GenerationDate = &generated
	}

	sales, recordErrs := aditum.ConvertEdiToSales(edi)
	result.Sales = len(sales)
	for _, e := range recordErrs {
		result.Errors = append(result.Errors, EdiImportIssue{NSU: e.NSU, InstallmentNumber: e.InstallmentNumber, Message: e.Error})
	}

	for i := range sales {
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("import_aditum_edi: stopped: %w", err)
		}
		h.applySale(ctx, conn, &sales[i], result)
	}

	if len(result.Errors) > 0 {
		return result, fmt.Errorf("%w: %d error(s), first: NSU %s: %s",
			ErrEdiHasErrors, len(result.Errors), result.Errors[0].NSU, result.Errors[0].Message)
	}
	return result, nil
}

func (h *ImportAditumEdiHandler) applySale(ctx context.Context, conn *domain.AcquirerConnection, ediSale *aditum.EdiSale, result *EdiImportResult) {
	sale := &ediSale.Sale
	addErr := func(number int, msg string) {
		result.Errors = append(result.Errors, EdiImportIssue{NSU: sale.NSU, InstallmentNumber: number, Message: msg})
	}

	nsu, stored, err := h.findStoredInstallments(ctx, sale)
	if err != nil {
		addErr(0, err.Error())
		return
	}

	if len(stored) == 0 {
		if !ediSale.Complete {
			addErr(0, fmt.Sprintf("sale not found and the file holds only %d of %d installments; sync the connection's charges first",
				len(sale.Installments), sale.InstallmentsCount))
			return
		}
		sale.ConnectionID = conn.ID
		sale.ReceivablesAccountID = conn.ReceivablesAccountID
		if err := h.ingestor.Execute(ctx, IngestAcquirerSaleInput{
			OrganizationID: h.cfg.MidazOrganizationID,
			LedgerID:       h.cfg.MidazLedgerID,
			Sale:           sale,
		}); err != nil {
			addErr(0, "failed booking sale from EDI: "+err.Error())
			return
		}
		result.Ingested++
		return
	}

	toUpdate := make([]domain.Installment, 0)
	for _, ediInst := range sale.Installments {
		current, ok := stored[ediInst.InstallmentNumber]
		if !ok {
			addErr(ediInst.InstallmentNumber, "installment missing from a sale that is already booked")
			continue
		}
		if current.ConnectionID != conn.ID {
			addErr(ediInst.InstallmentNumber, fmt.Sprintf("installment belongs to connection %s", current.ConnectionID))
			continue
		}
		if !current.GrossAmount.Equal(ediInst.GrossAmount) {
			result.Divergences = append(result.Divergences, EdiImportIssue{
				NSU: nsu, InstallmentNumber: ediInst.InstallmentNumber,
				Message: fmt.Sprintf("EDI gross %s differs from booked gross %s; settlement date not changed",
					ediInst.GrossAmount.StringFixed(2), current.GrossAmount.StringFixed(2)),
			})
			continue
		}
		if current.Status != domain.InstallmentStatusPendingSettlement && current.Status != domain.InstallmentStatusOverdue {
			result.Unchanged++
			continue
		}
		if sameDay(current.ExpectedSettlementDate, ediInst.ExpectedSettlementDate) {
			result.Unchanged++
			continue
		}
		updated := *current
		updated.ExpectedSettlementDate = ediInst.ExpectedSettlementDate
		toUpdate = append(toUpdate, updated)
	}

	if len(toUpdate) == 0 {
		return
	}

	storedSale, err := h.repo.FindSaleByNSU(ctx, conn.ID, nsu)
	if err != nil || storedSale == nil {
		msg := "sale record not found"
		if err != nil {
			msg = err.Error()
		}
		addErr(0, "failed loading booked sale to update its agenda: "+msg)
		return
	}
	storedSale.Installments = toUpdate
	if err := h.repo.SaveSaleWithInstallments(ctx, storedSale); err != nil {
		addErr(0, "failed updating settlement dates: "+err.Error())
		return
	}
	result.Rescheduled += len(toUpdate)
}

// findStoredInstallments looks the sale's installments up by NSU, also trying the NSU
// without the EDI's zero padding (the charges API may report it unpadded). It returns
// the NSU variant that matched and the installments found, keyed by number.
func (h *ImportAditumEdiHandler) findStoredInstallments(ctx context.Context, sale *domain.Sale) (string, map[int]*domain.Installment, error) {
	variants := []string{sale.NSU}
	if trimmed := strings.TrimLeft(sale.NSU, "0"); trimmed != "" && trimmed != sale.NSU {
		variants = append(variants, trimmed)
	}

	for _, nsu := range variants {
		found := make(map[int]*domain.Installment)
		for _, inst := range sale.Installments {
			stored, err := h.repo.FindInstallmentByReceivableCode(ctx, sale.ConnectionID, domain.AcquirerAditum, nsu, inst.InstallmentNumber)
			if errors.Is(err, domain.ErrInstallmentNotFound) || (err == nil && stored == nil) {
				continue
			}
			if err != nil {
				return "", nil, fmt.Errorf("looking up installment %d: %w", inst.InstallmentNumber, err)
			}
			found[inst.InstallmentNumber] = stored
		}
		if len(found) > 0 {
			return nsu, found, nil
		}
	}
	return sale.NSU, nil, nil
}

// checkMerchant rejects a file whose CV records belong to another merchant document, when
// the connection's credentials declare one (merchant_credential, merchant_document or cnpj).
func (h *ImportAditumEdiHandler) checkMerchant(conn *domain.AcquirerConnection, edi *aditum.EdiFile32) error {
	creds, err := decryptConnectionCredentials(h.encryptor, conn)
	if err != nil {
		return fmt.Errorf("import_aditum_edi: %w", err)
	}

	expected := ""
	for _, key := range []string{"merchant_credential", "merchant_document", "cnpj"} {
		if v, ok := creds.AdditionalProperties[key].(string); ok && strings.TrimSpace(v) != "" {
			expected = normalizeDocument(v)
			break
		}
	}
	if expected == "" {
		return nil
	}

	for _, rec := range edi.SalesRecords {
		if doc := normalizeDocument(rec.MerchantDocument); doc != "" && doc != expected {
			return fmt.Errorf("%w: file has %s, connection expects %s", ErrEdiMerchantMismatch, doc, expected)
		}
	}
	return nil
}

func normalizeDocument(doc string) string {
	var b strings.Builder
	for _, r := range doc {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return strings.TrimLeft(b.String(), "0")
}

func sameDay(a, b time.Time) bool {
	return a.UTC().Format("2006-01-02") == b.UTC().Format("2006-01-02")
}
