package command

import (
	"context"
	"errors"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

var (
	ErrHeldTxNotFound    = errors.New("bank transaction not found")
	ErrHeldTxNotAwaiting = errors.New("bank transaction is not awaiting reconciliation")
	ErrHeldTxConflict    = errors.New("bank transaction was already resolved differently")
	// ErrHeldTxNotPosted: ingested by an earlier version and not in Midaz yet. The next sync cycle posts it.
	ErrHeldTxNotPosted = errors.New("bank transaction is not in Midaz yet")
)

// HeldStorage is what resolving the lines awaiting reconciliation needs from persistence.
type HeldStorage interface {
	domain.StorageRepository
	domain.HeldTransactionRepository
}

// ResolveHeldTransactionUseCase records what the external reconciler decided about a deposit. It posts
// nothing: the deposit went to Midaz when it arrived.
type ResolveHeldTransactionUseCase struct {
	storage HeldStorage
}

func NewResolveHeldTransactionUseCase(storage HeldStorage) *ResolveHeldTransactionUseCase {
	return &ResolveHeldTransactionUseCase{storage: storage}
}

// Release records that a deposit is not the money of sales.
func (uc *ResolveHeldTransactionUseCase) Release(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	line, err := uc.storage.FindProcessedTransaction(ctx, bankTxID)
	switch {
	case err != nil:
		return nil, err
	case line == nil:
		return nil, ErrHeldTxNotFound
	case line.Status != domain.TxStatusAwaitingReconciliation:
		return line, ErrHeldTxNotAwaiting
	}
	return uc.resolve(ctx, line, domain.TxStatusPostedAfterReconciliation, "")
}

// MarkSettledInput tells which transaction wrote off the sales a deposit paid.
type MarkSettledInput struct {
	BankTransactionID    string
	MidazTransactionCode string
}

// MarkSettled records that the sales a deposit paid were written off in Midaz by the receivables plugin.
// Idempotent for the same transaction.
func (uc *ResolveHeldTransactionUseCase) MarkSettled(ctx context.Context, in MarkSettledInput) (*domain.ProcessedTransaction, error) {
	line, err := uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
	switch {
	case err != nil:
		return nil, err
	case line == nil:
		return nil, ErrHeldTxNotFound
	case line.Status == domain.TxStatusSettledViaReceivables && line.SettlementCode == in.MidazTransactionCode:
		return line, nil
	case line.Status != domain.TxStatusAwaitingReconciliation:
		return line, ErrHeldTxConflict
	}
	return uc.resolve(ctx, line, domain.TxStatusSettledViaReceivables, in.MidazTransactionCode)
}

func (uc *ResolveHeldTransactionUseCase) resolve(ctx context.Context, line *domain.ProcessedTransaction, status, settlementCode string) (*domain.ProcessedTransaction, error) {
	if line.MidazTransactionCode == "" {
		return line, ErrHeldTxNotPosted
	}
	ok, err := uc.storage.ResolveHeldTransaction(ctx, line.BankTransactionID, status, settlementCode)
	if err != nil {
		return line, err
	}
	if !ok {
		return line, ErrHeldTxConflict
	}
	return uc.storage.FindProcessedTransaction(ctx, line.BankTransactionID)
}
