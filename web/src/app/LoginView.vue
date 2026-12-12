<script setup lang="ts">
import { reactive } from 'vue';
import AppIcon from '@/components/AppIcon.vue';
import UiField from '@/components/UiField.vue';
import { useTheme } from '@/composables/useTheme';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const theme = useTheme();
const form = reactive({
  credential: '',
  busy: false,
  error: '',
});

async function login() {
  if (form.busy || !form.credential.trim()) return;
  form.busy = true;
  form.error = '';
  try {
    await props.context.login(form.credential);
  } catch (error) {
    const err = error as { name?: string; message?: string };
    form.error = err.name === 'AbortError' ? '连接超时，请检查 Core 地址。' : err.message || '连接失败';
  } finally {
    form.credential = '';
    form.busy = false;
  }
}
</script>

<template>
  <main class="login-layout">
    <button
      class="icon-button login-theme"
      type="button"
      :aria-label="theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题'"
      :title="theme.state.value === 'dark' ? '切换浅色主题' : '切换深色主题'"
      @click="theme.toggle"
    >
      <AppIcon :name="theme.state.value === 'dark' ? 'sun' : 'moon'" />
    </button>

    <div class="login-story">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <img src="/logo.png" alt="" width="28" height="28">
        </span>
        <span>ShitBotUltra</span>
      </div>
      <span class="eyebrow">YOUR SERVER WORKSPACE</span>
      <h1>连接每个世界，<br><em>管理每一份可能。</em></h1>
      <p class="muted">把 Minecraft、机器人与玩家放在一起，让日常管理更有条理。</p>
      <div class="login-features">
        <div class="login-feature">
          <AppIcon name="server" :size="17" />
          <span>统一管理游戏节点与群服消息</span>
        </div>
        <div class="login-feature">
          <AppIcon name="plug" :size="17" />
          <span>连接 OneBot 与 QQ 官方机器人</span>
        </div>
        <div class="login-feature">
          <AppIcon name="shield" :size="17" />
          <span>管理玩家绑定、白名单与本地扩展</span>
        </div>
      </div>
    </div>

    <form class="login-card" :aria-busy="form.busy" @submit.prevent="login">
      <div class="login-card-icon" aria-hidden="true">
        <AppIcon name="terminal" />
      </div>
      <h2>欢迎回到控制台</h2>
      <p class="muted">使用管理凭据连接当前 Core 实例。</p>
      <fieldset class="page-fields" :disabled="form.busy">
        <UiField
          id="login-token"
          label="管理 Token"
          v-model="form.credential"
          type="password"
          placeholder="默认 Token：admin123（或粘贴已修改的 Token）"
          autocomplete="off"
          :required="true"
          :autofocus="true"
        />
        <button type="submit" class="primary" :disabled="!form.credential.trim() || form.busy">
          <span>{{ form.busy ? '正在连接…' : '进入控制台' }}</span>
          <AppIcon v-if="!form.busy" name="arrow" :size="18" />
        </button>
      </fieldset>
      <p v-if="form.error" class="notice error" role="alert">{{ form.error }}</p>
      <div class="login-note">
        <p class="muted">首次启动默认管理 Token 为 <code>admin123</code>，可在 <code>secrets/admin.token</code> 查看。</p>
        <p class="muted">首次进入 WebUI 或开放公网监听时将要求修改默认 Token；凭据仅保留在页面内存中。</p>
      </div>
      <footer>ShitBot-Team and contributors · AGPL-3.0-only</footer>
    </form>
  </main>
</template>
