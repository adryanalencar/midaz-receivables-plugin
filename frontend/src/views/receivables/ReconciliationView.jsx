import { useState, useEffect, useCallback, useMemo } from 'react';

// @mui
import Box from '@mui/material/Box';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import Button from '@mui/material/Button';
import CircularProgress from '@mui/material/CircularProgress';

// @project
import { BentoCard, KpiCard } from '@/components/alignly';
import DataState from '@/components/DataState';
import { receivablesApi, API_BASE_URL } from '@/api/receivablesApi';
import { describeApiError } from '@/api/apiError';
import { formatCurrency, formatDate } from '@/utils/formatters';

// @assets
import { IconCheck, IconAlertTriangle, IconBuildingBank, IconArrowRight, IconCreditCard, IconCash, IconRefresh } from '@tabler/icons-react';

const RECENT_LIMIT = 20;

/***************************  RECONCILIATION AUDIT VIEW  ***************************/

// Não há endpoint de auditoria na API: os números vêm das parcelas reais de todas as carteiras.
export default function ReconciliationView() {
  const [installments, setInstallments] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setInstallments(await receivablesApi.getAllInstallments(undefined, { limit: 1000 }));
    } catch (err) {
      setInstallments([]);
      setError(describeApiError(err, API_BASE_URL));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadData();
  }, [loadData]);

  const reconciled = useMemo(
    () =>
      installments
        .filter((i) => i.status === 'RECONCILED')
        .sort((a, b) => new Date(b.actualSettlementDate || b.updatedAt) - new Date(a.actualSettlementDate || a.updatedAt)),
    [installments]
  );
  const pendingCount = installments.filter((i) => i.status === 'PENDING_SETTLEMENT').length;
  const overdueCount = installments.filter((i) => i.status === 'OVERDUE').length;
  const kpiValue = (value) => (loading || error ? '—' : String(value));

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
            Conciliação de Vendas e Depósitos Bancários
          </Typography>
          <Typography variant="body2" sx={{ color: '#919EAB' }}>
            Auditoria entre as vendas nas maquininhas e os créditos na sua conta corrente
          </Typography>
        </Box>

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
          Atualizar
        </Button>
      </Stack>

      {/* KPI Bento Grid */}
      <Grid container spacing={3} sx={{ mb: 4 }}>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Parcelas Conciliadas"
            value={kpiValue(reconciled.length)}
            subtitle="Depósito bancário confirmado e baixado no Midaz"
            variant="lime"
            icon={<IconCheck size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Aguardando Depósito Bancário"
            value={kpiValue(pendingCount)}
            subtitle="Parcelas dentro do prazo previsto"
            variant="white"
            icon={<IconBuildingBank size={20} />}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <KpiCard
            title="Depósitos em Atraso"
            value={kpiValue(overdueCount)}
            subtitle="Parcelas vencidas sem depósito identificado"
            badgeText={!loading && !error && overdueCount > 0 ? 'Requer atenção' : undefined}
            badgeVariant="warning"
            variant="white"
            icon={<IconAlertTriangle size={20} />}
          />
        </Grid>
      </Grid>

      {/* Reconciliation Flow Visual Card */}
      <BentoCard variant="white" sx={{ p: 4, mb: 4 }}>
        <Typography
          variant="h6"
          sx={{
            fontFamily: "'Plus Jakarta Sans', sans-serif",
            fontWeight: 700,
            color: '#1D1D1D',
            letterSpacing: '-0.02em',
            mb: 1
          }}
        >
          Como Funciona a Conciliação Automática
        </Typography>
        <Typography variant="body2" sx={{ color: '#919EAB', mb: 3.5 }}>
          Fluxo ponta a ponta que protege o saldo da sua empresa contra duplicidades
        </Typography>

        <Grid container spacing={2} alignItems="center">
          {/* Step 1 */}
          <Grid size={{ xs: 12, md: 3.6 }}>
            <Box sx={{ p: 2.5, borderRadius: '16px', bgcolor: '#F3F3F3', border: '1px solid #E8E8E8' }}>
              <Stack direction="row" spacing={1.5} alignItems="center" sx={{ mb: 1 }}>
                <Box sx={{ p: 1, borderRadius: '10px', bgcolor: '#1D1D1D', color: '#F0FD63', display: 'flex' }}>
                  <IconCreditCard size={18} />
                </Box>
                <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#1D1D1D' }}>1. Venda na Maquininha</Typography>
              </Stack>
              <Typography sx={{ fontSize: '12px', color: '#666666', lineHeight: 1.5 }}>
                A venda é registrada com bandeira, parcelas e taxa MDR. O valor entra na sua agenda como a receber.
              </Typography>
            </Box>
          </Grid>

          <Grid size={{ xs: 12, md: 0.6 }} sx={{ display: { xs: 'none', md: 'flex' }, justifyContent: 'center' }}>
            <IconArrowRight size={20} color="#919EAB" />
          </Grid>

          {/* Step 2 */}
          <Grid size={{ xs: 12, md: 3.6 }}>
            <Box sx={{ p: 2.5, borderRadius: '16px', bgcolor: '#F3F3F3', border: '1px solid #E8E8E8' }}>
              <Stack direction="row" spacing={1.5} alignItems="center" sx={{ mb: 1 }}>
                <Box sx={{ p: 1, borderRadius: '10px', bgcolor: '#1D1D1D', color: '#FFFFFF', display: 'flex' }}>
                  <IconBuildingBank size={18} />
                </Box>
                <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#1D1D1D' }}>2. Depósito Bancário</Typography>
              </Stack>
              <Typography sx={{ fontSize: '12px', color: '#666666', lineHeight: 1.5 }}>
                Na data prevista, a adquirente deposita o valor líquido no banco. O Midaz identifica o crédito pelo Open Finance.
              </Typography>
            </Box>
          </Grid>

          <Grid size={{ xs: 12, md: 0.6 }} sx={{ display: { xs: 'none', md: 'flex' }, justifyContent: 'center' }}>
            <IconArrowRight size={20} color="#919EAB" />
          </Grid>

          {/* Step 3 */}
          <Grid size={{ xs: 12, md: 3.6 }}>
            <Box sx={{ p: 2.5, borderRadius: '16px', bgcolor: '#F0FD63', border: '1px solid #D8E645' }}>
              <Stack direction="row" spacing={1.5} alignItems="center" sx={{ mb: 1 }}>
                <Box sx={{ p: 1, borderRadius: '10px', bgcolor: '#1D1D1D', color: '#F0FD63', display: 'flex' }}>
                  <IconCash size={18} />
                </Box>
                <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#1D1D1D' }}>3. Saldo Liberado</Typography>
              </Stack>
              <Typography sx={{ fontSize: '12px', color: '#1D1D1D', lineHeight: 1.5 }}>
                O valor a receber é baixado com sucesso e o saldo disponível é atualizado com segurança total.
              </Typography>
            </Box>
          </Grid>
        </Grid>
      </BentoCard>

      {/* Detailed Audit Table */}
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
            Conciliações Recentes
          </Typography>
          <Typography variant="caption" sx={{ color: '#919EAB' }}>
            Últimas {RECENT_LIMIT} parcelas com depósito bancário confirmado
          </Typography>
        </Box>

        <DataState
          loading={loading}
          error={error}
          empty={reconciled.length === 0}
          onRetry={loadData}
          emptyTitle="Nenhuma parcela conciliada ainda"
          emptyDescription="As parcelas aparecem aqui quando o depósito da credenciadora for identificado no extrato bancário."
        >
          <Stack spacing={1.5}>
            {reconciled.slice(0, RECENT_LIMIT).map((item) => (
              <Box
                key={item.id}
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
                      bgcolor: '#F0FD63',
                      color: '#1D1D1D',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      fontWeight: 700,
                      fontSize: '12px',
                      flexShrink: 0
                    }}
                  >
                    <IconCheck size={20} />
                  </Box>
                  <Box>
                    <Typography sx={{ fontWeight: 700, fontSize: '13px', color: '#1D1D1D' }}>
                      NSU {item.nsu} • Parcela {item.installmentNumber}
                    </Typography>
                    <Typography sx={{ fontSize: '11px', color: '#919EAB', mt: 0.25 }}>
                      Operadora: {item.acquirer} • Depositado em: {formatDate(item.actualSettlementDate)}
                      {item.accountName ? ` • ${item.accountName}` : ''}
                    </Typography>
                  </Box>
                </Stack>

                <Box sx={{ textAlign: { xs: 'left', md: 'right' } }}>
                  <Typography sx={{ fontWeight: 700, fontSize: '14px', color: '#15803d' }}>
                    {formatCurrency(item.netAmount)} (Creditado)
                  </Typography>
                  <Typography sx={{ fontSize: '11px', color: '#919EAB' }}>
                    Bruto: {formatCurrency(item.grossAmount)} | Taxa: {formatCurrency(item.mdrFee)}
                  </Typography>
                </Box>
              </Box>
            ))}
          </Stack>
        </DataState>
      </BentoCard>
    </Box>
  );
}
