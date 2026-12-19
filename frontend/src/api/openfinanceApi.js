import axios from 'axios';

export const API_BASE_URL = import.meta.env.VITE_API_URL || 'http://localhost:8085';

const api = axios.create({
  baseURL: API_BASE_URL,
  timeout: 15000,
  headers: {
    'Content-Type': 'application/json'
  }
});

// Sem dados mockados: toda falha da API é propagada para a tela mostrar o erro real.
// Hoje o backend expõe apenas /v1/sync e /v1/sync/status; as rotas de contas, consentimentos e
// extrato ainda não existem e por isso as telas mostram o erro "recurso não existe".
// Os normalizadores abaixo aceitam camelCase (padrão do backend) e snake_case.

const pick = (obj, ...keys) => {
  for (const k of keys) {
    if (obj?.[k] !== undefined && obj?.[k] !== null && obj?.[k] !== '') return obj[k];
  }
  return undefined;
};

const asList = (data, ...keys) => {
  if (Array.isArray(data)) return data;
  for (const k of keys) if (Array.isArray(data?.[k])) return data[k];
  return [];
};

function normalizeStatus(data) {
  return {
    status: pick(data, 'status'),
    provider: pick(data, 'provider'),
    accountsTracked: pick(data, 'accountsTracked', 'accounts_tracked'),
    totalTransactionsIngested: pick(data, 'totalTransactionsIngested', 'total_transactions_ingested'),
    failedTransactions: pick(data, 'failedTransactions', 'failed_transactions'),
    lastSyncAt: pick(data, 'lastSyncAt', 'last_successful_sync', 'last_sync_at')
  };
}

function normalizeBankAccount(a) {
  return {
    id: pick(a, 'bankAccountId', 'bank_account_id', 'id'),
    institutionName: pick(a, 'institutionName', 'institution_name', 'brandName', 'bankCompe'),
    branchNumber: pick(a, 'branchCode', 'branchNumber', 'branch_number'),
    accountNumber: pick(a, 'number', 'accountNumber', 'account_number'),
    accountType: pick(a, 'type', 'accountType', 'account_type'),
    midazAccountAlias: pick(a, 'midazAccountAlias', 'midaz_account_alias'),
    reconciliationEnabled: Boolean(pick(a, 'reconciliationEnabled', 'reconciliation_enabled')),
    provider: pick(a, 'provider', 'connector'),
    balance: pick(a, 'balance'),
    status: pick(a, 'status'),
    lastSyncAt: pick(a, 'lastSyncAt', 'last_sync_at')
  };
}

function normalizeConsent(c) {
  return {
    id: pick(c, 'id', 'consentId', 'consent_id'),
    institution: pick(c, 'institution', 'institutionName', 'institution_name', 'bankCompe'),
    status: pick(c, 'status'),
    permissions: asList(pick(c, 'permissions')),
    createdAt: pick(c, 'createdAt', 'created_at'),
    expiresAt: pick(c, 'expiresAt', 'expires_at', 'tokenExpiresAt')
  };
}

function normalizeTransaction(t) {
  const type = String(pick(t, 'creditDebitType', 'creditDebit', 'type') || '').toUpperCase();
  const raw = Number(pick(t, 'amount'));
  const amount = Number.isFinite(raw) ? (type === 'DEBIT' ? -Math.abs(raw) : raw) : null;
  return {
    id: pick(t, 'id', 'bankTransactionId'),
    description: pick(t, 'description') || '',
    bank: pick(t, 'bank', 'institutionName', 'bankCompe') || '',
    type,
    amount,
    bookingDate: pick(t, 'bookingDateTime', 'booking_date', 'transactionDate'),
    reconciliationFlag: Boolean(pick(t, 'reconciliationFlag', 'reconciliation_flag', 'reconciliationEnabled')),
    status: pick(t, 'status')
  };
}

export const openfinanceApi = {
  async getStatus() {
    const response = await api.get('/v1/sync/status');
    return normalizeStatus(response.data);
  },

  async getBankAccounts() {
    const response = await api.get('/v1/accounts');
    return asList(response.data, 'items', 'accounts').map(normalizeBankAccount);
  },

  /** O backend exige a conta bancária e a conta Midaz de destino. */
  async triggerSync(account) {
    const response = await api.post('/v1/sync', {
      bank_account_id: account.id,
      target_midaz_account_alias: account.midazAccountAlias
    });
    return response.data;
  },

  async getConsents() {
    const response = await api.get('/v1/consents');
    return asList(response.data, 'items', 'consents').map(normalizeConsent);
  },

  async getTransactions() {
    const response = await api.get('/v1/transactions');
    return asList(response.data, 'items', 'transactions').map(normalizeTransaction);
  }
};
