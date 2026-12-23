import { useState, useEffect, useCallback } from 'react';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import Alert from '@mui/material/Alert';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, KpiCard, StatusBadge, PillTabs } from '@/components/alignly';
import DataState from '@/components/DataState';
import TransactionRow from '@/components/TransactionRow';
import { openfinanceApi, API_BASE_URL } from '@/api/openfinanceApi';
import { describeApiError } from '@/api/apiError';
import { formatCurrency, formatDateTime, toNumber } from '@/utils/formatters';
import { daysUntil, consentBadge } from '@/utils/consents';

// @assets
import { IconBuildingBank, IconRefresh, IconArrowsExchange, IconCheck, IconShieldCheck, IconArrowUpRight } from '@tabler/icons-react';

const RECENT_LIMIT = 10;

const settle = (result, setData, setError, fallback) => {
  if (result.status === 'fulfilled') {
    setData(result.value);
    setError(null);
  } else {
    setData(fallback);
    setError(describeApiError(result.reason, API_BASE_URL));
  }
};

/***************************  OPEN FINANCE DASHBOARD VIEW  ***************************/

export default function DashboardView() {
  const [loading, setLoading] = useState(true);
  const [syncing, setSyncing] = useState(false);
  const [syncFeedback, setSyncFeedback] = useState(null);
  const [activeTab, setActiveTab] = useState('all');

  const [statusData, setStatusData] = useState(null);
  const [statusError, setStatusError] = useState(null);
  const [accounts, setAccounts] = useState([]);
  const [accountsError, setAccountsError] = useState(null);
  const [consents, setConsents] = useState([]);
  const [consentsError, setConsentsError] = useState(null);
  const [transactions, setTransactions] = useState([]);
  const [transactionsError, setTransactionsError] = useState(null);

  const tabs = [
    { label: 'Todos os Lançamentos', value: 'all' },
    { label: 'Vendas no Cartão', value: 'reconciliation' },
    { label: 'Depósitos e PIX', value: 'direct' }
  ];

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [statusRes, accountsRes, consentsRes, txRes] = await Promise.allSettled([
        openfinanceApi.getStatus(),
        openfinanceApi.getBankAccounts(),
        openfinanceApi.getConsents(),
        openfinanceApi.getTransactions()
      ]);
      settle(statusRes, setStatusData, setStatusError, null);
      settle(accountsRes, setAccounts, setAccountsError, []);
      settle(consentsRes, setConsents, setConsentsError, []);
      settle(txRes, setTransactions, setTransactionsError, []);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadData();
  }, [loadData]);

  const syncableAccounts = accounts.filter((a) => a.id && a.midazAccountAlias);

  const handleManualSync = async () => {
    setSyncing(true);
    setSyncFeedback(null);
    const results = await Promise.allSettled(syncableAccounts.map((acc) => openfinanceApi.triggerSync(acc)));
    const failed = results.filter((r) => r.status === 'rejected');
    if (failed.length === 0) {
      setSyncFeedback({ ok: true, message: `Sincronização solicitada para ${results.length} conta(s).` });
    } else {
      setSyncFeedback({
        ok: false,
        message: `${failed.length} de ${results.length} sincronização(ões) falharam: ${describeApiError(failed[0].reason, API_BASE_URL)}`
      });
    }
    setSyncing(false);
    loadData();
  };

  const filteredTransactions = transactions.filter((tx) => {
    if (activeTab === 'reconciliation') return tx.reconciliationFlag;
    if (activeTab === 'direct') return !tx.reconciliationFlag;
    return true;
  });

  const balances = accounts.map((a) => toNumber(a.balance)).filter((b) => b !== null);
  const totalBalance = balances.length ? balances.reduce((s, b) => s + b, 0) : null;
  const institutions = [...new Set(accounts.map((a) => a.institutionName).filter(Boolean))];
  const show = (value, err) => (loading || err ? '—' : value);

  return (
    <Box sx={{ pb: 6 }}>
      {/* Header */}
      <Stack
        direction={{ xs: 'column', md: 'row' }}
        justifyContent="space-between"
        alignItems={{ xs: 'flex-start', md: 'center' }}
        spacing={2}
        sx={{ mb: 4 }}
      >
        <Box>
          <Typography
            variant="h4"
            sx={{
              fontFamily: "'Plus Jakarta Sans', sans-serif",
              fontWeight: 700,
              color: '#1D1D1D',
              letterSpacing: '-0.03em',
              mb: 0.5
            }}
          >
            Gestão Open Finance e Extratos
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Acompanhamento consolidado de saldos bancários e conciliação automática com maquininhas
          </Typography>
        </Box>

        <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" gap={1}>
          <Button
            variant="contained"
            onClick={handleManualSync}
            disabled={syncing || loading || syncableAccounts.length === 0}
            title={syncableAccounts.length === 0 ? 'Nenhuma conta bancária disponível para sincronizar' : undefined}
            startIcon={syncing ? <CircularProgress size={16} color="inherit" /> : <IconRefresh size={16} />}
            sx={{
              borderRadius: '9999px',
              bgcolor: '#1D1D1D',
              color: '#FFFFFF',
              px: 3,
              '&:hover': { bgcolor: '#000000' }
            }}
          >
            {syncing ? 'Sincronizando extratos...' : 'Sincronizar Bancos'}
          </Button>
          <PillTabs tabs={tabs} activeTab={activeTab} onChange={setActiveTab} />
        </Stack>
      </Stack>

      {syncFeedback && (
        <Alert severity={syncFeedback.ok ? 'success' : 'error'} onClose={() => setSyncFeedback(null)} sx={{ mb: 3 }}>
          {syncFeedback.message}
        </Alert>
      )}

      {statusError && (
        <Alert severity="error" sx={{ mb: 3 }}>
          Status da sincronização indisponível: {statusError}
        </Alert>
      )}

      {/* KPI Bento Grid */}
      <Grid container spacing={3} sx={{ mb: 3 }}>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Bancos Conectados"
            value={show(accounts.length, accountsError)}
            subtitle={accountsError ? 'Lista de contas indisponível' : institutions.join(', ') || 'Nenhuma conta conectada'}
            variant="white"
            icon={<IconBuildingBank size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Lançamentos Importados"
            value={show(statusData?.totalTransactionsIngested ?? '—', statusError)}
            subtitle={
              statusData?.lastSyncAt ? `Última sincronização: ${formatDateTime(statusData.lastSyncAt)}` : 'Sem sincronização registrada'
            }
            badgeText={!loading && statusData?.failedConnections ? `${statusData.failedConnections} conta(s) com falha` : undefined}
            badgeVariant="danger"
            variant="white"
            icon={<IconCheck size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Saldo Bancário Consolidado"
            value={show(formatCurrency(totalBalance), accountsError)}
            subtitle={totalBalance === null ? 'Saldo não informado pela API' : 'Soma dos saldos das contas conectadas'}
            variant="lime"
            icon={<IconArrowsExchange size={20} />}
          />
        </Grid>
      </Grid>

      {/* Featured Bento Highlight (Reconciliation Antiduplication) */}
      <Grid container spacing={3} sx={{ mb: 4 }}>
        <Grid size={{ xs: 12, lg: 7 }}>
          <BentoCard variant="dark" sx={{ height: '100%', p: 3.5 }}>
            <Stack direction="row" justifyContent="space-between" alignItems="flex-start" sx={{ mb: 2 }}>
              <Box>
                <StatusBadge variant="lime" sx={{ mb: 1.5 }}>
                  Proteção Antiduplicação
                </StatusBadge>
                <Typography
                  sx={{
                    fontFamily: "'Plus Jakarta Sans', sans-serif",
                    fontSize: '20px',
                    fontWeight: 700,
                    color: '#FFFFFF',
                    letterSpacing: '-0.02em',
                    mb: 1
                  }}
                >
                  Conciliação Inteligente entre Maquininhas e Bancos
                </Typography>
                <Typography sx={{ color: '#919EAB', fontSize: '13px', lineHeight: 1.6, maxWidth: 540 }}>
                  O Midaz cruza os comprovantes de venda das suas maquininhas de cartão com os depósitos bancários. Assim, seu caixa e seu
                  extrato ficam conciliados, sem duplicidade de saldo.
                </Typography>
              </Box>
              <Box
                sx={{
                  p: 1.5,
                  borderRadius: '16px',
                  bgcolor: '#262626',
                  color: '#F0FD63',
                  display: { xs: 'none', sm: 'flex' }
                }}
              >
                <IconShieldCheck size={28} />
              </Box>
            </Stack>

            <Stack direction="row" spacing={3} sx={{ pt: 2, borderTop: '1px solid rgba(255, 255, 255, 0.1)' }}>
              <Box>
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase' }}>Contas com Conciliação</Typography>
                <Typography sx={{ color: '#FFFFFF', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {show(accounts.filter((a) => a.reconciliationEnabled).length, accountsError)}
                </Typography>
              </Box>
              <Box>
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase' }}>Provedor</Typography>
                <Typography sx={{ color: '#FFFFFF', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {show(statusData?.provider || '—', statusError)}
                </Typography>
              </Box>
              <Box>
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase' }}>Status do Serviço</Typography>
                <Typography sx={{ color: '#F0FD63', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {statusError ? 'Indisponível' : show(statusData?.status || '—')}
                </Typography>
              </Box>
            </Stack>
          </BentoCard>
        </Grid>

        <Grid size={{ xs: 12, lg: 5 }}>
          <BentoCard
            variant="white"
            sx={{ height: '100%', p: 3.5, display: 'flex', flexDirection: 'column', justifyContent: 'space-between' }}
          >
            <Box>
              <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 2 }}>
                <Typography sx={{ fontFamily: "'Plus Jakarta Sans', sans-serif", fontWeight: 700, fontSize: '16px' }}>
                  Autorizações Open Finance
                </Typography>
                {!loading && !consentsError && <StatusBadge variant="lime">{consents.length} Autorização(ões)</StatusBadge>}
              </Stack>

              <DataState
                compact
                loading={loading}
                error={consentsError}
                empty={consents.length === 0}
                onRetry={loadData}
                emptyTitle="Nenhuma autorização Open Finance"
              >
                <Stack spacing={2}>
                  {consents.map((c) => {
                    const days = daysUntil(c.expiresAt);
                    const badge = consentBadge(c);
                    return (
                      <Box
                        key={c.id}
                        sx={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          p: 1.5,
                          borderRadius: '14px',
                          bgcolor: '#F3F3F3'
                        }}
                      >
                        <Stack direction="row" spacing={1.5} alignItems="center">
                          <Box
                            sx={{
                              width: 32,
                              height: 32,
                              borderRadius: '10px',
                              bgcolor: '#1D1D1D',
                              color: '#FFFFFF',
                              display: 'flex',
                              alignItems: 'center',
                              justifyContent: 'center',
                              fontWeight: 700,
                              fontSize: '11px'
                            }}
                          >
                            {(c.institution || '?')[0]}
                          </Box>
                          <Box>
                            <Typography sx={{ fontSize: '13px', fontWeight: 600, color: '#1D1D1D' }}>
                              {c.institution || 'Instituição não informada'}
                            </Typography>
                            <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>
                              {days === null ? 'Validade não informada' : days > 0 ? `${days} dias restantes` : 'Expirada'}
                            </Typography>
                          </Box>
                        </Stack>
                        <StatusBadge variant={badge.variant}>{badge.label}</StatusBadge>
                      </Box>
                    );
                  })}
                </Stack>
              </DataState>
            </Box>

            <Button
              variant="text"
              href="/openfinance/consents"
              endIcon={<IconArrowUpRight size={16} />}
              sx={{
                alignSelf: 'flex-start',
                mt: 2,
                p: 0,
                color: '#1D1D1D',
                fontWeight: 600,
                fontSize: '12px',
                '&:hover': { bgcolor: 'transparent', textDecoration: 'underline' }
              }}
            >
              Gerenciar Autorizações e Renovações
            </Button>
          </BentoCard>
        </Grid>
      </Grid>

      {/* Transactions & Statement Mirror Table */}
      <BentoCard variant="white" sx={{ p: 3 }}>
        <Box sx={{ mb: 3 }}>
          <Typography
            variant="h6"
            sx={{
              fontFamily: "'Plus Jakarta Sans', sans-serif",
              fontWeight: 700,
              color: '#1D1D1D',
              letterSpacing: '-0.02em'
            }}
          >
            Últimas Movimentações Bancárias
          </Typography>
          <Typography variant="caption" sx={{ color: '#919EAB' }}>
            Extrato bancário sincronizado com o Midaz
          </Typography>
        </Box>

        <DataState
          loading={loading}
          error={transactionsError}
          empty={filteredTransactions.length === 0}
          onRetry={loadData}
          emptyTitle="Nenhuma movimentação sincronizada"
          emptyDescription="O extrato aparece aqui depois da primeira sincronização de uma conta bancária."
        >
          <Stack spacing={1.5}>
            {filteredTransactions.slice(0, RECENT_LIMIT).map((tx) => (
              <TransactionRow key={tx.id} tx={tx} />
            ))}
          </Stack>
        </DataState>
      </BentoCard>
    </Box>
  );
}
