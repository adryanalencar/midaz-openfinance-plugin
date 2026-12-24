package pluggy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListLoans(t *testing.T) {
	pages := map[string]string{
		"1": `{"page": 1, "totalPages": 2, "results": [{"id": "l1", "ipocCode": "IPOC1", "contractNumber": "123", "productName": "Capital de giro", "kind": "LOAN",
			"contractDate": "2026-01-10T00:00:00.000Z", "firstInstallmentDueDate": "2026-02-10T00:00:00.000Z", "dueDate": "2028-01-10T00:00:00.000Z",
			"contractAmount": 50000, "installmentPeriodicity": "MONTHLY", "CET": 0.29, "amortizationScheduled": "PRICE",
			"interestRates": [{"taxPeriodicity": "MONTHLY", "referentialRateIndexerType": "PRE_FIXADO", "preFixedRate": 0.0202}],
			"installments": {"typeNumberOfInstallments": "MONTH", "totalNumberOfInstallments": 24, "paidInstallments": 8, "dueInstallments": 15, "pastDueInstallments": 1, "balloonPayments": []},
			"payments": {"contractOutstandingBalance": 35919.7, "releases": [
				{"isOverParcelPayment": false, "paidDate": "2026-08-10", "paidAmount": 2650},
				{"isOverParcelPayment": true, "paidDate": "2026-09-01", "paidAmount": 9000},
				{"isOverParcelPayment": false, "paidDate": "2026-03-10", "paidAmount": 2600}]}}]}`,
		"2": `{"page": 2, "totalPages": 2, "results": [{"id": "l2", "productName": "FINAME", "kind": "FINANCING", "contractNumber": null, "CET": null,
			"interestRates": [{"taxPeriodicity": "YEARLY", "referentialRateIndexerType": "POS_FIXADO", "referentialRateIndexerSubType": "CDI", "preFixedRate": 0.04}],
			"installments": {"typeNumberOfInstallments": "DAY", "totalNumberOfInstallments": 720}, "payments": null}]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey": "key"}`))
			return
		}
		assert.Equal(t, "/loans", r.URL.Path)
		if r.URL.Query().Get("itemId") != "item-1" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(pages[r.URL.Query().Get("page")]))
	}))
	defer server.Close()
	client, err := NewPluggyClient(&bootstrap.Config{PluggyBaseURL: server.URL})
	require.NoError(t, err)

	loans, err := client.ListLoans(context.Background(), "item-1")
	require.NoError(t, err)
	require.Len(t, loans, 2)
	first, second := loans[0], loans[1]
	assert.Equal(t, "IPOC1", first.ID)
	assert.Equal(t, 24, first.Total)
	assert.Equal(t, 8, *first.Paid)
	assert.Equal(t, 16, *first.Remaining, "the late one is still to pay")
	assert.Equal(t, "2650", first.LastPaid.String(), "the last regular installment")
	assert.Equal(t, "35919.7", first.Balance.String())
	assert.Equal(t, "0.0202", first.MonthlyRate.String())
	assert.Empty(t, first.Indexer)

	assert.Equal(t, "l2", second.ID)
	assert.Equal(t, "CDI", second.Indexer)
	assert.Equal(t, "0.04", second.YearlyRate.String())
	assert.Equal(t, 24, second.Total)
	assert.Nil(t, second.Remaining)
	assert.Nil(t, second.Balance)

	_, err = client.ListLoans(context.Background(), "boom")
	assert.Error(t, err)
}
