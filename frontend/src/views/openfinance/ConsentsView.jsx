import { useState, useEffect, useCallback } from 'react';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';

// @project
import { BentoCard, StatusBadge } from '@/components/alignly';
import DataState from '@/components/DataState';
import { openfinanceApi, API_BASE_URL } from '@/api/openfinanceApi';
import { describeApiError } from '@/api/apiError';
import { formatDate } from '@/utils/formatters';
import { daysUntil, consentBadge } from '@/utils/consents';

// @assets
import { IconShieldCheck, IconClock, IconCheck, IconRefresh } from '@tabler/icons-react';

const permissionLabels = {
  ACCOUNTS_ALL: 'Dados, Saldo e Extrato da Conta',
  ACCOUNTS_LIST: 'Consulta de Dados da Conta',
  ACCOUNTS_BALANCES: 'Saldo da Conta',
  ACCOUNTS_LIMITS: 'Limites da Conta',
  ACCOUNTS_TRANSACTIONS: 'Extrato e Movimentações Financeiras',
  ACCOUNTS_READ: 'Consulta de Dados da Conta',
  BALANCES_READ: 'Saldo Consolidado em Tempo Real',
  TRANSACTIONS_READ: 'Extrato e Movimentações Financeiras'
};

/***************************  OPEN FINANCE CONSENTS VIEW  ***************************/

export default function ConsentsView() {
  const [consents, setConsents] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);

  const loadConsents = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setConsents(await openfinanceApi.getConsents());
    } catch (err) {
      setConsents([]);
      setError(describeApiError(err, API_BASE_URL));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadConsents();
  }, [loadConsents]);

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
            Autorizações Open Finance
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Consentimentos bancários regulamentados pelo Banco Central para leitura de extratos
          </Typography>
        </Box>

        <StatusBadge variant="neutral" icon={<IconShieldCheck size={14} />}>
          Regulado pelo Banco Central
        </StatusBadge>
      </Stack>

      <DataState
        loading={loading}
        error={error}
        empty={consents.length === 0}
        onRetry={loadConsents}
        emptyTitle="Nenhuma autorização Open Finance"
        emptyDescription="As autorizações aparecem aqui depois que uma conta bancária for conectada."
      >
        <Grid container spacing={3}>
          {consents.map((consent) => {
            const days = daysUntil(consent.expiresAt);
            const badge = consentBadge(consent);
            const needsRenewal = badge.variant !== 'lime';

            return (
              <Grid size={{ xs: 12, sm: 6, lg: 4 }} key={consent.id}>
                <BentoCard
                  variant="white"
                  sx={{
                    p: 3,
                    height: '100%',
                    display: 'flex',
                    flexDirection: 'column',
                    justifyContent: 'space-between'
                  }}
                >
                  <Box>
                    <Stack direction="row" justifyContent="space-between" alignItems="flex-start" sx={{ mb: 2 }}>
                      <Typography
                        sx={{
                          fontFamily: "'Plus Jakarta Sans', sans-serif",
                          fontWeight: 700,
                          fontSize: '16px',
                          color: '#1D1D1D'
                        }}
                      >
                        {consent.institution || 'Instituição não informada'}
                      </Typography>
                      <StatusBadge variant={badge.variant}>{badge.label}</StatusBadge>
                    </Stack>

                    <Stack spacing={1} sx={{ p: 2, borderRadius: '14px', bgcolor: '#F3F3F3', mb: 2.5 }}>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <IconClock size={15} color="#919EAB" />
                        <Typography sx={{ fontSize: '12px', color: '#666666' }}>
                          {days === null ? (
                            'Validade não informada'
                          ) : days > 0 ? (
                            <>
                              Expira em: <strong>{days} dias</strong>
                            </>
                          ) : (
                            <strong>Expirada</strong>
                          )}
                        </Typography>
                      </Stack>
                      <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>Válido até {formatDate(consent.expiresAt)}</Typography>

                      {consent.permissions.length > 0 && (
                        <Box sx={{ mt: 1 }}>
                          <Typography sx={{ fontSize: '11px', fontWeight: 600, color: '#1D1D1D', mb: 0.75 }}>Permissões Ativas:</Typography>
                          <Stack spacing={0.5}>
                            {consent.permissions.map((p) => (
                              <Stack key={p} direction="row" spacing={1} alignItems="center">
                                <IconCheck size={13} color="#15803d" />
                                <Typography sx={{ fontSize: '11px', color: '#666666' }}>{permissionLabels[p] || p}</Typography>
                              </Stack>
                            ))}
                          </Stack>
                        </Box>
                      )}
                    </Stack>
                  </Box>

                  <Button
                    variant={needsRenewal ? 'contained' : 'outlined'}
                    fullWidth
                    startIcon={<IconRefresh size={14} />}
                    sx={{
                      borderRadius: '9999px',
                      ...(needsRenewal
                        ? {
                            bgcolor: '#1D1D1D',
                            color: '#FFFFFF',
                            '&:hover': { bgcolor: '#000000' }
                          }
                        : {
                            borderColor: '#E8E8E8',
                            color: '#1D1D1D',
                            bgcolor: '#FFFFFF',
                            '&:hover': { bgcolor: '#F3F3F3' }
                          }),
                      fontSize: '12px',
                      py: 0.75
                    }}
                  >
                    {needsRenewal ? 'Renovar Autorização' : 'Verificar Status da Conexão'}
                  </Button>
                </BentoCard>
              </Grid>
            );
          })}
        </Grid>
      </DataState>
    </Box>
  );
}
