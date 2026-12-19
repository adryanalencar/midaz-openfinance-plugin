-- 000004_external_brl_and_midaz_safe_aliases.up.sql
-- Every external counterpart is now Midaz's single auto-created @external/BRL account,
-- so the per-connection clearing alias is no longer stored.
ALTER TABLE bank_connections
DROP COLUMN IF EXISTS clearing_account_alias;

-- Midaz only accepts aliases matching ^[a-zA-Z0-9@:_-]+$; rewrite legacy "/" aliases.
-- Hierarchy is kept through mother_account_id (Midaz parentAccountId), not through the alias.
UPDATE bank_connections
SET midaz_account_alias = REPLACE(midaz_account_alias, '/', '_')
WHERE midaz_account_alias LIKE '%/%';

UPDATE bank_connections
SET mother_account_alias = REPLACE(mother_account_alias, '/', '_')
WHERE mother_account_alias LIKE '%/%';

UPDATE bank_connections
SET reconciliation_receivables_account = REPLACE(reconciliation_receivables_account, '/', '_')
WHERE reconciliation_receivables_account LIKE '%/%';
