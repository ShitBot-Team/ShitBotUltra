import { scopedClient } from '../../api/client.js';

export function renderingAPI(signal) {
  const call = scopedClient(signal);
  return {
    templates: () => call('templates'),
    browserState: () => call('rendering/browser'),
    browserVersions: source => call('rendering/browser/versions' + (source ? '?source=' + encodeURIComponent(source) : '')),
    downloadBrowser: payload => call('rendering/browser/download', { method: 'POST', body: payload }),
    cancelDownload: () => call('rendering/browser/cancel', { method: 'POST' }),
    probeBrowser: browserPath => call('rendering/browser/probe', { method: 'POST', body: { browser_path: browserPath || '' } }),
    applyBrowser: (revision, payload) => call('rendering/browser/apply', { method: 'POST', headers: { 'If-Match': `"${revision}"` }, body: payload }),
    uninstallBrowser: () => call('rendering/browser', { method: 'DELETE' }),
  };
}
