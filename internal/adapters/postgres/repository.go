package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// Repository implements domain.StorageRepository backed by PostgreSQL.
type Repository struct {
	db *sql.DB
}

// NewPostgresRepository creates a new PostgreSQL storage repository.
func NewPostgresRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// SaveConnection inserts or updates a bank connection.
func (r *Repository) SaveConnection(ctx context.Context, conn *domain.BankConnection) error {
	if conn.ID == "" {
		conn.ID = uuid.New().String()
	}
	now := time.Now().UTC()
	if conn.CreatedAt.IsZero() {
		conn.CreatedAt = now
	}
	conn.UpdatedAt = now

	query := `
		INSERT INTO bank_connections (
			id, provider, bank_compe, bank_account_id, midaz_account_alias,
			mother_account_id, mother_account_alias, reconciliation_enabled,
			reconciliation_receivables_account,
			consent_id, access_token, refresh_token, token_expires_at, status, created_at, updated_at, company_id,
			opening_at, opening_balance
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		ON CONFLICT (id) DO UPDATE SET
			access_token = EXCLUDED.access_token,
			refresh_token = EXCLUDED.refresh_token,
			token_expires_at = EXCLUDED.token_expires_at,
			status = EXCLUDED.status,
			reconciliation_enabled = EXCLUDED.reconciliation_enabled,
			reconciliation_receivables_account = EXCLUDED.reconciliation_receivables_account,
			updated_at = EXCLUDED.updated_at;
	`

	_, err := r.db.ExecContext(ctx, query,
		conn.ID, conn.Provider, conn.BankCompe, conn.BankAccountID, conn.MidazAccountAlias,
		conn.MotherAccountID, conn.MotherAccountAlias, conn.ReconciliationEnabled,
		conn.ReconciliationReceivablesAccount,
		conn.ConsentID, conn.AccessToken, conn.RefreshToken, conn.TokenExpiresAt, conn.Status,
		conn.CreatedAt, conn.UpdatedAt, nullIfEmpty(conn.CompanyID),
		conn.OpeningAt, conn.OpeningBalance,
	)
	return err
}

const connectionColumns = `id, provider, bank_compe, bank_account_id, midaz_account_alias,
		       mother_account_id, mother_account_alias, reconciliation_enabled,
		       reconciliation_receivables_account,
		       consent_id, access_token, refresh_token, token_expires_at, status, created_at, updated_at, company_id,
		       opening_at, opening_balance`

// scanConnection reads connectionColumns.
func scanConnection(row rowScanner) (*domain.BankConnection, error) {
	var conn domain.BankConnection
	var motherID, motherAlias, recAccount, companyID sql.NullString

	if err := row.Scan(
		&conn.ID, &conn.Provider, &conn.BankCompe, &conn.BankAccountID, &conn.MidazAccountAlias,
		&motherID, &motherAlias, &conn.ReconciliationEnabled, &recAccount,
		&conn.ConsentID, &conn.AccessToken, &conn.RefreshToken, &conn.TokenExpiresAt, &conn.Status,
		&conn.CreatedAt, &conn.UpdatedAt, &companyID,
		&conn.OpeningAt, &conn.OpeningBalance,
	); err != nil {
		return nil, err
	}

	conn.MotherAccountID = motherID.String
	conn.MotherAccountAlias = motherAlias.String
	conn.ReconciliationReceivablesAccount = recAccount.String
	conn.CompanyID = companyID.String
	return &conn, nil
}

// FindConnectionByID finds a connection by its primary ID.
func (r *Repository) FindConnectionByID(ctx context.Context, id string) (*domain.BankConnection, error) {
	return r.findConnection(ctx, `id = $1`, id)
}

// FindConnectionByAccountID finds a bank connection by its external account ID or primary ID.
func (r *Repository) FindConnectionByAccountID(ctx context.Context, accountID string) (*domain.BankConnection, error) {
	return r.findConnection(ctx, `bank_account_id = $1 OR id = $1`, accountID)
}

func (r *Repository) findConnection(ctx context.Context, where, arg string) (*domain.BankConnection, error) {
	query := `SELECT ` + connectionColumns + ` FROM bank_connections WHERE ` + where + ` LIMIT 1;`

	conn, err := scanConnection(r.db.QueryRowContext(ctx, query, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return conn, err
}

// UpdateConnectionStatus updates the status of the connections matching a connection ID, a bank account
// ID or a consent ID. Pluggy events carry the item ID, stored as consent, which may cover several accounts.
// A connection closed by the merchant stays closed: only ReopenConnection brings it back.
func (r *Repository) UpdateConnectionStatus(ctx context.Context, id, status string) error {
	query := `
		UPDATE bank_connections
		SET status = $1, updated_at = $2
		WHERE (id = $3 OR bank_account_id = $3 OR consent_id = $3) AND status <> $4;
	`
	_, err := r.db.ExecContext(ctx, query, status, time.Now().UTC(), id, domain.ConnectionClosed)
	return err
}

// ListActiveConnections returns all active bank connections scheduled for synchronization.
func (r *Repository) ListActiveConnections(ctx context.Context) ([]domain.BankConnection, error) {
	return r.listConnections(ctx, `status = 'ACTIVE'`)
}

// ListOverConnections returns the connections of a company that ended, the latest first.
func (r *Repository) ListOverConnections(ctx context.Context, companyID string) ([]domain.BankConnection, error) {
	return r.listConnections(ctx, `status IN ($1, $2) AND COALESCE(company_id::text, '') = $3 ORDER BY updated_at DESC`,
		domain.ConnectionClosed, domain.ConnectionDisconnected, companyID)
}

func (r *Repository) listConnections(ctx context.Context, where string, args ...any) ([]domain.BankConnection, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+connectionColumns+` FROM bank_connections WHERE `+where+`;`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var connections []domain.BankConnection
	for rows.Next() {
		conn, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		connections = append(connections, *conn)
	}

	return connections, rows.Err()
}

// IsConsentShared tells whether another connection that is not over uses the consent.
func (r *Repository) IsConsentShared(ctx context.Context, consentID, connectionID string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM bank_connections WHERE consent_id = $1 AND id <> $2 AND status NOT IN ($3, $4));`
	var shared bool
	err := r.db.QueryRowContext(ctx, query, consentID, connectionID, domain.ConnectionClosed, domain.ConnectionDisconnected).Scan(&shared)
	return shared, err
}

// ReopenConnection brings an ended connection back under the IDs the provider gave to it now.
func (r *Repository) ReopenConnection(ctx context.Context, conn *domain.BankConnection, repeated []string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO repeated_bank_lines (bank_transaction_id, connection_id)
		SELECT unnest($1::text[]), $2
		ON CONFLICT (bank_transaction_id) DO NOTHING;
	`, pq.Array(repeated), conn.ID); err != nil {
		return err
	}
	conn.UpdatedAt = time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE bank_connections
		SET bank_account_id = $2, consent_id = $3, status = $4, opening_at = $5, updated_at = $6
		WHERE id = $1;
	`, conn.ID, conn.BankAccountID, conn.ConsentID, conn.Status, conn.OpeningAt, conn.UpdatedAt); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateConnectionTokens refreshes authentication credentials for a bank connection.
func (r *Repository) UpdateConnectionTokens(ctx context.Context, id, accessToken, refreshToken string, expiresAt time.Time) error {
	query := `
		UPDATE bank_connections
		SET access_token = $1, refresh_token = $2, token_expires_at = $3, updated_at = $4
		WHERE id = $5;
	`
	_, err := r.db.ExecContext(ctx, query, accessToken, refreshToken, expiresAt, time.Now().UTC(), id)
	return err
}

// GetCheckpoint retrieves the last sync checkpoint for a given connection.
func (r *Repository) GetCheckpoint(ctx context.Context, connectionID string) (*domain.SyncCheckpoint, error) {
	query := `
		SELECT id, connection_id, last_booking_date, pagination_key, status, records_synced, last_synced_at
		FROM sync_checkpoints
		WHERE connection_id = $1;
	`

	var cp domain.SyncCheckpoint
	var lastBookingDate sql.NullTime
	var lastSyncedAt sql.NullTime

	err := r.db.QueryRowContext(ctx, query, connectionID).Scan(
		&cp.ID, &cp.ConnectionID, &lastBookingDate, &cp.PaginationKey, &cp.Status, &cp.RecordsSynced, &lastSyncedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if lastBookingDate.Valid {
		cp.LastBookingDate = lastBookingDate.Time
	}
	if lastSyncedAt.Valid {
		cp.LastSyncedAt = lastSyncedAt.Time
	}

	return &cp, nil
}

// SaveCheckpoint saves or updates a checkpoint cursor for continuous incremental sync.
func (r *Repository) SaveCheckpoint(ctx context.Context, cp *domain.SyncCheckpoint) error {
	if cp.ID == "" {
		cp.ID = uuid.New().String()
	}
	cp.LastSyncedAt = time.Now().UTC()

	query := `
		INSERT INTO sync_checkpoints (
			id, connection_id, last_booking_date, pagination_key, status, records_synced, last_synced_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (connection_id) DO UPDATE SET
			last_booking_date = EXCLUDED.last_booking_date,
			pagination_key = EXCLUDED.pagination_key,
			status = EXCLUDED.status,
			records_synced = EXCLUDED.records_synced,
			last_synced_at = EXCLUDED.last_synced_at,
			updated_at = EXCLUDED.updated_at;
	`

	_, err := r.db.ExecContext(ctx, query,
		cp.ID, cp.ConnectionID, cp.LastBookingDate, cp.PaginationKey, cp.Status, cp.RecordsSynced, cp.LastSyncedAt, cp.LastSyncedAt,
	)
	return err
}

// IsTransactionProcessed verifies if a transaction from the bank was already posted to Midaz.
func (r *Repository) IsTransactionProcessed(ctx context.Context, bankTxID string) (bool, error) {
	query := `
		SELECT EXISTS(SELECT 1 FROM processed_transactions WHERE bank_transaction_id = $1)
		    OR EXISTS(SELECT 1 FROM repeated_bank_lines WHERE bank_transaction_id = $1);
	`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, bankTxID).Scan(&exists)
	return exists, err
}

// ListIngestedLines returns the lines of the bank ingested by a connection. The few stored before the
// booking date was kept are left out.
func (r *Repository) ListIngestedLines(ctx context.Context, connectionID string) ([]domain.ProcessedTransaction, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT bank_transaction_id, amount, credit_debit, booking_date
		FROM processed_transactions
		WHERE connection_id = $1 AND booking_date IS NOT NULL AND bank_transaction_id <> $2;
	`, connectionID, domain.OpeningBalancePrefix+connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var lines []domain.ProcessedTransaction
	for rows.Next() {
		var tx domain.ProcessedTransaction
		if err := rows.Scan(&tx.BankTransactionID, &tx.Amount, &tx.CreditDebit, &tx.BookingDate); err != nil {
			return nil, err
		}
		lines = append(lines, tx)
	}
	return lines, rows.Err()
}

// RecordProcessedTransaction persists an ingested bank line for deduplication. Lines held for
// reconciliation are stored with status AWAITING_RECONCILIATION and their full payload.
func (r *Repository) RecordProcessedTransaction(ctx context.Context, tx *domain.ProcessedTransaction) error {
	if tx.ID == "" {
		tx.ID = uuid.New().String()
	}
	if tx.SyncedAt.IsZero() {
		tx.SyncedAt = time.Now().UTC()
	}
	if tx.Status == "" {
		tx.Status = domain.TxStatusPostedDirect
	}

	var payload []byte
	if tx.Transaction != nil {
		b, err := json.Marshal(tx.Transaction)
		if err != nil {
			return fmt.Errorf("failed to encode bank transaction payload: %w", err)
		}
		payload = b
	}

	var bookingDate sql.NullTime
	if !tx.BookingDate.IsZero() {
		bookingDate = sql.NullTime{Time: tx.BookingDate, Valid: true}
	}

	query := `
		INSERT INTO processed_transactions (
			id, connection_id, bank_transaction_id, midaz_transaction_code, amount, credit_debit,
			status, source_account_alias, booking_date, transaction_payload, synced_at, resolved_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (bank_transaction_id) DO NOTHING;
	`

	var resolvedAt sql.NullTime
	if tx.ResolvedAt != nil {
		resolvedAt = sql.NullTime{Time: *tx.ResolvedAt, Valid: true}
	}

	_, err := r.db.ExecContext(ctx, query,
		tx.ID, tx.ConnectionID, tx.BankTransactionID, nullIfEmpty(tx.MidazTransactionCode), tx.Amount.String(), tx.CreditDebit,
		tx.Status, nullIfEmpty(tx.SourceAccountAlias), bookingDate, nullJSON(payload), tx.SyncedAt, resolvedAt,
	)
	return err
}

const processedTxColumns = `id, connection_id, bank_transaction_id, midaz_transaction_code, amount, credit_debit,
		       status, source_account_alias, booking_date, transaction_payload, synced_at, resolved_at`

type rowScanner interface {
	Scan(dest ...any) error
}

// scanProcessedTransaction reads processedTxColumns, plus any extra column selected after them.
func scanProcessedTransaction(row rowScanner, extra ...any) (*domain.ProcessedTransaction, error) {
	var tx domain.ProcessedTransaction
	var midazCode, sourceAlias sql.NullString
	var amount string
	var bookingDate, resolvedAt sql.NullTime
	var payload []byte

	dest := append([]any{
		&tx.ID, &tx.ConnectionID, &tx.BankTransactionID, &midazCode, &amount, &tx.CreditDebit,
		&tx.Status, &sourceAlias, &bookingDate, &payload, &tx.SyncedAt, &resolvedAt,
	}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}

	tx.MidazTransactionCode = midazCode.String
	tx.SourceAccountAlias = sourceAlias.String
	if d, err := decimal.NewFromString(amount); err == nil {
		tx.Amount = d
	}
	if bookingDate.Valid {
		tx.BookingDate = bookingDate.Time
	}
	if resolvedAt.Valid {
		t := resolvedAt.Time
		tx.ResolvedAt = &t
	}
	if len(payload) > 0 {
		var bankTx domain.BankTransaction
		if err := json.Unmarshal(payload, &bankTx); err != nil {
			return nil, fmt.Errorf("failed to decode bank transaction payload for %s: %w", tx.BankTransactionID, err)
		}
		tx.Transaction = &bankTx
	}

	return &tx, nil
}

// FindProcessedTransaction returns the stored bank line, or nil when it was never ingested.
func (r *Repository) FindProcessedTransaction(ctx context.Context, bankTxID string) (*domain.ProcessedTransaction, error) {
	query := `SELECT ` + processedTxColumns + ` FROM processed_transactions WHERE bank_transaction_id = $1;`

	tx, err := scanProcessedTransaction(r.db.QueryRowContext(ctx, query, bankTxID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// ListAwaitingReconciliation lists bank lines held until the external reconciler decides their source.
func (r *Repository) ListAwaitingReconciliation(ctx context.Context, filter domain.HeldTransactionFilter) ([]domain.ProcessedTransaction, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	args := []any{domain.TxStatusAwaitingReconciliation}
	where := "status = $1"
	if filter.ConnectionID != "" {
		args = append(args, filter.ConnectionID)
		where += fmt.Sprintf(" AND connection_id = $%d", len(args))
	}
	if filter.CompanyID != "" {
		args = append(args, filter.CompanyID)
		where += " AND " + companyLines(len(args))
	}
	args = append(args, limit, offset)

	query := fmt.Sprintf(`SELECT %s FROM processed_transactions WHERE %s
		ORDER BY booking_date ASC NULLS LAST, synced_at ASC, bank_transaction_id ASC
		LIMIT $%d OFFSET $%d;`, processedTxColumns, where, len(args)-1, len(args))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.ProcessedTransaction, 0)
	for rows.Next() {
		tx, err := scanProcessedTransaction(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *tx)
	}
	return items, rows.Err()
}

// companyLines restricts processed_transactions to the connections of the company in argument n.
func companyLines(n int) string {
	return fmt.Sprintf("connection_id IN (SELECT id FROM bank_connections WHERE company_id = $%d)", n)
}

// ClaimHeldTransaction atomically moves a held line to POSTING so only one caller can post it.
func (r *Repository) ClaimHeldTransaction(ctx context.Context, bankTxID string) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`UPDATE processed_transactions SET status = $2 WHERE bank_transaction_id = $1 AND status = $3;`,
		bankTxID, domain.TxStatusPosting, domain.TxStatusAwaitingReconciliation)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UnclaimHeldTransaction returns a line to AWAITING_RECONCILIATION after a failed post.
func (r *Repository) UnclaimHeldTransaction(ctx context.Context, bankTxID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE processed_transactions SET status = $2 WHERE bank_transaction_id = $1 AND status = $3;`,
		bankTxID, domain.TxStatusAwaitingReconciliation, domain.TxStatusPosting)
	return err
}

// ResolveHeldTransaction stores the final status of a held (or claimed) line.
func (r *Repository) ResolveHeldTransaction(ctx context.Context, bankTxID, status, midazTxCode, sourceAccountAlias string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE processed_transactions
		SET status = $2, midaz_transaction_code = $3, source_account_alias = $4, resolved_at = $5
		WHERE bank_transaction_id = $1 AND status IN ($6, $7);`,
		bankTxID, status, nullIfEmpty(midazTxCode), nullIfEmpty(sourceAccountAlias), time.Now().UTC(),
		domain.TxStatusAwaitingReconciliation, domain.TxStatusPosting)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func nullIfEmpty(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// nullJSON sends JSON as text so PostgreSQL can cast it into a JSONB column.
func nullJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// ConnectPostgres connects to PostgreSQL and validates connectivity.
func ConnectPostgres(dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open postgres database: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("failed to ping postgres database: %w", err)
	}

	return db, nil
}
