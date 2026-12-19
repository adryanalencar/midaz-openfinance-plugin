package in

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestInternalHandler_MarkProcessed_StorageFailure(t *testing.T) {
	repo := new(MockStorageRepo)
	app := NewRouter(nil, nil, nil, nil, NewInternalHandler(repo))

	repo.On("RecordProcessedTransaction", mock.Anything, mock.Anything).Return(errors.New("db unavailable"))

	body, _ := json.Marshal(MarkProcessedRequest{BankTransactionID: "OFP-1", MidazTransactionCode: "TX-1"})
	req := httptest.NewRequest(http.MethodPost, "/v1/internal/transactions/mark-processed", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
