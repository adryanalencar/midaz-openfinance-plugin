package testutil

import (
	"context"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Statement is a domain.LedgerStatement with the lines of each account alias.
type Statement map[string][]domain.LedgerLine

func (s Statement) ListBankLines(_ context.Context, alias string, from, to time.Time) ([]domain.LedgerLine, error) {
	var out []domain.LedgerLine
	for _, l := range s[alias] {
		if day := l.BookedAt.Format(time.DateOnly); day >= from.Format(time.DateOnly) && day <= to.Format(time.DateOnly) {
			out = append(out, l)
		}
	}
	return out, nil
}
