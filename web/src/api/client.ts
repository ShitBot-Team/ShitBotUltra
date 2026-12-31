let token = '';
let generation = 0;
let unauthorized: () => void = () => {};
const pending = new Set<AbortController>();

export class ApiError extends Error {
  code: string;
  status: number;

  constructor(message: string, code = '', status = 0) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

export interface RequestOptions {
  method?: string;
  body?: unknown;
  upload?: BodyInit;
  revision?: string;
  headers?: Record<string, string>;
  binary?: boolean;
  signal?: AbortSignal;
  skipUnauthorized?: boolean;
}

export function humanizeErrorMessage(raw: string): string {
  const message = (raw || '').trim();
  if (!message) return message;
  const conflict = message.match(/^node\s+(\S+)\s+identity mode\s+(\S+)\s+conflicts with group\s+(\S+)\s+identity mode\s+(\S+)$/i);
  if (conflict) {
    return `节点「${conflict[1]}」的验证模式（${conflict[2]}）与所属服务器群组「${conflict[3]}」的验证模式（${conflict[4]}）冲突，请统一后再保存。`;
  }
  const dupNode = message.match(/^duplicate node id\s+(\S+)$/i);
  if (dupNode) return `节点标识「${dupNode[1]}」已存在，请更换其他标识。`;
  const authConflict = message.match(/^network\s+(\S+)\s+must have exactly one session authority$/i);
  if (authConflict) return `服务器群组「${authConflict[1]}」必须有且只有一个会话主节点。`;
  const refGroup = message.match(/^group\s+(\S+)\s+is still referenced/i);
  if (refGroup) return `服务器群组「${refGroup[1]}」仍被节点引用，请先修改或移除相关节点。`;
  const invalidToken = message.match(/^invalid admin token$/i);
  if (invalidToken) return '管理 Token 不正确，请检查后重试。';
  return message;
}

export function setToken(value: string): void {
  generation++;
  token = value;
  for (const controller of pending) controller.abort();
  pending.clear();
}

export function onUnauthorized(callback: () => void): void {
  unauthorized = callback;
}

export const sessionGeneration = (): number => generation;

export const hasToken = (): boolean => token.trim() !== '';

function parseEtag(raw: string | null): string {
  if (!raw) return '';
  const trimmed = raw.trim();
  if (trimmed.startsWith('"') && trimmed.endsWith('"')) {
    try {
      const parsed = JSON.parse(trimmed);
      if (typeof parsed === 'string') return parsed;
    } catch {
      return trimmed.slice(1, -1);
    }
  }
  return trimmed;
}

// Only relative paths under the same management origin may carry credentials.
export async function requestWithMeta<T = unknown>(
  path: string,
  options: RequestOptions = {}
): Promise<{ data: T; etag: string }> {
  if (!path.startsWith('/api/v1/') || path.includes('\\')) {
    throw new ApiError('管理接口路径无效');
  }
  const epoch = generation;
  const controller = new AbortController();
  const abort = () => controller.abort();
  options.signal?.addEventListener('abort', abort, { once: true });
  if (options.signal?.aborted) abort();
  pending.add(controller);
  const timeout = setTimeout(abort, 150000);

  try {
    const headers: Record<string, string> = {
      ...(options.headers || {}),
      'X-SBU-Client': 'sbu-webui',
    };
    if (token.trim() !== '') {
      headers.Authorization = 'Bearer ' + token;
    }
    let body: BodyInit | undefined;
    if (options.upload !== undefined) {
      body = options.upload;
    } else if (options.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify(options.body);
    }
    if (options.revision) {
      headers['If-Match'] = JSON.stringify(options.revision);
    }

    const response = await fetch(path, {
      method: options.method || 'GET',
      body,
      headers,
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
      signal: controller.signal
    });

    if (epoch !== generation || controller.signal.aborted) {
      throw new DOMException('会话已结束', 'AbortError');
    }
    if (response.status === 401) {
      if (!options.skipUnauthorized) {
        unauthorized();
        throw new ApiError('管理凭据已失效，请重新连接', 'UNAUTHORIZED', 401);
      }
      throw new ApiError('管理 Token 不正确，请检查后重试', 'UNAUTHORIZED', 401);
    }
    if (!response.ok) {
      const data = await response.json().catch(() => null) as { error?: { message?: string; code?: string } } | null;
      if (epoch !== generation || controller.signal.aborted) {
        throw new DOMException('请求已取消', 'AbortError');
      }
      const rawMessage = data?.error?.message || `请求失败：HTTP ${response.status}`;
      throw new ApiError(
        humanizeErrorMessage(rawMessage),
        data?.error?.code || '',
        response.status
      );
    }

    const result = response.status === 204
      ? null
      : options.binary
        ? await response.blob()
        : await response.json();

    if (epoch !== generation || controller.signal.aborted) {
      throw new DOMException('请求已取消', 'AbortError');
    }
    return {
      data: result as T,
      etag: parseEtag(response.headers.get('ETag')),
    };
  } catch (error) {
    if (error instanceof TypeError) {
      throw new ApiError(
        '网络请求失败。若正在修改数据或发送动作，请先刷新状态确认结果，再决定是否重试。',
        'TRANSPORT_ERROR'
      );
    }
    throw error;
  } finally {
    clearTimeout(timeout);
    pending.delete(controller);
    options.signal?.removeEventListener('abort', abort);
  }
}

export async function request<T = unknown>(path: string, options: RequestOptions = {}): Promise<T> {
  const { data } = await requestWithMeta<T>(path, options);
  return data;
}

export function scopedClient(signal?: AbortSignal) {
  return <T = unknown>(path: string, options: RequestOptions = {}): Promise<T> =>
    request<T>('/api/v1/' + path, { ...options, signal });
}
