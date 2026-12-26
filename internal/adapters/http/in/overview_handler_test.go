package in

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func overviewGet(t *testing.T, repo domain.OverviewRepository, path string) (int, string) {
	t.Helper()
	app := NewRouter(nil, nil, nil, nil, NewInternalHandler(nil, nil), "s3cret", testGatewayToken)
	NewOverviewHandler(query.NewOverviewUseCase(repo, testutil.Statement{}, nil, nil)).Register(app)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := app.Test(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

func TestOverviewRoutesHideCredentials(t *testing.T) {
	store := testutil.NewMemStore(domain.BankConnection{
		ID: "c1", BankAccountID: "a1", ConsentID: "consent-secret", AccessToken: "access-secret", RefreshToken: "refresh-secret",
	})
	for _, path := range []string{"/v1/accounts", "/v1/consents"} {
		status, body := overviewGet(t, store, path)
		assert.Equal(t, fiber.StatusOK, status, path)
		assert.Contains(t, body, `"count":1`, path)
		assert.NotContains(t, body, "secret", path)
	}
}

func TestOverviewRoutesReturnEmptyLists(t *testing.T) {
	for _, path := range []string{"/v1/accounts", "/v1/consents", "/v1/transactions"} {
		status, body := overviewGet(t, testutil.NewMemStore(), path)
		assert.Equal(t, fiber.StatusOK, status, path)
		assert.Contains(t, body, `"items":[]`, path)

		status, _ = overviewGet(t, nil, path)
		assert.Equal(t, fiber.StatusServiceUnavailable, status, path)
	}
}

func TestListTransactionsRejectsInvalidFilters(t *testing.T) {
	for _, q := range []string{"limit=abc", "limit=-1", "offset=-5", "type=PIX", "from=01/12/2026", "to=2026-13-01"} {
		status, _ := overviewGet(t, testutil.NewMemStore(), "/v1/transactions?"+q)
		assert.Equal(t, fiber.StatusBadRequest, status, q)
	}
}
