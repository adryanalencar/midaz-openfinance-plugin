-- 000007_add_company_id.down.sql
DROP INDEX IF EXISTS idx_bank_connections_company;

ALTER TABLE bank_connections
DROP COLUMN IF EXISTS company_id;
