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

// fakeProvider describes connections like Pluggy does. Unknown consents fail.
type fakeProvider struct {
	domain.OpenFinanceProvider
	accounts map[string][]domain.BankAccount
	consents map[string]*domain.BankConsent
}

func (p *fakeProvider) GetName() string { return "pluggy" }

func (p *fakeProvider) ListAccounts(_ context.Context, id string) ([]domain.BankAccount, error) {
	if a, ok := p.accounts[id]; ok {
		return a, nil
	}
	return nil, errors.New("bank is down")
}

func (p *fakeProvider) GetConsent(_ context.Context, id string) (*domain.BankConsent, error) {
	if c, ok := p.consents[id]; ok {
		return c, nil
	}
	return nil, errors.New("bank is down")
}

// directProvider cannot describe a connection from its consent ID.
type directProvider struct{ domain.OpenFinanceProvider }

func TestListAccountsKeepsAccountsWhenProviderFails(t *testing.T) {
	balance := decimal.RequireFromString("1520.35")
	store := testutil.NewMemStore(
		domain.BankConnection{ID: "c1", Provider: "pluggy", BankCompe: "Itaú", BankAccountID: "a1", ConsentID: "item-1", Status: "ACTIVE"},
		domain.BankConnection{ID: "c2", Provider: "pluggy", BankCompe: "Sicredi", BankAccountID: "a2", ConsentID: "item-down", Status: "UPDATED"},
	)
	provider := &fakeProvider{accounts: map[string][]domain.BankAccount{
		"item-1": {{ID: "a1", Number: "123-4", Balance: &balance}, {ID: "other"}},
	}}

	got, err := NewOverviewUseCase(store, provider, nil).ListAccounts(context.Background(), "")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "a1", got[0].ID)
	assert.Equal(t, "123-4", got[0].Number)
	assert.True(t, balance.Equal(*got[0].Balance))
	assert.Equal(t, "Sicredi", got[1].InstitutionName)
	assert.Nil(t, got[1].Balance, "an unknown balance must not become zero")
	assert.Equal(t, "UPDATED", got[1].Status)
}

func TestListConsentsGroupsAccountsOfTheSameConsent(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	past, future := now.AddDate(0, 0, -1), now.AddDate(1, 0, 0)
	conn := func(id, account, consent, status string) domain.BankConnection {
		return domain.BankConnection{ID: id, Provider: "pluggy", BankAccountID: account, ConsentID: consent, Status: status}
	}
	store := testutil.NewMemStore(
		conn("c1", "a1", "valid", "UPDATED"), conn("c2", "a2", "valid", "UPDATED"),
		conn("c3", "a3", "expired", "ACTIVE"), conn("c4", "a4", "revoked", "ACTIVE"),
		conn("c5", "a5", "unknown", "LOGIN_ERROR"),
	)
	provider := &fakeProvider{consents: map[string]*domain.BankConsent{
		"valid":   {Permissions: []string{"ACCOUNTS_ALL"}, ExpiresAt: &future},
		"expired": {ExpiresAt: &past},
		"revoked": {ExpiresAt: &future, RevokedAt: &past},
	}}
	uc := NewOverviewUseCase(store, provider, nil)
	uc.now = func() time.Time { return now }

	got, err := uc.ListConsents(context.Background(), "")
	require.NoError(t, err)
	require.Len(t, got, 4)
	assert.Equal(t, []string{"a1", "a2"}, got[0].AccountIDs)
	assert.Equal(t, []string{"ACCOUNTS_ALL"}, got[0].Permissions)
	assert.Equal(t, &future, got[0].ExpiresAt)
	statuses := []string{got[0].Status, got[1].Status, got[2].Status, got[3].Status}
	assert.Equal(t, []string{"ACTIVE", "EXPIRED", "REVOKED", "LOGIN_ERROR"}, statuses)
	assert.Nil(t, got[3].ExpiresAt)
}

func TestOverviewWithProviderThatCannotDescribeConnections(t *testing.T) {
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", Provider: "openfinance", BankAccountID: "a1", ConsentID: "urn:x"})
	uc := NewOverviewUseCase(store, directProvider{}, nil)

	accounts, err := uc.ListAccounts(context.Background(), "")
	require.NoError(t, err)
	assert.Len(t, accounts, 1)
	consents, err := uc.ListConsents(context.Background(), "")
	require.NoError(t, err)
	assert.Len(t, consents, 1)
}

func TestListTransactionsMapsDirectionAndReconciliation(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", BankCompe: "Itaú"})
	add := func(day int, id, creditDebit, status, source string) {
		require.NoError(t, store.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{
			ConnectionID: "c1", BankTransactionID: id, CreditDebit: creditDebit, Status: status, SourceAccountAlias: source,
			Amount: decimal.NewFromInt(10), BookingDate: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC),
			Transaction: &domain.BankTransaction{Description: "line " + id, CounterpartyName: "Maria", PaymentType: "PIX"},
		}))
	}
	add(5, "held", "CREDITO", domain.TxStatusAwaitingReconciliation, "")
	add(4, "card", "CREDITO", domain.TxStatusPostedAfterReconciliation, "@loja_receivables")
	add(3, "pix", "CREDITO", domain.TxStatusPostedAfterReconciliation, domain.ExternalBRLAccountAlias)
	add(2, "debit", "DEBITO", domain.TxStatusPostedDirect, domain.ExternalBRLAccountAlias)

	got, totals, err := NewOverviewUseCase(store, nil, nil).ListTransactions(ctx, domain.StatementFilter{})
	require.NoError(t, err)
	assert.Equal(t, 4, totals.Count)
	type row struct {
		id, kind string
		card     bool
	}
	rows := []row{}
	for _, tx := range got {
		rows = append(rows, row{tx.ID, tx.Type, tx.ReconciliationFlag})
	}
	assert.Equal(t, []row{{"held", "CREDIT", true}, {"card", "CREDIT", true}, {"pix", "CREDIT", false}, {"debit", "DEBIT", false}}, rows)
	assert.Equal(t, "Itaú", got[0].Bank)
	assert.Equal(t, "line held", got[0].Description)
	assert.Equal(t, "Maria", got[0].CounterpartyName)
	assert.Equal(t, "PIX", got[0].PaymentType)
}

func TestListTransactionsFiltersAndTotals(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1", BankCompe: "Itaú"})
	add := func(day int, id, creditDebit, description string, amount int64) {
		require.NoError(t, store.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{
			ConnectionID: "c1", BankTransactionID: id, CreditDebit: creditDebit, Status: domain.TxStatusPostedDirect,
			Amount: decimal.NewFromInt(amount), BookingDate: time.Date(2026, 12, day, 3, 0, 0, 0, time.UTC),
			Transaction: &domain.BankTransaction{Description: description, CounterpartyName: "Loja " + id},
		}))
	}
	add(1, domain.OpeningBalancePrefix+"c1", "CREDITO", "Saldo inicial", 1000)
	add(2, "pix", "CREDITO", "PIX Maria", 70)
	add(3, "rent", "DEBITO", "Aluguel", 50)
	add(4, "pix2", "CREDITO", "PIX João", 30)
	uc := NewOverviewUseCase(store, nil, nil)
	day := func(d int) *time.Time { v := time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC); return &v }

	for name, tc := range map[string]struct {
		filter        domain.StatementFilter
		count         int
		credit, debit int64
	}{
		"opening balance is not income": {domain.StatementFilter{}, 4, 100, 50},
		"totals ignore the page":        {domain.StatementFilter{Limit: 1}, 4, 100, 50},
		"only debits":                   {domain.StatementFilter{Direction: domain.DirectionDebit}, 1, 0, 50},
		"search ignores case":           {domain.StatementFilter{Search: "pix"}, 2, 100, 0},
		"search finds the name":         {domain.StatementFilter{Search: "loja rent"}, 1, 0, 50},
		"both days are included":        {domain.StatementFilter{From: day(2), To: day(3)}, 2, 70, 50},
	} {
		_, totals, err := uc.ListTransactions(ctx, tc.filter)
		require.NoError(t, err, name)
		assert.Equal(t, tc.count, totals.Count, name)
		assert.True(t, totals.Credit.Equal(decimal.NewFromInt(tc.credit)), "%s: credit %s", name, totals.Credit)
		assert.True(t, totals.Debit.Equal(decimal.NewFromInt(tc.debit)), "%s: debit %s", name, totals.Debit)
	}
}
