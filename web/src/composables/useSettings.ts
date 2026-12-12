import { reactive } from 'vue';
import { configurationAPI } from '@/features/config/api';
import { clone, json } from '@/utils/format';
import type { AppContext, Configuration, ConfigurationSections } from '@/types/api';
import type { usePage } from './usePage';

export type SectionKey = keyof ConfigurationSections;

// Each editor retains the exact configuration revision it loaded. Another tab
// saving any section invalidates it; drafts are never silently rebased.
export function useSettings<K extends SectionKey>(
  context: AppContext,
  view: ReturnType<typeof usePage>,
  section: K,
  options: {
    validate?: (draft: NonNullable<ConfigurationSections[K]>, config: Configuration) => Promise<void> | void;
    onLoad?: (config: Configuration) => Promise<void> | void;
  } = {}
) {
  const api = configurationAPI(view.signal);
  const collection = ['nodes', 'connections', 'routes', 'commands', 'tasks'].includes(section);

  const state = reactive<{
    config: Partial<Configuration>;
    draft: NonNullable<ConfigurationSections[K]> | null;
    original: string;
    revision: string;
    selected: number;
    persisted: boolean[];
  }>({
    config: {},
    draft: null,
    original: '',
    revision: '',
    selected: -1,
    persisted: [],
  });

  function receive(result: { config: Configuration; revision: string; restart_required: boolean }) {
    state.config = result.config;
    state.revision = result.revision;
    const rawSection = result.config[section];
    const nextDraft = clone((rawSection ?? (collection ? [] : {})) as NonNullable<ConfigurationSections[K]>);
    state.draft = nextDraft as typeof state.draft;
    state.original = json(nextDraft);
    state.persisted = collection && Array.isArray(nextDraft) ? nextDraft.map(() => true) : [];
    context.state.restartRequired = result.restart_required;
  }

  const dirty = () => state.draft !== null && json(state.draft) !== state.original;

  async function load(): Promise<boolean> {
    if (dirty() && !confirm('重新读取将丢弃此页面的配置草稿。继续？')) return false;
    const result = await api.settings();
    receive(result);
    state.selected = -1;
    await options.onLoad?.(state.config as Configuration);
    return true;
  }

  async function save(): Promise<void> {
    if (state.draft === null) return;
    // Feature-specific validation reports field mistakes before the request;
    // Core still validates the complete configuration and its references.
    await options.validate?.(state.draft as NonNullable<ConfigurationSections[K]>, state.config as Configuration);
    const result = await api.saveSections(
      { [section]: clone(state.draft) },
      state.revision
    );
    receive(result);
    view.notify(result.restart_required ? '已保存并备份，等待宿主重启后生效。' : '已保存，配置与当前运行配置一致。');
  }

  return { state, dirty, load, save };
}
