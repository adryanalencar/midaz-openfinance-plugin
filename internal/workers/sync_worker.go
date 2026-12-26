package workers

import (
	"context"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
)

// SyncWorker continuously monitors active bank connections and imports transactions into Midaz.
type SyncWorker struct {
	cfg         *bootstrap.Config
	storageRepo domain.StorageRepository
	provider    domain.OpenFinanceProvider
	midazClient *midaz.Client
	logger      libLog.Logger
	triggerChan chan struct{}
}

// NewSyncWorker creates a new automated background synchronization worker.
func NewSyncWorker(
	cfg *bootstrap.Config,
	storageRepo domain.StorageRepository,
	provider domain.OpenFinanceProvider,
	midazClient *midaz.Client,
	logger libLog.Logger,
) *SyncWorker {
	return &SyncWorker{
		cfg:         cfg,
		storageRepo: storageRepo,
		provider:    provider,
		midazClient: midazClient,
		logger:      logger,
		triggerChan: make(chan struct{}, 10),
	}
}

// TriggerNow triggers an immediate sync cycle without waiting for the next timer tick.
func (w *SyncWorker) TriggerNow() {
	select {
	case w.triggerChan <- struct{}{}:
	default:
	}
}

// Start runs the background synchronization loop until context is canceled.
func (w *SyncWorker) Start(ctx context.Context) {
	interval := time.Duration(w.cfg.SyncIntervalMinutes) * time.Minute
	if interval <= 0 {
		interval = 60 * time.Minute
	}

	w.logger.Infof("Starting background Open Finance Sync Worker (Interval: %v)", interval)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Initial immediate sync on worker startup
	w.runSyncCycle(ctx)

	for {
		select {
		case <-ctx.Done():
			w.logger.Infof("Sync worker stopping due to context cancellation")
			return
		case <-ticker.C:
			w.runSyncCycle(ctx)
		case <-w.triggerChan:
			w.logger.Infof("Manual sync trigger received, executing sync cycle")
			w.runSyncCycle(ctx)
		}
	}
}

func (w *SyncWorker) runSyncCycle(ctx context.Context) {
	if err := command.NewTransactionIngestor(w.storageRepo, w.midazClient).PostUnposted(ctx); err != nil {
		w.logger.Errorf("Failed to post deposits kept out of Midaz by an earlier version: %v", err)
	}

	connections, err := w.storageRepo.ListActiveConnections(ctx)
	if err != nil {
		w.logger.Errorf("Failed to retrieve active bank connections: %v", err)
		return
	}

	if len(connections) == 0 {
		w.logger.Debugf("No active bank connections to sync")
		return
	}

	w.logger.Infof("Executing sync cycle across %d active bank connection(s)", len(connections))

	for _, conn := range connections {
		if ctx.Err() != nil {
			return
		}
		w.syncConnection(ctx, conn)
	}
}

func (w *SyncWorker) syncConnection(ctx context.Context, conn domain.BankConnection) {
	w.logger.Infof("Syncing connection ID %s (Bank COMPE: %s, Account: %s)", conn.ID, conn.BankCompe, conn.BankAccountID)

	checkpoint, err := w.storageRepo.GetCheckpoint(ctx, conn.ID)
	if err != nil {
		w.logger.Errorf("Error retrieving checkpoint for connection %s: %v", conn.ID, err)
		return
	}

	now := time.Now().UTC()
	var fromDate time.Time

	if checkpoint != nil && !checkpoint.LastBookingDate.IsZero() {
		// Lookback window: rewind by configured hours to catch delayed postings
		lookback := time.Duration(w.cfg.LookbackWindowHours) * time.Hour
		fromDate = checkpoint.LastBookingDate.Add(-lookback)
	} else if conn.OpeningAt != nil {
		fromDate = *conn.OpeningAt
	} else {
		// Initial sync
		fromDate = now.AddDate(0, -command.ImportMonths, 0)
	}

	ingestor := command.NewTransactionIngestor(w.storageRepo, w.midazClient)

	// Also here because an account without lines has a balance too.
	if err := ingestor.PostOpeningBalance(ctx, &conn); err != nil {
		w.logger.Errorf("Failed to post the opening balance of connection %s: %v", conn.ID, err)
	}

	currentPage := 1
	pageSize := 100
	totalProcessed := 0
	totalHeld := 0
	latestBookingDate := fromDate
	if checkpoint != nil && checkpoint.LastBookingDate.After(fromDate) {
		latestBookingDate = checkpoint.LastBookingDate // the lookback is for this cycle only
	}
	var firstMissing time.Time // booking date of the oldest line still to be ingested
	missing := func(tx domain.BankTransaction) {
		if firstMissing.IsZero() || tx.BookingDateTime.Before(firstMissing) {
			firstMissing = tx.BookingDateTime
		}
	}
	checkpointStatus := "SUCCESS"

	for {
		page, err := w.provider.FetchTransactions(ctx, conn.BankAccountID, fromDate, now, currentPage, pageSize)
		if err != nil {
			w.logger.Errorf("Provider error fetching transactions for %s: %v", conn.BankAccountID, err)
			checkpointStatus = "FAILED"
			break
		}

		if page == nil || len(page.Transactions) == 0 {
			break
		}

		for _, tx := range page.Transactions {
			outcome, ingestErr := ingestor.Ingest(ctx, &conn, tx)
			if ingestErr != nil {
				w.logger.Errorf("Failed to ingest transaction %s: %v", tx.ID, ingestErr)
				checkpointStatus = "FAILED"
				missing(tx)
			}
			switch outcome {
			case command.IngestPosted:
				totalProcessed++
			case command.IngestAwaiting:
				totalHeld++
			case command.IngestSkippedPending:
				missing(tx)
				continue
			default:
				continue
			}
			if tx.BookingDateTime.After(latestBookingDate) {
				latestBookingDate = tx.BookingDateTime
			}
		}

		if page.TotalPages > 0 && currentPage >= page.TotalPages {
			break
		}
		currentPage++
	}

	// A line the ledger refused, such as a debit above the balance, or that the bank has not settled yet
	// has to be asked for again: moving past it would lose it. The lines already ingested are skipped as
	// duplicates.
	if !firstMissing.IsZero() && firstMissing.Before(latestBookingDate) {
		latestBookingDate = firstMissing
	}

	// Update checkpoint
	if err := w.storageRepo.SaveCheckpoint(ctx, &domain.SyncCheckpoint{
		ConnectionID:    conn.ID,
		LastBookingDate: latestBookingDate,
		Status:          checkpointStatus,
		RecordsSynced:   totalProcessed + totalHeld,
		LastSyncedAt:    now,
	}); err != nil {
		w.logger.Errorf("Failed to save sync checkpoint for connection %s: %v", conn.ID, err)
	}

	w.logger.Infof("Finished sync for connection %s: %d new transaction(s) posted to Midaz, plus %d awaiting reconciliation", conn.ID, totalProcessed, totalHeld)
}
