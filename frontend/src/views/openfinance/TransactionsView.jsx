import { useState, useEffect, useCallback } from 'react';

// @mui
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import TextField from '@mui/material/TextField';
import InputAdornment from '@mui/material/InputAdornment';

// @project
import { BentoCard } from '@/components/alignly';
import DataState from '@/components/DataState';
import TransactionRow from '@/components/TransactionRow';
import { openfinanceApi, API_BASE_URL } from '@/api/openfinanceApi';
import { describeApiError } from '@/api/apiError';

// @assets
import { IconSearch } from '@tabler/icons-react';

/***************************  TRANSACTIONS & MIRRORED STATEMENTS VIEW  ***************************/

export default function TransactionsView() {
  const [transactions, setTransactions] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [searchQuery, setSearchQuery] = useState('');

  const loadTransactions = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setTransactions(await openfinanceApi.getTransactions());
    } catch (err) {
      setTransactions([]);
      setError(describeApiError(err, API_BASE_URL));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadTransactions();
  }, [loadTransactions]);

  const q = searchQuery.toLowerCase();
  const filtered = transactions.filter((t) => !q || t.description.toLowerCase().includes(q) || t.bank.toLowerCase().includes(q));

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
            Extrato Bancário Consolidado
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Histórico de movimentações sincronizadas e conciliação com recebíveis de cartão
          </Typography>
        </Box>

        <TextField
          size="small"
          placeholder="Buscar no extrato..."
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          InputProps={{
            startAdornment: (
              <InputAdornment position="start">
                <IconSearch size={16} color="#919EAB" />
              </InputAdornment>
            ),
            sx: { borderRadius: '9999px', bgcolor: '#FFFFFF', fontSize: '12px', width: 260 }
          }}
        />
      </Stack>

      {/* Main Table Bento Card */}
      <BentoCard variant="white" sx={{ p: 3 }}>
        <DataState
          loading={loading}
          error={error}
          empty={filtered.length === 0}
          onRetry={loadTransactions}
          emptyTitle={transactions.length === 0 ? 'Nenhuma movimentação sincronizada' : 'Nenhuma movimentação encontrada'}
          emptyDescription={
            transactions.length === 0
              ? 'O extrato aparece aqui depois da primeira sincronização de uma conta bancária.'
              : 'Ajuste a busca para ver outras movimentações.'
          }
        >
          <Stack spacing={1.5}>
            {filtered.map((tx) => (
              <TransactionRow key={tx.id} tx={tx} />
            ))}
          </Stack>
        </DataState>
      </BentoCard>
    </Box>
  );
}
