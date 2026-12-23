package command

import (
	"context"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const otherCompany = "bbbbbbbb-0000-4000-8000-000000000001"

func motherOf(company string) *domain.MidazAccount {
	acc := motherAccount("BRL")
	if company != "" {
		acc.Metadata[midaz.MetadataCompanyID] = company
	}
	return acc
}

func receivablesOf(company string) *domain.MidazAccount {
	alias := "@loja_receivables"
	return &domain.MidazAccount{ID: "rec", Alias: &alias, Metadata: map[string]any{midaz.MetadataCompanyID: company}}
}

func TestCreatePluggyConnection_ForCompany(t *testing.T) {
	mz := newFakeMidaz()
	mz.add(motherOf(testCompany))
	mz.add(receivablesOf(testCompany))

	res, err := newUseCase(t, mz, newMockWebhookStorage()).Execute(context.Background(), &CreatePluggyConnectionCommand{
		CompanyID: testCompany, ItemID: "item-01", AccountID: "acc-checking", MotherAccountAlias: testMotherAlias,
		ReconciliationReceivablesAccount: "@loja_receivables",
	})
	require.NoError(t, err)
	assert.Equal(t, testCompany, res.Connection.CompanyID)
	assert.Equal(t, testCompany, res.SubAccount.Metadata[midaz.MetadataCompanyID])
}

func TestCreatePluggyConnection_NewMotherForCompany(t *testing.T) {
	cmd := func(document string) *CreatePluggyConnectionCommand {
		return &CreatePluggyConnectionCommand{
			CompanyID: testCompany, CompanyDocument: testCNPJ, ItemID: "item-01", AccountID: "acc-checking",
			NewMotherAccount: &NewMotherAccountInput{Name: "Loja", Document: document},
		}
	}

	res, err := newUseCase(t, newFakeMidaz(), newMockWebhookStorage()).Execute(context.Background(), cmd(testCNPJ))
	require.NoError(t, err)
	assert.Equal(t, testCompany, res.MotherAccount.Metadata[midaz.MetadataCompanyID])

	mz := newFakeMidaz()
	_, err = newUseCase(t, mz, newMockWebhookStorage()).Execute(context.Background(), cmd("11.444.777/0001-61"))
	require.ErrorIs(t, err, ErrInvalidInput, "another CNPJ")
	assert.Empty(t, mz.created)

	// The CNPJ already has an account nobody linked to this company: refuse without telling its alias.
	mz.add(motherOf(""))
	_, err = newUseCase(t, mz, newMockWebhookStorage()).Execute(context.Background(), cmd(testCNPJ))
	require.ErrorIs(t, err, ErrConflict)
	assert.NotContains(t, err.Error(), testMotherAlias)
	assert.Empty(t, mz.created)
}

func TestCreatePluggyConnection_RefusesWhatBelongsToAnotherCompany(t *testing.T) {
	for name, tc := range map[string]struct {
		company     string
		mother      *domain.MidazAccount
		receivables string
		connectedBy string
		want        error
	}{
		"Pluggy item":               {company: otherCompany, mother: motherOf(otherCompany), want: ErrNotFound},
		"mother account":            {company: testCompany, mother: motherOf(otherCompany), want: ErrNotFound},
		"mother account not linked": {company: testCompany, mother: motherOf(""), want: ErrNotFound},
		"receivables account":       {company: testCompany, mother: motherOf(testCompany), receivables: "@loja_receivables", want: ErrNotFound},
		"account already connected": {company: testCompany, mother: motherOf(testCompany), connectedBy: otherCompany, want: ErrConflict},
	} {
		t.Run(name, func(t *testing.T) {
			mz, storage := newFakeMidaz(), newMockWebhookStorage()
			mz.add(tc.mother)
			mz.add(receivablesOf(otherCompany))
			if tc.connectedBy != "" {
				require.NoError(t, storage.SaveConnection(context.Background(), &domain.BankConnection{
					ID: "c", CompanyID: tc.connectedBy, BankAccountID: "acc-checking", MidazAccountAlias: "@secret",
				}))
			}
			_, err := newUseCase(t, mz, storage).Execute(context.Background(), &CreatePluggyConnectionCommand{
				CompanyID: tc.company, ItemID: "item-01", AccountID: "acc-checking", MotherAccountID: testMotherID,
				ReconciliationReceivablesAccount: tc.receivables,
			})
			require.ErrorIs(t, err, tc.want)
			assert.NotContains(t, err.Error(), "@secret")
			assert.Empty(t, mz.created)
		})
	}
}
