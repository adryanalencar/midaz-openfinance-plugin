package command

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bankFake is a bank account that gets a new ID, and new IDs for its lines, in every Pluggy item.
type bankFake struct {
	status  string
	lines   []pluggy.RawPluggyTransaction
	deleted []string
}

func (b *bankFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/items/")
	switch {
	case r.URL.Path == "/auth":
		_, _ = w.Write([]byte(`{"apiKey": "k"}`))
	case r.Method == http.MethodDelete:
		b.deleted = append(b.deleted, id)
	case id != r.URL.Path:
		_, _ = w.Write([]byte(`{"id": "` + id + `", "status": "` + b.status + `", "connector": {"name": "Sicredi"}}`))
	case r.URL.Path == "/accounts":
		item := r.URL.Query().Get("itemId")
		_, _ = w.Write([]byte(`{"results": [
			{"id": "` + item + `-checking", "number": "12345-6", "agency": "0101", "type": "BANK", "balance": 100},
			{"id": "` + item + `-savings", "number": "99887-1", "agency": "0101", "type": "BANK", "balance": 100}
		]}`))
	case r.URL.Path == "/v2/transactions":
		page := pluggy.CursorPageResponse{Results: []pluggy.RawPluggyTransaction{}}
		wanted := r.URL.Query().Get("ids")
		for _, line := range b.lines {
			line.ID = r.URL.Query().Get("accountId") + "-" + line.ID
			if wanted == "" || strings.Contains(","+wanted+",", ","+line.ID+",") {
				page.Results = append(page.Results, line)
			}
		}
		_ = json.NewEncoder(w).Encode(page)
	}
}

type bankWorld struct {
	*bankFake
	store *testutil.MemStore
	uc    *CreatePluggyConnectionUseCase
	cfg   *bootstrap.Config
	pc    *pluggy.PluggyClient
}

func newBankWorld(t *testing.T) *bankWorld {
	t.Helper()
	bank := &bankFake{status: "UPDATED"}
	srv := httptest.NewServer(bank)
	t.Cleanup(srv.Close)
	cfg := &bootstrap.Config{PluggyBaseURL: srv.URL, PluggyClientID: "c", PluggyClientSecret: "s"}
	pc, err := pluggy.NewPluggyClient(cfg)
	require.NoError(t, err)
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	store := testutil.NewMemStore()
	return &bankWorld{bankFake: bank, store: store, uc: NewCreatePluggyConnectionUseCase(pc, mz, store, cfg), cfg: cfg, pc: pc}
}

func (w *bankWorld) connect(item, account string) (*domain.BankConnection, error) {
	result, err := w.uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID: item, AccountID: item + "-" + account, MotherAccountID: testMotherID,
	})
	if err != nil {
		return nil, err
	}
	return result.Connection, nil
}

// sync ingests what the bank sends now and returns the IDs posted.
func (w *bankWorld) sync(t *testing.T, conn *domain.BankConnection) []string {
	t.Helper()
	ledger := &fakeLedger{}
	ingestor := NewTransactionIngestor(w.store, ledger)
	page, err := w.pc.FetchTransactions(context.Background(), conn.BankAccountID, time.Time{}, time.Time{}, 1, 0)
	require.NoError(t, err)
	for _, tx := range page.Transactions {
		_, err := ingestor.Ingest(context.Background(), conn, tx)
		require.NoError(t, err)
	}
	ids := []string{}
	for _, call := range ledger.calls {
		ids = append(ids, call.txID)
	}
	return ids
}

func line(id string, amount float64, daysAgo int) pluggy.RawPluggyTransaction {
	kind := "CREDIT"
	if amount < 0 {
		kind = "DEBIT"
	}
	return pluggy.RawPluggyTransaction{ID: id, Amount: amount, Type: kind, Date: time.Now().UTC().AddDate(0, 0, -daysAgo).Format(time.RFC3339)}
}

func TestReconnectBank_ResumesWithoutRepeatingLines(t *testing.T) {
	w := newBankWorld(t)
	w.lines = []pluggy.RawPluggyTransaction{line("a", 50, 5), line("b", 50, 5), line("c", -20, 4)}
	first, err := w.connect("one", "checking")
	require.NoError(t, err)
	assert.Equal(t, []string{"opening-" + first.ID, "one-checking-a", "one-checking-b", "one-checking-c"}, w.sync(t, first))

	require.NoError(t, w.uc.Disconnect(context.Background(), first))
	assert.Equal(t, []string{"one"}, w.deleted)
	// The bank's own events, late or not, do not change what the merchant decided.
	for _, status := range []string{domain.ConnectionDisconnected, "ACTIVE"} {
		require.NoError(t, w.store.UpdateConnectionStatus(context.Background(), "one", status))
		assert.Equal(t, domain.ConnectionClosed, w.store.Connections[first.ID].Status)
	}

	// While it was disconnected: a third equal line on the same day, and a payment.
	w.lines = append(w.lines, line("d", 50, 5), line("e", -7, 1))
	w.status = "UPDATING"
	_, err = w.connect("two", "checking")
	require.ErrorIs(t, err, ErrConflict, "the lines may be incomplete while the bank is syncing")

	w.status = "UPDATED"
	again, err := w.connect("two", "checking")
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)
	assert.Equal(t, first.MidazAccountAlias, again.MidazAccountAlias)
	assert.Equal(t, "ACTIVE", w.store.Connections[first.ID].Status)
	assert.Equal(t, []string{"two-checking-d", "two-checking-e"}, w.sync(t, again))

	// And once more: the lines of both periods are recognised.
	require.NoError(t, w.uc.Disconnect(context.Background(), again))
	third, err := w.connect("three", "checking")
	require.NoError(t, err)
	assert.Empty(t, w.sync(t, third))
}

func TestReconnectBank_WithoutOpeningStartsAtTheFirstLine(t *testing.T) {
	w := newBankWorld(t)
	w.lines = []pluggy.RawPluggyTransaction{line("a", 50, 5)}
	conn, err := w.connect("one", "checking")
	require.NoError(t, err)
	stored := w.store.Connections[conn.ID] // created before the opening balance existed
	stored.OpeningAt, stored.OpeningBalance = nil, nil
	w.store.Connections[conn.ID] = stored
	w.sync(t, &stored)

	require.NoError(t, w.uc.Disconnect(context.Background(), &stored))
	w.lines = append(w.lines, line("old", 900, 150))
	again, err := w.connect("two", "checking")
	require.NoError(t, err)
	assert.Empty(t, w.sync(t, again))
}

func TestDisconnectBank_KeepsTheLoginOfAnotherAccount(t *testing.T) {
	w := newBankWorld(t)
	checking, err := w.connect("one", "checking")
	require.NoError(t, err)
	savings, err := w.connect("one", "savings")
	require.NoError(t, err)

	require.NoError(t, w.uc.Disconnect(context.Background(), checking))
	assert.Empty(t, w.deleted)
	assert.Equal(t, "ACTIVE", w.store.Connections[savings.ID].Status)

	// The same login still knows the account under the same IDs.
	w.lines = []pluggy.RawPluggyTransaction{line("a", 50, 1)}
	_, err = w.connect("one", "checking")
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", w.store.Connections[checking.ID].Status)
	assert.Empty(t, w.store.Repeated)

	require.NoError(t, w.uc.Disconnect(context.Background(), savings))
	checking = ptr(w.store.Connections[checking.ID])
	require.NoError(t, w.uc.Disconnect(context.Background(), checking))
	assert.Equal(t, []string{"one"}, w.deleted)
}

func ptr[T any](v T) *T { return &v }

// Pluggy tells that a pending line was settled with transactions/updated, which carries only IDs.
func TestHandlePluggyWebhook_SettledLine(t *testing.T) {
	w := newBankWorld(t)
	posted := 0
	mz := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		posted++
		rw.WriteHeader(http.StatusCreated)
	}))
	defer mz.Close()
	w.cfg.MidazTransactionURL = mz.URL
	conn := domain.BankConnection{ID: "conn", BankAccountID: "acc", ConsentID: "one", MidazAccountAlias: "@loja", Status: "ACTIVE"}
	require.NoError(t, w.store.SaveConnection(context.Background(), &conn))
	resume := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, w.store.SaveCheckpoint(context.Background(), &domain.SyncCheckpoint{ConnectionID: "conn", LastBookingDate: resume}))

	blocked := line("a", 50, 1)
	blocked.Status = "PENDING"
	w.lines = []pluggy.RawPluggyTransaction{blocked, line("other", 9, 1)}
	hook := NewHandlePluggyWebhookUseCase(w.cfg, w.pc, w.store, midaz.NewMidazClient(w.cfg), nil)
	event := &pluggy.WebhookEvent{Event: "transactions/updated", ItemID: "one", AccountID: "acc", TransactionIDs: []string{"acc-a"}}

	require.NoError(t, hook.Execute(context.Background(), event))
	assert.Zero(t, posted)
	assert.Empty(t, w.store.Txs)

	w.lines[0].Status = "POSTED"
	require.NoError(t, hook.Execute(context.Background(), event))
	require.NoError(t, hook.Execute(context.Background(), event))
	assert.Equal(t, 1, posted)
	assert.True(t, w.store.Txs["acc-a"].Amount.Equal(decimal.NewFromInt(50)))
	assert.Equal(t, resume, w.store.Checkpoints["conn"].LastBookingDate)

	// A line of an account the merchant disconnected is ignored.
	require.NoError(t, w.store.UpdateConnectionStatus(context.Background(), "conn", domain.ConnectionClosed))
	event.TransactionIDs = []string{"acc-other"}
	require.NoError(t, hook.Execute(context.Background(), event))
	assert.Equal(t, 1, posted)
}
