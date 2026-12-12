import { scopedClient } from '@/api/client';
import type {
  BrowserApplyResult,
  BrowserProbeResult,
  BrowserState,
  BrowserVersions,
} from '@/types/api';

export interface RenderingTemplateSummary {
  id: string;
  published?: string;
}

export interface RenderingTemplatesResponse {
  items: RenderingTemplateSummary[];
}

export interface BrowserDownloadPayload {
  source: string;
  version?: string;
  channel?: string;
  download_url?: string;
  sha256?: string;
  apply?: boolean;
}

export interface BrowserApplyPayload {
  browser_path: string;
  browser_version: string;
}

export function renderingAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    templates: () => call<RenderingTemplatesResponse>('templates'),
    browserState: () => call<BrowserState>('rendering/browser'),
    browserVersions: (source?: string) =>
      call<BrowserVersions>(
        'rendering/browser/versions' + (source ? '?source=' + encodeURIComponent(source) : '')
      ),
    downloadBrowser: (payload: BrowserDownloadPayload) =>
      call<BrowserState>('rendering/browser/download', { method: 'POST', body: payload }),
    cancelDownload: () => call<BrowserState>('rendering/browser/cancel', { method: 'POST' }),
    probeBrowser: (browserPath?: string) =>
      call<BrowserProbeResult>('rendering/browser/probe', {
        method: 'POST',
        body: { browser_path: browserPath || '' },
      }),
    applyBrowser: (revision: string, payload: BrowserApplyPayload) =>
      call<BrowserApplyResult>('rendering/browser/apply', {
        method: 'POST',
        revision,
        body: payload,
      }),
    uninstallBrowser: () => call<BrowserState>('rendering/browser', { method: 'DELETE' }),
  };
}
