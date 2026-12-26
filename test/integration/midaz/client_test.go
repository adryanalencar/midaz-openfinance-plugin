//go:build integration

package midaz

// Client tests: run the plugin's real Midaz client (internal/adapters/http/out/midaz)
// against the real Midaz, in the new pattern (single @external/BRL, "_" in
// aliases). A failure here is a bug in the client, not in the test.

import (
	"context"
	"strings"
	"testing"
	"time"

	midazout "github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

func newClient(l Ledger) *midazout.Client {
	return midazout.NewMidazClient(&bootstrap.Config{
		Provider:            "openfinance",
		MidazOnboardingURL:  onboardingURL(),
		MidazTransactionURL: transactionURL(),
		MidazOrganizationID: l.OrgID,
		MidazLedgerID:       l.LedgerID,
	})
}

func bankTx(kind domain.CreditDebitType, value string) domain.BankTransaction {
	now := time.Now().UTC()
	return domain.BankTransaction{
		ID:              uuid.NewString(),
		Amount:          decimal.RequireFromString(value),
		CreditDebitType: kind,
		Description:     "PIX recebido",
		PaymentType:     "PIX",
		Currency:        "BRL",
		TransactionDate: now,
		BookingDateTime: now,
	}
}

func TestClient_PostInflowAndOutflow(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	bank := uniq("@bank_itau")
	l.MustAccount(t, bank, "deposit", "")

	if err := c.PostDoubleEntryTransaction(context.Background(), bankTx(domain.CreditDebitCredit, "250.00"), bank); err != nil {
		t.Fatalf("inflow (CREDITO): %v", err)
	}
	l.AssertBalance(t, bank, "250", "0")

	if err := c.PostDoubleEntryTransaction(context.Background(), bankTx(domain.CreditDebitDebit, "80.00"), bank); err != nil {
		t.Fatalf("outflow (DEBITO): %v", err)
	}
	l.AssertBalance(t, bank, "170", "0")
	l.AssertBalance(t, ExternalBRL, "-170", "0")
}

func TestClient_PostRetryDoesNotDoublePost(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	bank := uniq("@bank_itau")
	l.MustAccount(t, bank, "deposit", "")

	tx := bankTx(domain.CreditDebitCredit, "30.00")
	for i := 0; i < 2; i++ {
		if err := c.PostDoubleEntryTransaction(context.Background(), tx, bank); err != nil {
			t.Fatalf("post #%d: %v", i+1, err)
		}
	}
	l.AssertBalance(t, bank, "30", "0")

	t.Run("two different deposits with the same amount are both posted", func(t *testing.T) {
		if err := c.PostDoubleEntryTransaction(context.Background(), bankTx(domain.CreditDebitCredit, "30.00"), bank); err != nil {
			t.Fatalf("second deposit: %v", err)
		}
		l.AssertBalance(t, bank, "60", "0")
	})
}

// TestClient_ListMotherAccountsFiltersByMetadata checks that the metadata filter used by
// ListMotherAccounts is honoured by Midaz (GET /accounts?alias= is silently ignored, so a
// query-string filter must be proven, not assumed).
func TestClient_ListMotherAccountsFiltersByMetadata(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	ctx := context.Background()

	mother, other := uniq("@mother"), uniq("@other")
	for _, in := range []struct {
		alias string
		role  string
	}{{mother, midazout.RoleMotherAccount}, {other, midazout.RoleOpenFinanceAccount}} {
		alias := in.alias
		if _, err := c.CreateAccount(ctx, &midazout.CreateAccountInput{
			Name: alias, AssetCode: "BRL", Alias: &alias, Type: "deposit",
			Metadata: map[string]any{midazout.MetadataRole: in.role},
		}); err != nil {
			t.Fatalf("create %s: %v", alias, err)
		}
	}

	accs, err := c.ListMotherAccounts(ctx, "")
	if err != nil {
		t.Fatalf("ListMotherAccounts: %v", err)
	}
	found := false
	for _, a := range accs {
		if a.Alias != nil && *a.Alias == mother {
			found = true
		}
		if a.Alias != nil && (*a.Alias == other || *a.Alias == ExternalBRL) {
			t.Fatalf("metadata filter ignored: %s returned as mother account (%d items)", *a.Alias, len(accs))
		}
	}
	if !found {
		t.Fatalf("mother account %s not listed: %+v", mother, accs)
	}
}

// TestClient_StatementComesFromMidaz is what makes Midaz the source of truth of the statement: a line keeps the date and the
// words of the bank, whatever the day it was imported.
func TestClient_StatementComesFromMidaz(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	ctx := context.Background()
	bank, other := uniq("@bank_itau"), uniq("@bank_sicredi")
	l.MustAccount(t, bank, "deposit", "")
	l.MustAccount(t, other, "deposit", "")

	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 30, 0, 0, time.UTC) }
	old := func(kind domain.CreditDebitType, value string, when time.Time) domain.BankTransaction {
		tx := bankTx(kind, value)
		tx.BookingDateTime = when
		return tx
	}
	first := old(domain.CreditDebitCredit, "250.00", at(10, 0))
	first.CounterpartyName, first.Description = "Maria", strings.Repeat("ç", 300)
	last := old(domain.CreditDebitDebit, "80.10", at(12, 23))
	future := old(domain.CreditDebitCredit, "1.00", time.Now().Add(3*time.Hour))
	for _, tx := range []domain.BankTransaction{first, last, future} {
		if err := c.PostDoubleEntryTransaction(ctx, tx, bank); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.PostDoubleEntryTransaction(ctx, old(domain.CreditDebitCredit, "9.00", at(11, 0)), other); err != nil {
		t.Fatal(err)
	}

	list := func(from, to time.Time, want int) map[string]domain.LedgerLine {
		t.Helper()
		out := map[string]domain.LedgerLine{}
		for i := 0; i < 40; i++ { // Midaz writes the operations after it answers
			lines, err := c.ListBankLines(ctx, bank, from, to)
			if err != nil {
				t.Fatal(err)
			}
			out = map[string]domain.LedgerLine{}
			for _, line := range lines {
				out[line.BankTransactionID] = line
			}
			if len(lines) == want {
				return out
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("%v to %v: %d lines, want %d: %+v", from, to, len(out), want, out)
		return nil
	}
	march := list(at(1, 0), at(31, 0), 2)
	got := march[first.ID]
	if got.Direction != domain.DirectionCredit || !got.Amount.Equal(first.Amount) || !got.BookedAt.Equal(first.BookingDateTime) || got.CounterpartyName != "Maria" ||
		got.PaymentType != "PIX" || got.Description != strings.Repeat("ç", 256) || got.MidazTransactionID == "" {
		t.Fatalf("line changed on the way: %+v", got)
	}
	if got = march[last.ID]; got.Direction != domain.DirectionDebit || !got.Amount.Equal(last.Amount) || !got.BookedAt.Equal(last.BookingDateTime) {
		t.Fatalf("line changed on the way: %+v", got)
	}
	list(at(10, 0), at(11, 0), 1)
	list(at(12, 0), at(12, 0), 1) // both days are included, to the last minute
	today := list(time.Now().AddDate(0, 0, -1), time.Now().AddDate(0, 0, 1), 1)
	if got = today[future.ID]; got.BookedAt.Unix() != future.BookingDateTime.Unix() {
		t.Fatalf("a line dated ahead of Midaz keeps the date of the bank: %+v", got)
	}

	t.Run("more lines than Midaz lists at once", func(t *testing.T) {
		for i := 0; i < 120; i++ {
			if err := c.PostDoubleEntryTransaction(ctx, old(domain.CreditDebitCredit, "1.00", at(20, 0)), bank); err != nil {
				t.Fatal(err)
			}
		}
		list(at(20, 0), at(20, 0), 120)
	})
}

// Ownership is checked on the metadata, which Midaz omits from GET /accounts/alias/{alias}.
func TestClient_GetAccountByAliasBringsMetadata(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	ctx := context.Background()

	alias, company := uniq("@mother"), uuid.NewString()
	if _, err := c.CreateAccount(ctx, &midazout.CreateAccountInput{
		Name: "Mother", AssetCode: "BRL", Alias: &alias, Type: "deposit",
		Metadata: map[string]any{midazout.MetadataCompanyID: company},
	}); err != nil {
		t.Fatal(err)
	}

	acc, err := c.GetAccountByAlias(ctx, alias)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Metadata[midazout.MetadataCompanyID] != company {
		t.Fatalf("company missing from metadata: %v", acc.Metadata)
	}
}
