package query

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

func december(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }

func bankLine(day int, id, direction, description string, amount int64) domain.LedgerLine {
	return domain.LedgerLine{BankTransactionID: id, MidazTransactionID: "midaz-" + id, Direction: direction, Description: description,
		CounterpartyName: "Loja " + id, PaymentType: "PIX", Amount: decimal.NewFromInt(amount), BookedAt: december(day).Add(3 * time.Hour)}
}

func statementOf(store *testutil.MemStore, ledger domain.LedgerStatement) *OverviewUseCase {
	uc := NewOverviewUseCase(store, ledger, nil, nil)
	uc.now = func() time.Time { return december(20) }
	return uc
}

func TestListTransactionsTellsWhereTheReconciliationStands(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", BankCompe: "Itaú", MidazAccountAlias: "@itau"})
	for id, status := range map[string]string{"waiting": domain.TxStatusAwaitingReconciliation, "sales": domain.TxStatusSettledViaReceivables,
		"pix": domain.TxStatusPostedAfterReconciliation, "debit": domain.TxStatusPostedDirect} {
		require.NoError(t, store.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{ConnectionID: "c1", BankTransactionID: id, Status: status}))
	}
	ledger := testutil.Statement{"@itau": {
		bankLine(2, "debit", "DEBIT", "a", 1), bankLine(5, "waiting", "CREDIT", "b", 1), bankLine(3, "pix", "CREDIT", "c", 1), bankLine(4, "sales", "CREDIT", "d", 1),
		bankLine(1, "typed-in-midaz", "CREDIT", "e", 1),
	}}

	got, totals, err := statementOf(store, ledger).ListTransactions(ctx, domain.StatementFilter{})
	require.NoError(t, err)
	assert.Equal(t, 5, totals.Count)
	type row struct {
		id, kind, status string
		card             bool
	}
	rows := []row{}
	for _, tx := range got {
		rows = append(rows, row{tx.ID, tx.Type, tx.Status, tx.ReconciliationFlag})
	}
	assert.Equal(t, []row{{"waiting", "CREDIT", "AWAITING_RECONCILIATION", true}, {"sales", "CREDIT", "SETTLED_VIA_RECEIVABLES", true},
		{"pix", "CREDIT", "POSTED_AFTER_RECONCILIATION", false}, {"debit", "DEBIT", "POSTED_DIRECT", false}, {"typed-in-midaz", "CREDIT", "", false}}, rows)
	assert.Equal(t, StatementView{ID: "waiting", ConnectionID: "c1", Bank: "Itaú", Description: "b", CounterpartyName: "Loja waiting", PaymentType: "PIX", Type: "CREDIT",
		Amount: decimal.NewFromInt(1), Day: "2026-12-05", BookingDate: december(5).Add(3 * time.Hour), MidazTransactionID: "midaz-waiting"}, got[0].StatementView)
}

func TestListTransactionsFiltersAndTotals(t *testing.T) {
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", MidazAccountAlias: "@itau", CompanyID: "A"},
		domain.BankConnection{ID: "c2", MidazAccountAlias: "@sicredi", CompanyID: "A"}, domain.BankConnection{ID: "c3", MidazAccountAlias: "@other", CompanyID: "B"})
	uc := statementOf(store, testutil.Statement{
		"@itau":    {bankLine(1, domain.OpeningBalancePrefix+"c1", "CREDIT", "Saldo inicial", 1000), bankLine(2, "pix", "CREDIT", "PIX Maria", 70), bankLine(3, "rent", "DEBIT", "Aluguel", 50)},
		"@sicredi": {bankLine(4, "pix2", "CREDIT", "PIX João", 30)},
		"@other":   {bankLine(4, "secret", "CREDIT", "PIX", 7)},
	})
	day := func(d int) *time.Time { v := december(d); return &v }
	past, future := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

	for name, tc := range map[string]struct {
		filter        domain.StatementFilter
		count         int
		credit, debit int64
	}{
		"opening balance is not income": {domain.StatementFilter{}, 4, 100, 50},
		"totals ignore the page":        {domain.StatementFilter{Limit: 1}, 4, 100, 50},
		"one account":                   {domain.StatementFilter{ConnectionID: "c2"}, 1, 30, 0},
		"account of another company":    {domain.StatementFilter{ConnectionID: "c3"}, 0, 0, 0},
		"only debits":                   {domain.StatementFilter{Direction: domain.DirectionDebit}, 1, 0, 50},
		"search ignores case":           {domain.StatementFilter{Search: "pix"}, 2, 100, 0},
		"search finds the name":         {domain.StatementFilter{Search: "loja rent"}, 1, 0, 50},
		"both days are included":        {domain.StatementFilter{From: day(2), To: day(3)}, 2, 70, 50},
		"any day":                       {domain.StatementFilter{From: &past, To: &future}, 4, 100, 50},
		"only the future":               {domain.StatementFilter{From: &future}, 0, 0, 0},
		"days the wrong way round":      {domain.StatementFilter{From: day(3), To: day(2)}, 0, 0, 0},
	} {
		tc.filter.CompanyID = "A"
		_, totals, err := uc.ListTransactions(context.Background(), tc.filter)
		require.NoError(t, err, name)
		assert.Equal(t, tc.count, totals.Count, name)
		assert.True(t, totals.Credit.Equal(decimal.NewFromInt(tc.credit)), "%s: credit %s", name, totals.Credit)
		assert.True(t, totals.Debit.Equal(decimal.NewFromInt(tc.debit)), "%s: debit %s", name, totals.Debit)
	}
	page, _, err := uc.ListTransactions(context.Background(), domain.StatementFilter{CompanyID: "A", Limit: 1, Offset: 1})
	require.NoError(t, err)
	assert.Equal(t, "rent", page[0].ID)
}

func TestLineIsFoundByTheIDOfTheBank(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", MidazAccountAlias: "@itau", CompanyID: "A"})
	for _, id := range []string{"pix", "gone"} {
		require.NoError(t, store.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{ConnectionID: "c1", BankTransactionID: id, BookingDate: december(2).Add(3 * time.Hour)}))
	}
	uc := statementOf(store, testutil.Statement{"@itau": {bankLine(2, "pix", "CREDIT", "PIX Maria", 70)}})

	line, err := uc.Line(ctx, "pix")
	require.NoError(t, err)
	assert.Equal(t, "A", line.CompanyID)
	assert.Equal(t, "midaz-pix", line.MidazTransactionID)
	for _, id := range []string{"gone", "unknown"} {
		_, err = uc.Line(ctx, id)
		assert.ErrorIs(t, err, ErrLineNotFound, id)
	}
}

type ledgerDown struct{}

func (ledgerDown) ListBankLines(context.Context, string, time.Time, time.Time) ([]domain.LedgerLine, error) {
	return nil, errors.New("down")
}

func TestStatementIsNeverIncomplete(t *testing.T) {
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1"})
	_, err := statementOf(store, ledgerDown{}).Statement(context.Background(), domain.StatementFilter{})
	assert.ErrorIs(t, err, ErrLedgerUnavailable)
}
