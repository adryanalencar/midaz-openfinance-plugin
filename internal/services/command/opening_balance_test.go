package command

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The opening balance is what the account had before the imported lines: current - credits + debits.
func TestOpeningBalance(t *testing.T) {
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, -n).Format(time.RFC3339) }
	lines := `{"results": [
		{"id": "1", "type": "CREDIT", "amount": 147, "date": "` + day(1) + `"},
		{"id": "2", "type": "CREDIT", "amount": 1850, "date": "` + day(2) + `"},
		{"id": "3", "type": "DEBIT", "amount": -420.9, "date": "` + day(3) + `"},
		{"id": "4", "type": "CREDIT", "amount": 9999, "date": "` + day(200) + `"},
		{"id": "5", "type": "DEBIT", "amount": -77, "date": "` + day(1) + `", "status": "PENDING"}
	]}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey": "k"}`))
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(lines))
	}))
	defer srv.Close()
	client, err := pluggy.NewPluggyClient(&bootstrap.Config{PluggyBaseURL: srv.URL, PluggyClientID: "c", PluggyClientSecret: "s"})
	require.NoError(t, err)
	uc := NewCreatePluggyConnectionUseCase(client, nil, nil, nil)

	balance := decimal.RequireFromString("18432.55")
	account := &domain.BankAccount{ID: "acc", Type: "BANK", Balance: &balance}
	updated := &pluggy.PluggyItem{ID: "item", Status: pluggy.ItemStatusUpdated}

	at, opening, err := uc.openingBalance(context.Background(), updated, account)
	require.NoError(t, err)
	assert.Equal(t, "16856.45", opening.String())
	assert.Equal(t, time.Now().UTC().AddDate(0, -ImportMonths, 0).Format("2006-01-02T00:00:00Z"), at.Format(time.RFC3339))

	_, _, err = uc.openingBalance(context.Background(), &pluggy.PluggyItem{Status: pluggy.ItemStatusUpdating}, account)
	assert.ErrorIs(t, err, ErrConflict, "the lines may be incomplete while the bank is syncing")

	_, opening, err = uc.openingBalance(context.Background(), updated, &domain.BankAccount{ID: "acc", Type: "BANK"})
	require.NoError(t, err)
	assert.Nil(t, opening, "balance not informed")

	status = http.StatusInternalServerError
	_, _, err = uc.openingBalance(context.Background(), updated, account)
	assert.Error(t, err)
}

func openingConn(balance string) domain.BankConnection {
	conn := reconConn()
	at := time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)
	amount := decimal.RequireFromString(balance)
	conn.OpeningAt, conn.OpeningBalance = &at, &amount
	return conn
}

func TestIngest_PostsOpeningBalanceFirstAndOnce(t *testing.T) {
	conn := openingConn("500")
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	ctx := context.Background()

	for range 2 { // a second ingestor, as in the next cycle, finds it recorded
		ing := NewTransactionIngestor(store, ledger)
		require.NoError(t, ing.PostOpeningBalance(ctx, &conn))
		_, err := ing.Ingest(ctx, &conn, bankTx("TX-DEBIT", domain.CreditDebitDebit))
		require.NoError(t, err)
	}

	require.Len(t, ledger.calls, 2)
	assert.Equal(t, "opening-conn-rec", ledger.calls[0].txID)
	assert.Equal(t, "TX-DEBIT", ledger.calls[1].txID)
	assert.Equal(t, domain.TxStatusPostedDirect, store.Txs["opening-conn-rec"].Status, "never held for reconciliation")
}

func TestIngest_NothingIsPostedBeforeTheOpeningBalance(t *testing.T) {
	conn := openingConn("500")
	store := testutil.NewMemStore(conn)
	ing := NewTransactionIngestor(store, &fakeLedger{err: errors.New("midaz down")})

	_, err := ing.Ingest(context.Background(), &conn, bankTx("TX", domain.CreditDebitCredit))
	assert.Error(t, err)
	assert.Empty(t, store.Txs)
}

func TestIngest_SkipsLinesTheOpeningBalanceIncludes(t *testing.T) {
	conn := openingConn("500")
	store := testutil.NewMemStore(conn)
	old := bankTx("TX-OLD", domain.CreditDebitDebit)
	old.BookingDateTime = conn.OpeningAt.Add(-time.Hour)

	out, err := NewTransactionIngestor(store, &fakeLedger{}).Ingest(context.Background(), &conn, old)
	require.NoError(t, err)
	assert.Equal(t, IngestSkippedBeforeOpening, out)
	assert.Empty(t, store.Txs)
}

func TestPostOpeningBalance_IgnoresZeroAndNegative(t *testing.T) {
	for _, balance := range []string{"0", "-120.50"} {
		conn := openingConn(balance)
		ledger := &fakeLedger{}
		require.NoError(t, NewTransactionIngestor(testutil.NewMemStore(conn), ledger).PostOpeningBalance(context.Background(), &conn))
		assert.Empty(t, ledger.calls)
	}
}
