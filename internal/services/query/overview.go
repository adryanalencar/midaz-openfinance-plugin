package query

import (
	"context"
	"errors"
	"sync"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// ErrStorageUnavailable is returned when the plugin is running without its database.
var ErrStorageUnavailable = errors.New("storage is not available")

const (
	// detailsTimeout bounds the provider calls below the 15s timeout of the frontend.
	detailsTimeout     = 8 * time.Second
	detailsConcurrency = 5

	statusActive  = "ACTIVE"
	statusExpired = "EXPIRED"
	statusRevoked = "REVOKED"
)

// AccountView is a connected bank account. Balance, number and branch come live from the provider
// and are left out when it cannot inform them.
type AccountView struct {
	ID                    string           `json:"id"` // account ID at the provider, the one POST /v1/sync expects
	ConnectionID          string           `json:"connectionId"`
	Provider              string           `json:"provider"`
	InstitutionName       string           `json:"institutionName"`
	BranchCode            string           `json:"branchCode,omitempty"`
	Number                string           `json:"number,omitempty"`
	Type                  string           `json:"type,omitempty"`
	Balance               *decimal.Decimal `json:"balance,omitempty"`
	MidazAccountAlias     string           `json:"midazAccountAlias"`
	MotherAccountAlias    string           `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled bool             `json:"reconciliationEnabled"`
	Status                string           `json:"status"`
	LastSyncAt            *time.Time       `json:"lastSyncAt,omitempty"`
	LastSyncStatus        string           `json:"lastSyncStatus,omitempty"`
}

// ConsentView is one authorization given at a bank. It may cover several accounts.
// The provider's consent ID is a credential-like reference and is deliberately not exposed.
type ConsentView struct {
	ID          string     `json:"id"` // ID of the first connection made with this consent
	Institution string     `json:"institution"`
	Provider    string     `json:"provider"`
	Status      string     `json:"status"`
	Permissions []string   `json:"permissions"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	AccountIDs  []string   `json:"accountIds"`
}

// TransactionView is a bank statement line already ingested by the plugin.
type TransactionView struct {
	ID                   string          `json:"id"`
	ConnectionID         string          `json:"connectionId"`
	Bank                 string          `json:"bank"`
	Description          string          `json:"description"`
	CounterpartyName     string          `json:"counterpartyName,omitempty"` // who sent a credit or received a debit
	PaymentType          string          `json:"paymentType,omitempty"`      // PIX, TED, BOLETO...
	Type                 string          `json:"type"`                       // CREDIT or DEBIT
	Amount               decimal.Decimal `json:"amount"`                     // always positive, see Type
	BookingDate          *time.Time      `json:"bookingDateTime,omitempty"`
	Status               string          `json:"status"`
	ReconciliationFlag   bool            `json:"reconciliationFlag"`
	MidazTransactionCode string          `json:"midazTransactionCode,omitempty"`
	SyncedAt             time.Time       `json:"syncedAt"`
}

// OverviewUseCase answers the read-only screens: accounts, consents and statement.
type OverviewUseCase struct {
	repo    domain.OverviewRepository
	details domain.ConnectionDetailsProvider
	logger  libLog.Logger
	now     func() time.Time
}

// NewOverviewUseCase creates the use case. repo is nil when the database is unavailable. provider is
// only consulted when it implements domain.ConnectionDetailsProvider.
func NewOverviewUseCase(repo domain.OverviewRepository, provider domain.OpenFinanceProvider, logger libLog.Logger) *OverviewUseCase {
	if logger == nil {
		logger = &libLog.NoneLogger{}
	}
	details, _ := provider.(domain.ConnectionDetailsProvider)
	return &OverviewUseCase{repo: repo, details: details, logger: logger, now: time.Now}
}

// ListAccounts returns the connected bank accounts of a company, or all of them without companyID.
func (uc *OverviewUseCase) ListAccounts(ctx context.Context, companyID string) ([]AccountView, error) {
	conns, err := uc.connections(ctx, companyID)
	if err != nil {
		return nil, err
	}

	byID := map[string]domain.BankAccount{}
	var mu sync.Mutex
	uc.forEachConsent(ctx, detailsTimeout, conns, func(ctx context.Context, consentID string) error {
		accounts, err := uc.details.ListAccounts(ctx, consentID)
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		for _, a := range accounts {
			byID[a.ID] = a
		}
		return nil
	})

	views := make([]AccountView, 0, len(conns))
	for _, c := range conns {
		bank := byID[c.BankAccountID] // zero value when the provider did not answer
		views = append(views, AccountView{
			ID:                    c.BankAccountID,
			ConnectionID:          c.ID,
			Provider:              c.Provider,
			InstitutionName:       c.BankName,
			BranchCode:            bank.BranchCode,
			Number:                bank.Number,
			Type:                  bank.Type,
			Balance:               bank.Balance,
			MidazAccountAlias:     c.MidazAccountAlias,
			MotherAccountAlias:    c.MotherAccountAlias,
			ReconciliationEnabled: c.ReconciliationEnabled,
			Status:                c.Status,
			LastSyncAt:            c.LastSyncAt,
			LastSyncStatus:        c.LastSyncStatus,
		})
	}
	return views, nil
}

// ListConsents groups the connections by the consent that authorized them.
func (uc *OverviewUseCase) ListConsents(ctx context.Context, companyID string) ([]ConsentView, error) {
	conns, err := uc.connections(ctx, companyID)
	if err != nil {
		return nil, err
	}

	byConsent := map[string]*domain.BankConsent{}
	var mu sync.Mutex
	uc.forEachConsent(ctx, detailsTimeout, conns, func(ctx context.Context, consentID string) error {
		consent, err := uc.details.GetConsent(ctx, consentID)
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		byConsent[consentID] = consent
		return nil
	})

	views := make([]ConsentView, 0, len(conns))
	index := map[string]int{}
	for _, c := range conns {
		key := c.Provider + "|" + c.ConsentID
		if c.ConsentID == "" {
			key = c.ID // nothing to group by
		}
		if i, ok := index[key]; ok {
			views[i].AccountIDs = append(views[i].AccountIDs, c.BankAccountID)
			continue
		}

		view := ConsentView{
			ID:          c.ID,
			Institution: c.BankName,
			Provider:    c.Provider,
			Status:      consentStatus(c.Status),
			Permissions: []string{},
			CreatedAt:   c.CreatedAt,
			AccountIDs:  []string{c.BankAccountID},
		}
		if consent := byConsent[c.ConsentID]; consent != nil && uc.canDescribe(c) {
			view.CreatedAt = consent.CreatedAt
			view.ExpiresAt = consent.ExpiresAt
			if consent.Permissions != nil {
				view.Permissions = consent.Permissions
			}
			switch {
			case consent.RevokedAt != nil:
				view.Status = statusRevoked
			case consent.ExpiresAt != nil && !consent.ExpiresAt.After(uc.now()):
				view.Status = statusExpired
			}
		}
		index[key] = len(views)
		views = append(views, view)
	}
	return views, nil
}

// ListTransactions returns one page of the statement, newest first, and the totals of the filter.
func (uc *OverviewUseCase) ListTransactions(ctx context.Context, filter domain.StatementFilter) ([]TransactionView, *domain.StatementTotals, error) {
	if uc.repo == nil {
		return nil, nil, ErrStorageUnavailable
	}
	lines, totals, err := uc.repo.ListStatement(ctx, filter)
	if err != nil {
		return nil, nil, err
	}

	views := make([]TransactionView, 0, len(lines))
	for i := range lines {
		l := &lines[i]
		view := TransactionView{
			ID:                   l.BankTransactionID,
			ConnectionID:         l.ConnectionID,
			Bank:                 l.BankName,
			Type:                 domain.CreditDebitType(l.CreditDebit).Direction(),
			Amount:               l.Amount.Abs(),
			Status:               l.Status,
			ReconciliationFlag:   l.IsCardReconciliation(),
			MidazTransactionCode: l.MidazTransactionCode,
			SyncedAt:             l.SyncedAt,
		}
		if l.Transaction != nil {
			view.Description = l.Transaction.Description
			view.CounterpartyName = l.Transaction.CounterpartyName
			view.PaymentType = l.Transaction.PaymentType
		}
		if !l.BookingDate.IsZero() {
			view.BookingDate = &l.BookingDate
		}
		views = append(views, view)
	}
	return views, totals, nil
}

func (uc *OverviewUseCase) connections(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	if uc.repo == nil {
		return nil, ErrStorageUnavailable
	}
	return uc.repo.ListConnections(ctx, companyID)
}

func (uc *OverviewUseCase) canDescribe(c domain.ConnectionOverview) bool {
	return uc.details != nil && !domain.ConnectionIsOver(c.Status) && c.ConsentID != "" && c.Provider == uc.details.GetName()
}

// forEachConsent calls the provider once per distinct consent. A provider failure is logged and only
// leaves the live fields empty: the stored connections must still be listed when the bank is down.
func (uc *OverviewUseCase) forEachConsent(ctx context.Context, timeout time.Duration, conns []domain.ConnectionOverview, fn func(context.Context, string) error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var wg sync.WaitGroup
	slots := make(chan struct{}, detailsConcurrency)
	seen := map[string]bool{}
	for _, c := range conns {
		if !uc.canDescribe(c) || seen[c.ConsentID] {
			continue
		}
		seen[c.ConsentID] = true

		wg.Add(1)
		go func(connectionID, consentID string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := fn(ctx, consentID); err != nil {
				uc.logger.Warnf("Provider details unavailable for connection %s: %v", connectionID, err)
			}
		}(c.ID, c.ConsentID)
	}
	wg.Wait()
}

// consentStatus translates the item status Pluggy reports at connection time: an item that is
// UPDATED or UPDATING has a valid authorization. Every other status is shown as stored.
func consentStatus(stored string) string {
	switch stored {
	case "UPDATED", "UPDATING":
		return statusActive
	default:
		return stored
	}
}
