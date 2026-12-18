export const json = (value: unknown): string => JSON.stringify(value, null, 2);

export const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value));

export const date = (value?: string | null): string =>
  !value || String(value).startsWith('0001-')
    ? '—'
    : new Date(value).toLocaleString('zh-CN');

export const duration = (seconds: number): string =>
  seconds < 3600
    ? `${Math.floor(seconds / 60)} 分钟`
    : `${(seconds / 3600).toFixed(1)} 小时`;

export const esc = encodeURIComponent;

export function formatVersion(value?: string | null): string {
  const trimmed = (value || '').trim();
  if (!trimmed) return '内置版本';
  if (/^[0-9a-f]{12,64}$/i.test(trimmed)) return '开发构建';
  return trimmed;
}

export function safeLink(value?: string | null): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    return ['https:', 'http:'].includes(url.protocol) ? url.href : undefined;
  } catch {
    return undefined;
  }
}

export function downloadJSON(name: string, data: unknown): void {
  const link = document.createElement('a');
  const url = URL.createObjectURL(new Blob([json(data)], { type: 'application/json' }));
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 5000);
}
