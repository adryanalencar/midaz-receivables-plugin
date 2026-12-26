package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateReceivablesAccount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	account := &domain.ReceivablesAccount{
		ID:                   "acc-001",
		OrganizationID:       "org-001",
		LedgerID:             "led-001",
		MidazAccountID:       "mid-acc-001",
		AccountAlias:         "@merchant_alpha_receivables",
		CheckingAccountAlias: "@merchant_alpha_of_sicredi",
		Name:                 "Receivables - Merchant Alpha",
		Status:               "ACTIVE",
		CompanyID:            "11111111-1111-4111-8111-111111111111",
	}

	mock.ExpectExec("INSERT INTO receivables_accounts").
		WithArgs(
			account.ID, account.OrganizationID, account.LedgerID, account.MidazAccountID, account.ParentAccountID,
			nil, account.AccountAlias, nil, nil, account.CheckingAccountAlias,
			account.Name, account.Status, sqlmock.AnyArg(), sqlmock.AnyArg(), account.CompanyID,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.CreateReceivablesAccount(context.Background(), account)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestFindReceivablesAccountByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{
		"id", "organization_id", "ledger_id", "midaz_account_id", "parent_account_id",
		"mother_account_alias", "account_alias", "mdr_revenue_account_alias", "fee_account_alias", "checking_account_alias",
		"name", "status", "created_at", "updated_at", "company_id",
	}).AddRow(
		"acc-001", "org-001", "led-001", "mid-acc-001", nil,
		nil, "@merchant_alpha_receivables", "@merchant_alpha_receivables_mdr", "@merchant_alpha_receivables_fees", "@merchant_alpha_of_sicredi",
		"Receivables - Alpha", "ACTIVE", now, now, nil,
	)

	mock.ExpectQuery("SELECT (.+) FROM receivables_accounts WHERE id = \\$1").
		WithArgs("acc-001").
		WillReturnRows(rows)

	acc, err := repo.FindReceivablesAccountByID(context.Background(), "acc-001")
	assert.NoError(t, err)
	assert.NotNil(t, acc)
	assert.Equal(t, "acc-001", acc.ID)
	assert.Equal(t, "@merchant_alpha_receivables", acc.AccountAlias)
	assert.Equal(t, "@merchant_alpha_receivables_mdr", acc.MDRRevenueAccountAlias)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestCreateAcquirerConnection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	conn := &domain.AcquirerConnection{
		ID:                   "conn-001",
		ReceivablesAccountID: "acc-001",
		AcquirerType:         domain.AcquirerSumUp,
		DisplayName:          "SumUp Main POS",
		CredentialsEncrypted: "encrypted_base64_payload",
		Status:               domain.ConnectionStatusActive,
		AutoSyncEnabled:      true,
		SyncIntervalMinutes:  60,
		AgreedRates:          []domain.AgreedRate{{PaymentMethod: "PIX", InstallmentsFrom: 1, InstallmentsTo: 1, Rate: decimal.RequireFromString("0.99")}},
	}

	mock.ExpectExec("INSERT INTO acquirer_connections").
		WithArgs(
			conn.ID, conn.ReceivablesAccountID, conn.AcquirerType, conn.DisplayName,
			conn.CredentialsEncrypted, conn.Status, conn.AutoSyncEnabled, conn.SyncIntervalMinutes,
			sqlmock.AnyArg(), sqlmock.AnyArg(), `[{"paymentMethod":"PIX","installmentsFrom":1,"installmentsTo":1,"rate":"0.99"}]`,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.CreateAcquirerConnection(context.Background(), conn)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestFindAcquirerConnectionByID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{
		"id", "receivables_account_id", "acquirer_type", "display_name",
		"credentials_encrypted", "status", "auto_sync_enabled", "sync_interval_minutes",
		"last_sync_at", "last_sync_status", "last_sync_error",
		"created_at", "updated_at", "agreed_rates", "reversal_rule",
	}).AddRow(
		"conn-001", "acc-001", "SUMUP", "SumUp Main POS",
		"encrypted_base64_payload", "ACTIVE", true, 60,
		nil, nil, nil,
		now, now, []byte(`[{"paymentMethod":"PIX","installmentsFrom":1,"installmentsTo":1,"rate":"0.99"}]`),
		[]byte(`{"cancellation":"NEVER","chargeback":"ALWAYS"}`),
	)

	mock.ExpectQuery("SELECT (.+) FROM acquirer_connections WHERE id = \\$1").
		WithArgs("conn-001").
		WillReturnRows(rows)

	conn, err := repo.FindAcquirerConnectionByID(context.Background(), "conn-001")
	assert.NoError(t, err)
	assert.NotNil(t, conn)
	assert.Equal(t, "conn-001", conn.ID)
	assert.Equal(t, domain.AcquirerSumUp, conn.AcquirerType)
	assert.Equal(t, "encrypted_base64_payload", conn.CredentialsEncrypted)
	assert.Len(t, conn.AgreedRates, 1)
	assert.Equal(t, domain.ReversalRule{Cancellation: domain.FeeReturnNever, Chargeback: domain.FeeReturnAlways}, conn.ReversalRule)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestSaveSaleWithInstallments(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	gross := decimal.NewFromFloat(150.00)
	fee := decimal.NewFromFloat(4.50)
	net := decimal.NewFromFloat(145.50)

	sale := &domain.Sale{
		ID:                   "sale-001",
		ConnectionID:         "conn-001",
		ReceivablesAccountID: "acc-001",
		Acquirer:             domain.AcquirerSumUp,
		NSU:                  "NSU-987654",
		TID:                  "TID-1234",
		SaleDate:             time.Now().UTC(),
		GrossAmount:          gross,
		TotalMDRFee:          fee,
		TotalNetAmount:       net,
		InstallmentsCount:    1,
		PaymentMethod:        "CREDIT_CARD",
		Customer:             &domain.Customer{Name: "Rita Alves", Document: "52998224725"},
		PayerName:            "RITA A SILVA",
		Installments: []domain.Installment{
			{
				ID:                     "inst-001",
				InstallmentNumber:      1,
				GrossAmount:            gross,
				MDRFee:                 fee,
				NetAmount:              net,
				ExpectedSettlementDate: time.Now().AddDate(0, 1, 0).UTC(),
				Status:                 domain.InstallmentStatusPendingSettlement,
			},
		},
	}

	mock.ExpectBegin()
	mock.ExpectQuery("INSERT INTO acquirer_sales").
		WithArgs(
			sale.ID, sale.ConnectionID, sale.ReceivablesAccountID, sale.Acquirer,
			sale.NSU, sale.TID, sale.AuthorizationCode, sale.SaleDate,
			sale.GrossAmount, sale.TotalMDRFee, sale.TotalNetAmount,
			sale.InstallmentsCount, sale.PaymentMethod, sale.CardBrand, sqlmock.AnyArg(), false,
			"Rita Alves", "52998224725", "", "", "RITA A SILVA",
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("sale-001"))

	mock.ExpectQuery("INSERT INTO receivables_installments").
		WithArgs(
			sale.Installments[0].ID, "sale-001", sale.ConnectionID, sale.ReceivablesAccountID,
			sale.Acquirer, sale.NSU, 1,
			gross, fee, net,
			sale.Installments[0].ExpectedSettlementDate, domain.InstallmentStatusPendingSettlement,
			nil, sqlmock.AnyArg(), sqlmock.AnyArg(),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "midaz_funding_tx_id", "midaz_receivable_tx_id"}).
			AddRow("inst-001", "PENDING_SETTLEMENT", nil, nil))

	mock.ExpectCommit()

	err = repo.SaveSaleWithInstallments(context.Background(), sale)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestMarkInstallmentReconciled(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	settlementDate := time.Now().UTC()
	mock.ExpectExec("UPDATE receivables_installments SET status = 'RECONCILED'").
		WithArgs("inst-001", "midaz-settle-tx-001", "reconciliation-001", settlementDate).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.MarkInstallmentReconciled(context.Background(), "inst-001", "midaz-settle-tx-001", "reconciliation-001", settlementDate)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGetReceivablesCalendar(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)

	now := time.Now().UTC()
	expectedDate := now.AddDate(0, 1, 0)
	status := domain.InstallmentStatusPendingSettlement

	rows := sqlmock.NewRows([]string{
		"id", "sale_id", "connection_id", "receivables_account_id",
		"acquirer", "nsu", "installment_number",
		"gross_amount", "mdr_fee", "net_amount",
		"expected_settlement_date", "actual_settlement_date", "status",
		"midaz_receivable_tx_id", "midaz_settlement_tx_id",
		"reconciliation_id", "reversal_reason", "reversed_at", "acquirer_debit_amount", "lost_fee", "debit_reconciliation_id", "debited_at",
		"created_at", "updated_at",
		"sale_date", "payment_method", "card_brand", "installments_count", "fee_estimated",
	}).AddRow(
		"inst-001", "sale-001", "conn-001", "acc-001",
		"SUMUP", "NSU-987654", 1,
		decimal.NewFromFloat(100.00), decimal.NewFromFloat(3.00), decimal.NewFromFloat(97.00),
		expectedDate, nil, status,
		nil, nil, nil, nil, nil, decimal.NewFromFloat(97.00), decimal.Zero, nil, nil,
		now, now,
		now, "CREDIT_CARD", "VISA", 3, true,
	)

	mock.ExpectQuery("SELECT (.+) FROM receivables_installments WHERE receivables_account_id = \\$1").
		WithArgs("acc-001", 100, 0).
		WillReturnRows(rows)

	filter := domain.CalendarFilter{
		ReceivablesAccountID: "acc-001",
	}

	installments, err := repo.GetReceivablesCalendar(context.Background(), filter)
	assert.NoError(t, err)
	assert.Len(t, installments, 1)
	assert.Equal(t, "inst-001", installments[0].ID)
	assert.Equal(t, "SUMUP", string(installments[0].Acquirer))
	assert.Equal(t, "97", installments[0].NetAmount.String())
	require.NotNil(t, installments[0].AcquirerDebitAmount)
	assert.Equal(t, "97", installments[0].AcquirerDebitAmount.String())
	require.NotNil(t, installments[0].SaleDate)
	assert.True(t, installments[0].FeeEstimated)
	assert.Equal(t, "CREDIT_CARD VISA 3", fmt.Sprintf("%s %s %d", installments[0].PaymentMethod, installments[0].CardBrand, installments[0].InstallmentsCount))
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestSaveSaleWithInstallments_ReprocessedSaleReturnsPersistedState: when the same sale arrives
// again, the upsert must hand back the existing installment (its ID and the Midaz transactions
// already posted), not the freshly generated values, so the ingest can skip what was booked.
func TestSaveSaleWithInstallments_ReprocessedSaleReturnsPersistedState(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)
	amount := decimal.NewFromFloat(100.00)
	sale := &domain.Sale{
		ConnectionID:      "conn-001",
		Acquirer:          domain.AcquirerSumUp,
		NSU:               "NSU-1",
		GrossAmount:       amount,
		InstallmentsCount: 1,
		Installments: []domain.Installment{
			{InstallmentNumber: 1, GrossAmount: amount, ExpectedSettlementDate: time.Now().UTC()},
		},
	}

	mock.ExpectBegin()
	mock.ExpectQuery("INSERT INTO acquirer_sales").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("existing-sale"))
	mock.ExpectQuery("INSERT INTO receivables_installments").
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "midaz_funding_tx_id", "midaz_receivable_tx_id"}).
			AddRow("existing-inst", "RECONCILED", "fund-tx-uuid", "rec-tx-uuid"))
	mock.ExpectCommit()

	require.NoError(t, repo.SaveSaleWithInstallments(context.Background(), sale))
	require.NoError(t, mock.ExpectationsWereMet())

	inst := sale.Installments[0]
	assert.Equal(t, "existing-sale", sale.ID)
	assert.Equal(t, "existing-inst", inst.ID)
	assert.Equal(t, domain.InstallmentStatusReconciled, inst.Status)
	require.NotNil(t, inst.MidazFundingTxID)
	assert.Equal(t, "fund-tx-uuid", *inst.MidazFundingTxID)
	require.NotNil(t, inst.MidazReceivableTxID)
	assert.Equal(t, "rec-tx-uuid", *inst.MidazReceivableTxID)
}

func TestUpdateInstallmentFundingTxID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewRepository(db)
	mock.ExpectExec("UPDATE receivables_installments").
		WithArgs("inst-1", "fund-tx").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateInstallmentFundingTxID(context.Background(), "inst-1", "fund-tx"))

	mock.ExpectExec("UPDATE receivables_installments").
		WithArgs("missing", "fund-tx").
		WillReturnResult(sqlmock.NewResult(0, 0))
	assert.ErrorIs(t, repo.UpdateInstallmentFundingTxID(context.Background(), "missing", "fund-tx"), ErrInstallmentNotFound)
}

const companyA = "aaaaaaaa-0000-4000-8000-000000000001"

func TestListReceivablesAccounts_FiltersByCompany(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery("FROM receivables_accounts WHERE company_id = \\$1").WithArgs(companyA).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("FROM receivables_accounts ORDER BY").WithArgs().
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	repo := NewRepository(db)
	_, err = repo.ListReceivablesAccounts(context.Background(), companyA)
	require.NoError(t, err)
	_, err = repo.ListReceivablesAccounts(context.Background(), "")
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetReceivablesCalendar_FiltersByCompany(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectQuery("receivables_account_id = \\$1 AND receivables_account_id IN \\(SELECT id FROM receivables_accounts WHERE company_id = \\$2\\)").
		WithArgs("acc-001", companyA, 100, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	_, err = NewRepository(db).GetReceivablesCalendar(context.Background(), domain.CalendarFilter{ReceivablesAccountID: "acc-001", CompanyID: companyA})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFindInstallmentByReceivableCode_RefusesAmbiguousCode(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{
		"id", "sale_id", "connection_id", "receivables_account_id", "acquirer", "nsu", "installment_number",
		"gross_amount", "mdr_fee", "net_amount", "expected_settlement_date", "actual_settlement_date", "status",
		"midaz_receivable_tx_id", "midaz_settlement_tx_id", "reconciliation_id", "acquirer_debit_amount", "debit_reconciliation_id", "created_at", "updated_at",
	})
	for _, conn := range []string{"conn-a", "conn-b"} {
		rows.AddRow("i-"+conn, "s-"+conn, conn, "acc-"+conn, "SUMUP", "1", 1, "100", "3", "97", now, nil, "PENDING_SETTLEMENT", nil, nil, nil, nil, nil, now, now)
	}
	mock.ExpectQuery("FROM receivables_installments").WithArgs("SUMUP", "1", 1, "").WillReturnRows(rows)

	_, err = NewRepository(db).FindInstallmentByReceivableCode(context.Background(), "", domain.AcquirerSumUp, "1", 1)
	assert.ErrorIs(t, err, domain.ErrInstallmentAmbiguous)
}

func TestListConnectionOverviews_Fees(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	now := time.Now()
	fees := `[{"cardBrand": "VISA", "paymentMethod": "CREDIT_CARD", "installmentsCount": 3, "count": 2, "grossAmount": 150.0000, "feeAmount": 4.5000}]`
	mock.ExpectQuery("FROM acquirer_connections").WithArgs(nil, domain.SalesFeeWindowDays).WillReturnRows(
		sqlmock.NewRows([]string{
			"id", "receivables_account_id", "acquirer_type", "display_name", "status", "auto_sync_enabled", "sync_interval_minutes",
			"last_sync_at", "last_sync_status", "last_sync_error", "created_at", "updated_at", "amount", "overdue", "day", "next_amount",
			"count", "gross", "fee", "fees", "agreed_rates", "reversal_rule",
		}).
			AddRow("c1", "a1", "SUMUP", "SumUp", "ACTIVE", true, 60, nil, "", nil, now, now, "0", "0", nil, nil, 2, "150", "4.5", []byte(fees), []byte(`[{"cardBrand":"visa","paymentMethod":"CREDIT_CARD","installmentsFrom":2,"installmentsTo":6,"rate":"4.59"}]`), []byte(`{"cancellation":"NEVER","chargeback":"ALWAYS"}`)).
			AddRow("c2", "a1", "PAGBANK", "PagBank", "ACTIVE", true, 60, nil, "", nil, now, now, "0", "0", nil, nil, 0, "0", "0", []byte("[]"), []byte("[]"), []byte(`{"cancellation":"NEVER","chargeback":"ALWAYS"}`)))

	items, err := NewRepository(db).ListConnectionOverviews(context.Background(), "")
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Len(t, items[0].Fees, 1)
	fee := items[0].Fees[0]
	assert.Equal(t, "VISA", fee.CardBrand)
	assert.Equal(t, 3, fee.InstallmentsCount)
	assert.True(t, fee.GrossAmount.Equal(decimal.NewFromInt(150)))
	assert.True(t, fee.FeeAmount.Equal(decimal.RequireFromString("4.5")))
	require.Len(t, items[0].AgreedRates, 1)
	assert.Equal(t, "4.59", items[0].AgreedRates[0].Rate.String())
	assert.NotNil(t, items[1].AgreedRates)
	assert.NotNil(t, items[1].Fees, "no sales is an empty list, not null")
	assert.Empty(t, items[1].Fees)
}
