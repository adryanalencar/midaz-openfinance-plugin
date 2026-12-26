package domain

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

// BankConnection stores the authorization and link between an external bank and a Midaz account,
// supporting subaccount hierarchy under a Mother Account (CNPJ master) and reconciliation configuration.
type BankConnection struct {
	ID                               string    `json:"id"`
	CompanyID                        string    `json:"companyId,omitempty"` // Owner company in the Arcv gateway, empty for connections created before companies existed
	Provider                         string    `json:"provider"`            // "openfinance" or "pluggy"
	BankCompe                        string    `json:"bankCompe"`
	BankAccountID                    string    `json:"bankAccountId"`
	MidazAccountAlias                string    `json:"midazAccountAlias"`
	MotherAccountID                  string    `json:"motherAccountId,omitempty"`
	MotherAccountAlias               string    `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled            bool      `json:"reconciliationEnabled"`
	ReconciliationReceivablesAccount string    `json:"reconciliationReceivablesAccount,omitempty"`
	ConsentID                        string    `json:"consentId"`
	AccessToken                      string    `json:"accessToken"`
	RefreshToken                     string    `json:"refreshToken"`
	TokenExpiresAt                   time.Time `json:"tokenExpiresAt"`
	Status                           string    `json:"status"` // "ACTIVE", "EXPIRED", "REVOKED"
	CreatedAt                        time.Time `json:"createdAt"`
	UpdatedAt                        time.Time `json:"updatedAt"`

	// Balance the bank account had at OpeningAt, before the first imported line. Both are nil for
	// connections created before it existed and when the bank does not inform the balance.
	OpeningAt      *time.Time       `json:"openingAt,omitempty"`
	OpeningBalance *decimal.Decimal `json:"openingBalance,omitempty"`
}

// Statuses of a connection that is over. Both can be connected again, see ReopenConnection.
const (
	// ConnectionDisconnected: the bank or the provider ended it.
	ConnectionDisconnected = "DISCONNECTED"
	// ConnectionClosed: the merchant disconnected it. Provider events do not change it anymore.
	ConnectionClosed = "CLOSED"
)

// IsOver tells whether the connection was ended, by the merchant or by the bank.
func (c *BankConnection) IsOver() bool {
	return ConnectionIsOver(c.Status)
}

// ConnectionIsOver is BankConnection.IsOver for a status alone.
func ConnectionIsOver(status string) bool {
	return status == ConnectionClosed || status == ConnectionDisconnected
}

// SyncCheckpoint records the incremental cursor for continuous bank sync.
type SyncCheckpoint struct {
	ID              string    `json:"id"`
	ConnectionID    string    `json:"connectionId"`
	LastBookingDate time.Time `json:"lastBookingDate"`
	PaginationKey   string    `json:"paginationKey"`
	Status          string    `json:"status"` // "IDLE", "RUNNING", "SUCCESS", "FAILED"
	RecordsSynced   int       `json:"recordsSynced"`
	LastSyncedAt    time.Time `json:"lastSyncedAt"`
}

// Processed transaction statuses.
const (
	// TxStatusPostedDirect: posted to Midaz right away against the connection's clearing account.
	TxStatusPostedDirect = "POSTED_DIRECT"
	// TxStatusAwaitingReconciliation: credit on a connection with reconciliation enabled. It is in Midaz
	// like any other line; what waits, without a timeout, is the external reconciler telling whether it
	// is the money of sales.
	TxStatusAwaitingReconciliation = "AWAITING_RECONCILIATION"
	// TxStatusPostedAfterReconciliation: the reconciler decided it is not the money of sales.
	TxStatusPostedAfterReconciliation = "POSTED_AFTER_RECONCILIATION"
	// TxStatusSettledViaReceivables: the receivables plugin wrote off the sales this deposit paid.
	TxStatusSettledViaReceivables = "SETTLED_VIA_RECEIVABLES"
)

// ProcessedTransaction records that a bank line was posted to Midaz, which is where the money and the
// statement are. It is the deduplication record and keeps where the reconciliation of the line stands.
type ProcessedTransaction struct {
	ID                   string           `json:"id"`
	ConnectionID         string           `json:"connectionId"`
	BankTransactionID    string           `json:"bankTransactionId"`
	MidazTransactionCode string           `json:"midazTransactionCode,omitempty"`      // empty only for deposits ingested before they were posted on arrival
	SettlementCode       string           `json:"settlementTransactionCode,omitempty"` // Midaz transaction that wrote off the sales
	Amount               decimal.Decimal  `json:"amount"`
	CreditDebit          string           `json:"creditDebit"`
	Status               string           `json:"status,omitempty"`             // see TxStatus* constants; empty means POSTED_DIRECT
	SourceAccountAlias   string           `json:"sourceAccountAlias,omitempty"` // Midaz account on the other side
	BookingDate          time.Time        `json:"bookingDate,omitempty"`
	Transaction          *BankTransaction `json:"transaction,omitempty"` // as the bank sent it
	SyncedAt             time.Time        `json:"syncedAt"`
	ResolvedAt           *time.Time       `json:"resolvedAt,omitempty"`
}

// HeldTransactionFilter narrows the listing of lines awaiting reconciliation.
type HeldTransactionFilter struct {
	CompanyID    string // Optional: only connections of this company
	ConnectionID string
	Limit        int
	Offset       int
}

// HeldTransactionRepository manages the bank lines awaiting reconciliation.
type HeldTransactionRepository interface {
	FindProcessedTransaction(ctx context.Context, bankTxID string) (*ProcessedTransaction, error)
	ListAwaitingReconciliation(ctx context.Context, filter HeldTransactionFilter) ([]ProcessedTransaction, error)
	// ResolveHeldTransaction records what the reconciler decided about a line that was awaiting.
	// Returns false when it is not (or no longer) awaiting.
	ResolveHeldTransaction(ctx context.Context, bankTxID, status, settlementCode string) (bool, error)
}

// StorageRepository defines the persistence operations for connections, checkpoints, and idempotency.
type StorageRepository interface {
	// Connection operations
	SaveConnection(ctx context.Context, conn *BankConnection) error
	FindConnectionByID(ctx context.Context, id string) (*BankConnection, error)
	FindConnectionByAccountID(ctx context.Context, accountID string) (*BankConnection, error)
	ListActiveConnections(ctx context.Context) ([]BankConnection, error)
	UpdateConnectionTokens(ctx context.Context, id, accessToken, refreshToken string, expiresAt time.Time) error
	UpdateConnectionStatus(ctx context.Context, id, status string) error
	// ListOverConnections returns the connections of a company that ended, see BankConnection.IsOver.
	ListOverConnections(ctx context.Context, companyID string) ([]BankConnection, error)
	// IsConsentShared tells whether a connection that is not over, other than connectionID, uses the consent.
	IsConsentShared(ctx context.Context, consentID, connectionID string) (bool, error)
	// ReopenConnection stores the new bank account ID, consent, status and opening of an ended connection.
	// repeated are the IDs the provider gave now to lines ingested before: they count as processed.
	ReopenConnection(ctx context.Context, conn *BankConnection, repeated []string) error

	// Checkpoint operations
	GetCheckpoint(ctx context.Context, connectionID string) (*SyncCheckpoint, error)
	SaveCheckpoint(ctx context.Context, cp *SyncCheckpoint) error

	// Idempotency operations
	IsTransactionProcessed(ctx context.Context, bankTxID string) (bool, error)
	RecordProcessedTransaction(ctx context.Context, tx *ProcessedTransaction) error
	// ListIngestedLines returns every line of the bank ingested by a connection, without the opening
	// balance and the payload.
	ListIngestedLines(ctx context.Context, connectionID string) ([]ProcessedTransaction, error)
	// ListUnpostedLines returns the deposits that are not in Midaz yet: up to a version of the plugin
	// they were only posted once reconciled.
	ListUnpostedLines(ctx context.Context) ([]ProcessedTransaction, error)
	// RecordPosted writes that one of them now is.
	RecordPosted(ctx context.Context, bankTxID, midazTxCode, sourceAccountAlias string) error
}

// MidazAccount is the subset of a Midaz ledger account used by the plugin.
type MidazAccount struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ParentAccountID *string        `json:"parentAccountId,omitempty"`
	EntityID        *string        `json:"entityId,omitempty"`
	AssetCode       string         `json:"assetCode"`
	Alias           *string        `json:"alias,omitempty"`
	Type            string         `json:"type"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

// AliasValue returns the alias or an empty string.
func (a *MidazAccount) AliasValue() string {
	if a == nil || a.Alias == nil {
		return ""
	}
	return *a.Alias
}
