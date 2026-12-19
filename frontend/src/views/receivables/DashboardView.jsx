import { useState, useEffect, useCallback, useMemo } from 'react';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import TextField from '@mui/material/TextField';
import MenuItem from '@mui/material/MenuItem';
import InputAdornment from '@mui/material/InputAdornment';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, KpiCard, StatusBadge, PillTabs } from '@/components/alignly';
import DataState from '@/components/DataState';
import { receivablesApi, API_BASE_URL } from '@/api/receivablesApi';
import { describeApiError } from '@/api/apiError';
import { formatCurrency, formatDate, sumBy } from '@/utils/formatters';

// @assets
import {
  IconCalendarEvent,
  IconCreditCard,
  IconTrendingUp,
  IconArrowUpRight,
  IconSearch,
  IconRefresh,
  IconBuildingBank,
  IconShieldCheck
} from '@tabler/icons-react';

const ALL_ACCOUNTS = 'ALL';
const PENDING_STATUSES = ['PENDING_SETTLEMENT', 'OVERDUE'];

const STATUS_LABELS = {
  PENDING_SETTLEMENT: { label: 'Aguardando Depósito', variant: 'pending' },
  RECONCILED: { label: 'Conciliado em Conta', variant: 'lime' },
  OVERDUE: { label: 'Depósito Atrasado', variant: 'warning' },
  CANCELLED: { label: 'Cancelada', variant: 'neutral' },
  CHARGEBACK: { label: 'Chargeback', variant: 'danger' }
};

const ACQUIRER_FILTERS = [
  { id: 'ALL', label: 'Todas' },
  { id: 'SUMUP', label: 'SumUp' },
  { id: 'ADITUM', label: 'Aditum' },
  { id: 'PAGBANK', label: 'PagBank' }
];

/***************************  RECEIVABLES DASHBOARD VIEW  ***************************/

export default function DashboardView() {
  const [activeTab, setActiveTab] = useState('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedAcquirer, setSelectedAcquirer] = useState('ALL');

  const [accounts, setAccounts] = useState([]);
  const [selectedAccount, setSelectedAccount] = useState(ALL_ACCOUNTS);
  const [installments, setInstallments] = useState([]);
  const [connections, setConnections] = useState([]);

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);
  const [connectionsError, setConnectionsError] = useState(null);

  const tabs = [
    { label: 'Todas as Operações', value: 'all' },
    { label: 'Aguardando Depósito', value: 'pending' },
    { label: 'Conciliadas em Conta', value: 'reconciled' }
  ];

  const loadData = useCallback(async () => {
    setLoading(true);
    setError(null);
    setConnectionsError(null);
    try {
      const accs = await receivablesApi.getAccounts();
      setAccounts(accs);

      const scoped = selectedAccount === ALL_ACCOUNTS ? accs : accs.filter((a) => a.id === selectedAccount);
      const [instRes, connRes] = await Promise.allSettled([
        receivablesApi.getAllInstallments(scoped, { limit: 1000 }),
        receivablesApi.getAllConnections(scoped)
      ]);

      if (instRes.status === 'fulfilled') {
        setInstallments(instRes.value);
      } else {
        setInstallments([]);
        setError(describeApiError(instRes.reason, API_BASE_URL));
      }

      if (connRes.status === 'fulfilled') {
        setConnections(connRes.value);
      } else {
        setConnections([]);
        setConnectionsError(describeApiError(connRes.reason, API_BASE_URL));
      }
    } catch (err) {
      setAccounts([]);
      setInstallments([]);
      setConnections([]);
      const message = describeApiError(err, API_BASE_URL);
      setError(message);
      setConnectionsError(message);
    } finally {
      setLoading(false);
    }
  }, [selectedAccount]);

  useEffect(() => {
    loadData();
  }, [loadData]);

  const pending = useMemo(() => installments.filter((i) => PENDING_STATUSES.includes(i.status)), [installments]);
  const reconciled = useMemo(() => installments.filter((i) => i.status === 'RECONCILED'), [installments]);

  const filteredInstallments = installments.filter((item) => {
    const matchesTab =
      activeTab === 'all' ||
      (activeTab === 'pending' && PENDING_STATUSES.includes(item.status)) ||
      (activeTab === 'reconciled' && item.status === 'RECONCILED');

    const matchesAcquirer = selectedAcquirer === 'ALL' || item.acquirer === selectedAcquirer;

    const q = searchQuery.toLowerCase();
    const matchesSearch = !q || (item.nsu || '').toLowerCase().includes(q) || (item.acquirer || '').toLowerCase().includes(q);

    return matchesTab && matchesAcquirer && matchesSearch;
  });

  const activeAcquirers = [...new Set(connections.map((c) => c.acquirerType).filter(Boolean))];
  const kpiValue = (value) => (loading || error ? '—' : value);

  return (
    <Box sx={{ pb: 6 }}>
      {/* Header Bar */}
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
            Agenda de Recebíveis de Cartão
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Previsão consolidada de depósitos e taxas das credenciadoras
          </Typography>
        </Box>

        <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" gap={1}>
          <TextField
            select
            size="small"
            label="Carteira"
            value={selectedAccount}
            onChange={(e) => setSelectedAccount(e.target.value)}
            sx={{ minWidth: 200, '& .MuiOutlinedInput-root': { borderRadius: '9999px', bgcolor: '#FFFFFF' } }}
          >
            <MenuItem value={ALL_ACCOUNTS}>Todas as carteiras</MenuItem>
            {accounts.map((acc) => (
              <MenuItem key={acc.id} value={acc.id}>
                {acc.name}
              </MenuItem>
            ))}
          </TextField>
          <Button
            variant="outlined"
            onClick={loadData}
            disabled={loading}
            startIcon={loading ? <CircularProgress size={16} /> : <IconRefresh size={16} />}
            sx={{
              borderRadius: '9999px',
              color: '#1D1D1D',
              borderColor: '#E8E8E8',
              bgcolor: '#FFFFFF',
              '&:hover': { bgcolor: '#F3F3F3', borderColor: '#D0D0D0' }
            }}
          >
            Atualizar Agenda
          </Button>
          <PillTabs tabs={tabs} activeTab={activeTab} onChange={setActiveTab} />
        </Stack>
      </Stack>

      {/* KPI Bento Grid */}
      <Grid container spacing={3} sx={{ mb: 3 }}>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Total Bruto a Receber"
            value={kpiValue(formatCurrency(sumBy(pending, 'grossAmount')))}
            subtitle={`${kpiValue(pending.length)} parcela(s) aguardando depósito`}
            variant="white"
            icon={<IconTrendingUp size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Líquido Previsto a Depositar"
            value={kpiValue(formatCurrency(sumBy(pending, 'netAmount')))}
            subtitle={`Taxas MDR descontadas: ${kpiValue(formatCurrency(sumBy(pending, 'mdrFee')))}`}
            variant="white"
            icon={<IconCreditCard size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Vendas já Conciliadas em Caixa"
            value={kpiValue(formatCurrency(sumBy(reconciled, 'netAmount')))}
            subtitle={`${kpiValue(reconciled.length)} parcela(s) com depósito confirmado`}
            variant="lime"
            icon={<IconBuildingBank size={20} />}
          />
        </Grid>
      </Grid>

      {/* Featured Bento Highlight (Clearing & Double Entry Status) */}
      <Grid container spacing={3} sx={{ mb: 4 }}>
        <Grid size={{ xs: 12, lg: 7 }}>
          <BentoCard variant="dark" sx={{ height: '100%', p: 3.5 }}>
            <Stack direction="row" justifyContent="space-between" alignItems="flex-start" sx={{ mb: 2.5 }}>
              <Box>
                <StatusBadge variant="lime" sx={{ mb: 1.5 }}>
                  Conciliação Financeira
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
                  Liquidação Automática e Rastreabilidade
                </Typography>
                <Typography sx={{ color: '#919EAB', fontSize: '13px', lineHeight: 1.6, maxWidth: 540 }}>
                  Cada parcela capturada pelas credenciadoras é identificada pelo número do comprovante (NSU). Ao cruzar com os depósitos
                  bancários, o valor é liquidado no seu saldo disponível de forma transparente.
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
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase', letterSpacing: '0.05em' }}>
                  Credenciadoras
                </Typography>
                <Typography sx={{ color: '#FFFFFF', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {connectionsError ? '—' : activeAcquirers.length ? activeAcquirers.join(', ') : 'Nenhuma conectada'}
                </Typography>
              </Box>
              <Box>
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase', letterSpacing: '0.05em' }}>
                  Parcelas na Agenda
                </Typography>
                <Typography sx={{ color: '#FFFFFF', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {kpiValue(installments.length)}
                </Typography>
              </Box>
              <Box>
                <Typography sx={{ color: '#919EAB', fontSize: '11px', textTransform: 'uppercase', letterSpacing: '0.05em' }}>
                  Conferência de Saldo
                </Typography>
                <Typography sx={{ color: '#F0FD63', fontWeight: 600, fontSize: '14px', mt: 0.5 }}>
                  {kpiValue(`${reconciled.length} de ${installments.length} conciliadas`)}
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
                  Credenciadoras Conectadas
                </Typography>
                {!loading && !connectionsError && <StatusBadge variant="lime">{connections.length} Contrato(s)</StatusBadge>}
              </Stack>

              <DataState
                compact
                loading={loading}
                error={connectionsError}
                empty={connections.length === 0}
                onRetry={loadData}
                emptyTitle="Nenhuma credenciadora conectada"
              >
                <Stack spacing={2}>
                  {connections.map((conn) => (
                    <Box
                      key={conn.id}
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
                          {(conn.acquirerType || '?')[0]}
                        </Box>
                        <Box>
                          <Typography sx={{ fontSize: '13px', fontWeight: 600, color: '#1D1D1D' }}>{conn.displayName}</Typography>
                          <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>
                            {conn.acquirerType} • Última sincronização: {conn.lastSyncAt ? formatDate(conn.lastSyncAt) : 'nunca'}
                          </Typography>
                        </Box>
                      </Stack>
                      <StatusBadge variant={conn.lastSyncStatus === 'ERROR' ? 'danger' : conn.status === 'ACTIVE' ? 'lime' : 'neutral'}>
                        {conn.lastSyncStatus === 'ERROR' ? 'Erro na Sincronização' : conn.status === 'ACTIVE' ? 'Ativa' : conn.status}
                      </StatusBadge>
                    </Box>
                  ))}
                </Stack>
              </DataState>
            </Box>

            <Button
              variant="text"
              href="/receivables/connections"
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
              Gerenciar Contratos de Credenciadoras
            </Button>
          </BentoCard>
        </Grid>
      </Grid>

      {/* Main Operations & Settlements Table Bento Card */}
      <BentoCard variant="white" sx={{ p: 3 }}>
        <Stack
          direction={{ xs: 'column', sm: 'row' }}
          justifyContent="space-between"
          alignItems={{ xs: 'flex-start', sm: 'center' }}
          spacing={2}
          sx={{ mb: 3 }}
        >
          <Box>
            <Typography
              variant="h6"
              sx={{
                fontFamily: "'Plus Jakarta Sans', sans-serif",
                fontWeight: 700,
                color: '#1D1D1D',
                letterSpacing: '-0.02em'
              }}
            >
              Previsão de Depósitos e Rastreio de Transações
            </Typography>
            <Typography variant="caption" sx={{ color: '#919EAB' }}>
              Identificação por NSU e cronograma diário de liquidação
            </Typography>
          </Box>

          <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" gap={1}>
            {/* Acquirer Filter Pills */}
            {ACQUIRER_FILTERS.map((acq) => (
              <Button
                key={acq.id}
                onClick={() => setSelectedAcquirer(acq.id)}
                sx={{
                  px: 2,
                  py: 0.5,
                  borderRadius: '9999px',
                  fontSize: '11px',
                  fontWeight: selectedAcquirer === acq.id ? 600 : 500,
                  bgcolor: selectedAcquirer === acq.id ? '#1D1D1D' : '#F3F3F3',
                  color: selectedAcquirer === acq.id ? '#FFFFFF' : '#1D1D1D',
                  '&:hover': {
                    bgcolor: selectedAcquirer === acq.id ? '#1D1D1D' : '#E8E8E8'
                  }
                }}
              >
                {acq.label}
              </Button>
            ))}

            <TextField
              size="small"
              placeholder="Buscar NSU ou credenciadora..."
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              InputProps={{
                startAdornment: (
                  <InputAdornment position="start">
                    <IconSearch size={16} color="#919EAB" />
                  </InputAdornment>
                ),
                sx: { borderRadius: '9999px', bgcolor: '#F3F3F3', fontSize: '12px', width: { xs: 200, sm: 260 } }
              }}
            />
          </Stack>
        </Stack>

        {/* Operations List */}
        <DataState
          loading={loading}
          error={error}
          empty={filteredInstallments.length === 0}
          onRetry={loadData}
          emptyTitle={installments.length === 0 ? 'Nenhuma parcela na agenda' : 'Nenhuma parcela encontrada'}
          emptyDescription={
            installments.length === 0
              ? 'As parcelas aparecem aqui depois que as vendas forem importadas das credenciadoras conectadas.'
              : 'Ajuste os filtros ou a busca para ver outras parcelas.'
          }
        >
          <Stack spacing={1.5}>
            {filteredInstallments.map((inst) => {
              const acquirer = inst.acquirer || '';
              const status = STATUS_LABELS[inst.status] || { label: inst.status || 'Sem status', variant: 'neutral' };

              return (
                <Box
                  key={inst.id}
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
                  {/* Col 1: Acquirer + NSU */}
                  <Stack direction="row" spacing={2} alignItems="center">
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
                        fontSize: '12px',
                        flexShrink: 0
                      }}
                    >
                      {acquirer.slice(0, 3)}
                    </Box>
                    <Box>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <Typography sx={{ fontWeight: 700, fontSize: '13px', color: '#1D1D1D' }}>NSU #{inst.nsu}</Typography>
                        <StatusBadge variant={acquirer === 'SUMUP' ? 'lime' : 'neutral'}>{acquirer}</StatusBadge>
                      </Stack>
                      <Typography sx={{ fontSize: '11px', color: '#919EAB', mt: 0.25 }}>
                        Parcela {inst.installmentNumber}
                        {inst.accountName ? ` • ${inst.accountName}` : ''}
                      </Typography>
                    </Box>
                  </Stack>

                  {/* Col 2: Date + Schedule */}
                  <Box>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <IconCalendarEvent size={15} color="#919EAB" />
                      <Typography sx={{ fontSize: '12px', color: '#1D1D1D', fontWeight: 600 }}>
                        Previsão: {formatDate(inst.expectedSettlementDate)}
                      </Typography>
                    </Stack>
                    {inst.actualSettlementDate && (
                      <Typography sx={{ fontSize: '11px', color: '#919EAB', mt: 0.25 }}>
                        Depositado em {formatDate(inst.actualSettlementDate)}
                      </Typography>
                    )}
                  </Box>

                  {/* Col 3: Gross / Fee / Net */}
                  <Box sx={{ textAlign: { xs: 'left', md: 'right' } }}>
                    <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#1D1D1D' }}>
                      {formatCurrency(inst.netAmount)} (Líquido)
                    </Typography>
                    <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>
                      Bruto: {formatCurrency(inst.grossAmount)} | Taxa MDR: {formatCurrency(inst.mdrFee)}
                    </Typography>
                  </Box>

                  {/* Col 4: Status Badge */}
                  <Box sx={{ alignSelf: { xs: 'flex-start', md: 'center' } }}>
                    <StatusBadge variant={status.variant}>{status.label}</StatusBadge>
                  </Box>
                </Box>
              );
            })}
          </Stack>
        </DataState>
      </BentoCard>
    </Box>
  );
}
