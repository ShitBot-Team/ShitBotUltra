import { onBeforeUnmount, reactive, watch } from 'vue';
import { askConfirm } from '@/composables/useConfirm';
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
  const collection = ['nodes', 'connections', 'routes', 'commands', 'tasks', 'server_groups'].includes(section);
  let saving = false;
  let sawEventDuringSave = false;
  let ignoreNextOwnEvent = false;
  let ownSaveTimer: ReturnType<typeof setTimeout> | undefined;

  onBeforeUnmount(() => {
    if (ownSaveTimer !== undefined) {
      clearTimeout(ownSaveTimer);
      ownSaveTimer = undefined;
    }
  });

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

  async function load(skipConfirm = false): Promise<boolean> {
    if (!skipConfirm && dirty() && !(await askConfirm({
      title: '放弃未保存的修改？',
      message: '重新读取将丢弃当前分区的配置草稿并恢复为已保存内容。确定继续吗？',
      confirmLabel: '放弃修改',
      cancelLabel: '继续编辑',
      danger: true,
    }))) return false;
    const result = await api.settings();
    receive(result);
    state.selected = -1;
    await options.onLoad?.(state.config as Configuration);
    return true;
  }

  async function save(): Promise<boolean> {
    if (state.draft === null) return false;
    saving = true;
    sawEventDuringSave = false;
    ignoreNextOwnEvent = false;
    if (ownSaveTimer !== undefined) {
      clearTimeout(ownSaveTimer);
      ownSaveTimer = undefined;
    }
    try {
      // Feature-specific validation reports field mistakes before the request;
      // Core still validates the complete configuration and its references.
      await options.validate?.(state.draft as NonNullable<ConfigurationSections[K]>, state.config as Configuration);
      const result = await api.saveSections(
        { [section]: clone(state.draft) },
        state.revision
      );
      receive(result);
      if (!sawEventDuringSave) {
        ignoreNextOwnEvent = true;
        ownSaveTimer = setTimeout(() => {
          ignoreNextOwnEvent = false;
          ownSaveTimer = undefined;
        }, 3000);
      }
      view.notify(
        result.restart_required
          ? '已保存并备份，HTTP 监听或数据库存储配置已变更，需重启 Core 服务端切换底层连接。'
          : '已保存，配置已立即热更新生效并持久化至缓存与数据库。'
      );
      return true;
    } finally {
      saving = false;
    }
  }

  watch(
    () => context.state.configVersion,
    async (next, prev) => {
      if (!next || next === prev) return;
      if (saving) {
        sawEventDuringSave = true;
        return;
      }
      if (ignoreNextOwnEvent) {
        ignoreNextOwnEvent = false;
        if (ownSaveTimer !== undefined) {
          clearTimeout(ownSaveTimer);
          ownSaveTimer = undefined;
        }
        return;
      }
      if (state.draft === null || dirty() || view.task.busy) return;
      try {
        const result = await api.settings();
        if (dirty() || view.signal.aborted) return;
        receive(result);
        await options.onLoad?.(state.config as Configuration);
      } catch {
        // Leave the active form untouched if a background sync fails.
      }
    }
  );

  return { state, dirty, load, save };
}
