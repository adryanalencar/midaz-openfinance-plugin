// Package testutil provides in-memory fakes shared by tests.
package testutil

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// MemStore is an in-memory implementation of domain.StorageRepository and
// domain.HeldTransactionRepository.
type MemStore struct {
	mu          sync.Mutex
	Connections map[string]domain.BankConnection
	Checkpoints map[string]*domain.SyncCheckpoint
	Txs         map[string]*domain.ProcessedTransaction
	Repeated    map[string]bool
}

func NewMemStore(conns ...domain.BankConnection) *MemStore {
	s := &MemStore{
		Connections: map[string]domain.BankConnection{},
		Checkpoints: map[string]*domain.SyncCheckpoint{},
		Txs:         map[string]*domain.ProcessedTransaction{},
		Repeated:    map[string]bool{},
	}
	for _, c := range conns {
		s.Connections[c.ID] = c
	}
	return s
}

func (s *MemStore) SaveConnection(_ context.Context, conn *domain.BankConnection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Connections[conn.ID] = *conn
	return nil
}

func (s *MemStore) FindConnectionByID(_ context.Context, id string) (*domain.BankConnection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.Connections[id]; ok {
		return &c, nil
	}
	return nil, nil
}

func (s *MemStore) FindConnectionByAccountID(_ context.Context, accountID string) (*domain.BankConnection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.Connections {
		if c.BankAccountID == accountID {
			c := c
			return &c, nil
		}
	}
	return nil, nil
}

func (s *MemStore) ListActiveConnections(_ context.Context) ([]domain.BankConnection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.BankConnection
	for _, c := range s.Connections {
		if c.Status == "ACTIVE" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *MemStore) UpdateConnectionTokens(context.Context, string, string, string, time.Time) error {
	return nil
}

func (s *MemStore) UpdateConnectionStatus(_ context.Context, id, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, c := range s.Connections {
		if (c.ID == id || c.BankAccountID == id || c.ConsentID == id) && c.Status != domain.ConnectionClosed {
			c.Status = status
			s.Connections[key] = c
		}
	}
	return nil
}

func (s *MemStore) ListOverConnections(_ context.Context, companyID string) ([]domain.BankConnection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.BankConnection
	for _, c := range s.Connections {
		if c.IsOver() && c.CompanyID == companyID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *MemStore) IsConsentShared(_ context.Context, consentID, connectionID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.Connections {
		if c.ConsentID == consentID && c.ID != connectionID && !c.IsOver() {
			return true, nil
		}
	}
	return false, nil
}

func (s *MemStore) ReopenConnection(_ context.Context, conn *domain.BankConnection, repeated []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Connections[conn.ID] = *conn
	for _, id := range repeated {
		s.Repeated[id] = true
	}
	return nil
}

func (s *MemStore) ListIngestedLines(_ context.Context, connectionID string) ([]domain.ProcessedTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.ProcessedTransaction
	for _, tx := range s.Txs {
		if tx.ConnectionID == connectionID && tx.BankTransactionID != domain.OpeningBalancePrefix+connectionID {
			out = append(out, *tx)
		}
	}
	return out, nil
}

func (s *MemStore) GetCheckpoint(_ context.Context, connectionID string) (*domain.SyncCheckpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Checkpoints[connectionID], nil
}

func (s *MemStore) SaveCheckpoint(_ context.Context, cp *domain.SyncCheckpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Checkpoints[cp.ConnectionID] = cp
	return nil
}

func (s *MemStore) IsTransactionProcessed(_ context.Context, bankTxID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.Txs[bankTxID]
	return ok || s.Repeated[bankTxID], nil
}

func (s *MemStore) RecordProcessedTransaction(_ context.Context, tx *domain.ProcessedTransaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Txs[tx.BankTransactionID]; ok {
		return nil // ON CONFLICT DO NOTHING
	}
	cp := *tx
	if cp.Status == "" {
		cp.Status = domain.TxStatusPostedDirect
	}
	s.Txs[tx.BankTransactionID] = &cp
	return nil
}

func (s *MemStore) FindProcessedTransaction(_ context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tx, ok := s.Txs[bankTxID]; ok {
		cp := *tx
		return &cp, nil
	}
	return nil, nil
}

func (s *MemStore) ListAwaitingReconciliation(_ context.Context, f domain.HeldTransactionFilter) ([]domain.ProcessedTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ProcessedTransaction{}
	for _, tx := range s.Txs {
		if tx.Status == domain.TxStatusAwaitingReconciliation && (f.ConnectionID == "" || tx.ConnectionID == f.ConnectionID) && s.visible(tx, f.CompanyID) {
			out = append(out, *tx)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BankTransactionID < out[j].BankTransactionID })
	return out, nil
}

func (s *MemStore) ClaimHeldTransaction(_ context.Context, bankTxID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.Txs[bankTxID]
	if !ok || tx.Status != domain.TxStatusAwaitingReconciliation {
		return false, nil
	}
	tx.Status = domain.TxStatusPosting
	return true, nil
}

func (s *MemStore) UnclaimHeldTransaction(_ context.Context, bankTxID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tx, ok := s.Txs[bankTxID]; ok && tx.Status == domain.TxStatusPosting {
		tx.Status = domain.TxStatusAwaitingReconciliation
	}
	return nil
}

func (s *MemStore) ResolveHeldTransaction(_ context.Context, bankTxID, status, code, source string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.Txs[bankTxID]
	if !ok || (tx.Status != domain.TxStatusAwaitingReconciliation && tx.Status != domain.TxStatusPosting) {
		return false, nil
	}
	now := time.Now().UTC()
	tx.Status, tx.MidazTransactionCode, tx.SourceAccountAlias, tx.ResolvedAt = status, code, source, &now
	return true, nil
}

func (s *MemStore) ListConnections(_ context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.ConnectionOverview{}
	for _, c := range s.Connections {
		if companyID != "" && c.CompanyID != companyID {
			continue
		}
		o := domain.ConnectionOverview{
			ID: c.ID, CompanyID: c.CompanyID, Provider: c.Provider, BankName: c.BankCompe, BankAccountID: c.BankAccountID,
			MidazAccountAlias: c.MidazAccountAlias, MotherAccountAlias: c.MotherAccountAlias,
			ReconciliationEnabled: c.ReconciliationEnabled, ConsentID: c.ConsentID,
			Status: c.Status, CreatedAt: c.CreatedAt,
		}
		if cp := s.Checkpoints[c.ID]; cp != nil {
			o.LastSyncStatus = cp.Status
			if cp.Status == "SUCCESS" {
				at := cp.LastSyncedAt
				o.LastSyncAt = &at
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemStore) ListLineChanges(_ context.Context, since time.Time, afterID string, limit int) ([]domain.StatementLine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.StatementLine{}
	for id, tx := range s.Txs {
		c := s.Connections[tx.ConnectionID]
		if c.CompanyID != "" && !strings.HasPrefix(id, domain.OpeningBalancePrefix) && (tx.SyncedAt.After(since) || tx.SyncedAt.Equal(since) && id > afterID) {
			out = append(out, domain.StatementLine{ProcessedTransaction: *tx, BankName: c.BankCompe, CompanyID: c.CompanyID})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].SyncedAt.Equal(out[j].SyncedAt) {
			return out[i].SyncedAt.Before(out[j].SyncedAt)
		}
		return out[i].BankTransactionID < out[j].BankTransactionID
	})
	return out[:min(limit, len(out))], nil
}

func (s *MemStore) ListStatement(_ context.Context, f domain.StatementFilter) ([]domain.StatementLine, *domain.StatementTotals, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.StatementLine{}
	totals := &domain.StatementTotals{}
	for _, tx := range s.Txs {
		direction := domain.CreditDebitType(tx.CreditDebit).Direction()
		if (f.ConnectionID != "" && tx.ConnectionID != f.ConnectionID) || !s.visible(tx, f.CompanyID) ||
			(f.Direction != "" && direction != f.Direction) ||
			(f.Search != "" && (tx.Transaction == nil || !strings.Contains(strings.ToLower(tx.Transaction.Description+"\n"+tx.Transaction.CounterpartyName), strings.ToLower(f.Search)))) ||
			(f.From != nil && tx.BookingDate.Before(*f.From)) || (f.To != nil && !tx.BookingDate.Before(f.To.AddDate(0, 0, 1))) {
			continue
		}
		out = append(out, domain.StatementLine{ProcessedTransaction: *tx, BankName: s.Connections[tx.ConnectionID].BankCompe})
		switch {
		case direction == domain.DirectionDebit:
			totals.Debit = totals.Debit.Add(tx.Amount.Abs())
		case !strings.HasPrefix(tx.BankTransactionID, domain.OpeningBalancePrefix):
			totals.Credit = totals.Credit.Add(tx.Amount.Abs())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BookingDate.After(out[j].BookingDate) })
	totals.Count = len(out)
	out = out[min(f.Offset, len(out)):]
	if f.Limit > 0 {
		out = out[:min(f.Limit, len(out))]
	}
	return out, totals, nil
}

func (s *MemStore) GetSyncSummary(_ context.Context, companyID string) (*domain.SyncSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := &domain.SyncSummary{}
	for _, c := range s.Connections {
		if companyID != "" && c.CompanyID != companyID {
			continue
		}
		sum.AccountsTracked++
		if cp := s.Checkpoints[c.ID]; cp != nil && cp.Status == "FAILED" {
			sum.FailedConnections++
		}
	}
	for _, tx := range s.Txs {
		if s.visible(tx, companyID) {
			sum.TotalTransactions++
		}
	}
	return sum, nil
}

func (s *MemStore) visible(tx *domain.ProcessedTransaction, companyID string) bool {
	return companyID == "" || s.Connections[tx.ConnectionID].CompanyID == companyID
}
