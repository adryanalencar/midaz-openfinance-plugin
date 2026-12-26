-- 000010_post_deposits_on_arrival.down.sql
ALTER TABLE processed_transactions DROP COLUMN IF EXISTS settlement_transaction_code;
