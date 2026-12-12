import { reactive } from 'vue';
import { onUnauthorized, request, sessionGeneration, setToken } from '@/api/client';
import { coreAPI } from '@/api/core';
import { stream } from '@/api/events';
import type {
  AppContext,
  BrowserState,
  ConnectionsState,
  PageHooks,
  RenderingRuntimeState,
  SessionState,
  SettingsDocument,
  UpdateState,
  WebUIState,
} from '@/types/api';

function initial(): SessionState {
  return {
    authenticated: false,
    mustChangeToken: false,
    publicListener: false,
    status: {},
    connections: { nodes: [], adapters: [] },
    networks: [],
    network: '',
    webui: { enabled: true },
    rendering: { enabled: false },
    browser: {
      platform: '',
      supported: true,
      runtime_enabled: false,
      managed: { installed: false, platform: '' },
      task: { phase: 'idle', progress: 0, downloaded_bytes: 0, total_bytes: 0 },
      sources: [],
    },
    updates: { enabled: false },
    events: [],
    streamState: '未连接',
    restartRequired: false,
    configurationError: '',
    previewData: null,
  };
}

export function createSession(): AppContext {
  const state = reactive<SessionState>(initial());
  let stopStream: () => void = () => {};
  let hooks: PageHooks | null = null;
  let navigateFn: (id: string, fromHash?: boolean) => Promise<void> | void = () => {};
  let summaryTimer: ReturnType<typeof setTimeout> | undefined;
  let summaryRequest: AbortController | null = null;
  let refreshVersion = 0;
  const api = coreAPI();

  function cancelConnectionRefresh() {
    if (summaryTimer !== undefined) clearTimeout(summaryTimer);
    summaryTimer = undefined;
    summaryRequest?.abort();
    summaryRequest = null;
  }

  // Connection events only contain IDs. Fetch one fresh snapshot after a burst
  // instead of leaving the navigation and connection pages stale for a minute.
  function scheduleConnections() {
    if (!state.authenticated || summaryTimer !== undefined) return;
    const epoch = sessionGeneration();
    summaryTimer = setTimeout(async () => {
      summaryTimer = undefined;
      summaryRequest?.abort();
      const controller = new AbortController();
      summaryRequest = controller;
      try {
        const connections = await coreAPI(controller.signal).connections();
        if (epoch === sessionGeneration() && !controller.signal.aborted) {
          state.connections = connections;
        }
      } catch {
        // The event stream keeps its own reconnect state. A later connection
        // event or the explicit refresh will retry this read without a toast.
      } finally {
        if (summaryRequest === controller) summaryRequest = null;
      }
    }, 200);
  }

  async function refresh() {
    const epoch = sessionGeneration();
    const version = ++refreshVersion;
    cancelConnectionRefresh();
    const [status, connections, networks, webui, rendering, updates, browser, settings] = await Promise.all([
      api.status(),
      api.connections(),
      api.networks(),
      api.webui(),
      api.rendering(),
      api.updates(),
      api.browserState().catch(() => state.browser),
      // A manually edited invalid YAML file must not lock the administrator out
      // of the source editor while the Core is still running its valid snapshot.
      request<SettingsDocument>('/api/v1/config/sections').then(
        value => ({ value, error: null as Error | null }),
        error => ({ value: null as SettingsDocument | null, error: error as Error })
      ),
    ]);
    if (epoch !== sessionGeneration() || version !== refreshVersion) return;

    Object.assign(state, {
      status,
      mustChangeToken: !!status.default_admin_token,
      publicListener: !!status.public_listener,
      connections,
      networks: networks.items,
      webui,
      rendering,
      updates,
      browser,
      restartRequired: settings.value ? settings.value.restart_required : state.restartRequired,
      configurationError: settings.error
        ? '无法读取配置表单，请在“配置与凭据”检查原文：' + settings.error.message
        : '',
    });
    if (!state.networks.some(item => item.id === state.network)) {
      state.network = state.networks[0]?.id || '';
    }
  }

  function logout() {
    stopStream();
    cancelConnectionRefresh();
    refreshVersion++;
    setToken('');
    hooks = null;
    Object.assign(state, initial());
  }

  onUnauthorized(logout);

  function startEventStream() {
    stopStream();
    stopStream = stream(
      event => {
        state.events.unshift(event);
        state.events = state.events.slice(0, 100);
        if (event.type === 'connections') {
          cancelConnectionRefresh();
          state.connections = event.data as ConnectionsState;
        }
        if (['node.connected', 'node.disconnected', 'adapter.error'].includes(event.type)) {
          scheduleConnections();
        }
        if (event.type === 'update.changed') state.updates = event.data as UpdateState;
        if (event.type === 'webui.changed') state.webui = event.data as WebUIState;
        if (event.type === 'rendering.browser' && event.data) {
          const browserData = event.data as BrowserState;
          state.browser = browserData;
          state.rendering = {
            ...state.rendering,
            enabled: !!browserData.runtime_enabled,
            browser_path: browserData.runtime_browser_path || '',
            browser_version: browserData.runtime_browser_version || '',
          } satisfies RenderingRuntimeState;
        }
        if (event.type === 'config.saved') {
          const data = event.data as { restart_required?: boolean };
          state.restartRequired = !!data.restart_required;
          state.configurationError = '';
        }
        if (event.type === 'reset') {
          const epoch = sessionGeneration();
          refresh().catch(() => {
            if (epoch === sessionGeneration()) state.streamState = '状态刷新失败，请手动刷新';
          });
        }
      },
      value => {
        state.streamState = value;
        if (value === '已连接') scheduleConnections();
      }
    );
  }

  async function login(credential: string) {
    setToken(credential.trim());
    const epoch = sessionGeneration();
    try {
      await refresh();
    } catch (error) {
      if (epoch === sessionGeneration()) logout();
      throw error;
    }
    if (epoch !== sessionGeneration()) return;
    state.authenticated = true;
    startEventStream();
  }

  async function changeAdminToken(newToken: string, generate = false): Promise<string> {
    const result = await api.changeAdminToken(newToken, generate);
    setToken(result.token);
    await refresh();
    startEventStream();
    return result.token;
  }

  return {
    state,
    login,
    changeAdminToken,
    logout,
    refresh,
    setHooks(value: PageHooks) {
      hooks = value;
    },
    clearHooks(value: PageHooks) {
      if (hooks === value) hooks = null;
    },
    isDirty: () => !!hooks?.dirty(),
    refreshPage: () => hooks?.refresh(),
    setNavigate(fn) {
      navigateFn = fn;
    },
    navigate: (id: string) => navigateFn(id),
  };
}
