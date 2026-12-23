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

func TestGetConsentReturnsTheLatest(t *testing.T) {
	bodies := map[string]string{
		"item-1": `{"results": [
			{"products": ["ACCOUNTS"], "openFinancePermissionsGranted": ["ACCOUNTS_ALL"], "createdAt": "2026-10-02T03:00:00Z", "expiresAt": "2027-10-02T03:00:00Z", "revokedAt": null},
			{"products": ["ACCOUNTS"], "createdAt": "2025-10-02T03:00:00Z", "expiresAt": "2026-10-02T03:00:00Z", "revokedAt": "2026-01-01T00:00:00Z"}]}`,
		"no-permissions": `{"results": [{"products": ["TRANSACTIONS"], "createdAt": "2026-10-02T03:00:00Z"}]}`,
		"none":           `{"results": []}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			_, _ = w.Write([]byte(`{"apiKey": "key"}`))
			return
		}
		assert.Equal(t, "/consents", r.URL.Path)
		assert.Equal(t, "key", r.Header.Get("X-API-KEY"))
		body, ok := bodies[r.URL.Query().Get("itemId")]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	client, err := NewPluggyClient(&bootstrap.Config{PluggyBaseURL: server.URL})
	require.NoError(t, err)
	ctx := context.Background()

	consent, err := client.GetConsent(ctx, "item-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"ACCOUNTS_ALL"}, consent.Permissions)
	assert.Equal(t, 2027, consent.ExpiresAt.Year())
	assert.Nil(t, consent.RevokedAt)

	consent, err = client.GetConsent(ctx, "no-permissions")
	require.NoError(t, err)
	assert.Equal(t, []string{"TRANSACTIONS"}, consent.Permissions)
	assert.Nil(t, consent.ExpiresAt)

	consent, err = client.GetConsent(ctx, "none")
	require.NoError(t, err)
	assert.Nil(t, consent)

	_, err = client.GetConsent(ctx, "boom")
	assert.Error(t, err)
}
