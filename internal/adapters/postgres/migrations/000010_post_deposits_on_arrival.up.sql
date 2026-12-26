-- 000010_post_deposits_on_arrival.up.sql
-- Deposits go to Midaz when they arrive, reconciled or not. midaz_transaction_code is the posting of the bank
-- line itself, and settlement_transaction_code is the one that writes off the sales it paid.
-- Deposits held before this version have no midaz_transaction_code: the next sync cycle posts them.
ALTER TABLE processed_transactions ADD COLUMN IF NOT EXISTS settlement_transaction_code VARCHAR(255);

UPDATE processed_transactions SET settlement_transaction_code = midaz_transaction_code WHERE status = 'SETTLED_VIA_RECEIVABLES';
UPDATE processed_transactions SET status = 'AWAITING_RECONCILIATION' WHERE status = 'POSTING';
