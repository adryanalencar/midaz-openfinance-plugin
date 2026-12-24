package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

var (
	ErrHeldTxNotFound    = errors.New("bank transaction not found")
	ErrHeldTxNotAwaiting = errors.New("bank transaction is not awaiting reconciliation")
	ErrHeldTxConflict    = errors.New("bank transaction was already posted differently")
)

// HeldStorage is what resolving held lines needs from persistence.
type HeldStorage interface {
	domain.StorageRepository
	domain.HeldTransactionRepository
}

// ResolveHeldTransactionUseCase lets the external reconciler finish a held bank line, either by
// having this plugin post it with a chosen source, or by recording that it was posted elsewhere
// (e.g. the receivables plugin settlement, which posts receivables -> bank account).
type ResolveHeldTransactionUseCase struct {
	storage HeldStorage
	ledger  LedgerPoster
}

func NewResolveHeldTransactionUseCase(storage HeldStorage, ledger LedgerPoster) *ResolveHeldTransactionUseCase {
	return &ResolveHeldTransactionUseCase{storage: storage, ledger: ledger}
}

// PostHeldInput: SourceAccountAlias is the Midaz account the deposit comes from. When empty
// Midaz's @external/BRL account is used, i.e. "not a receivable".
type PostHeldInput struct {
	BankTransactionID  string
	SourceAccountAlias string
}

// PostHeld posts a held line to Midaz with the source decided by the reconciler.
func (uc *ResolveHeldTransactionUseCase) PostHeld(ctx context.Context, in PostHeldInput) (*domain.ProcessedTransaction, error) {
	held, err := uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
	if err != nil {
		return nil, err
	}
	if held == nil {
		return nil, ErrHeldTxNotFound
	}
	if held.Status != domain.TxStatusAwaitingReconciliation {
		return held, ErrHeldTxNotAwaiting
	}
	if held.Transaction == nil {
		return held, fmt.Errorf("held bank transaction %s has no stored payload", in.BankTransactionID)
	}

	conn, err := uc.storage.FindConnectionByID(ctx, held.ConnectionID)
	if err != nil {
		return held, err
	}
	if conn == nil {
		return held, fmt.Errorf("bank connection %s of held transaction not found", held.ConnectionID)
	}

	// Default (no source given): the deposit is not a receivable and comes from @external/BRL.
	source := strings.TrimSpace(in.SourceAccountAlias)
	if source == "" {
		source = domain.ExternalBRLAccountAlias
	} else if source != domain.ExternalBRLAccountAlias {
		source = domain.NormalizeAccountAlias(source) // legacy "/" aliases are rejected by Midaz
	}

	claimed, err := uc.storage.ClaimHeldTransaction(ctx, in.BankTransactionID)
	if err != nil {
		return held, err
	}
	if !claimed {
		return held, ErrHeldTxNotAwaiting
	}

	if err := uc.ledger.PostDoubleEntryTransaction(ctx, *held.Transaction, conn.MidazAccountAlias, source); err != nil {
		_ = uc.storage.UnclaimHeldTransaction(ctx, in.BankTransactionID)
		return held, fmt.Errorf("failed to post held transaction to Midaz: %w", err)
	}

	code := MidazCodeForBankTx(in.BankTransactionID)
	if _, err := uc.storage.ResolveHeldTransaction(ctx, in.BankTransactionID, domain.TxStatusPostedAfterReconciliation, code, source); err != nil {
		return held, fmt.Errorf("posted %s to Midaz but failed to record it: %w", in.BankTransactionID, err)
	}

	return uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
}

// MarkSettledInput records a held line that was posted in Midaz by another component.
type MarkSettledInput struct {
	BankTransactionID    string
	MidazTransactionCode string
	ConnectionID         string // only needed when the line was never ingested here
	Status               string // defaults to SETTLED_VIA_RECEIVABLES
}

// MarkSettled resolves a held line without posting anything (the posting already exists).
// Idempotent for the same Midaz code; a conflict is returned if the line was already posted
// by this plugin, because that would mean the deposit exists twice in Midaz.
func (uc *ResolveHeldTransactionUseCase) MarkSettled(ctx context.Context, in MarkSettledInput) (*domain.ProcessedTransaction, error) {
	status := in.Status
	if status == "" {
		status = domain.TxStatusSettledViaReceivables
	}

	existing, err := uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
	if err != nil {
		return nil, err
	}

	if existing == nil {
		if in.ConnectionID == "" {
			return nil, ErrHeldTxNotFound
		}
		conn, err := uc.storage.FindConnectionByID(ctx, in.ConnectionID)
		if err != nil {
			return nil, err
		}
		if conn == nil {
			return nil, fmt.Errorf("%w: connection %s", ErrNotFound, in.ConnectionID)
		}
		if err := uc.storage.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{
			ConnectionID:         in.ConnectionID,
			BankTransactionID:    in.BankTransactionID,
			MidazTransactionCode: in.MidazTransactionCode,
			Status:               status,
		}); err != nil {
			return nil, err
		}
		return uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
	}

	switch existing.Status {
	case domain.TxStatusAwaitingReconciliation:
		ok, err := uc.storage.ResolveHeldTransaction(ctx, in.BankTransactionID, status, in.MidazTransactionCode, "")
		if err != nil {
			return existing, err
		}
		if !ok {
			return existing, ErrHeldTxConflict
		}
		return uc.storage.FindProcessedTransaction(ctx, in.BankTransactionID)
	case status:
		if existing.MidazTransactionCode == in.MidazTransactionCode || in.MidazTransactionCode == "" {
			return existing, nil
		}
		return existing, ErrHeldTxConflict
	default:
		return existing, ErrHeldTxConflict
	}
}
