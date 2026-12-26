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
	txID, target string
}

type fakeLedger struct {
	calls []postedCall
	err   error
}

func (f *fakeLedger) PostDoubleEntryTransaction(_ context.Context, tx domain.BankTransaction, target string) error {
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, postedCall{tx.ID, target})
	return nil
}

func reconConn() domain.BankConnection {
	return domain.BankConnection{
		ID: "conn-rec", BankAccountID: "acc-rec", MidazAccountAlias: "@loja_checking",
		ReconciliationEnabled: true, Status: "ACTIVE",
	}
}

func bankTx(id string, cd domain.CreditDebitType) domain.BankTransaction {
	return domain.BankTransaction{
		ID: id, Amount: decimal.RequireFromString("97.00"), CreditDebitType: cd,
		Description: "Deposito adquirente", BookingDateTime: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
	}
}

func TestIngest_DepositAwaitingReconciliationIsAlreadyInMidaz(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	ing := NewTransactionIngestor(store, ledger)

	out, err := ing.Ingest(context.Background(), &conn, bankTx("TX-CREDIT", domain.CreditDebitCredit))
	require.NoError(t, err)
	assert.Equal(t, IngestAwaiting, out)
	assert.Equal(t, []postedCall{{"TX-CREDIT", "@loja_checking"}}, ledger.calls)

	line := store.Txs["TX-CREDIT"]
	require.NotNil(t, line)
	assert.Equal(t, domain.TxStatusAwaitingReconciliation, line.Status)
	assert.Equal(t, "OFP-TX-CREDIT", line.MidazTransactionCode)
	assert.Nil(t, line.ResolvedAt)

	// A later sync does not post it again, however long it waits.
	out, err = ing.Ingest(context.Background(), &conn, bankTx("TX-CREDIT", domain.CreditDebitCredit))
	require.NoError(t, err)
	assert.Equal(t, IngestSkippedDuplicate, out)
	assert.Len(t, ledger.calls, 1)
}

func TestIngest_DepositMidazRefusedIsAskedForAgain(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	_, err := NewTransactionIngestor(store, &fakeLedger{err: errors.New("midaz down")}).Ingest(context.Background(), &conn, bankTx("TX-CREDIT", domain.CreditDebitCredit))
	require.Error(t, err)
	assert.Empty(t, store.Txs)
}

// Up to a version of the plugin a deposit was only posted once reconciled.
func TestPostUnposted_BringsOldDepositsToMidaz(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(reconConn())
	for _, id := range []string{"OLD", "BROKEN"} {
		tx := bankTx(id, domain.CreditDebitCredit)
		line := &domain.ProcessedTransaction{ConnectionID: "conn-rec", BankTransactionID: id, Status: domain.TxStatusAwaitingReconciliation, Transaction: &tx}
		if id == "BROKEN" {
			line.Transaction = nil
		}
		require.NoError(t, store.RecordProcessedTransaction(ctx, line))
	}
	ledger := &fakeLedger{}
	uc := NewResolveHeldTransactionUseCase(store)
	_, err := uc.Release(ctx, "OLD")
	require.ErrorIs(t, err, ErrHeldTxNotPosted, "nothing is decided about money that is not in Midaz")

	require.ErrorContains(t, NewTransactionIngestor(store, ledger).PostUnposted(ctx), "BROKEN")
	require.Error(t, NewTransactionIngestor(store, ledger).PostUnposted(ctx))
	assert.Equal(t, []postedCall{{"OLD", "@loja_checking"}}, ledger.calls, "posted once, and the broken one does not stop it")
	_, err = uc.Release(ctx, "OLD")
	require.NoError(t, err)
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
	assert.Equal(t, "OFP-TX-PLAIN", store.Txs["TX-PLAIN"].MidazTransactionCode)
}

func awaitingOne(t *testing.T) (*testutil.MemStore, *ResolveHeldTransactionUseCase) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	_, err := NewTransactionIngestor(store, &fakeLedger{}).Ingest(context.Background(), &conn, bankTx("TX-H", domain.CreditDebitCredit))
	require.NoError(t, err)
	return store, NewResolveHeldTransactionUseCase(store)
}

func TestRelease_RecordsTheDecisionOnce(t *testing.T) {
	store, uc := awaitingOne(t)

	tx, err := uc.Release(context.Background(), "TX-H")
	require.NoError(t, err)
	assert.Equal(t, domain.TxStatusPostedAfterReconciliation, tx.Status)
	assert.Equal(t, "OFP-TX-H", tx.MidazTransactionCode)
	assert.NotNil(t, store.Txs["TX-H"].ResolvedAt)

	_, err = uc.Release(context.Background(), "TX-H")
	assert.ErrorIs(t, err, ErrHeldTxNotAwaiting)
	_, err = uc.Release(context.Background(), "UNKNOWN")
	assert.ErrorIs(t, err, ErrHeldTxNotFound)
}

func TestMarkSettled_KeepsThePostingOfTheDeposit(t *testing.T) {
	store, uc := awaitingOne(t)
	settle := func(code string) error {
		_, err := uc.MarkSettled(context.Background(), MarkSettledInput{BankTransactionID: "TX-H", MidazTransactionCode: code})
		return err
	}
	require.NoError(t, settle("MIDAZ-SETTLE-1"))
	line := store.Txs["TX-H"]
	assert.Equal(t, domain.TxStatusSettledViaReceivables, line.Status)
	assert.Equal(t, "OFP-TX-H", line.MidazTransactionCode)
	assert.Equal(t, "MIDAZ-SETTLE-1", line.SettlementCode)

	require.NoError(t, settle("MIDAZ-SETTLE-1"), "repeating is safe")
	assert.ErrorIs(t, settle("MIDAZ-SETTLE-2"), ErrHeldTxConflict)
	_, err := uc.Release(context.Background(), "TX-H")
	assert.ErrorIs(t, err, ErrHeldTxNotAwaiting)
}

func TestMarkSettled_ConflictWhenAlreadyPostedDirect(t *testing.T) {
	conn := reconConn()
	conn.ReconciliationEnabled = false
	store := testutil.NewMemStore(conn)
	ledger := &fakeLedger{}
	_, _ = NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, bankTx("TX-D", domain.CreditDebitCredit))

	_, err := NewResolveHeldTransactionUseCase(store).MarkSettled(context.Background(), MarkSettledInput{BankTransactionID: "TX-D", MidazTransactionCode: "X"})
	assert.ErrorIs(t, err, ErrHeldTxConflict)
}

func TestSyncTransactions_CreditsOfStoredReconciliationConnectionAwait(t *testing.T) {
	conn := reconConn()
	store := testutil.NewMemStore(conn)
	provider := &mockProvider{txs: []domain.BankTransaction{
		bankTx("TX-IN", domain.CreditDebitCredit),
		bankTx("TX-OUT", domain.CreditDebitDebit),
	}}

	uc := NewSyncTransactionsUseCase(provider, nil, store)
	ledger := &fakeLedger{}
	uc.ledger = ledger

	res, err := uc.Execute(context.Background(), SyncTransactionsInput{BankAccountID: "acc-rec"})
	require.NoError(t, err)
	assert.Equal(t, 1, res.RecordsHeld)
	assert.Equal(t, 1, res.RecordsPosted)
	assert.Len(t, ledger.calls, 2, "both are in Midaz")
}
