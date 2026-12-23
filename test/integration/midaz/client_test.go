//go:build integration

package midaz

// Client tests: run the plugin's real Midaz client (internal/adapters/http/out/midaz)
// against the real Midaz, in the new pattern (single @external/BRL, "_" in
// aliases). A failure here is a bug in the client, not in the test.

import (
	"context"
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

// TestClient_PostHeldDepositFromReceivables covers the reconciler path: a held deposit is
// posted with the receivables account as counterpart instead of @external/BRL.
func TestClient_PostHeldDepositFromReceivables(t *testing.T) {
	l := NewLedger(t)
	c := newClient(l)
	bank, recv := uniq("@bank_itau"), uniq("@receivables_sumup")
	l.MustAccount(t, bank, "deposit", "")
	l.MustAccount(t, recv, "deposit", "")
	l.Fund(t, recv, "100.00")

	if err := c.PostDoubleEntryTransaction(context.Background(), bankTx(domain.CreditDebitCredit, "40.00"), bank, recv); err != nil {
		t.Fatalf("held deposit from receivables: %v", err)
	}
	l.AssertBalance(t, bank, "40", "0")
	l.AssertBalance(t, recv, "60", "0")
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
