package midaz

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAccountsTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewMidazClient(&bootstrap.Config{
		MidazOnboardingURL:  srv.URL,
		MidazOrganizationID: "org-1",
		MidazLedgerID:       "led-1",
	})
}

func TestGetAccountByAliasNotFound(t *testing.T) {
	c := newAccountsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/organizations/org-1/ledgers/led-1/accounts/alias/@merchant_alpha", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})
	_, err := c.GetAccountByAlias(context.Background(), "@merchant_alpha")
	assert.ErrorIs(t, err, ErrAccountNotFound)
}

func TestCreateAccountSendsParentAndReturnsAccount(t *testing.T) {
	c := newAccountsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "parent-1", body["parentAccountId"])
		assert.Equal(t, "BRL", body["assetCode"])
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": "acc-1", "alias": "@a_of_b", "assetCode": "BRL", "parentAccountId": "parent-1"}`))
	})
	parent, alias := "parent-1", "@a_of_b"
	acc, err := c.CreateAccount(context.Background(), &CreateAccountInput{
		Name: "x", ParentAccountID: &parent, AssetCode: "BRL", Alias: &alias, Type: "deposit",
	})
	require.NoError(t, err)
	assert.Equal(t, "acc-1", acc.ID)
	assert.Equal(t, "@a_of_b", acc.AliasValue())
}

func TestCreateAccountSurfacesMidazError(t *testing.T) {
	c := newAccountsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code": "0029", "title": "Invalid Parent Account ID", "message": "The specified parent account ID does not exist."}`))
	})
	alias := "@x"
	_, err := c.CreateAccount(context.Background(), &CreateAccountInput{AssetCode: "BRL", Alias: &alias, Type: "deposit"})
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, 400, apiErr.StatusCode)
	assert.Equal(t, "0029", apiErr.Code)
	assert.Contains(t, err.Error(), "parent account ID does not exist")
}

func TestListMotherAccountsFiltersByMetadata(t *testing.T) {
	c := newAccountsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, RoleMotherAccount, r.URL.Query().Get("metadata."+MetadataRole))
		_, _ = w.Write([]byte(`{"items": [{"id": "m1", "alias": "@merchant_alpha", "assetCode": "BRL", "metadata": {"arcv_role": "mother_account", "document": "11222333000181"}}]}`))
	})
	items, err := c.ListMotherAccounts(context.Background(), "")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "@merchant_alpha", items[0].AliasValue())
}

func TestListMotherAccountsOfCompany(t *testing.T) {
	const company = "aaaaaaaa-0000-4000-8000-000000000001"
	pages := 0
	c := newAccountsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		pages++
		q := r.URL.Query()
		assert.Equal(t, company, q.Get("metadata."+MetadataCompanyID))
		assert.Empty(t, q.Get("metadata."+MetadataRole), "Midaz only honours one metadata filter")
		if q.Get("page") == "3" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Full pages: one mother account, the rest are subaccounts of the same company.
		items := make([]map[string]any, 100)
		for i := range items {
			items[i] = map[string]any{"id": "sub", "metadata": map[string]any{MetadataCompanyID: company, MetadataRole: RoleOpenFinanceAccount}}
		}
		items[7] = map[string]any{"id": "mother-" + q.Get("page"), "metadata": map[string]any{MetadataCompanyID: company, MetadataRole: RoleMotherAccount}}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	items, err := c.ListMotherAccounts(context.Background(), company)
	require.NoError(t, err)
	assert.Equal(t, 3, pages)
	require.Len(t, items, 2)
	assert.Equal(t, "mother-2", items[1].ID)
}
