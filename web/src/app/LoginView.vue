<script setup lang="ts">
import { computed, reactive } from 'vue';
import AppIcon from '@/components/AppIcon.vue';
import UiField from '@/components/UiField.vue';
import { isLoopbackHost } from '@/composables/useSession';
import { useTheme } from '@/composables/useTheme';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const theme = useTheme();
const onLoopback = computed(() => isLoopbackHost());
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

async function retryLocalhost() {
  if (form.busy) return;
  form.busy = true;
  form.error = '';
  try {
    const ok = await props.context.autoConnectLocalhost();
    if (!ok && !props.context.state.autoConnectError) {
      form.error = '本机免 Token 直连未通过校验，请使用管理 Token 登录。';
    }
  } finally {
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
      <h1>ShitBotUltra 控制台</h1>
      <p class="muted">统一管理 Minecraft 服务器、机器人连接与玩家数据。</p>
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
          <span>本机（localhost）免 Token 直连，局域网与公网强制 Token 鉴权</span>
        </div>
      </div>
    </div>

    <form class="login-card" :aria-busy="form.busy" @submit.prevent="login">
      <div class="login-card-icon" aria-hidden="true">
        <AppIcon name="terminal" />
      </div>
      <h2>欢迎回到控制台</h2>
      <p class="muted">
        {{
          onLoopback
            ? '当前处于本机回环地址，可免 Token 直接进入；若已设置管理 Token 亦可输入连接。'
            : '当前通过非本机（局域网 / 公网）地址访问，必须输入自定义管理 Token。'
        }}
      </p>
      <fieldset class="page-fields" :disabled="form.busy">
        <UiField
          id="login-token"
          label="管理 Token"
          v-model="form.credential"
          type="password"
          placeholder="请输入自定义管理 Token（可在 secrets/admin.token 查看）"
          autocomplete="off"
          :required="true"
          :autofocus="true"
        />
        <button type="submit" class="primary" :disabled="!form.credential.trim() || form.busy">
          <span>{{ form.busy ? '正在连接…' : '进入控制台' }}</span>
          <AppIcon v-if="!form.busy" name="arrow" :size="18" />
        </button>
        <button
          v-if="onLoopback"
          type="button"
          class="login-local-button"
          :disabled="form.busy"
          @click="retryLocalhost"
        >
          本机（localhost）免 Token 直接进入
        </button>
      </fieldset>
      <p v-if="form.error || context.state.autoConnectError" class="notice error" role="alert">
        {{ form.error || context.state.autoConnectError }}
      </p>
      <div class="login-note">
        <p class="muted">本机回环访问（<code>localhost</code> / <code>127.0.0.1</code> / <code>[::1]</code>）默认免 Token 进入，无需在浏览器保存密码。</p>
        <p class="muted">开放局域网或公网监听前须先设置自定义管理 Token；远程连接每次刷新均需在页面内存重新验证，不写入本地存储。</p>
      </div>
      <footer>ShitBot-Team and contributors · AGPL-3.0-only</footer>
    </form>
  </main>
</template>
