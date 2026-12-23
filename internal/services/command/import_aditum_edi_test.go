package command

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func padRight(v string, n int) string {
	if len(v) >= n {
		return v[:n]
	}
	return v + strings.Repeat(" ", n-len(v))
}

// ediCVLine builds a fixed-width EDI 3.2 CV record (amounts in cents).
func ediCVLine(doc, nsu, txDate, settleDate string, n, count int, gross, fee int64) string {
	var b strings.Builder
	b.WriteString("CV")
	b.WriteString(padRight(doc, 15))
	b.WriteString(padRight(nsu, 12))
	b.WriteString(txDate)
	b.WriteString("143000")
	b.WriteString("1")
	b.WriteString(settleDate)
	b.WriteString("11")
	b.WriteString(fmt.Sprintf("%011d%011d%011d", gross*int64(count), fee*int64(count), (gross-fee)*int64(count)))
	b.WriteString(padRight("411111******1111", 19))
	b.WriteString(fmt.Sprintf("%02d%02d", n, count))
	b.WriteString(padRight(nsu, 12))
	b.WriteString(fmt.Sprintf("%011d%011d%011d", gross, fee, gross-fee))
	b.WriteString("001001234000123456780")
	b.WriteString(padRight("AUTH1", 12))
	b.WriteString("001")
	return b.String()
}

func ediFile(lines ...string) string {
	header := "A0" + "000000" + "20260320" + "120000" + "000042"
	return header + "\n" + strings.Join(lines, "\n") + "\n"
}

func aditumConn(t *testing.T, props map[string]any) (*domain.AcquirerConnection, *ImportAditumEdiHandler, *MockRepository, *fakeIngestor) {
	t.Helper()
	enc := testEncryptor(t)
	conn := &domain.AcquirerConnection{
		ID: "conn-a", ReceivablesAccountID: "acc-1", AcquirerType: domain.AcquirerAditum,
		Status:               domain.ConnectionStatusActive,
		CredentialsEncrypted: encryptedCreds(t, enc, domain.ConnectionCredentials{Token: "t", AdditionalProperties: props}),
	}
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-a").Return(conn, nil)
	ingestor := &fakeIngestor{}
	return conn, NewImportAditumEdiHandler(repo, enc, ingestor, syncTestConfig()), repo, ingestor
}

func TestImportAditumEdi_BooksUnknownCompleteSale(t *testing.T) {
	_, h, repo, ingestor := aditumConn(t, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerAditum, mock.Anything, mock.Anything).
		Return(nil, domain.ErrInstallmentNotFound)

	file := ediFile(
		ediCVLine("12345678000195", "000000000777", "20260320", "20260420", 1, 2, 5000, 150),
		ediCVLine("12345678000195", "000000000777", "20260320", "20260520", 2, 2, 5000, 150),
	)
	result, err := h.Execute(context.Background(), "conn-a", "ArquivoDoDia.txt", strings.NewReader(file))
	require.NoError(t, err)
	assert.Equal(t, "000042", result.MovementID)
	assert.Equal(t, 2, result.Records)
	assert.Equal(t, 1, result.Ingested)
	assert.Equal(t, []string{"000000000777"}, ingestor.ingested)
}

func TestImportAditumEdi_ReschedulesBookedInstallmentAndReportsDivergence(t *testing.T) {
	_, h, repo, ingestor := aditumConn(t, nil)
	oldDate := time.Date(2026, 4, 18, 0, 0, 0, 0, time.UTC)
	txID := "tx-1"
	inst1 := &domain.Installment{ID: "i1", ConnectionID: "conn-a", InstallmentNumber: 1, GrossAmount: decimal.NewFromInt(50),
		ExpectedSettlementDate: oldDate, Status: domain.InstallmentStatusPendingSettlement, MidazReceivableTxID: &txID}
	inst2 := &domain.Installment{ID: "i2", ConnectionID: "conn-a", InstallmentNumber: 2, GrossAmount: decimal.NewFromInt(49),
		ExpectedSettlementDate: oldDate, Status: domain.InstallmentStatusPendingSettlement, MidazReceivableTxID: &txID}

	// Padded NSU is unknown; the charges API stored it unpadded.
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerAditum, "000000000777", mock.Anything).
		Return(nil, domain.ErrInstallmentNotFound)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerAditum, "777", 1).Return(inst1, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerAditum, "777", 2).Return(inst2, nil)
	repo.On("FindSaleByNSU", mock.Anything, "conn-a", "777").Return(&domain.Sale{ID: "s1", ConnectionID: "conn-a", NSU: "777"}, nil)
	repo.On("SaveSaleWithInstallments", mock.Anything, mock.MatchedBy(func(s *domain.Sale) bool {
		return len(s.Installments) == 1 && s.Installments[0].ID == "i1" &&
			s.Installments[0].ExpectedSettlementDate.Equal(time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC)) &&
			s.Installments[0].MidazReceivableTxID != nil
	})).Return(nil)

	file := ediFile(
		ediCVLine("12345678000195", "000000000777", "20260320", "20260420", 1, 2, 5000, 150),
		ediCVLine("12345678000195", "000000000777", "20260320", "20260520", 2, 2, 5000, 150),
	)
	result, err := h.Execute(context.Background(), "conn-a", "f.txt", strings.NewReader(file))
	require.NoError(t, err)
	assert.Equal(t, 1, result.Rescheduled)
	require.Len(t, result.Divergences, 1)
	assert.Equal(t, 2, result.Divergences[0].InstallmentNumber)
	assert.Empty(t, ingestor.ingested)
	repo.AssertExpectations(t)
}

func TestImportAditumEdi_PartialUnknownSaleIsAnError(t *testing.T) {
	_, h, repo, ingestor := aditumConn(t, nil)
	repo.On("FindInstallmentByReceivableCode", mock.Anything, mock.Anything, domain.AcquirerAditum, mock.Anything, mock.Anything).
		Return(nil, domain.ErrInstallmentNotFound)

	file := ediFile(ediCVLine("12345678000195", "000000000888", "20260320", "20260520", 2, 3, 1000, 30))
	result, err := h.Execute(context.Background(), "conn-a", "f.txt", strings.NewReader(file))
	require.ErrorIs(t, err, ErrEdiHasErrors)
	require.Len(t, result.Errors, 1)
	assert.Contains(t, result.Errors[0].Message, "1 of 3 installments")
	assert.Empty(t, ingestor.ingested)
}

func TestImportAditumEdi_RejectsOtherMerchantAndNonEdi(t *testing.T) {
	_, h, _, _ := aditumConn(t, map[string]any{"merchant_credential": "99.999.999/0001-99"})

	file := ediFile(ediCVLine("12345678000195", "000000000777", "20260320", "20260420", 1, 1, 5000, 150))
	_, err := h.Execute(context.Background(), "conn-a", "f.txt", strings.NewReader(file))
	assert.ErrorIs(t, err, ErrEdiMerchantMismatch)

	_, err = h.Execute(context.Background(), "conn-a", "f.txt", strings.NewReader("hello\nworld\n"))
	assert.ErrorIs(t, err, ErrEdiInvalidFile)
}

func TestImportAditumEdi_RejectsNonAditumConnection(t *testing.T) {
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn-s").
		Return(&domain.AcquirerConnection{ID: "conn-s", AcquirerType: domain.AcquirerSumUp, Status: domain.ConnectionStatusActive}, nil)
	h := NewImportAditumEdiHandler(repo, testEncryptor(t), &fakeIngestor{}, syncTestConfig())

	_, err := h.Execute(context.Background(), "conn-s", "f.txt", strings.NewReader(ediFile()))
	assert.ErrorIs(t, err, ErrEdiNotAditumConnection)
}
