package in

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/gofiber/fiber/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type MockStorageRepo struct {
	*testutil.MemStore // for what the tests here do not look at

	mock.Mock
}

func (m *MockStorageRepo) SaveConnection(ctx context.Context, conn *domain.BankConnection) error {
	return nil
}
func (m *MockStorageRepo) FindConnectionByID(ctx context.Context, id string) (*domain.BankConnection, error) {
	return nil, nil
}
func (m *MockStorageRepo) FindConnectionByAccountID(ctx context.Context, accountID string) (*domain.BankConnection, error) {
	return nil, nil
}
func (m *MockStorageRepo) ListActiveConnections(ctx context.Context) ([]domain.BankConnection, error) {
	return nil, nil
}
func (m *MockStorageRepo) UpdateConnectionTokens(ctx context.Context, id, accessToken, refreshToken string, expiresAt time.Time) error {
	return nil
}
func (m *MockStorageRepo) UpdateConnectionStatus(ctx context.Context, id, status string) error {
	return nil
}
func (m *MockStorageRepo) GetCheckpoint(ctx context.Context, connectionID string) (*domain.SyncCheckpoint, error) {
	return nil, nil
}
func (m *MockStorageRepo) SaveCheckpoint(ctx context.Context, cp *domain.SyncCheckpoint) error {
	return nil
}
func (m *MockStorageRepo) IsTransactionProcessed(ctx context.Context, bankTxID string) (bool, error) {
	args := m.Called(ctx, bankTxID)
	return args.Bool(0), args.Error(1)
}
func (m *MockStorageRepo) RecordProcessedTransaction(ctx context.Context, tx *domain.ProcessedTransaction) error {
	args := m.Called(ctx, tx)
	return args.Error(0)
}

func newHeldFixture(t *testing.T, token string) (*testutil.MemStore, *fiber.App) {
	t.Helper()
	conn := domain.BankConnection{
		ID: "conn-1", BankAccountID: "acc-1", MidazAccountAlias: "@loja_checking",
		ReconciliationEnabled: true, Status: "ACTIVE",
	}
	store := testutil.NewMemStore(conn)
	ledger := ledgerFunc(func(context.Context, domain.BankTransaction, string, ...string) error { return nil })
	_, err := command.NewTransactionIngestor(store, ledger).Ingest(context.Background(), &conn, domain.BankTransaction{
		ID: "OFP-SICREDI-9988", Amount: decimal.RequireFromString("97"), CreditDebitType: domain.CreditDebitCredit,
	})
	require.NoError(t, err)

	ih := NewInternalHandler(store, command.NewResolveHeldTransactionUseCase(store, ledger))
	return store, NewRouter(nil, nil, nil, nil, ih, token, testGatewayToken)
}

type ledgerFunc func(ctx context.Context, tx domain.BankTransaction, target string, src ...string) error

func (f ledgerFunc) PostDoubleEntryTransaction(ctx context.Context, tx domain.BankTransaction, target string, src ...string) error {
	return f(ctx, tx, target, src...)
}

func TestInternalHandler_MarkProcessed(t *testing.T) {
	store, app := newHeldFixture(t, "s3cret")

	payload := MarkProcessedRequest{
		BankTransactionID:    "OFP-SICREDI-9988",
		MidazTransactionCode: "MIDAZ-MULTI-777",
		Status:               "SETTLED_VIA_RECEIVABLES",
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/mark-processed", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer s3cret")

	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, domain.TxStatusSettledViaReceivables, store.Txs["OFP-SICREDI-9988"].Status)
	assert.Equal(t, "MIDAZ-MULTI-777", store.Txs["OFP-SICREDI-9988"].MidazTransactionCode)
}

func TestInternalHandler_RequiresToken(t *testing.T) {
	_, app := newHeldFixture(t, "s3cret")
	req := httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/OFP-SICREDI-9988/post", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	_, closed := newHeldFixture(t, "")
	req = httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/OFP-SICREDI-9988/post", nil)
	req.Header.Set("Authorization", "Bearer anything")
	resp, err = closed.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestInternalHandler_ListAndPostHeld(t *testing.T) {
	store, app := newHeldFixture(t, "s3cret")

	req := httptest.NewRequest(http.MethodGet, "/v1/transactions/awaiting-reconciliation?connectionId=conn-1", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	var list struct {
		Items []domain.ProcessedTransaction `json:"items"`
		Count int                           `json:"count"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&list))
	assert.Equal(t, 1, list.Count)
	assert.Equal(t, domain.TxStatusAwaitingReconciliation, list.Items[0].Status)

	body, _ := json.Marshal(PostHeldRequest{SourceAccountAlias: "@loja_receivables"})
	req = httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/OFP-SICREDI-9988/post", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err = app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, domain.TxStatusPostedAfterReconciliation, store.Txs["OFP-SICREDI-9988"].Status)
	assert.Equal(t, "@loja_receivables", store.Txs["OFP-SICREDI-9988"].SourceAccountAlias)

	// Posting again is a conflict, never a second Midaz transaction
	req = httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/OFP-SICREDI-9988/post", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err = app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	req = httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/UNKNOWN/post", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err = app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestInternalHandler_GetConnectionHidesCredentials(t *testing.T) {
	conn := domain.BankConnection{
		ID: "conn-1", MidazAccountAlias: "@loja_of_sicredi", MotherAccountAlias: "@loja",
		ReconciliationEnabled: true, ReconciliationReceivablesAccount: "@loja_receivables",
		Status: "EXPIRED", ConsentID: "consent-secret", AccessToken: "access-secret", RefreshToken: "refresh-secret",
	}
	app := NewRouter(nil, nil, nil, nil, NewInternalHandler(testutil.NewMemStore(conn), nil), "s3cret", testGatewayToken)

	get := func(id, auth string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/v1/internal/connections/"+id, nil)
		req.Header.Set("Authorization", auth)
		resp, err := app.Test(req)
		require.NoError(t, err)
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.String()
	}

	status, body := get("conn-1", "Bearer s3cret")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `"midazAccountAlias":"@loja_of_sicredi"`)
	assert.Contains(t, body, `"reconciliationReceivablesAccount":"@loja_receivables"`)
	assert.NotContains(t, body, "secret")

	status, _ = get("conn-1", "Bearer wrong")
	assert.Equal(t, http.StatusUnauthorized, status)
	status, _ = get("missing", "Bearer s3cret")
	assert.Equal(t, http.StatusNotFound, status)
}
