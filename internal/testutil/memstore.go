// Package testutil provides in-memory fakes shared by tests.
package testutil

import (
	"context"
	"sort"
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
}

func NewMemStore(conns ...domain.BankConnection) *MemStore {
	s := &MemStore{
		Connections: map[string]domain.BankConnection{},
		Checkpoints: map[string]*domain.SyncCheckpoint{},
		Txs:         map[string]*domain.ProcessedTransaction{},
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
	if c, ok := s.Connections[id]; ok {
		c.Status = status
		s.Connections[id] = c
	}
	return nil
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
	return ok, nil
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
		if tx.Status == domain.TxStatusAwaitingReconciliation && (f.ConnectionID == "" || tx.ConnectionID == f.ConnectionID) {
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
