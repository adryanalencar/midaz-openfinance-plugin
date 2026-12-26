package command

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// LedgerPoster posts a single bank line to Midaz, against @external/BRL. Implemented by *midaz.Client.
type LedgerPoster interface {
	PostDoubleEntryTransaction(ctx context.Context, tx domain.BankTransaction, targetAccountAlias string) error
}

// IngestOutcome tells what happened to a bank line.
type IngestOutcome string

const (
	IngestSkippedDuplicate IngestOutcome = "SKIPPED_DUPLICATE"
	IngestPosted           IngestOutcome = "POSTED"
	// IngestAwaiting: posted, and the external reconciler still has to tell what it is.
	IngestAwaiting IngestOutcome = "POSTED_AWAITING_RECONCILIATION"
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

// AwaitsReconciliation reports whether the external reconciler has to tell what a bank line is: only
// credits (deposits) on connections with reconciliation enabled. The line is posted to Midaz like any
// other, because the money is in the bank account whatever the reason. There is deliberately no timeout.
func AwaitsReconciliation(conn *domain.BankConnection, tx domain.BankTransaction) bool {
	return conn != nil && conn.ReconciliationEnabled && tx.CreditDebitType == domain.CreditDebitCredit
}

// TransactionIngestor is the single entry point used by every sync path (worker, manual sync,
// Pluggy webhook) to bring a bank line into Midaz.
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
// deduplicates, then posts the line against @external/BRL and records it.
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

	return i.post(ctx, conn, tx, AwaitsReconciliation(conn, tx))
}

// post brings to Midaz a bank line that was not processed yet and records it.
func (i *TransactionIngestor) post(ctx context.Context, conn *domain.BankConnection, tx domain.BankTransaction, awaits bool) (IngestOutcome, error) {
	if i.storage != nil {
		processed, err := i.storage.IsTransactionProcessed(ctx, tx.ID)
		if err != nil {
			return "", fmt.Errorf("ingest: deduplication check failed for %s: %w", tx.ID, err)
		}
		if processed {
			return IngestSkippedDuplicate, nil
		}
	}

	if err := i.ledger.PostDoubleEntryTransaction(ctx, tx, conn.MidazAccountAlias); err != nil {
		return "", fmt.Errorf("ingest: failed to post %s to Midaz: %w", tx.ID, err)
	}

	now := time.Now().UTC()
	record := &domain.ProcessedTransaction{
		ConnectionID:         conn.ID,
		BankTransactionID:    tx.ID,
		MidazTransactionCode: MidazCodeForBankTx(tx.ID),
		Amount:               tx.Amount,
		CreditDebit:          string(tx.CreditDebitType),
		Status:               domain.TxStatusPostedDirect,
		SourceAccountAlias:   domain.ExternalBRLAccountAlias,
		BookingDate:          tx.BookingDateTime,
		Transaction:          &tx,
		SyncedAt:             now,
	}
	outcome := IngestPosted
	if awaits {
		outcome, record.Status = IngestAwaiting, domain.TxStatusAwaitingReconciliation
	} else {
		record.ResolvedAt = &now
	}
	if i.storage != nil {
		if err := i.storage.RecordProcessedTransaction(ctx, record); err != nil {
			return outcome, fmt.Errorf("ingest: posted %s but failed to record it: %w", tx.ID, err)
		}
	}
	return outcome, nil
}

// PostUnposted posts the deposits an earlier version kept out of Midaz until they were reconciled. One that
// fails does not stop the others.
func (i *TransactionIngestor) PostUnposted(ctx context.Context) error {
	lines, err := i.storage.ListUnpostedLines(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, l := range lines {
		if err := i.postStored(ctx, l); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", l.BankTransactionID, err))
		}
	}
	return errors.Join(errs...)
}

func (i *TransactionIngestor) postStored(ctx context.Context, l domain.ProcessedTransaction) error {
	if l.Transaction == nil {
		return errors.New("no stored payload")
	}
	conn, err := i.storage.FindConnectionByID(ctx, l.ConnectionID)
	if err != nil {
		return err
	}
	if conn == nil {
		return fmt.Errorf("bank connection %s not found", l.ConnectionID)
	}
	if err := i.ledger.PostDoubleEntryTransaction(ctx, *l.Transaction, conn.MidazAccountAlias); err != nil {
		return err
	}
	return i.storage.RecordPosted(ctx, l.BankTransactionID, MidazCodeForBankTx(l.BankTransactionID), domain.ExternalBRLAccountAlias)
}
