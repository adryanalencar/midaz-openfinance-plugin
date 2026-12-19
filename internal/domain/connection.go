package domain

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

// BankConnection stores the authorization and link between an external bank and a Midaz account,
// supporting subaccount hierarchy under a Mother Account (CNPJ master) and reconciliation configuration.
type BankConnection struct {
	ID                                string    `json:"id"`
	Provider                          string    `json:"provider"` // "openfinance" or "pluggy"
	BankCompe                         string    `json:"bankCompe"`
	BankAccountID                     string    `json:"bankAccountId"`
	MidazAccountAlias                 string    `json:"midazAccountAlias"`
	MotherAccountID                   string    `json:"motherAccountId,omitempty"`
	MotherAccountAlias                string    `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled             bool      `json:"reconciliationEnabled"`
	ReconciliationReceivablesAccount  string    `json:"reconciliationReceivablesAccount,omitempty"`
	MatcherContextID                  string    `json:"matcherContextId,omitempty"`
	ClearingAccountAlias              string    `json:"clearingAccountAlias,omitempty"`
	ConsentID                         string    `json:"consentId"`
	AccessToken                       string    `json:"accessToken"`
	RefreshToken                      string    `json:"refreshToken"`
	TokenExpiresAt                    time.Time `json:"tokenExpiresAt"`
	Status                            string    `json:"status"` // "ACTIVE", "EXPIRED", "REVOKED"
	CreatedAt                         time.Time `json:"createdAt"`
	UpdatedAt                         time.Time `json:"updatedAt"`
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

// ProcessedTransaction represents an ingested transaction ledger entry for deduplication.
type ProcessedTransaction struct {
	ID                   string          `json:"id"`
	ConnectionID         string          `json:"connectionId"`
	BankTransactionID    string          `json:"bankTransactionId"`
	MidazTransactionCode string          `json:"midazTransactionCode"`
	Amount               decimal.Decimal `json:"amount"`
	CreditDebit          string          `json:"creditDebit"`
	Status               string          `json:"status,omitempty"` // "POSTED_DIRECT", "SETTLED_VIA_RECEIVABLES"
	SyncedAt             time.Time       `json:"syncedAt"`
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

	// Checkpoint operations
	GetCheckpoint(ctx context.Context, connectionID string) (*SyncCheckpoint, error)
	SaveCheckpoint(ctx context.Context, cp *SyncCheckpoint) error

	// Idempotency operations
	IsTransactionProcessed(ctx context.Context, bankTxID string) (bool, error)
	RecordProcessedTransaction(ctx context.Context, tx *ProcessedTransaction) error
}

// ExternalAccount represents an external clearing account in Midaz.
type ExternalAccount struct {
	ID        string `json:"id"`
	Alias     string `json:"alias"`
	Name      string `json:"name"`
	AssetCode string `json:"assetCode"`
	Type      string `json:"type"`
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
