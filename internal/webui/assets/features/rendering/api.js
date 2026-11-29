import { scopedClient } from '../../api/client.js';

export function renderingAPI(signal) {
  const call = scopedClient(signal);
  return { templates: () => call('templates') };
}
