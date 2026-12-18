import { scopedClient } from '@/api/client';
import type { ChangelogResponse, ReleaseNoteEntry, UpdateRelease, UpdateState } from '@/types/api';

export type { ChangelogResponse, ReleaseNoteEntry, UpdateRelease, UpdateState };

export function updatesAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    status: () => call<UpdateState>('updates'),
    check: () => call<UpdateState>('updates/check', { method: 'POST' }),
    install: (version: string, sha256: string) =>
      call<UpdateState>('updates/install', { method: 'POST', body: { version, sha256 } }),
    changelog: (from = '', to = '') => {
      const params = new URLSearchParams();
      if (from) params.set('from', from);
      if (to) params.set('to', to);
      const q = params.toString();
      return call<ChangelogResponse>('updates/changelog' + (q ? '?' + q : ''));
    },
  };
}
