package midaz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Metadata keys written by the plugin on the Midaz accounts it creates.
const (
	MetadataRole     = "arcv_role"
	MetadataDocument = "document"
	MetadataSource   = "source"
	// MetadataCompanyID holds the company (Arcv gateway id) that owns the account.
	MetadataCompanyID = "arcv_company_id"

	RoleMotherAccount      = "mother_account"
	RoleOpenFinanceAccount = "openfinance_subaccount"

	SourceName = "midaz-plugin-openfinance"
)

// ErrAccountNotFound is returned when Midaz answers 404 for an account lookup.
var ErrAccountNotFound = errors.New("midaz account not found")

// APIError carries the status and the error body returned by Midaz, so callers can surface it as is.
type APIError struct {
	Operation  string
	StatusCode int
	Code       string `json:"code"`
	Title      string `json:"title"`
	Message    string `json:"message"`
}

func (e *APIError) Error() string {
	detail := strings.TrimSpace(e.Message)
	if detail == "" {
		detail = strings.TrimSpace(e.Title)
	}
	if e.Code != "" {
		return fmt.Sprintf("midaz %s failed (HTTP %d, code %s): %s", e.Operation, e.StatusCode, e.Code, detail)
	}
	return fmt.Sprintf("midaz %s failed (HTTP %d): %s", e.Operation, e.StatusCode, detail)
}

// CreateAccountInput mirrors the subset of Midaz's CreateAccountInput used by the plugin.
type CreateAccountInput struct {
	Name            string         `json:"name"`
	ParentAccountID *string        `json:"parentAccountId,omitempty"`
	EntityID        *string        `json:"entityId,omitempty"`
	AssetCode       string         `json:"assetCode"`
	Alias           *string        `json:"alias,omitempty"`
	Type            string         `json:"type"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

func (c *Client) accountsURL() string {
	return fmt.Sprintf("%s/v1/organizations/%s/ledgers/%s/accounts",
		c.cfg.MidazOnboardingURL, c.cfg.MidazOrganizationID, c.cfg.MidazLedgerID)
}

// GetAccountByID returns the account or ErrAccountNotFound.
func (c *Client) GetAccountByID(ctx context.Context, id string) (*domain.MidazAccount, error) {
	return c.getAccount(ctx, "get account by id", c.accountsURL()+"/"+url.PathEscape(id))
}

// GetAccountByAlias returns the account or ErrAccountNotFound. Midaz omits the metadata when reading
// by alias, so the account is read again by id.
func (c *Client) GetAccountByAlias(ctx context.Context, alias string) (*domain.MidazAccount, error) {
	acc, err := c.getAccount(ctx, "get account by alias", c.accountsURL()+"/alias/"+url.PathEscape(alias))
	if err != nil {
		return nil, err
	}
	return c.GetAccountByID(ctx, acc.ID)
}

func (c *Client) getAccount(ctx context.Context, op, reqURL string) (*domain.MidazAccount, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrAccountNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError(op, resp)
	}

	var acc domain.MidazAccount
	if err := json.NewDecoder(resp.Body).Decode(&acc); err != nil {
		return nil, fmt.Errorf("midaz %s: decoding response: %w", op, err)
	}
	return &acc, nil
}

// ListMotherAccounts returns the accounts the plugin marked as mother accounts (client CNPJ accounts),
// of one company when companyID is given.
func (c *Client) ListMotherAccounts(ctx context.Context, companyID string) ([]domain.MidazAccount, error) {
	const pageSize = 100

	// Midaz only honours one metadata filter per request, so the narrower one is sent and the role
	// is always checked here.
	key, value := MetadataRole, RoleMotherAccount
	if companyID != "" {
		key, value = MetadataCompanyID, companyID
	}

	mothers := []domain.MidazAccount{}
	for page := 1; ; page++ {
		items, err := c.listAccounts(ctx, key, value, page, pageSize)
		if err != nil {
			return nil, err
		}
		for _, acc := range items {
			if acc.Metadata[MetadataRole] == RoleMotherAccount && acc.Metadata[key] == value {
				mothers = append(mothers, acc)
			}
		}
		if len(items) < pageSize {
			return mothers, nil
		}
	}
}

// listAccounts returns one page of the accounts whose metadata has the given value.
func (c *Client) listAccounts(ctx context.Context, metadataKey, value string, page, limit int) ([]domain.MidazAccount, error) {
	const op = "list accounts"

	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("page", strconv.Itoa(page))
	q.Set("metadata."+metadataKey, value)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.accountsURL()+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound { // Midaz answers 404 when no account has the metadata
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError(op, resp)
	}

	var body struct {
		Items []domain.MidazAccount `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("midaz %s: decoding response: %w", op, err)
	}
	return body.Items, nil
}

// CreateAccount creates an account in Midaz and returns it.
func (c *Client) CreateAccount(ctx context.Context, input *CreateAccountInput) (*domain.MidazAccount, error) {
	const op = "create account"

	body, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.accountsURL(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("midaz %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, readAPIError(op, resp)
	}

	var acc domain.MidazAccount
	if err := json.NewDecoder(resp.Body).Decode(&acc); err != nil {
		return nil, fmt.Errorf("midaz %s: decoding response: %w", op, err)
	}
	if acc.ID == "" {
		return nil, fmt.Errorf("midaz %s: response has no account id", op)
	}
	return &acc, nil
}

// DeleteAccount removes an account. Used to undo a subaccount when the connection cannot be saved.
func (c *Client) DeleteAccount(ctx context.Context, id string) error {
	const op = "delete account"

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.accountsURL()+"/"+url.PathEscape(id), nil)
	if err != nil {
		return fmt.Errorf("midaz %s: %w", op, err)
	}
	c.setHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("midaz %s: %w", op, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return readAPIError(op, resp)
	}
	return nil
}

func readAPIError(op string, resp *http.Response) error {
	apiErr := &APIError{Operation: op, StatusCode: resp.StatusCode}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, apiErr); err != nil || (apiErr.Message == "" && apiErr.Title == "") {
			apiErr.Message = strings.TrimSpace(string(raw))
		}
	}
	if apiErr.Message == "" && apiErr.Title == "" {
		apiErr.Message = http.StatusText(resp.StatusCode)
	}
	return apiErr
}
