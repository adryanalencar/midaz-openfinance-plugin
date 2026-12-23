package command

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testCNPJ        = "11222333000181"
	testMotherID    = "7f1c2a9e-1111-4a2b-9c3d-000000000001"
	testMotherAlias = "@merchant_alpha"
)

// testCompany created item-01 in the Pluggy server below.
const testCompany = "aaaaaaaa-0000-4000-8000-000000000001"

// fakeMidaz is an in-memory MidazAccountGateway.
type fakeMidaz struct {
	accounts  map[string]*domain.MidazAccount // by ID
	created   []*midaz.CreateAccountInput
	deleted   []string
	createErr error
}

func newFakeMidaz() *fakeMidaz {
	return &fakeMidaz{accounts: map[string]*domain.MidazAccount{}}
}

func (f *fakeMidaz) add(acc *domain.MidazAccount) {
	f.accounts[acc.ID] = acc
}

func (f *fakeMidaz) GetAccountByID(_ context.Context, id string) (*domain.MidazAccount, error) {
	if a, ok := f.accounts[id]; ok {
		return a, nil
	}
	return nil, midaz.ErrAccountNotFound
}

func (f *fakeMidaz) GetAccountByAlias(_ context.Context, alias string) (*domain.MidazAccount, error) {
	for _, a := range f.accounts {
		if a.AliasValue() == alias {
			return a, nil
		}
	}
	return nil, midaz.ErrAccountNotFound
}

func (f *fakeMidaz) ListMotherAccounts(_ context.Context, companyID string) ([]domain.MidazAccount, error) {
	out := []domain.MidazAccount{}
	for _, a := range f.accounts {
		if metadataString(a.Metadata, midaz.MetadataRole) == midaz.RoleMotherAccount && companyOwns(companyID, a) {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (f *fakeMidaz) CreateAccount(_ context.Context, in *midaz.CreateAccountInput) (*domain.MidazAccount, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, in)
	alias := *in.Alias
	acc := &domain.MidazAccount{
		ID:              uuid.NewString(),
		Name:            in.Name,
		ParentAccountID: in.ParentAccountID,
		EntityID:        in.EntityID,
		AssetCode:       in.AssetCode,
		Alias:           &alias,
		Type:            in.Type,
		Metadata:        in.Metadata,
	}
	f.add(acc)
	return acc, nil
}

func (f *fakeMidaz) DeleteAccount(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	delete(f.accounts, id)
	return nil
}

func motherAccount(asset string) *domain.MidazAccount {
	alias := testMotherAlias
	doc := testCNPJ
	return &domain.MidazAccount{
		ID:        testMotherID,
		Name:      "Merchant Alpha LTDA",
		EntityID:  &doc,
		AssetCode: asset,
		Alias:     &alias,
		Type:      "deposit",
		Metadata: map[string]any{
			midaz.MetadataRole:     midaz.RoleMotherAccount,
			midaz.MetadataDocument: testCNPJ,
		},
	}
}

func newPluggyServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			_, _ = w.Write([]byte(`{"apiKey": "pluggy-key"}`))
		case "/items/item-01":
			_, _ = w.Write([]byte(`{"id": "item-01", "status": "UPDATED", "clientUserId": "` + testCompany + `", "connector": {"id": 201, "name": "Sicredi"}}`))
		case "/accounts":
			_, _ = w.Write([]byte(`{"results": [
				{"id": "acc-checking", "name": "Conta Corrente", "number": "12345-6", "agency": "0101", "type": "BANK"},
				{"id": "acc-savings", "name": "Poupança", "number": "99887-1", "agency": "0101", "type": "BANK"}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type failingSaveStorage struct {
	*mockWebhookStorage
}

func (f *failingSaveStorage) SaveConnection(context.Context, *domain.BankConnection) error {
	return errors.New("db down")
}

func newUseCase(t *testing.T, mz MidazAccountGateway, storage domain.StorageRepository) *CreatePluggyConnectionUseCase {
	t.Helper()
	srv := newPluggyServer(t)
	cfg := &bootstrap.Config{
		PluggyBaseURL:      srv.URL,
		PluggyClientID:     "client",
		PluggyClientSecret: "secret",
	}
	pc, err := pluggy.NewPluggyClient(cfg)
	require.NoError(t, err)
	return NewCreatePluggyConnectionUseCase(pc, mz, storage, cfg)
}

func TestCreatePluggyConnection_ExistingMotherCreatesSubaccount(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	storage := newMockWebhookStorage()
	uc := newUseCase(t, mz, storage)

	res, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-checking",
		MotherAccountID: testMotherID,
	})
	require.NoError(t, err)

	assert.False(t, res.MotherAccountCreated)
	require.Len(t, mz.created, 1)
	sub := mz.created[0]
	assert.Equal(t, "@merchant_alpha_of_sicredi", *sub.Alias)
	assert.Equal(t, testMotherID, *sub.ParentAccountID)
	assert.Equal(t, "BRL", sub.AssetCode)
	assert.Equal(t, "deposit", sub.Type)
	assert.Equal(t, midaz.RoleOpenFinanceAccount, sub.Metadata[midaz.MetadataRole])
	assert.Equal(t, "acc-checking", sub.Metadata["pluggy_account_id"])
	assert.Equal(t, testCNPJ, sub.Metadata[midaz.MetadataDocument])

	conn := res.Connection
	assert.Equal(t, "@merchant_alpha_of_sicredi", conn.MidazAccountAlias)
	assert.Equal(t, testMotherID, conn.MotherAccountID)
	assert.Equal(t, testMotherAlias, conn.MotherAccountAlias)
	assert.Equal(t, "acc-checking", conn.BankAccountID)
	assert.Equal(t, "Sicredi", conn.BankCompe)

	saved, _ := storage.FindConnectionByID(context.Background(), conn.ID)
	require.NotNil(t, saved)
	cp, _ := storage.GetCheckpoint(context.Background(), conn.ID)
	require.NotNil(t, cp)
}

func TestCreatePluggyConnection_ExistingMotherByAlias(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	uc := newUseCase(t, mz, newMockWebhookStorage())

	res, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:             "item-01",
		AccountID:          "acc-savings",
		MotherAccountAlias: "merchant_alpha",
	})
	require.NoError(t, err)
	assert.Equal(t, testMotherID, res.Connection.MotherAccountID)
}

func TestCreatePluggyConnection_NewMotherAccount(t *testing.T) {
	mz := newFakeMidaz()
	uc := newUseCase(t, mz, newMockWebhookStorage())

	res, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:    "item-01",
		AccountID: "acc-checking",
		NewMotherAccount: &NewMotherAccountInput{
			Name:     "Mercadão São José Ltda",
			Document: "11.222.333/0001-81",
		},
	})
	require.NoError(t, err)

	assert.True(t, res.MotherAccountCreated)
	require.Len(t, mz.created, 2)
	mother := mz.created[0]
	assert.Equal(t, "@mercadao_sao_jose_ltda", *mother.Alias)
	assert.Nil(t, mother.ParentAccountID)
	assert.Equal(t, testCNPJ, *mother.EntityID)
	assert.Equal(t, midaz.RoleMotherAccount, mother.Metadata[midaz.MetadataRole])
	assert.Equal(t, testCNPJ, mother.Metadata[midaz.MetadataDocument])

	sub := mz.created[1]
	assert.Equal(t, "@mercadao_sao_jose_ltda_of_sicredi", *sub.Alias)
	assert.Equal(t, res.MotherAccount.ID, *sub.ParentAccountID)
}

func TestCreatePluggyConnection_UnknownAccountFails(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	storage := newMockWebhookStorage()
	uc := newUseCase(t, mz, storage)

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-typo",
		MotherAccountID: testMotherID,
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotFound)
	assert.Contains(t, err.Error(), "acc-typo")
	assert.Empty(t, mz.created, "nothing must be created in Midaz")
	assert.Empty(t, storage.connections, "nothing must be saved")
}

func TestCreatePluggyConnection_DuplicateCNPJ(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	uc := newUseCase(t, mz, newMockWebhookStorage())

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:           "item-01",
		AccountID:        "acc-checking",
		NewMotherAccount: &NewMotherAccountInput{Name: "Outro Nome", Document: testCNPJ},
	})
	assert.ErrorIs(t, err, ErrConflict)
	assert.Contains(t, err.Error(), testMotherAlias)
	assert.Empty(t, mz.created)
}

func TestCreatePluggyConnection_AliasCollisionUsesAccountSuffix(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	taken := "@merchant_alpha_of_sicredi"
	mz.add(&domain.MidazAccount{ID: uuid.NewString(), Alias: &taken, AssetCode: "BRL"})
	uc := newUseCase(t, mz, newMockWebhookStorage())

	res, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-checking",
		MotherAccountID: testMotherID,
	})
	require.NoError(t, err)
	assert.Equal(t, "@merchant_alpha_of_sicredi_3456", res.Connection.MidazAccountAlias)
}

func TestCreatePluggyConnection_ExplicitAliasTaken(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	uc := newUseCase(t, mz, newMockWebhookStorage())

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:            "item-01",
		AccountID:         "acc-checking",
		MotherAccountID:   testMotherID,
		MidazAccountAlias: testMotherAlias,
	})
	assert.ErrorIs(t, err, ErrConflict)
}

func TestCreatePluggyConnection_MotherWithOtherAssetFails(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("USD"))
	uc := newUseCase(t, mz, newMockWebhookStorage())

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-checking",
		MotherAccountID: testMotherID,
	})
	assert.ErrorIs(t, err, ErrInvalidInput)
	assert.Empty(t, mz.created)
}

func TestCreatePluggyConnection_SaveFailureRollsBackMidaz(t *testing.T) {
	mz := newFakeMidaz()
	storage := &failingSaveStorage{newMockWebhookStorage()}
	uc := newUseCase(t, mz, storage)

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:           "item-01",
		AccountID:        "acc-checking",
		NewMotherAccount: &NewMotherAccountInput{Name: "Merchant Beta", Document: testCNPJ},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db down")
	assert.Len(t, mz.deleted, 2, "subaccount and the new mother account must be removed")
	assert.Empty(t, mz.accounts)
}

func TestCreatePluggyConnection_MidazErrorIsReturned(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	mz.createErr = &midaz.APIError{Operation: "create account", StatusCode: 400, Code: "0095", Message: "account type not found"}
	uc := newUseCase(t, mz, newMockWebhookStorage())

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-checking",
		MotherAccountID: testMotherID,
	})
	var apiErr *midaz.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Contains(t, err.Error(), "account type not found")
}

func TestCreatePluggyConnection_DuplicateConnection(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherAccount("BRL"))
	storage := newMockWebhookStorage()
	_ = storage.SaveConnection(context.Background(), &domain.BankConnection{ID: "c1", BankAccountID: "acc-checking", MidazAccountAlias: "@x"})
	uc := newUseCase(t, mz, storage)

	_, err := uc.Execute(context.Background(), &CreatePluggyConnectionCommand{
		ItemID:          "item-01",
		AccountID:       "acc-checking",
		MotherAccountID: testMotherID,
	})
	assert.ErrorIs(t, err, ErrConflict)
	assert.Empty(t, mz.created)
}

// Connecting the bank again gives new IDs to the same account: its lines would be posted twice.
func TestCreatePluggyConnection_SameBankAccountUnderNewIDs(t *testing.T) {
	for _, first := range []string{"acc-checking", "acc-savings"} { // the second one gets the suffixed alias
		mz := newFakeMidaz()
		mz.add(motherAccount("BRL"))
		connect := func(storage domain.StorageRepository, accountID string) error {
			_, err := newUseCase(t, mz, storage).Execute(context.Background(), &CreatePluggyConnectionCommand{
				ItemID: "item-01", AccountID: accountID, MotherAccountID: testMotherID,
			})
			return err
		}
		require.NoError(t, connect(newMockWebhookStorage(), first))
		if first != "acc-checking" {
			require.NoError(t, connect(newMockWebhookStorage(), "acc-checking"))
		}
		created := len(mz.created)

		// An empty storage knows nothing about the provider IDs, as if they were new.
		assert.ErrorIs(t, connect(newMockWebhookStorage(), "acc-checking"), ErrConflict)
		assert.Len(t, mz.created, created)
	}
}

func TestCreatePluggyConnection_Validation(t *testing.T) {
	uc := newUseCase(t, newFakeMidaz(), newMockWebhookStorage())
	cases := map[string]*CreatePluggyConnectionCommand{
		"missing ids":        {MotherAccountID: testMotherID},
		"no mother":          {ItemID: "item-01", AccountID: "acc-checking"},
		"both mothers":       {ItemID: "item-01", AccountID: "acc-checking", MotherAccountID: testMotherID, NewMotherAccount: &NewMotherAccountInput{Name: "X", Document: testCNPJ}},
		"bad cnpj":           {ItemID: "item-01", AccountID: "acc-checking", NewMotherAccount: &NewMotherAccountInput{Name: "X", Document: "11222333000180"}},
		"slash alias":        {ItemID: "item-01", AccountID: "acc-checking", MotherAccountID: testMotherID, MidazAccountAlias: "@merchant_alpha/sicredi"},
		"mother id not uuid": {ItemID: "item-01", AccountID: "acc-checking", MotherAccountID: "abc"},
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := uc.Execute(context.Background(), cmd)
			assert.ErrorIs(t, err, ErrInvalidInput, fmt.Sprint(err))
		})
	}
}
