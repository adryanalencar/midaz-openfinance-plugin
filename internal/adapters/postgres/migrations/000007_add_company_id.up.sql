-- 000007_add_company_id.up.sql
-- Company (tenant) that owns the bank connection. The id comes from the Arcv gateway.
-- Connections created before this column have no company and are only visible to internal services.
ALTER TABLE bank_connections
ADD COLUMN IF NOT EXISTS company_id UUID;

CREATE INDEX IF NOT EXISTS idx_bank_connections_company ON bank_connections(company_id);
