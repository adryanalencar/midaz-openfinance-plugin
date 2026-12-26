package domain

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

// ConnectionOverview is the read model of a bank connection. Tokens are never loaded into it.
type ConnectionOverview struct {
	ID                    string
	CompanyID             string // empty for connections created before companies existed
	Provider              string
	BankName              string
	BankAccountID         string
	MidazAccountAlias     string
	MotherAccountAlias    string
	ReconciliationEnabled bool
	ConsentID             string
	Status                string
	CreatedAt             time.Time
	LastSyncAt            *time.Time // nil when nothing was synced yet
	LastSyncStatus        string     // status of the sync checkpoint, empty when there is none
}

// StatementFilter narrows the statement.
type StatementFilter struct {
	CompanyID    string // Optional: only connections of this company
	ConnectionID string
	Direction    string     // CREDIT or DEBIT, empty for both
	Search       string     // part of the description, whatever the case
	From         *time.Time // first booking day, UTC
	To           *time.Time // last booking day, included
	Limit        int
	Offset       int
}

// StatementTotals covers every line of the filter, not only the page. The opening balance is counted
// but left out of the amounts: it is what the account had, not money that came in.
type StatementTotals struct {
	Count  int
	Credit decimal.Decimal
	Debit  decimal.Decimal
}

// StatementLine is an ingested bank line plus the bank it came from.
type StatementLine struct {
	ProcessedTransaction
	BankName  string
	CompanyID string
}

// LedgerLine is money that moved in a bank account, as Midaz has it.
type LedgerLine struct {
	BankTransactionID  string // the id of the bank, or of the Midaz operation when it did not come from the bank
	MidazTransactionID string
	Direction          string          // CREDIT or DEBIT
	Amount             decimal.Decimal // always positive
	BookedAt           time.Time
	Description        string
	CounterpartyName   string
	PaymentType        string
}

// LedgerStatement reads the statement of an account from Midaz, the source of truth for what moved.
type LedgerStatement interface {
	// ListBankLines returns what moved between two days, both included, in no particular order.
	ListBankLines(ctx context.Context, accountAlias string, from, to time.Time) ([]LedgerLine, error)
}

// SyncSummary aggregates what was ingested so far across all connections.
type SyncSummary struct {
	AccountsTracked   int
	TotalTransactions int
	FailedConnections int // connections whose last sync failed
	LastSyncAt        *time.Time
}

// OverviewRepository holds the read-only queries behind the plugin screens.
// An empty companyID covers every company.
type OverviewRepository interface {
	ListConnections(ctx context.Context, companyID string) ([]ConnectionOverview, error)
	// FindLines returns, by bank id, where the reconciliation of the lines stands.
	FindLines(ctx context.Context, bankTxIDs []string) (map[string]ProcessedTransaction, error)
	// ListLineChanges returns the lines of every company ingested after (since, afterID), oldest first, without the opening balances.
	ListLineChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]StatementLine, error)
	GetSyncSummary(ctx context.Context, companyID string) (*SyncSummary, error)
}

// BankConsent is the authorization the account holder gave at the bank.
type BankConsent struct {
	Permissions []string
	CreatedAt   time.Time
	ExpiresAt   *time.Time // nil when the consent does not expire
	RevokedAt   *time.Time
}

// ConnectionDetailsProvider is implemented by providers that can describe a stored connection from
// its consent ID alone. The direct Open Finance provider cannot: it needs the bank access token.
type ConnectionDetailsProvider interface {
	GetName() string
	ListAccounts(ctx context.Context, consentID string) ([]BankAccount, error)
	// GetConsent returns the most recent consent, or nil when the provider has none.
	GetConsent(ctx context.Context, consentID string) (*BankConsent, error)
}

// Direction values exposed by the API, whatever the provider wording (CREDITO/DEBITO).
const (
	DirectionCredit = "CREDIT"
	DirectionDebit  = "DEBIT"
)

// Direction translates the stored credit/debit type.
func (t CreditDebitType) Direction() string {
	if t == CreditDebitDebit {
		return DirectionDebit
	}
	return DirectionCredit
}

// IsCardReconciliation reports whether the line is, or may still turn out to be, a card settlement:
// waiting for the reconciler, or already posted against a receivables account.
func (t *ProcessedTransaction) IsCardReconciliation() bool {
	switch t.Status {
	case TxStatusAwaitingReconciliation, TxStatusSettledViaReceivables:
		return true
	case TxStatusPostedAfterReconciliation:
		return t.SourceAccountAlias != "" && t.SourceAccountAlias != ExternalBRLAccountAlias
	default:
		return false
	}
}
