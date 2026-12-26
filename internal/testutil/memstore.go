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

func (s *MemStore) ResolveHeldTransaction(_ context.Context, bankTxID, status, settlementCode string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, ok := s.Txs[bankTxID]
	if !ok || tx.Status != domain.TxStatusAwaitingReconciliation {
		return false, nil
	}
	now := time.Now().UTC()
	tx.Status, tx.SettlementCode, tx.ResolvedAt = status, settlementCode, &now
	return true, nil
}

func (s *MemStore) ListUnpostedLines(context.Context) ([]domain.ProcessedTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.ProcessedTransaction
	for _, tx := range s.Txs {
		if tx.Status == domain.TxStatusAwaitingReconciliation && tx.MidazTransactionCode == "" {
			out = append(out, *tx)
		}
	}
	return out, nil
}

func (s *MemStore) RecordPosted(_ context.Context, bankTxID, code, source string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Txs[bankTxID].MidazTransactionCode, s.Txs[bankTxID].SourceAccountAlias = code, source
	return nil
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

func (s *MemStore) FindLines(_ context.Context, ids []string) (map[string]domain.ProcessedTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]domain.ProcessedTransaction{}
	for _, id := range ids {
		if tx, ok := s.Txs[id]; ok {
			out[id] = *tx
		}
	}
	return out, nil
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
