# Midaz Plugin: Open Finance

An enterprise-grade plugin for the **[Midaz Ledger](https://github.com/LerianStudio/midaz)** that synchronizes real-world banking statements into immutable, balanced double-entry ledger transactions.

The plugin supports dual operational modes:
1. **Pluggy Aggregator (Recommended)**: Immediate bank connectivity across Brazilian institutions without requiring regulatory accreditation or ICP-Brasil certificates. Features frontend Connect Token generation and real-time event-driven webhook ingestion.
2. **Open Finance Brasil Direct (BACEN FAPI 1.0 Advanced)**: Direct regulated connectivity with banks via mutual TLS (mTLS), JWS payload signing (`PS256`), Open Finance Directory discovery, and BACEN-approved OAuth 2.0 flows.

---

## Table of Contents

- [Core Capabilities](#core-capabilities)
- [Double-Entry Accounting Architecture](#double-entry-accounting-architecture)
- [Card Receivables Reconciliation & Inter-Plugin Protocol](#card-receivables-reconciliation--inter-plugin-protocol)
  - [The Double-Credit Hazard & Architectural Challenge](#1-the-double-credit-hazard--architectural-challenge)
  - [Multi-Tenant Subaccount Topology in Midaz](#2-multi-tenant-subaccount-topology-in-midaz)
  - [The reconciliation_enabled rule](#3-the-reconciliation_enabled-rule)
  - [API for the reconciler](#4-api-for-the-reconciler)
- [Operational Architecture](#operational-architecture)
- [Database Governance & Migrations](#database-governance--migrations)
- [Setup & Configuration](#setup--configuration)
  - [Prerequisites](#prerequisites)
  - [Option A: Setup with Pluggy Aggregator](#option-a-setup-with-pluggy-aggregator-recommended)
  - [Option B: Setup with Direct Open Finance Brasil](#option-b-setup-with-direct-open-finance-brasil)
  - [Database Configuration: Discrete vs DATABASE\_URL](#database-configuration-discrete-vs-database_url)
- [Running the Plugin](#running-the-plugin)
  - [Using Docker Compose (Recommended)](#using-docker-compose-recommended)
  - [Running Natively (Go)](#running-natively-go)
- [API Reference](#api-reference)
  - [Health & Manifest](#health--manifest)
  - [Pluggy Onboarding & Webhooks](#pluggy-onboarding--webhooks)
  - [Manual Sync Operations](#manual-sync-operations)
- [Testing & Quality Assurance](#testing--quality-assurance)
- [Project Structure](#project-structure)
- [Documentation Index](#documentation-index)

---

## Core Capabilities

- **Strict V1 Scope (Read-Only Mirroring):** Focuses entirely on bank statement line mirroring and continuous ledger synchronization. No payment initiation risk in V1.
- **Double-Entry Balance Guarantees:** Every bank deposit or withdrawal is balanced against Midaz's single auto-created external account (`@external/BRL`); the origin goes in the `origin`/`provider` metadata.
- **Midaz is the source of truth:** Every line the bank settled is posted when it arrives, deposits included, with the date of the bank. The statement this plugin serves is read back from Midaz.
- **Reconciliation:** On connections flagged with `reconciliation_enabled: true`, deposits also wait for the external Arcv reconciler to tell if they are the money of sales. Those sales are then written off against `@external/BRL`, so the money is never counted twice.
- **Multi-Tenant Mother Account Hierarchy:** Supports structuring mirrored bank accounts as direct subaccounts under a merchant's Master CNPJ profile (`parentAccountId = mother_account_id`).
- **Mathematical Decimal Precision:** Zero floating-point rounding errors. Uses fixed-point scaling (`shopspring/decimal`) converted to integer amounts with `scale: 2`.
- **Real-Time Webhook Ingestion:** Ingests statements instantaneously upon Pluggy webhook notifications (`transactions/created`) using modern v2 cursor-based pagination (`/v2/transactions`).
- **Autonomous Background Worker:** Periodic fallback worker (`SyncWorker`) ensuring statement continuity for all active connections even if webhooks fail.
- **Idempotency & Deduplication:** Every path (worker, manual sync, Pluggy webhook) checks `processed_transactions` before posting, and every Midaz transaction is sent with a deterministic `X-Idempotency: ofp:<txId>` header (TTL from `MIDAZ_IDEMPOTENCY_TTL_SECONDS`, default 24h). The Midaz code is `OFP-<txId>`; Midaz does not enforce uniqueness on `code`, and a 409 from Midaz means the idempotency key is locked, not that the transaction exists.
- **Automated Database Governance:** Embedded `golang-migrate` engine runs on application boot with PostgreSQL advisory locks, guaranteeing schema synchronization across single or multi-replica deployments.
- **Midaz Console Dynamic Discovery:** Exposes `GET /api/manifest` allowing the plugin to mount dynamically inside the Midaz Console frontend.

---

## Double-Entry Accounting Architecture

In financial accounting with Midaz, all transactions must satisfy the fundamental equation:

$$\sum \text{Debits} = \sum \text{Credits}$$

To reflect real-world bank statements where money enters or leaves the banking institution, the plugin balances every line against the external account Midaz creates itself (never provisioned by the plugin):
* **Account Alias:** `@external/BRL`
* **Account Type:** `external` *(allows negative liability balances representing external liquidity)*

```mermaid
flowchart LR
    subgraph Inflow["Bank Inflow (CREDITO - Deposit / Pix In)"]
        direction LR
        ExtIn["@external/BRL\n(Source - Debit)"] -->|Amount: R$ 1.500,00| MidazIn["@user_checking_account\n(Destination - Credit)"]
    end

    subgraph Outflow["Bank Outflow (DEBITO - Payment / Pix Out)"]
        direction LR
        MidazOut["@user_checking_account\n(Source - Debit)"] -->|Amount: R$ 250,00| ExtOut["@external/BRL\n(Destination - Credit)"]
    end
```

### Amount Scaling & Serialization
Banking APIs provide string representations like `"1250.50"`. The plugin normalizes values to Midaz integer scale:
$$\text{Scaled Amount} = \text{Round}(\text{Decimal} \times 10^{\text{scale}}) \implies 1250.50 \times 10^2 = 125050$$

---

## Card Receivables Reconciliation & Inter-Plugin Protocol

### 1. The Double-Credit Hazard & Architectural Challenge

When operating in an integrated enterprise banking environment:
1. **Plugin Receivables** ingests card sales on $D+0$ across multiple acquirers (SumUp, PagBank) and records future claims:
   $$\text{Midaz: } \texttt{@acquirer_sumup} \overset{\text{pending: true}}{\longrightarrow} \texttt{@merchant\_alpha\_receivables}$$
2. **Plugin Open Finance** monitors the merchant's real bank statements. When the acquirer pays the net settlement ($D+30$), its default behavior would be:
   $$\text{Midaz: } \texttt{@external/BRL} \longrightarrow \texttt{@merchant\_alpha\_bank\_sicredi}$$

**The Collision:** If both plugins operate in silos without cross-coordination:
* The merchant receives liquid funds in `@merchant_alpha_bank_sicredi` credited from the external universe.
* The future claims in `@merchant_alpha_receivables` remain pending forever.
* **Result:** The ledger inflates the money supply, balances are duplicated, and the receivables agenda is never extinguished!

```mermaid
flowchart TD
    subgraph Collision_Problem["The Siloed Collision (Double-Credit Hazard)"]
        D0_Sale["Venda de Cartao D+0"] -->|"Cria Recebivel Pendente"| REC_Acc["@merchant_receivables (R$ 300,00)"]
        Bank_Deposit["Deposito da Adquirente D+30"] -->|"Open Finance Espelha Direto"| Bank_Acc["@merchant_bank_sicredi (R$ 300,00)"]
        REC_Acc -.->|"NUNCA BAIXADO! Saldo Duplicado"| Danger["Distorcao Contabil e Inflacao de Saldo"]
    end
```

---

### 2. Multi-Tenant Subaccount Topology in Midaz

To ensure strict tenant isolation, multi-CNPJ segregation, and full traceability, accounts are structured into an enterprise hierarchy:

```mermaid
flowchart TD
    subgraph Universal_Scope["Universal Fiat & Liquidity Accounts"]
        EXT_UNIVERSAL["@external/BRL (type: external - Fonte Universal)"]
        ACQ_SUMUP["@acquirer_sumup (type: deposit - Liquidez SumUp)"]
        EXT_OF["@external/BRL (type: external - Compensacao Geral)"]
        EXT_UNIVERSAL -->|"1. Funding D+0"| ACQ_SUMUP
    end

    subgraph Merchant_Portfolio["Merchant Portfolio (@merchant_alpha)"]
        MOTHER["@merchant_alpha (Mother Account Master - type: deposit)"]
        
        subgraph Open_Finance_Subaccounts["Open Finance (Contas Espelhadas)"]
            BANK_SICREDI["@merchant_alpha_bank_sicredi (type: deposit | parent: @merchant_alpha)"]
            BANK_ITAU["@merchant_alpha_bank_itau (type: deposit | parent: @merchant_alpha)"]
        end

        subgraph Receivables_Subaccounts["Receivables Plugin (Agenda & Taxas)"]
            REC_WALLET["@merchant_alpha_receivables (type: creditCard | parent: @merchant_alpha)"]
            MDR_REV["@merchant_alpha_receivables_mdr (type: revenue | parent: @merchant_alpha_receivables)"]
            FEES_SUB["@merchant_alpha_receivables_fees (type: deposit | parent: @merchant_alpha_receivables)"]
            REC_WALLET --> MDR_REV
            REC_WALLET --> FEES_SUB
        end

        MOTHER -->|"parentAccountId"| BANK_SICREDI
        MOTHER -->|"parentAccountId"| BANK_ITAU
        MOTHER -->|"parentAccountId"| REC_WALLET
    end

    ACQ_SUMUP -.->|"2. D+0 Net Claim (pending: true)"| REC_WALLET
    ACQ_SUMUP -.->|"2. D+0 MDR Discount"| MDR_REV
    REC_WALLET ==>|"D+X Baixa das Vendas Conciliadas"| EXT_OF
    REC_WALLET ==>|"D+X Deducoes / Aluguel POS"| FEES_SUB
    EXT_OF ==>|"Todo Lancamento do Extrato, na Chegada"| BANK_SICREDI
```

---

### 3. The `reconciliation_enabled` rule

This plugin does not talk to any reconciliation engine. The external Arcv reconciler orchestrates
the reconciliation and calls this plugin's internal API.

* Lines the bank has not settled (`PENDING` at Pluggy: blocked, scheduled) are left out until they are.
* **Every other line is posted to Midaz when it arrives**, against `@external/BRL` and with the date of the bank.
* On a connection with `reconciliation_enabled`, a **deposit** also gets the status `AWAITING_RECONCILIATION` and
  keeps it, with no timeout, until the reconciler decides. The decision never touches the deposit in Midaz.

```mermaid
flowchart TD
    Line["Bank line (sync worker, manual sync or Pluggy webhook)"] --> Dup{"Already ingested?"}
    Dup -->|Yes| Skip["Skip"]
    Dup -->|No| Post["Post to Midaz (counterpart = @external/BRL, date of the bank)"]
    Post --> Flag{"Credit on a connection with reconciliation_enabled?"}
    Flag -->|No| Done["POSTED_DIRECT"]
    Flag -->|Yes| Wait["AWAITING_RECONCILIATION"]
    Wait --> Decision{"Reconciler decision"}
    Decision -->|"Paired with receivables"| Settle["Receivables plugin writes off receivables -> @external/BRL, then mark-processed here (SETTLED_VIA_RECEIVABLES)"]
    Decision -->|"Not a receivable / other source"| Release["POST /v1/internal/transactions/{id}/post here (POSTED_AFTER_RECONCILIATION)"]
```

A deposit of sales has two transactions in Midaz: the deposit (`@external/BRL` -> bank account) and the write-off
(receivables -> `@external/BRL`). Together they leave the balances as a transfer from the receivables to the bank would.

**Deploy:** this version and the one of the receivables plugin that writes off against `@external/BRL` go up together, with the
reconciler stopped. This one with the older receivables plugin would count the deposit twice; the reverse would leave it out.
Deposits an earlier version held are posted by the sync worker in its first cycle.

### 4. API for the reconciler

Internal routes require `Authorization: Bearer <INTERNAL_API_TOKEN>` (the same token configured in
the receivables plugin and in the Arcv reconciler; required at startup, min 32 chars). Any other call gets `401`.

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/v1/internal/statement?companyId=&connectionId=&type=&from=&to=&q=` | Every line of the filter, read from Midaz, newest first and without pages. `opening` marks the opening balance, and `syncedAt` says when the line arrived |
| `GET` | `/v1/internal/statement/{bankTransactionId}` | One line, read from Midaz |
| `GET` | `/v1/transactions/awaiting-reconciliation?connectionId=&limit=&offset=` | Deposits waiting for the decision (also under `/v1/internal/...`) |
| `POST` | `/v1/internal/transactions/{bankTransactionId}/post` | The deposit is not the money of sales. Posts nothing |
| `POST` | `/v1/internal/transactions/mark-processed` | The sales it paid were written off. Body `{"bankTransactionId", "midazTransactionCode"}` |

The statement answers `502` when Midaz does not: a part of the money is never shown as if it were the whole.

Each held line carries `transaction.payerDocument`, the CNPJ of who sent the money, when the bank
informs it. The reconciler uses it to recognise the acquirer. CPFs are never stored in this field.

A second `post`, or a `mark-processed` with another transaction for a deposit already decided, answers `409`. So does a decision
about a deposit an earlier version held and that is not in Midaz yet.

### 5. Companies and access

Every `/v1` route outside `/v1/internal` needs one of two callers. There is no CORS: browsers only reach the plugin through the gateway.

| Token (`Authorization: Bearer`) | Caller | Reach |
| --- | --- | --- |
| `GATEWAY_API_TOKEN` | Arcv gateway, with the company in `X-Arcv-Company-Id` and its CNPJ in `X-Arcv-Company-Document` | Only what belongs to that company. Anything else answers `404` |
| `INTERNAL_API_TOKEN` | Arcv reconciler and receivables plugin | Every company |

For a company:

* The Connect Token always carries the company as `clientUserId`, and only Pluggy items created with it can be listed or connected.
* The mother account must carry the company in the Midaz metadata `arcv_company_id`. A new one can only be created for the company's own CNPJ.
* `POST /v1/sync` only needs `bank_account_id`. The target is always the Midaz account stored in the connection.

`company_id` is stored on the bank connection. Connections and mother accounts created before companies existed have none, and are invisible through the gateway until they are linked.

## Operational Architecture

Built with **Hexagonal Architecture (Ports and Adapters)** and **CQRS**:

```mermaid
flowchart TD
    subgraph External["External World"]
        Widget["Frontend / Pluggy Widget"]
        Webhook["Pluggy Webhook Dispatcher"]
        Banks["Open Finance Brasil Banks"]
        MidazCore["Midaz Ledger Core"]
    end

    subgraph HTTPIn["Inbound Adapters (Fiber HTTP)"]
        Router["Fiber Router (:8085)"]
        H_Health["/health"]
        H_Manifest["/api/manifest"]
        H_Pluggy["/v1/connect-token/pluggy\n/v1/connections/pluggy"]
        H_Webhook["/webhooks/pluggy"]
        H_Sync["/v1/sync\n/v1/sync/status"]
    end

    subgraph DomainCore["Domain & Application Services (CQRS)"]
        UC_PluggyConn["CreatePluggyConnectionUseCase"]
        UC_Webhook["HandlePluggyWebhookUseCase"]
        UC_Sync["SyncTransactionsUseCase"]
        UC_Status["GetSyncStatusUseCase"]
        Worker["Autonomous SyncWorker (Cron)"]
    end

    subgraph AdaptersOut["Outbound Adapters"]
        Storage["PostgreSQL Storage\n(bank_connections, processed_transactions)"]
        P_Pluggy["Pluggy Client v2\n(Cursor paging, Connect Token)"]
        P_OFDirect["Open Finance Direct\n(mTLS, JWS PS256, FAPI)"]
        MidazClient["Midaz Client\n(Double-Entry Posting)"]
    end

    Widget -->|Get Connect Token| H_Pluggy
    Widget -->|Register Item| H_Pluggy
    Webhook -->|transactions/created| H_Webhook

    H_Pluggy --> UC_PluggyConn
    H_Webhook --> UC_Webhook
    H_Sync --> UC_Sync
    Worker --> UC_Sync

    UC_PluggyConn --> Storage
    UC_Webhook --> Storage
    UC_Webhook --> P_Pluggy
    UC_Webhook --> MidazClient
    UC_Sync --> Storage
    UC_Sync --> P_Pluggy
    UC_Sync --> P_OFDirect
    UC_Sync --> MidazClient

    MidazClient -->|POST /transactions/json| MidazCore
```

---

## Database Governance & Migrations

The plugin manages its own PostgreSQL schema independently using `golang-migrate` embedded directly into the Go binary:

1. **Advisory Locks:** On application boot, the plugin acquires a PostgreSQL advisory lock (`migrate_lock`) to avoid race conditions when multiple container replicas start concurrently.
2. **Automatic Execution:** Controlled by `DB_AUTO_MIGRATE=true`.
3. **Tracking Table:** Uses `schema_migrations` matching the standard Midaz migration pattern.
4. **Database Migrations:**
   - `000001_init_schema`: Base tables for `bank_connections`, `processed_transactions`, and `sync_checkpoints`.
   - `000002_add_reconciliation_and_subaccounts`: Adds Mother Account hierarchy (`mother_account_id`, `mother_account_alias`), reconciliation controls (`reconciliation_enabled`, `reconciliation_receivables_account`), and transaction reconciliation status tracking (`status` with `POSTED_DIRECT` vs `SETTLED_VIA_RECEIVABLES`).
   - `000003_add_clearing_account_alias`: Per-connection clearing alias (dropped again by 000004).
   - `000004_external_brl_and_midaz_safe_aliases`: Drops the per-connection clearing alias (the counterpart is always `@external/BRL`) and rewrites legacy `/` aliases with `_`.
   - `000005_hold_transactions_for_reconciliation`: Persists `status`, payload and source of each bank line so credits can be held as `AWAITING_RECONCILIATION`, and drops the old `matcher_context_id` column.
   - `000006_bank_name_and_active_status`: Widens `bank_compe` so it fits institution names, and turns Pluggy connections saved as `UPDATED`/`UPDATING` into `ACTIVE`, so the sync worker picks them up.
   - `000010_post_deposits_on_arrival`: Adds the transaction that wrote off the sales of a deposit (`settlement_transaction_code`) and frees lines left in `POSTING`.

---

## Setup & Configuration

### Prerequisites
- [Docker](https://www.docker.com/) and [Docker Compose](https://docs.docker.com/compose/)
- [Go 1.24+](https://golang.org/) (if running natively)
- A running [Midaz](https://github.com/LerianStudio/midaz) instance

---

### Option A: Setup with Pluggy Aggregator (Recommended)

1. Copy the pre-configured Pluggy environment template:
   ```bash
   cp examples/.env.pluggy.example .env
   ```

2. Open `.env` and fill in your credentials from the [Pluggy Dashboard](https://dashboard.pluggy.ai):
   ```env
   PROVIDER=pluggy
   PLUGGY_BASE_URL=https://api.pluggy.ai
   PLUGGY_CLIENT_ID=your_pluggy_client_id
   PLUGGY_CLIENT_SECRET=your_pluggy_client_secret

   # Midaz Core Target
   MIDAZ_ONBOARDING_URL=http://localhost:3000
   MIDAZ_TRANSACTION_URL=http://localhost:3001
   MIDAZ_ORGANIZATION_ID=your-organization-uuid
   MIDAZ_LEDGER_ID=your-ledger-uuid
   ```

---

### Option B: Setup with Direct Open Finance Brasil

1. Copy the Direct Open Finance environment template:
   ```bash
   cp examples/.env.openfinance.example .env
   ```

2. Place your ICP-Brasil certificates in `./config/certs/` and update `.env`:
   ```env
   PROVIDER=openfinance
   OPENFINANCE_ENVIRONMENT=sandbox
   OPENFINANCE_DIRECTORY_URL=https://matls-auth.sandbox.directory.openbankingbrasil.org.br
   OPENFINANCE_CLIENT_ID=your_participant_client_id

   OPENFINANCE_TRANSPORT_CERT_PATH=./config/certs/transport.pem
   OPENFINANCE_TRANSPORT_KEY_PATH=./config/certs/transport.key
   OPENFINANCE_SIGNING_CERT_PATH=./config/certs/signing.pem
   OPENFINANCE_SIGNING_KEY_PATH=./config/certs/signing.key
   ```

---

### Database Configuration: Discrete vs DATABASE_URL

The plugin supports two flexible database connection modes:

* **Mode 1: Cloud Connection URI (`DATABASE_URL` / `DB_URI`)**
  If connecting to an external database (AWS RDS, Supabase, Neon, Cloud SQL), simply provide:
  ```env
  DATABASE_URL=postgres://midaz:secret@my-rds-instance.aws.com:5432/plugin_openfinance?sslmode=require
  ```
* **Mode 2: Discrete Parameters (Local / Docker)**
  ```env
  DB_HOST=localhost
  DB_PORT=5432
  DB_USER=midaz
  DB_PASSWORD=<required, no default>
  DB_NAME=plugin_openfinance
  DB_SSLMODE=disable
  ```

---

## Running the Plugin

### Using Docker Compose (Recommended)

Start the plugin along with its dedicated PostgreSQL database:
```bash
docker compose up -d
```

View container logs:
```bash
docker compose logs -f plugin-openfinance
```

Check health:
```bash
curl http://localhost:8085/health
```

---

### Running Natively (Go)

1. Ensure PostgreSQL is running on port 5432 (or configure `DATABASE_URL` in `.env`).
2. Run the application:
   ```bash
   go run cmd/app/main.go
   ```

---

## API Reference

### Health & Manifest

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `GET` | `/health` | Verifies service, Midaz ledger, and banking provider connectivity. |
| `GET` | `/api/manifest` | Exposes metadata for dynamic mounting in the Midaz Console. |

#### Example: `GET /health`
```json
{
  "status": "UP",
  "provider": "pluggy",
  "midaz_connected": true,
  "provider_connected": true,
  "timestamp": "2026-11-19T13:00:00Z"
}
```

---

### Pluggy Onboarding & Webhooks

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `POST` | `/v1/connect-token/pluggy` | Generates a temporary Connect Token to open the Pluggy Connect Widget. |
| `POST` | `/v1/connections/pluggy` | Registers a newly authorized Item and maps account IDs to Midaz aliases. The last 3 months are imported, after an opening balance (current balance without those lines) that lets Midaz accept the debits. |
| `POST` | `/v1/connections/:connectionId/renew` | Token and item ID to open the Connect Widget in update mode, when the bank login expired. |
| `POST` | `/v1/connections/:connectionId/refresh` | Reads the item status at Pluggy and stores it. |
| `DELETE` | `/v1/connections/:connectionId` | Disconnects a bank account: status `CLOSED`, and the bank authorization is withdrawn when no other connected account uses it. The lines stay. Connecting the same account again resumes this connection, without repeating lines. |
| `POST` | `/webhooks/pluggy` | Ingestion endpoint receiving Pluggy event webhooks. |

#### 1. Generate Connect Token
> There is no external-accounts endpoint: every inflow/outflow is balanced against Midaz's single auto-created `@external/BRL` account, and the origin is identified by the transaction metadata (`origin`, `provider`).

#### 2. Generate Pluggy Connect Token
```bash
curl -X POST http://localhost:8085/v1/connect-token/pluggy \
  -H "Content-Type: application/json" \
  -d '{"clientUserId": "user-123"}'
```
Response:
```json
{
  "connectToken": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."
}
```

#### 3. Register Connection & Account Mapping
After the user completes the Pluggy Widget on the frontend, register the connection (the external counterpart is always `@external/BRL`):
```bash
curl -X POST http://localhost:8085/v1/connections/pluggy \
  -H "Content-Type: application/json" \
  -d '{
    "itemId": "e6a0d4b8-2bc1-4e89-8d77-d3527b13e9a1",
    "accountId": "a3b9f4e2-9d8a-4c7b-8e1f-2a3b4c5d6e7f",
    "midazAccountAlias": "@company_of_itau"
  }'
```
Response:
```json
{
  "status": "success",
  "connectionId": "550e8400-e29b-41d4-a716-446655440000",
  "itemId": "e6a0d4b8-2bc1-4e89-8d77-d3527b13e9a1",
  "accountId": "a3b9f4e2-9d8a-4c7b-8e1f-2a3b4c5d6e7f",
  "midazAccountAlias": "@company_of_itau",
  "bankCompe": "341"
}
```

#### 4. Real-Time Webhook (`POST /webhooks/pluggy`)
Every delivery must carry a valid `X-Pluggy-Signature` (`t=<unix>,v1=<hex HMAC-SHA256 of "<t>.<raw body>">`, keyed by
`PLUGGY_WEBHOOK_SECRET`, 5-minute tolerance); otherwise it is rejected with `401` before the body is parsed.
Configure the signing secret on the Pluggy Dashboard. Transaction links from the payload are only followed when they
point at `PLUGGY_BASE_URL`, so the Pluggy API key is never sent elsewhere.

Pluggy dispatches events such as:
- `transactions/created`: Pulls `createdTransactionsLink` cursor, converts amounts to scale 2, and creates double-entry transactions in Midaz.
- `item/updated`, `item/error`, `item/waiting_user_input`, `item/deleted`: Updates connection lifecycle status in PostgreSQL.

---

### Manual Sync Operations

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `POST` | `/v1/sync` | Triggers immediate statement reconciliation for a bank account. |
| `GET` | `/v1/sync/status` | Accounts tracked, lines ingested, connections whose last sync failed and time of the last sync, all read from the database. |

---

### Accounts, Consents & Statement

Read-only routes behind the plugin screens. All answer `{"items": [...], "count": n}` and `503` when the database is unavailable.

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `GET` | `/v1/accounts` | Connected bank accounts, whatever their status. `balance`, `number` and `branchCode` come live from Pluggy and are omitted when it does not answer. |
| `GET` | `/v1/consents` | Authorizations given at the banks, one per consent (it may cover several accounts). `expiresAt` and `permissions` come live from Pluggy. |
| `GET` | `/v1/transactions?connectionId=&type=&from=&to=&q=&limit=&offset=` | The bank statement as Midaz has it, newest first (`limit` 100 by default, 500 at most). `from` and `to` are booking days, `q` is part of the description or of the counterparty name. `counterpartyName` (who sent or received) and `paymentType` (`PIX`, `TED`, `BOLETO`...) come when the bank informs them. Also returns `total`, `credit` and `debit` of the whole filter; the amounts leave the opening balance out. `type` is `CREDIT` or `DEBIT` and `amount` is always positive. |

Like the other user-facing `/v1` routes, they have no authentication of their own.

#### Trigger Manual Sync:
```bash
curl -X POST http://localhost:8085/v1/sync \
  -H "Content-Type: application/json" \
  -d '{
    "bank_account_id": "a3b9f4e2-9d8a-4c7b-8e1f-2a3b4c5d6e7f",
    "from_date": "2026-11-01",
    "to_date": "2026-11-19"
  }'
```

---

### Inter-Plugin Coordination (Receivables Handshake)

| Method | Endpoint | Description |
| :--- | :--- | :--- |
| `POST` | `/v1/internal/transactions/mark-processed` | Internal (token): records that the sales a deposit paid were written off by the receivables plugin. |
| `GET` | `/v1/internal/transactions/changes?since=&afterId=&limit=` | Internal (token): bank lines of every company, oldest ingestion first, without opening balances. `since` and `afterId` are the `syncedAt` and `id` of the last line read. |
| `GET` | `/v1/internal/loans?companyId=` | Internal (token): credit contracts read live from the provider (Pluggy `GET /loans`). `failed` counts the authorizations that did not answer, such as the ones without loans. |

#### Handshake Payload:
```json
{
  "bankTransactionId": "OFP-SICREDI-998877",
  "midazTransactionCode": "MIDAZ-MULTI-777"
}
```
* **Behavior:** Idempotently records the transaction that wrote off the sales, next to the one of the deposit, with status `SETTLED_VIA_RECEIVABLES`. Nothing is posted: the deposit went to Midaz when it arrived.

---

## Testing & Quality Assurance

The plugin enforces unit and integration testing across all adapters and business use cases using `testify` and `go-sqlmock`:

Run tests locally:
```bash
go test -v ./...
```

Run tests inside an isolated Docker container:
```bash
docker run --rm -v "$(pwd):/app" -w /app golang:1.24-alpine go test -v ./...
```

Build the production multi-stage Docker container:
```bash
docker build -t midaz-plugin-openfinance:latest .
```

### Endpoint tests

`test/endpoints` calls every route through the real handlers and a real PostgreSQL. Only Midaz and Pluggy are faked, over HTTP. A new route without a successful call makes it fail, and so does any 5xx caused by bad input. Each test creates and drops its own database, so the user needs `CREATEDB`. Without the variable the tests are skipped.

```bash
TEST_DATABASE_URL='postgres://user:password@localhost:5432/postgres?sslmode=disable' go test ./test/endpoints
```

---

## Project Structure

```
plugin-openfinance/
├── cmd/
│   └── app/
│       └── main.go                 # Application bootstrap & dependency injection
├── internal/
│   ├── adapters/
│   │   ├── http/
│   │   │   ├── in/                 # Fiber HTTP handlers, router & manifest
│   │   │   └── out/
│   │   │       └── midaz/          # Midaz double-entry posting & clearing account client
│   │   ├── postgres/               # PostgreSQL repository & embedded golang-migrate runner
│   │   └── providers/
│   │       ├── openfinance/        # Direct BACEN FAPI 1.0 mTLS & JWS engine
│   │       └── pluggy/             # Pluggy v2 client, cursor pagination & webhooks
│   ├── bootstrap/                  # Config loader, PostgreSQL DSN builder & server lifecycle
│   ├── domain/                     # Core domain entities (BankTransaction, BankConnection)
│   ├── services/
│   │   ├── command/                # CQRS Commands (Sync, Webhooks, Onboarding)
│   │   └── query/                  # CQRS Queries (Sync status, metrics)
│   └── workers/                    # Autonomous background sync worker
├── migrations/                     # Embedded SQL schema migrations (000001_init_schema)
├── examples/                       # Pre-configured environment profiles
│   ├── .env.pluggy.example         # Pluggy Aggregator profile
│   └── .env.openfinance.example    # Direct Open Finance Brasil profile
├── docs/                           # Deep-dive architecture and design specifications
├── Dockerfile                      # Multi-stage production container
└── docker-compose.yml              # Local orchestration with companion PostgreSQL
```

---

## Documentation Index

For deep-dive architectural specifications, refer to the documents in [`docs/`](docs/):

* [01. Product Requirements Document](docs/01-PRODUCT-REQUIREMENTS.md)
* [02. Technical Architecture Specification](docs/02-TECHNICAL-ARCHITECTURE.md)
* [03. Double-Entry & Midaz Accounting Model](docs/03-ACCOUNTING-DOUBLE-ENTRY.md)
* [04. Open Finance Brasil Direct (BACEN FAPI) Specification](docs/04-OPEN-FINANCE-BRASIL-SPEC.md)
* [05. Multi-Provider Strategy & Aggregator Fallback](docs/05-PROVIDER-STRATEGY.md)
* [06. API & Midaz Console Manifest Specification](docs/06-API-AND-MANIFEST-SPEC.md)
* [07. Implementation Plan & Traceability Matrix](docs/07-IMPLEMENTATION-PLAN.md)
* [08. Git Rules & Conventional Commits](docs/08-GIT-RULES-AND-CONVENTIONS.md)
* [09. Testing Strategy & Test Suites](docs/09-TESTING-STRATEGY.md)
* [10. Pluggy Provider Architecture Specification](docs/10-PLUGGY-PROVIDER-SPEC.md)
