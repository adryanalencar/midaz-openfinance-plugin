package query

import (
	"context"
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSyncStatusReportsStoredNumbers(t *testing.T) {
	ctx := context.Background()
	store := testutil.NewMemStore(domain.BankConnection{ID: "c1"}, domain.BankConnection{ID: "c2"})
	uc := NewGetSyncStatusUseCase("pluggy", store)

	status, err := uc.Execute(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, &SyncStatusDTO{Status: SyncStatusHealthy, Provider: "pluggy", AccountsTracked: 2}, status)

	require.NoError(t, store.RecordProcessedTransaction(ctx, &domain.ProcessedTransaction{ConnectionID: "c1", BankTransactionID: "t1"}))
	require.NoError(t, store.SaveCheckpoint(ctx, &domain.SyncCheckpoint{ConnectionID: "c2", Status: "FAILED"}))
	status, err = uc.Execute(ctx, "")
	require.NoError(t, err)
	assert.Equal(t, SyncStatusDegraded, status.Status)
	assert.Equal(t, 1, status.TotalTransactionsIngested)
	assert.Equal(t, 1, status.FailedConnections)
}

func TestGetSyncStatusWithoutStorage(t *testing.T) {
	_, err := NewGetSyncStatusUseCase("pluggy", nil).Execute(context.Background(), "")
	assert.ErrorIs(t, err, ErrStorageUnavailable)
}
