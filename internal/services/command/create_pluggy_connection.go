package command

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Error kinds returned by the connection use case. Handlers map them to HTTP status codes.
var (
	ErrInvalidInput = errors.New("invalid input")
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
)

// ConnectionAssetCode is the asset used by every Open Finance subaccount (transactions are posted in BRL).
const ConnectionAssetCode = "BRL"

// DefaultMidazAccountType is used when MIDAZ_ACCOUNT_TYPE is not configured.
const DefaultMidazAccountType = "deposit"

// Bank account data kept in the metadata of the subaccount.
const (
	metadataBankAccountNumber = "bank_account_number"
	metadataBankBranch        = "bank_branch"
)

// accountTypeCredit is the Pluggy type of credit cards, whose balance is a debt.
const accountTypeCredit = "CREDIT"

// NewMotherAccountInput describes a mother account (the client's CNPJ account) to be created on connect.
type NewMotherAccountInput struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	Alias    string `json:"alias,omitempty"`
}

// CreatePluggyConnectionCommand contains inputs to register a newly connected Pluggy account.
//
// The mother account is either an existing Midaz account (motherAccountId or motherAccountAlias)
// or a new one (newMotherAccount). The Open Finance account is always created in Midaz as a
// subaccount of it. midazAccountAlias optionally overrides the generated subaccount alias.
type CreatePluggyConnectionCommand struct {
	// CompanyID and CompanyDocument (CNPJ) come from the authenticated request, never from the body.
	// With a company, the item, the mother account and the receivables account must all be its own.
	CompanyID       string `json:"-"`
	CompanyDocument string `json:"-"`

	ItemID                           string                 `json:"itemId"`
	AccountID                        string                 `json:"accountId"`
	MidazAccountAlias                string                 `json:"midazAccountAlias,omitempty"`
	MotherAccountID                  string                 `json:"motherAccountId,omitempty"`
	MotherAccountAlias               string                 `json:"motherAccountAlias,omitempty"`
	NewMotherAccount                 *NewMotherAccountInput `json:"newMotherAccount,omitempty"`
	ReconciliationEnabled            bool                   `json:"reconciliationEnabled,omitempty"`
	ReconciliationReceivablesAccount string                 `json:"reconciliationReceivablesAccount,omitempty"`
}

// CreatePluggyConnectionResult is what the connect endpoint returns.
type CreatePluggyConnectionResult struct {
	Connection           *domain.BankConnection `json:"connection"`
	MotherAccount        *domain.MidazAccount   `json:"motherAccount"`
	MotherAccountCreated bool                   `json:"motherAccountCreated"`
	SubAccount           *domain.MidazAccount   `json:"subAccount"`
}

// MidazAccountGateway is the part of the Midaz client the use case needs.
type MidazAccountGateway interface {
	GetAccountByID(ctx context.Context, id string) (*domain.MidazAccount, error)
	GetAccountByAlias(ctx context.Context, alias string) (*domain.MidazAccount, error)
	ListMotherAccounts(ctx context.Context, companyID string) ([]domain.MidazAccount, error)
	CreateAccount(ctx context.Context, input *midaz.CreateAccountInput) (*domain.MidazAccount, error)
	DeleteAccount(ctx context.Context, id string) error
}

// CreatePluggyConnectionUseCase binds a Pluggy Item/Account to a new Midaz subaccount of a mother account.
type CreatePluggyConnectionUseCase struct {
	pluggyClient *pluggy.PluggyClient
	midazClient  MidazAccountGateway
	storageRepo  domain.StorageRepository
	cfg          *bootstrap.Config
}

// NewCreatePluggyConnectionUseCase creates a new connection registration command.
func NewCreatePluggyConnectionUseCase(
	pluggyClient *pluggy.PluggyClient,
	midazClient MidazAccountGateway,
	storageRepo domain.StorageRepository,
	cfg *bootstrap.Config,
) *CreatePluggyConnectionUseCase {
	return &CreatePluggyConnectionUseCase{
		pluggyClient: pluggyClient,
		midazClient:  midazClient,
		storageRepo:  storageRepo,
		cfg:          cfg,
	}
}

// Execute validates the input, resolves or creates the mother account, creates the Open Finance
// subaccount in Midaz and saves the connection. Any failure is returned; nothing is skipped silently.
func (uc *CreatePluggyConnectionUseCase) Execute(ctx context.Context, cmd *CreatePluggyConnectionCommand) (*CreatePluggyConnectionResult, error) {
	if err := uc.validate(cmd); err != nil {
		return nil, err
	}

	if uc.pluggyClient == nil {
		return nil, errors.New("pluggy client is not configured")
	}
	if uc.midazClient == nil {
		return nil, errors.New("midaz client is not configured")
	}
	if uc.storageRepo == nil {
		return nil, errors.New("storage is not configured (database unavailable); connection was not created")
	}

	// 1. Verify the item and the exact account in Pluggy. No fallback to another account.
	item, err := uc.pluggyClient.GetItem(ctx, cmd.ItemID)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve item %s from Pluggy: %w", cmd.ItemID, err)
	}

	if cmd.CompanyID != "" && item.ClientUserID != cmd.CompanyID {
		return nil, fmt.Errorf("%w: Pluggy item %s", ErrNotFound, cmd.ItemID)
	}

	accounts, err := uc.pluggyClient.ListAccounts(ctx, cmd.ItemID)
	if err != nil {
		return nil, fmt.Errorf("failed to list accounts for Pluggy item %s: %w", cmd.ItemID, err)
	}

	var bankAccount *domain.BankAccount
	for i := range accounts {
		if accounts[i].ID == cmd.AccountID {
			bankAccount = &accounts[i]
			break
		}
	}
	if bankAccount == nil {
		ids := make([]string, 0, len(accounts))
		for _, a := range accounts {
			ids = append(ids, a.ID)
		}
		return nil, fmt.Errorf("%w: account %s does not belong to Pluggy item %s (item accounts: [%s])",
			ErrNotFound, cmd.AccountID, cmd.ItemID, strings.Join(ids, ", "))
	}

	// 2. Refuse duplicates before touching Midaz.
	existing, err := uc.storageRepo.FindConnectionByAccountID(ctx, cmd.AccountID)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing connections: %w", err)
	}
	if existing != nil && cmd.CompanyID != "" && existing.CompanyID != cmd.CompanyID {
		return nil, fmt.Errorf("%w: Pluggy account %s is already connected", ErrConflict, cmd.AccountID)
	}
	if existing != nil && !existing.IsOver() {
		return nil, fmt.Errorf("%w: Pluggy account %s is already connected to Midaz account %s",
			ErrConflict, cmd.AccountID, existing.MidazAccountAlias)
	}

	bankName := bankAccount.BrandName
	if item.Connector != nil && item.Connector.Name != "" {
		bankName = item.Connector.Name
	}
	if strings.TrimSpace(bankName) == "" {
		return nil, fmt.Errorf("Pluggy item %s has no institution name; cannot name the subaccount", cmd.ItemID)
	}

	previous := existing
	if previous == nil {
		if previous, err = uc.findEnded(ctx, cmd.CompanyID, bankName, bankAccount); err != nil {
			return nil, err
		}
	}
	if previous != nil {
		return uc.reopen(ctx, previous, item, bankAccount)
	}

	if err := uc.checkReceivablesAccount(ctx, cmd); err != nil {
		return nil, err
	}

	openingAt, openingBalance, err := uc.openingBalance(ctx, item, bankAccount)
	if err != nil {
		return nil, err
	}

	// 3. Resolve or create the mother account.
	mother, motherCreated, err := uc.resolveMotherAccount(ctx, cmd)
	if err != nil {
		return nil, err
	}

	// From here on, undo what was created in Midaz if a later step fails.
	var subAccount *domain.MidazAccount
	rollback := func(cause error) error {
		var undoErrs []string
		if subAccount != nil {
			if derr := uc.midazClient.DeleteAccount(ctx, subAccount.ID); derr != nil {
				undoErrs = append(undoErrs, fmt.Sprintf("subaccount %s (%s) was not removed: %v", subAccount.AliasValue(), subAccount.ID, derr))
			}
		}
		if motherCreated {
			if derr := uc.midazClient.DeleteAccount(ctx, mother.ID); derr != nil {
				undoErrs = append(undoErrs, fmt.Sprintf("mother account %s (%s) was not removed: %v", mother.AliasValue(), mother.ID, derr))
			}
		}
		if len(undoErrs) > 0 {
			return fmt.Errorf("%w; rollback incomplete: %s", cause, strings.Join(undoErrs, "; "))
		}
		return cause
	}

	if !strings.EqualFold(mother.AssetCode, ConnectionAssetCode) {
		return nil, rollback(fmt.Errorf("%w: mother account %s uses asset %s; Open Finance subaccounts must use %s",
			ErrInvalidInput, mother.AliasValue(), mother.AssetCode, ConnectionAssetCode))
	}

	// 4. Create the Open Finance subaccount under the mother account.
	subAlias, err := uc.resolveSubAccountAlias(ctx, cmd, mother, bankName, bankAccount)
	if err != nil {
		return nil, rollback(err)
	}

	document := metadataString(mother.Metadata, midaz.MetadataDocument)
	metadata := map[string]any{
		midaz.MetadataRole:   midaz.RoleOpenFinanceAccount,
		midaz.MetadataSource: midaz.SourceName,
		"provider":           "pluggy",
		"pluggy_item_id":     cmd.ItemID,
		"pluggy_account_id":  cmd.AccountID,
		"bank_name":          bankName,
	}
	if document != "" {
		metadata[midaz.MetadataDocument] = document
	}
	if cmd.CompanyID != "" {
		metadata[midaz.MetadataCompanyID] = cmd.CompanyID
	}
	if bankAccount.Number != "" {
		metadata[metadataBankAccountNumber] = bankAccount.Number
	}
	if bankAccount.BranchCode != "" {
		metadata[metadataBankBranch] = bankAccount.BranchCode
	}

	parentID := mother.ID
	subAccount, err = uc.midazClient.CreateAccount(ctx, &midaz.CreateAccountInput{
		Name:            subAccountName(bankName, bankAccount),
		ParentAccountID: &parentID,
		EntityID:        mother.EntityID,
		AssetCode:       mother.AssetCode,
		Alias:           &subAlias,
		Type:            uc.accountType(),
		Metadata:        metadata,
	})
	if err != nil {
		return nil, rollback(fmt.Errorf("failed to create Open Finance subaccount %s under %s: %w", subAlias, mother.AliasValue(), err))
	}
	if subAccount.Alias == nil {
		subAccount.Alias = &subAlias
	}

	// 5. Save the connection.
	now := time.Now().UTC()
	conn := &domain.BankConnection{
		ID:                               uuid.New().String(),
		CompanyID:                        cmd.CompanyID,
		Provider:                         "pluggy",
		BankCompe:                        bankName,
		BankAccountID:                    cmd.AccountID,
		MidazAccountAlias:                subAccount.AliasValue(),
		MotherAccountID:                  mother.ID,
		MotherAccountAlias:               mother.AliasValue(),
		ReconciliationEnabled:            cmd.ReconciliationEnabled,
		ReconciliationReceivablesAccount: domain.NormalizeAccountAlias(cmd.ReconciliationReceivablesAccount),
		ConsentID:                        cmd.ItemID,
		Status:                           connectionStatus(item.Status),
		CreatedAt:                        now,
		UpdatedAt:                        now,
		OpeningAt:                        openingAt,
		OpeningBalance:                   openingBalance,
	}

	if err := uc.storageRepo.SaveConnection(ctx, conn); err != nil {
		return nil, rollback(fmt.Errorf("failed to save bank connection: %w", err))
	}

	if err := uc.storageRepo.SaveCheckpoint(ctx, &domain.SyncCheckpoint{
		ConnectionID: conn.ID,
		Status:       "IDLE",
		LastSyncedAt: now,
	}); err != nil {
		return nil, fmt.Errorf("connection %s was saved (subaccount %s) but its sync checkpoint could not be created: %w",
			conn.ID, conn.MidazAccountAlias, err)
	}

	return &CreatePluggyConnectionResult{
		Connection:           conn,
		MotherAccount:        mother,
		MotherAccountCreated: motherCreated,
		SubAccount:           subAccount,
	}, nil
}

// ImportMonths is how far back the lines of a new connection are imported.
const ImportMonths = 3

// openingBalance returns the start of the imported period and the balance the account had then: the
// current balance without the lines booked since. Returns nil when the bank does not inform a balance.
func (uc *CreatePluggyConnectionUseCase) openingBalance(ctx context.Context, item *pluggy.PluggyItem, account *domain.BankAccount) (*time.Time, *decimal.Decimal, error) {
	if account.Balance == nil || account.Type == accountTypeCredit {
		return nil, nil, nil
	}
	// While the bank is syncing the lines may be behind the balance, and a posted opening cannot be fixed.
	if err := refuseWhileSyncing(item); err != nil {
		return nil, nil, err
	}

	now := time.Now().UTC()
	from := now.AddDate(0, -ImportMonths, 0).Truncate(24 * time.Hour)
	page, err := uc.pluggyClient.FetchTransactions(ctx, account.ID, from, now, 1, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch the lines of Pluggy account %s: %w", account.ID, err)
	}

	opening := *account.Balance
	for _, tx := range page.Transactions {
		switch {
		case tx.Pending, tx.BookingDateTime.Before(from):
		case tx.CreditDebitType == domain.CreditDebitDebit:
			opening = opening.Add(tx.Amount)
		default:
			opening = opening.Sub(tx.Amount)
		}
	}
	opening = opening.Round(2)
	return &from, &opening, nil
}

func refuseWhileSyncing(item *pluggy.PluggyItem) error {
	if item.Status == pluggy.ItemStatusUpdating {
		return fmt.Errorf("%w: the bank is still sending the data of Pluggy item %s; try again shortly", ErrConflict, item.ID)
	}
	return nil
}

// FindConnection returns a stored connection, or ErrNotFound when it is not the company's.
func (uc *CreatePluggyConnectionUseCase) FindConnection(ctx context.Context, companyID, connectionID string) (*domain.BankConnection, error) {
	if uc.storageRepo == nil {
		return nil, errors.New("storage is not configured")
	}
	conn, err := uc.storageRepo.FindConnectionByID(ctx, connectionID)
	if err != nil {
		return nil, fmt.Errorf("failed to look up connection %s: %w", connectionID, err)
	}
	if conn == nil || conn.ConsentID == "" || (companyID != "" && conn.CompanyID != companyID) {
		return nil, fmt.Errorf("%w: connection %s", ErrNotFound, connectionID)
	}
	return conn, nil
}

// RefreshStatus stores the current status of the Pluggy item in every connection that uses it.
func (uc *CreatePluggyConnectionUseCase) RefreshStatus(ctx context.Context, conn *domain.BankConnection) (string, error) {
	item, err := uc.pluggyClient.GetItem(ctx, conn.ConsentID)
	if err != nil {
		return "", err
	}
	status := connectionStatus(item.Status)
	if err := uc.storageRepo.UpdateConnectionStatus(ctx, conn.ConsentID, status); err != nil {
		return "", fmt.Errorf("failed to update connection %s: %w", conn.ID, err)
	}
	return status, nil
}

func (uc *CreatePluggyConnectionUseCase) validate(cmd *CreatePluggyConnectionCommand) error {
	if cmd == nil {
		return fmt.Errorf("%w: empty payload", ErrInvalidInput)
	}

	cmd.ItemID = strings.TrimSpace(cmd.ItemID)
	cmd.AccountID = strings.TrimSpace(cmd.AccountID)
	cmd.MotherAccountID = strings.TrimSpace(cmd.MotherAccountID)
	cmd.MotherAccountAlias = strings.TrimSpace(cmd.MotherAccountAlias)
	cmd.MidazAccountAlias = strings.TrimSpace(cmd.MidazAccountAlias)

	if cmd.ItemID == "" || cmd.AccountID == "" {
		return fmt.Errorf("%w: itemId and accountId are required", ErrInvalidInput)
	}

	existing := cmd.MotherAccountID != "" || cmd.MotherAccountAlias != ""
	if existing == (cmd.NewMotherAccount != nil) {
		return fmt.Errorf("%w: provide either an existing mother account (motherAccountId or motherAccountAlias) or newMotherAccount, not both", ErrInvalidInput)
	}
	if cmd.MotherAccountID != "" && cmd.MotherAccountAlias != "" {
		return fmt.Errorf("%w: provide motherAccountId or motherAccountAlias, not both", ErrInvalidInput)
	}
	if cmd.MotherAccountID != "" {
		if _, err := uuid.Parse(cmd.MotherAccountID); err != nil {
			return fmt.Errorf("%w: motherAccountId must be a UUID", ErrInvalidInput)
		}
	}

	if nm := cmd.NewMotherAccount; nm != nil {
		nm.Name = strings.TrimSpace(nm.Name)
		nm.Alias = strings.TrimSpace(nm.Alias)
		if nm.Name == "" {
			return fmt.Errorf("%w: newMotherAccount.name is required", ErrInvalidInput)
		}
		doc, err := NormalizeCNPJ(nm.Document)
		if err != nil {
			return fmt.Errorf("%w: newMotherAccount.document: %v", ErrInvalidInput, err)
		}
		nm.Document = doc
		if cmd.CompanyID != "" {
			own, err := NormalizeCNPJ(cmd.CompanyDocument)
			if err != nil {
				return fmt.Errorf("%w: company document: %v", ErrInvalidInput, err)
			}
			if doc != own {
				return fmt.Errorf("%w: newMotherAccount.document must be the CNPJ of the company", ErrInvalidInput)
			}
		}
		if nm.Alias != "" {
			alias, err := NormalizeAlias(nm.Alias)
			if err != nil {
				return fmt.Errorf("%w: newMotherAccount.alias: %v", ErrInvalidInput, err)
			}
			nm.Alias = alias
		}
	}

	if cmd.MidazAccountAlias != "" {
		alias, err := NormalizeAlias(cmd.MidazAccountAlias)
		if err != nil {
			return fmt.Errorf("%w: midazAccountAlias: %v", ErrInvalidInput, err)
		}
		cmd.MidazAccountAlias = alias
	}

	return nil
}

func (uc *CreatePluggyConnectionUseCase) resolveMotherAccount(ctx context.Context, cmd *CreatePluggyConnectionCommand) (*domain.MidazAccount, bool, error) {
	if cmd.NewMotherAccount == nil {
		var (
			mother *domain.MidazAccount
			err    error
			ref    string
		)
		if cmd.MotherAccountID != "" {
			ref = cmd.MotherAccountID
			mother, err = uc.midazClient.GetAccountByID(ctx, cmd.MotherAccountID)
		} else {
			ref, err = NormalizeAlias(cmd.MotherAccountAlias)
			if err != nil {
				return nil, false, fmt.Errorf("%w: motherAccountAlias: %v", ErrInvalidInput, err)
			}
			mother, err = uc.midazClient.GetAccountByAlias(ctx, ref)
		}
		if errors.Is(err, midaz.ErrAccountNotFound) || (err == nil && !companyOwns(cmd.CompanyID, mother)) {
			return nil, false, fmt.Errorf("%w: mother account %s does not exist in Midaz", ErrNotFound, ref)
		}
		if err != nil {
			return nil, false, fmt.Errorf("failed to load mother account %s: %w", ref, err)
		}
		if mother.ParentAccountID != nil && *mother.ParentAccountID != "" {
			return nil, false, fmt.Errorf("%w: account %s is itself a subaccount and cannot be used as mother account", ErrInvalidInput, ref)
		}
		return mother, false, nil
	}

	nm := cmd.NewMotherAccount

	// A CNPJ has a single mother account.
	mothers, err := uc.midazClient.ListMotherAccounts(ctx, "")
	if err != nil {
		return nil, false, fmt.Errorf("failed to list mother accounts: %w", err)
	}
	for i := range mothers {
		if metadataString(mothers[i].Metadata, midaz.MetadataDocument) == nm.Document {
			if !companyOwns(cmd.CompanyID, &mothers[i]) {
				return nil, false, fmt.Errorf("%w: CNPJ %s already has a mother account that is not linked to this company",
					ErrConflict, FormatCNPJ(nm.Document))
			}
			return nil, false, fmt.Errorf("%w: CNPJ %s already has mother account %s; select it instead of creating a new one",
				ErrConflict, FormatCNPJ(nm.Document), mothers[i].AliasValue())
		}
	}

	alias := nm.Alias
	if alias == "" {
		alias, err = NormalizeAlias("@" + Slugify(nm.Name))
		if err != nil {
			return nil, false, fmt.Errorf("%w: cannot build an alias from name %q: %v", ErrInvalidInput, nm.Name, err)
		}
	}

	taken, err := uc.aliasTaken(ctx, alias)
	if err != nil {
		return nil, false, err
	}
	if taken {
		return nil, false, fmt.Errorf("%w: alias %s is already used by another Midaz account; choose another alias or select the existing account", ErrConflict, alias)
	}

	document := nm.Document
	metadata := map[string]any{
		midaz.MetadataRole:     midaz.RoleMotherAccount,
		midaz.MetadataDocument: document,
		midaz.MetadataSource:   midaz.SourceName,
	}
	if cmd.CompanyID != "" {
		metadata[midaz.MetadataCompanyID] = cmd.CompanyID
	}
	mother, err := uc.midazClient.CreateAccount(ctx, &midaz.CreateAccountInput{
		Name:      nm.Name,
		EntityID:  &document,
		AssetCode: ConnectionAssetCode,
		Alias:     &alias,
		Type:      uc.accountType(),
		Metadata:  metadata,
	})
	if err != nil {
		return nil, false, fmt.Errorf("failed to create mother account %s: %w", alias, err)
	}
	if mother.Alias == nil {
		mother.Alias = &alias
	}
	if mother.Metadata == nil {
		mother.Metadata = metadata
	}
	return mother, true, nil
}

// companyOwns reports whether the account may be used for the company. Without a company (internal
// caller) every account may.
func companyOwns(companyID string, acc *domain.MidazAccount) bool {
	return companyID == "" || metadataString(acc.Metadata, midaz.MetadataCompanyID) == companyID
}

// checkReceivablesAccount refuses pairing the connection with another company's receivables.
func (uc *CreatePluggyConnectionUseCase) checkReceivablesAccount(ctx context.Context, cmd *CreatePluggyConnectionCommand) error {
	alias := domain.NormalizeAccountAlias(cmd.ReconciliationReceivablesAccount)
	if cmd.CompanyID == "" || alias == "" {
		return nil
	}
	acc, err := uc.midazClient.GetAccountByAlias(ctx, alias)
	if errors.Is(err, midaz.ErrAccountNotFound) || (err == nil && !companyOwns(cmd.CompanyID, acc)) {
		return fmt.Errorf("%w: receivables account %s", ErrNotFound, alias)
	}
	if err != nil {
		return fmt.Errorf("failed to load receivables account %s: %w", alias, err)
	}
	return nil
}

func (uc *CreatePluggyConnectionUseCase) resolveSubAccountAlias(
	ctx context.Context,
	cmd *CreatePluggyConnectionCommand,
	mother *domain.MidazAccount,
	bankName string,
	bankAccount *domain.BankAccount,
) (string, error) {
	if cmd.MidazAccountAlias != "" {
		taken, err := uc.aliasTaken(ctx, cmd.MidazAccountAlias)
		if err != nil {
			return "", err
		}
		if taken {
			return "", fmt.Errorf("%w: alias %s is already used by another Midaz account", ErrConflict, cmd.MidazAccountAlias)
		}
		return cmd.MidazAccountAlias, nil
	}

	base := strings.TrimPrefix(mother.AliasValue(), "@")
	if base == "" {
		base = Slugify(mother.Name)
	}
	candidates := []string{"@" + base + "_of_" + Slugify(bankName)}
	if suffix := digitsSuffix(bankAccount.Number, 4); suffix != "" {
		candidates = append(candidates, candidates[0]+"_"+suffix)
	}

	for _, c := range candidates {
		alias, err := NormalizeAlias(c)
		if err != nil {
			return "", fmt.Errorf("%w: cannot build subaccount alias %q: %v", ErrInvalidInput, c, err)
		}
		existing, err := uc.midazClient.GetAccountByAlias(ctx, alias)
		if errors.Is(err, midaz.ErrAccountNotFound) {
			return alias, nil
		}
		if err != nil {
			return "", fmt.Errorf("failed to check alias %s in Midaz: %w", alias, err)
		}
		// The provider gives new IDs to the account and to its lines when the bank is connected again, so
		// only the account number tells it is the same one. Its lines would be posted twice.
		if sameBankAccount(existing, bankAccount) {
			return "", fmt.Errorf("%w: bank account is already connected as %s", ErrConflict, alias)
		}
	}

	return "", fmt.Errorf("%w: aliases %s are already used in Midaz; send midazAccountAlias to choose one",
		ErrConflict, strings.Join(candidates, ", "))
}

// sameBankAccount tells whether the subaccount was created for this account of the same bank.
func sameBankAccount(acc *domain.MidazAccount, account *domain.BankAccount) bool {
	return account.Number != "" &&
		metadataString(acc.Metadata, metadataBankAccountNumber) == account.Number &&
		metadataString(acc.Metadata, metadataBankBranch) == account.BranchCode
}

func (uc *CreatePluggyConnectionUseCase) aliasTaken(ctx context.Context, alias string) (bool, error) {
	_, err := uc.midazClient.GetAccountByAlias(ctx, alias)
	if errors.Is(err, midaz.ErrAccountNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to check alias %s in Midaz: %w", alias, err)
	}
	return true, nil
}

func (uc *CreatePluggyConnectionUseCase) accountType() string {
	if uc.cfg != nil && strings.TrimSpace(uc.cfg.MidazAccountType) != "" {
		return strings.TrimSpace(uc.cfg.MidazAccountType)
	}
	return DefaultMidazAccountType
}

// connectionStatus translates the Pluggy item status. An item that is synced or syncing is ACTIVE, the
// only status the sync worker picks up. The others are kept until an item/updated webhook clears them.
func connectionStatus(s pluggy.ItemStatus) string {
	switch s {
	case pluggy.ItemStatusUpdated, pluggy.ItemStatusUpdating:
		return "ACTIVE"
	default:
		return string(s)
	}
}

func subAccountName(bankName string, acc *domain.BankAccount) string {
	parts := []string{bankName}
	if acc.BranchCode != "" {
		parts = append(parts, "Ag "+acc.BranchCode)
	}
	if acc.Number != "" {
		parts = append(parts, "Conta "+acc.Number)
	}
	return strings.Join(parts, " - ") + " (Open Finance)"
}

func metadataString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func digitsSuffix(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) > n {
		return d[len(d)-n:]
	}
	return d
}
