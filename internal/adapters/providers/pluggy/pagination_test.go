package pluggy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchTransactionsFollowsTheCursor(t *testing.T) {
	next := map[string]string{
		"":     `"?accountId=acc&after=p2"`,
		"p2":   `null`,
		"loop": `"?accountId=acc&after=loop"`,
		"evil": `"https://attacker.example/steal"`,
	}
	first := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey": "key"}`))
			return
		}
		after := r.URL.Query().Get("after")
		cursor := next[after]
		if after == "" {
			assert.Equal(t, "2026-12-01", r.URL.Query().Get("dateFrom"))
			if first != "" {
				cursor = next[first]
			}
		}
		_, _ = fmt.Fprintf(w, `{"results": [{"id": "tx-%s", "amount": 1, "type": "CREDIT", "date": "2026-12-02"}], "next": %s}`, after, cursor)
	}))
	defer server.Close()

	client, err := NewPluggyClient(&bootstrap.Config{PluggyBaseURL: server.URL})
	require.NoError(t, err)
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fetch := func() (int, error) {
		page, err := client.FetchTransactions(context.Background(), "acc", from, time.Time{}, 1, 100)
		if err != nil {
			return 0, err
		}
		assert.Equal(t, "acc", page.Transactions[len(page.Transactions)-1].AccountID)
		return page.TotalRecords, nil
	}

	n, err := fetch()
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	first = "loop"
	_, err = fetch()
	assert.ErrorContains(t, err, "repeats")

	first = "evil"
	_, err = fetch()
	assert.ErrorContains(t, err, "refusing transactions link")
}
