package query

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// This file reads the statement from Midaz, the source of truth for what moved. The database of the plugin only tells
// which account belongs to whom and where the reconciliation of a line stands.

// ErrLineNotFound is returned for a line that is not in the statement of the account.
var ErrLineNotFound = errors.New("bank line not found")

const (
	defaultStatementLimit = 100
	maxStatementLimit     = 500
	ledgerConcurrency     = 5
)

// firstDay is before any line: no bank gives a statement from so long ago.
var firstDay = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// StatementView is a line of the statement of a bank account.
type StatementView struct {
	ID                 string          `json:"id"`
	CompanyID          string          `json:"companyId,omitempty"`
	ConnectionID       string          `json:"connectionId"`
	Bank               string          `json:"bank"`
	Description        string          `json:"description"`
	CounterpartyName   string          `json:"counterpartyName,omitempty"` // who sent a credit or received a debit
	PaymentType        string          `json:"paymentType,omitempty"`      // PIX, TED, BOLETO...
	Type               string          `json:"type"`                       // CREDIT or DEBIT
	Amount             decimal.Decimal `json:"amount"`                     // always positive, see Type
	Day                string          `json:"day"`                        // YYYY-MM-DD
	BookingDate        time.Time       `json:"bookingDateTime"`
	Opening            bool            `json:"opening,omitempty"` // what the account already had, not money that came in
	MidazTransactionID string          `json:"midazTransactionId"`
	SyncedAt           *time.Time      `json:"syncedAt,omitempty"` // when it arrived; only for the internal services
}

// TransactionView is a line of the statement and where its reconciliation stands.
type TransactionView struct {
	StatementView
	Status             string `json:"status,omitempty"`
	ReconciliationFlag bool   `json:"reconciliationFlag"`
}

// Statement returns every line of the filter, newest first, with when each one arrived. Limit and Offset are ignored.
func (uc *OverviewUseCase) Statement(ctx context.Context, filter domain.StatementFilter) ([]StatementView, error) {
	lines, err := uc.statement(ctx, filter)
	if err != nil {
		return nil, err
	}
	records, err := uc.records(ctx, lines)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		if record, ok := records[lines[i].ID]; ok {
			lines[i].SyncedAt = &record.SyncedAt
		}
	}
	return lines, nil
}

// records returns, by bank id, what the plugin keeps of the lines.
func (uc *OverviewUseCase) records(ctx context.Context, lines []StatementView) (map[string]domain.ProcessedTransaction, error) {
	ids := make([]string, 0, len(lines))
	for _, l := range lines {
		ids = append(ids, l.ID)
	}
	return uc.repo.FindLines(ctx, ids)
}

func (uc *OverviewUseCase) statement(ctx context.Context, filter domain.StatementFilter) ([]StatementView, error) {
	conns, err := uc.connections(ctx, filter.CompanyID)
	if err != nil {
		return nil, err
	}
	from, to := firstDay, uc.now().UTC()
	wanted := func(string) bool { return true }
	if filter.From != nil || filter.To != nil {
		first, last := "", "9999"
		if filter.From != nil {
			first, from = filter.From.Format(time.DateOnly), latest(from, *filter.From)
		}
		if filter.To != nil {
			last, to = filter.To.Format(time.DateOnly), earliest(to, *filter.To)
		}
		wanted = func(day string) bool { return day >= first && day <= last }
	}
	from = earliest(from, to)

	found := make([][]StatementView, len(conns))
	errs := make([]error, len(conns))
	var wg sync.WaitGroup
	slots := make(chan struct{}, ledgerConcurrency)
	for i, c := range conns {
		if filter.ConnectionID != "" && c.ID != filter.ConnectionID {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			// A line dated ahead of the clock of Midaz is posted with the time it arrived: a day more on each side finds it.
			lines, err := uc.ledger.ListBankLines(ctx, c.MidazAccountAlias, from.AddDate(0, 0, -1), to.AddDate(0, 0, 1))
			if err != nil {
				errs[i] = fmt.Errorf("%w: %w", ErrLedgerUnavailable, err)
				return
			}
			for _, l := range lines {
				if v := statementView(c, l); wanted(v.Day) && matches(v, filter) {
					found[i] = append(found[i], v)
				}
			}
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil { // a part of the money would look like the whole of it
		return nil, err
	}
	all := slices.Concat(found...)
	slices.SortFunc(all, func(a, b StatementView) int {
		return cmp.Or(b.BookingDate.Compare(a.BookingDate), cmp.Compare(b.ID, a.ID))
	})
	if all == nil {
		all = []StatementView{}
	}
	return all, nil
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func statementView(c domain.ConnectionOverview, l domain.LedgerLine) StatementView {
	return StatementView{ID: l.BankTransactionID, CompanyID: c.CompanyID, ConnectionID: c.ID, Bank: c.BankName, Description: l.Description,
		CounterpartyName: l.CounterpartyName, PaymentType: l.PaymentType, Type: l.Direction, Amount: l.Amount, Day: l.BookedAt.UTC().Format(time.DateOnly),
		BookingDate: l.BookedAt.UTC(), Opening: strings.HasPrefix(l.BankTransactionID, domain.OpeningBalancePrefix), MidazTransactionID: l.MidazTransactionID}
}

func matches(v StatementView, f domain.StatementFilter) bool {
	return (f.Direction == "" || v.Type == f.Direction) &&
		strings.Contains(strings.ToLower(v.Description+"\n"+v.CounterpartyName), strings.ToLower(f.Search))
}

// Line returns one line of the statement by the id of the bank.
func (uc *OverviewUseCase) Line(ctx context.Context, id string) (*StatementView, error) {
	if uc.repo == nil {
		return nil, ErrStorageUnavailable
	}
	known, err := uc.repo.FindLines(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	record, ok := known[id]
	if !ok {
		return nil, ErrLineNotFound
	}
	filter := domain.StatementFilter{ConnectionID: record.ConnectionID}
	if day := record.BookingDate.UTC(); !record.BookingDate.IsZero() {
		filter.From, filter.To = &day, &day
	}
	lines, err := uc.Statement(ctx, filter)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		if lines[i].ID == id {
			return &lines[i], nil
		}
	}
	return nil, ErrLineNotFound
}

// ListTransactions returns one page of the statement, newest first, and the totals of the filter.
func (uc *OverviewUseCase) ListTransactions(ctx context.Context, filter domain.StatementFilter) ([]TransactionView, *domain.StatementTotals, error) {
	lines, err := uc.statement(ctx, filter)
	if err != nil {
		return nil, nil, err
	}
	totals := &domain.StatementTotals{Count: len(lines)}
	for _, l := range lines {
		switch {
		case l.Type == domain.DirectionDebit:
			totals.Debit = totals.Debit.Add(l.Amount)
		case !l.Opening:
			totals.Credit = totals.Credit.Add(l.Amount)
		}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultStatementLimit
	}
	lines = lines[min(max(filter.Offset, 0), len(lines)):]
	lines = lines[:min(limit, maxStatementLimit, len(lines))]

	records, err := uc.records(ctx, lines)
	if err != nil {
		return nil, nil, err
	}
	views := make([]TransactionView, 0, len(lines))
	for _, l := range lines {
		record := records[l.ID]
		views = append(views, TransactionView{StatementView: l, Status: record.Status, ReconciliationFlag: record.IsCardReconciliation()})
	}
	return views, totals, nil
}
