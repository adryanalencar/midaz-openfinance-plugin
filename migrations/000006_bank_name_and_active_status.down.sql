-- 000006_bank_name_and_active_status.down.sql
-- Longer names are truncated. The previous status is not restored because it is not recorded.
ALTER TABLE bank_connections
ALTER COLUMN bank_compe TYPE VARCHAR(10) USING LEFT(bank_compe, 10);
