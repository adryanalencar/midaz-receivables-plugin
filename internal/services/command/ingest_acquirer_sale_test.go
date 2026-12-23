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

func TestIngestAcquirerSaleHandler_Execute(t *testing.T) {
	t.Run("Success 2 Installments D+0 Ingestion with Pending Status via Internal Acquirer Account", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)

		conn := &domain.AcquirerConnection{
			ID:                   "conn_123",
			ReceivablesAccountID: "acc_rec_456",
			AcquirerType:         domain.AcquirerSumUp,
		}

		acc := &domain.ReceivablesAccount{
			ID:                     "acc_rec_456",
			AccountAlias:           "@merchant_b_receivables",
			MDRRevenueAccountAlias: "@merchant_b_receivables_mdr",
		}

		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn_123").Return(conn, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc_rec_456").Return(acc, nil)

		saleDate := time.Date(2026, 7, 10, 15, 30, 0, 0, time.UTC)
		sale := &domain.Sale{
			ConnectionID:      "conn_123",
			Acquirer:          domain.AcquirerSumUp,
			NSU:               "NSU_TEST_001",
			SaleDate:          saleDate,
			GrossAmount:       decimal.NewFromFloat(200.00),
			TotalMDRFee:       decimal.NewFromFloat(6.00),
			TotalNetAmount:    decimal.NewFromFloat(194.00),
			InstallmentsCount: 2,
			Installments: []domain.Installment{
				{
					ID:                     "inst_1",
					InstallmentNumber:      1,
					GrossAmount:            decimal.NewFromFloat(100.00),
					MDRFee:                 decimal.NewFromFloat(3.00),
					NetAmount:              decimal.NewFromFloat(97.00),
					ExpectedSettlementDate: saleDate.AddDate(0, 0, 30),
				},
				{
					ID:                     "inst_2",
					InstallmentNumber:      2,
					GrossAmount:            decimal.NewFromFloat(100.00),
					MDRFee:                 decimal.NewFromFloat(3.00),
					NetAmount:              decimal.NewFromFloat(97.00),
					ExpectedSettlementDate: saleDate.AddDate(0, 0, 60),
				},
			},
		}

		repo.On("SaveSaleWithInstallments", mock.Anything, sale).Return(nil)

		// Expect Step A: Funding transaction for installment 1
		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "FUND-SUMUP-NSU_TEST_001-1@conn_123" &&
				tx.SourceAccountAlias == domain.ExternalBRLAccountAlias &&
				tx.Metadata["origin"] == "acquirer" && tx.Metadata["acquirer"] == "SUMUP" &&
				tx.DestinationAccountAlias == "@acquirer_sumup" &&
				tx.Amount.Equal(decimal.NewFromFloat(100.00)) &&
				tx.Pending == false
		})).Return("midaz_fund_tx_101", nil)
		repo.On("UpdateInstallmentFundingTxID", mock.Anything, "inst_1", "midaz_fund_tx_101").Return(nil)

		// Expect Step B: Pending transaction for installment 1
		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "REC-SUMUP-NSU_TEST_001-1@conn_123" &&
				tx.SourceAccountAlias == "@acquirer_sumup" &&
				tx.DestinationAccountAlias == "@merchant_b_receivables" &&
				tx.FeeAccountAlias == "@merchant_b_receivables_mdr" &&
				tx.Amount.Equal(decimal.NewFromFloat(100.00)) &&
				tx.Pending == true
		})).Return("midaz_tx_101", nil)

		repo.On("UpdateInstallmentReceivableTxID", mock.Anything, "inst_1", "midaz_tx_101").Return(nil)

		// Expect Step A: Funding transaction for installment 2
		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "FUND-SUMUP-NSU_TEST_001-2@conn_123" &&
				tx.SourceAccountAlias == domain.ExternalBRLAccountAlias &&
				tx.Metadata["origin"] == "acquirer" && tx.Metadata["acquirer"] == "SUMUP" &&
				tx.DestinationAccountAlias == "@acquirer_sumup" &&
				tx.Amount.Equal(decimal.NewFromFloat(100.00)) &&
				tx.Pending == false
		})).Return("midaz_fund_tx_102", nil)
		repo.On("UpdateInstallmentFundingTxID", mock.Anything, "inst_2", "midaz_fund_tx_102").Return(nil)

		// Expect Step B: Pending transaction for installment 2
		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "REC-SUMUP-NSU_TEST_001-2@conn_123" &&
				tx.SourceAccountAlias == "@acquirer_sumup" &&
				tx.DestinationAccountAlias == "@merchant_b_receivables" &&
				tx.FeeAccountAlias == "@merchant_b_receivables_mdr" &&
				tx.Amount.Equal(decimal.NewFromFloat(100.00)) &&
				tx.Pending == true
		})).Return("midaz_tx_102", nil)

		repo.On("UpdateInstallmentReceivableTxID", mock.Anything, "inst_2", "midaz_tx_102").Return(nil)

		handler := NewIngestAcquirerSaleHandler(repo, midazClient)
		err := handler.Execute(context.Background(), IngestAcquirerSaleInput{
			OrganizationID: "org_1",
			LedgerID:       "led_1",
			Sale:           sale,
		})

		require.NoError(t, err)
		repo.AssertExpectations(t)
		midazClient.AssertExpectations(t)
	})

	// Reprocessing the same sale (manual Sync or re-delivered webhook): the upsert returns the
	// persisted installments; installment 1 is fully booked, installment 2 was funded but its
	// pending transaction failed. Only installment 2's pending transaction may be posted.
	t.Run("Reprocessed Sale Does Not Relaunch Funding Or Pending", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)

		conn := &domain.AcquirerConnection{ID: "conn_123", ReceivablesAccountID: "acc_rec_456", AcquirerType: domain.AcquirerSumUp}
		acc := &domain.ReceivablesAccount{ID: "acc_rec_456", AccountAlias: "@merchant_b/receivables"}
		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn_123").Return(conn, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc_rec_456").Return(acc, nil)

		sale := &domain.Sale{
			ConnectionID:      "conn_123",
			Acquirer:          domain.AcquirerSumUp,
			NSU:               "NSU_AGAIN",
			GrossAmount:       decimal.NewFromFloat(200.00),
			InstallmentsCount: 2,
			Installments: []domain.Installment{
				{InstallmentNumber: 1, GrossAmount: decimal.NewFromFloat(100.00)},
				{InstallmentNumber: 2, GrossAmount: decimal.NewFromFloat(100.00)},
			},
		}

		fund1, rec1, fund2 := "fund-1", "rec-1", "fund-2"
		repo.On("SaveSaleWithInstallments", mock.Anything, sale).Run(func(args mock.Arguments) {
			s := args.Get(1).(*domain.Sale)
			s.Installments[0].ID = "inst_1"
			s.Installments[0].MidazFundingTxID = &fund1
			s.Installments[0].MidazReceivableTxID = &rec1
			s.Installments[1].ID = "inst_2"
			s.Installments[1].MidazFundingTxID = &fund2
		}).Return(nil)

		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "REC-SUMUP-NSU_AGAIN-2@conn_123" && tx.Pending
		})).Return("rec-2", nil).Once()
		repo.On("UpdateInstallmentReceivableTxID", mock.Anything, "inst_2", "rec-2").Return(nil)

		handler := NewIngestAcquirerSaleHandler(repo, midazClient)
		err := handler.Execute(context.Background(), IngestAcquirerSaleInput{OrganizationID: "org_1", LedgerID: "led_1", Sale: sale})

		require.NoError(t, err)
		repo.AssertExpectations(t)
		midazClient.AssertExpectations(t)
		midazClient.AssertNumberOfCalls(t, "PostTransaction", 1)
		repo.AssertNotCalled(t, "UpdateInstallmentFundingTxID", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("Fully Booked Sale Posts Nothing", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)

		conn := &domain.AcquirerConnection{ID: "conn_123", ReceivablesAccountID: "acc_rec_456", AcquirerType: domain.AcquirerSumUp}
		acc := &domain.ReceivablesAccount{ID: "acc_rec_456", AccountAlias: "@merchant_b/receivables"}
		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn_123").Return(conn, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc_rec_456").Return(acc, nil)

		sale := &domain.Sale{
			ConnectionID: "conn_123", Acquirer: domain.AcquirerSumUp, NSU: "NSU_DONE",
			GrossAmount: decimal.NewFromFloat(100.00), InstallmentsCount: 1,
			Installments: []domain.Installment{{InstallmentNumber: 1, GrossAmount: decimal.NewFromFloat(100.00)}},
		}
		rec := "rec-done"
		repo.On("SaveSaleWithInstallments", mock.Anything, sale).Run(func(args mock.Arguments) {
			s := args.Get(1).(*domain.Sale)
			s.Installments[0].ID = "inst_done"
			// Legacy row (before midaz_funding_tx_id existed): only the receivable ID is known.
			s.Installments[0].MidazReceivableTxID = &rec
		}).Return(nil)

		handler := NewIngestAcquirerSaleHandler(repo, midazClient)
		require.NoError(t, handler.Execute(context.Background(), IngestAcquirerSaleInput{OrganizationID: "org_1", LedgerID: "led_1", Sale: sale}))
		midazClient.AssertNotCalled(t, "PostTransaction", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("Funding Posted But Not Recorded Stops Before Pending", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)

		conn := &domain.AcquirerConnection{ID: "conn_123", ReceivablesAccountID: "acc_rec_456", AcquirerType: domain.AcquirerSumUp}
		acc := &domain.ReceivablesAccount{ID: "acc_rec_456", AccountAlias: "@merchant_b/receivables"}
		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn_123").Return(conn, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc_rec_456").Return(acc, nil)

		sale := &domain.Sale{
			ConnectionID: "conn_123", Acquirer: domain.AcquirerSumUp, NSU: "NSU_X",
			GrossAmount: decimal.NewFromFloat(100.00), InstallmentsCount: 1,
			Installments: []domain.Installment{{ID: "inst_x", InstallmentNumber: 1, GrossAmount: decimal.NewFromFloat(100.00)}},
		}
		repo.On("SaveSaleWithInstallments", mock.Anything, sale).Return(nil)
		midazClient.On("PostTransaction", mock.Anything, "org_1", "led_1", mock.MatchedBy(func(tx *domain.MidazTransactionPayload) bool {
			return tx.Code == "FUND-SUMUP-NSU_X-1@conn_123"
		})).Return("fund-x", nil).Once()
		repo.On("UpdateInstallmentFundingTxID", mock.Anything, "inst_x", "fund-x").Return(errors.New("db down"))

		handler := NewIngestAcquirerSaleHandler(repo, midazClient)
		err := handler.Execute(context.Background(), IngestAcquirerSaleInput{OrganizationID: "org_1", LedgerID: "led_1", Sale: sale})
		require.Error(t, err)
		midazClient.AssertNumberOfCalls(t, "PostTransaction", 1)
	})

	t.Run("Validation Errors", func(t *testing.T) {
		repo := new(MockRepository)
		midazClient := new(MockMidazClient)
		handler := NewIngestAcquirerSaleHandler(repo, midazClient)

		require.Equal(t, ErrNilSalePayload, handler.Execute(context.Background(), IngestAcquirerSaleInput{}))
		require.Equal(t, ErrEmptyConnectionID, handler.Execute(context.Background(), IngestAcquirerSaleInput{
			Sale: &domain.Sale{},
		}))
		require.Equal(t, ErrZeroGrossAmount, handler.Execute(context.Background(), IngestAcquirerSaleInput{
			Sale: &domain.Sale{ConnectionID: "conn_1"},
		}))
		require.Equal(t, ErrZeroInstallments, handler.Execute(context.Background(), IngestAcquirerSaleInput{
			Sale: &domain.Sale{
				ConnectionID: "conn_1",
				GrossAmount:  decimal.NewFromFloat(100),
			},
		}))
	})
}

func TestIngestAcquirerSale_FeeNotSentByTheAcquirer(t *testing.T) {
	run := func(stored *domain.Sale, method string) (*domain.Sale, error) {
		repo, midaz := new(MockRepository), new(MockMidazClient)
		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn").Return(&domain.AcquirerConnection{ID: "conn", ReceivablesAccountID: "acc", AgreedRates: testRates}, nil)
		repo.On("FindReceivablesAccountByID", mock.Anything, "acc").Return(&domain.ReceivablesAccount{ID: "acc", AccountAlias: "@a"}, nil)
		if stored != nil {
			repo.On("FindSaleByNSU", mock.Anything, "conn", "1").Return(stored, nil)
		} else {
			repo.On("FindSaleByNSU", mock.Anything, "conn", "1").Return(nil, domain.ErrSaleNotFound)
		}
		var saved *domain.Sale
		booked := "tx"
		repo.On("SaveSaleWithInstallments", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
			saved = args.Get(1).(*domain.Sale)
			saved.Installments[0].MidazFundingTxID, saved.Installments[0].MidazReceivableTxID = &booked, &booked
		}).Return(nil)

		hundred := decimal.NewFromInt(100)
		sale := &domain.Sale{
			ConnectionID: "conn", Acquirer: domain.AcquirerPagBank, NSU: "1", GrossAmount: hundred, InstallmentsCount: 1, CardBrand: "VISA",
			PaymentMethod: method, FeeMissing: true, Installments: []domain.Installment{{InstallmentNumber: 1, GrossAmount: hundred, NetAmount: hundred}},
		}
		err := NewIngestAcquirerSaleHandler(repo, midaz).Execute(context.Background(), IngestAcquirerSaleInput{Sale: sale})
		return saved, err
	}

	saved, err := run(nil, "DEBIT_CARD")
	require.NoError(t, err)
	assert.True(t, saved.FeeEstimated)
	assert.Equal(t, "98.51", saved.Installments[0].NetAmount.String())

	saved, err = run(nil, "CREDIT_CARD")
	assert.ErrorIs(t, err, domain.ErrNoAgreedRate)
	assert.Nil(t, saved, "nothing is stored or booked with a made up fee")

	saved, err = run(&domain.Sale{TotalMDRFee: decimal.RequireFromString("2"), FeeEstimated: true}, "DEBIT_CARD")
	require.NoError(t, err)
	assert.Equal(t, "98", saved.TotalNetAmount.String(), "a stored sale keeps its fee when the rates change")
}
