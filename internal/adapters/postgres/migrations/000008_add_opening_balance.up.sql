-- 000008_add_opening_balance.up.sql
-- Balance the bank account had before the first imported line, posted once when the connection is synced.
-- Lines booked before opening_at are already part of it. Older connections have none.
ALTER TABLE bank_connections
ADD COLUMN IF NOT EXISTS opening_at TIMESTAMP WITH TIME ZONE,
ADD COLUMN IF NOT EXISTS opening_balance NUMERIC(20, 2);
