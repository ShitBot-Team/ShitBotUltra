<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { coreAPI } from '@/api/core';
import AppIcon from '@/components/AppIcon.vue';
import PageShell from '@/components/PageShell.vue';
import SettingsToolbar from '@/components/SettingsToolbar.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import UiPre from '@/components/UiPre.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { useSettings } from '@/composables/useSettings';
import { useTheme } from '@/composables/useTheme';
import { configurationAPI } from './api';
import type {
  AppContext,
  Configuration,
  DatabaseConfig,
  DatabaseStatus,
  NetworkAccessMode,
  NetworkAccessState,
  NetworkAccessUpdatePayload,
  PasswordResetConfig,
  SecretCreateResult,
} from '@/types/api';

interface SecretResponse extends SecretCreateResult {
  value?: string;
}

const props = defineProps<{
  context: AppContext;
}>();

type ConfigTab = 'network' | 'password_reset' | 'database' | 'secrets' | 'appearance' | 'yaml';
const activeTab = ref<ConfigTab>('network');
const configTabs: Array<{ id: ConfigTab; label: string }> = [
  { id: 'network', label: '网络监听与安全' },
  { id: 'password_reset', label: '密码重置与邮件' },
  { id: 'database', label: '数据库存储' },
  { id: 'secrets', label: '凭据管理' },
  { id: 'appearance', label: '外观显示' },
  { id: 'yaml', label: '配置原文' },
];

const theme = useTheme();

const s = reactive<{
  text: string;
  original: string;
  revision: string;
  secretName: string;
  secretValue: string;
  secret: SecretResponse | null;
  revealSecret: boolean;
  adminNewToken: string;
  revealAdminToken: boolean;
  latestAdminToken: string;
}>({
  text: '',
  original: '',
  revision: '',
  secretName: '',
  secretValue: '',
  secret: null,
  revealSecret: false,
  adminNewToken: '',
  revealAdminToken: false,
  latestAdminToken: '',
});

const networkAccess = ref<NetworkAccessState | null>(null);
const netRevision = ref('');
const netForm = reactive<{
  mode: NetworkAccessMode;
  listen: string;
  allowedHostsText: string;
  allowInsecureRemote: boolean;
  originalSignature: string;
}>({
  mode: 'loopback',
  listen: '127.0.0.1:17880',
  allowedHostsText: '',
  allowInsecureRemote: false,
  originalSignature: '',
});

const tokenModal = reactive<{
  open: boolean;
  targetMode: NetworkAccessMode;
  newToken: string;
  confirmToken: string;
  allowedHostsText: string;
  showAllowedHosts: boolean;
  allowInsecureRemote: boolean;
  reveal: boolean;
  busy: boolean;
  error: string;
}>({
  open: false,
  targetMode: 'lan',
  newToken: '',
  confirmToken: '',
  allowedHostsText: '',
  showAllowedHosts: false,
  allowInsecureRemote: false,
  reveal: false,
  busy: false,
  error: '',
});

const smtpSecretModal = reactive<{
  open: boolean;
  name: string;
  value: string;
  busy: boolean;
  error: string;
}>({
  open: false,
  name: 'mail.smtp',
  value: '',
  busy: false,
  error: '',
});

const smtpTestModal = reactive<{
  open: boolean;
  recipient: string;
  busy: boolean;
  error: string;
  result: string;
}>({
  open: false,
  recipient: '',
  busy: false,
  error: '',
  result: '',
});

const dbStatus = ref<DatabaseStatus | null>(null);
const dbTestResult = ref('');

const netSignature = () =>
  JSON.stringify({
    mode: netForm.mode,
    listen: netForm.listen.trim(),
    allowed: parseAllowedHosts(netForm.allowedHostsText),
    insecure: netForm.allowInsecureRemote,
  });

const networkDirty = computed(
  () => !!networkAccess.value && netSignature() !== netForm.originalSignature
);
const configDirty = computed(() => s.text !== s.original);
const isShortSecret = computed(
  () =>
    s.secretName.endsWith('.dsn') ||
    s.secretName.endsWith('.smtp') ||
    s.secretName.startsWith('smtp.')
);
const validSecretName = computed(
  () =>
    /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(s.secretName) &&
    !s.secretName.endsWith('.') &&
    !/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(s.secretName.split('.')[0])
);

const hasCustomAdminToken = computed(() =>
  Boolean(
    props.context.state.status.has_custom_admin_token ??
      networkAccess.value?.has_custom_admin_token
  )
);

const view = usePage(props.context, {
  load,
  dirty: () =>
    configDirty.value ||
    dbSettings.dirty() ||
    prSettings.dirty() ||
    networkDirty.value ||
    !!s.secretValue,
});

const api = configurationAPI(view.signal);
const core = coreAPI(view.signal);

const dbSettings = useSettings(props.context, view, 'database', {
  validate: (draft: DatabaseConfig) => {
    const d = (draft.driver || 'sqlite').toLowerCase();
    if (!['sqlite', 'mysql', 'postgres'].includes(d)) {
      throw new Error('不支持的数据库驱动类型');
    }
    if ((d === 'mysql' || d === 'postgres') && !draft.dsn?.trim()) {
      throw new Error('MySQL / PostgreSQL 需要填写连接串（或 file:/env: 引用）');
    }
  },
});

const prSettings = useSettings(props.context, view, 'password_reset', {
  onLoad: (config: Configuration) => {
    if (prSettings.state.draft && !prSettings.state.draft.smtp) {
      prSettings.state.draft.smtp = {
        enabled: false,
        host: '',
        port: 465,
        security: 'ssl',
        username: '',
        password: '',
        from_address: '',
        from_name: 'ShitBotUltra',
        recipient_domain: 'qq.com',
        allow_insecure_remote: false,
      };
    }
    void config;
  },
  validate: (draft: PasswordResetConfig) => {
    const cooldown = Number(draft.cooldown_seconds ?? 0);
    if (!Number.isFinite(cooldown) || cooldown < 0 || cooldown > 86400) {
      throw new Error('冷却时间须在 0 到 86400 秒之间');
    }
    const len = Number(draft.temporary_password_length ?? 12);
    if (len !== 0 && (!Number.isFinite(len) || len < 8 || len > 32)) {
      throw new Error('临时密码长度须在 8 到 32 位之间');
    }
    if (
      draft.enabled &&
      draft.execution_mode === 'command' &&
      (!draft.command_template?.includes('{player}') ||
        !draft.command_template?.includes('{password}'))
    ) {
      throw new Error('命令模式要求指令模板包含 {player} 与 {password} 占位符');
    }
    if (draft.smtp?.enabled) {
      if (!draft.smtp.host?.trim() || !draft.smtp.port || draft.smtp.port < 1 || draft.smtp.port > 65535) {
        throw new Error('启用 SMTP 时必须填写有效的服务器地址与端口（1–65535）');
      }
      if (!draft.smtp.from_address?.trim()) {
        throw new Error('启用 SMTP 时必须填写发件人邮箱地址');
      }
    }
    if (draft.smtp?.subject_template && /[\r\n\0]/.test(draft.smtp.subject_template)) {
      throw new Error('SMTP 邮件主题模板不能包含换行或空字符');
    }
  },
});

const configuredNodes = computed(() => prSettings.state.config.nodes || []);

function parseAllowedHosts(raw: string): string[] {
  return raw
    .split(/[\n,，\s]+/)
    .map(item => item.trim())
    .filter(Boolean);
}

function extractPort(listen: string): string {
  const idx = listen.lastIndexOf(':');
  if (idx >= 0) {
    const p = listen.slice(idx + 1).trim();
    if (/^\d+$/.test(p)) return p;
  }
  return '17880';
}

function isLoopbackAddr(listen: string): boolean {
  const trimmed = listen.trim().toLowerCase();
  return (
    trimmed.startsWith('127.') ||
    trimmed.startsWith('localhost:') ||
    trimmed.startsWith('[::1]:')
  );
}

function syncNetworkForm(data: NetworkAccessState, revision = '') {
  networkAccess.value = data;
  if (revision) netRevision.value = revision;
  netForm.mode = data.mode;
  netForm.listen = data.listen;
  netForm.allowedHostsText = (data.allowed_hosts || []).join(', ');
  netForm.allowInsecureRemote = !!data.allow_insecure_remote;
  netForm.originalSignature = netSignature();
}

function modeLabel(mode?: NetworkAccessMode | string): string {
  if (mode === 'lan') return '局域网 LAN';
  if (mode === 'public') return '公网 Public';
  return '仅本机 localhost';
}

async function reloadDoc() {
  const doc = await api.document();
  s.text = s.original = doc.text;
  s.revision = doc.revision;
}

async function refreshNetworkAccessState() {
  const net = await core.networkAccessWithRevision().catch(() => null);
  if (net) syncNetworkForm(net.data, net.revision);
}

async function load() {
  if (configDirty.value && !(await askConfirm({
    title: '重新读取配置？',
    message: '重新读取将丢弃当前未保存的 config.yaml 草稿。确定继续吗？',
    confirmLabel: '放弃草稿并读取',
    cancelLabel: '保留草稿',
    danger: true,
  }))) return;
  const [doc, status, net] = await Promise.all([
    api.document(),
    core.databaseStatus().catch(() => null),
    core.networkAccessWithRevision().catch(() => null),
  ]);
  s.text = s.original = doc.text;
  s.revision = doc.revision;
  dbStatus.value = status;
  if (net) syncNetworkForm(net.data, net.revision);
  await Promise.all([dbSettings.load(), prSettings.load()]);
}

function applyModeDraft(targetMode: NetworkAccessMode) {
  const port = extractPort(netForm.listen);
  netForm.mode = targetMode;
  if (targetMode === 'loopback') {
    if (!isLoopbackAddr(netForm.listen)) {
      netForm.listen = `127.0.0.1:${port}`;
    }
    netForm.allowInsecureRemote = false;
  } else {
    if (isLoopbackAddr(netForm.listen)) {
      netForm.listen = `0.0.0.0:${port}`;
    }
    if (targetMode === 'lan' && !networkAccess.value?.tls_configured) {
      netForm.allowInsecureRemote = true;
    }
  }
}

function selectNetworkMode(targetMode: NetworkAccessMode) {
  if ((targetMode === 'lan' || targetMode === 'public') && !hasCustomAdminToken.value) {
    tokenModal.targetMode = targetMode;
    tokenModal.newToken = '';
    tokenModal.confirmToken = '';
    tokenModal.allowedHostsText = netForm.allowedHostsText;
    tokenModal.showAllowedHosts = targetMode === 'public' && netForm.allowedHostsText.trim() === '';
    tokenModal.allowInsecureRemote =
      targetMode === 'lan' && !networkAccess.value?.tls_configured
        ? true
        : netForm.allowInsecureRemote;
    tokenModal.reveal = false;
    tokenModal.error = '';
    tokenModal.open = true;
    return;
  }
  applyModeDraft(targetMode);
}

function generateModalToken() {
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  tokenModal.newToken = hex;
  tokenModal.confirmToken = hex;
  tokenModal.reveal = true;
  tokenModal.error = '';
}

function cancelTokenModal() {
  if (tokenModal.busy) return;
  tokenModal.open = false;
  netForm.mode = networkAccess.value?.mode || 'loopback';
}

function buildNetworkPayload(
  mode: NetworkAccessMode,
  options: {
    newToken?: string;
    allowedHostsText?: string;
    allowInsecureRemote?: boolean;
  } = {}
): NetworkAccessUpdatePayload {
  const port = extractPort(netForm.listen);
  let listen = netForm.listen.trim();
  if (mode === 'loopback' && (!listen || !isLoopbackAddr(listen))) {
    listen = `127.0.0.1:${port}`;
  } else if ((mode === 'lan' || mode === 'public') && (!listen || isLoopbackAddr(listen))) {
    listen = `0.0.0.0:${port}`;
  }
  const hosts = parseAllowedHosts(options.allowedHostsText ?? netForm.allowedHostsText);
  const allowInsecure = options.allowInsecureRemote ?? netForm.allowInsecureRemote;
  const payload: NetworkAccessUpdatePayload = {
    mode,
    listen,
    allowed_hosts: hosts,
    allow_insecure_remote: mode === 'loopback' ? false : allowInsecure,
  };
  if (options.newToken) {
    payload.new_token = options.newToken;
  }
  return payload;
}

async function submitTokenModalAndSaveNetwork() {
  if (tokenModal.busy) return;
  const next = tokenModal.newToken.trim();
  const confirmNext = tokenModal.confirmToken.trim();
  if (next.length < 8 || next.length > 4096 || /[\r\n\0]/.test(next)) {
    tokenModal.error = '管理员 Token 长度须为 8 至 4096 字符，不能包含换行或空字符。';
    return;
  }
  if (next === 'admin123') {
    tokenModal.error = '开启局域网或公网访问不能继续使用默认值 admin123。';
    return;
  }
  if (next !== confirmNext) {
    tokenModal.error = '两次输入的管理员 Token 不一致。';
    return;
  }
  if (tokenModal.showAllowedHosts && parseAllowedHosts(tokenModal.allowedHostsText).length === 0) {
    tokenModal.error = '开启公网访问需要至少填写一个 allowed_hosts 条目（例如域名或公网 IP:端口）。';
    return;
  }
  tokenModal.busy = true;
  tokenModal.error = '';
  try {
    const payload = buildNetworkPayload(tokenModal.targetMode, {
      newToken: next,
      allowedHostsText: tokenModal.showAllowedHosts
        ? tokenModal.allowedHostsText
        : netForm.allowedHostsText,
      allowInsecureRemote: tokenModal.allowInsecureRemote,
    });
    const { data: res, revision } = await core.updateNetworkAccessWithRevision(
      payload,
      netRevision.value || undefined
    );
    syncNetworkForm(res, revision);
    props.context.state.restartRequired = res.restart_required;
    s.latestAdminToken = next;
    tokenModal.open = false;
    tokenModal.newToken = '';
    tokenModal.confirmToken = '';
    try {
      await props.context.applyAdminToken(next);
      await reloadDoc();
      view.notify(
        res.restart_required
          ? `已设置强管理员 Token 并切换为「${modeLabel(res.mode)}」，HTTP 监听配置已变更，需重启 Core 服务端切换底层连接。`
          : `已设置强管理员 Token 并保存「${modeLabel(res.mode)}」配置。`
      );
    } catch (refreshErr) {
      await refreshNetworkAccessState();
      view.notify(
        `已更新管理 Token 并保存「${modeLabel(res.mode)}」配置，但刷新会话状态时遇到异常：${
          refreshErr instanceof Error ? refreshErr.message : '请手动刷新页面'
        }`
      );
    }
  } catch (error) {
    tokenModal.error = error instanceof Error ? error.message : '设置管理员 Token 并保存网络配置失败';
  } finally {
    tokenModal.busy = false;
  }
}

function saveNetworkAccess() {
  if ((netForm.mode === 'lan' || netForm.mode === 'public') && !hasCustomAdminToken.value) {
    selectNetworkMode(netForm.mode);
    return;
  }
  view.run(async () => {
    const payload = buildNetworkPayload(netForm.mode);
    const { data: res, revision } = await core.updateNetworkAccessWithRevision(
      payload,
      netRevision.value || undefined
    );
    syncNetworkForm(res, revision);
    props.context.state.restartRequired = res.restart_required;
    await Promise.all([props.context.refresh(), reloadDoc()]);
    view.notify(
      res.restart_required
        ? `网络监听配置已保存为「${modeLabel(res.mode)}」，HTTP 监听配置已变更，需重启 Core 服务端切换底层连接。`
        : '网络监听配置已保存。'
    );
  });
}

function resetNetworkForm() {
  if (networkAccess.value) {
    syncNetworkForm(networkAccess.value);
  }
}

function testDatabase() {
  if (!dbSettings.state.draft) return;
  view.run(async () => {
    dbTestResult.value = '';
    const res = await core.testDatabase(dbSettings.state.draft as DatabaseConfig);
    dbTestResult.value = `连接成功 (${res.driver}, ${res.latency_ms} ms)`;
    view.notify(dbTestResult.value);
  });
}

function savePasswordResetSettings() {
  view.run(async () => {
    await prSettings.save();
    await Promise.all([reloadDoc(), refreshNetworkAccessState()]);
  });
}

function saveDatabaseSettings() {
  view.run(async () => {
    await dbSettings.save();
    await Promise.all([reloadDoc(), refreshNetworkAccessState()]);
  });
}

function validateConfig() {
  view.run(async () => {
    await api.validate(s.text);
    view.notify('配置规则校验通过，尚未保存。');
  });
}

function saveConfig() {
  view.run(async () => {
    const result = await api.save(s.text, s.revision);
    s.text = s.original = result.document.text;
    s.revision = result.document.revision;
    props.context.state.restartRequired = result.restart_required;
    await refreshNetworkAccessState();
    view.notify(
      result.restart_required
        ? '配置已保存并备份。HTTP 监听或数据库存储配置已变更，需重启 Core 服务端切换底层连接。'
        : '配置已保存并备份，运行时配置已立即热更新生效。'
    );
  });
}

watch(
  () => props.context.state.configVersion,
  async (next, prev) => {
    if (!next || next === prev || view.task.busy || configDirty.value) return;
    try {
      const [doc, net] = await Promise.all([
        api.document(),
        core.networkAccessWithRevision().catch(() => null),
      ]);
      if (!configDirty.value && doc.revision !== s.revision) {
        s.text = s.original = doc.text;
        s.revision = doc.revision;
      }
      if (net && !networkDirty.value) {
        syncNetworkForm(net.data, net.revision);
      }
    } catch {
      // Leave editor untouched if background sync fails.
    }
  }
);

function exportDraft() {
  const url = URL.createObjectURL(new Blob([s.text], { type: 'application/yaml;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = 'config.yaml';
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 5000);
}

function createSecret() {
  view.run(async () => {
    if (!validSecretName.value) throw new Error('请填写有效的凭据文件名');
    const value = s.secretValue.trim();
    const minLen = isShortSecret.value ? 8 : 32;
    if (value && (value.length < minLen || value.length > 4096 || /[\r\n\0]/.test(value))) {
      throw new Error(`凭据内容须为 ${minLen}–4096 字符，不能包含换行`);
    }
    s.secret = (await api.secret(s.secretName, s.secretValue)) as unknown as SecretResponse;
    s.secretValue = '';
    s.revealSecret = false;
    view.notify('凭据已创建，请把下面的引用填入连接、数据库或 SMTP 配置。');
  });
}

function clearSecret() {
  s.secret = null;
  s.revealSecret = false;
}

function toggleWebUI() {
  view.run(async () => {
    const enabled = !props.context.state.webui.enabled;
    if (
      !enabled &&
      !(await askConfirm({
        title: '关闭页面服务？',
        message: '关闭后刷新页面将无法打开控制台，且该设置会持久化保存；需要通过管理接口重新开启。确定继续吗？',
        confirmLabel: '确认关闭',
        cancelLabel: '保留开启',
        danger: true,
      }))
    ) {
      return;
    }
    props.context.state.webui = await core.setWebUI(enabled);
    view.notify('页面服务开关已更新并持久化，立即生效。');
  });
}

function generateAdminToken() {
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  s.adminNewToken = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  s.revealAdminToken = true;
}

function updateAdminToken() {
  view.run(async () => {
    const next = s.adminNewToken.trim();
    const applied = await props.context.changeAdminToken(next, !next);
    s.adminNewToken = '';
    s.revealAdminToken = false;
    s.latestAdminToken = applied;
    await refreshNetworkAccessState();
    view.notify('管理 Token 已更新并保存。');
  });
}

function applySMTPPreset(preset: 'qq' | '163') {
  const draft = prSettings.state.draft;
  if (!draft) return;
  draft.smtp.enabled = true;
  if (preset === 'qq') {
    draft.smtp.host = 'smtp.qq.com';
    draft.smtp.port = 465;
    draft.smtp.security = 'ssl';
    draft.smtp.recipient_domain = 'qq.com';
  } else {
    draft.smtp.host = 'smtp.163.com';
    draft.smtp.port = 465;
    draft.smtp.security = 'ssl';
    draft.smtp.recipient_domain = '163.com';
  }
}

function openSmtpSecretHelper() {
  smtpSecretModal.name = 'mail.smtp';
  smtpSecretModal.value = '';
  smtpSecretModal.error = '';
  smtpSecretModal.open = true;
}

async function submitSmtpSecretHelper() {
  if (smtpSecretModal.busy) return;
  const name = smtpSecretModal.name.trim();
  const value = smtpSecretModal.value.trim();
  if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(name) || name.endsWith('.')) {
    smtpSecretModal.error = '文件名格式无效（建议使用如 qq.smtp 或 mail.smtp）';
    return;
  }
  const minLen = name.endsWith('.smtp') || name.startsWith('smtp.') ? 8 : 32;
  if (value.length < minLen || value.length > 4096 || /[\r\n\0]/.test(value)) {
    smtpSecretModal.error = `SMTP 授权码 / 密码长度须为 ${minLen}–4096 字符（建议使用 .smtp 后缀以支持 16 位 QQ 授权码）`;
    return;
  }
  smtpSecretModal.busy = true;
  smtpSecretModal.error = '';
  try {
    const res = await api.secret(name, value);
    if (prSettings.state.draft) {
      prSettings.state.draft.smtp.password = res.reference;
    }
    smtpSecretModal.open = false;
    smtpSecretModal.value = '';
    view.notify(`已创建 SMTP 凭据并自动填入 ${res.reference}`);
  } catch (error) {
    smtpSecretModal.error = error instanceof Error ? error.message : '创建 SMTP 凭据失败';
  } finally {
    smtpSecretModal.busy = false;
  }
}

function openSmtpTestModal() {
  smtpTestModal.error = '';
  smtpTestModal.result = '';
  smtpTestModal.open = true;
}

async function submitSmtpTest() {
  const draft = prSettings.state.draft;
  if (!draft || smtpTestModal.busy) return;
  smtpTestModal.busy = true;
  smtpTestModal.error = '';
  smtpTestModal.result = '';
  try {
    const rawPass = (draft.smtp.password || '').trim();
    const isRef = rawPass.startsWith('file:') || rawPass.startsWith('env:');
    await core.testPasswordResetSMTP({
      host: draft.smtp.host,
      port: Number(draft.smtp.port || 465),
      security: draft.smtp.security || 'ssl',
      username: draft.smtp.username,
      password_ref: isRef ? rawPass : undefined,
      password: !isRef && rawPass ? rawPass : undefined,
      from_address: draft.smtp.from_address,
      from_name: draft.smtp.from_name || 'ShitBotUltra',
      recipient_domain: draft.smtp.recipient_domain || 'qq.com',
      allow_insecure_remote: !!draft.smtp.allow_insecure_remote,
      test_recipient: smtpTestModal.recipient.trim() || undefined,
    });
    smtpTestModal.result = smtpTestModal.recipient.trim()
      ? `测试邮件已成功发送至 ${smtpTestModal.recipient.trim()}！`
      : 'SMTP 服务器连通与认证测试成功！';
    view.notify(smtpTestModal.result);
  } catch (error) {
    smtpTestModal.error = error instanceof Error ? error.message : 'SMTP 测试失败';
  } finally {
    smtpTestModal.busy = false;
  }
}
</script>

<template>
  <PageShell :task="view.task">
    <div class="group-tabs config-tabs" role="tablist" aria-label="配置分区">
      <button
        v-for="tab in configTabs"
        :key="tab.id"
        type="button"
        role="tab"
        :aria-selected="activeTab === tab.id"
        :class="['group-tab', activeTab === tab.id && 'active']"
        @click="activeTab = tab.id"
      >
        {{ tab.label }}
        <UiBadge
          v-if="(tab.id === 'network' && networkDirty) || (tab.id === 'password_reset' && prSettings.dirty()) || (tab.id === 'database' && dbSettings.dirty()) || (tab.id === 'yaml' && configDirty)"
          tone="warning"
        >未保存</UiBadge>
      </button>
    </div>

    <div v-show="activeTab === 'network'">
    <UiCard
      title="网络监听与局域网/公网访问"
      subtitle="配置 WebUI 与管理 API 的监听范围、主机白名单与远程安全策略；本机回环默认免 Token 直连，开放局域网或公网前必须设置自定义管理 Token。"
    >
      <div v-if="networkAccess" class="actions">
        <UiBadge :tone="networkAccess.mode === 'loopback' ? 'success' : 'accent'">
          当前运行模式：{{ modeLabel(networkAccess.mode) }}
        </UiBadge>
        <UiBadge>当前监听：{{ networkAccess.listen }}</UiBadge>
        <UiBadge :tone="hasCustomAdminToken ? 'success' : 'warning'">
          {{ hasCustomAdminToken ? '已启用自定义管理 Token' : '仍为默认 admin123（禁止远程开放）' }}
        </UiBadge>
        <UiBadge v-if="networkAccess.tls_configured" tone="success">已配置 TLS</UiBadge>
      </div>

      <div class="type-card-grid" role="radiogroup" aria-label="网络访问模式">
        <button
          type="button"
          :class="['type-card', netForm.mode === 'loopback' && 'active']"
          @click="selectNetworkMode('loopback')"
        >
          <span class="type-card-icon"><AppIcon name="lock" :size="18" /></span>
          <span class="type-card-copy">
            <strong>仅本机 localhost</strong>
            <small>监听 127.0.0.1，本机浏览器免 Token 直接进入控制台，最安全。</small>
          </span>
          <span v-if="netForm.mode === 'loopback'" class="type-card-check" aria-hidden="true">
            <AppIcon name="check" :size="12" />
          </span>
        </button>

        <button
          type="button"
          :class="['type-card', netForm.mode === 'lan' && 'active']"
          @click="selectNetworkMode('lan')"
        >
          <span class="type-card-icon"><AppIcon name="wifi" :size="18" /></span>
          <span class="type-card-copy">
            <strong>开启局域网 (LAN)</strong>
            <small>监听 0.0.0.0 并自动探测局域网 IP 白名单，同网段设备凭 Token 访问。</small>
          </span>
          <span v-if="netForm.mode === 'lan'" class="type-card-check" aria-hidden="true">
            <AppIcon name="check" :size="12" />
          </span>
        </button>

        <button
          type="button"
          :class="['type-card', netForm.mode === 'public' && 'active']"
          @click="selectNetworkMode('public')"
        >
          <span class="type-card-icon"><AppIcon name="globe" :size="18" /></span>
          <span class="type-card-copy">
            <strong>开启公网 (Public)</strong>
            <small>开放公网 IP 或反向代理域名访问，必须配合强管理 Token 与 Host 白名单。</small>
          </span>
          <span v-if="netForm.mode === 'public'" class="type-card-check" aria-hidden="true">
            <AppIcon name="check" :size="12" />
          </span>
        </button>
      </div>

      <div class="form-grid">
        <UiField
          label="监听地址"
          :model-value="netForm.listen"
          placeholder="127.0.0.1:17880 或 0.0.0.0:17880"
          hint="必须为 IP:端口 格式；仅本机模式使用 127.0.0.1，局域网/公网通常使用 0.0.0.0。"
          @update:model-value="v => { netForm.listen = String(v); }"
        />
        <UiField
          label="允许访问的 Host 白名单"
          :model-value="netForm.allowedHostsText"
          placeholder="192.168.1.10:17880, panel.example.com"
          hint="多个条目用逗号或空格分隔；局域网模式留空时将由 Core 服务端自动探测本机局域网地址。"
          @update:model-value="v => { netForm.allowedHostsText = String(v); }"
        />
      </div>

      <UiSwitchRow
        title="允许未配置 TLS 的远程 HTTP 连接"
        subtitle="当开启局域网或公网监听且未配置 TLS 证书时，需开启此选项（推荐仅在受信任内网或前方有 HTTPS 反向代理时使用）。"
        :model-value="netForm.allowInsecureRemote"
        :disabled="netForm.mode === 'loopback'"
        @update:model-value="v => { netForm.allowInsecureRemote = v; }"
      />

      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!networkAccess"
          @click="saveNetworkAccess"
        >
          保存配置
        </button>
        <button
          type="button"
          :disabled="!networkDirty"
          @click="resetNetworkForm"
        >
          还原当前配置
        </button>
        <UiBadge v-if="networkDirty" tone="warning">网络访问设置已修改，待保存</UiBadge>
      </div>
    </UiCard>

    <UiCard title="修改管理员 Token">
      <p class="muted">
        更换用于远程登录 WebUI 与 Desktop 的管理 Token（不能为 admin123，至少 8 个字符）。
      </p>
      <form @submit.prevent="updateAdminToken">
        <div class="form-grid">
          <UiSecretField
            label="新管理 Token"
            :model-value="s.adminNewToken"
            placeholder="输入新 Token 或留空点击右侧随机生成"
            @update:model-value="v => { s.adminNewToken = String(v); }"
          >
            <template #append>
              <button type="button" @click="generateAdminToken">随机生成</button>
            </template>
          </UiSecretField>
        </div>
        <div class="actions">
          <button type="submit" class="primary">更新管理 Token</button>
        </div>
      </form>
      <UiPre
        v-if="s.latestAdminToken"
        :value="`新管理 Token（请妥善保存）：${s.latestAdminToken}`"
      />
    </UiCard>

    <UiCard title="页面服务">
      <p class="muted">
        切换页面服务开关会立即生效，并持久化同步至缓存、数据库与 config.yaml（不影响管理 API）。
      </p>
      <div class="actions">
        <UiStatusBadge :value="context.state.webui.enabled ? 'enabled' : 'disabled'" />
        <button type="button" @click="toggleWebUI">
          {{ context.state.webui.enabled ? '关闭页面服务' : '开启页面服务' }}
        </button>
      </div>
    </UiCard>
    </div>

    <div v-show="activeTab === 'appearance'">
    <UiCard
      title="外观与毛玻璃显示"
      subtitle="个性化深浅色主题与玻璃面板背景模糊强度；仅保存在当前浏览器本地，遵循严格 CSP 策略。"
    >
      <div class="form-grid">
        <div class="field">
          <span>主题模式</span>
          <div class="actions">
            <button
              type="button"
              :class="[theme.state.value === 'light' && 'primary']"
              @click="theme.setTheme('light')"
            >
              <AppIcon name="sun" :size="15" />
              浅色毛玻璃
            </button>
            <button
              type="button"
              :class="[theme.state.value === 'dark' && 'primary']"
              @click="theme.setTheme('dark')"
            >
              <AppIcon name="moon" :size="15" />
              深色毛玻璃
            </button>
          </div>
        </div>
        <label class="field">
          <span>毛玻璃模糊强度：{{ theme.state.blur }} px</span>
          <input
            type="range"
            class="glass-range"
            min="0"
            max="32"
            step="2"
            :value="theme.state.blur"
            aria-label="毛玻璃模糊强度"
            @input="event => theme.setBlur(Number((event.target as HTMLInputElement).value))"
          >
          <small>支持 0–32 px（步长 2 px），0 px 为实底清晰卡片，14 px 为默认推荐毛玻璃效果。</small>
        </label>
      </div>
    </UiCard>
    </div>

    <div v-show="activeTab === 'password_reset'">
    <UiCard
      title="密码重置与邮件"
      subtitle="配置群内自助/管理员重置玩家游戏密码策略、MC 桥接或控制台指令执行方式及 SMTP 邮件投递。"
    >
      <template v-if="prSettings.state.draft">
        <UiSwitchRow
          title="启用玩家密码重置与修改功能"
          subtitle="开启后支持通过 Bot 群聊指令或 WebUI 玩家页安全重置并下发临时密码。"
          :model-value="prSettings.state.draft.enabled"
          @update:model-value="v => { prSettings.state.draft!.enabled = v; }"
        />

        <div class="form-grid">
          <UiField
            label="冷却时间（秒）"
            :model-value="prSettings.state.draft.cooldown_seconds ?? 60"
            type="number"
            :min="0"
            :max="86400"
            hint="同一玩家或操作者的冷却间隔（0–86400 秒）。"
            @update:model-value="v => { prSettings.state.draft!.cooldown_seconds = Number(v); }"
          />
          <UiField
            label="临时密码长度"
            :model-value="prSettings.state.draft.temporary_password_length ?? 12"
            type="number"
            :min="8"
            :max="32"
            hint="随机生成的临时密码长度（8–32 位）。"
            @update:model-value="v => { prSettings.state.draft!.temporary_password_length = Number(v); }"
          />
          <UiSelect
            label="默认投递方式"
            :model-value="prSettings.state.draft.delivery_mode || 'auto'"
            :items="[
              { value: 'auto', label: '自动选择（优先私聊 / 邮箱）' },
              { value: 'private_message', label: '仅机器人私聊' },
              { value: 'email', label: '仅 SMTP 邮箱' },
              { value: 'both', label: '私聊 + 邮箱双发' },
              { value: 'reply', label: '原会话回复' },
              { value: 'admin', label: '仅管理员控制台回显' },
            ]"
            @update:model-value="v => { prSettings.state.draft!.delivery_mode = v; }"
          />
          <UiSelect
            label="执行方式"
            :model-value="prSettings.state.draft.execution_mode || 'bridge'"
            :items="[
              { value: 'bridge', label: '直接转发至子服插件（默认，推荐）' },
              { value: 'auto', label: '自动（优先插件桥接，回退指令）' },
              { value: 'command', label: '仅控制台指令模板（兼容旧版）' },
            ]"
            @update:model-value="v => { prSettings.state.draft!.execution_mode = v; }"
          />
          <UiField
            label="控制台指令模板"
            :model-value="prSettings.state.draft.command_template"
            placeholder="authme password {player} {password}"
            hint="当使用命令模式执行时生效，须包含 {player} 与 {password}。"
            @update:model-value="v => { prSettings.state.draft!.command_template = String(v); }"
          />
          <UiSelect
            label="指定执行节点"
            :model-value="prSettings.state.draft.target_node_id || ''"
            placeholder="自动选择在线支持节点"
            :items="configuredNodes.map(node => ({ value: node.id, label: `${node.id} (${node.network_id})` }))"
            hint="留空则优先转发至玩家当前在线且支持改密的后端子服节点（自动避开代理端）。"
            @update:model-value="v => { prSettings.state.draft!.target_node_id = v; }"
          />
        </div>

        <div class="form-grid">
          <UiSwitchRow
            title="允许自定义新密码"
            subtitle="关闭时强制仅允许系统生成随机临时密码。"
            :model-value="prSettings.state.draft.allow_custom_password"
            @update:model-value="v => { prSettings.state.draft!.allow_custom_password = v; }"
          />
          <UiSwitchRow
            title="要求下次登录强制改密"
            subtitle="若游戏端登录插件支持，下发临时密码后提示玩家尽快修改。"
            :model-value="prSettings.state.draft.require_force_change"
            @update:model-value="v => { prSettings.state.draft!.require_force_change = v; }"
          />
        </div>

        <div class="form-section">
          <div class="panel-toolbar">
            <div>
              <h3>SMTP 邮件投递配置</h3>
              <p class="muted">支持 QQ 邮箱、163 邮箱或自建 SMTP 服务；密码建议先创建为 <code>file:mail.smtp</code> 凭据引用。</p>
            </div>
            <div class="actions">
              <button type="button" @click="applySMTPPreset('qq')">填充 QQ 邮箱模板</button>
              <button type="button" @click="applySMTPPreset('163')">填充 163 邮箱模板</button>
              <button type="button" @click="openSmtpTestModal">测试 SMTP 发送</button>
            </div>
          </div>

          <UiSwitchRow
            title="启用 SMTP 邮件发送"
            subtitle="开启后可将临时密码发送至玩家绑定的找回邮箱或 QQ 数字邮箱。"
            :model-value="prSettings.state.draft.smtp.enabled"
            @update:model-value="v => { prSettings.state.draft!.smtp.enabled = v; }"
          />

          <div class="form-grid">
            <UiField
              label="SMTP 服务器地址"
              :model-value="prSettings.state.draft.smtp.host"
              placeholder="smtp.qq.com"
              @update:model-value="v => { prSettings.state.draft!.smtp.host = String(v); }"
            />
            <UiField
              label="端口"
              :model-value="prSettings.state.draft.smtp.port ?? 465"
              type="number"
              :min="1"
              :max="65535"
              @update:model-value="v => { prSettings.state.draft!.smtp.port = Number(v); }"
            />
            <UiSelect
              label="加密方式"
              :model-value="prSettings.state.draft.smtp.security || 'ssl'"
              :items="[
                { value: 'ssl', label: 'SSL / SMTPS（推荐，端口 465）' },
                { value: 'starttls', label: 'STARTTLS（常用端口 587）' },
                { value: 'none', label: '不加密（仅限本机或测试）' },
              ]"
              @update:model-value="v => { prSettings.state.draft!.smtp.security = v; }"
            />
            <UiField
              label="SMTP 登录用户名"
              :model-value="prSettings.state.draft.smtp.username"
              placeholder="123456789@qq.com"
              @update:model-value="v => { prSettings.state.draft!.smtp.username = String(v); }"
            />
            <UiField
              label="SMTP 授权码 / 密码引用"
              :model-value="prSettings.state.draft.smtp.password"
              placeholder="file:mail.smtp 或 env:SMTP_PASSWORD"
              hint="必须使用 file:*.smtp 或 env: 引用，支持 16 位 QQ 邮箱授权码。"
              @update:model-value="v => { prSettings.state.draft!.smtp.password = String(v); }"
            >
              <template #append>
                <button type="button" @click="openSmtpSecretHelper">创建 .smtp 凭据</button>
              </template>
            </UiField>
            <UiField
              label="发件人邮箱"
              :model-value="prSettings.state.draft.smtp.from_address"
              placeholder="123456789@qq.com"
              @update:model-value="v => { prSettings.state.draft!.smtp.from_address = String(v); }"
            />
            <UiField
              label="发件人名称"
              :model-value="prSettings.state.draft.smtp.from_name"
              placeholder="ShitBotUltra"
              @update:model-value="v => { prSettings.state.draft!.smtp.from_name = String(v); }"
            />
            <UiField
              label="默认拼接邮箱域名"
              :model-value="prSettings.state.draft.smtp.recipient_domain"
              placeholder="qq.com"
              hint="当玩家未单独绑定找回邮箱时，将使用绑定的 QQ 号拼接该域名作为默认收件地址。"
              @update:model-value="v => { prSettings.state.draft!.smtp.recipient_domain = String(v); }"
            />
          </div>

          <UiSwitchRow
            title="允许非加密连接远程 SMTP"
            subtitle="仅当加密方式为「不加密」且连接非本机 SMTP 服务器时需开启。"
            :model-value="!!prSettings.state.draft.smtp.allow_insecure_remote"
            @update:model-value="v => { prSettings.state.draft!.smtp.allow_insecure_remote = v; }"
          />

          <UiField
            label="自定义邮件主题模板（可选）"
            :model-value="prSettings.state.draft.smtp.subject_template || ''"
            placeholder="[ShitBotUltra] 玩家 {player} 的密码重置通知 / Password Reset"
            hint="留空使用默认主题；支持 {player}、{qq}、{email} 占位符，不可包含换行。"
            @update:model-value="v => { prSettings.state.draft!.smtp.subject_template = String(v); }"
          />
          <UiTextarea
            label="自定义邮件正文模板（可选）"
            :model-value="prSettings.state.draft.smtp.body_template || ''"
            :rows="5"
            placeholder="留空使用内置中英文默认正文模板"
            hint="支持占位符：{player}、{password}、{qq}、{email}、{expire_hint}、{expire_hint_line}、{expire_hint_en}。"
            @update:model-value="v => { prSettings.state.draft!.smtp.body_template = v; }"
          />
        </div>

        <SettingsToolbar
          section="password_reset"
          :revision="prSettings.state.revision"
          :dirty="prSettings.dirty()"
          :draft="prSettings.state.draft"
          :busy="view.task.busy"
          @save="savePasswordResetSettings"
          @reload="view.run(() => prSettings.load(true))"
        />
      </template>
    </UiCard>
    </div>

    <div v-show="activeTab === 'database'">
    <UiCard title="数据库存储配置">
      <p class="muted">
        支持 SQLite（内置单文件）、MySQL 8+ 与 PostgreSQL 14+。修改驱动或连接串并保存后，<strong>需要重启 Core 服务端</strong>才会切换底层连接；建议先在「凭据管理」创建 <code>.dsn</code> 凭据文件（填入 <code>file:db.dsn</code>），避免把数据库密码明文放进 <code>config.yaml</code>。
      </p>
      <div v-if="dbStatus" class="actions">
        <UiStatusBadge :value="dbStatus.connected ? 'connected' : 'error'" />
        <UiBadge tone="accent">当前运行驱动：{{ dbStatus.driver.toUpperCase() }}</UiBadge>
        <UiBadge>Ping 延迟：{{ dbStatus.latency_ms }} ms</UiBadge>
      </div>

      <template v-if="dbSettings.state.draft">
        <div class="form-grid">
          <UiSelect
            label="数据库驱动"
            :model-value="dbSettings.state.draft.driver || 'sqlite'"
            :items="[
              { value: 'sqlite', label: 'SQLite · 本地内嵌数据库（默认）' },
              { value: 'mysql', label: 'MySQL 8+ / MariaDB' },
              { value: 'postgres', label: 'PostgreSQL 14+' },
            ]"
            @update:model-value="v => { dbSettings.state.draft!.driver = v; dbTestResult = ''; }"
          />
          <UiField
            label="DSN 连接串或凭据引用"
            :model-value="dbSettings.state.draft.dsn"
            :placeholder="dbSettings.state.draft.driver === 'mysql'
              ? 'file:db.dsn 或 mysql://user:pass@127.0.0.1:3306/sbu'
              : dbSettings.state.draft.driver === 'postgres'
                ? 'file:db.dsn 或 postgres://user:pass@127.0.0.1:5432/sbu?sslmode=disable'
                : '留空使用 data/core.sqlite'"
            hint="支持 file:name.dsn / env:DB_DSN 引用或直连 URL。"
            @update:model-value="v => { dbSettings.state.draft!.dsn = String(v); dbTestResult = ''; }"
          />
          <UiField
            label="最大连接数（0 为默认）"
            :model-value="dbSettings.state.draft.max_open_conns ?? 0"
            type="number"
            :min="0"
            :max="256"
            @update:model-value="v => (dbSettings.state.draft!.max_open_conns = Number(v))"
          />
          <UiField
            label="最大空闲连接数（0 为默认）"
            :model-value="dbSettings.state.draft.max_idle_conns ?? 0"
            type="number"
            :min="0"
            :max="256"
            @update:model-value="v => (dbSettings.state.draft!.max_idle_conns = Number(v))"
          />
        </div>
        <div class="actions">
          <button type="button" @click="testDatabase">测试数据库连接</button>
          <UiBadge v-if="dbTestResult" tone="success">{{ dbTestResult }}</UiBadge>
        </div>
        <SettingsToolbar
          section="database"
          :revision="dbSettings.state.revision"
          :dirty="dbSettings.dirty()"
          :draft="dbSettings.state.draft"
          :busy="view.task.busy"
          save-hint="保存后需重启 Core 服务端生效。"
          @save="saveDatabaseSettings"
          @reload="view.run(() => dbSettings.load(true))"
        />
      </template>
    </UiCard>
    </div>

    <div v-show="activeTab === 'yaml'">
    <UiCard title="配置原文">
      <p class="muted">
        与各功能表单共用 config.yaml。保存前校验并备份，文件版本冲突时保留当前草稿；可先导出草稿，再重新读取最新配置合并。
      </p>
      <UiTextarea
        label="config.yaml"
        :model-value="s.text"
        :rows="22"
        @update:model-value="v => { s.text = v; }"
      />
      <div class="actions">
        <button type="button" @click="validateConfig">检查配置</button>
        <button
          type="button"
          class="primary"
          :disabled="!s.revision || !configDirty"
          @click="saveConfig"
        >
          保存配置
        </button>
        <button type="button" @click="view.run(load)">重新读取</button>
        <button type="button" :disabled="!s.text" @click="exportDraft">导出草稿 YAML</button>
      </div>
    </UiCard>
    </div>

    <div v-show="activeTab === 'secrets'">
    <UiCard title="创建连接凭据">
      <p class="muted">
        配置只保存 <code>file:</code> 或 <code>env:</code> 引用。先创建凭据，再把引用填写到服务器、机器人适配器、数据库或 SMTP 表单；已存在的文件不会被覆盖。手动填写时：<code>.dsn</code> / <code>.smtp</code>（或 <code>smtp.*</code>）最少 8 位字符，其余凭据最少 32 位字符；留空则自动生成 64 位随机密钥。
      </p>
      <div class="form-grid">
        <UiField
          label="凭据文件名"
          :model-value="s.secretName"
          placeholder="qq.smtp 或 qq-official.secret"
          hint="1–64 位字母、数字、点、下划线或短横线，以字母或数字开头；不使用 Windows 设备名或以点结尾。"
          @update:model-value="v => { s.secretName = String(v); }"
        />
        <UiSecretField
          label="凭据内容（留空自动生成）"
          :model-value="s.secretValue"
          :hint="`当前文件名规则：手动填写须为 ${isShortSecret ? '8' : '32'}–4096 字符（不含换行），留空自动生成。`"
          @update:model-value="v => { s.secretValue = v; }"
        />
      </div>
      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!validSecretName"
          @click="createSecret"
        >
          创建凭据
        </button>
      </div>
      <div v-if="s.secret">
        <UiField
          label="配置引用"
          :model-value="s.secret.reference"
          :readonly="true"
        />
        <UiPre v-if="s.revealSecret" :value="s.secret.value ?? ''" />
        <p v-else class="muted">凭据内容已隐藏；退出页面后将从页面内存清除。</p>
        <div class="actions">
          <button type="button" @click="s.revealSecret = !s.revealSecret">
            {{ s.revealSecret ? '隐藏内容' : '显示内容' }}
          </button>
          <button type="button" @click="clearSecret">清除显示记录</button>
        </div>
      </div>
    </UiCard>
    </div>

    <UiModal
      v-if="tokenModal.open"
      :title="`必须设置自定义管理员 Token · 开启${tokenModal.targetMode === 'lan' ? '局域网 (LAN)' : '公网 (Public)'}`"
      subtitle="当前仍在使用默认凭据 admin123。为防止管理接口暴露，开启局域网或公网访问前必须先设置 8–4096 位强管理员 Token。"
      size="sm"
      :dismissible="true"
      :busy="tokenModal.busy"
      :error="tokenModal.error"
      @close="cancelTokenModal"
    >
      <form id="mandatory-remote-token-form" @submit.prevent="submitTokenModalAndSaveNetwork">
        <div class="input-inline">
          <UiField
            label="新管理员 Token *"
            v-model="tokenModal.newToken"
            :type="tokenModal.reveal ? 'text' : 'password'"
            placeholder="8–4096 位字符，不能为 admin123"
            :required="true"
            :autofocus="true"
          />
          <button type="button" :disabled="tokenModal.busy" @click="generateModalToken">
            一键生成强 Token
          </button>
        </div>
        <UiField
          label="确认新 Token *"
          v-model="tokenModal.confirmToken"
          :type="tokenModal.reveal ? 'text' : 'password'"
          placeholder="再次输入新管理员 Token"
          :required="true"
        />
        <UiField
          v-if="tokenModal.showAllowedHosts"
          label="允许访问的 Host 白名单 *"
          v-model="tokenModal.allowedHostsText"
          placeholder="panel.example.com:17880, 203.0.113.10:17880"
          hint="开启公网访问时必须填写至少一个公网域名或 IP:端口（多个用逗号分隔）。"
          :required="true"
        />
        <UiSwitchRow
          v-if="!networkAccess?.tls_configured"
          title="允许未配置 TLS 的远程 HTTP 访问"
          subtitle="未配置 TLS 证书时，开启局域网或公网 HTTP 监听需勾选此项。"
          :model-value="tokenModal.allowInsecureRemote"
          @update:model-value="v => { tokenModal.allowInsecureRemote = v; }"
        />
        <div class="actions">
          <button type="button" :disabled="tokenModal.busy" @click="tokenModal.reveal = !tokenModal.reveal">
            {{ tokenModal.reveal ? '隐藏字符' : '显示字符' }}
          </button>
          <p class="muted">
            保存后将写入 <code>secrets/admin.token</code>，并切换到 {{ modeLabel(tokenModal.targetMode) }}；若取消将保持仅本机模式。
          </p>
        </div>
      </form>
      <template #footer>
        <button type="button" :disabled="tokenModal.busy" @click="cancelTokenModal">
          取消（保持仅本机）
        </button>
        <button
          type="submit"
          form="mandatory-remote-token-form"
          class="primary"
          :disabled="tokenModal.busy || !tokenModal.newToken.trim() || !tokenModal.confirmToken.trim()"
        >
          {{ tokenModal.busy ? '正在保存…' : `设置 Token 并开启${tokenModal.targetMode === 'lan' ? '局域网' : '公网'}` }}
        </button>
      </template>
    </UiModal>

    <UiModal
      v-if="smtpSecretModal.open"
      title="快速创建 .smtp 凭据文件"
      subtitle="用于保存 QQ 邮箱 16 位授权码或 SMTP 登录密码，并在 config.yaml 中通过 file: 引用。"
      size="sm"
      :busy="smtpSecretModal.busy"
      :error="smtpSecretModal.error"
      @close="smtpSecretModal.open = false"
    >
      <form id="smtp-secret-form" @submit.prevent="submitSmtpSecretHelper">
        <UiField
          label="凭据文件名 *"
          v-model="smtpSecretModal.name"
          placeholder="mail.smtp"
          hint="建议以 .smtp 结尾（如 qq.smtp、mail.smtp），允许 8–4096 位密码/授权码。"
          :required="true"
        />
        <UiSecretField
          label="SMTP 授权码 / 密码 *"
          v-model="smtpSecretModal.value"
          placeholder="粘贴 QQ 邮箱授权码或 SMTP 密码（最少 8 位）"
          :required="true"
        />
      </form>
      <template #footer>
        <button type="button" :disabled="smtpSecretModal.busy" @click="smtpSecretModal.open = false">
          取消
        </button>
        <button
          type="submit"
          form="smtp-secret-form"
          class="primary"
          :disabled="smtpSecretModal.busy || !smtpSecretModal.name.trim() || !smtpSecretModal.value.trim()"
        >
          {{ smtpSecretModal.busy ? '创建中…' : '创建并填入配置' }}
        </button>
      </template>
    </UiModal>

    <UiModal
      v-if="smtpTestModal.open"
      title="测试 SMTP 连通与邮件发送"
      subtitle="使用上方表单当前的 SMTP 参数（支持未保存的草稿）进行握手与认证测试。"
      size="sm"
      :busy="smtpTestModal.busy"
      :error="smtpTestModal.error"
      @close="smtpTestModal.open = false"
    >
      <form id="smtp-test-form" @submit.prevent="submitSmtpTest">
        <UiField
          label="测试收件人邮箱（可选）"
          v-model="smtpTestModal.recipient"
          type="email"
          placeholder="留空仅测试登录认证；填入邮箱则发送一封测试邮件"
          hint="建议先填入自己的邮箱验证真实发信。"
          :autofocus="true"
        />
        <p v-if="smtpTestModal.result" class="notice" role="status">
          {{ smtpTestModal.result }}
        </p>
      </form>
      <template #footer>
        <button type="button" :disabled="smtpTestModal.busy" @click="smtpTestModal.open = false">
          关闭
        </button>
        <button type="submit" form="smtp-test-form" class="primary" :disabled="smtpTestModal.busy">
          {{ smtpTestModal.busy ? '正在测试…' : '立即测试 SMTP' }}
        </button>
      </template>
    </UiModal>
  </PageShell>
</template>
