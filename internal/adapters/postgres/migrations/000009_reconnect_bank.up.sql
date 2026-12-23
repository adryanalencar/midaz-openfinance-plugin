-- 000009_reconnect_bank.up.sql
-- The provider gives new IDs to the lines of a bank account that is disconnected and connected again.
-- These are the new IDs of lines already in processed_transactions, so that they are not posted twice.
CREATE TABLE IF NOT EXISTS repeated_bank_lines (
    bank_transaction_id VARCHAR(100) PRIMARY KEY,
    connection_id VARCHAR(36) NOT NULL REFERENCES bank_connections(id) ON DELETE CASCADE
);
