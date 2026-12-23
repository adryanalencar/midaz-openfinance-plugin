package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSaveConnection tests inserting a new bank connection into postgres
func TestSaveConnection(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewPostgresRepository(db)

	openingAt, openingBalance := time.Now(), decimal.RequireFromString("18432.55")
	conn := &domain.BankConnection{
		OpeningAt: &openingAt, OpeningBalance: &openingBalance,
		ID:                "conn-uuid-001",
		Provider:          "openfinance",
		BankCompe:         "341",
		BankAccountID:     "itau-acc-123",
		MidazAccountAlias: "midaz_itau_acc",
		Status:            "ACTIVE",
		CompanyID:         "aaaaaaaa-0000-4000-8000-000000000001",
	}

	mock.ExpectExec("INSERT INTO bank_connections").
		WithArgs(
			conn.ID, conn.Provider, conn.BankCompe, conn.BankAccountID, conn.MidazAccountAlias,
			conn.MotherAccountID, conn.MotherAccountAlias, conn.ReconciliationEnabled,
			conn.ReconciliationReceivablesAccount,
			conn.ConsentID, conn.AccessToken, conn.RefreshToken, conn.TokenExpiresAt, conn.Status,
			sqlmock.AnyArg(), sqlmock.AnyArg(), conn.CompanyID, openingAt, "18432.55",
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.SaveConnection(context.Background(), conn)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestListActiveConnections tests listing active connections for the sync worker
func TestListActiveConnections(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewPostgresRepository(db)

	rows := sqlmock.NewRows([]string{
		"id", "provider", "bank_compe", "bank_account_id", "midaz_account_alias",
		"mother_account_id", "mother_account_alias", "reconciliation_enabled",
		"reconciliation_receivables_account",
		"consent_id", "access_token", "refresh_token", "token_expires_at", "status", "created_at", "updated_at", "company_id",
		"opening_at", "opening_balance",
	}).AddRow(
		"conn-1", "openfinance", "341", "acc-100", "midaz_acc_1",
		"", "", false, "",
		"consent-1", "token-1", "refresh-1", time.Now(), "ACTIVE", time.Now(), time.Now(), nil,
		time.Now(), "10.50",
	)

	mock.ExpectQuery("SELECT (.+) FROM bank_connections WHERE status = 'ACTIVE'").
		WillReturnRows(rows)

	conns, err := repo.ListActiveConnections(context.Background())
	assert.NoError(t, err)
	assert.Len(t, conns, 1)
	assert.Equal(t, "conn-1", conns[0].ID)
	assert.Equal(t, "341", conns[0].BankCompe)
	assert.Equal(t, "10.5", conns[0].OpeningBalance.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestIsTransactionProcessed tests checking transaction deduplication
func TestIsTransactionProcessed(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewPostgresRepository(db)

	// Case 1: Transaction exists
	mock.ExpectQuery("SELECT EXISTS").
		WithArgs("TX-EXISTS-1").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))

	exists, err := repo.IsTransactionProcessed(context.Background(), "TX-EXISTS-1")
	assert.NoError(t, err)
	assert.True(t, exists)

	// Case 2: Transaction does not exist
	mock.ExpectQuery("SELECT EXISTS").
		WithArgs("TX-NEW-2").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))

	exists, err = repo.IsTransactionProcessed(context.Background(), "TX-NEW-2")
	assert.NoError(t, err)
	assert.False(t, exists)

	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestRecordProcessedTransaction tests saving ingested transaction
func TestRecordProcessedTransaction(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	repo := NewPostgresRepository(db)

	amt, _ := decimal.NewFromString("100.50")
	tx := &domain.ProcessedTransaction{
		ConnectionID:         "conn-1",
		BankTransactionID:    "TX-100",
		MidazTransactionCode: "OFP-TX-100",
		Amount:               amt,
		CreditDebit:          "CREDITO",
	}

	mock.ExpectExec("INSERT INTO processed_transactions").
		WithArgs(sqlmock.AnyArg(), tx.ConnectionID, tx.BankTransactionID, sqlmock.AnyArg(), "100.5", tx.CreditDebit,
			domain.TxStatusPostedDirect, sqlmock.AnyArg(), sqlmock.AnyArg(), nil, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = repo.RecordProcessedTransaction(context.Background(), tx)
	assert.NoError(t, err)
	assert.NoError(t, mock.ExpectationsWereMet())
}

// TestUpdateConnectionStatusMatchesConsent: Pluggy item events only carry the item ID, stored as consent_id.
func TestUpdateConnectionStatusMatchesConsent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	mock.ExpectExec(`UPDATE bank_connections SET status = \$1, updated_at = \$2 WHERE .*consent_id = \$3\) AND status <> \$4`).
		WithArgs("ACTIVE", sqlmock.AnyArg(), "item-1", domain.ConnectionClosed).
		WillReturnResult(sqlmock.NewResult(0, 2))

	require.NoError(t, NewPostgresRepository(db).UpdateConnectionStatus(context.Background(), "item-1", "ACTIVE"))
	assert.NoError(t, mock.ExpectationsWereMet())
}
