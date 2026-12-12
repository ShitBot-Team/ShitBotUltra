import { configurationAPI } from '@/features/config/api';
import { clone } from '@/utils/format';

export interface SecretDraftFields {
  id?: string;
  token?: string;
  _rawSecret?: string;
  _generateSecret?: boolean;
  _secretPreview?: string;
}

export function cleanDraftRecord<T extends object>(record: T): T {
  const copy = clone(record) as T & SecretDraftFields;
  delete copy._rawSecret;
  delete copy._generateSecret;
  delete copy._secretPreview;
  return copy;
}

export async function resolveInlineSecret<T extends SecretDraftFields>(
  api: ReturnType<typeof configurationAPI>,
  record: T,
  fallbackPrefix: string
): Promise<T> {
  if (!record._generateSecret && !record._rawSecret) return cleanDraftRecord(record);
  const raw = record._generateSecret ? '' : String(record._rawSecret || '').trim();
  if (!record._generateSecret && (raw.length < 32 || raw.length > 4096 || /[\r\n\0]/.test(raw))) {
    throw new Error('自定义密钥内容须为 32–4096 个字符，不能包含换行；也可留空使用随机生成，或直接填写 file:/env: 引用');
  }
  let base = String(record.id || fallbackPrefix || 'secret')
    .replace(/[^A-Za-z0-9_.-]/g, '-')
    .replace(/^\.+|\.+$/g, '');
  if (!base || /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(base.split('.')[0])) {
    base = fallbackPrefix + '-secret';
  }
  const candidate = base.slice(0, 56) + '.token';
  let result: { reference: string };
  try {
    result = await api.secret(candidate, raw);
  } catch (error) {
    const err = error as { code?: string };
    if (err.code !== 'REVISION_CONFLICT') throw error;
    const alt = `${base.slice(0, 44)}-${Date.now().toString(36)}.token`;
    result = await api.secret(alt, raw);
  }
  const clean = cleanDraftRecord(record);
  clean.token = result.reference;
  return clean;
}
