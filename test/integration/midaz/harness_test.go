//go:build integration

// Package midaz contains integration tests that run against a REAL Midaz v3.4.8
// (onboarding + transaction) started with docker compose. They replace the
// assumptions baked into the unit-test mocks with what Midaz actually accepts.
//
// Start Midaz with scripts/midaz-up.sh, then run:
//
//	go test -tags integration -count=1 -v ./test/integration/...
//
// Env vars (defaults in parentheses):
//
//	MIDAZ_ONBOARDING_URL  (http://localhost:3000)
//	MIDAZ_TRANSACTION_URL (http://localhost:3001)
//
// Every test creates its own organization + ledger + BRL asset, so tests are
// independent and can be re-run against the same Midaz without cleanup.
package midaz

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ExternalBRL is the external account Midaz auto-creates when the BRL asset is
// created. It is the single external counterpart used by Arcv.
const ExternalBRL = "@external/BRL"

func onboardingURL() string { return envOr("MIDAZ_ONBOARDING_URL", "http://localhost:3000") }
func transactionURL() string {
	return envOr("MIDAZ_TRANSACTION_URL", "http://localhost:3001")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var httpc = &http.Client{Timeout: 20 * time.Second}

// apiResp is a raw Midaz response.
type apiResp struct {
	Status  int
	Body    []byte
	Headers http.Header
}

func (r apiResp) JSON(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("invalid JSON (HTTP %d): %s", r.Status, r.Body)
	}
	return m
}

// Code returns Midaz's business error code ("0096", ...) or "".
func (r apiResp) Code() string {
	var m struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(r.Body, &m)
	return m.Code
}

func (r apiResp) String() string { return fmt.Sprintf("HTTP %d: %s", r.Status, r.Body) }

func do(t *testing.T, method, u string, body any, headers map[string]string) apiResp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return apiResp{Status: resp.StatusCode, Body: b, Headers: resp.Header}
}

// doRetry retries while Midaz answers 0130 (balance gRPC service not ready yet),
// which happens on the first calls after the stack starts.
func doRetry(t *testing.T, method, u string, body any) apiResp {
	t.Helper()
	var r apiResp
	for i := 0; i < 10; i++ {
		r = do(t, method, u, body, nil)
		if r.Code() != "0130" {
			return r
		}
		time.Sleep(time.Second)
	}
	return r
}

func requireMidaz(t *testing.T) {
	t.Helper()
	for _, base := range []string{onboardingURL(), transactionURL()} {
		resp, err := httpc.Get(base + "/health")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("Midaz is not reachable at %s (run scripts/midaz-up.sh first): %v", base, err)
		}
		resp.Body.Close()
	}
}

// Ledger is an isolated organization + ledger with the BRL asset created.
type Ledger struct {
	OrgID, LedgerID string
}

func (l Ledger) onb(path string) string {
	return fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s%s", onboardingURL(), l.OrgID, l.LedgerID, path)
}

func (l Ledger) trx(path string) string {
	return fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s%s", transactionURL(), l.OrgID, l.LedgerID, path)
}

// NewLedger creates a fresh organization, ledger and BRL asset.
func NewLedger(t *testing.T) Ledger {
	t.Helper()
	requireMidaz(t)

	org := doRetry(t, http.MethodPost, onboardingURL()+"/v1/organizations", map[string]any{
		"legalName":     "Arcv Integration " + t.Name(),
		"legalDocument": "12345678000195",
		"address": map[string]any{
			"line1": "Rua Teste", "zipCode": "01000000", "city": "Sao Paulo", "state": "SP", "country": "BR",
		},
	})
	if org.Status != http.StatusCreated {
		t.Fatalf("create organization: %s", org)
	}
	orgID := org.JSON(t)["id"].(string)

	led := doRetry(t, http.MethodPost, fmt.Sprintf("%s/v1/organizations/%s/ledgers", onboardingURL(), orgID),
		map[string]any{"name": "arcv-it-" + uuid.NewString()[:8]})
	if led.Status != http.StatusCreated {
		t.Fatalf("create ledger: %s", led)
	}
	l := Ledger{OrgID: orgID, LedgerID: led.JSON(t)["id"].(string)}

	asset := doRetry(t, http.MethodPost, l.onb("/assets"), map[string]any{
		"name": "Real", "type": "currency", "code": "BRL",
	})
	if asset.Status != http.StatusCreated {
		t.Fatalf("create BRL asset: %s", asset)
	}
	return l
}

// CreateAccount posts an account and returns the raw response.
func (l Ledger) CreateAccount(t *testing.T, alias, accType string, parentID string) apiResp {
	t.Helper()
	body := map[string]any{
		"name":      "IT " + alias,
		"assetCode": "BRL",
		"type":      accType,
		"alias":     alias,
		"metadata":  map[string]any{"source": "arcv-integration-test"},
	}
	if parentID != "" {
		body["parentAccountId"] = parentID
	}
	return doRetry(t, http.MethodPost, l.onb("/accounts"), body)
}

// MustAccount creates an account and returns its id.
func (l Ledger) MustAccount(t *testing.T, alias, accType, parentID string) string {
	t.Helper()
	r := l.CreateAccount(t, alias, accType, parentID)
	if r.Status != http.StatusCreated {
		t.Fatalf("create account %q: %s", alias, r)
	}
	return r.JSON(t)["id"].(string)
}

// AccountByAlias fetches an account by alias via GET /accounts/alias/{alias}.
func (l Ledger) AccountByAlias(t *testing.T, alias string) apiResp {
	t.Helper()
	return do(t, http.MethodGet, l.onb("/accounts/alias/"+url.PathEscape(alias)), nil, nil)
}

// Balance is the available/onHold balance of an alias (default key).
type Balance struct {
	Available, OnHold decimal.Decimal
}

// BalanceByAlias reads the balance of an alias via the transaction service.
func (l Ledger) BalanceByAlias(t *testing.T, alias string) Balance {
	t.Helper()
	path := "/accounts/alias/" + url.PathEscape(alias) + "/balances"
	if code, ok := strings.CutPrefix(alias, "@external/"); ok {
		// "/" in the alias makes the by-alias route unusable; Midaz offers
		// /accounts/external/{code}/balances for the auto-created externals.
		path = "/accounts/external/" + code + "/balances"
	}
	r := do(t, http.MethodGet, l.trx(path), nil, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("balance of %s: %s", alias, r)
	}
	var page struct {
		Items []struct {
			Key       string          `json:"key"`
			Available decimal.Decimal `json:"available"`
			OnHold    decimal.Decimal `json:"onHold"`
		} `json:"items"`
	}
	if err := json.Unmarshal(r.Body, &page); err != nil {
		t.Fatalf("decode balance: %v (%s)", err, r.Body)
	}
	for _, it := range page.Items {
		if it.Key == "" || it.Key == "default" {
			return Balance{Available: it.Available, OnHold: it.OnHold}
		}
	}
	t.Fatalf("no default balance for %s: %s", alias, r.Body)
	return Balance{}
}

// AssertBalance checks available and onHold of an alias, retrying briefly
// because Midaz may apply balances asynchronously.
func (l Ledger) AssertBalance(t *testing.T, alias, available, onHold string) {
	t.Helper()
	wantA, wantH := decimal.RequireFromString(available), decimal.RequireFromString(onHold)
	var got Balance
	for i := 0; i < 20; i++ {
		got = l.BalanceByAlias(t, alias)
		if got.Available.Equal(wantA) && got.OnHold.Equal(wantH) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("balance %s: want available=%s onHold=%s, got available=%s onHold=%s",
		alias, wantA, wantH, got.Available, got.OnHold)
}

// leg builds a from/to entry for /transactions/json.
func leg(alias, value string, metadata map[string]any) map[string]any {
	m := map[string]any{
		"accountAlias": alias,
		"amount":       map[string]any{"asset": "BRL", "value": value},
	}
	if metadata != nil {
		m["metadata"] = metadata
	}
	return m
}

// txBody builds a /transactions/json body (value is a decimal string, as Midaz v3 expects).
func txBody(value string, pending bool, from, to []map[string]any, metadata map[string]any) map[string]any {
	return map[string]any{
		"description": "arcv integration test",
		"pending":     pending,
		"metadata":    metadata,
		"send": map[string]any{
			"asset":      "BRL",
			"value":      value,
			"source":     map[string]any{"from": from},
			"distribute": map[string]any{"to": to},
		},
	}
}

// PostTx posts a JSON transaction.
func (l Ledger) PostTx(t *testing.T, body map[string]any, headers map[string]string) apiResp {
	t.Helper()
	return do(t, http.MethodPost, l.trx("/transactions/json"), body, headers)
}

// Fund credits an alias from @external/BRL (committed).
func (l Ledger) Fund(t *testing.T, alias, value string) {
	t.Helper()
	r := l.PostTx(t, txBody(value, false,
		[]map[string]any{leg(ExternalBRL, value, nil)},
		[]map[string]any{leg(alias, value, nil)}, nil), nil)
	if r.Status != http.StatusCreated {
		t.Fatalf("fund %s with %s: %s", alias, value, r)
	}
}

// Operations returns the operations of a transaction.
func (l Ledger) Operations(t *testing.T, txID string) []map[string]any {
	t.Helper()
	r := do(t, http.MethodGet, l.trx("/transactions/"+txID), nil, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("get transaction %s: %s", txID, r)
	}
	var tx struct {
		Operations []map[string]any `json:"operations"`
	}
	_ = json.Unmarshal(r.Body, &tx)
	return tx.Operations
}

func uniq(prefix string) string {
	return prefix + "_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
}
