package query

import (
	"context"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Sync status values.
const (
	SyncStatusHealthy  = "healthy"
	SyncStatusDegraded = "degraded" // the last sync of at least one connection failed
)

// SyncStatusDTO represents the high-level health and metrics of Open Finance synchronization.
type SyncStatusDTO struct {
	Status                    string     `json:"status"`
	Provider                  string     `json:"provider"`
	AccountsTracked           int        `json:"accountsTracked"`
	TotalTransactionsIngested int        `json:"totalTransactionsIngested"`
	FailedConnections         int        `json:"failedConnections"`
	LastSyncAt                *time.Time `json:"lastSyncAt,omitempty"` // absent until the first sync
}

// GetSyncStatusUseCase queries the current operational status.
type GetSyncStatusUseCase struct {
	providerName string
	repo         domain.OverviewRepository
}

// NewGetSyncStatusUseCase creates a new GetSyncStatusUseCase. repo is nil when the database is unavailable.
func NewGetSyncStatusUseCase(providerName string, repo domain.OverviewRepository) *GetSyncStatusUseCase {
	return &GetSyncStatusUseCase{
		providerName: providerName,
		repo:         repo,
	}
}

// Execute returns the synchronization status computed from what is stored, for one company when
// companyID is given.
func (uc *GetSyncStatusUseCase) Execute(ctx context.Context, companyID string) (*SyncStatusDTO, error) {
	if uc.repo == nil {
		return nil, ErrStorageUnavailable
	}
	summary, err := uc.repo.GetSyncSummary(ctx, companyID)
	if err != nil {
		return nil, err
	}

	status := SyncStatusHealthy
	if summary.FailedConnections > 0 {
		status = SyncStatusDegraded
	}
	return &SyncStatusDTO{
		Status:                    status,
		Provider:                  uc.providerName,
		AccountsTracked:           summary.AccountsTracked,
		TotalTransactionsIngested: summary.TotalTransactions,
		FailedConnections:         summary.FailedConnections,
		LastSyncAt:                summary.LastSyncAt,
	}, nil
}
