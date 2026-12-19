import axios from 'axios';

export const API_BASE_URL = import.meta.env.VITE_API_URL || 'http://localhost:8082';

const api = axios.create({
  baseURL: API_BASE_URL,
  timeout: 15000,
  headers: {
    'Content-Type': 'application/json'
  }
});

// Sem dados mockados: toda falha da API é propagada para a tela mostrar o erro real.
// Os campos seguem o contrato do backend (camelCase), ver internal/domain e internal/services/command.

const asArray = (data) => (Array.isArray(data) ? data : []);

export const receivablesApi = {
  // Carteiras de recebíveis
  async getAccounts() {
    const response = await api.get('/v1/accounts/receivables');
    return asArray(response.data);
  },

  /**
   * @param {{ name: string, alias: string, defaultCheckingAccountAlias: string, externalAccountAlias?: string }} data
   */
  async createAccount(data) {
    const response = await api.post('/v1/accounts/receivables', data);
    return response.data;
  },

  // Conexões com credenciadoras
  async getConnections(accountId) {
    const response = await api.get(`/v1/accounts/receivables/${accountId}/connections`);
    return asArray(response.data);
  },

  /**
   * Não existe rota global de conexões na API: lista as carteiras e busca as conexões de cada uma.
   * Retorna as conexões já com o nome da carteira para exibição.
   */
  async getAllConnections(accounts) {
    const list = accounts ?? (await this.getAccounts());
    const perAccount = await Promise.all(
      list.map(async (acc) => {
        const conns = await this.getConnections(acc.id);
        return conns.map((c) => ({ ...c, accountName: acc.name, accountAlias: acc.accountAlias }));
      })
    );
    return perAccount.flat();
  },

  /**
   * @param {string} accountId
   * @param {{ acquirer: string, displayName: string, credentials: object, autoSyncEnabled: boolean, syncIntervalMinutes: number }} data
   */
  async createConnection(accountId, data) {
    const response = await api.post(`/v1/accounts/receivables/${accountId}/connections`, data);
    return response.data;
  },

  async triggerSync(connectionId) {
    // A sincronização busca vendas na credenciadora de forma síncrona: prazo maior
    const response = await api.post(`/v1/connections/${connectionId}/sync`, null, { timeout: 60000 });
    return response.data;
  },

  // Agenda de parcelas (retorna a lista de parcelas da carteira)
  async getCalendar(accountId, params = {}) {
    const response = await api.get(`/v1/accounts/receivables/${accountId}/calendar`, { params });
    return asArray(response.data);
  },

  /** Agenda de todas as carteiras, com o nome da carteira em cada parcela. */
  async getAllInstallments(accounts, params = {}) {
    const list = accounts ?? (await this.getAccounts());
    const perAccount = await Promise.all(
      list.map(async (acc) => {
        const items = await this.getCalendar(acc.id, params);
        return items.map((i) => ({ ...i, accountName: acc.name }));
      })
    );
    return perAccount.flat();
  }
};
