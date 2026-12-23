package in

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingStore makes every processed-transaction lookup fail, as when the database is down.
type failingStore struct{ *testutil.MemStore }

func (failingStore) FindProcessedTransaction(context.Context, string) (*domain.ProcessedTransaction, error) {
	return nil, errors.New("db unavailable")
}

// A storage failure must never be answered as "recorded": the caller relies on that answer to
// know the deposit will not be posted again.
func TestInternalHandler_MarkProcessed_StorageFailure(t *testing.T) {
	store := failingStore{testutil.NewMemStore()}
	ledger := ledgerFunc(func(context.Context, domain.BankTransaction, string, ...string) error { return nil })
	ih := NewInternalHandler(store, command.NewResolveHeldTransactionUseCase(store, ledger))
	app := NewRouter(nil, nil, nil, nil, ih, "s3cret", testGatewayToken)

	body, _ := json.Marshal(MarkProcessedRequest{BankTransactionID: "OFP-1", MidazTransactionCode: "TX-1"})
	req := httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/mark-processed", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer s3cret")

	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, resp.StatusCode, 500)
}
