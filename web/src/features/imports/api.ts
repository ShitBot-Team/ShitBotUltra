import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { Binding, ConnectionsState } from '@/types/api';

export interface ImportSourceUpload {
  id: string;
  sha256: string;
  size: number;
}

export interface ImportSourcesResponse {
  items: ImportSourceUpload[];
}

export interface ImportSourceRequestItem {
  id: string;
  network_id: string;
  identity_mode: string;
}

export interface ImportPreviewRequest {
  sources: ImportSourceRequestItem[];
  exclude: string[];
  include_stats: boolean;
  include_inventories: boolean;
  target_server_id?: string;
}

export type ImportRowStatus = 'add' | 'duplicate' | 'conflict' | 'excluded';

export interface ImportReportRow {
  id: string;
  sources: string[];
  record: Binding;
  status: ImportRowStatus;
  reason?: string;
}

export interface ImportReportData {
  id: string;
  revision: number;
  expires_at: string;
  rows: ImportReportRow[];
  errors: string[];
  warnings?: string[];
  ready: boolean;
  added: number;
  duplicates: number;
  conflicts: number;
  excluded: number;
  stats_count?: number;
  inventories_count?: number;
  backup?: string;
  committed_at?: string;
  restored_at?: string;
  restore_backup?: string;
}

export function importsAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    sources: () => call<ImportSourcesResponse>('imports/sources'),
    upload: (file: File) =>
      call<ImportSourceUpload>('imports/sources', { method: 'POST', upload: file }),
    remove: (id: string) =>
      call<null>('imports/sources/' + esc(id), { method: 'DELETE' }),
    preview: (body: ImportPreviewRequest) =>
      call<ImportReportData>('imports/previews', { method: 'POST', body }),
    report: (id: string) => call<ImportReportData>('imports/' + esc(id)),
    commit: (id: string) =>
      call<ImportReportData>('imports/' + esc(id) + '/commit', { method: 'POST' }),
    restore: (id: string) =>
      call<ImportReportData>('imports/' + esc(id) + '/restore', { method: 'POST' }),
    connections: () => call<ConnectionsState>('connections'),
  };
}

export const featureAPI = importsAPI;
