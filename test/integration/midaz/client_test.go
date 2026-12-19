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
		Provider:                  "openfinance",
		MidazOnboardingURL:        onboardingURL(),
		MidazTransactionURL:       transactionURL(),
		MidazOrganizationID:       l.OrgID,
		MidazLedgerID:             l.LedgerID,
		MidazClearingAccountAlias: ExternalBRL,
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

func TestClient_EnsureClearingAccountIsNoOpForExternalBRL(t *testing.T) {
	l := NewLedger(t)
	if err := newClient(l).EnsureClearingAccount(context.Background()); err != nil {
		t.Fatalf("EnsureClearingAccount with %s: %v", ExternalBRL, err)
	}
}

func TestClient_EnsureClearingAccountDoesNotTrustListFilter(t *testing.T) {
	// With a missing, non-external alias the client must notice it is missing.
	// GET /accounts?alias= ignores the filter and always answers 200, so the
	// current check reports any alias as present.
	l := NewLedger(t)
	alias := uniq("@clearing_missing")
	c := midazout.NewMidazClient(&bootstrap.Config{
		MidazOnboardingURL:        onboardingURL(),
		MidazTransactionURL:       transactionURL(),
		MidazOrganizationID:       l.OrgID,
		MidazLedgerID:             l.LedgerID,
		MidazClearingAccountAlias: alias,
	})
	_ = c.EnsureClearingAccount(context.Background())
	if r := l.AccountByAlias(t, alias); r.Status != 200 {
		t.Fatalf("EnsureClearingAccount did not create the missing account %s (%s)", alias, r)
	}
}

func TestClient_ListExternalAccountsFindsExternalBRL(t *testing.T) {
	l := NewLedger(t)
	accs, err := newClient(l).ListExternalAccounts(context.Background())
	if err != nil {
		t.Fatalf("ListExternalAccounts: %v", err)
	}
	for _, a := range accs {
		if a.Alias == ExternalBRL {
			return
		}
	}
	t.Fatalf("%s not in %+v", ExternalBRL, accs)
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
