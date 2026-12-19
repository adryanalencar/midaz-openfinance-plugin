package statement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestFetchTransactions_InvalidAmountIsAnError(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var resp AccountTransactionsResponse
		resp.Data = []AccountTransactionData{{TransactionID: "TX-BAD", TransactionDateTime: "2026-11-19T10:30:00.000Z"}}
		resp.Data[0].TransactionAmount.Amount = "not-a-number"
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockServer.Close()

	client := NewStatementClient(mockServer.Client(), mockServer.URL)
	now := time.Now()
	page, err := client.FetchTransactions(context.Background(), "tok", "acc-01", now, now, 1, 100, "")

	assert.Error(t, err)
	assert.Nil(t, page)
	assert.Contains(t, err.Error(), "TX-BAD")
}
