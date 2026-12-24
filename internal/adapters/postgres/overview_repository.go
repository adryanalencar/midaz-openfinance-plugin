package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	defaultStatementLimit = 100
	maxStatementLimit     = 500
)

// ListConnections returns the bank connections of a company (all of them without companyID), whatever
// their status, without their credentials.
func (r *Repository) ListConnections(ctx context.Context, companyID string) ([]domain.ConnectionOverview, error) {
	// The checkpoint is created together with the connection as IDLE, and manual syncs do not touch
	// it: only a SUCCESS checkpoint or an ingested line proves that a sync happened.
	query := `
		SELECT c.id, COALESCE(c.company_id::text, ''), c.provider, c.bank_compe, c.bank_account_id, c.midaz_account_alias,
		       COALESCE(c.mother_account_alias, ''), c.reconciliation_enabled, COALESCE(c.consent_id, ''),
		       c.status, c.created_at, COALESCE(cp.status, ''),
		       GREATEST(
		           CASE WHEN cp.status = 'SUCCESS' THEN cp.last_synced_at END,
		           (SELECT MAX(t.synced_at) FROM processed_transactions t WHERE t.connection_id = c.id)
		       )
		FROM bank_connections c
		LEFT JOIN sync_checkpoints cp ON cp.connection_id = c.id
		WHERE $1::uuid IS NULL OR c.company_id = $1::uuid
		ORDER BY c.created_at ASC, c.id ASC;
	`

	rows, err := r.db.QueryContext(ctx, query, nullIfEmpty(companyID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.ConnectionOverview, 0)
	for rows.Next() {
		var c domain.ConnectionOverview
		var lastSync sql.NullTime
		if err := rows.Scan(
			&c.ID, &c.CompanyID, &c.Provider, &c.BankName, &c.BankAccountID, &c.MidazAccountAlias,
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

// ListStatement returns one page of ingested bank lines, newest first, and the totals of the filter.
func (r *Repository) ListStatement(ctx context.Context, filter domain.StatementFilter) ([]domain.StatementLine, *domain.StatementTotals, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultStatementLimit
	}
	limit = min(limit, maxStatementLimit)
	offset := max(filter.Offset, 0)

	where := "TRUE"
	args := []any{}
	add := func(condition string, value any) {
		args = append(args, value)
		where += " AND " + fmt.Sprintf(condition, len(args))
	}
	if filter.ConnectionID != "" {
		add("connection_id = $%d", filter.ConnectionID)
	}
	if filter.CompanyID != "" {
		args = append(args, filter.CompanyID)
		where += " AND " + companyLines(len(args))
	}
	switch filter.Direction {
	case domain.DirectionDebit:
		add("credit_debit = $%d", string(domain.CreditDebitDebit))
	case domain.DirectionCredit:
		add("credit_debit <> $%d", string(domain.CreditDebitDebit))
	}
	if filter.Search != "" {
		add("strpos(lower(concat_ws(chr(10), transaction_payload->>'description', transaction_payload->>'counterpartyName')), lower($%d)) > 0", filter.Search)
	}
	if filter.From != nil {
		add("COALESCE(booking_date, synced_at) >= $%d", *filter.From)
	}
	if filter.To != nil {
		add("COALESCE(booking_date, synced_at) < $%d", filter.To.AddDate(0, 0, 1))
	}

	totals := &domain.StatementTotals{}
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT COUNT(*),
		       COALESCE(SUM(ABS(amount)) FILTER (WHERE credit_debit <> '%[1]s' AND NOT starts_with(bank_transaction_id, '%[2]s')), 0),
		       COALESCE(SUM(ABS(amount)) FILTER (WHERE credit_debit = '%[1]s'), 0)
		FROM processed_transactions WHERE `, domain.CreditDebitDebit, domain.OpeningBalancePrefix)+where, args...,
	).Scan(&totals.Count, &totals.Credit, &totals.Debit); err != nil {
		return nil, nil, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`SELECT %s,
		       (SELECT c.bank_compe FROM bank_connections c WHERE c.id = processed_transactions.connection_id)
		FROM processed_transactions WHERE %s
		ORDER BY COALESCE(booking_date, synced_at) DESC, bank_transaction_id DESC
		LIMIT $%d OFFSET $%d;`, processedTxColumns, where, len(args)-1, len(args))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	items := make([]domain.StatementLine, 0)
	for rows.Next() {
		var bank sql.NullString
		tx, err := scanProcessedTransaction(rows, &bank)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, domain.StatementLine{ProcessedTransaction: *tx, BankName: bank.String})
	}
	return items, totals, rows.Err()
}

// ListLineChanges returns the lines of every company ingested after a point, oldest first.
func (r *Repository) ListLineChanges(ctx context.Context, since time.Time, afterID string, limit int) ([]domain.StatementLine, error) {
	if limit <= 0 {
		limit = defaultStatementLimit
	}
	columns := "t." + strings.Join(strings.Fields(processedTxColumns), " t.")
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+columns+`, c.bank_compe, c.company_id
		FROM processed_transactions t
		JOIN bank_connections c ON c.id = t.connection_id
		WHERE c.company_id IS NOT NULL AND t.amount <> 0 AND NOT starts_with(t.bank_transaction_id, $1)
		  AND (t.synced_at, t.bank_transaction_id) > ($2, $3)
		ORDER BY t.synced_at, t.bank_transaction_id
		LIMIT $4;
	`, domain.OpeningBalancePrefix, since, afterID, min(limit, maxStatementLimit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []domain.StatementLine{}
	for rows.Next() {
		var bank, company string
		tx, err := scanProcessedTransaction(rows, &bank, &company)
		if err != nil {
			return nil, err
		}
		items = append(items, domain.StatementLine{ProcessedTransaction: *tx, BankName: bank, CompanyID: company})
	}
	return items, rows.Err()
}

// GetSyncSummary counts what was ingested across the connections of a company, or all of them
// without companyID.
func (r *Repository) GetSyncSummary(ctx context.Context, companyID string) (*domain.SyncSummary, error) {
	query := `
		WITH conns AS (
		    SELECT id FROM bank_connections WHERE $1::uuid IS NULL OR company_id = $1::uuid
		), checkpoints AS (
		    SELECT status, last_synced_at FROM sync_checkpoints WHERE connection_id IN (SELECT id FROM conns)
		), lines AS (
		    SELECT COUNT(*) AS total, MAX(synced_at) AS last FROM processed_transactions
		    WHERE connection_id IN (SELECT id FROM conns)
		)
		SELECT (SELECT COUNT(*) FROM conns),
		       (SELECT total FROM lines),
		       (SELECT COUNT(*) FROM checkpoints WHERE status = 'FAILED'),
		       GREATEST(
		           (SELECT MAX(last_synced_at) FROM checkpoints WHERE status = 'SUCCESS'),
		           (SELECT last FROM lines)
		       );
	`

	var s domain.SyncSummary
	var lastSync sql.NullTime
	if err := r.db.QueryRowContext(ctx, query, nullIfEmpty(companyID)).Scan(&s.AccountsTracked, &s.TotalTransactions, &s.FailedConnections, &lastSync); err != nil {
		return nil, err
	}
	if lastSync.Valid {
		s.LastSyncAt = &lastSync.Time
	}
	return &s, nil
}
