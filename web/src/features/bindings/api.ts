import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type {
  Binding,
  BindingsListResponse,
  Identity,
  Player,
  SettingsDocument,
} from '@/types/api';

export interface AddBindingRequest {
  network_id: string;
  player: Player;
  owner?: Identity;
}

export interface RemoveBindingResponse {
  removed: boolean;
}

export function bindingsAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    list: (network: string, offset: number) =>
      call<BindingsListResponse>(
        'bindings?network_id=' + esc(network) + '&limit=100&offset=' + offset
      ),
    add: (body: AddBindingRequest) =>
      call<Binding>('bindings', { method: 'POST', body }),
    remove: (network: string, name: string) =>
      call<RemoveBindingResponse>('bindings/' + esc(network) + '/' + esc(name), {
        method: 'DELETE',
      }),
    connections: () => call<SettingsDocument>('config/sections'),
  };
}

export const featureAPI = bindingsAPI;
