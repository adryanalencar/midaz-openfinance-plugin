package query

import (
	"context"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// loansTimeout is longer than detailsTimeout: another service waits for the loans, not a screen.
const loansTimeout = 45 * time.Second

// LineView is a bank line for the services that follow the statement of every company.
type LineView struct {
	ID               string          `json:"id"`
	CompanyID        string          `json:"companyId"`
	ConnectionID     string          `json:"connectionId"`
	Bank             string          `json:"bank"`
	Type             string          `json:"type"`   // CREDIT or DEBIT
	Amount           decimal.Decimal `json:"amount"` // always positive
	Day              string          `json:"day"`    // YYYY-MM-DD
	Description      string          `json:"description"`
	CounterpartyName string          `json:"counterpartyName,omitempty"`
	PaymentType      string          `json:"paymentType,omitempty"`
	SyncedAt         time.Time       `json:"syncedAt"`
}

// ListLineChanges returns the lines ingested after a point, oldest first.
func (uc *OverviewUseCase) ListLineChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]LineView, error) {
	if uc.repo == nil {
		return nil, ErrStorageUnavailable
	}
	lines, err := uc.repo.ListLineChanges(ctx, since, afterID, limit)
	if err != nil {
		return nil, err
	}
	views := make([]LineView, 0, len(lines))
	for _, l := range lines {
		day := l.BookingDate
		if day.IsZero() {
			day = l.SyncedAt
		}
		view := LineView{ID: l.BankTransactionID, CompanyID: l.CompanyID, ConnectionID: l.ConnectionID, Bank: l.BankName, Type: domain.CreditDebitType(l.CreditDebit).Direction(),
			Amount: l.Amount.Abs(), Day: day.UTC().Format(time.DateOnly), SyncedAt: l.SyncedAt}
		if l.Transaction != nil {
			view.Description, view.CounterpartyName, view.PaymentType = l.Transaction.Description, l.Transaction.CounterpartyName, l.Transaction.PaymentType
		}
		views = append(views, view)
	}
	return views, nil
}

// LoanView is a credit contract and the company that owes it.
type LoanView struct {
	CompanyID string `json:"companyId"`
	domain.BankLoan
}

// ListLoans asks the banks for the credit contracts of a company, or of all of them without companyID. failed counts the
// authorizations that did not answer: many do not include loans.
func (uc *OverviewUseCase) ListLoans(ctx context.Context, companyID string) (loans []LoanView, failed int, err error) {
	conns, err := uc.connections(ctx, companyID)
	if err != nil {
		return nil, 0, err
	}
	loans = []LoanView{}
	provider, ok := uc.details.(domain.LoanProvider)
	if !ok {
		return loans, 0, nil
	}
	byConsent := map[string]domain.ConnectionOverview{}
	for _, c := range conns {
		if _, seen := byConsent[c.ConsentID]; !seen {
			byConsent[c.ConsentID] = c
		}
	}
	var mu sync.Mutex
	uc.forEachConsent(ctx, loansTimeout, conns, func(ctx context.Context, consentID string) error {
		found, err := provider.ListLoans(ctx, consentID)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			failed++
			return err
		}
		owner := byConsent[consentID]
		for _, l := range found {
			l.Bank = owner.BankName
			loans = append(loans, LoanView{CompanyID: owner.CompanyID, BankLoan: l})
		}
		return nil
	})
	return loans, failed, nil
}
