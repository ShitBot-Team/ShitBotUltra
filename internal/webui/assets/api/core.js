import { scopedClient } from './client.js';

export function coreAPI(signal) {
  const call = scopedClient(signal);
  return {
    status: () => call('status'),
    connections: () => call('connections'),
    networks: () => call('networks'),
    dashboard: () => call('dashboard'),
    webui: () => call('webui'),
    setWebUI: enabled => call('webui', { method: 'PUT', body: { enabled } }),
    changeAdminToken: (newToken, generate = false) => call('admin-token', { method: 'PUT', body: { new_token: newToken, generate } }),
    rendering: () => call('rendering'),
    browserState: () => call('rendering/browser'),
    updates: () => call('updates'),
  };
}
