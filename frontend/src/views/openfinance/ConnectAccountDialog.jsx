import { useCallback, useEffect, useMemo, useState } from 'react';
import PropTypes from 'prop-types';

// @mui
import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import CircularProgress from '@mui/material/CircularProgress';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControlLabel from '@mui/material/FormControlLabel';
import MenuItem from '@mui/material/MenuItem';
import Radio from '@mui/material/Radio';
import RadioGroup from '@mui/material/RadioGroup';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';

// @project
import { openfinanceApi } from '@/api/openfinanceApi';
import { openPluggyConnect } from '@/utils/pluggyConnect';

// @assets
import { IconBuildingBank, IconCheck } from '@tabler/icons-react';

/***************************  HELPERS  ***************************/

// Same rules as the backend (internal/services/command/alias.go): lowercase, no accents, words joined by "_", never "/".
export function slugify(text) {
  return (text || '')
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '');
}

const ALIAS_PATTERN = /^@[a-zA-Z0-9@:_-]+$/;

function normalizeAlias(alias) {
  const trimmed = (alias || '').trim();
  if (!trimmed) return '';
  return trimmed.startsWith('@') ? trimmed : `@${trimmed}`;
}

function aliasError(alias) {
  if (!alias) return '';
  if (alias.includes('/')) return 'Use "_" no lugar de "/"';
  if (!ALIAS_PATTERN.test(alias)) return 'Use apenas letras, números e @ : _ -';
  if (alias.toLowerCase().includes('@external')) return 'O alias não pode conter "@external"';
  return '';
}

const onlyDigits = (value) => (value || '').replace(/\D/g, '');

function formatCNPJ(value) {
  const d = onlyDigits(value).slice(0, 14);
  return d
    .replace(/^(\d{2})(\d)/, '$1.$2')
    .replace(/^(\d{2})\.(\d{3})(\d)/, '$1.$2.$3')
    .replace(/\.(\d{3})(\d)/, '.$1/$2')
    .replace(/(\d{4})(\d)/, '$1-$2');
}

function isValidCNPJ(value) {
  const d = onlyDigits(value);
  if (d.length !== 14 || /^(\d)\1+$/.test(d)) return false;
  const calc = (base, weights) => {
    const sum = weights.reduce((acc, w, i) => acc + Number(base[i]) * w, 0);
    const r = sum % 11;
    return r < 2 ? 0 : 11 - r;
  };
  const w1 = [5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2];
  const w2 = [6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2];
  return calc(d, w1) === Number(d[12]) && calc(d, w2) === Number(d[13]);
}

const fieldSx = { '& .MuiOutlinedInput-root': { borderRadius: '12px' } };
const pillButtonSx = { borderRadius: '9999px', px: 3 };

/***************************  CONNECT ACCOUNT DIALOG  ***************************/

export default function ConnectAccountDialog({ open, onClose, onConnected }) {
  // Mother account
  const [motherMode, setMotherMode] = useState('existing');
  const [mothers, setMothers] = useState([]);
  const [mothersLoading, setMothersLoading] = useState(false);
  const [mothersError, setMothersError] = useState('');
  const [motherId, setMotherId] = useState('');
  const [newName, setNewName] = useState('');
  const [newCnpj, setNewCnpj] = useState('');
  const [newAlias, setNewAlias] = useState('');

  // Bank
  const [bankLoading, setBankLoading] = useState(false);
  const [bankError, setBankError] = useState('');
  const [itemData, setItemData] = useState(null);
  const [accountId, setAccountId] = useState('');

  // Submit
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState('');
  const [result, setResult] = useState(null);

  const loadMothers = useCallback(async () => {
    setMothersLoading(true);
    setMothersError('');
    try {
      const items = await openfinanceApi.getMotherAccounts();
      setMothers(items);
      if (items.length === 0) setMotherMode('new');
    } catch (err) {
      setMothersError(err.message);
    } finally {
      setMothersLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setMotherMode('existing');
    setMotherId('');
    setNewName('');
    setNewCnpj('');
    setNewAlias('');
    setItemData(null);
    setAccountId('');
    setBankError('');
    setSubmitError('');
    setResult(null);
    loadMothers();
  }, [open, loadMothers]);

  const selectedMother = mothers.find((m) => m.id === motherId);
  const normalizedNewAlias = normalizeAlias(newAlias);
  const newAliasError = aliasError(normalizedNewAlias);
  const cnpjError = newCnpj && onlyDigits(newCnpj).length === 14 && !isValidCNPJ(newCnpj) ? 'CNPJ inválido' : '';

  const motherAliasPreview = useMemo(() => {
    if (motherMode === 'existing') return selectedMother?.alias || (selectedMother ? `@${slugify(selectedMother.name)}` : '');
    return normalizedNewAlias || (newName ? `@${slugify(newName)}` : '');
  }, [motherMode, selectedMother, normalizedNewAlias, newName]);

  const subAliasPreview = motherAliasPreview && itemData?.institution ? `${motherAliasPreview}_of_${slugify(itemData.institution)}` : '';

  const motherReady = motherMode === 'existing' ? Boolean(motherId) : Boolean(newName.trim()) && isValidCNPJ(newCnpj) && !newAliasError;
  const canSubmit = motherReady && Boolean(itemData?.itemId) && Boolean(accountId) && !submitting && !result;

  const handleConnectBank = async () => {
    setBankLoading(true);
    setBankError('');
    try {
      const token = await openfinanceApi.createPluggyConnectToken();
      const cnpj = motherMode === 'new' ? onlyDigits(newCnpj) : selectedMother?.metadata?.document;
      const itemId = await openPluggyConnect({ connectToken: token, cnpj });
      if (!itemId) return; // user closed the widget
      const data = await openfinanceApi.getPluggyItemAccounts(itemId);
      setItemData(data);
      const accounts = data?.items || [];
      if (accounts.length === 0) {
        setBankError('O banco conectado não retornou nenhuma conta.');
      }
      setAccountId(accounts.length === 1 ? accounts[0].id : '');
    } catch (err) {
      setBankError(err.message);
    } finally {
      setBankLoading(false);
    }
  };

  const handleSubmit = async () => {
    setSubmitting(true);
    setSubmitError('');
    try {
      const payload = { itemId: itemData.itemId, accountId };
      if (motherMode === 'existing') {
        payload.motherAccountId = motherId;
      } else {
        payload.newMotherAccount = {
          name: newName.trim(),
          document: onlyDigits(newCnpj),
          ...(normalizedNewAlias ? { alias: normalizedNewAlias } : {})
        };
      }
      const created = await openfinanceApi.createPluggyConnection(payload);
      setResult(created);
      onConnected?.(created);
    } catch (err) {
      setSubmitError(err.message);
    } finally {
      setSubmitting(false);
    }
  };

  const accounts = itemData?.items || [];

  return (
    <Dialog open={open} onClose={submitting ? undefined : onClose} fullWidth maxWidth="sm">
      <DialogTitle sx={{ fontFamily: "'Plus Jakarta Sans', sans-serif", fontWeight: 700 }}>Conectar Nova Conta Bancária</DialogTitle>

      <DialogContent dividers>
        {result ? (
          <Stack spacing={2} alignItems="flex-start">
            <Alert icon={<IconCheck size={18} />} severity="success" sx={{ width: '100%' }}>
              Conta conectada com sucesso.
            </Alert>
            <Typography variant="body2">
              Conta mãe: <b>{result.motherAccount?.alias}</b>
              {result.motherAccountCreated ? ' (criada agora)' : ''}
            </Typography>
            <Typography variant="body2">
              Subconta Open Finance: <b>{result.subAccount?.alias}</b>
            </Typography>
          </Stack>
        ) : (
          <Stack spacing={3}>
            {/* Step 1: mother account */}
            <Box>
              <Typography sx={{ fontWeight: 700, mb: 1 }}>1. Conta mãe (CNPJ do cliente)</Typography>
              <RadioGroup row value={motherMode} onChange={(e) => setMotherMode(e.target.value)}>
                <FormControlLabel value="existing" control={<Radio />} label="Selecionar existente" />
                <FormControlLabel value="new" control={<Radio />} label="Criar nova" />
              </RadioGroup>

              {motherMode === 'existing' && (
                <Stack spacing={1.5} sx={{ mt: 1 }}>
                  {mothersError && (
                    <Alert
                      severity="error"
                      action={
                        <Button color="inherit" size="small" onClick={loadMothers}>
                          Tentar de novo
                        </Button>
                      }
                    >
                      {mothersError}
                    </Alert>
                  )}
                  <TextField
                    select
                    fullWidth
                    label="Conta mãe"
                    value={motherId}
                    onChange={(e) => setMotherId(e.target.value)}
                    disabled={mothersLoading || mothers.length === 0}
                    helperText={
                      mothersLoading
                        ? 'Carregando contas mãe...'
                        : !mothersError && mothers.length === 0
                          ? 'Nenhuma conta mãe cadastrada. Crie uma nova.'
                          : ' '
                    }
                    sx={fieldSx}
                  >
                    {mothers.map((m) => (
                      <MenuItem key={m.id} value={m.id}>
                        {m.name} · {m.alias}
                        {m.metadata?.document ? ` · ${formatCNPJ(m.metadata.document)}` : ''}
                      </MenuItem>
                    ))}
                  </TextField>
                </Stack>
              )}

              {motherMode === 'new' && (
                <Stack spacing={1.5} sx={{ mt: 1 }}>
                  <TextField fullWidth label="Razão social" value={newName} onChange={(e) => setNewName(e.target.value)} sx={fieldSx} />
                  <TextField
                    fullWidth
                    label="CNPJ"
                    value={newCnpj}
                    onChange={(e) => setNewCnpj(formatCNPJ(e.target.value))}
                    error={Boolean(cnpjError)}
                    helperText={cnpjError || ' '}
                    sx={fieldSx}
                  />
                  <TextField
                    fullWidth
                    label="Alias (opcional)"
                    placeholder={newName ? `@${slugify(newName)}` : '@cliente'}
                    value={newAlias}
                    onChange={(e) => setNewAlias(e.target.value)}
                    error={Boolean(newAliasError)}
                    helperText={newAliasError || 'Se ficar vazio, é gerado a partir da razão social'}
                    sx={fieldSx}
                  />
                </Stack>
              )}
            </Box>

            {/* Step 2: bank */}
            <Box>
              <Typography sx={{ fontWeight: 700, mb: 1 }}>2. Banco</Typography>
              {bankError && (
                <Alert severity="error" sx={{ mb: 1.5 }}>
                  {bankError}
                </Alert>
              )}
              {itemData && (
                <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 1 }}>
                  <IconBuildingBank size={18} />
                  <Typography variant="body2" sx={{ fontWeight: 600 }}>
                    {itemData.institution || 'Banco conectado'}
                  </Typography>
                </Stack>
              )}
              {accounts.length > 0 && (
                <RadioGroup value={accountId} onChange={(e) => setAccountId(e.target.value)}>
                  {accounts.map((acc) => (
                    <FormControlLabel
                      key={acc.id}
                      value={acc.id}
                      control={<Radio />}
                      label={`Ag ${acc.branchCode || '-'} · Conta ${acc.number || acc.id}`}
                    />
                  ))}
                </RadioGroup>
              )}
              <Button
                variant="outlined"
                onClick={handleConnectBank}
                disabled={bankLoading || submitting || !motherReady}
                startIcon={bankLoading ? <CircularProgress size={14} color="inherit" /> : <IconBuildingBank size={16} />}
                sx={{ ...pillButtonSx, mt: 1 }}
              >
                {itemData ? 'Conectar outro banco' : 'Conectar banco via Open Finance'}
              </Button>
              {!motherReady && (
                <Typography variant="caption" sx={{ display: 'block', color: '#919EAB', mt: 0.5 }}>
                  Escolha ou preencha a conta mãe antes de conectar o banco.
                </Typography>
              )}
            </Box>

            {subAliasPreview && (
              <Alert severity="info">
                A conta será criada no ledger como subconta de <b>{motherAliasPreview}</b>, com alias <b>{subAliasPreview}</b> (o servidor
                acrescenta o final da conta se esse alias já existir).
              </Alert>
            )}

            {submitError && <Alert severity="error">{submitError}</Alert>}
          </Stack>
        )}
      </DialogContent>

      <DialogActions sx={{ px: 3, py: 2 }}>
        <Button onClick={onClose} disabled={submitting} sx={pillButtonSx}>
          {result ? 'Fechar' : 'Cancelar'}
        </Button>
        {!result && (
          <Button
            variant="contained"
            onClick={handleSubmit}
            disabled={!canSubmit}
            startIcon={submitting ? <CircularProgress size={14} color="inherit" /> : null}
            sx={{ ...pillButtonSx, bgcolor: '#1D1D1D', color: '#FFFFFF', '&:hover': { bgcolor: '#000000' } }}
          >
            {submitting ? 'Conectando...' : 'Criar subconta e conectar'}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

ConnectAccountDialog.propTypes = {
  open: PropTypes.bool.isRequired,
  onClose: PropTypes.func.isRequired,
  onConnected: PropTypes.func
};
