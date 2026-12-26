package in

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/gofiber/fiber/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testGatewayToken = "gateway-token"
	companyA         = "aaaaaaaa-0000-4000-8000-000000000001"
	companyB         = "bbbbbbbb-0000-4000-8000-000000000001"
)

// twoCompaniesApp stores one connection and one line per company, plus a connection created
// before companies existed. connectTokens receives what is sent to Pluggy.
func twoCompaniesApp(t *testing.T, connectTokens *[]pluggy.ConnectTokenRequest) *fiber.App {
	t.Helper()
	store, statement := testutil.NewMemStore(), testutil.Statement{}
	for id, company := range map[string]string{"a": companyA, "b": companyB, "old": ""} {
		store.Connections["conn-"+id] = domain.BankConnection{ID: "conn-" + id, CompanyID: company, BankAccountID: "acc-" + id, BankCompe: "bank-" + id, MidazAccountAlias: "@" + id, ConsentID: "item-" + id, Status: "LOGIN_ERROR"}
		store.Txs["tx-"+id] = &domain.ProcessedTransaction{
			BankTransactionID: "tx-" + id, ConnectionID: "conn-" + id, Status: domain.TxStatusAwaitingReconciliation, Amount: decimal.NewFromInt(1),
		}
		statement["@"+id] = []domain.LedgerLine{{BankTransactionID: "tx-" + id, Direction: domain.DirectionCredit, Amount: decimal.NewFromInt(1), BookedAt: time.Now()}}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/auth":
			_, _ = w.Write([]byte(`{"apiKey": "k"}`))
		case r.URL.Path == "/connect_token":
			var req pluggy.ConnectTokenRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			*connectTokens = append(*connectTokens, req)
			_, _ = w.Write([]byte(`{"accessToken": "t"}`))
		case r.URL.Path == "/items/item-a":
			_, _ = w.Write([]byte(`{"id": "item-a", "status": "UPDATED", "clientUserId": "` + companyA + `"}`))
		case r.URL.Path == "/items/item-b":
			_, _ = w.Write([]byte(`{"id": "item-b", "clientUserId": "` + companyB + `"}`))
		case strings.HasSuffix(r.URL.Path, "/ledgers/led/accounts"):
			company := r.URL.Query().Get("metadata." + midaz.MetadataCompanyID)
			_, _ = w.Write([]byte(`{"items": [{"id": "mother", "metadata": {"arcv_role": "mother_account", "arcv_company_id": "` + company + `"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"results": []}`))
		}
	}))
	t.Cleanup(srv.Close)
	cfg := &bootstrap.Config{PluggyBaseURL: srv.URL, MidazOnboardingURL: srv.URL, MidazOrganizationID: "org", MidazLedgerID: "led"}
	client, err := pluggy.NewPluggyClient(cfg)
	require.NoError(t, err)

	app := NewRouter(NewManifestHandler(cfg),
		NewSyncHandler(command.NewSyncTransactionsUseCase(client, nil, store), query.NewGetSyncStatusUseCase("pluggy", store)),
		nil, NewPluggyHandler(client, command.NewCreatePluggyConnectionUseCase(client, nil, store, cfg)), NewInternalHandler(store, nil), "s3cret", testGatewayToken)
	NewMotherAccountHandler(midaz.NewMidazClient(cfg)).Register(app)
	NewOverviewHandler(query.NewOverviewUseCase(store, statement, nil, nil)).Register(app)
	return app
}

func call(t *testing.T, app *fiber.App, method, path, body, token, company string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if company != "" {
		req.Header.Set(headerCompanyID, company)
	}
	resp, err := app.Test(req, -1)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func TestCompanyIsolation_Lists(t *testing.T) {
	app := twoCompaniesApp(t, new([]pluggy.ConnectTokenRequest))

	for _, path := range []string{"/v1/accounts", "/v1/consents", "/v1/transactions", "/v1/transactions/awaiting-reconciliation"} {
		status, body := call(t, app, "GET", path, "", testGatewayToken, companyA)
		assert.Equal(t, http.StatusOK, status, path)
		assert.Contains(t, body, `"count":1`, path)
		assert.Contains(t, body, "conn-a", path)
		assert.NotContains(t, body, "conn-b", path)
		assert.NotContains(t, body, "conn-old", path)

		_, body = call(t, app, "GET", path, "", "s3cret", companyA)
		assert.Contains(t, body, `"count":3`, path+" for an internal service")

		status, _ = call(t, app, "GET", path, "", "", companyA)
		assert.Equal(t, http.StatusUnauthorized, status, path)
	}

	for _, path := range []string{"/v1/transactions", "/v1/transactions/awaiting-reconciliation"} {
		_, body := call(t, app, "GET", path+"?connectionId=conn-b", "", testGatewayToken, companyA)
		assert.Contains(t, body, `"count":0`, path)
	}

	_, body := call(t, app, "GET", "/v1/sync/status", "", testGatewayToken, companyA)
	assert.Contains(t, body, `"accountsTracked":1,"totalTransactionsIngested":1`)

	_, body = call(t, app, "GET", "/v1/mother-accounts", "", testGatewayToken, companyA)
	assert.Contains(t, body, companyA)
}

func TestCompanyIsolation_Sync(t *testing.T) {
	app := twoCompaniesApp(t, new([]pluggy.ConnectTokenRequest))
	for account, want := range map[string]int{
		"acc-a": http.StatusAccepted, "acc-b": http.StatusNotFound, "conn-b": http.StatusNotFound,
		"acc-old": http.StatusNotFound, "missing": http.StatusNotFound,
	} {
		status, _ := call(t, app, "POST", "/v1/sync", `{"bank_account_id": "`+account+`", "target_midaz_account_alias": "@x"}`, testGatewayToken, companyA)
		assert.Equal(t, want, status, account)
	}
}

func TestCompanyIsolation_Pluggy(t *testing.T) {
	var tokens []pluggy.ConnectTokenRequest
	app := twoCompaniesApp(t, &tokens)

	status, _ := call(t, app, "GET", "/v1/pluggy/items/item-a/accounts", "", testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	status, _ = call(t, app, "GET", "/v1/pluggy/items/item-b/accounts", "", testGatewayToken, companyA)
	assert.Equal(t, http.StatusNotFound, status)

	status, _ = call(t, app, "POST", "/v1/connect-token/pluggy", `{"itemId": "item-b"}`, testGatewayToken, companyA)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Empty(t, tokens)

	status, _ = call(t, app, "POST", "/v1/connect-token/pluggy",
		`{"options": {"clientUserId": "`+companyB+`", "webhookUrl": "https://evil.example"}}`, testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	require.Len(t, tokens, 1)
	assert.Equal(t, companyA, tokens[0].Options.ClientUserID)
	assert.Empty(t, tokens[0].Options.WebhookURL)
	assert.True(t, tokens[0].Options.AvoidDuplicates)
}

func TestCompanyIsolation_RenewConnection(t *testing.T) {
	var tokens []pluggy.ConnectTokenRequest
	app := twoCompaniesApp(t, &tokens)

	for _, action := range []string{"renew", "refresh"} {
		for _, id := range []string{"conn-b", "conn-old", "missing"} {
			status, _ := call(t, app, "POST", "/v1/connections/"+id+"/"+action, "", testGatewayToken, companyA)
			assert.Equal(t, http.StatusNotFound, status, action+" "+id)
		}
	}
	for _, id := range []string{"conn-b", "conn-old", "missing"} {
		status, _ := call(t, app, "DELETE", "/v1/connections/"+id, "", testGatewayToken, companyA)
		assert.Equal(t, http.StatusNotFound, status, "disconnect "+id)
	}
	assert.Empty(t, tokens)

	status, body := call(t, app, "POST", "/v1/connections/conn-a/renew", "", testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"accessToken": "t", "itemId": "item-a"}`, body)
	require.Len(t, tokens, 1)
	assert.Equal(t, "item-a", tokens[0].ItemID)

	status, body = call(t, app, "POST", "/v1/connections/conn-a/refresh", "", testGatewayToken, companyA)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"status": "ACTIVE"}`, body)
	_, body = call(t, app, "GET", "/v1/accounts", "", testGatewayToken, companyA)
	assert.Contains(t, body, `"status":"ACTIVE"`)
}

func TestRequireCaller(t *testing.T) {
	app := twoCompaniesApp(t, new([]pluggy.ConnectTokenRequest))
	for name, tc := range map[string]struct {
		path, token, company string
		want                 int
	}{
		"wrong token":             {"/v1/accounts", "wrong", companyA, http.StatusUnauthorized},
		"gateway without company": {"/v1/accounts", testGatewayToken, "", http.StatusBadRequest},
		"gateway invalid company": {"/v1/accounts", testGatewayToken, "x", http.StatusBadRequest},
		"gateway on internal API": {"/v1/internal/connections/conn-a", testGatewayToken, companyA, http.StatusUnauthorized},
	} {
		status, _ := call(t, app, "GET", tc.path, "", tc.token, tc.company)
		assert.Equal(t, tc.want, status, name)
	}

	_, body := call(t, app, "GET", "/v1/internal/connections/conn-a", "", "s3cret", "")
	assert.Contains(t, body, `"companyId":"`+companyA+`"`)
}
