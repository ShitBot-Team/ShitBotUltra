import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { Grant } from '@/types/api';

export interface PluginCommand {
  name: string;
  arguments: string[];
  roles: string[];
  require_binding: boolean;
  cooldown_seconds: number;
}

export interface PluginManifest {
  api_version: number;
  id: string;
  name: string;
  version: string;
  author: string;
  project_url: string;
  license: string;
  entry: string;
  capabilities: string[];
  events?: string[];
  commands?: PluginCommand[];
  providers?: string[];
  tick_seconds?: number;
  config_schema?: unknown;
}

export interface PluginVersion {
  revision: string;
  manifest: PluginManifest;
  imported_at: string;
}

export interface PluginRecord {
  id: string;
  revision: string;
  active_revision: string;
  enabled: boolean;
  grant: Grant;
  configuration: unknown;
  versions: PluginVersion[];
  state?: string;
  last_error?: string;
  dropped: number;
}

export interface PluginsListResponse {
  items: PluginRecord[];
}

export interface PluginEnablePayload {
  version_revision: string;
  grant: Grant;
  configuration: unknown;
}

export function pluginsAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    list: () => call<PluginsListResponse>('plugins'),
    get: (id: string) => call<PluginRecord>(`plugins/${esc(id)}`),
    import: (file: File) => call<PluginRecord>('plugins', { method: 'POST', upload: file }),
    enable: (id: string, revision: string, body: PluginEnablePayload) =>
      call<PluginRecord>(`plugins/${esc(id)}/enable`, { method: 'POST', revision, body }),
    disable: (id: string, revision: string) =>
      call<PluginRecord>(`plugins/${esc(id)}/disable`, { method: 'POST', revision }),
    remove: (id: string, revision: string) =>
      call<null>(`plugins/${esc(id)}`, { method: 'DELETE', revision }),
    provider: (id: string, name: string, body: unknown) =>
      call<unknown>(`plugins/${esc(id)}/providers/${esc(name)}`, { method: 'POST', body }),
  };
}
