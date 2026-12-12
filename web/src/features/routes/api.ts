import { scopedClient } from '@/api/client';
import type { ConversationsResponse } from '@/types/api';

export function routesAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    conversations: () => call<ConversationsResponse>('conversations'),
  };
}
