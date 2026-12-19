-- 000004_hold_transactions_for_reconciliation.down.sql

ALTER TABLE bank_connections
ADD COLUMN IF NOT EXISTS matcher_context_id VARCHAR(150);

DROP INDEX IF EXISTS idx_processed_tx_status;

-- Held lines were never posted to Midaz, so drop them and let a later sync ingest them again.
DELETE FROM processed_transactions WHERE status IN ('AWAITING_RECONCILIATION', 'POSTING');

UPDATE processed_transactions SET midaz_transaction_code = '' WHERE midaz_transaction_code IS NULL;

ALTER TABLE processed_transactions
ALTER COLUMN midaz_transaction_code SET NOT NULL;

ALTER TABLE processed_transactions
DROP COLUMN IF EXISTS resolved_at,
DROP COLUMN IF EXISTS transaction_payload,
DROP COLUMN IF EXISTS booking_date,
DROP COLUMN IF EXISTS source_account_alias,
DROP COLUMN IF EXISTS status;
