import { ApiError, hasToken, request, sessionGeneration } from './client';
import type { AppEvent, TelemetryPayload, WsConnectionPhase, WsConnectionState } from '@/types/api';

export interface StreamHandle {
  stop: () => void;
  reconnectNow: () => void;
}

interface WsTicketResponse {
  ticket: string;
  expires_in: number;
}

interface WsIncomingFrame {
  id?: string | number;
  type?: string;
  time?: string;
  at?: string;
  data?: unknown;
}

function formatCloseReason(code: number, rawReason: string, forcedReason: string): string {
  if (forcedReason) return forcedReason;
  if (code === 1006) return '网络中断或 Core 服务未响应';
  if (code === 1001) return 'Core 服务正在关闭或重启';
  if (rawReason.trim()) return rawReason.trim();
  return code ? `连接已关闭 (${code})` : 'WebSocket 连接已断开';
}

function statusLabelFor(phase: WsConnectionPhase, nextRetrySeconds: number): string {
  switch (phase) {
    case 'connected':
      return '已连接';
    case 'connecting':
      return '连接中';
    case 'reconnecting':
      return `重连中 (${nextRetrySeconds}s)`;
    case 'disconnected':
    case 'unauthorized':
      return '已断开';
    default:
      return '未连接';
  }
}

export function stream(
  onEvent: (event: AppEvent) => void,
  onStatus: (label: string, ws: WsConnectionState) => void,
  onTelemetry?: (payload: TelemetryPayload) => void
): StreamHandle {
  const epoch = sessionGeneration();
  let stopped = false;
  const isActive = () => !stopped && epoch === sessionGeneration();

  let lastID = '';
  let attemptCount = 0;
  let everConnected = false;
  let lastConnectedAt = '';
  let lastDisconnectedAt = '';
  let lastReason = '';
  let immediateReconnect = false;

  let activeAttempt: AbortController | null = null;
  let wakeWait: (() => void) | null = null;

  function emit(phase: WsConnectionPhase, reason = lastReason, nextRetrySeconds = 0) {
    if (!isActive()) return;
    onStatus(statusLabelFor(phase, nextRetrySeconds), {
      phase,
      attempt: attemptCount,
      nextRetrySeconds,
      reason,
      everConnected,
      lastConnectedAt,
      lastDisconnectedAt,
    });
  }

  async function buildWebSocketURL(signal: AbortSignal): Promise<string> {
    let ticketParam = '';
    if (hasToken()) {
      const res = await request<WsTicketResponse>('/api/v1/ws/ticket', {
        method: 'POST',
        signal,
      });
      if (!isActive() || signal.aborted) {
        throw new DOMException('已取消连接', 'AbortError');
      }
      if (typeof res?.ticket !== 'string' || res.ticket.trim() === '') {
        throw new Error('服务器返回的 WebSocket 票据无效');
      }
      ticketParam = `&ticket=${encodeURIComponent(res.ticket)}`;
    }
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const afterParam = lastID ? `&after=${encodeURIComponent(lastID)}` : '';
    return `${protocol}//${window.location.host}/api/v1/ws?sbu=sbu-webui${afterParam}${ticketParam}`;
  }

  function runSocket(url: string, signal: AbortSignal): Promise<string> {
    return new Promise(resolve => {
      if (signal.aborted) {
        resolve('客户端主动重置连接');
        return;
      }
      const ws = new WebSocket(url);
      let settled = false;
      let forcedReason = '';
      let pingTimer: ReturnType<typeof setInterval> | undefined;
      let watchdogTimer: ReturnType<typeof setTimeout> | undefined;
      let stableTimer: ReturnType<typeof setTimeout> | undefined;

      const cleanup = () => {
        if (pingTimer !== undefined) clearInterval(pingTimer);
        if (watchdogTimer !== undefined) clearTimeout(watchdogTimer);
        if (stableTimer !== undefined) clearTimeout(stableTimer);
        pingTimer = undefined;
        watchdogTimer = undefined;
        stableTimer = undefined;
        signal.removeEventListener('abort', onAbort);
        ws.onopen = null;
        ws.onmessage = null;
        ws.onerror = null;
        ws.onclose = null;
      };

      const finish = (reason: string) => {
        if (settled) return;
        settled = true;
        cleanup();
        resolve(reason);
      };

      const onAbort = () => {
        try {
          if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
            ws.close(1000, 'client reset');
          }
        } catch {
          // Ignore close errors on aborted sockets.
        }
        finish('客户端主动重置连接');
      };

      const resetWatchdog = () => {
        if (watchdogTimer !== undefined) clearTimeout(watchdogTimer);
        watchdogTimer = setTimeout(() => {
          if (settled) return;
          forcedReason = 'WebSocket 心跳超时，连接已中断';
          try {
            if (ws.readyState === WebSocket.OPEN) {
              ws.close(4000, forcedReason);
            } else if (ws.readyState === WebSocket.CONNECTING) {
              ws.close();
            }
          } catch {
            // Ignore close errors on timed-out socket.
          }
          if (isActive()) {
            lastDisconnectedAt = new Date().toISOString();
          }
          finish(forcedReason);
        }, 45000);
      };

      signal.addEventListener('abort', onAbort, { once: true });

      resetWatchdog();

      ws.onopen = () => {
        if (settled || !isActive()) return;
        resetWatchdog();
        pingTimer = setInterval(() => {
          if (settled || !isActive() || ws.readyState !== WebSocket.OPEN) return;
          try {
            ws.send(JSON.stringify({ type: 'ping' }));
          } catch {
            // Socket close or watchdog handles reconnect.
          }
        }, 20000);
      };

      ws.onmessage = event => {
        if (settled || !isActive()) return;
        resetWatchdog();
        let frame: WsIncomingFrame;
        try {
          frame = JSON.parse(String(event.data)) as WsIncomingFrame;
        } catch {
          return;
        }

        if (frame.type === 'connected') {
          everConnected = true;
          lastConnectedAt = new Date().toISOString();
          lastReason = '';
          emit('connected', '', 0);
          if (attemptCount > 0) {
            if (stableTimer !== undefined) clearTimeout(stableTimer);
            stableTimer = setTimeout(() => {
              if (!settled && isActive()) {
                attemptCount = 0;
              }
            }, 1000);
          }
          return;
        }

        if (frame.type === 'pong') {
          return;
        }

        if (frame.type === 'telemetry') {
          onTelemetry?.((frame.data || {}) as TelemetryPayload);
          return;
        }

        if (frame.type) {
          const numericID = Number(frame.id);
          if (Number.isFinite(numericID) && numericID > 0) {
            lastID = String(numericID);
          }
          onEvent(frame as AppEvent);
        }
      };

      ws.onerror = () => {
        // Browser emits close immediately after error; reason is handled in onclose.
      };

      ws.onclose = event => {
        if (settled) return;
        if (isActive()) {
          lastDisconnectedAt = new Date().toISOString();
        }
        finish(formatCloseReason(event.code, event.reason, forcedReason));
      };
    });
  }

  function waitBackoff(seconds: number, reason: string): Promise<void> {
    return new Promise(resolve => {
      let remaining = seconds;
      emit('reconnecting', reason, remaining);

      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        clearInterval(countdown);
        clearTimeout(timer);
        if (wakeWait === done) wakeWait = null;
        resolve();
      };

      wakeWait = done;

      const countdown = setInterval(() => {
        if (!isActive()) {
          done();
          return;
        }
        remaining = Math.max(0, remaining - 1);
        emit('reconnecting', reason, remaining);
      }, 1000);

      const timer = setTimeout(done, seconds * 1000);
    });
  }

  (async () => {
    while (isActive()) {
      const attemptCtrl = new AbortController();
      activeAttempt = attemptCtrl;
      let reason = '';

      try {
        emit('connecting', lastReason, 0);
        const wsURL = await buildWebSocketURL(attemptCtrl.signal);
        if (!isActive() || attemptCtrl.signal.aborted) {
          if (!isActive()) break;
          continue;
        }
        reason = await runSocket(wsURL, attemptCtrl.signal);
      } catch (error) {
        if (error instanceof ApiError && error.code === 'UNAUTHORIZED') {
          lastDisconnectedAt = new Date().toISOString();
          lastReason = error.message || '管理凭据已失效，请重新连接';
          emit('unauthorized', lastReason, 0);
          break;
        }
        if (attemptCtrl.signal.aborted && immediateReconnect) {
          reason = '';
        } else {
          lastDisconnectedAt = new Date().toISOString();
          reason = error instanceof Error && error.message
            ? error.message
            : '无法建立 WebSocket 连接';
        }
      } finally {
        if (activeAttempt === attemptCtrl) {
          activeAttempt = null;
        }
      }

      if (!isActive()) break;

      if (immediateReconnect) {
        immediateReconnect = false;
        continue;
      }

      attemptCount++;
      lastReason = reason;
      const delaySeconds = Math.min(15, 2 ** Math.min(attemptCount - 1, 4));
      await waitBackoff(delaySeconds, reason);

      if (immediateReconnect) {
        immediateReconnect = false;
      }
    }
  })();

  return {
    stop() {
      stopped = true;
      immediateReconnect = false;
      activeAttempt?.abort();
      activeAttempt = null;
      wakeWait?.();
    },
    reconnectNow() {
      if (!isActive()) return;
      immediateReconnect = true;
      if (wakeWait) {
        wakeWait();
        return;
      }
      activeAttempt?.abort();
    },
  };
}
