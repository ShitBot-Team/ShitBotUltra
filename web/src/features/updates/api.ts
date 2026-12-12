import { scopedClient } from '@/api/client';

export interface UpdateRelease {
  version: string;
  url: string;
  notes: string;
  asset_name: string;
  size: number;
  sha256: string;
  available: boolean;
}

export interface HostUpdateState {
  enabled: boolean;
  can_install: boolean;
  repository: string;
  current_version: string;
  phase: string;
  task_id?: string;
  checked_at?: string;
  release?: UpdateRelease;
  last_error?: string;
  backup?: string;
}

export function updatesAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    status: () => call<HostUpdateState>('updates'),
    check: () => call<HostUpdateState>('updates/check', { method: 'POST' }),
    install: (version: string, sha256: string) =>
      call<HostUpdateState>('updates/install', { method: 'POST', body: { version, sha256 } }),
  };
}
