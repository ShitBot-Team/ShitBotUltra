import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { RenderResult } from '@/types/api';

export interface TemplateAttribution {
  project: string;
  author: string;
  url: string;
  revision?: string;
  modified_at?: string;
  changes?: string;
}

export interface TemplateManifest {
  api_version: number;
  id: string;
  name: string;
  version: string;
  author: string;
  project_url: string;
  license: string;
  entry: string;
  width: number;
  height: number;
  scale: number;
  format: string;
  data_schema?: unknown;
  attributions?: TemplateAttribution[];
}

export interface TemplateVersion {
  revision: string;
  manifest: TemplateManifest;
  imported_at: string;
  builtin: boolean;
}

export interface TemplateStyle {
  theme?: unknown;
  css?: string;
  locale?: string;
}

export interface TemplateRecord {
  id: string;
  published: string;
  draft: string;
  revision: string;
  versions: TemplateVersion[];
  defaults: TemplateStyle;
}

export interface TemplatesListResponse {
  items: TemplateRecord[];
}

export interface TemplateFilesResponse {
  items: string[];
}

export interface TemplateFileResponse {
  text: string;
}

export interface RenderProviderRequest {
  network_id: string;
  player_name?: string;
  server_id?: string;
}

export interface RenderPreviewRequest {
  template_id: string;
  ignore_defaults?: boolean;
  revision?: string;
  data: unknown;
  theme?: unknown;
  css?: string;
  locale?: string;
}

export function templatesAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  const path = (id: string) => `templates/${esc(id)}`;
  return {
    list: () => call<TemplatesListResponse>('templates'),
    get: (id: string) => call<TemplateRecord>(path(id)),
    files: (id: string, revision: string) =>
      call<TemplateFilesResponse>(`${path(id)}/files?revision=${esc(revision)}`),
    file: (id: string, revision: string, name: string) =>
      call<TemplateFileResponse>(`${path(id)}/file?revision=${esc(revision)}&path=${esc(name)}`),
    import: (file: File) => call<TemplateRecord>('templates', { method: 'POST', upload: file }),
    publish: (id: string, revision: string, version: string) =>
      call<TemplateRecord>(`${path(id)}/publish`, {
        method: 'POST',
        revision,
        body: { version_revision: version },
      }),
    restore: (id: string, revision: string) =>
      call<TemplateRecord>(`${path(id)}/restore`, { method: 'POST', revision }),
    draft: (id: string, revision: string, base: string, files: Record<string, string | null>) =>
      call<TemplateRecord>(`${path(id)}/draft`, {
        method: 'PUT',
        revision,
        body: { base_revision: base, files },
      }),
    defaults: (id: string, revision: string, body: TemplateStyle) =>
      call<TemplateRecord>(`${path(id)}/defaults`, { method: 'PUT', revision, body }),
    provider: (id: string, body: RenderProviderRequest) =>
      call<unknown>(`rendering/providers/${esc(id)}`, { method: 'POST', body }),
    render: (body: RenderPreviewRequest) => call<RenderResult>('renders', { method: 'POST', body }),
    image: (id: string) => call<Blob>(`renders/resources/${esc(id)}`, { binary: true }),
  };
}
