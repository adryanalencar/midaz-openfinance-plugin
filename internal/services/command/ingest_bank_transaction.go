package command

import (
	"context"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// LedgerPoster posts a single bank line to Midaz. Implemented by *midaz.Client.
type LedgerPoster interface {
	PostDoubleEntryTransaction(ctx context.Context, tx domain.BankTransaction, targetAccountAlias string, counterpartAlias ...string) error
}

// IngestOutcome tells what happened to a bank line.
type IngestOutcome string

const (
	IngestSkippedDuplicate IngestOutcome = "SKIPPED_DUPLICATE"
	IngestPosted           IngestOutcome = "POSTED"
	IngestHeld             IngestOutcome = "HELD_AWAITING_RECONCILIATION"
	// IngestSkippedBeforeOpening: the line is older than the opening balance, which already includes it.
	IngestSkippedBeforeOpening IngestOutcome = "SKIPPED_BEFORE_OPENING"
	// IngestSkippedPending: the bank has not settled the line. It is not recorded, so that it is ingested
	// when the provider sends it again as settled.
	IngestSkippedPending IngestOutcome = "SKIPPED_PENDING"
)

// OpeningBalanceDescription names the opening balance in the statement.
const OpeningBalanceDescription = "Saldo inicial"

// MidazCodeForBankTx is the Midaz transaction code of lines posted by this plugin
// (same as midaz.TransactionCode; Midaz dedup itself relies on the X-Idempotency header).
func MidazCodeForBankTx(bankTxID string) string {
	return "OFP-" + bankTxID
}

// ShouldHoldForReconciliation reports whether a bank line must wait for the external reconciler.
// Only credits (deposits) on connections with reconciliation enabled are held: if the reconciler
// pairs the deposit with receivables, its Midaz source must be the receivables account, and a
// Midaz posting cannot have its source changed afterwards. There is deliberately no timeout.
func ShouldHoldForReconciliation(conn *domain.BankConnection, tx domain.BankTransaction) bool {
	return conn != nil && conn.ReconciliationEnabled && tx.CreditDebitType == domain.CreditDebitCredit
}

// TransactionIngestor is the single entry point used by every sync path (worker, manual sync,
// Pluggy webhook) to bring a bank line into Midaz, or hold it for reconciliation.
type TransactionIngestor struct {
	storage domain.StorageRepository
	ledger  LedgerPoster
	opened  map[string]bool // connections whose opening balance is known to be posted
}

func NewTransactionIngestor(storage domain.StorageRepository, ledger LedgerPoster) *TransactionIngestor {
	return &TransactionIngestor{storage: storage, ledger: ledger, opened: map[string]bool{}}
}

// PostOpeningBalance posts the balance the bank account had before its first imported line, once per
// connection. Without it Midaz would refuse the debits the older balance paid for. A negative balance
// is not posted: a Midaz account cannot go below zero.
func (i *TransactionIngestor) PostOpeningBalance(ctx context.Context, conn *domain.BankConnection) error {
	if conn == nil || conn.OpeningAt == nil || conn.OpeningBalance == nil || !conn.OpeningBalance.IsPositive() || i.opened[conn.ID] {
		return nil
	}
	_, err := i.post(ctx, conn, domain.BankTransaction{
		ID:              domain.OpeningBalancePrefix + conn.ID,
		AccountID:       conn.BankAccountID,
		Amount:          *conn.OpeningBalance,
		CreditDebitType: domain.CreditDebitCredit,
		Description:     OpeningBalanceDescription,
		Currency:        ConnectionAssetCode,
		TransactionDate: *conn.OpeningAt,
		BookingDateTime: *conn.OpeningAt,
	}, false)
	if err != nil {
		return fmt.Errorf("opening balance: %w", err)
	}
	i.opened[conn.ID] = true
	return nil
}

// Ingest leaves out the lines the bank has not settled, makes sure the opening balance is posted,
// deduplicates, then either holds the line (reconciliation enabled + credit) or posts it against
// @external/BRL and records it.
func (i *TransactionIngestor) Ingest(ctx context.Context, conn *domain.BankConnection, tx domain.BankTransaction) (IngestOutcome, error) {
	if conn == nil {
		return "", fmt.Errorf("ingest: bank connection is required")
	}
	if tx.Pending {
		return IngestSkippedPending, nil
	}
	if conn.OpeningAt != nil && tx.BookingDateTime.Before(*conn.OpeningAt) {
		return IngestSkippedBeforeOpening, nil
	}
	if err := i.PostOpeningBalance(ctx, conn); err != nil {
		return "", err
	}

	return i.post(ctx, conn, tx, ShouldHoldForReconciliation(conn, tx))
}

// post records a bank line that was not processed yet, after posting it to Midaz unless it is to be held.
func (i *TransactionIngestor) post(ctx context.Context, conn *domain.BankConnection, tx domain.BankTransaction, hold bool) (IngestOutcome, error) {

	if i.storage != nil {
		processed, err := i.storage.IsTransactionProcessed(ctx, tx.ID)
		if err != nil {
			return "", fmt.Errorf("ingest: deduplication check failed for %s: %w", tx.ID, err)
		}
		if processed {
			return IngestSkippedDuplicate, nil
		}
	}

	now := time.Now().UTC()
	txCopy := tx
	record := &domain.ProcessedTransaction{
		ConnectionID:      conn.ID,
		BankTransactionID: tx.ID,
		Amount:            tx.Amount,
		CreditDebit:       string(tx.CreditDebitType),
		BookingDate:       tx.BookingDateTime,
		Transaction:       &txCopy, // held lines are posted from it later, and the statement shows its description
		SyncedAt:          now,
	}

	if hold {
		if i.storage == nil {
			return "", fmt.Errorf("ingest: cannot hold %s for reconciliation without storage", tx.ID)
		}
		record.Status = domain.TxStatusAwaitingReconciliation
		if err := i.storage.RecordProcessedTransaction(ctx, record); err != nil {
			return "", fmt.Errorf("ingest: failed to hold %s for reconciliation: %w", tx.ID, err)
		}
		return IngestHeld, nil
	}

	if err := i.ledger.PostDoubleEntryTransaction(ctx, tx, conn.MidazAccountAlias, domain.ExternalBRLAccountAlias); err != nil {
		return "", fmt.Errorf("ingest: failed to post %s to Midaz: %w", tx.ID, err)
	}

	record.Status = domain.TxStatusPostedDirect
	record.MidazTransactionCode = MidazCodeForBankTx(tx.ID)
	record.SourceAccountAlias = domain.ExternalBRLAccountAlias
	record.ResolvedAt = &now
	if i.storage != nil {
		if err := i.storage.RecordProcessedTransaction(ctx, record); err != nil {
			return IngestPosted, fmt.Errorf("ingest: posted %s but failed to record it: %w", tx.ID, err)
		}
	}

	return IngestPosted, nil
}
