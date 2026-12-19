import { scopedClient } from '@/api/client';
import type {
  ConfigSectionPatch,
  ConfigValidateResult,
  Document,
  SecretCreateResult,
  SettingsDocument,
} from '@/types/api';

export function configurationAPI(signal?: AbortSignal) {
  const call = scopedClient(signal);
  return {
    document: () => call<Document>('config'),
    validate: (text: string) => call<ConfigValidateResult>('config/validate', { method: 'POST', body: { text } }),
    save: (text: string, revision: string) =>
      call<{ document: Document; restart_required: boolean }>('config', { method: 'PUT', revision, body: { text } }),
    secret: (name: string, value: string) =>
      call<SecretCreateResult>('secrets', { method: 'POST', body: { name, value } }),
    settings: () => call<SettingsDocument>('config/sections'),
    saveSections: (sections: ConfigSectionPatch, revision: string) =>
      call<SettingsDocument>('config/sections', { method: 'PATCH', revision, body: sections }),
  };
}
