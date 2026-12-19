import PropTypes from 'prop-types';

// @mui
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

// @project
import { StatusBadge } from '@/components/alignly';
import { formatCurrency, formatDate } from '@/utils/formatters';

/***************************  BANK TRANSACTION ROW  ***************************/

export default function TransactionRow({ tx }) {
  const isCredit = tx.type === 'CREDIT';

  return (
    <Box
      sx={{
        display: 'flex',
        flexDirection: { xs: 'column', md: 'row' },
        alignItems: { xs: 'flex-start', md: 'center' },
        justifyContent: 'space-between',
        p: 2,
        borderRadius: '16px',
        bgcolor: '#FFFFFF',
        border: '1px solid #E8E8E8',
        gap: 2,
        transition: 'all 0.15s ease',
        '&:hover': {
          borderColor: '#D0D0D0',
          boxShadow: '0 4px 16px rgba(0, 0, 0, 0.04)'
        }
      }}
    >
      <Stack direction="row" spacing={2} alignItems="center">
        <Box
          sx={{
            width: 44,
            height: 44,
            borderRadius: '12px',
            bgcolor: isCredit ? '#F0FD63' : '#1D1D1D',
            color: isCredit ? '#1D1D1D' : '#FFFFFF',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontWeight: 700,
            fontSize: '12px',
            flexShrink: 0
          }}
        >
          {(tx.bank || '—').slice(0, 3).toUpperCase()}
        </Box>
        <Box>
          <Typography sx={{ fontWeight: 700, fontSize: '13px', color: '#1D1D1D' }}>{tx.description || 'Sem descrição'}</Typography>
          <Typography sx={{ fontSize: '11px', color: '#919EAB', mt: 0.25 }}>
            {tx.bank ? `${tx.bank} • ` : ''}
            {formatDate(tx.bookingDate)}
          </Typography>
        </Box>
      </Stack>

      <Box sx={{ textAlign: { xs: 'left', md: 'right' } }}>
        <Typography sx={{ fontWeight: 700, fontSize: '14px', color: tx.amount > 0 ? '#15803d' : '#1D1D1D' }}>
          {formatCurrency(tx.amount)}
        </Typography>
        <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>{isCredit ? 'Crédito em Conta' : 'Débito'}</Typography>
      </Box>

      <Box sx={{ alignSelf: { xs: 'flex-start', md: 'center' } }}>
        <StatusBadge variant={tx.reconciliationFlag ? 'lime' : 'neutral'}>
          {tx.reconciliationFlag ? 'Conciliação de Cartão' : 'Lançamento Direto'}
        </StatusBadge>
      </Box>
    </Box>
  );
}

TransactionRow.propTypes = {
  tx: PropTypes.object.isRequired
};
