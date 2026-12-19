package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type postedCall struct {
	txID, target, source string
}

type fakeLedger struct {
	calls []postedCall
	err   error
}

func (f *fakeLedger) PostDoubleEntryTransaction(_ context.Context, tx domain.BankTransaction, target string, src ...string) error {
	if f.err != nil {
		return f.err
	}
	s := ""
	if len(src) > 0 {
		s = src[0]
	}
	f.calls = append(f.calls, postedCall{tx.ID, target, s})
	return nil
}

func reconConn() domain.BankConnection {
	return domain.BankConnection{
		ID: "conn-rec", BankAccountID: "acc-rec", MidazAccountAlias: "@loja/checking",
		ClearingAccountAlias: "@external/BRL", ReconciliationEnabled: true, Status: "ACTIVE",
	}
}

func bankTx(id string, cd domain.CreditDebitType) domain.BankTransaction {
	return domain.BankTransaction{
		ID: id, Amount: decimal.RequireFromString("97.00"), CreditDebitType: cd,
		Description: "Deposito adquirente", BookingDateTime: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
	}
}

func TestIngest_ReconciliationEnabledCreditIsHeldWithoutPosting(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	ing := NewTransactionIngestor(store, ledger)

	out, err := ing.Ingest(context.Background(), &conn, bankTx("TX-CREDIT", domain.CreditDebitCredit))
	require.NoError(t, err)
	assert.Equal(t, IngestHeld, out)
	assert.Empty(t, ledger.calls, "a held deposit must not reach Midaz")

	held := store.Txs["TX-CREDIT"]
	require.NotNil(t, held)
	assert.Equal(t, domain.TxStatusAwaitingReconciliation, held.Status)
	assert.Empty(t, held.MidazTransactionCode)
	require.NotNil(t, held.Transaction)
	assert.Equal(t, "97", held.Transaction.Amount.String())

	// A later sync must not post it either (dedup), however long it waits.
	out, err = ing.Ingest(context.Background(), &conn, bankTx("TX-CREDIT", domain.CreditDebitCredit))
	require.NoError(t, err)
	assert.Equal(t, IngestSkippedDuplicate, out)
	assert.Empty(t, ledger.calls)
}

func TestIngest_DebitOnReconciliationConnectionIsPosted(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}

	out, err := NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, bankTx("TX-DEBIT", domain.CreditDebitDebit))
	require.NoError(t, err)
	assert.Equal(t, IngestPosted, out)
	require.Len(t, ledger.calls, 1)
	assert.Equal(t, domain.TxStatusPostedDirect, store.Txs["TX-DEBIT"].Status)
}

func TestIngest_ConnectionWithoutFlagPostsDirectly(t *testing.T) {
	conn := reconConn()
	conn.ReconciliationEnabled = false
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}

	out, err := NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, bankTx("TX-PLAIN", domain.CreditDebitCredit))
	require.NoError(t, err)
	assert.Equal(t, IngestPosted, out)
	require.Len(t, ledger.calls, 1)
	assert.Equal(t, "@external/BRL", ledger.calls[0].source)
	assert.Equal(t, "OFP-TX-PLAIN", store.Txs["TX-PLAIN"].MidazTransactionCode)
}

func holdOne(t *testing.T) (*testutil.MemStore, *fakeLedger, *ResolveHeldTransactionUseCase) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	_, err := NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, bankTx("TX-H", domain.CreditDebitCredit))
	require.NoError(t, err)
	return store, ledger, NewResolveHeldTransactionUseCase(store, ledger)
}

func TestPostHeld_UsesSourceChosenByReconciler(t *testing.T) {
	store, ledger, uc := holdOne(t)

	tx, err := uc.PostHeld(context.Background(), PostHeldInput{BankTransactionID: "TX-H", SourceAccountAlias: "@loja/receivables"})
	require.NoError(t, err)
	require.Len(t, ledger.calls, 1)
	assert.Equal(t, postedCall{"TX-H", "@loja/checking", "@loja/receivables"}, ledger.calls[0])
	assert.Equal(t, domain.TxStatusPostedAfterReconciliation, tx.Status)
	assert.Equal(t, "@loja/receivables", store.Txs["TX-H"].SourceAccountAlias)

	// Second call: already resolved, no second posting.
	_, err = uc.PostHeld(context.Background(), PostHeldInput{BankTransactionID: "TX-H"})
	assert.ErrorIs(t, err, ErrHeldTxNotAwaiting)
	assert.Len(t, ledger.calls, 1)
}

func TestPostHeld_DefaultsToClearingAccount(t *testing.T) {
	_, ledger, uc := holdOne(t)

	_, err := uc.PostHeld(context.Background(), PostHeldInput{BankTransactionID: "TX-H"})
	require.NoError(t, err)
	assert.Equal(t, "@external/BRL", ledger.calls[0].source)
}

func TestPostHeld_FailedPostKeepsLineAwaiting(t *testing.T) {
	store, ledger, uc := holdOne(t)
	ledger.err = errors.New("midaz down")

	_, err := uc.PostHeld(context.Background(), PostHeldInput{BankTransactionID: "TX-H"})
	require.Error(t, err)
	assert.Equal(t, domain.TxStatusAwaitingReconciliation, store.Txs["TX-H"].Status)
}

func TestMarkSettled_ResolvesHeldLineWithoutPosting(t *testing.T) {
	store, ledger, uc := holdOne(t)

	tx, err := uc.MarkSettled(context.Background(), MarkSettledInput{BankTransactionID: "TX-H", MidazTransactionCode: "MIDAZ-SETTLE-1"})
	require.NoError(t, err)
	assert.Empty(t, ledger.calls)
	assert.Equal(t, domain.TxStatusSettledViaReceivables, tx.Status)
	assert.Equal(t, "MIDAZ-SETTLE-1", store.Txs["TX-H"].MidazTransactionCode)

	// Idempotent for the same code
	_, err = uc.MarkSettled(context.Background(), MarkSettledInput{BankTransactionID: "TX-H", MidazTransactionCode: "MIDAZ-SETTLE-1"})
	require.NoError(t, err)

	// After settlement the line cannot be posted again
	_, err = uc.PostHeld(context.Background(), PostHeldInput{BankTransactionID: "TX-H"})
	assert.ErrorIs(t, err, ErrHeldTxNotAwaiting)
}

func TestMarkSettled_ConflictWhenAlreadyPostedDirect(t *testing.T) {
	conn := reconConn()
	conn.ReconciliationEnabled = false
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	_, _ = NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, bankTx("TX-D", domain.CreditDebitCredit))

	_, err := NewResolveHeldTransactionUseCase(store, ledger).MarkSettled(context.Background(), MarkSettledInput{BankTransactionID: "TX-D", MidazTransactionCode: "X"})
	assert.ErrorIs(t, err, ErrHeldTxConflict)
}

func TestSyncTransactions_HoldsCreditsOfStoredReconciliationConnection(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	provider := &mockProvider{txs: []domain.BankTransaction{
		bankTx("TX-IN", domain.CreditDebitCredit),
		bankTx("TX-OUT", domain.CreditDebitDebit),
	}}

	uc := NewSyncTransactionsUseCase(provider, nil).WithStorage(store)
	ledger := &fakeLedger{}
	uc.ledger = ledger

	res, err := uc.Execute(context.Background(), SyncTransactionsInput{BankAccountID: "acc-rec"})
	require.NoError(t, err)
	assert.Equal(t, 1, res.RecordsHeld)
	assert.Equal(t, 1, res.RecordsPosted)
	require.Len(t, ledger.calls, 1)
	assert.Equal(t, "TX-OUT", ledger.calls[0].txID)
}
