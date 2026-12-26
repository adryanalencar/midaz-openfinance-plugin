package endpoints

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shop is a company with one bank connected, whose credits await the reconciliation.
type shop struct {
	*env
	company, item, connection string
}

func (e *env) shop() *shop {
	e.t.Helper()
	s := &shop{env: e, company: uuid.NewString(), item: uuid.NewString()}
	e.cnpjs[s.company] = []string{"11222333000181", "11444777000161"}[len(e.cnpjs)]
	receivables := uuid.NewString()
	e.mu.Lock()
	e.items[s.item] = s.company
	e.accounts[receivables] = map[string]any{"id": receivables, "alias": "@receivables" + s.company[:8], "assetCode": "BRL", "metadata": map[string]any{"arcv_company_id": s.company}}
	e.mu.Unlock()
	created := e.call(s.company, "POST", "/v1/connections/pluggy", quoted(
		`{"itemId":%q,"accountId":"acc-%s","newMotherAccount":{"name":"Loja %s","document":%q},"reconciliationEnabled":true,"reconciliationReceivablesAccount":"@receivables%s"}`,
		s.item, s.item, s.company[:8], e.cnpjs[s.company], s.company[:8]), 201)
	s.connection = field(created.(map[string]any)["connection"], "id")
	require.NotEmpty(e.t, s.connection)
	return s
}

func line(id string, amount float64, kind string) map[string]any {
	return map[string]any{"id": id, "description": "Linha " + id, "amount": amount, "type": kind, "status": "POSTED", "currencyCode": "BRL",
		"date": time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)}
}

// bring makes the bank send lines, through the webhook.
func (s *shop) bring(lines ...map[string]any) {
	s.t.Helper()
	s.mu.Lock()
	s.lines = lines
	s.mu.Unlock()
	body := quoted(`{"event":"transactions/created","eventId":"E","itemId":%q,"accountId":"acc-%s"}`, s.item, s.item)
	s.with(request{method: "POST", path: "/webhooks/pluggy", body: body, headers: signed(body)}, 200)
}

func items(answer any) []any {
	list, _ := answer.(map[string]any)["items"].([]any)
	return list
}

// TestEveryRouteWorks goes through what a merchant and the reconciler do, and fails when a route was left out.
func TestEveryRouteWorks(t *testing.T) {
	e := newEnv(t)
	e.call("", "GET", "/health", "", 200)
	e.call("", "GET", "/api/manifest", "", 200)
	s := e.shop()

	require.Equal(t, "token", field(e.call(s.company, "POST", "/v1/connect-token/pluggy", "", 200), "accessToken"))
	require.Len(t, items(e.call(s.company, "GET", "/v1/pluggy/items/"+s.item+"/accounts", "", 200)), 1)
	require.Len(t, items(e.call(s.company, "GET", "/v1/mother-accounts", "", 200)), 1)
	require.Len(t, items(e.call(s.company, "GET", "/v1/accounts", "", 200)), 1)
	require.NotNil(t, items(e.call(s.company, "GET", "/v1/consents", "", 200)))
	e.call(s.company, "POST", "/v1/connections/"+s.connection+"/renew", "", 200)
	require.Equal(t, "ACTIVE", field(e.call(s.company, "POST", "/v1/connections/"+s.connection+"/refresh", "", 200), "status"))
	require.Equal(t, s.company, field(e.call("", "GET", "/v1/internal/connections/"+s.connection, "", 200), "companyId"))

	s.bring(line("L1", 10, "CREDIT"), line("L2", 20, "CREDIT"), line("L3", 5, "DEBIT"))
	require.Len(t, items(e.call(s.company, "GET", "/v1/transactions?type=credit&q=linha", "", 200)), 2, "deposits are in Midaz before they are reconciled")
	require.Len(t, items(e.call(s.company, "GET", "/v1/transactions/awaiting-reconciliation", "", 200)), 2)
	require.Len(t, items(e.call("", "GET", "/v1/internal/transactions/awaiting-reconciliation?connectionId="+s.connection, "", 200)), 2)
	e.call("", "POST", "/v1/internal/transactions/L1/post", "", 200)
	processed := `{"bankTransactionId":"L2","midazTransactionCode":"M2"}`
	e.call("", "POST", "/v1/internal/transactions/mark-processed", processed, 200)
	e.call("", "POST", "/v1/internal/transactions/mark-processed", processed, 200) // repeating is safe
	require.Empty(t, items(e.call(s.company, "GET", "/v1/transactions/awaiting-reconciliation", "", 200)))
	require.Len(t, items(e.call(s.company, "GET", "/v1/transactions?type=debit&q=linha", "", 200)), 1)
	require.Len(t, items(e.call("", "GET", "/v1/internal/statement?q=linha&companyId="+s.company, "", 200)), 3)
	require.Empty(t, items(e.call("", "GET", "/v1/internal/statement?companyId="+uuid.NewString(), "", 200)))
	require.Equal(t, "Linha L1", field(e.call("", "GET", "/v1/internal/statement/L1", "", 200), "description"))
	require.Contains(t, fmt.Sprint(e.call("", "GET", "/v1/internal/statement/L1", "", 200)), "syncedAt")
	require.NotContains(t, fmt.Sprint(e.call(s.company, "GET", "/v1/transactions", "", 200)), "syncedAt")

	s.mu.Lock()
	s.lines = append(s.lines, line("L4", 7, "DEBIT"))
	s.mu.Unlock()
	e.call(s.company, "POST", "/v1/sync", quoted(`{"bank_account_id":"acc-%s"}`, s.item), 202)
	require.Eventually(t, func() bool { // it runs in the background
		return len(items(e.call(s.company, "GET", "/v1/transactions?type=debit&q=linha", "", 200))) == 2
	}, 5*time.Second, 20*time.Millisecond)
	e.call(s.company, "GET", "/v1/sync/status", "", 200)

	loans := items(e.call("", "GET", "/v1/internal/loans?companyId="+s.company, "", 200))
	require.Len(t, loans, 1)
	require.Equal(t, s.company, field(loans[0], "companyId"))
	require.Equal(t, "Banco Teste", field(loans[0], "bank"))
	require.Empty(t, items(e.call("", "GET", "/v1/internal/loans?companyId="+uuid.NewString(), "", 200)))

	// Read one at a time, the four lines come once each, without the opening balance.
	seen, next := []string{}, ""
	for {
		page := items(e.call("", "GET", "/v1/internal/transactions/changes?limit=1"+next, "", 200))
		if len(page) == 0 {
			break
		}
		seen = append(seen, field(page[0], "id"))
		require.Equal(t, s.company, field(page[0], "companyId"))
		next = "&afterId=" + field(page[0], "id") + "&since=" + url.QueryEscape(field(page[0], "syncedAt"))
	}
	require.ElementsMatch(t, []string{"L1", "L2", "L3", "L4"}, seen)
	e.call(s.company, "DELETE", "/v1/connections/"+s.connection, "", 204)

	for _, route := range e.routes() {
		assert.True(t, e.called[route], "no successful call to %s", route)
	}
}

func TestRoutesRefuseWhatIsNotTheirs(t *testing.T) {
	e := newEnv(t)
	s, other := e.shop(), e.shop()
	s.bring(line("L1", 10, "CREDIT"))

	for _, route := range e.routes() {
		method, pattern, _ := strings.Cut(route, " ")
		if !strings.HasPrefix(pattern, "/v1/") {
			continue
		}
		path := strings.NewReplacer(":connectionId", s.connection, ":itemId", s.item, ":bankTransactionId", "L1").Replace(pattern)
		status, _ := e.send(request{method: method, path: path, body: "{}", headers: map[string]string{"Authorization": "Bearer nope"}})
		assert.Equal(t, http.StatusUnauthorized, status, "%s without a token", route)
		if strings.HasPrefix(pattern, "/v1/internal/") {
			status, _ = e.send(request{method: method, path: path, body: "{}", company: s.company})
			assert.Equal(t, http.StatusUnauthorized, status, "%s with the gateway token", route)
		} else if path != pattern {
			status, body := e.send(request{method: method, path: path, body: "{}", company: other.company})
			assert.Equal(t, http.StatusNotFound, status, "%s of another company: %s", route, body)
		}
	}
	for _, path := range []string{"/v1/transactions?q=linha", "/v1/transactions/awaiting-reconciliation"} {
		assert.Empty(t, items(e.call(other.company, "GET", path, "", 200)), path)
	}
	e.call(other.company, "POST", "/v1/sync", quoted(`{"bank_account_id":"acc-%s"}`, s.item), 404)
	status, _ := e.send(request{method: "POST", path: "/webhooks/pluggy", body: `{"event":"item/deleted"}`})
	assert.Equal(t, http.StatusUnauthorized, status, "webhook without a signature")
}

// TestBadInputIsNeverAServerError sends each route what a broken or hostile client would. A 5xx means the plugin did not
// check something before using it.
func TestBadInputIsNeverAServerError(t *testing.T) {
	e := newEnv(t)
	s := e.shop()
	s.bring(line("L1", 10, "CREDIT"))

	ids := []string{"x", uuid.NewString(), "%00", "%ff", strings.Repeat("9", 300)}
	values := append([]string{"-1", "99999999999999999999", "0000-00-00", "0000-01-01", "9999-12-31", "2026-02-30", "'"}, ids...)
	params := []string{"connectionId", "type", "q", "from", "to", "limit", "offset", "since", "afterId", "companyId"}
	long := strings.Repeat("a", 1000)
	bodies := []string{"", "{", "[]", "null", `"x"`, "{}", `{"itemId":"\u0000"}`, `{"itemId":"x","accountId":"x"}`,
		`{"itemId":"x","accountId":"x","newMotherAccount":{"name":"Loja","document":"11222333000181"}}`,
		quoted(`{"itemId":%q,"accountId":"nope","newMotherAccount":{"name":"Loja","document":"11222333000181"}}`, s.item),
		quoted(`{"itemId":%q,"accountId":"acc-%s","newMotherAccount":{"name":"Loja","document":"1"}}`, s.item, s.item),
		`{"bank_account_id":"\u0000"}`, `{"bank_account_id":"x","from_date":"0000-01-01"}`, `{"bank_account_id":"x","to_date":"x"}`,
		`{"bankTransactionId":"\u0000","midazTransactionCode":"\u0000"}`, `{"bankTransactionId":"NEW","midazTransactionCode":"M","connectionId":"nope"}`,
		quoted(`{"bankTransactionId":"NEW","midazTransactionCode":"M","connectionId":%q,"status":%q}`, s.connection, long),
		quoted(`{"bankTransactionId":%q,"midazTransactionCode":"M","connectionId":%q}`, long, s.connection),
		`{"bankTransactionId":"L1","midazTransactionCode":"M","status":"NONSENSE"}`}

	check := func(r request) {
		t.Helper()
		if status, body := e.send(r); status >= 500 {
			t.Errorf("%s %s %.80s: %d %s", r.method, r.path, r.body, status, body)
		}
	}
	for _, route := range e.routes() {
		method, pattern, _ := strings.Cut(route, " ")
		company := s.company
		if strings.HasPrefix(pattern, "/v1/internal/") {
			company = ""
		}
		if strings.Contains(pattern, ":") {
			for _, id := range ids {
				bad := strings.NewReplacer(":connectionId", id, ":itemId", id, ":bankTransactionId", id).Replace(pattern)
				check(request{method: method, path: bad, company: company, body: "{}"})
				check(request{method: method, path: bad, body: "{}"})
			}
		}
		real := strings.NewReplacer(":connectionId", s.connection, ":itemId", s.item, ":bankTransactionId", "L1").Replace(pattern)
		switch method {
		case http.MethodGet:
			for _, name := range params {
				for _, value := range values {
					check(request{method: method, path: fmt.Sprintf("%s?%s=%s", real, name, value), company: company})
				}
			}
		case http.MethodPost:
			for _, body := range bodies {
				check(request{method: method, path: real, company: company, body: body})
				check(request{method: method, path: real, body: body})
			}
		}
	}
	for _, body := range []string{"", "{", "[]", "null", "{}", `{"event":"x"}`, `{"event":"item/error"}`, `{"event":"item/error","itemId":"\u0000"}`,
		`{"event":"transactions/created","accountId":"\u0000"}`, `{"event":"transactions/created","accountId":"nope","itemId":"nope"}`,
		quoted(`{"event":"transactions/updated","accountId":"acc-%s","transactionIds":["\u0000"]}`, s.item),
		quoted(`{"event":"transactions/created","accountId":"acc-%s","createdTransactionsLinkV2":"https://example.com/x"}`, s.item)} {
		status, answer := e.send(request{method: "POST", path: "/webhooks/pluggy", body: body, headers: signed(body)})
		assert.Less(t, status, 500, "webhook %s: %s", body, answer)
		assert.NotEqual(t, http.StatusUnauthorized, status, "webhook %s was signed: %s", body, answer)
	}
}

// TestLedgerDownIsABadGateway tells "try again" apart from a defect of the plugin, without saying what is behind it.
func TestLedgerDownIsABadGateway(t *testing.T) {
	e := newEnv(t)
	s := e.shop()
	s.bring(line("L1", 10, "CREDIT"))

	e.setDown(true)
	answer := e.call(s.company, "GET", "/v1/mother-accounts", "", http.StatusBadGateway)
	assert.NotContains(t, strings.ToLower(field(answer, "error")), "midaz")
	e.call(s.company, "GET", "/v1/transactions", "", http.StatusBadGateway)
	e.call("", "GET", "/v1/internal/statement/L1", "", http.StatusBadGateway)
	e.setDown(false)
	e.call("", "POST", "/v1/internal/transactions/L1/post", "", 200)
}
