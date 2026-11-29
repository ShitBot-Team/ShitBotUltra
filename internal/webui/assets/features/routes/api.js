import { scopedClient } from '../../api/client.js';

export function routesAPI(signal) {
  const call = scopedClient(signal);
  return { conversations: () => call('conversations') };
}
