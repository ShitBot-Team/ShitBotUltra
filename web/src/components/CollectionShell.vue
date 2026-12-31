<script setup lang="ts" generic="T extends Record<string, any>">
import { computed, reactive, ref, type UnwrapRef } from 'vue';
import AppIcon from './AppIcon.vue';
import PageShell from './PageShell.vue';
import SettingsToolbar from './SettingsToolbar.vue';
import UiBadge from './UiBadge.vue';
import UiCard from './UiCard.vue';
import UiConfirmModal from './UiConfirmModal.vue';
import UiEmpty from './UiEmpty.vue';
import UiField from './UiField.vue';
import UiModal from './UiModal.vue';
import UiTable from './UiTable.vue';
import { usePage } from '@/composables/usePage';
import { useSettings } from '@/composables/useSettings';
import { configurationAPI } from '@/features/config/api';
import { clone } from '@/utils/format';
import { resolveInlineSecretWithMeta, type CreatedSecretMeta } from '@/utils/secret';
import type { AppContext, Configuration } from '@/types/api';

type CollectionSection = 'nodes' | 'connections' | 'routes' | 'commands' | 'tasks';

const props = withDefaults(
  defineProps<{
    context: AppContext;
    section: CollectionSection;
    title: string;
    singular: string;
    hint: string;
    headers: string[];
    modalSize?: '' | 'sm' | 'lg';
    allowDraft?: boolean;
    create: (config: Partial<Configuration>, context: AppContext) => T;
    validate?: (draft: T[], config: Partial<Configuration>) => Promise<void> | void;
    onLoad?: (config: Configuration) => Promise<void> | void;
  }>(),
  {
    modalSize: '',
    allowDraft: false,
  }
);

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
  initialSnapshot: string;
  busy: boolean;
  error: string;
}

interface SecretRevealState extends CreatedSecretMeta {
  ownerId: string;
  copied: boolean;
}

const local = reactive<{
  search: string;
  modal: ModalState | null;
  confirmDelete: { index: number; label: string; persisted: boolean } | null;
  confirmDiscard: boolean;
  secretReveal: SecretRevealState | null;
}>({
  search: '',
  modal: null,
  confirmDelete: null,
  confirmDiscard: false,
  secretReveal: null,
});

const fallbackSaveError = ref<{ message: string; prevDraft: unknown; prevPersisted: boolean[] } | null>(null);

const draftList = computed(() => (settings.state.draft ?? []) as unknown as T[]);

const filteredItems = computed(() => {
  const query = local.search.trim().toLocaleLowerCase();
  return draftList.value
    .map((record, index) => ({ record, index }))
    .filter(({ record }) => !query || JSON.stringify(record).toLocaleLowerCase().includes(query));
});

function recordLabel(record: T | undefined, index: number): string {
  if (!record) return `#${index + 1}`;
  return String(record.id || record.name || `#${index + 1}`);
}

function isModalDirty(): boolean {
  if (!local.modal) return false;
  return JSON.stringify(local.modal.draft) !== local.modal.initialSnapshot;
}

function openCreate() {
  const candidate = {
    ...props.context.state,
    ...settings.state.config,
    [props.section]: settings.state.draft,
  } as Partial<Configuration>;
  const initial = clone(props.create(candidate, props.context));
  local.modal = {
    mode: 'create',
    index: -1,
    persisted: false,
    draft: initial as UnwrapRef<T>,
    initialSnapshot: JSON.stringify(initial),
    busy: false,
    error: '',
  };
}

function openEdit(index: number) {
  const initial = clone(draftList.value[index]);
  local.modal = {
    mode: 'edit',
    index,
    persisted: !!settings.state.persisted[index],
    draft: initial as UnwrapRef<T>,
    initialSnapshot: JSON.stringify(initial),
    busy: false,
    error: '',
  };
}

function clearModalError() {
  if (local.modal) local.modal.error = '';
}

function requestCloseModal() {
  const dlg = local.modal;
  if (!dlg || dlg.busy) return;
  if (isModalDirty()) {
    local.confirmDiscard = true;
    return;
  }
  local.modal = null;
}

function confirmDiscardModal() {
  local.confirmDiscard = false;
  local.modal = null;
}

function requestRemoveFromEditor() {
  const dialog = local.modal;
  if (!dialog || dialog.mode !== 'edit' || dialog.busy) return;
  local.confirmDelete = {
    index: dialog.index,
    label: recordLabel(draftList.value[dialog.index], dialog.index),
    persisted: dialog.persisted,
  };
}

async function confirmRemoveRow() {
  const target = local.confirmDelete;
  if (!target) return;
  local.confirmDelete = null;
  local.modal = null;
  await removeRow(target.index);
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
      if (props.allowDraft) {
        fallbackSaveError.value = { message: msg, prevDraft, prevPersisted };
      } else {
        settings.state.draft = prevDraft;
        settings.state.persisted = prevPersisted;
        throw error;
      }
    }
  });
}

function rollbackFallbackDraft() {
  if (!fallbackSaveError.value) return;
  settings.state.draft = fallbackSaveError.value.prevDraft as typeof settings.state.draft;
  settings.state.persisted = fallbackSaveError.value.prevPersisted;
  fallbackSaveError.value = null;
}

function keepFallbackDraft() {
  fallbackSaveError.value = null;
  view.notify('已保留在待保存草稿中，请调整相关记录后统一点击“保存配置”。');
}

async function commitModal(persistNow: boolean) {
  const dlg = local.modal;
  if (!dlg || dlg.busy) return;
  dlg.busy = true;
  dlg.error = '';
  const prevDraft = clone(settings.state.draft);
  const prevPersisted = [...settings.state.persisted];

  try {
    const { record: prepared, created } = await resolveInlineSecretWithMeta(
      configApi,
      dlg.draft as Record<string, unknown>,
      props.section
    );
    const nextDraft = clone(draftList.value);
    const nextPersisted = [...settings.state.persisted];
    if (dlg.mode === 'create') {
      nextDraft.push(prepared as unknown as T);
      nextPersisted.push(false);
    } else {
      nextDraft[dlg.index] = prepared as unknown as T;
    }
    await props.validate?.(nextDraft, settings.state.config);
    (settings.state.draft as unknown) = nextDraft;
    settings.state.persisted = nextPersisted;
    if (persistNow) {
      await settings.save();
      if (props.onLoad) await props.onLoad(settings.state.config as Configuration);
    } else {
      view.notify(`已将 ${props.singular} 暂存到草稿，调整完成后点击“保存配置”统一生效。`);
    }
    const ownerId = String(prepared.id || prepared.name || props.singular);
    local.modal = null;
    if (created && created.generated && created.value) {
      local.secretReveal = {
        ...created,
        ownerId,
        copied: false,
      };
    }
  } catch (error) {
    settings.state.draft = prevDraft;
    settings.state.persisted = prevPersisted;
    dlg.error = error instanceof Error ? error.message : '保存失败，请检查表单内容';
  } finally {
    if (local.modal === dlg) dlg.busy = false;
  }
}

async function copyRevealedSecret() {
  if (!local.secretReveal?.value) return;
  try {
    await navigator.clipboard?.writeText(local.secretReveal.value);
    local.secretReveal.copied = true;
  } catch {
    local.secretReveal.copied = false;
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
  view.run(() => settings.load(true));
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
            :busy="view.task.busy"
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
            <td class="cell-nowrap">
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
        :subtitle="local.modal.persisted ? '已有标识保持稳定；保存修改后立即热更新生效并持久化。' : '填写配置并保存后立即热更新生效。'"
        :size="modalSize"
        :busy="local.modal.busy"
        :error="local.modal.error"
        @close="requestCloseModal"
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
          <button type="button" :disabled="local.modal.busy" @click="requestCloseModal">取消</button>
          <button
            v-if="allowDraft"
            type="button"
            title="仅暂存到当前页面草稿，适合同时调整多个记录后再统一保存"
            :disabled="local.modal.busy"
            @click="commitModal(false)"
          >
            稍后统一保存
          </button>
          <button type="button" class="primary" :disabled="local.modal.busy" @click="commitModal(true)">
            {{ local.modal.mode === 'create' ? `创建并生效` : '保存并生效' }}
          </button>
        </template>
      </UiModal>

      <UiConfirmModal
        v-if="local.confirmDelete"
        :title="`永久移除${singular}`"
        :message="local.confirmDelete.persisted
          ? `确认永久移除${singular}「${local.confirmDelete.label}」？移除后将立即保存生效并断开相关连接，此操作不可撤销。`
          : `确认从当前草稿移除${singular}「${local.confirmDelete.label}」？`"
        confirm-label="永久移除"
        cancel-label="保留"
        :danger="true"
        :busy="view.task.busy"
        @confirm="confirmRemoveRow"
        @cancel="local.confirmDelete = null"
      />

      <UiConfirmModal
        v-if="local.confirmDiscard"
        title="放弃未保存的编辑？"
        :message="`当前${singular}表单中有尚未保存的修改。确定放弃并关闭弹窗吗？`"
        confirm-label="放弃修改"
        cancel-label="继续编辑"
        :danger="true"
        @confirm="confirmDiscardModal"
        @cancel="local.confirmDiscard = false"
      />

      <UiConfirmModal
        v-if="fallbackSaveError"
        title="无法直接保存移除操作"
        :message="`直接保存失败：${fallbackSaveError.message}。是否仅在当前页面草稿中暂存此移除操作，方便继续调整其余记录后统一保存？`"
        confirm-label="暂存到草稿"
        cancel-label="撤销移除"
        @confirm="keepFallbackDraft"
        @cancel="rollbackFallbackDraft"
      />

      <UiModal
        v-if="local.secretReveal"
        title="已生成一次性随机密钥"
        :subtitle="`${singular}「${local.secretReveal.ownerId}」的密钥已生成并安全保存，请立即复制保存。`"
        size="sm"
        :dismissible="false"
      >
        <div class="secret-reveal-box">
          <div class="notice warning">
            <strong>请立即复制以下密钥</strong>
            <p>出于安全策略，关闭此窗口后将不再显示明文密钥。</p>
          </div>
          <div class="quickstart-kv-list">
            <div class="quickstart-kv-row">
              <span>凭据引用</span>
              <code>{{ local.secretReveal.reference }}</code>
            </div>
            <div class="quickstart-kv-row quickstart-token-highlight">
              <span>明文密钥</span>
              <code class="generated-password-code">{{ local.secretReveal.value }}</code>
              <button type="button" class="primary" @click="copyRevealedSecret">
                <AppIcon name="copy" :size="14" />
                {{ local.secretReveal.copied ? '已复制' : '复制密钥' }}
              </button>
            </div>
          </div>
        </div>
        <template #footer>
          <UiBadge v-if="local.secretReveal.copied" tone="success">已复制到剪贴板</UiBadge>
          <button type="button" class="primary" @click="local.secretReveal = null">
            我已保存，关闭
          </button>
        </template>
      </UiModal>
    </template>
  </PageShell>
</template>
