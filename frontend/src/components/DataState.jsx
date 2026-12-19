import PropTypes from 'prop-types';

// @mui
import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import CircularProgress from '@mui/material/CircularProgress';

// @assets
import { IconAlertTriangle, IconInbox, IconRefresh } from '@tabler/icons-react';

/***************************  DATA STATE (loading / erro / vazio)  ***************************/

/**
 * Mostra o estado real de uma consulta à API: carregando, erro (com botão de tentar de novo) ou vazio.
 * Quando nenhum desses estados se aplica, renderiza os filhos.
 */
export default function DataState({
  loading,
  error,
  empty,
  onRetry,
  emptyTitle,
  emptyDescription,
  emptyAction,
  compact = false,
  children
}) {
  const py = compact ? 3 : 6;

  if (loading) {
    return (
      <Stack alignItems="center" justifyContent="center" spacing={1.5} sx={{ py }}>
        <CircularProgress size={24} sx={{ color: '#1D1D1D' }} />
        <Typography sx={{ fontSize: '12px', color: '#919EAB' }}>Carregando dados da API...</Typography>
      </Stack>
    );
  }

  if (error) {
    return (
      <Box
        role="alert"
        sx={{
          py,
          px: 3,
          borderRadius: '16px',
          border: '1px solid rgba(239, 68, 68, 0.2)',
          bgcolor: 'rgba(239, 68, 68, 0.06)'
        }}
      >
        <Stack alignItems="center" spacing={1.5} sx={{ textAlign: 'center' }}>
          <IconAlertTriangle size={28} color="#b91c1c" />
          <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#b91c1c' }}>Não foi possível carregar os dados</Typography>
          <Typography sx={{ fontSize: '12px', color: '#666666', maxWidth: 520 }}>{error}</Typography>
          {onRetry && (
            <Button
              variant="outlined"
              size="small"
              onClick={onRetry}
              startIcon={<IconRefresh size={14} />}
              sx={{ borderRadius: '9999px', borderColor: '#E8E8E8', color: '#1D1D1D', bgcolor: '#FFFFFF' }}
            >
              Tentar novamente
            </Button>
          )}
        </Stack>
      </Box>
    );
  }

  if (empty) {
    return (
      <Box sx={{ py, px: 3, borderRadius: '16px', border: '1px dashed #E8E8E8', bgcolor: '#FAFAFA' }}>
        <Stack alignItems="center" spacing={1.5} sx={{ textAlign: 'center' }}>
          <IconInbox size={28} color="#919EAB" />
          <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#1D1D1D' }}>{emptyTitle}</Typography>
          {emptyDescription && <Typography sx={{ fontSize: '12px', color: '#919EAB', maxWidth: 520 }}>{emptyDescription}</Typography>}
          {emptyAction}
        </Stack>
      </Box>
    );
  }

  return children;
}

DataState.propTypes = {
  loading: PropTypes.bool,
  error: PropTypes.string,
  empty: PropTypes.bool,
  onRetry: PropTypes.func,
  emptyTitle: PropTypes.string,
  emptyDescription: PropTypes.string,
  emptyAction: PropTypes.node,
  compact: PropTypes.bool,
  children: PropTypes.node
};
