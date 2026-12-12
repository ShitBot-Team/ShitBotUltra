import { scopedClient } from './client';
import type {
  BrowserState,
  ConnectionsState,
  Dashboard,
  NetworksResponse,
  RenderingRuntimeState,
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
    webui: () => call<WebUIState>('webui'),
    setWebUI: (enabled: boolean) => call<WebUIState>('webui', { method: 'PUT', body: { enabled } }),
    changeAdminToken: (newToken: string, generate = false) =>
      call<{ token: string }>('admin-token', { method: 'PUT', body: { new_token: newToken, generate } }),
    rendering: () => call<RenderingRuntimeState>('rendering'),
    browserState: () => call<BrowserState>('rendering/browser'),
    updates: () => call<UpdateState>('updates'),
  };
}
