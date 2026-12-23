package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	defaultStatementLimit = 100
	maxStatementLimit     = 500
)

// ListConnections returns every bank connection, whatever its status, without its credentials.
func (r *Repository) ListConnections(ctx context.Context) ([]domain.ConnectionOverview, error) {
	// The checkpoint is created together with the connection as IDLE, and manual syncs do not touch
	// it: only a SUCCESS checkpoint or an ingested line proves that a sync happened.
	query := `
		SELECT c.id, c.provider, c.bank_compe, c.bank_account_id, c.midaz_account_alias,
		       COALESCE(c.mother_account_alias, ''), c.reconciliation_enabled, COALESCE(c.consent_id, ''),
		       c.status, c.created_at, COALESCE(cp.status, ''),
		       GREATEST(
		           CASE WHEN cp.status = 'SUCCESS' THEN cp.last_synced_at END,
		           (SELECT MAX(t.synced_at) FROM processed_transactions t WHERE t.connection_id = c.id)
		       )
		FROM bank_connections c
		LEFT JOIN sync_checkpoints cp ON cp.connection_id = c.id
		ORDER BY c.created_at ASC, c.id ASC;
	`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.ConnectionOverview, 0)
	for rows.Next() {
		var c domain.ConnectionOverview
		var lastSync sql.NullTime
		if err := rows.Scan(
			&c.ID, &c.Provider, &c.BankName, &c.BankAccountID, &c.MidazAccountAlias,
			&c.MotherAccountAlias, &c.ReconciliationEnabled, &c.ConsentID,
			&c.Status, &c.CreatedAt, &c.LastSyncStatus, &lastSync,
		); err != nil {
			return nil, err
		}
		if lastSync.Valid {
			c.LastSyncAt = &lastSync.Time
		}
		items = append(items, c)
	}
	return items, rows.Err()
}

// ListStatement returns one page of ingested bank lines, newest first, and the total for the filter.
func (r *Repository) ListStatement(ctx context.Context, filter domain.StatementFilter) ([]domain.StatementLine, int, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultStatementLimit
	}
	limit = min(limit, maxStatementLimit)
	offset := max(filter.Offset, 0)

	where := "TRUE"
	args := []any{}
	if filter.ConnectionID != "" {
		args = append(args, filter.ConnectionID)
		where = "connection_id = $1"
	}

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM processed_transactions WHERE `+where+`;`, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`SELECT %s,
		       (SELECT c.bank_compe FROM bank_connections c WHERE c.id = processed_transactions.connection_id)
		FROM processed_transactions WHERE %s
		ORDER BY COALESCE(booking_date, synced_at) DESC, bank_transaction_id DESC
		LIMIT $%d OFFSET $%d;`, processedTxColumns, where, len(args)-1, len(args))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]domain.StatementLine, 0)
	for rows.Next() {
		var bank sql.NullString
		tx, err := scanProcessedTransaction(rows, &bank)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, domain.StatementLine{ProcessedTransaction: *tx, BankName: bank.String})
	}
	return items, total, rows.Err()
}

// GetSyncSummary counts what was ingested across all connections.
func (r *Repository) GetSyncSummary(ctx context.Context) (*domain.SyncSummary, error) {
	query := `
		SELECT (SELECT COUNT(*) FROM bank_connections),
		       (SELECT COUNT(*) FROM processed_transactions),
		       (SELECT COUNT(*) FROM sync_checkpoints WHERE status = 'FAILED'),
		       GREATEST(
		           (SELECT MAX(last_synced_at) FROM sync_checkpoints WHERE status = 'SUCCESS'),
		           (SELECT MAX(synced_at) FROM processed_transactions)
		       );
	`

	var s domain.SyncSummary
	var lastSync sql.NullTime
	if err := r.db.QueryRowContext(ctx, query).Scan(&s.AccountsTracked, &s.TotalTransactions, &s.FailedConnections, &lastSync); err != nil {
		return nil, err
	}
	if lastSync.Valid {
		s.LastSyncAt = &lastSync.Time
	}
	return &s, nil
}
