import { useState, useEffect, useCallback } from 'react';
import PropTypes from 'prop-types';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogTitle from '@mui/material/DialogTitle';
import DialogContent from '@mui/material/DialogContent';
import DialogActions from '@mui/material/DialogActions';
import TextField from '@mui/material/TextField';
import Alert from '@mui/material/Alert';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, StatusBadge } from '@/components/alignly';
import DataState from '@/components/DataState';
import { receivablesApi, API_BASE_URL } from '@/api/receivablesApi';
import { describeApiError } from '@/api/apiError';
import { formatDate } from '@/utils/formatters';

// @assets
import { IconPlus, IconBuildingBank, IconWallet, IconArrowsExchange, IconCalendar } from '@tabler/icons-react';

/***************************  RECEIVABLES ACCOUNTS & CLEARING VIEW  ***************************/

export default function AccountsView() {
  const [accounts, setAccounts] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [openModal, setOpenModal] = useState(false);

  // Form state
  const [accountAlias, setAccountAlias] = useState('');
  const [checkingAlias, setCheckingAlias] = useState('');
  const [accountName, setAccountName] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState(null);

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setAccounts(await receivablesApi.getAccounts());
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

  const closeModal = () => {
    if (creating) return;
    setOpenModal(false);
    setCreateError(null);
  };

  const handleCreate = async () => {
    if (!accountName || !accountAlias) return;
    setCreating(true);
    setCreateError(null);
    try {
      await receivablesApi.createAccount({
        name: accountName,
        alias: accountAlias,
        defaultCheckingAccountAlias: checkingAlias || undefined
      });
      setOpenModal(false);
      setAccountAlias('');
      setCheckingAlias('');
      setAccountName('');
      loadAccounts();
    } catch (err) {
      // A carteira NÃO foi criada: mantém o formulário aberto e mostra o erro real
      setCreateError(describeApiError(err, API_BASE_URL));
    } finally {
      setCreating(false);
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
            Carteiras de Recebimento de Vendas
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Controle de saldo a receber de cartões e contas correntes bancárias associadas
          </Typography>
        </Box>

        <Button
          variant="contained"
          onClick={() => setOpenModal(true)}
          startIcon={<IconPlus size={16} />}
          sx={{
            borderRadius: '9999px',
            bgcolor: '#1D1D1D',
            color: '#FFFFFF',
            px: 3,
            '&:hover': { bgcolor: '#000000' }
          }}
        >
          Cadastrar Nova Carteira
        </Button>
      </Stack>

      <DataState
        loading={loading}
        error={error}
        empty={accounts.length === 0}
        onRetry={loadAccounts}
        emptyTitle="Nenhuma carteira cadastrada"
        emptyDescription="Cadastre uma carteira de recebíveis para começar a acompanhar as vendas no cartão."
      >
        {/* Grid of Accounts (3 cards per row on desktop/laptop) */}
        <Grid container spacing={3}>
          {accounts.map((acc) => (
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
                          fontWeight: 700,
                          fontSize: '13px'
                        }}
                      >
                        <IconWallet size={22} />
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
                          {acc.name}
                        </Typography>
                        <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>{acc.accountAlias}</Typography>
                      </Box>
                    </Stack>
                    <StatusBadge variant={acc.status === 'ACTIVE' ? 'lime' : 'neutral'}>
                      {acc.status === 'ACTIVE' ? 'Ativa' : acc.status || 'Sem status'}
                    </StatusBadge>
                  </Stack>

                  {/* Account Details Box */}
                  <Box sx={{ p: 2, borderRadius: '14px', bgcolor: '#F3F3F3' }}>
                    <Stack spacing={1.2}>
                      <DetailRow
                        icon={<IconBuildingBank size={15} color="#666666" />}
                        label="Conta de Depósito:"
                        value={acc.checkingAccountAlias}
                      />
                      <DetailRow
                        icon={<IconArrowsExchange size={15} color="#666666" />}
                        label="Conta de Origem Externa:"
                        value="@external/BRL"
                      />
                      <DetailRow icon={<IconCalendar size={15} color="#666666" />} label="Criada em:" value={formatDate(acc.createdAt)} />
                    </Stack>
                  </Box>
                </Box>
              </BentoCard>
            </Grid>
          ))}
        </Grid>
      </DataState>

      {/* Create Account Modal */}
      <Dialog
        open={openModal}
        onClose={closeModal}
        maxWidth="xs"
        fullWidth
        slotProps={{
          paper: {
            sx: {
              borderRadius: '24px',
              p: 1,
              bgcolor: '#FFFFFF',
              boxShadow: '0 20px 40px rgba(0,0,0,0.1)'
            }
          }
        }}
      >
        <DialogTitle sx={{ fontFamily: "'Plus Jakarta Sans', sans-serif", fontWeight: 700, fontSize: '18px' }}>
          Cadastrar Nova Carteira de Recebíveis
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2.5} sx={{ mt: 1 }}>
            {createError && <Alert severity="error">{createError}</Alert>}

            <TextField
              label="Nome Amigável da Carteira"
              placeholder="Ex: Vendas Filial Centro"
              value={accountName}
              onChange={(e) => setAccountName(e.target.value)}
              required
              fullWidth
              size="small"
            />

            <TextField
              label="Código Interno da Carteira"
              placeholder="Ex: filial_centro"
              helperText="Apenas letras, números, _ e - (máx. 82). A carteira será criada como @<código>_receivables."
              value={accountAlias}
              onChange={(e) =>
                setAccountAlias(
                  e.target.value
                    .replace(/[\s/]+/g, '_')
                    .replace(/[^a-zA-Z0-9:_-]/g, '')
                    .slice(0, 82)
                )
              }
              required
              fullWidth
              size="small"
            />

            <TextField
              label="Conta Corrente de Depósito"
              placeholder="Ex: @filial_centro/checking"
              value={checkingAlias}
              onChange={(e) => setCheckingAlias(e.target.value)}
              fullWidth
              size="small"
            />
          </Stack>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 3 }}>
          <Button onClick={closeModal} disabled={creating} sx={{ borderRadius: '9999px', color: '#666666' }}>
            Cancelar
          </Button>
          <Button
            variant="contained"
            onClick={handleCreate}
            disabled={creating || !accountName || !accountAlias}
            startIcon={creating ? <CircularProgress size={14} color="inherit" /> : null}
            sx={{
              borderRadius: '9999px',
              bgcolor: '#1D1D1D',
              color: '#FFFFFF',
              px: 3,
              '&:hover': { bgcolor: '#000000' }
            }}
          >
            {creating ? 'Criando...' : 'Criar Carteira'}
          </Button>
        </DialogActions>
      </Dialog>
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
