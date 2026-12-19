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
	BankAccountID           string
	TargetMidazAccountAlias string
	ClearingAccountAlias    string
	FromDate                time.Time
	ToDate                  time.Time
	PageSize                int
}

// SyncResult captures the statistics of a completed sync cycle.
type SyncResult struct {
	BankAccountID string    `json:"bankAccountId"`
	RecordsFetched int       `json:"recordsFetched"`
	RecordsPosted  int       `json:"recordsPosted"`
	RecordsSkipped int       `json:"recordsSkipped"`
	RecordsFailed  int       `json:"recordsFailed"`
	SyncedAt       time.Time `json:"syncedAt"`
}

// SyncTransactionsUseCase coordinates the pull from provider and idempotent double-entry push to Midaz.
type SyncTransactionsUseCase struct {
	provider    domain.OpenFinanceProvider
	midazClient *midaz.Client
	storageRepo domain.StorageRepository
}

// NewSyncTransactionsUseCase creates a new SyncTransactionsUseCase.
// storageRepo is used for deduplication against processed_transactions, the same table
// consulted by the background worker and the Pluggy webhook.
func NewSyncTransactionsUseCase(provider domain.OpenFinanceProvider, midazClient *midaz.Client, storageRepo domain.StorageRepository) *SyncTransactionsUseCase {
	return &SyncTransactionsUseCase{
		provider:    provider,
		midazClient: midazClient,
		storageRepo: storageRepo,
	}
}

// Execute pulls transactions from the provider and posts them to Midaz with double-entry guarantees.
func (uc *SyncTransactionsUseCase) Execute(ctx context.Context, input SyncTransactionsInput) (*SyncResult, error) {
	if input.PageSize <= 0 {
		input.PageSize = 100
	}

	result := &SyncResult{
		BankAccountID: input.BankAccountID,
		SyncedAt:      time.Now().UTC(),
	}

	if uc.storageRepo == nil {
		return result, fmt.Errorf("sync: storage repository is required for transaction deduplication")
	}

	// Resolve the local connection: processed_transactions.connection_id is mandatory, and
	// posting without being able to record the transaction would re-post it on the next sync.
	conn, err := uc.storageRepo.FindConnectionByAccountID(ctx, input.BankAccountID)
	if err != nil {
		return result, fmt.Errorf("sync: failed to look up connection for account %s: %w", input.BankAccountID, err)
	}
	if conn == nil {
		return result, fmt.Errorf("%w: %s", ErrSyncConnectionNotFound, input.BankAccountID)
	}
	connectionID := conn.ID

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
			// 1. Skip transactions already posted by any path (worker, webhook or a previous manual sync).
			processed, checkErr := uc.storageRepo.IsTransactionProcessed(ctx, tx.ID)
			if checkErr != nil {
				// Without the dedup check we cannot know whether it is safe to post.
				result.RecordsFailed++
				continue
			}
			if processed {
				result.RecordsSkipped++
				continue
			}

			// 2. Post to Midaz (X-Idempotency guards against concurrent posts of the same transaction).
			postErr := uc.midazClient.PostDoubleEntryTransaction(ctx, tx, input.TargetMidazAccountAlias, input.ClearingAccountAlias)
			if postErr != nil {
				result.RecordsFailed++
				continue
			}

			// 3. Record it so later syncs, the worker and webhooks skip it.
			_ = uc.storageRepo.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{
				ConnectionID:         connectionID,
				BankTransactionID:    tx.ID,
				MidazTransactionCode: midaz.TransactionCode(tx),
				Amount:               tx.Amount,
				CreditDebit:          string(tx.CreditDebitType),
				SyncedAt:             time.Now().UTC(),
			})
			result.RecordsPosted++
		}

		if page.TotalPages > 0 && currentPage >= page.TotalPages {
			break
		}
		currentPage++
	}

	return result, nil
}
