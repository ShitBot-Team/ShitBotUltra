<script setup lang="ts">
import type { PageTaskState } from '@/composables/usePage';

defineProps<{
  task: PageTaskState;
}>();
</script>

<template>
  <div class="page-content" :aria-busy="task.busy">
    <div
      v-if="task.message"
      :class="['notice', task.error && 'error']"
      :role="task.error ? 'alert' : 'status'"
    >
      {{ task.message }}
      <p v-if="task.code === 'REVISION_CONFLICT'">
        当前草稿已保留。请先复制需要保留的内容，再重新读取最新版本合并。
      </p>
      <p v-if="task.code === 'RESULT_UNKNOWN'">
        游戏端执行结果未知，请在服务器确认后再决定是否重试。
      </p>
    </div>
    <fieldset class="page-fields" :disabled="task.busy">
      <slot />
    </fieldset>
  </div>
</template>
