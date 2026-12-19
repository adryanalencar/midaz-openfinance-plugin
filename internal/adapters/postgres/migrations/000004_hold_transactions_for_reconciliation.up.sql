-- 000004_hold_transactions_for_reconciliation.up.sql
-- Credits on connections with reconciliation_enabled are stored here WITHOUT being posted to
-- Midaz, status AWAITING_RECONCILIATION, until the external Arcv reconciler decides the source
-- account (a Midaz posting cannot have its source changed afterwards). No timeout applies.
-- The plugin no longer keeps any reconciliation-engine identifiers on bank connections.

ALTER TABLE processed_transactions
ADD COLUMN IF NOT EXISTS status VARCHAR(40) NOT NULL DEFAULT 'POSTED_DIRECT',
ADD COLUMN IF NOT EXISTS source_account_alias VARCHAR(255),
ADD COLUMN IF NOT EXISTS booking_date TIMESTAMP WITH TIME ZONE,
ADD COLUMN IF NOT EXISTS transaction_payload JSONB,
ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMP WITH TIME ZONE;

ALTER TABLE processed_transactions
ALTER COLUMN midaz_transaction_code DROP NOT NULL;

CREATE INDEX IF NOT EXISTS idx_processed_tx_status ON processed_transactions(status, connection_id);

ALTER TABLE bank_connections
DROP COLUMN IF EXISTS matcher_context_id;
