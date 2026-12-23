package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// ErrSyncConnectionNotFound is returned when no bank connection exists for the requested account.
var ErrSyncConnectionNotFound = errors.New("sync: no bank connection found for account")

// SyncTransactionsInput defines the arguments for running a synchronization cycle.
type SyncTransactionsInput struct {
	CompanyID               string // Optional: refuse connections of any other company
	BankAccountID           string
	TargetMidazAccountAlias string
	FromDate                time.Time
	ToDate                  time.Time
	PageSize                int
}

// SyncResult captures the statistics of a completed sync cycle.
type SyncResult struct {
	BankAccountID  string    `json:"bankAccountId"`
	RecordsFetched int       `json:"recordsFetched"`
	RecordsPosted  int       `json:"recordsPosted"`
	RecordsHeld    int       `json:"recordsHeld"` // credits awaiting reconciliation (not posted to Midaz)
	RecordsSkipped int       `json:"recordsSkipped"`
	RecordsFailed  int       `json:"recordsFailed"`
	SyncedAt       time.Time `json:"syncedAt"`
}

// SyncTransactionsUseCase coordinates the pull from provider and the idempotent push to Midaz.
// When the bank account belongs to a stored connection with reconciliation enabled, credits are
// held (not posted) until the external reconciler decides their source account.
type SyncTransactionsUseCase struct {
	provider    domain.OpenFinanceProvider
	midazClient *midaz.Client
	storage     domain.StorageRepository
	ledger      LedgerPoster // defaults to midazClient
}

// NewSyncTransactionsUseCase creates a new SyncTransactionsUseCase.
// storageRepo is used for deduplication against processed_transactions, the same table
// consulted by the background worker and the Pluggy webhook.
func NewSyncTransactionsUseCase(provider domain.OpenFinanceProvider, midazClient *midaz.Client, storageRepo domain.StorageRepository) *SyncTransactionsUseCase {
	return &SyncTransactionsUseCase{
		provider:    provider,
		midazClient: midazClient,
		storage:     storageRepo,
	}
}

// Execute pulls transactions from the provider and ingests them.
func (uc *SyncTransactionsUseCase) Execute(ctx context.Context, input SyncTransactionsInput) (*SyncResult, error) {
	if input.PageSize <= 0 {
		input.PageSize = 100
	}

	result := &SyncResult{
		BankAccountID: input.BankAccountID,
		SyncedAt:      time.Now().UTC(),
	}

	conn, err := uc.resolveConnection(ctx, input)
	if err != nil {
		return result, err
	}

	var ledger LedgerPoster = uc.midazClient
	if uc.ledger != nil {
		ledger = uc.ledger
	}
	ingestor := NewTransactionIngestor(uc.storage, ledger)

	currentPage := 1
	for {
		page, err := uc.provider.FetchTransactions(ctx, input.BankAccountID, input.FromDate, input.ToDate, currentPage, input.PageSize)
		if err != nil {
			return result, fmt.Errorf("provider error fetching page %d: %w", currentPage, err)
		}

		if page == nil || len(page.Transactions) == 0 {
			break
		}

		result.RecordsFetched += len(page.Transactions)

		for _, tx := range page.Transactions {
			outcome, ingestErr := ingestor.Ingest(ctx, conn, tx)
			if ingestErr != nil && outcome == "" {
				result.RecordsFailed++
				continue
			}
			switch outcome {
			case IngestPosted:
				result.RecordsPosted++
			case IngestHeld:
				result.RecordsHeld++
			case IngestSkippedDuplicate, IngestSkippedBeforeOpening, IngestSkippedPending:
				result.RecordsSkipped++
			}
		}

		if page.TotalPages > 0 && currentPage >= page.TotalPages {
			break
		}
		currentPage++
	}

	return result, nil
}

// CheckAccess returns ErrSyncConnectionNotFound unless the bank account is connected by the company.
func (uc *SyncTransactionsUseCase) CheckAccess(ctx context.Context, companyID, bankAccountID string) error {
	_, err := uc.resolveConnection(ctx, SyncTransactionsInput{CompanyID: companyID, BankAccountID: bankAccountID})
	return err
}

// resolveConnection returns the stored connection of the bank account, so its reconciliation
// flag applies. Storage is mandatory: without processed_transactions the sync could neither
// deduplicate nor hold credits for reconciliation, and would re-post on the next run.
func (uc *SyncTransactionsUseCase) resolveConnection(ctx context.Context, input SyncTransactionsInput) (*domain.BankConnection, error) {
	if uc.storage == nil {
		return nil, fmt.Errorf("sync: storage repository is required for transaction deduplication")
	}

	conn, err := uc.storage.FindConnectionByAccountID(ctx, input.BankAccountID)
	if err != nil {
		return nil, fmt.Errorf("sync: failed to look up connection for account %s: %w", input.BankAccountID, err)
	}
	if conn == nil || conn.IsOver() || (input.CompanyID != "" && conn.CompanyID != input.CompanyID) {
		return nil, fmt.Errorf("%w: %s", ErrSyncConnectionNotFound, input.BankAccountID)
	}
	return conn, nil
}
