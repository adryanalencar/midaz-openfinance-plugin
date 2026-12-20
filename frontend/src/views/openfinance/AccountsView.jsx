import { useState, useEffect, useCallback } from 'react';
import PropTypes from 'prop-types';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import Alert from '@mui/material/Alert';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, StatusBadge } from '@/components/alignly';
import DataState from '@/components/DataState';
import { openfinanceApi, API_BASE_URL } from '@/api/openfinanceApi';
import { describeApiError } from '@/api/apiError';
import { formatCurrency, formatDateTime } from '@/utils/formatters';
import ConnectAccountDialog from './ConnectAccountDialog';

// @assets
import { IconBuildingBank, IconRefresh, IconPlus, IconShieldCheck, IconWallet, IconClock } from '@tabler/icons-react';

/***************************  CONNECTED BANK ACCOUNTS VIEW  ***************************/

export default function AccountsView() {
  const [accounts, setAccounts] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [syncingId, setSyncingId] = useState(null);
  // Resultado da última sincronização por conta: { ok: boolean, message: string }
  const [syncResult, setSyncResult] = useState({});
  const [connectOpen, setConnectOpen] = useState(false);

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setAccounts(await openfinanceApi.getBankAccounts());
    } catch (err) {
      setAccounts([]);
      setError(describeApiError(err, API_BASE_URL));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadAccounts();
  }, [loadAccounts]);

  const handleSync = async (acc) => {
    setSyncingId(acc.id);
    try {
      const res = await openfinanceApi.triggerSync(acc);
      setSyncResult((prev) => ({ ...prev, [acc.id]: { ok: true, message: res?.message || 'Sincronização solicitada' } }));
      loadAccounts();
    } catch (err) {
      setSyncResult((prev) => ({ ...prev, [acc.id]: { ok: false, message: describeApiError(err, API_BASE_URL) } }));
    } finally {
      setSyncingId(null);
    }
  };

  return (
    <Box sx={{ pb: 6 }}>
      {/* Header */}
      <Stack
        direction={{ xs: 'column', sm: 'row' }}
        justifyContent="space-between"
        alignItems={{ xs: 'flex-start', sm: 'center' }}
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
            Contas Bancárias Conectadas
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Contas correntes integradas via Open Finance com atualização contínua de saldos e extratos
          </Typography>
        </Box>

        <Button
          variant="contained"
          startIcon={<IconPlus size={16} />}
          onClick={() => setConnectOpen(true)}
          sx={{
            borderRadius: '9999px',
            bgcolor: '#1D1D1D',
            color: '#FFFFFF',
            px: 3,
            '&:hover': { bgcolor: '#000000' }
          }}
        >
          Conectar Nova Conta Bancária
        </Button>
      </Stack>

      <DataState
        loading={loading}
        error={error}
        empty={accounts.length === 0}
        onRetry={loadAccounts}
        emptyTitle="Nenhuma conta bancária conectada"
        emptyDescription="Conecte uma conta via Open Finance para começar a importar o extrato."
      >
        {/* Grid of Bank Accounts (3 cards per row on desktop/laptop) */}
        <Grid container spacing={3}>
          {accounts.map((acc) => {
            const isSyncing = syncingId === acc.id;
            const result = syncResult[acc.id];

            return (
              <Grid size={{ xs: 12, sm: 6, lg: 4 }} key={acc.id}>
                <BentoCard
                  variant="white"
                  sx={{
                    p: 3.5,
                    height: '100%',
                    display: 'flex',
                    flexDirection: 'column',
                    justifyContent: 'space-between'
                  }}
                >
                  <Box>
                    <Stack direction="row" justifyContent="space-between" alignItems="flex-start" sx={{ mb: 2 }}>
                      <Stack direction="row" spacing={1.5} alignItems="center">
                        <Box
                          sx={{
                            width: 44,
                            height: 44,
                            borderRadius: '12px',
                            bgcolor: '#1D1D1D',
                            color: '#F0FD63',
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            flexShrink: 0
                          }}
                        >
                          <IconBuildingBank size={22} />
                        </Box>
                        <Box>
                          <Typography
                            sx={{
                              fontFamily: "'Plus Jakarta Sans', sans-serif",
                              fontWeight: 700,
                              fontSize: '16px',
                              color: '#1D1D1D'
                            }}
                          >
                            {acc.institutionName || 'Instituição não informada'}
                          </Typography>
                          <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>
                            Agência: {acc.branchNumber || '—'} • Conta: {acc.accountNumber || '—'}
                          </Typography>
                        </Box>
                      </Stack>
                      {acc.status && <StatusBadge variant={acc.status === 'ACTIVE' ? 'lime' : 'warning'}>{acc.status}</StatusBadge>}
                    </Stack>

                    {/* Account Information Details */}
                    <Box sx={{ p: 2, borderRadius: '14px', bgcolor: '#F3F3F3', mb: 2.5 }}>
                      <Stack spacing={1.2}>
                        <DetailRow icon={<IconWallet size={15} color="#666666" />} label="Conta no Midaz:" value={acc.midazAccountAlias} />
                        <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                          <Stack direction="row" spacing={1} alignItems="center">
                            <IconShieldCheck size={15} color="#666666" />
                            <Typography sx={{ fontSize: '12px', color: '#666666' }}>Conciliação de Cartão:</Typography>
                          </Stack>
                          <StatusBadge variant={acc.reconciliationEnabled ? 'lime' : 'neutral'}>
                            {acc.reconciliationEnabled ? 'Automática Ativa' : 'Depósito Direto'}
                          </StatusBadge>
                        </Box>
                        <DetailRow icon={<IconBuildingBank size={15} color="#666666" />} label="Conexão:" value={acc.provider} />
                        <DetailRow
                          icon={<IconClock size={15} color="#666666" />}
                          label="Última sincronização:"
                          value={acc.lastSyncAt ? formatDateTime(acc.lastSyncAt) : 'nunca'}
                        />
                      </Stack>
                    </Box>

                    {result && (
                      <Alert severity={result.ok ? 'success' : 'error'} sx={{ mb: 2, fontSize: '12px' }}>
                        {result.message}
                      </Alert>
                    )}
                  </Box>

                  <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ pt: 2, borderTop: '1px solid #E8E8E8' }}>
                    <Box>
                      <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>Saldo Disponível</Typography>
                      <Typography sx={{ fontSize: '18px', fontWeight: 700, color: '#1D1D1D' }}>{formatCurrency(acc.balance)}</Typography>
                    </Box>

                    <Button
                      size="small"
                      variant="outlined"
                      onClick={() => handleSync(acc)}
                      disabled={isSyncing || !acc.midazAccountAlias}
                      startIcon={isSyncing ? <CircularProgress size={14} color="inherit" /> : <IconRefresh size={14} />}
                      sx={{
                        borderRadius: '9999px',
                        color: '#1D1D1D',
                        borderColor: '#E8E8E8',
                        bgcolor: '#FFFFFF',
                        fontSize: '11px',
                        py: 0.5,
                        px: 2,
                        '&:hover': { bgcolor: '#F3F3F3' }
                      }}
                    >
                      {isSyncing ? 'Atualizando...' : 'Atualizar Extrato'}
                    </Button>
                  </Stack>
                </BentoCard>
              </Grid>
            );
          })}
        </Grid>
      </DataState>

      <ConnectAccountDialog open={connectOpen} onClose={() => setConnectOpen(false)} onConnected={loadAccounts} />
    </Box>
  );
}

function DetailRow({ icon, label, value }) {
  return (
    <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 1 }}>
      <Stack direction="row" spacing={1} alignItems="center" sx={{ flexShrink: 0 }}>
        {icon}
        <Typography sx={{ fontSize: '12px', color: '#666666' }}>{label}</Typography>
      </Stack>
      <Typography sx={{ fontSize: '12px', fontWeight: 600, color: '#1D1D1D', textAlign: 'right', wordBreak: 'break-all' }}>
        {value || '—'}
      </Typography>
    </Box>
  );
}

DetailRow.propTypes = {
  icon: PropTypes.node,
  label: PropTypes.string,
  value: PropTypes.string
};
