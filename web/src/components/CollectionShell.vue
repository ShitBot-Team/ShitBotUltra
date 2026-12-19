<script setup lang="ts" generic="T extends Record<string, any>">
import { computed, reactive, type UnwrapRef } from 'vue';
import AppIcon from './AppIcon.vue';
import PageShell from './PageShell.vue';
import SettingsToolbar from './SettingsToolbar.vue';
import UiCard from './UiCard.vue';
import UiEmpty from './UiEmpty.vue';
import UiField from './UiField.vue';
import UiModal from './UiModal.vue';
import UiTable from './UiTable.vue';
import { usePage } from '@/composables/usePage';
import { useSettings } from '@/composables/useSettings';
import { configurationAPI } from '@/features/config/api';
import { clone } from '@/utils/format';
import { resolveInlineSecret } from '@/utils/secret';
import type { AppContext, Configuration } from '@/types/api';

type CollectionSection = 'nodes' | 'connections' | 'routes' | 'commands' | 'tasks';

const props = defineProps<{
  context: AppContext;
  section: CollectionSection;
  title: string;
  singular: string;
  hint: string;
  headers: string[];
  modalSize?: '' | 'sm' | 'lg';
  create: (config: Partial<Configuration>, context: AppContext) => T;
  validate?: (draft: T[], config: Partial<Configuration>) => Promise<void> | void;
  onLoad?: (config: Configuration) => Promise<void> | void;
}>();

const view = usePage(props.context, {
  load: async () => {
    await settings.load();
  },
  dirty: () => settings.dirty(),
});

const configApi = configurationAPI(view.signal);

const settings = useSettings(props.context, view, props.section, {
  validate: props.validate as (draft: unknown, config: Configuration) => Promise<void> | void,
  onLoad: props.onLoad,
});

interface ModalState {
  mode: 'create' | 'edit';
  index: number;
  persisted: boolean;
  draft: T;
  busy: boolean;
  error: string;
}

const local = reactive<{
  search: string;
  modal: ModalState | null;
}>({
  search: '',
  modal: null,
});

const draftList = computed(() => (settings.state.draft ?? []) as unknown as T[]);

const filteredItems = computed(() => {
  const query = local.search.trim().toLocaleLowerCase();
  return draftList.value
    .map((record, index) => ({ record, index }))
    .filter(({ record }) => !query || JSON.stringify(record).toLocaleLowerCase().includes(query));
});

function openCreate() {
  const candidate = {
    ...props.context.state,
    ...settings.state.config,
    [props.section]: settings.state.draft,
  } as Partial<Configuration>;
  local.modal = {
    mode: 'create',
    index: -1,
    persisted: false,
    draft: clone(props.create(candidate, props.context)) as UnwrapRef<T>,
    busy: false,
    error: '',
  };
}

function openEdit(index: number) {
  local.modal = {
    mode: 'edit',
    index,
    persisted: !!settings.state.persisted[index],
    draft: clone(draftList.value[index]) as UnwrapRef<T>,
    busy: false,
    error: '',
  };
}

function clearModalError() {
  if (local.modal) local.modal.error = '';
}

function requestRemoveFromEditor() {
  const dialog = local.modal;
  if (!dialog || dialog.mode !== 'edit' || dialog.busy) return;
  if (!confirm(`移除此${props.singular}？尚未保存的表单内容会丢弃。`)) return;
  local.modal = null;
  void removeRow(dialog.index);
}

async function removeRow(index: number) {
  await view.run(async () => {
    const prevDraft = clone(settings.state.draft);
    const prevPersisted = [...settings.state.persisted];
    const current = [...draftList.value];
    current.splice(index, 1);
    (settings.state.draft as unknown) = current;
    settings.state.persisted.splice(index, 1);
    try {
      await props.validate?.(current, settings.state.config);
      const ok = await settings.save();
      if (ok && props.onLoad) {
        await props.onLoad(settings.state.config as Configuration);
      }
    } catch (error) {
      const msg = error instanceof Error ? error.message : String(error);
      if (!confirm(`直接保存失败（${msg}），是否仅保留在待保存草稿中？`)) {
        settings.state.draft = prevDraft;
        settings.state.persisted = prevPersisted;
      }
    }
  });
}

async function commitModal(persistNow: boolean) {
  const dlg = local.modal;
  if (!dlg || dlg.busy) return;
  dlg.busy = true;
  dlg.error = '';
  const prevDraft = clone(settings.state.draft);
  const prevPersisted = [...settings.state.persisted];

  try {
    const prepared = await resolveInlineSecret(configApi, dlg.draft as Record<string, unknown>, props.section) as unknown as T;
    const nextDraft = clone(draftList.value);
    const nextPersisted = [...settings.state.persisted];
    if (dlg.mode === 'create') {
      nextDraft.push(prepared);
      nextPersisted.push(false);
    } else {
      nextDraft[dlg.index] = prepared;
    }
    await props.validate?.(nextDraft, settings.state.config);
    (settings.state.draft as unknown) = nextDraft;
    settings.state.persisted = nextPersisted;
    if (persistNow) {
      await settings.save();
      if (props.onLoad) await props.onLoad(settings.state.config as Configuration);
    } else {
      view.notify(`已将 ${props.singular} 暂存到草稿，点击上方“保存此分区”后立即热更新生效。`);
    }
    local.modal = null;
  } catch (error) {
    settings.state.draft = prevDraft;
    settings.state.persisted = prevPersisted;
    dlg.error = error instanceof Error ? error.message : '保存失败，请检查表单内容';
  } finally {
    if (local.modal === dlg) dlg.busy = false;
  }
}

function handleSave() {
  view.run(async () => {
    const ok = await settings.save();
    if (ok && props.onLoad) {
      await props.onLoad(settings.state.config as Configuration);
    }
  });
}

function handleReload() {
  view.run(() => settings.load());
}
</script>

<template>
  <PageShell :task="view.task">
    <p v-if="settings.state.draft === null" class="muted">正在读取配置…</p>
    <template v-else>
      <UiCard :title="title">
        <p class="muted">{{ hint }}</p>
        <div v-if="draftList.length" class="panel-toolbar">
          <UiField
            :label="`搜索${singular}`"
            v-model="local.search"
            type="search"
            placeholder="按名称、ID 或配置内容搜索"
          />
          <div class="actions">
            <span class="panel-meta">
              {{ local.search.trim() ? `${filteredItems.length} / ${draftList.length} 条记录` : `共 ${draftList.length} 条记录` }}
            </span>
            <button type="button" class="primary" @click="openCreate">
              <AppIcon name="add" :size="16" />
              新建{{ singular }}
            </button>
          </div>
        </div>

        <div v-if="settings.dirty()" class="collection-toolbar">
          <SettingsToolbar
            :section="section"
            :revision="settings.state.revision"
            :dirty="settings.dirty()"
            :draft="settings.state.draft"
            @save="handleSave"
            @reload="handleReload"
          />
        </div>

        <UiTable
          v-if="draftList.length"
          :headers="[...headers, '操作']"
          :has-rows="filteredItems.length > 0"
          no-data="没有匹配的记录，请调整搜索条件。"
        >
          <tr v-for="{ record, index } in filteredItems" :key="index">
            <slot name="cells" :record="record" :index="index" />
            <td>
              <div class="actions">
                <button type="button" @click="openEdit(index)">
                  编辑
                </button>
              </div>
            </td>
          </tr>
        </UiTable>

        <UiEmpty
          v-else
          :title="`还没有${singular}`"
          :text="`添加第一条记录后，就能在这里搜索和编辑。`"
        >
          <template #action>
            <button type="button" class="primary" @click="openCreate">
              <AppIcon name="add" :size="16" />
              新建{{ singular }}
            </button>
          </template>
        </UiEmpty>
      </UiCard>

      <slot name="extra" :context="context" :view="view" :draft="draftList" :config="settings.state.config" />

      <UiModal
        v-if="local.modal"
        :title="`${local.modal.mode === 'create' ? '新建' : '编辑'}${singular}`"
        :subtitle="local.modal.persisted ? '已有标识保持稳定；保存修改后立即热更新生效并持久化至缓存与数据库。' : '填写配置并保存后立即热更新生效；若需要跨分区联动配置，可先暂存草稿。'"
        :size="modalSize"
        :busy="local.modal.busy"
        :error="local.modal.error"
        @close="local.modal = null"
      >
        <slot
          name="modal"
          :draft="local.modal.draft"
          :config="settings.state.config"
          :persisted="local.modal.persisted"
          :mode="local.modal.mode"
          :clear-error="clearModalError"
        />
        <template #footer>
          <button v-if="local.modal.mode === 'edit'" type="button" class="danger"
                  :disabled="local.modal.busy" @click="requestRemoveFromEditor">移除</button>
          <button type="button" :disabled="local.modal.busy" @click="local.modal = null">取消</button>
          <button type="button" :disabled="local.modal.busy" @click="commitModal(false)">暂存草稿</button>
          <button type="button" class="primary" :disabled="local.modal.busy" @click="commitModal(true)">
            {{ local.modal.mode === 'create' ? `创建${singular}` : '保存修改' }}
          </button>
        </template>
      </UiModal>
    </template>
  </PageShell>
</template>
