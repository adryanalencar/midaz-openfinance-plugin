-- 000006_bank_name_and_active_status.up.sql
-- bank_compe holds the institution name on Pluggy connections, which does not fit in 10 characters.
ALTER TABLE bank_connections
ALTER COLUMN bank_compe TYPE VARCHAR(150);

-- Connections were saved with the raw Pluggy item status, which the sync worker does not pick up.
UPDATE bank_connections
SET status = 'ACTIVE'
WHERE provider = 'pluggy' AND status IN ('UPDATED', 'UPDATING');
