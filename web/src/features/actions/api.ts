import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { ConnectionsState, NodeAction } from '@/types/api';

export function actionsAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    connections: () => call<ConnectionsState>('connections'),
    execute: (node: string, type: NodeAction, payload: Record<string, unknown>) =>
      call<Record<string, unknown>>(`nodes/${esc(node)}/actions`, {
        method: 'POST',
        body: { type, payload },
      }),
  };
}
