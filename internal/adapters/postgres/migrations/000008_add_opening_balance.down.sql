-- 000008_add_opening_balance.down.sql
ALTER TABLE bank_connections
DROP COLUMN IF EXISTS opening_balance,
DROP COLUMN IF EXISTS opening_at;
