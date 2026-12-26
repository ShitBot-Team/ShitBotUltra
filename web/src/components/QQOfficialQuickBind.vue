<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { coreAPI } from '@/api/core';
import AppIcon from '@/components/AppIcon.vue';
import UiBadge from '@/components/UiBadge.vue';
import { safeLink } from '@/utils/format';

const emit = defineEmits<{
  bound: [payload: { appId: string; secretReference: string }];
  error: [message: string];
}>();

const props = withDefaults(
  defineProps<{
    active?: boolean;
  }>(),
  {
    active: true,
  }
);

type BindPhase = 'idle' | 'starting' | 'pending' | 'created' | 'expired' | 'error';

const phase = ref<BindPhase>('idle');
const taskId = ref('');
const qrUrl = ref('');
const qrObjectUrl = ref('');
const message = ref('');
const copied = ref(false);
const boundAppId = ref('');
const boundSecretRef = ref('');

let generation = 0;
let pollTimer: number | null = null;
let abortController: AbortController | null = null;

const safeQrUrl = computed(() => safeLink(qrUrl.value));

const statusText = computed(() => {
  switch (phase.value) {
    case 'starting':
      return '正在向 QQ 开放平台请求扫码任务…';
    case 'pending':
      return '请使用手机 QQ 扫描二维码并确认授权';
    case 'created':
      return '扫码绑定成功，AppID 与 AppSecret 凭据引用已自动填入';
    case 'expired':
      return message.value || '二维码已过期，请点击重新生成';
    case 'error':
      return message.value || '扫码创建失败，可重试或切换手动填写';
    default:
      return '点击下方按钮生成扫码授权二维码';
  }
});

const statusTone = computed<'accent' | 'success' | 'warning' | 'danger' | ''>(() => {
  switch (phase.value) {
    case 'created':
      return 'success';
    case 'pending':
    case 'starting':
      return 'warning';
    case 'expired':
    case 'error':
      return 'danger';
    default:
      return '';
  }
});

function clearTimer() {
  if (pollTimer !== null) {
    window.clearTimeout(pollTimer);
    pollTimer = null;
  }
}

function revokeQrObjectUrl() {
  if (qrObjectUrl.value) {
    URL.revokeObjectURL(qrObjectUrl.value);
    qrObjectUrl.value = '';
  }
}

function cancelActiveTask() {
  const id = taskId.value;
  taskId.value = '';
  if (id) {
    void coreAPI().deleteQQOfficialBindTask(id).catch(() => {
      /* best-effort cleanup */
    });
  }
}

function cleanup() {
  generation++;
  clearTimer();
  abortController?.abort();
  abortController = null;
  revokeQrObjectUrl();
  cancelActiveTask();
}

function scheduleNextPoll(gen: number, seconds: number) {
  clearTimer();
  const waitMs = Math.max(2, Math.floor(seconds || 2)) * 1000;
  pollTimer = window.setTimeout(() => {
    void pollOnce(gen, seconds);
  }, waitMs);
}

async function pollOnce(gen: number, intervalSeconds: number) {
  if (gen !== generation || !taskId.value) return;
  const currentTaskId = taskId.value;
  try {
    const res = await coreAPI(abortController?.signal).pollQQOfficialBindTask(currentTaskId);
    if (gen !== generation) return;
    if (res.status === 'created') {
      const appId = res.app_id || '';
      const secretReference = res.secret_reference || '';
      boundAppId.value = appId;
      boundSecretRef.value = secretReference;
      taskId.value = '';
      revokeQrObjectUrl();
      phase.value = 'created';
      message.value = '';
      emit('bound', { appId, secretReference });
      return;
    }
    if (res.status === 'expired') {
      taskId.value = '';
      revokeQrObjectUrl();
      phase.value = 'expired';
      message.value = res.message || '二维码已过期，请重新生成';
      return;
    }
    if (res.status === 'error') {
      taskId.value = '';
      revokeQrObjectUrl();
      phase.value = 'error';
      message.value = res.message || '扫码绑定失败，请重试或改用手动填写';
      emit('error', message.value);
      return;
    }
    scheduleNextPoll(gen, intervalSeconds);
  } catch (err) {
    if (gen !== generation) return;
    const msg = err instanceof Error ? err.message : '轮询扫码状态失败，请重试';
    taskId.value = '';
    revokeQrObjectUrl();
    phase.value = 'error';
    message.value = msg;
    emit('error', msg);
  }
}

async function start() {
  cleanup();
  const gen = generation;
  abortController = new AbortController();
  const api = coreAPI(abortController.signal);
  phase.value = 'starting';
  qrUrl.value = '';
  message.value = '';
  boundAppId.value = '';
  boundSecretRef.value = '';
  try {
    const task = await api.createQQOfficialBindTask();
    if (gen !== generation) {
      void coreAPI().deleteQQOfficialBindTask(task.id).catch(() => {});
      return;
    }
    taskId.value = task.id;
    qrUrl.value = task.qrcode_url;
    const blob = await api.getQQOfficialBindQR(task.id);
    if (gen !== generation) return;
    revokeQrObjectUrl();
    qrObjectUrl.value = URL.createObjectURL(blob);
    phase.value = 'pending';
    scheduleNextPoll(gen, task.interval_seconds || 2);
  } catch (err) {
    if (gen !== generation) return;
    cancelActiveTask();
    revokeQrObjectUrl();
    phase.value = 'error';
    message.value = err instanceof Error ? err.message : '创建扫码任务失败，请稍后重试或改用手动填写';
    emit('error', message.value);
  }
}

async function copyUrl() {
  if (!safeQrUrl.value) return;
  try {
    await navigator.clipboard?.writeText(safeQrUrl.value);
    copied.value = true;
    window.setTimeout(() => {
      copied.value = false;
    }, 1800);
  } catch {
    /* ignore clipboard failure */
  }
}

onMounted(() => {
  if (props.active) {
    void start();
  }
});

onBeforeUnmount(() => {
  cleanup();
});
</script>

<template>
  <div class="qq-bind-panel">
    <div class="qq-bind-stage">
      <div class="qq-bind-qr-box">
        <img
          v-if="phase === 'pending' && qrObjectUrl"
          :src="qrObjectUrl"
          alt="QQ 官方机器人扫码一键创建二维码"
          class="qq-bind-qr-img"
        >
        <div v-else-if="phase === 'created'" class="qq-bind-result qq-bind-result-ok">
          <AppIcon name="check" :size="36" />
          <span>已绑定</span>
        </div>
        <div v-else-if="phase === 'starting'" class="qq-bind-result">
          <span class="muted">生成中…</span>
        </div>
        <div v-else class="qq-bind-result">
          <AppIcon name="shield" :size="30" />
          <span class="muted">{{ phase === 'expired' ? '已过期' : phase === 'error' ? '获取失败' : '待生成' }}</span>
        </div>
      </div>

      <div class="qq-bind-info">
        <div class="qq-bind-status-row">
          <UiBadge :tone="statusTone">
            {{ phase === 'created' ? '绑定成功' : phase === 'pending' ? '等待扫码' : phase === 'starting' ? '初始化' : phase === 'expired' ? '已过期' : phase === 'error' ? '失败' : '准备就绪' }}
          </UiBadge>
          <span class="muted">{{ statusText }}</span>
        </div>

        <div v-if="phase === 'created'" class="qq-bind-credentials">
          <div><span>AppID</span><code>{{ boundAppId }}</code></div>
          <div><span>AppSecret 凭据引用</span><code>{{ boundSecretRef }}</code></div>
        </div>

        <div class="actions">
          <button
            v-if="phase === 'idle' || phase === 'expired' || phase === 'error' || phase === 'created'"
            type="button"
            class="primary"
            @click="start"
          >
            <AppIcon name="refresh" :size="15" />
            {{ phase === 'created' ? '重新扫码更换' : '生成二维码' }}
          </button>
          <button v-else-if="phase === 'pending'" type="button" @click="start">
            <AppIcon name="refresh" :size="15" />
            刷新二维码
          </button>
          <button v-if="phase === 'pending' && safeQrUrl" type="button" @click="copyUrl">
            <AppIcon name="copy" :size="15" />
            {{ copied ? '已复制链接' : '复制授权链接' }}
          </button>
          <a
            v-if="phase === 'pending' && safeQrUrl"
            :href="safeQrUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="text-link"
          >
            在浏览器打开 ↗
          </a>
        </div>
      </div>
    </div>

    <div class="qq-bind-checklist">
      <strong>群全量消息与主动推送说明（一条龙核对）</strong>
      <ul>
        <li>Core 端已默认开启 <code>GROUP_AND_C2C_EVENT</code>（<code>intents: 33554432</code>），已内置解码全量群消息（<code>GROUP_MESSAGE_CREATE</code>）并支持主动推送。</li>
        <li>受腾讯开放平台隐私策略限制，暂无公开 API 可静默开启群权限。扫码绑定后请用群主账号在手机 QQ 完成：机器人资料页 → 添加到群聊 → 群设置 → 机器人设置 → 设为「获取群内全部消息」并开启「允许机器人主动在群聊内发言」。</li>
        <li>若后续连接提示 IP 限制，请前往 <a href="https://q.qq.com/" target="_blank" rel="noopener noreferrer">QQ 开放平台 ↗</a> 的「开发 → 开发设置 → IP 白名单」填入 Core 所在服务器的公网出口 IP。</li>
      </ul>
    </div>
  </div>
</template>
