package midaz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	// HeaderIdempotencyKey is the header Midaz (lib-commons constants.IdempotencyKey) reads on
	// POST /transactions/* to deduplicate transaction creation.
	HeaderIdempotencyKey = "X-Idempotency"
	// HeaderIdempotencyTTL sets, in seconds, how long Midaz keeps the idempotency key in Redis.
	HeaderIdempotencyTTL = "X-TTL"
	// HeaderIdempotencyReplayed is set to "true" by Midaz when the response is a replay of a
	// transaction previously created with the same idempotency key.
	HeaderIdempotencyReplayed = "X-Idempotency-Replayed"

	// DefaultMidazIdempotencyTTLSeconds is used when the config does not set a TTL (24h).
	DefaultMidazIdempotencyTTLSeconds = 86400
)

// ErrIdempotencyKeyInUse is returned when Midaz answers 409 (error 0084) for our idempotency key.
// In Midaz v3 this means the key is locked but holds no stored transaction: either the first
// request is still in flight, or it failed before being persisted and the key will only be
// released when its TTL expires. In both cases the transaction must NOT be treated as posted.
var ErrIdempotencyKeyInUse = errors.New("midaz: idempotency key already in use (request in flight or previous attempt failed)")

// TransactionIdempotencyKey returns the deterministic X-Idempotency key for a bank transaction.
// The same Open Finance transaction always yields the same key, whichever path posts it
// (background worker, manual sync or Pluggy webhook).
func TransactionIdempotencyKey(tx domain.BankTransaction) string {
	return "ofp:" + tx.ID
}

// TransactionCode returns the Midaz transaction code used for a bank transaction.
func TransactionCode(tx domain.BankTransaction) string {
	return "OFP-" + tx.ID
}

// Client handles communication with the Midaz Onboarding and Transaction APIs.
type Client struct {
	cfg        *bootstrap.Config
	httpClient *http.Client
	accountIDs sync.Map // Midaz id by alias
}

// NewMidazClient initializes the Midaz API client.
func NewMidazClient(cfg *bootstrap.Config) *Client {
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// PostDoubleEntryTransaction posts an inflow or outflow transaction to Midaz balancing against @external/BRL,
// the single external account Midaz creates itself. The origin is carried in metadata ("origin", "provider").
// It carries the date of the bank, and the leg of the bank account says which bank line it is: ListBankLines reads the statement from there.
func (c *Client) PostDoubleEntryTransaction(ctx context.Context, tx domain.BankTransaction, targetAccountAlias string) error {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/json",
		c.cfg.MidazTransactionURL, c.cfg.MidazOrganizationID, c.cfg.MidazLedgerID)

	amount := map[string]any{"asset": "BRL", "value": tx.Amount.StringFixed(2)}
	bank := map[string]any{"accountAlias": targetAccountAlias, "amount": amount, "metadata": lineMetadata(tx)}
	external := map[string]any{"accountAlias": domain.ExternalBRLAccountAlias, "amount": amount}

	from, to := external, bank // INFLOW
	if tx.CreditDebitType != domain.CreditDebitCredit {
		from, to = bank, external
	}

	payload := map[string]any{
		"chartOfAccountsGroupName": "OPEN_FINANCE_SYNC",
		"description":              truncate(tx.Description, maxDescription),
		"code":                     TransactionCode(tx),
		"metadata": map[string]any{
			"origin":             "openfinance",
			"provider":           c.cfg.Provider,
			"open_finance_tx_id": tx.ID,
			"payment_type":       tx.PaymentType,
			"credit_debit_type":  string(tx.CreditDebitType),
			"original_date":      tx.BookingDateTime.Format(time.RFC3339),
		},
		"send": map[string]any{
			"asset": "BRL",
			// Midaz v3 takes send.value as a decimal string ("123.45") and rejects "scale" (0053).
			"value":      tx.Amount.StringFixed(2),
			"source":     map[string]any{"from": []map[string]any{from}},
			"distribute": map[string]any{"to": []map[string]any{to}},
		},
	}
	// Midaz refuses a date in the future, which is what a clock a little behind the bank would send.
	if date := tx.BookingDateTime.UTC(); !date.IsZero() && date.Before(time.Now()) {
		payload["transactionDate"] = date.Format(time.RFC3339)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(body))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	c.setIdempotencyHeaders(req, TransactionIdempotencyKey(tx))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Midaz does not enforce uniqueness on "code"; deduplication relies on X-Idempotency.
	// A replay of an already created transaction comes back as 201 with
	// X-Idempotency-Replayed: true, so it is handled as a success below.
	if resp.StatusCode == http.StatusConflict {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: key %s: %s", ErrIdempotencyKeyInUse, TransactionIdempotencyKey(tx), strings.TrimSpace(string(body)))
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("midaz transaction rejected: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return nil
}

func (c *Client) setIdempotencyHeaders(req *http.Request, key string) {
	ttl := c.cfg.MidazIdempotencyTTLSeconds
	if ttl <= 0 {
		ttl = DefaultMidazIdempotencyTTLSeconds
	}
	req.Header.Set(HeaderIdempotencyKey, key)
	req.Header.Set(HeaderIdempotencyTTL, strconv.Itoa(ttl))
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.MidazAuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.MidazAuthToken)
	}
}
