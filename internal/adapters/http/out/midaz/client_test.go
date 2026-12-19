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

// TestPostDoubleEntryTransactionIdempotentConflict tests that HTTP 409 is treated gracefully as already synced
func TestPostDoubleEntryTransactionIdempotentConflict(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict) // Midaz duplicate code conflict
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

	// Must NOT return error, because 409 means already ingested in Midaz
	assert.NoError(t, err)
}
