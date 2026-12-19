package midaz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// Client handles communication with the Midaz Onboarding and Transaction APIs.
type Client struct {
	cfg        *bootstrap.Config
	httpClient *http.Client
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
func (c *Client) PostDoubleEntryTransaction(ctx context.Context, tx domain.BankTransaction, targetAccountAlias string) error {
	url := fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/transactions/json",
		c.cfg.MidazTransactionURL, c.cfg.MidazOrganizationID, c.cfg.MidazLedgerID)

	scale := int32(2)
	integerValue := tx.Amount.Mul(decimal.NewFromInt(100)).IntPart()

	clearingAlias := domain.ExternalBRLAccountAlias

	var sourceAlias, destAlias string

	if tx.CreditDebitType == domain.CreditDebitCredit {
		// INFLOW: From @external/BRL TO target bank account
		sourceAlias = clearingAlias
		destAlias = targetAccountAlias
	} else {
		// OUTFLOW: From target bank account TO @external/BRL
		sourceAlias = targetAccountAlias
		destAlias = clearingAlias
	}

	payload := map[string]any{
		"chartOfAccountsGroupName": "OPEN_FINANCE_SYNC",
		"description":              tx.Description,
		"code":                     fmt.Sprintf("OFP-%s", tx.ID),
		"metadata": map[string]any{
			"origin":              "openfinance",
			"provider":            c.cfg.Provider,
			"open_finance_tx_id":  tx.ID,
			"payment_type":        tx.PaymentType,
			"credit_debit_type":   string(tx.CreditDebitType),
			"original_date":       tx.BookingDateTime.Format(time.RFC3339),
		},
		"send": map[string]any{
			"asset": "BRL",
			"value": integerValue,
			"scale": scale,
			"source": map[string]any{
				"from": []map[string]any{
					{
						"accountAlias": sourceAlias,
						"amount": map[string]any{
							"asset": "BRL",
							"value": tx.Amount.StringFixed(2),
						},
					},
				},
			},
			"distribute": map[string]any{
				"to": []map[string]any{
					{
						"accountAlias": destAlias,
						"amount": map[string]any{
							"asset": "BRL",
							"value": tx.Amount.StringFixed(2),
						},
					},
				},
			},
		},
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

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusConflict {
		// Already ingested in Midaz (idempotent)
		return nil
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("midaz transaction rejected: HTTP %d", resp.StatusCode)
	}

	return nil
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.MidazAuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.MidazAuthToken)
	}
}
