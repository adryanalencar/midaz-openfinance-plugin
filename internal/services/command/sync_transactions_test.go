package command

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

// mockProvider implements domain.OpenFinanceProvider for testing
type mockProvider struct {
	txs []domain.BankTransaction
}

func (m *mockProvider) GetName() string { return "mock" }
func (m *mockProvider) ListAccounts(ctx context.Context, connectionID string) ([]domain.BankAccount, error) {
	return []domain.BankAccount{}, nil
}
func (m *mockProvider) FetchTransactions(ctx context.Context, accountID string, fromDate, toDate time.Time, page, pageSize int) (*domain.TransactionPage, error) {
	if page > 1 {
		return &domain.TransactionPage{Transactions: []domain.BankTransaction{}, CurrentPage: page, TotalPages: 1}, nil
	}
	return &domain.TransactionPage{
		Transactions: m.txs,
		CurrentPage:  1,
		TotalPages:   1,
		TotalRecords: len(m.txs),
	}, nil
}
func (m *mockProvider) HealthCheck(ctx context.Context) error { return nil }

// TestSyncTransactionsExecuteSuccess tests the end-to-end sync execution from provider to Midaz
func TestSyncTransactionsExecuteSuccess(t *testing.T) {
	postedCodes := make([]string, 0)
	midazServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		w.WriteHeader(http.StatusCreated)
	}))
	defer midazServer.Close()

	cfg := &bootstrap.Config{
		MidazTransactionURL:       midazServer.URL,
		MidazOrganizationID:       "org-uuid",
		MidazLedgerID:             "ledger-uuid",
		MidazClearingAccountAlias: "@external/BRL:openfinance",
	}

	midazClient := midaz.NewMidazClient(cfg)

	tx1Amount, _ := decimal.NewFromString("100.00")
	tx2Amount, _ := decimal.NewFromString("50.00")

	provider := &mockProvider{
		txs: []domain.BankTransaction{
			{
				ID:              "TX-001",
				Amount:          tx1Amount,
				CreditDebitType: domain.CreditDebitCredit,
				Description:     "Pix Inflow",
			},
			{
				ID:              "TX-002",
				Amount:          tx2Amount,
				CreditDebitType: domain.CreditDebitDebit,
				Description:     "Pix Outflow",
			},
		},
	}

	storage := newMockWebhookStorage()
	_ = storage.SaveConnection(context.Background(), &domain.BankConnection{ID: "conn-1", BankAccountID: "bank-acc-1"})

	useCase := NewSyncTransactionsUseCase(provider, midazClient, storage)

	input := SyncTransactionsInput{
		BankAccountID:           "bank-acc-1",
		TargetMidazAccountAlias: "itau_checking_acc",
		PageSize:                10,
	}

	result, err := useCase.Execute(context.Background(), input)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, 2, result.RecordsFetched)
	assert.Equal(t, 2, result.RecordsPosted)
	assert.Equal(t, 0, result.RecordsFailed)
	assert.Empty(t, postedCodes)
}

// TestSyncTransactionsSkipsAlreadyProcessed: the manual sync must consult processed_transactions
// (like the worker and the Pluggy webhook) and record what it posts.
func TestSyncTransactionsSkipsAlreadyProcessed(t *testing.T) {
	postedKeys := make([]string, 0)
	midazServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		postedKeys = append(postedKeys, r.Header.Get(midaz.HeaderIdempotencyKey))
		w.WriteHeader(http.StatusCreated)
	}))
	defer midazServer.Close()

	midazClient := midaz.NewMidazClient(&bootstrap.Config{MidazTransactionURL: midazServer.URL})

	amount, _ := decimal.NewFromString("10.00")
	provider := &mockProvider{txs: []domain.BankTransaction{
		{ID: "TX-OLD", Amount: amount, CreditDebitType: domain.CreditDebitCredit},
		{ID: "TX-NEW", Amount: amount, CreditDebitType: domain.CreditDebitCredit},
	}}

	storage := newMockWebhookStorage()
	_ = storage.SaveConnection(context.Background(), &domain.BankConnection{ID: "conn-1", BankAccountID: "bank-acc-1"})
	storage.processedTxs["TX-OLD"] = true // already posted by the worker or a webhook

	useCase := NewSyncTransactionsUseCase(provider, midazClient, storage)
	input := SyncTransactionsInput{BankAccountID: "bank-acc-1", TargetMidazAccountAlias: "acc"}

	result, err := useCase.Execute(context.Background(), input)
	assert.NoError(t, err)
	assert.Equal(t, 2, result.RecordsFetched)
	assert.Equal(t, 1, result.RecordsPosted)
	assert.Equal(t, 1, result.RecordsSkipped)
	assert.Equal(t, []string{"ofp:TX-NEW"}, postedKeys)
	assert.Len(t, storage.recordedTxs, 1)
	assert.Equal(t, "conn-1", storage.recordedTxs[0].ConnectionID)
	assert.Equal(t, "OFP-TX-NEW", storage.recordedTxs[0].MidazTransactionCode)

	// Running the manual sync again posts nothing.
	result, err = useCase.Execute(context.Background(), input)
	assert.NoError(t, err)
	assert.Equal(t, 0, result.RecordsPosted)
	assert.Equal(t, 2, result.RecordsSkipped)
	assert.Len(t, postedKeys, 1)
}

// TestSyncTransactionsKeyInUseNotRecorded: a 409 from Midaz is a failure, not a success,
// so the transaction stays unprocessed and is retried on the next sync.
func TestSyncTransactionsKeyInUseNotRecorded(t *testing.T) {
	midazServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	}))
	defer midazServer.Close()

	midazClient := midaz.NewMidazClient(&bootstrap.Config{MidazTransactionURL: midazServer.URL})
	amount, _ := decimal.NewFromString("10.00")
	provider := &mockProvider{txs: []domain.BankTransaction{{ID: "TX-1", Amount: amount, CreditDebitType: domain.CreditDebitCredit}}}

	storage := newMockWebhookStorage()
	_ = storage.SaveConnection(context.Background(), &domain.BankConnection{ID: "conn-1", BankAccountID: "bank-acc-1"})

	result, err := NewSyncTransactionsUseCase(provider, midazClient, storage).Execute(context.Background(),
		SyncTransactionsInput{BankAccountID: "bank-acc-1", TargetMidazAccountAlias: "acc"})
	assert.NoError(t, err)
	assert.Equal(t, 1, result.RecordsFailed)
	assert.Equal(t, 0, result.RecordsPosted)
	assert.False(t, storage.processedTxs["TX-1"])
}

// TestSyncTransactionsRequiresConnection: without a local connection the sync cannot record
// processed transactions, so it must refuse instead of posting.
func TestSyncTransactionsRequiresConnection(t *testing.T) {
	called := false
	midazServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusCreated)
	}))
	defer midazServer.Close()

	midazClient := midaz.NewMidazClient(&bootstrap.Config{MidazTransactionURL: midazServer.URL})
	amount, _ := decimal.NewFromString("10.00")
	provider := &mockProvider{txs: []domain.BankTransaction{{ID: "TX-1", Amount: amount, CreditDebitType: domain.CreditDebitCredit}}}

	_, err := NewSyncTransactionsUseCase(provider, midazClient, newMockWebhookStorage()).Execute(context.Background(),
		SyncTransactionsInput{BankAccountID: "unknown", TargetMidazAccountAlias: "acc"})
	assert.ErrorIs(t, err, ErrSyncConnectionNotFound)
	assert.False(t, called)

	_, err = NewSyncTransactionsUseCase(provider, midazClient, nil).Execute(context.Background(),
		SyncTransactionsInput{BankAccountID: "bank-acc-1", TargetMidazAccountAlias: "acc"})
	assert.Error(t, err)
	assert.False(t, called)
}
