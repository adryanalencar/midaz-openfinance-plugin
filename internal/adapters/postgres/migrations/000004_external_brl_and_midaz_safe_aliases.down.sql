-- 000004_external_brl_and_midaz_safe_aliases.down.sql
-- Alias rewrites are not reverted: "/" aliases are rejected by Midaz.
ALTER TABLE bank_connections
ADD COLUMN IF NOT EXISTS clearing_account_alias VARCHAR(255);
