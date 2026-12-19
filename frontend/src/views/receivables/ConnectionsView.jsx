import { useState, useEffect, useCallback } from 'react';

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
import MenuItem from '@mui/material/MenuItem';
import Alert from '@mui/material/Alert';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, StatusBadge } from '@/components/alignly';
import DataState from '@/components/DataState';
import { receivablesApi, API_BASE_URL } from '@/api/receivablesApi';
import { describeApiError } from '@/api/apiError';
import { formatDateTime } from '@/utils/formatters';

// @assets
import { IconPlus, IconRefresh, IconClock, IconCheck, IconWallet, IconAlertTriangle } from '@tabler/icons-react';

// Credenciadoras suportadas pelo backend (internal/domain/acquirer.go)
const ACQUIRERS = [
  { value: 'SUMUP', label: 'SumUp Pagamentos' },
  { value: 'ADITUM', label: 'Aditum Gateway / TEF' },
  { value: 'PAGBANK', label: 'PagBank (PagSeguro)' }
];

/***************************  ACQUIRER CONNECTIONS VIEW  ***************************/

export default function ConnectionsView() {
  const [accounts, setAccounts] = useState([]);
  const [connections, setConnections] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);

  const [syncingId, setSyncingId] = useState(null);
  // Resultado da última sincronização por conexão: { ok: boolean, message: string }
  const [syncResult, setSyncResult] = useState({});

  const [openModal, setOpenModal] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState(null);

  // Form state
  const [accountId, setAccountId] = useState('');
  const [acquirerType, setAcquirerType] = useState('SUMUP');
  const [displayName, setDisplayName] = useState('');
  const [merchantCode, setMerchantCode] = useState('');
  const [apiKey, setApiKey] = useState('');

  const loadConnections = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const accs = await receivablesApi.getAccounts();
      setAccounts(accs);
      setConnections(await receivablesApi.getAllConnections(accs));
    } catch (err) {
      setConnections([]);
      setError(describeApiError(err, API_BASE_URL));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadConnections();
  }, [loadConnections]);

  const handleSync = async (connId) => {
    setSyncingId(connId);
    try {
      const res = await receivablesApi.triggerSync(connId);
      const count = res?.sales_ingested;
      setSyncResult((prev) => ({
        ...prev,
        [connId]: { ok: true, message: typeof count === 'number' ? `${count} venda(s) importada(s)` : 'Sincronização concluída' }
      }));
      loadConnections();
    } catch (err) {
      setSyncResult((prev) => ({ ...prev, [connId]: { ok: false, message: describeApiError(err, API_BASE_URL) } }));
    } finally {
      setSyncingId(null);
    }
  };

  const openCreateModal = () => {
    setAccountId((current) => current || accounts[0]?.id || '');
    setCreateError(null);
    setOpenModal(true);
  };

  const closeModal = () => {
    if (creating) return;
    setOpenModal(false);
    setCreateError(null);
  };

  const handleCreate = async () => {
    if (!accountId || !displayName || !merchantCode) return;
    setCreating(true);
    setCreateError(null);
    try {
      await receivablesApi.createConnection(accountId, {
        acquirer: acquirerType,
        displayName,
        credentials: {
          merchant_code: merchantCode,
          api_key: apiKey
        },
        autoSyncEnabled: true,
        syncIntervalMinutes: 60
      });
      setOpenModal(false);
      setDisplayName('');
      setMerchantCode('');
      setApiKey('');
      loadConnections();
    } catch (err) {
      // A conexão NÃO foi criada: mantém o formulário aberto e mostra o erro real
      setCreateError(describeApiError(err, API_BASE_URL));
    } finally {
      setCreating(false);
    }
  };

  const noAccounts = !loading && !error && accounts.length === 0;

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
            Operadoras e Credenciadoras Conectadas
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Contratos de adquirência e credenciamentos integrados para captura automática de vendas
          </Typography>
        </Box>

        <Button
          variant="contained"
          onClick={openCreateModal}
          disabled={loading || !!error || accounts.length === 0}
          startIcon={<IconPlus size={16} />}
          sx={{
            borderRadius: '9999px',
            bgcolor: '#1D1D1D',
            color: '#FFFFFF',
            px: 3,
            '&:hover': { bgcolor: '#000000' }
          }}
        >
          Conectar Nova Credenciadora
        </Button>
      </Stack>

      <DataState
        loading={loading}
        error={error}
        empty={connections.length === 0}
        onRetry={loadConnections}
        emptyTitle={noAccounts ? 'Nenhuma carteira cadastrada' : 'Nenhuma credenciadora conectada'}
        emptyDescription={
          noAccounts
            ? 'Cadastre uma carteira de recebíveis antes de conectar uma credenciadora.'
            : 'Conecte uma credenciadora para importar as vendas no cartão automaticamente.'
        }
        emptyAction={
          noAccounts ? (
            <Button href="/receivables/accounts" variant="text" sx={{ color: '#1D1D1D', fontWeight: 600, fontSize: '12px' }}>
              Ir para Carteiras
            </Button>
          ) : null
        }
      >
        {/* Connection Cards Grid */}
        <Grid container spacing={3}>
          {connections.map((conn) => {
            const isSyncing = syncingId === conn.id;
            const result = syncResult[conn.id];
            const acquirer = conn.acquirerType || '';

            return (
              <Grid size={{ xs: 12, sm: 6, lg: 4 }} key={conn.id}>
                <BentoCard
                  variant="white"
                  sx={{
                    height: '100%',
                    display: 'flex',
                    flexDirection: 'column',
                    justifyContent: 'space-between',
                    p: 3.5
                  }}
                >
                  <Box>
                    <Stack direction="row" justifyContent="space-between" alignItems="flex-start" sx={{ mb: 2 }}>
                      <Box
                        sx={{
                          width: 44,
                          height: 44,
                          borderRadius: '12px',
                          bgcolor: acquirer === 'SUMUP' ? '#F0FD63' : acquirer === 'ADITUM' ? '#1D1D1D' : '#919EAB',
                          color: acquirer === 'SUMUP' ? '#1D1D1D' : '#FFFFFF',
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'center',
                          fontWeight: 700,
                          fontSize: '13px'
                        }}
                      >
                        {acquirer.slice(0, 3)}
                      </Box>
                      <StatusBadge variant={conn.status === 'ACTIVE' ? 'lime' : 'neutral'}>
                        {conn.status === 'ACTIVE' ? 'Contrato Ativo' : conn.status || 'Sem status'}
                      </StatusBadge>
                    </Stack>

                    <Typography
                      sx={{
                        fontFamily: "'Plus Jakarta Sans', sans-serif",
                        fontSize: '16px',
                        fontWeight: 700,
                        color: '#1D1D1D',
                        letterSpacing: '-0.02em',
                        mb: 0.5
                      }}
                    >
                      {conn.displayName}
                    </Typography>
                    <Typography sx={{ color: '#919EAB', fontSize: '12px', mb: 2 }}>Credenciadora: {acquirer}</Typography>

                    <Stack spacing={1.5} sx={{ p: 2, borderRadius: '14px', bgcolor: '#F3F3F3', mb: 2.5 }}>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <IconWallet size={15} color="#919EAB" />
                        <Typography sx={{ fontSize: '12px', color: '#666666' }}>
                          Carteira: <strong>{conn.accountName || '—'}</strong>
                        </Typography>
                      </Stack>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <IconClock size={15} color="#919EAB" />
                        <Typography sx={{ fontSize: '12px', color: '#666666' }}>
                          Sincronização: {conn.autoSyncEnabled ? `a cada ${conn.syncIntervalMinutes || '—'} min (Automática)` : 'Manual'}
                        </Typography>
                      </Stack>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <IconRefresh size={15} color="#919EAB" />
                        <Typography sx={{ fontSize: '12px', color: '#666666' }}>
                          Última sincronização: <strong>{conn.lastSyncAt ? formatDateTime(conn.lastSyncAt) : 'nunca'}</strong>
                          {conn.lastSyncStatus ? ` (${conn.lastSyncStatus})` : ''}
                        </Typography>
                      </Stack>
                      {conn.lastSyncError && (
                        <Stack direction="row" spacing={1} alignItems="flex-start">
                          <IconAlertTriangle size={15} color="#b91c1c" style={{ flexShrink: 0, marginTop: 2 }} />
                          <Typography sx={{ fontSize: '12px', color: '#b91c1c', wordBreak: 'break-word' }}>{conn.lastSyncError}</Typography>
                        </Stack>
                      )}
                    </Stack>

                    {result && (
                      <Alert severity={result.ok ? 'success' : 'error'} sx={{ mb: 2, fontSize: '12px' }}>
                        {result.message}
                      </Alert>
                    )}
                  </Box>

                  <Button
                    variant="outlined"
                    onClick={() => handleSync(conn.id)}
                    disabled={isSyncing}
                    fullWidth
                    startIcon={
                      isSyncing ? (
                        <CircularProgress size={14} color="inherit" />
                      ) : result?.ok ? (
                        <IconCheck size={14} color="#15803d" />
                      ) : (
                        <IconRefresh size={14} />
                      )
                    }
                    sx={{
                      borderRadius: '9999px',
                      borderColor: '#E8E8E8',
                      color: '#1D1D1D',
                      bgcolor: '#FFFFFF',
                      fontSize: '12px',
                      py: 0.75,
                      '&:hover': { bgcolor: '#F3F3F3' }
                    }}
                  >
                    {isSyncing ? 'Sincronizando transações...' : 'Sincronizar Vendas'}
                  </Button>
                </BentoCard>
              </Grid>
            );
          })}
        </Grid>
      </DataState>

      {/* Modal - Conectar Credenciadora */}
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
          Conectar Credenciadora / Adquirente
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2.5} sx={{ mt: 1 }}>
            {createError && <Alert severity="error">{createError}</Alert>}

            <TextField
              select
              label="Carteira de Recebíveis"
              value={accountId}
              onChange={(e) => setAccountId(e.target.value)}
              required
              fullWidth
              size="small"
            >
              {accounts.map((acc) => (
                <MenuItem key={acc.id} value={acc.id}>
                  {acc.name}
                </MenuItem>
              ))}
            </TextField>

            <TextField
              select
              label="Operadora / Adquirente"
              value={acquirerType}
              onChange={(e) => setAcquirerType(e.target.value)}
              fullWidth
              size="small"
            >
              {ACQUIRERS.map((a) => (
                <MenuItem key={a.value} value={a.value}>
                  {a.label}
                </MenuItem>
              ))}
            </TextField>

            <TextField
              label="Identificação do Credenciamento"
              placeholder="Ex: Afiliação Matriz Centro"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              required
              fullWidth
              size="small"
            />

            <TextField
              label="Código do Estabelecimento (Merchant ID)"
              placeholder="Código fornecido pela credenciadora"
              value={merchantCode}
              onChange={(e) => setMerchantCode(e.target.value)}
              required
              fullWidth
              size="small"
            />

            <TextField
              label="Token de Acesso / API Key da Credenciadora"
              placeholder="Chave secreta ou credencial de API"
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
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
            disabled={creating || !accountId || !displayName || !merchantCode}
            startIcon={creating ? <CircularProgress size={14} color="inherit" /> : null}
            sx={{
              borderRadius: '9999px',
              bgcolor: '#1D1D1D',
              color: '#FFFFFF',
              px: 3,
              '&:hover': { bgcolor: '#000000' }
            }}
          >
            {creating ? 'Salvando...' : 'Salvar Credenciamento'}
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
}
