//go:build integration

package midaz

// Contract tests: raw HTTP against the real Midaz, documenting what it accepts
// and rejects. If one of these fails after a Midaz upgrade, the plugins'
// assumptions about Midaz must be revisited.

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestContract_AliasRules(t *testing.T) {
	l := NewLedger(t)

	t.Run("alias with underscore is accepted", func(t *testing.T) {
		r := l.CreateAccount(t, uniq("@acquirer_sumup"), "deposit", "")
		if r.Status != http.StatusCreated {
			t.Fatalf("want 201, got %s", r)
		}
	})

	t.Run("alias with slash is rejected (0096)", func(t *testing.T) {
		r := l.CreateAccount(t, "@acquirer/sumup", "deposit", "")
		if r.Status != http.StatusBadRequest || r.Code() != "0096" {
			t.Fatalf("want 400/0096, got %s", r)
		}
	})

	t.Run("creating an @external/ account is rejected", func(t *testing.T) {
		r := l.CreateAccount(t, "@external/BRL:universal", "external", "")
		if r.Status < 400 {
			t.Fatalf("Midaz accepted an @external/ account: %s", r)
		}
		t.Logf("Midaz answer: %s", r)
	})

	t.Run("type external is not creatable even without the prefix", func(t *testing.T) {
		r := l.CreateAccount(t, uniq("@clearing"), "external", "")
		if r.Status < 400 {
			t.Fatalf("Midaz accepted type=external: %s", r)
		}
		t.Logf("Midaz answer: %s", r)
	})

	t.Run("duplicate alias is rejected with 409", func(t *testing.T) {
		alias := uniq("@dup")
		l.MustAccount(t, alias, "deposit", "")
		r := l.CreateAccount(t, alias, "deposit", "")
		if r.Status != http.StatusConflict {
			t.Fatalf("want 409, got %s", r)
		}
	})
}

func TestContract_ExternalBRLIsAutoCreated(t *testing.T) {
	l := NewLedger(t)

	page := do(t, http.MethodGet, l.onb("/accounts?limit=100"), nil, nil)
	if page.Status != http.StatusOK {
		t.Fatalf("list accounts: %s", page)
	}
	items, _ := page.JSON(t)["items"].([]any)
	found := false
	for _, it := range items {
		m := it.(map[string]any)
		if m["alias"] == ExternalBRL && m["type"] == "external" {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s (type external) not found after creating the BRL asset: %s", ExternalBRL, page.Body)
	}

	// GET /accounts/alias/{alias} cannot address @external/BRL: the "/" is
	// either a path separator (route 404) or stays escaped (0085 not found).
	if r := l.AccountByAlias(t, ExternalBRL); r.Status != http.StatusNotFound {
		t.Errorf("GET /accounts/alias/%s: expected 404, got %s", ExternalBRL, r)
	}
	// The supported lookup is GET /accounts/external/{assetCode}.
	ext := do(t, http.MethodGet, l.onb("/accounts/external/BRL"), nil, nil)
	if ext.Status != http.StatusOK || ext.JSON(t)["alias"] != ExternalBRL {
		t.Fatalf("GET /accounts/external/BRL: %s", ext)
	}
}

func TestContract_ListAccountsIgnoresAliasQueryParam(t *testing.T) {
	l := NewLedger(t)
	r := do(t, http.MethodGet, l.onb("/accounts?alias=@does_not_exist"), nil, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("want 200 (filter is ignored), got %s", r)
	}
	// It returns the normal page, so a 200 here does NOT mean the alias exists.
	// Use GET /accounts/alias/{alias} (404 when missing) instead.
	missing := l.AccountByAlias(t, "@does_not_exist")
	if missing.Status != http.StatusNotFound {
		t.Fatalf("GET by alias of missing account: want 404, got %s", missing)
	}
}

func TestContract_SubAccountsWithParentAccountID(t *testing.T) {
	l := NewLedger(t)
	parentAlias := uniq("@receivables")
	parentID := l.MustAccount(t, parentAlias, "deposit", "")

	childAlias := uniq("@receivables_sumup")
	r := l.CreateAccount(t, childAlias, "deposit", parentID)
	if r.Status != http.StatusCreated {
		t.Fatalf("create sub-account: %s", r)
	}
	if got := r.JSON(t)["parentAccountId"]; got != parentID {
		t.Fatalf("parentAccountId: want %s, got %v", parentID, got)
	}

	got := l.AccountByAlias(t, childAlias)
	if got.Status != http.StatusOK || got.JSON(t)["parentAccountId"] != parentID {
		t.Fatalf("GET by alias does not return the parent: %s", got)
	}

	t.Run("unknown parent is rejected", func(t *testing.T) {
		r := l.CreateAccount(t, uniq("@orphan"), "deposit", uuid.NewString())
		if r.Status < 400 {
			t.Fatalf("Midaz accepted an unknown parent: %s", r)
		}
		t.Logf("Midaz answer: %s", r)
	})

	t.Run("sub-account moves money independently of the parent", func(t *testing.T) {
		l.Fund(t, childAlias, "50.00")
		l.AssertBalance(t, childAlias, "50", "0")
		l.AssertBalance(t, parentAlias, "0", "0")
	})
}

func TestContract_PostingFromExternalBRL(t *testing.T) {
	l := NewLedger(t)
	acc := uniq("@bank_itau")
	l.MustAccount(t, acc, "deposit", "")

	r := l.PostTx(t, txBody("123.45", false,
		[]map[string]any{leg(ExternalBRL, "123.45", nil)},
		[]map[string]any{leg(acc, "123.45", nil)},
		map[string]any{"origin": "integration"}), nil)
	if r.Status != http.StatusCreated {
		t.Fatalf("post from %s: %s", ExternalBRL, r)
	}
	l.AssertBalance(t, acc, "123.45", "0")
	l.AssertBalance(t, ExternalBRL, "-123.45", "0")

	t.Run("send.value in cents with scale is rejected (value mismatch)", func(t *testing.T) {
		// This is the payload shape the plugins currently build:
		// send.value = 12345 (cents) + "scale": 2, legs in reais.
		body := txBody("123.45", false,
			[]map[string]any{leg(ExternalBRL, "123.45", nil)},
			[]map[string]any{leg(acc, "123.45", nil)}, nil)
		send := body["send"].(map[string]any)
		send["value"] = 12345
		send["scale"] = 2
		r := l.PostTx(t, body, nil)
		if r.Status == http.StatusCreated {
			t.Fatalf("Midaz accepted send.value in cents: %s", r)
		}
		t.Logf("Midaz answer: %s", r)
	})
}

func TestContract_PendingThenCommit(t *testing.T) {
	l := NewLedger(t)
	src := uniq("@receivables_sumup")
	dst := uniq("@bank_itau")
	l.MustAccount(t, src, "deposit", "")
	l.MustAccount(t, dst, "deposit", "")
	l.Fund(t, src, "100.00")

	r := l.PostTx(t, txBody("40.00", true,
		[]map[string]any{leg(src, "40.00", nil)},
		[]map[string]any{leg(dst, "40.00", nil)}, nil), nil)
	if r.Status != http.StatusCreated {
		t.Fatalf("pending tx: %s", r)
	}
	tx := r.JSON(t)
	if st, _ := tx["status"].(map[string]any); st["code"] != "PENDING" {
		t.Fatalf("want status PENDING, got %v", tx["status"])
	}
	txID := tx["id"].(string)

	// While pending: amount is on hold at the source, nothing credited yet.
	l.AssertBalance(t, src, "60", "40")
	l.AssertBalance(t, dst, "0", "0")

	c := do(t, http.MethodPost, l.trx("/transactions/"+txID+"/commit"), map[string]any{}, nil)
	if c.Status != http.StatusCreated && c.Status != http.StatusOK {
		t.Fatalf("commit: %s", c)
	}
	l.AssertBalance(t, src, "60", "0")
	l.AssertBalance(t, dst, "40", "0")

	t.Run("second commit is rejected", func(t *testing.T) {
		// 422 / 0099, NOT 409: clients that treat only 409 as "already
		// committed" will surface this as an error on retries.
		again := do(t, http.MethodPost, l.trx("/transactions/"+txID+"/commit"), map[string]any{}, nil)
		if again.Status != http.StatusUnprocessableEntity || again.Code() != "0099" {
			t.Fatalf("second commit: want 422/0099, got %s", again)
		}
	})

	t.Run("pending from @external/BRL is rejected", func(t *testing.T) {
		r := l.PostTx(t, txBody("10.00", true,
			[]map[string]any{leg(ExternalBRL, "10.00", nil)},
			[]map[string]any{leg(dst, "10.00", nil)}, nil), nil)
		t.Logf("pending from %s -> %s", ExternalBRL, r)
		if r.Status == http.StatusCreated {
			t.Fatalf("Midaz accepted a pending debit from an external account")
		}
	})

	t.Run("cancel releases the hold", func(t *testing.T) {
		r := l.PostTx(t, txBody("10.00", true,
			[]map[string]any{leg(src, "10.00", nil)},
			[]map[string]any{leg(dst, "10.00", nil)}, nil), nil)
		if r.Status != http.StatusCreated {
			t.Fatalf("pending tx: %s", r)
		}
		id := r.JSON(t)["id"].(string)
		l.AssertBalance(t, src, "50", "10")
		c := do(t, http.MethodPost, l.trx("/transactions/"+id+"/cancel"), map[string]any{}, nil)
		if c.Status != http.StatusCreated && c.Status != http.StatusOK {
			t.Fatalf("cancel: %s", c)
		}
		l.AssertBalance(t, src, "60", "0")
	})
}

func TestContract_Idempotency(t *testing.T) {
	l := NewLedger(t)
	acc := uniq("@bank_itau")
	l.MustAccount(t, acc, "deposit", "")

	body := func(v string) map[string]any {
		return txBody(v, false,
			[]map[string]any{leg(ExternalBRL, v, nil)},
			[]map[string]any{leg(acc, v, nil)}, nil)
	}

	key := "arcv-it-" + uuid.NewString()
	h := map[string]string{"X-Idempotency": key}

	first := l.PostTx(t, body("10.00"), h)
	if first.Status != http.StatusCreated {
		t.Fatalf("first post: %s", first)
	}
	firstID := first.JSON(t)["id"]

	t.Run("same key + same body replays the same transaction", func(t *testing.T) {
		var second apiResp
		// The first request stores the result asynchronously; retry while
		// Midaz says the key is still being processed.
		for i := 0; i < 20; i++ {
			second = l.PostTx(t, body("10.00"), h)
			if second.Code() != "0084" {
				break
			}
		}
		if second.Status != http.StatusCreated && second.Status != http.StatusOK {
			t.Fatalf("replay: %s", second)
		}
		if second.Headers.Get("X-Idempotency-Replayed") != "true" {
			t.Fatalf("want X-Idempotency-Replayed: true, got %q (%s)", second.Headers.Get("X-Idempotency-Replayed"), second)
		}
		if second.JSON(t)["id"] != firstID {
			t.Fatalf("replay returned another transaction: %v vs %v", second.JSON(t)["id"], firstID)
		}
		l.AssertBalance(t, acc, "10", "0")
	})

	t.Run("same key + different body", func(t *testing.T) {
		// Midaz does NOT reject a reused key with another body: it replays the
		// ORIGINAL transaction. The new body is silently dropped.
		r := l.PostTx(t, body("99.00"), h)
		if r.Headers.Get("X-Idempotency-Replayed") != "true" || r.JSON(t)["id"] != firstID {
			t.Fatalf("expected replay of the original tx, got %s", r)
		}
		l.AssertBalance(t, acc, "10", "0")
	})

	t.Run("no key: identical body is still deduplicated by payload hash", func(t *testing.T) {
		b := body("7.00")
		b["description"] = "no-key " + uuid.NewString()
		r1 := l.PostTx(t, b, nil)
		if r1.Status != http.StatusCreated {
			t.Fatalf("first: %s", r1)
		}
		r2 := l.PostTx(t, b, nil)
		// Without X-Idempotency Midaz uses the payload hash as the key (TTL
		// default). Two legitimately different deposits with identical
		// payloads would be merged: every posting must carry a unique field
		// (e.g. metadata with the source transaction id) or an explicit key.
		if r2.Headers.Get("X-Idempotency-Replayed") != "true" || r2.JSON(t)["id"] != r1.JSON(t)["id"] {
			t.Fatalf("expected payload-hash replay, got %s", r2)
		}
		l.AssertBalance(t, acc, "17", "0")
	})

	t.Run("field code is NOT an idempotency key", func(t *testing.T) {
		b1 := body("1.00")
		b1["code"] = "SAME-CODE"
		b2 := body("1.00")
		b2["code"] = "SAME-CODE"
		b2["description"] = "different description"
		r1 := l.PostTx(t, b1, nil)
		r2 := l.PostTx(t, b2, nil)
		if r1.Status != http.StatusCreated || r2.Status != http.StatusCreated {
			t.Fatalf("posts with same code: %s / %s", r1, r2)
		}
		if r1.JSON(t)["id"] == r2.JSON(t)["id"] {
			t.Fatalf("same code was deduplicated (unexpected)")
		}
	})
}

// TestContract_SettlementNto1 checks the N:1 settlement rule: one transaction
// whose source repeats the SAME account N times (one leg per receivable, each
// with its own metadata) and a single destination.
func TestContract_SettlementNto1(t *testing.T) {
	l := NewLedger(t)
	recv := uniq("@receivables_sumup")
	bank := uniq("@bank_itau")
	fee := uniq("@fees_sumup")
	l.MustAccount(t, recv, "deposit", "")
	l.MustAccount(t, bank, "deposit", "")
	l.MustAccount(t, fee, "deposit", "")
	l.Fund(t, recv, "100.00")

	from := []map[string]any{
		leg(recv, "10.00", map[string]any{"receivable_id": "R1", "nsu": "111"}),
		leg(recv, "20.00", map[string]any{"receivable_id": "R2", "nsu": "222"}),
		leg(recv, "30.00", map[string]any{"receivable_id": "R3", "nsu": "333"}),
	}

	t.Run("N legs of same account -> 1 destination", func(t *testing.T) {
		r := l.PostTx(t, txBody("60.00", false, from,
			[]map[string]any{leg(bank, "60.00", nil)},
			map[string]any{"settlement_id": "S1"}), nil)
		if r.Status != http.StatusCreated {
			t.Fatalf("N:1 rejected by Midaz: %s", r)
		}
		txID := r.JSON(t)["id"].(string)

		l.AssertBalance(t, recv, "40", "0")
		l.AssertBalance(t, bank, "60", "0")

		ops := l.Operations(t, txID)
		debits := 0
		seen := map[string]bool{}
		for _, op := range ops {
			if op["accountAlias"] == recv && op["type"] == "DEBIT" {
				debits++
				if md, ok := op["metadata"].(map[string]any); ok {
					seen[md["receivable_id"].(string)] = true
				}
			}
		}
		t.Logf("operations: %d total, %d debits on %s, metadata per leg: %v", len(ops), debits, recv, seen)
		if debits != 3 {
			t.Errorf("want 3 debit operations on %s, got %d", recv, debits)
		}
		for _, id := range []string{"R1", "R2", "R3"} {
			if !seen[id] {
				t.Errorf("metadata of leg %s was not kept on its operation", id)
			}
		}
	})

	t.Run("N legs -> net to bank + fee (deduction)", func(t *testing.T) {
		r := l.PostTx(t, txBody("30.00", false,
			[]map[string]any{
				leg(recv, "12.00", map[string]any{"receivable_id": "R4"}),
				leg(recv, "18.00", map[string]any{"receivable_id": "R5"}),
			},
			[]map[string]any{leg(bank, "29.10", nil), leg(fee, "0.90", nil)}, nil), nil)
		if r.Status != http.StatusCreated {
			t.Fatalf("N:2 rejected by Midaz: %s", r)
		}
		l.AssertBalance(t, recv, "10", "0")
		l.AssertBalance(t, bank, "89.1", "0")
		l.AssertBalance(t, fee, "0.9", "0")
	})

	t.Run("N legs as pending then commit", func(t *testing.T) {
		r := l.PostTx(t, txBody("6.00", true,
			[]map[string]any{
				leg(recv, "1.00", map[string]any{"receivable_id": "R6"}),
				leg(recv, "2.00", map[string]any{"receivable_id": "R7"}),
				leg(recv, "3.00", map[string]any{"receivable_id": "R8"}),
			},
			[]map[string]any{leg(bank, "6.00", nil)}, nil), nil)
		if r.Status != http.StatusCreated {
			t.Fatalf("pending N:1 rejected: %s", r)
		}
		l.AssertBalance(t, recv, "4", "6")
		id := r.JSON(t)["id"].(string)
		c := do(t, http.MethodPost, l.trx("/transactions/"+id+"/commit"), map[string]any{}, nil)
		if c.Status != http.StatusCreated && c.Status != http.StatusOK {
			t.Fatalf("commit N:1: %s", c)
		}
		l.AssertBalance(t, recv, "4", "0")
		l.AssertBalance(t, bank, "95.1", "0")
	})

	t.Run("legs not summing to send.value are rejected", func(t *testing.T) {
		r := l.PostTx(t, txBody("5.00", false,
			[]map[string]any{
				leg(recv, "1.00", map[string]any{"receivable_id": "R9"}),
				leg(recv, "1.00", map[string]any{"receivable_id": "R10"}),
			},
			[]map[string]any{leg(bank, "5.00", nil)}, nil), nil)
		if r.Status == http.StatusCreated {
			t.Fatalf("Midaz accepted legs that do not sum to send.value")
		}
		t.Logf("Midaz answer: %s", r)
		l.AssertBalance(t, recv, "4", "0")
	})
}
