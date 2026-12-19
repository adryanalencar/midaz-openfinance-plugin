package midaz

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

// TestPostDoubleEntryTransactionInflow tests that bank CREDITO debits @external and credits target account
func TestPostDoubleEntryTransactionInflow(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)

		var payload map[string]any
		err := json.NewDecoder(r.Body).Decode(&payload)
		assert.NoError(t, err)

		assert.Equal(t, "OFP-TX-INFLOW-01", payload["code"])

		send := payload["send"].(map[string]any)
		assert.Equal(t, float64(50000), send["value"]) // R$ 500.00 -> 50000
		assert.Equal(t, float64(2), send["scale"])

		// Source must be @external
		source := send["source"].(map[string]any)
		fromList := source["from"].([]any)
		from := fromList[0].(map[string]any)
		assert.Equal(t, domain.ExternalBRLAccountAlias, from["accountAlias"])

		// Distribute must be target account
		distribute := send["distribute"].(map[string]any)
		toList := distribute["to"].([]any)
		to := toList[0].(map[string]any)
		assert.Equal(t, "itau_checking_acc", to["accountAlias"])

		w.WriteHeader(http.StatusCreated)
	}))
	defer mockServer.Close()

	cfg := &bootstrap.Config{
		MidazTransactionURL: mockServer.URL,
		MidazOrganizationID: "org-1",
		MidazLedgerID:       "led-1",
		Provider:            "openfinance",
	}

	amount, _ := decimal.NewFromString("500.00")
	tx := domain.BankTransaction{
		ID:              "TX-INFLOW-01",
		Amount:          amount,
		CreditDebitType: domain.CreditDebitCredit,
		Description:     "PIX RECEBIDO CLIENTE",
		PaymentType:     "PIX",
		Currency:        "BRL",
		BookingDateTime: time.Now(),
	}

	client := NewMidazClient(cfg)
	err := client.PostDoubleEntryTransaction(context.Background(), tx, "itau_checking_acc")

	assert.NoError(t, err)
}

// TestPostDoubleEntryTransactionOutflow tests that bank DEBITO debits target account and credits @external
func TestPostDoubleEntryTransactionOutflow(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)

		var payload map[string]any
		err := json.NewDecoder(r.Body).Decode(&payload)
		assert.NoError(t, err)

		send := payload["send"].(map[string]any)
		assert.Equal(t, float64(12050), send["value"]) // R$ 120.50 -> 12050

		// Source must be target account
		source := send["source"].(map[string]any)
		fromList := source["from"].([]any)
		from := fromList[0].(map[string]any)
		assert.Equal(t, "itau_checking_acc", from["accountAlias"])

		// Distribute must be @external
		distribute := send["distribute"].(map[string]any)
		toList := distribute["to"].([]any)
		to := toList[0].(map[string]any)
		assert.Equal(t, domain.ExternalBRLAccountAlias, to["accountAlias"])

		w.WriteHeader(http.StatusCreated)
	}))
	defer mockServer.Close()

	cfg := &bootstrap.Config{
		MidazTransactionURL: mockServer.URL,
		MidazOrganizationID: "org-1",
		MidazLedgerID:       "led-1",
		Provider:            "openfinance",
	}

	amount, _ := decimal.NewFromString("120.50")
	tx := domain.BankTransaction{
		ID:              "TX-OUTFLOW-01",
		Amount:          amount,
		CreditDebitType: domain.CreditDebitDebit,
		Description:     "PIX ENVIADO FORNECEDOR",
		PaymentType:     "PIX",
		Currency:        "BRL",
		BookingDateTime: time.Now(),
	}

	client := NewMidazClient(cfg)
	err := client.PostDoubleEntryTransaction(context.Background(), tx, "itau_checking_acc")

	assert.NoError(t, err)
}

// TestPostDoubleEntryTransactionIdempotencyKeyInUse: Midaz answers 409 (0084) when the key is
// locked without a stored transaction (request in flight or a failed earlier attempt). That is
// NOT proof the transaction exists, so the client must return an error and the caller must not
// mark it as processed.
func TestPostDoubleEntryTransactionIdempotencyKeyInUse(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"0084","title":"Duplicate Idempotency Key"}`))
	}))
	defer mockServer.Close()

	cfg := &bootstrap.Config{
		MidazTransactionURL: mockServer.URL,
	}

	amount, _ := decimal.NewFromString("50.00")
	tx := domain.BankTransaction{
		ID:              "TX-DUPLICATE",
		Amount:          amount,
		CreditDebitType: domain.CreditDebitCredit,
	}

	client := NewMidazClient(cfg)
	err := client.PostDoubleEntryTransaction(context.Background(), tx, "acc_target")

	assert.ErrorIs(t, err, ErrIdempotencyKeyInUse)
}

// TestPostDoubleEntryTransactionSendsIdempotencyHeaders checks the deterministic X-Idempotency key and TTL.
func TestPostDoubleEntryTransactionSendsIdempotencyHeaders(t *testing.T) {
	keys := make([]string, 0)
	ttls := make([]string, 0)
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get(HeaderIdempotencyKey))
		ttls = append(ttls, r.Header.Get(HeaderIdempotencyTTL))
		w.WriteHeader(http.StatusCreated)
	}))
	defer mockServer.Close()

	amount, _ := decimal.NewFromString("10.00")
	tx := domain.BankTransaction{ID: "TX-IDEM-1", Amount: amount, CreditDebitType: domain.CreditDebitCredit}

	// Default TTL when not configured
	client := NewMidazClient(&bootstrap.Config{MidazTransactionURL: mockServer.URL})
	assert.NoError(t, client.PostDoubleEntryTransaction(context.Background(), tx, "acc"))
	// Same transaction again (e.g. webhook re-delivery) must reuse the same key
	assert.NoError(t, client.PostDoubleEntryTransaction(context.Background(), tx, "acc"))

	// Configured TTL
	client = NewMidazClient(&bootstrap.Config{MidazTransactionURL: mockServer.URL, MidazIdempotencyTTLSeconds: 3600})
	assert.NoError(t, client.PostDoubleEntryTransaction(context.Background(), tx, "acc"))

	assert.Equal(t, []string{"ofp:TX-IDEM-1", "ofp:TX-IDEM-1", "ofp:TX-IDEM-1"}, keys)
	assert.Equal(t, []string{"86400", "86400", "3600"}, ttls)
}

// TestPostDoubleEntryTransactionReplayed: a replay (201 + X-Idempotency-Replayed: true) is a success.
func TestPostDoubleEntryTransactionReplayed(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderIdempotencyReplayed, "true")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"tx-uuid"}`))
	}))
	defer mockServer.Close()

	amount, _ := decimal.NewFromString("10.00")
	tx := domain.BankTransaction{ID: "TX-REPLAY", Amount: amount, CreditDebitType: domain.CreditDebitCredit}

	client := NewMidazClient(&bootstrap.Config{MidazTransactionURL: mockServer.URL})
	assert.NoError(t, client.PostDoubleEntryTransaction(context.Background(), tx, "acc"))
}
