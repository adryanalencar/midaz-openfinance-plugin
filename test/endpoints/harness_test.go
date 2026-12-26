// Package endpoints calls every route of the plugin through the real handlers, services and repository, on the Postgres in
// TEST_DATABASE_URL. Only what is outside the plugin is faked, over HTTP: Midaz and Pluggy.
package endpoints

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	httpIn "github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	internalToken = "internal-token-internal-token-inter"
	gatewayToken  = "gateway-token-gateway-token-gateway"
	webhookSecret = "whsec_test"
)

// outside plays Midaz and Pluggy.
type outside struct {
	mu       sync.Mutex
	accounts map[string]map[string]any // Midaz accounts by id
	items    map[string]string         // company by Pluggy item; the item's only bank account has the id "acc-"+item
	lines    []map[string]any          // of every bank account
	down     bool                      // Midaz answers 503

	operations map[string][]map[string]any // Midaz operations by account id
}

// post keeps the legs of a transaction as operations, like Midaz does.
func (o *outside) post(r *http.Request) string {
	type leg struct {
		AccountAlias string         `json:"accountAlias"`
		Amount       map[string]any `json:"amount"`
		Metadata     map[string]any `json:"metadata"`
	}
	var tx struct {
		Description     string    `json:"description"`
		TransactionDate time.Time `json:"transactionDate"`
		Send            struct {
			Source struct {
				From []leg `json:"from"`
			} `json:"source"`
			Distribute struct {
				To []leg `json:"to"`
			} `json:"distribute"`
		} `json:"send"`
	}
	_ = json.NewDecoder(r.Body).Decode(&tx)
	id := uuid.NewString()
	for kind, legs := range map[string][]leg{"DEBIT": tx.Send.Source.From, "CREDIT": tx.Send.Distribute.To} {
		for _, l := range legs {
			for account, a := range o.accounts {
				if a["alias"] == l.AccountAlias {
					o.operations[account] = append(o.operations[account], map[string]any{"id": uuid.NewString(), "transactionId": id, "type": kind,
						"description": tx.Description, "amount": l.Amount, "createdAt": tx.TransactionDate, "metadata": l.Metadata})
				}
			}
		}
	}
	return id
}

func (o *outside) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	_, ledger, isMidaz := strings.Cut(r.URL.Path, "/ledgers/")
	if !isMidaz {
		itemID := strings.TrimPrefix(r.URL.Path, "/items/")
		company, known := o.items[itemID]
		switch {
		case r.URL.Path == "/auth":
			answer(200, map[string]any{"apiKey": "key"})
		case r.URL.Path == "/connect_token":
			answer(200, map[string]any{"accessToken": "token"})
		case r.URL.Path == "/accounts":
			item := r.URL.Query().Get("itemId")
			answer(200, map[string]any{"results": []any{map[string]any{"id": "acc-" + item, "name": "Conta", "number": item, "agency": "1", "type": "BANK", "currencyCode": "BRL", "balance": 1000}}})
		case r.URL.Path == "/loans":
			answer(200, map[string]any{"page": 1, "totalPages": 1, "results": []any{map[string]any{"id": "loan-" + r.URL.Query().Get("itemId"), "productName": "Giro", "kind": "LOAN", "contractAmount": 1000}}})
		case r.URL.Path == "/v2/transactions":
			answer(200, map[string]any{"results": o.lines})
		case !known:
			answer(404, map[string]any{})
		case r.Method == "DELETE":
			answer(200, map[string]any{"count": 1})
		default:
			answer(200, map[string]any{"id": itemID, "status": "UPDATED", "clientUserId": company, "connector": map[string]any{"id": 1, "name": "Banco Teste"}})
		}
		return
	}
	if o.down {
		answer(503, map[string]any{"message": "down"})
		return
	}
	parts := strings.Split(ledger, "/")[1:]
	wanted := parts[len(parts)-1]
	switch {
	case parts[0] == "transactions":
		answer(201, map[string]any{"id": o.post(r)})
	case wanted == "operations":
		answer(200, map[string]any{"items": o.operations[parts[1]]})
	case r.Method == "POST":
		var account map[string]any
		_ = json.NewDecoder(r.Body).Decode(&account)
		account["id"] = uuid.NewString()
		o.accounts[account["id"].(string)] = account
		answer(201, account)
	case len(parts) == 1:
		found := []any{}
		for _, account := range o.accounts {
			found = append(found, account)
		}
		answer(200, map[string]any{"items": found})
	default:
		for id, account := range o.accounts {
			if id == wanted || account["alias"] == wanted {
				answer(200, account)
				return
			}
		}
		answer(404, map[string]any{})
	}
}

func (o *outside) setDown(down bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = down
}

type env struct {
	*outside
	t      *testing.T
	app    *fiber.App
	db     *sql.DB
	called map[string]bool   // "METHOD pattern" of the routes reached
	cnpjs  map[string]string // by company
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	// A database for each test: the migrations look for their types in every schema of the database.
	name := "t" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		admin.Close()
	})
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	address.Path = "/" + name
	db, err := postgres.ConnectPostgres(address.String())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, postgres.NewMigrator(db, &libLog.NoneLogger{}).MigrateUp(t.Context()))

	world := &outside{accounts: map[string]map[string]any{}, items: map[string]string{}, operations: map[string][]map[string]any{}}
	server := httptest.NewServer(world)
	t.Cleanup(server.Close)

	cfg := &bootstrap.Config{
		MidazOnboardingURL: server.URL, MidazTransactionURL: server.URL, MidazOrganizationID: uuid.NewString(), MidazLedgerID: uuid.NewString(),
		Provider: "pluggy", PluggyBaseURL: server.URL, PluggyClientID: "client", PluggyClientSecret: "secret", PluggyWebhookSecret: webhookSecret,
		InternalAPIToken: internalToken, GatewayAPIToken: gatewayToken,
	}
	logger := &libLog.NoneLogger{}

	// From here on, the same wiring as cmd/app, without the background worker.
	repo := postgres.NewPostgresRepository(db)
	bank, err := pluggy.NewPluggyClient(cfg)
	require.NoError(t, err)
	ledger := midaz.NewMidazClient(cfg)
	app := httpIn.NewRouter(
		httpIn.NewManifestHandler(cfg),
		httpIn.NewSyncHandler(command.NewSyncTransactionsUseCase(bank, ledger, repo), query.NewGetSyncStatusUseCase(bank.GetName(), repo)),
		httpIn.NewWebhookHandler(command.NewHandlePluggyWebhookUseCase(cfg, bank, repo, ledger, logger), cfg.PluggyWebhookSecrets()),
		httpIn.NewPluggyHandler(bank, command.NewCreatePluggyConnectionUseCase(bank, ledger, repo, cfg)),
		httpIn.NewInternalHandler(repo, command.NewResolveHeldTransactionUseCase(repo)),
		internalToken, gatewayToken,
	)
	httpIn.NewMotherAccountHandler(ledger).Register(app)
	httpIn.NewOverviewHandler(query.NewOverviewUseCase(repo, ledger, bank, logger)).Register(app)
	return &env{outside: world, t: t, app: app, db: db, called: map[string]bool{}, cnpjs: map[string]string{}}
}

type request struct {
	method, path, body string
	company            string // acts for it, through the gateway; empty is an internal service
	headers            map[string]string
}

func (e *env) send(r request) (int, string) {
	e.t.Helper()
	req := httptest.NewRequest(r.method, r.path, bytes.NewBufferString(r.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+internalToken)
	if r.company != "" {
		req.Header.Set("Authorization", "Bearer "+gatewayToken)
		req.Header.Set("X-Arcv-Company-Id", r.company)
		req.Header.Set("X-Arcv-Company-Document", e.cnpjs[r.company])
	}
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	resp, err := e.app.Test(req, int(20*time.Second/time.Millisecond))
	require.NoError(e.t, err, "%s %s", r.method, r.path)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	return resp.StatusCode, string(body)
}

// call requires the status and decodes the answer. pattern is the route as registered.
func (e *env) call(company, method, path, body string, want int) any {
	e.t.Helper()
	return e.with(request{method: method, path: path, body: body, company: company}, want)
}

func (e *env) with(r request, want int) any {
	e.t.Helper()
	status, body := e.send(r)
	require.Equal(e.t, want, status, "%s %s %s: %s", r.method, r.path, r.body, body)
	if status < 300 {
		e.called[r.method+" "+e.pattern(r.method, r.path)] = true
	}
	var out any
	_ = json.Unmarshal([]byte(body), &out)
	return out
}

// pattern finds the registered route a path belongs to.
func (e *env) pattern(method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	for _, route := range e.routes() {
		itsMethod, pattern, _ := strings.Cut(route, " ")
		itsParts := strings.Split(pattern, "/")
		if itsMethod != method || len(itsParts) != len(parts) {
			continue
		}
		same := true
		for i := range parts {
			same = same && (itsParts[i] == parts[i] || strings.HasPrefix(itsParts[i], ":"))
		}
		if same {
			return pattern
		}
	}
	e.t.Fatalf("no route for %s %s", method, path)
	return ""
}

// routes lists what the plugin answers to, fixed paths before the ones with parameters.
func (e *env) routes() []string {
	var fixed, open []string
	for _, r := range e.app.GetRoutes(true) {
		if r.Method == http.MethodHead {
			continue
		}
		route := r.Method + " " + strings.TrimSuffix(r.Path, "/")
		if strings.Contains(route, ":") {
			open = append(open, route)
		} else {
			fixed = append(fixed, route)
		}
	}
	return append(fixed, open...)
}

func field(m any, name string) string {
	value, _ := m.(map[string]any)[name].(string)
	return value
}

// signed is the header Pluggy sends with a webhook.
func signed(body string) map[string]string {
	at := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write([]byte(at + "." + body))
	return map[string]string{pluggy.SignatureHeader: "t=" + at + ",v1=" + hex.EncodeToString(mac.Sum(nil))}
}

func quoted(format string, args ...any) string { return fmt.Sprintf(format, args...) }
