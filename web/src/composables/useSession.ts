import { reactive } from 'vue';
import { ApiError, onUnauthorized, request, sessionGeneration, setToken } from '@/api/client';
import { coreAPI } from '@/api/core';
import { stream, type StreamHandle } from '@/api/events';
import type {
  AppContext,
  BrowserState,
  ConnectionsState,
  HostMetrics,
  PageHooks,
  RenderingRuntimeState,
  SessionState,
  SettingsDocument,
  TelemetryPayload,
  UpdateState,
  WebUIState,
  WsConnectionState,
} from '@/types/api';

export function isLoopbackHost(): boolean {
  if (typeof window === 'undefined') return false;
  const host = window.location.hostname.toLowerCase();
  return host === 'localhost' || /^127\./.test(host) || host === '[::1]' || host === '::1';
}

function initialWsState(): WsConnectionState {
  return {
    phase: 'idle',
    attempt: 0,
    nextRetrySeconds: 0,
    reason: '',
    everConnected: false,
    lastConnectedAt: '',
    lastDisconnectedAt: '',
  };
}

function initial(autoConnecting = false): SessionState {
  return {
    authenticated: false,
    tokenlessLocalhost: false,
    autoConnecting,
    autoConnectError: '',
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
    updates: {
      enabled: false,
      can_install: false,
      repository: '',
      current_version: '',
      phase: '',
    },
    events: [],
    streamState: '未连接',
    ws: initialWsState(),
    wsModalOpen: false,
    wsModalDismissed: false,
    restartRequired: false,
    configVersion: 0,
    configurationError: '',
    previewData: null,
  };
}

function mergeHostMetrics(prev?: HostMetrics, next?: HostMetrics): HostMetrics | undefined {
  if (!next) return prev;
  if (next.cpu_percent == null && prev?.cpu_percent != null) {
    return { ...next, cpu_percent: prev.cpu_percent };
  }
  return next;
}

export function createSession(): AppContext {
  const state = reactive<SessionState>(initial(isLoopbackHost()));
  let streamHandle: StreamHandle = { stop: () => {}, reconnectNow: () => {} };
  let hooks: PageHooks | null = null;
  let navigateFn: (id: string, fromHash?: boolean) => Promise<void> | void = () => {};
  let summaryTimer: ReturnType<typeof setTimeout> | undefined;
  let summaryRequest: AbortController | null = null;
  let refreshVersion = 0;
  let runtimeRefreshVersion = 0;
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
    runtimeRefreshVersion++;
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
      status: {
        ...status,
        host_metrics: mergeHostMetrics(state.status.host_metrics, status.host_metrics),
      },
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

  async function refreshRuntime() {
    const epoch = sessionGeneration();
    const version = ++runtimeRefreshVersion;
    cancelConnectionRefresh();
    try {
      const [status, connections, networks] = await Promise.all([
        api.status(),
        api.connections(),
        api.networks(),
      ]);
      if (epoch !== sessionGeneration() || version !== runtimeRefreshVersion) return;
      Object.assign(state, {
        status: {
          ...status,
          host_metrics: mergeHostMetrics(state.status.host_metrics, status.host_metrics),
        },
        mustChangeToken: !!status.default_admin_token,
        publicListener: !!status.public_listener,
        connections,
        networks: networks.items,
      });
      if (!state.networks.some(item => item.id === state.network)) {
        state.network = state.networks[0]?.id || '';
      }
    } catch {
      // A later event or manual refresh will recover if a transient read fails.
    }
  }

  function logout() {
    streamHandle.stop();
    streamHandle = { stop: () => {}, reconnectNow: () => {} };
    cancelConnectionRefresh();
    refreshVersion++;
    runtimeRefreshVersion++;
    setToken('');
    hooks = null;
    if (typeof document !== 'undefined') document.title = '连接控制台 · ShitBotUltra';
    Object.assign(state, initial());
  }

  onUnauthorized(logout);

  function startEventStream() {
    streamHandle.stop();
    const epoch = sessionGeneration();
    streamHandle = stream(
      event => {
        if (epoch !== sessionGeneration()) return;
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
          state.configVersion++;
          void refreshRuntime();
        }
        if (event.type === 'admin_token.changed' && event.data) {
          const data = event.data as { default_admin_token?: boolean; has_custom_admin_token?: boolean };
          state.mustChangeToken = !!data.default_admin_token;
          state.status = {
            ...state.status,
            default_admin_token: data.default_admin_token,
            has_custom_admin_token: data.has_custom_admin_token,
          };
        }
        if (event.type === 'reset') {
          refresh().catch(() => {
            if (epoch === sessionGeneration()) state.streamState = '状态刷新失败，请手动刷新';
          });
        }
      },
      (label, wsState) => {
        if (epoch !== sessionGeneration()) return;
        const prevPhase = state.ws.phase;
        const recovered = state.ws.everConnected && prevPhase !== 'connected';
        state.streamState = label;
        state.ws = { ...wsState };

        if (wsState.phase === 'reconnecting' && state.authenticated) {
          if (!state.wsModalDismissed) {
            state.wsModalOpen = true;
          }
          return;
        }
        if (wsState.phase === 'connected') {
          state.wsModalOpen = false;
          state.wsModalDismissed = false;
          if (recovered) {
            refresh().catch(() => {});
          }
          return;
        }
        if (wsState.phase === 'unauthorized') {
          logout();
        }
      },
      (payload: TelemetryPayload) => {
        if (epoch !== sessionGeneration()) return;
        if (payload.host_metrics) {
          state.status = {
            ...state.status,
            host_metrics: mergeHostMetrics(state.status.host_metrics, payload.host_metrics),
          };
        }
        if (Array.isArray(payload.nodes) || Array.isArray(payload.adapters)) {
          const nextNodes = Array.isArray(payload.nodes) ? payload.nodes : state.connections.nodes;
          const nextAdapters = Array.isArray(payload.adapters) ? payload.adapters : state.connections.adapters;
          if (
            JSON.stringify(nextNodes) !== JSON.stringify(state.connections.nodes) ||
            JSON.stringify(nextAdapters) !== JSON.stringify(state.connections.adapters)
          ) {
            state.connections = {
              nodes: nextNodes,
              adapters: nextAdapters,
            };
          }
        }
      }
    );
  }

  async function login(credential: string) {
    state.autoConnecting = false;
    state.autoConnectError = '';
    setToken(credential.trim());
    const epoch = sessionGeneration();
    try {
      // Probe credentials once before firing parallel dashboard reads.
      await request('/api/v1/status', { skipUnauthorized: true });
      await refresh();
    } catch (error) {
      if (epoch === sessionGeneration()) logout();
      throw error;
    }
    if (epoch !== sessionGeneration()) return;
    state.authenticated = true;
    state.tokenlessLocalhost = false;
    startEventStream();
  }

  async function autoConnectLocalhost(): Promise<boolean> {
    if (!isLoopbackHost()) {
      state.autoConnecting = false;
      return false;
    }
    state.autoConnecting = true;
    state.autoConnectError = '';
    setToken('');
    const epoch = sessionGeneration();
    try {
      await request('/api/v1/status', { skipUnauthorized: true });
      await refresh();
      if (epoch !== sessionGeneration()) return false;
      state.authenticated = true;
      state.tokenlessLocalhost = true;
      state.autoConnecting = false;
      startEventStream();
      return true;
    } catch (error) {
      if (epoch === sessionGeneration()) logout();
      state.autoConnecting = false;
      if (error instanceof ApiError && error.status !== 401) {
        state.autoConnectError = error.message;
      } else if (error instanceof Error && error.name !== 'AbortError' && !(error instanceof ApiError && error.status === 401)) {
        state.autoConnectError = error.message;
      }
      return false;
    }
  }

  async function applyAdminToken(newToken: string): Promise<void> {
    streamHandle.stop();
    streamHandle = { stop: () => {}, reconnectNow: () => {} };
    setToken(newToken.trim());
    state.tokenlessLocalhost = false;
    await refresh();
    startEventStream();
  }

  async function changeAdminToken(newToken: string, generate = false): Promise<string> {
    const result = await api.changeAdminToken(newToken, generate);
    await applyAdminToken(result.token);
    return result.token;
  }

  return {
    state,
    login,
    autoConnectLocalhost,
    applyAdminToken,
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
    reconnectNow() {
      if (!state.authenticated) return;
      streamHandle.reconnectNow();
    },
    openWsModal() {
      state.wsModalDismissed = false;
      state.wsModalOpen = true;
    },
    dismissWsModal() {
      state.wsModalDismissed = true;
      state.wsModalOpen = false;
    },
  };
}
