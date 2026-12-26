import { requestWithMeta, scopedClient } from './client';
import { esc } from '@/utils/format';
import type {
  BlacklistEntry,
  BrowserState,
  ChangelogResponse,
  CommandDiagnostic,
  CommandSimulationRequest,
  CommandSimulationResult,
  ConnectionsState,
  Dashboard,
  DatabaseConfig,
  DatabaseStatus,
  DatabaseTestResult,
  NetworkAccessState,
  NetworkAccessUpdatePayload,
  NetworksResponse,
  QQOfficialBindPollResult,
  QQOfficialBindTask,
  RenderingRuntimeState,
  ServerGroupDetail,
  SMTPTestPayload,
  StatusInfo,
  UpdateState,
  WebUIState,
} from '@/types/api';

export function coreAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    status: () => call<StatusInfo>('status'),
    connections: () => call<ConnectionsState>('connections'),
    networks: () => call<NetworksResponse>('networks'),
    dashboard: () => call<Dashboard>('dashboard'),
    groups: () => call<{ items: ServerGroupDetail[] }>('groups'),
    group: (id: string) => call<ServerGroupDetail>('groups/' + esc(id)),
    listBlacklist: (groupId: string, offset = 0) =>
      call<{ items: BlacklistEntry[] }>(`groups/${esc(groupId)}/blacklist?limit=100&offset=${offset}`),
    addBlacklist: (
      groupId: string,
      body: { player_name: string; player_uuid?: string; reason?: string; kick?: boolean }
    ) => call<BlacklistEntry>(`groups/${esc(groupId)}/blacklist`, { method: 'POST', body }),
    removeBlacklist: (groupId: string, name: string) =>
      call<{ removed: boolean }>(`groups/${esc(groupId)}/blacklist/${esc(name)}`, { method: 'DELETE' }),
    simulateCommand: (groupId: string, body: CommandSimulationRequest) =>
      call<CommandSimulationResult>(`groups/${esc(groupId)}/commands/simulate`, { method: 'POST', body }),
    diagnoseCommands: (groupId: string) =>
      call<{ items: CommandDiagnostic[] }>(`groups/${esc(groupId)}/commands/diagnose`),
    databaseStatus: () => call<DatabaseStatus>('database'),
    testDatabase: (body: DatabaseConfig) =>
      call<DatabaseTestResult>('database/test', { method: 'POST', body }),
    webui: () => call<WebUIState>('webui'),
    setWebUI: (enabled: boolean) => call<WebUIState>('webui', { method: 'PUT', body: { enabled } }),
    networkAccess: () => call<NetworkAccessState>('http/network-access'),
    networkAccessWithRevision: async () => {
      const { data, etag } = await requestWithMeta<NetworkAccessState>('/api/v1/http/network-access', { signal });
      return { data, revision: etag };
    },
    updateNetworkAccess: (body: NetworkAccessUpdatePayload, revision?: string) =>
      call<NetworkAccessState>('http/network-access', { method: 'PUT', body, revision }),
    updateNetworkAccessWithRevision: async (body: NetworkAccessUpdatePayload, revision?: string) => {
      const { data, etag } = await requestWithMeta<NetworkAccessState>('/api/v1/http/network-access', {
        method: 'PUT',
        body,
        revision,
        signal,
      });
      return { data, revision: etag };
    },
    testPasswordResetSMTP: (body: SMTPTestPayload) =>
      call<{ ok: boolean }>('password-resets/test-smtp', { method: 'POST', body }),
    changeAdminToken: (newToken: string, generate = false) =>
      call<{ token: string }>('admin-token', { method: 'PUT', body: { new_token: newToken, generate } }),
    rendering: () => call<RenderingRuntimeState>('rendering'),
    browserState: () => call<BrowserState>('rendering/browser'),
    updates: () => call<UpdateState>('updates'),
    updateChangelog: (from = '', to = '') => {
      const params = new URLSearchParams();
      if (from) params.set('from', from);
      if (to) params.set('to', to);
      const q = params.toString();
      return call<ChangelogResponse>('updates/changelog' + (q ? '?' + q : ''));
    },
    createQQOfficialBindTask: () =>
      call<QQOfficialBindTask>('qq-official/bind-tasks', { method: 'POST', body: {} }),
    pollQQOfficialBindTask: (id: string) =>
      call<QQOfficialBindPollResult>(`qq-official/bind-tasks/${esc(id)}/poll`, { method: 'POST', body: {} }),
    getQQOfficialBindQR: (id: string) =>
      call<Blob>(`qq-official/bind-tasks/${esc(id)}/qr.png`, { binary: true }),
    deleteQQOfficialBindTask: (id: string) =>
      call<null>(`qq-official/bind-tasks/${esc(id)}`, { method: 'DELETE' }),
  };
}
