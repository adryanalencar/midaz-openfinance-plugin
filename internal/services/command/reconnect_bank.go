package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// Disconnect ends a connection and withdraws the bank authorization, unless another connected account
// depends on it. The lines already ingested stay, and those awaiting reconciliation can still be reconciled.
func (uc *CreatePluggyConnectionUseCase) Disconnect(ctx context.Context, conn *domain.BankConnection) error {
	if conn.Status == domain.ConnectionClosed {
		return nil
	}
	if conn.Status != domain.ConnectionDisconnected {
		shared, err := uc.storageRepo.IsConsentShared(ctx, conn.ConsentID, conn.ID)
		if err != nil {
			return fmt.Errorf("failed to look up the other accounts of Pluggy item %s: %w", conn.ConsentID, err)
		}
		if !shared {
			if err := uc.pluggyClient.DeleteItem(ctx, conn.ConsentID); err != nil {
				return err
			}
		}
	}
	if err := uc.storageRepo.UpdateConnectionStatus(ctx, conn.ID, domain.ConnectionClosed); err != nil {
		return fmt.Errorf("failed to close connection %s: %w", conn.ID, err)
	}
	return nil
}

// findEnded returns the ended connection of the same bank account, or nil. The provider gives new IDs to
// an account connected again, so it is recognised by the bank, branch and number.
func (uc *CreatePluggyConnectionUseCase) findEnded(ctx context.Context, companyID, bankName string, account *domain.BankAccount) (*domain.BankConnection, error) {
	if account.Number == "" {
		return nil, nil
	}
	ended, err := uc.storageRepo.ListOverConnections(ctx, companyID)
	if err != nil {
		return nil, fmt.Errorf("failed to list ended connections: %w", err)
	}
	for i := range ended {
		if ended[i].BankCompe != bankName {
			continue
		}
		acc, err := uc.midazClient.GetAccountByAlias(ctx, ended[i].MidazAccountAlias)
		if errors.Is(err, midaz.ErrAccountNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("failed to load account %s: %w", ended[i].MidazAccountAlias, err)
		}
		if sameBankAccount(acc, account) {
			return &ended[i], nil
		}
	}
	return nil, nil
}

// reopen resumes an ended connection where it stopped: same Midaz account, no second opening balance,
// and the lines ingested before are not ingested again under their new IDs.
func (uc *CreatePluggyConnectionUseCase) reopen(ctx context.Context, conn *domain.BankConnection, item *pluggy.PluggyItem, account *domain.BankAccount) (*CreatePluggyConnectionResult, error) {
	var repeated []string
	if account.ID != conn.BankAccountID {
		// A line the bank has not sent yet would not be recognised, and would be posted twice later.
		if err := refuseWhileSyncing(item); err != nil {
			return nil, err
		}
		ingested, err := uc.storageRepo.ListIngestedLines(ctx, conn.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the lines of connection %s: %w", conn.ID, err)
		}
		if conn.OpeningAt == nil { // what is older than the first import stays out
			conn.OpeningAt = firstDay(ingested)
		}
		if len(ingested) > 0 {
			page, err := uc.pluggyClient.FetchTransactions(ctx, account.ID, *firstDay(ingested), time.Now().UTC(), 1, 0)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch the lines of Pluggy account %s: %w", account.ID, err)
			}
			repeated = repeatedLines(ingested, page.Transactions)
		}
	}

	mother, err := uc.midazClient.GetAccountByID(ctx, conn.MotherAccountID)
	if err != nil {
		return nil, fmt.Errorf("failed to load mother account %s: %w", conn.MotherAccountID, err)
	}
	subAccount, err := uc.midazClient.GetAccountByAlias(ctx, conn.MidazAccountAlias)
	if err != nil {
		return nil, fmt.Errorf("failed to load account %s: %w", conn.MidazAccountAlias, err)
	}

	conn.BankAccountID = account.ID
	conn.ConsentID = item.ID
	conn.Status = connectionStatus(item.Status)
	if err := uc.storageRepo.ReopenConnection(ctx, conn, repeated); err != nil {
		return nil, fmt.Errorf("failed to reopen connection %s: %w", conn.ID, err)
	}
	return &CreatePluggyConnectionResult{Connection: conn, MotherAccount: mother, SubAccount: subAccount}, nil
}

// lineKey is what a line keeps when the provider gives it another ID. The description may change.
type lineKey struct{ day, direction, amount string }

func newLineKey(at time.Time, direction string, amount decimal.Decimal) lineKey {
	return lineKey{at.UTC().Format(time.DateOnly), direction, amount.StringFixed(2)}
}

// repeatedLines returns the IDs of the fetched lines that were already ingested. Equal lines of the same
// day are matched one to one, so that a third one is still new.
func repeatedLines(ingested []domain.ProcessedTransaction, fetched []domain.BankTransaction) []string {
	known := map[lineKey]int{}
	for _, tx := range ingested {
		known[newLineKey(tx.BookingDate, tx.CreditDebit, tx.Amount)]++
	}
	var ids []string
	for _, tx := range fetched {
		key := newLineKey(tx.BookingDateTime, string(tx.CreditDebitType), tx.Amount)
		if !tx.Pending && known[key] > 0 {
			known[key]--
			ids = append(ids, tx.ID)
		}
	}
	return ids
}

// firstDay returns the start of the day of the oldest line, or nil without lines.
func firstDay(lines []domain.ProcessedTransaction) *time.Time {
	var first *time.Time
	for _, tx := range lines {
		if day := tx.BookingDate.UTC().Truncate(24 * time.Hour); first == nil || day.Before(*first) {
			first = &day
		}
	}
	return first
}
