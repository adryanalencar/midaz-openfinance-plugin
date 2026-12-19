package command

import (
	"context"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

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
func NewSyncTransactionsUseCase(provider domain.OpenFinanceProvider, midazClient *midaz.Client) *SyncTransactionsUseCase {
	return &SyncTransactionsUseCase{
		provider:    provider,
		midazClient: midazClient,
	}
}

// WithStorage enables connection lookup, deduplication and reconciliation holding.
func (uc *SyncTransactionsUseCase) WithStorage(storage domain.StorageRepository) *SyncTransactionsUseCase {
	uc.storage = storage
	return uc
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
			case IngestSkippedDuplicate:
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

// resolveConnection uses the stored connection for the bank account when there is one (so its
// reconciliation flag and clearing account apply). Without a stored connection the manual sync
// keeps its previous behaviour: direct posting to the target alias given in the request.
func (uc *SyncTransactionsUseCase) resolveConnection(ctx context.Context, input SyncTransactionsInput) (*domain.BankConnection, error) {
	if uc.storage != nil {
		conn, err := uc.storage.FindConnectionByAccountID(ctx, input.BankAccountID)
		if err != nil {
			return nil, fmt.Errorf("failed to look up bank connection for %s: %w", input.BankAccountID, err)
		}
		if conn != nil {
			if conn.ClearingAccountAlias == "" {
				conn.ClearingAccountAlias = input.ClearingAccountAlias
			}
			return conn, nil
		}
	}

	return &domain.BankConnection{
		BankAccountID:        input.BankAccountID,
		MidazAccountAlias:    input.TargetMidazAccountAlias,
		ClearingAccountAlias: input.ClearingAccountAlias,
	}, nil
}
