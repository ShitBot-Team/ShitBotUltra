<script setup lang="ts">
import { computed, ref } from 'vue';
import UiBadge from './UiBadge.vue';
import UiConfirmModal from './UiConfirmModal.vue';
import { downloadJSON } from '@/utils/format';

const props = withDefaults(
  defineProps<{
    section: string;
    revision: string;
    dirty: boolean;
    draft: unknown;
    saveLabel?: string;
    saveHint?: string;
    floatingLabel?: string;
    showDiscard?: boolean;
    busy?: boolean;
  }>(),
  {
    saveLabel: '保存配置',
    saveHint: '保存后立即热更新生效。',
    floatingLabel: '当前页面有未保存的修改',
    showDiscard: true,
    busy: false,
  }
);

const emit = defineEmits<{
  save: [];
  reload: [];
}>();

const confirmDiscardOpen = ref(false);
const canSave = computed(() => !!props.revision && props.dirty && !props.busy);

function requestReload() {
  if (props.dirty) {
    confirmDiscardOpen.value = true;
    return;
  }
  emit('reload');
}

function confirmReload() {
  confirmDiscardOpen.value = false;
  emit('reload');
}
</script>

<template>
  <div class="actions">
    <button
      type="button"
      class="primary"
      :disabled="!canSave"
      @click="emit('save')"
    >
      {{ busy ? '正在保存…' : saveLabel }}
    </button>
    <details class="settings-extras">
      <summary>更多操作</summary>
      <div class="actions">
        <button type="button" :disabled="busy" @click="requestReload">重新读取</button>
        <button
          type="button"
          :disabled="draft === null || draft === undefined"
          @click="downloadJSON(`${section}-draft.json`, draft)"
        >导出草稿</button>
      </div>
    </details>
    <UiBadge v-if="dirty" tone="warning">有未保存的修改</UiBadge>
    <UiBadge v-else>已与文件同步</UiBadge>
    <p class="muted">{{ saveHint }}</p>
  </div>

  <Teleport to="body">
    <div v-if="dirty" class="floating-save-bar" role="region" aria-label="未保存修改操作栏">
      <div class="floating-save-info">
        <UiBadge tone="warning">未保存</UiBadge>
        <span>{{ floatingLabel }}</span>
        <small class="muted">{{ saveHint }}</small>
      </div>
      <div class="floating-save-actions">
        <button v-if="showDiscard" type="button" :disabled="busy" @click="requestReload">
          放弃修改
        </button>
        <button type="button" class="primary" :disabled="!canSave" @click="emit('save')">
          {{ busy ? '正在保存…' : saveLabel }}
        </button>
      </div>
    </div>
  </Teleport>

  <UiConfirmModal
    v-if="confirmDiscardOpen"
    title="放弃未保存的修改？"
    message="重新读取将丢弃当前分区的未保存草稿并恢复为已保存配置。确定继续吗？"
    confirm-label="放弃修改"
    cancel-label="继续编辑"
    :danger="true"
    @confirm="confirmReload"
    @cancel="confirmDiscardOpen = false"
  />
</template>
