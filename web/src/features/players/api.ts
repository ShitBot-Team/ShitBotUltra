import { scopedClient } from '@/api/client';
import { esc } from '@/utils/format';
import type { Player } from '@/types/api';

export interface PlayerProfile {
  network_id: string;
  player: Player;
  total_seconds: number;
  online: boolean;
  last_seen_at: string;
  node_id: string;
}

export interface PlayersResponse {
  items: PlayerProfile[];
}

export interface InventoryItemEntry {
  slot?: number | string;
  display_name?: string;
  name?: string;
  id?: string;
  material?: string;
  count?: number;
  amount?: number;
}

export interface InventoryPayload {
  armor?: InventoryItemEntry[];
  offhand?: InventoryItemEntry[];
  items?: InventoryItemEntry[];
  contents?: InventoryItemEntry[];
  ender_chest?: InventoryItemEntry[];
  [key: string]: unknown;
}

export interface PlayerInventorySnapshot {
  player: Player;
  captured_at: string;
  format_version: number;
  data: InventoryPayload | InventoryItemEntry[];
}

export interface NetworkNodeRef {
  id: string;
  server_id: string;
}

export function playersAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    list: (network: string, online: boolean, offset: number) =>
      call<PlayersResponse>(
        'players?network_id=' + esc(network) + '&online=' + online + '&limit=100&offset=' + offset
      ),
    inventory: (network: string, server: string, name: string) =>
      call<PlayerInventorySnapshot>(
        'inventory?network_id=' + esc(network) + '&server_id=' + esc(server) + '&player_name=' + esc(name)
      ),
  };
}

export const featureAPI = playersAPI;
