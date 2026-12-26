package midaz

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// Metadata of the bank account's leg of a transaction.
const (
	metaBankTxID     = "open_finance_tx_id"
	metaBookedAt     = "booked_at"
	metaCounterparty = "counterparty_name"
	metaPaymentType  = "payment_type"
)

const (
	maxDescription  = 256  // Midaz refuses a longer description
	maxMetadata     = 2000 // and a longer metadata value
	operationsLimit = 100  // the most Midaz lists at once
)

func lineMetadata(tx domain.BankTransaction) map[string]any {
	meta := map[string]any{metaBankTxID: tx.ID}
	if !tx.BookingDateTime.IsZero() {
		meta[metaBookedAt] = tx.BookingDateTime.UTC().Format(time.RFC3339)
	}
	if tx.CounterpartyName != "" {
		meta[metaCounterparty] = truncate(tx.CounterpartyName, maxMetadata)
	}
	if tx.PaymentType != "" {
		meta[metaPaymentType] = tx.PaymentType
	}
	return meta
}

func truncate(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}

type operation struct {
	ID            string `json:"id"`
	TransactionID string `json:"transactionId"`
	Description   string `json:"description"`
	Type          string `json:"type"`
	Amount        struct {
		Value decimal.Decimal `json:"value"`
	} `json:"amount"`
	CreatedAt time.Time      `json:"createdAt"`
	Metadata  map[string]any `json:"metadata"`
}

// ListBankLines returns everything that moved in an account between two days, both included, in no particular order.
// An operation that did not come from a bank line has its own id.
func (c *Client) ListBankLines(ctx context.Context, alias string, from, to time.Time) ([]domain.LedgerLine, error) {
	account, err := c.accountID(ctx, alias)
	if err != nil {
		return nil, fmt.Errorf("account %s: %w", alias, err)
	}
	q := url.Values{"limit": {strconv.Itoa(operationsLimit)}, "start_date": {from.Format(time.DateOnly)}, "end_date": {to.Format(time.DateOnly)}}
	lines := []domain.LedgerLine{}
	for {
		page, next, err := c.operations(ctx, account, q)
		if err != nil {
			return nil, err
		}
		for _, op := range page {
			// ON_HOLD and RELEASE do not move money out of the account.
			if op.Type == domain.DirectionCredit || op.Type == domain.DirectionDebit {
				lines = append(lines, op.line())
			}
		}
		if next == "" {
			return lines, nil
		}
		q.Set("cursor", next)
	}
}

func (o operation) line() domain.LedgerLine {
	text := func(key string) string { s, _ := o.Metadata[key].(string); return s }
	l := domain.LedgerLine{BankTransactionID: text(metaBankTxID), MidazTransactionID: o.TransactionID, Direction: o.Type, Amount: o.Amount.Value.Abs(),
		BookedAt: o.CreatedAt, Description: o.Description, CounterpartyName: text(metaCounterparty), PaymentType: text(metaPaymentType)}
	if l.BankTransactionID == "" {
		l.BankTransactionID = o.ID
	}
	if at, err := time.Parse(time.RFC3339, text(metaBookedAt)); err == nil {
		l.BookedAt = at
	}
	return l
}

// accountID finds the id of an alias, which never changes.
func (c *Client) accountID(ctx context.Context, alias string) (string, error) {
	if id, ok := c.accountIDs.Load(alias); ok {
		return id.(string), nil
	}
	acc, err := c.getAccount(ctx, "get account by alias", c.accountsURL()+"/alias/"+url.PathEscape(alias))
	if err != nil {
		return "", err
	}
	c.accountIDs.Store(alias, acc.ID)
	return acc.ID, nil
}

func (c *Client) operations(ctx context.Context, accountID string, q url.Values) ([]operation, string, error) {
	reqURL := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/accounts/%s/operations?%s",
		c.cfg.MidazTransactionURL, c.cfg.MidazOrganizationID, c.cfg.MidazLedgerID, url.PathEscape(accountID), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("midaz list operations: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", readAPIError("list operations", resp)
	}
	var page struct {
		Items      []operation `json:"items"`
		NextCursor string      `json:"next_cursor"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, "", fmt.Errorf("midaz list operations: decoding response: %w", err)
	}
	return page.Items, page.NextCursor, nil
}
