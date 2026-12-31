<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { coreAPI } from '@/api/core';
import { ApiError } from '@/api/client';
import AppIcon, { type IconName } from '@/components/AppIcon.vue';
import QQOfficialQuickBind from '@/components/QQOfficialQuickBind.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCheckbox from '@/components/UiCheckbox.vue';
import UiField from '@/components/UiField.vue';
import UiModal from '@/components/UiModal.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiSelect from '@/components/UiSelect.vue';
import { configurationAPI } from '@/features/config/api';
import { clone } from '@/utils/format';
import type {
  AppContext,
  BotConnectionConfig,
  ConfigSectionPatch,
  GameNodeConfig,
  NodeAction,
  Player,
  ServerGroupConfig,
} from '@/types/api';

const DISMISSED_KEY = 'sbu.quickStartDismissed';

const props = defineProps<{
  context: AppContext;
  initialMode?: 'prompt' | 'wizard';
}>();

const emit = defineEmits<{
  close: [];
  navigate: [routeId: string];
}>();

type Stage = 'prompt' | 'wizard' | 'done';
type PlatformChoice = 'qq.official' | 'onebot.v11' | 'discord' | 'skip';
type GroupMode = 'new' | 'existing' | 'none';

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const secretRef = /^(?:file:|env:)[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;
const defaultActions: NodeAction[] = ['chat.send', 'inventory.read', 'tps.read'];

const platformCards: Array<{ id: PlatformChoice; title: string; tag: string; desc: string; icon: IconName }> = [
  { id: 'qq.official', title: 'QQ 官方机器人', tag: '支持扫码创建', desc: '推荐扫码一键创建并自动填入 AppID / AppSecret 凭据', icon: 'shield' },
  { id: 'onebot.v11', title: 'OneBot v11', tag: '正向 WS', desc: '连接 NapCat / Lagrange / LLOneBot 等协议端', icon: 'plug' },
  { id: 'discord', title: 'Discord', tag: 'Bot Token', desc: '连接 Discord 开发者平台官方机器人网关', icon: 'link' },
  { id: 'skip', title: '暂不配置机器人', tag: '仅配服务器', desc: '先创建服务器组与节点，后续再接入聊天平台', icon: 'server' },
];

const stage = ref<Stage>(props.initialMode || 'prompt');
const step = ref<1 | 2>(1);
const dontShowAgain = ref(false);
const loading = ref(false);
const busy = ref(false);
const error = ref('');
const copiedField = ref('');

const revision = ref('');
const existingConnections = ref<BotConnectionConfig[]>([]);
const existingGroups = ref<ServerGroupConfig[]>([]);
const existingNodes = ref<GameNodeConfig[]>([]);
const listenMode = ref('');

const bot = reactive({
  platform: 'qq.official' as PlatformChoice,
  id: 'qq-main',
  enabled: true,
  qqMode: 'scan' as 'scan' | 'manual',
  accountId: '',
  endpoint: 'ws://127.0.0.1:3001',
  tokenRef: '',
  rawSecret: '',
  generateSecret: false,
  allowInsecureRemote: false,
  sandbox: false,
  intents: 33554432,
  boundViaQr: false,
});

const server = reactive({
  enabled: true,
  groupMode: 'new' as GroupMode,
  existingGroupId: '',
  groupId: 'main',
  groupName: '主服',
  identityMode: 'offline' as Player['identity_mode'],
  whitelistEnabled: true,
  nodeId: 'survival',
  serverId: 'survival',
  loginGate: true,
  sessionAuthority: true,
  generateToken: true,
  rawToken: '',
  actions: [...defaultActions] as NodeAction[],
});

// Cached across save retries (e.g. 409 REVISION_CONFLICT) to avoid leaking duplicate secrets.
const cachedBotSecret = ref<{ key: string; reference: string; value: string } | null>(null);
const cachedNodeSecret = ref<{ key: string; reference: string; value: string } | null>(null);

const savedSummary = reactive({
  botSaved: false,
  botId: '',
  botType: '' as PlatformChoice | '',
  botToken: '',
  botTokenRef: '',
  hasNewBotToken: false,
  groupSaved: false,
  groupId: '',
  nodeSaved: false,
  nodeId: '',
  networkId: '',
  serverId: '',
  identityMode: '' as Player['identity_mode'] | '',
  bridgeToken: '',
  bridgeTokenRef: '',
  hasNewToken: false,
});

const existingGroupChoices = computed(() => {
  if (existingGroups.value.length > 0) {
    return existingGroups.value.map(g => ({
      id: g.id,
      label: g.name ? `${g.name} (${g.id})` : g.id,
      identityMode: (g.identity_mode || 'offline') as Player['identity_mode'],
      hasAuthority: existingNodes.value.some(n => n.network_id === g.id && n.session_authority),
    }));
  }
  const implicitIds = Array.from(new Set(existingNodes.value.map(n => n.network_id)));
  return implicitIds.map(id => {
    const sample = existingNodes.value.find(n => n.network_id === id);
    return {
      id,
      label: `${id}（已有隐式网络）`,
      identityMode: (sample?.identity_mode || 'offline') as Player['identity_mode'],
      hasAuthority: existingNodes.value.some(n => n.network_id === id && n.session_authority),
    };
  });
});

const selectedExistingGroup = computed(() =>
  existingGroupChoices.value.find(g => g.id === server.existingGroupId) || null
);

const effectiveIdentityMode = computed<Player['identity_mode']>(() =>
  server.groupMode === 'existing' && selectedExistingGroup.value
    ? selectedExistingGroup.value.identityMode
    : server.identityMode
);

const effectiveAuthorityLocked = computed(() =>
  server.groupMode === 'existing' && !!selectedExistingGroup.value?.hasAuthority
);

const bridgeEndpoint = computed(() => {
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${protocol}//${window.location.host}/bridge/v1`;
});

const isLoopbackListener = computed(() => {
  const host = window.location.hostname;
  return listenMode.value === 'loopback' || host === '127.0.0.1' || host === 'localhost' || host === '::1' || host === '[::1]';
});

const modalTitle = computed(() => {
  if (stage.value === 'prompt') return '快速开始';
  if (stage.value === 'done') return savedSummary.nodeSaved ? '配置完成 · 前往服务器配置 Token' : '配置完成';
  return step.value === 1 ? '快速开始 · 1 / 2 选择机器人平台' : '快速开始 · 2 / 2 创建服务器群组与节点';
});

const modalSubtitle = computed(() => {
  if (stage.value === 'prompt') return '几步即可完成聊天平台接入与游戏服务器节点创建。';
  if (stage.value === 'done') return '所有配置已实时保存并热更新生效，无需重启 Core 服务端。';
  return step.value === 1
    ? '选择并填写机器人主要配置，QQ 官方机器人支持扫码一键创建。'
    : '新建服务器群组或接入已有群组，保存后立即展示一次性桥接 Token。';
});

const enteredFromPrompt = ref(props.initialMode === 'prompt');

const step2SubmitLabel = computed(() => {
  if (busy.value) return '正在保存…';
  if (!server.enabled) return '保存机器人配置';
  return server.generateToken ? '保存配置并生成 Token' : '保存配置';
});

const modalDismissible = computed(() => {
  if (stage.value === 'done' && (savedSummary.hasNewToken || savedSummary.hasNewBotToken)) return false;
  return true;
});

function setDismissed(value: boolean) {
  try {
    if (value) localStorage.setItem(DISMISSED_KEY, '1');
    else localStorage.removeItem(DISMISSED_KEY);
  } catch {
    /* ignore storage errors */
  }
}

function dismissPrompt() {
  if (dontShowAgain.value) setDismissed(true);
  emit('close');
}

function startWizard() {
  stage.value = 'wizard';
  step.value = 1;
  error.value = '';
  void loadCurrentConfig();
}

function pickUniqueId(prefix: string, used: Set<string>): string {
  if (!used.has(prefix)) return prefix;
  for (let i = 2; i < 1000; i++) {
    const candidate = `${prefix}-${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `${prefix}-${Date.now().toString(36).slice(-4)}`;
}

async function loadCurrentConfig() {
  loading.value = true;
  error.value = '';
  try {
    const doc = await configurationAPI().settings();
    revision.value = doc.revision;
    existingConnections.value = Array.isArray(doc.config.connections) ? clone(doc.config.connections) : [];
    existingGroups.value = Array.isArray(doc.config.server_groups) ? clone(doc.config.server_groups) : [];
    existingNodes.value = Array.isArray(doc.config.nodes) ? clone(doc.config.nodes) : [];

    const connIds = new Set(existingConnections.value.map(c => c.id));
    bot.id = pickUniqueId(bot.platform === 'qq.official' ? 'qq-main' : bot.platform === 'discord' ? 'discord-main' : 'onebot-main', connIds);

    const groupIds = new Set(existingGroupChoices.value.map(g => g.id));
    server.groupId = pickUniqueId('main', groupIds);
    const nodeIds = new Set(existingNodes.value.map(n => n.id));
    server.nodeId = pickUniqueId('survival', nodeIds);
    server.serverId = server.nodeId;

    if (existingGroupChoices.value.length > 0 && !server.existingGroupId) {
      server.existingGroupId = existingGroupChoices.value[0]!.id;
    }
    try {
      const net = await coreAPI().networkAccess();
      listenMode.value = net.mode || '';
    } catch {
      listenMode.value = '';
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : '无法读取当前配置';
  } finally {
    loading.value = false;
  }
}

function selectPlatform(choice: PlatformChoice) {
  error.value = '';
  bot.platform = choice;
  bot.boundViaQr = false;
  bot.accountId = '';
  bot.tokenRef = '';
  bot.rawSecret = '';
  bot.generateSecret = false;
  bot.allowInsecureRemote = false;
  cachedBotSecret.value = null;
  const connIds = new Set(existingConnections.value.map(c => c.id));
  if (choice === 'qq.official') {
    bot.id = pickUniqueId('qq-main', connIds);
    bot.qqMode = 'scan';
    bot.endpoint = '';
    bot.intents = 33554432;
    bot.sandbox = false;
  } else if (choice === 'onebot.v11') {
    bot.id = pickUniqueId('onebot-main', connIds);
    bot.endpoint = 'ws://127.0.0.1:3001';
    bot.generateSecret = true;
  } else if (choice === 'discord') {
    bot.id = pickUniqueId('discord-main', connIds);
    bot.endpoint = '';
    bot.intents = 37377;
  }
}

function onQQBound(payload: { appId: string; secretReference: string }) {
  error.value = '';
  bot.accountId = payload.appId;
  bot.tokenRef = payload.secretReference;
  bot.rawSecret = '';
  bot.generateSecret = false;
  bot.enabled = true;
  bot.boundViaQr = true;
  const connIds = new Set(existingConnections.value.map(c => c.id));
  if (payload.appId && (!bot.id || bot.id.startsWith('qq-main'))) {
    bot.id = pickUniqueId(`qq-${payload.appId.slice(-6)}`, connIds);
  }
}

function onGroupModeChange(mode: GroupMode) {
  error.value = '';
  server.groupMode = mode;
  if (mode === 'existing' && existingGroupChoices.value.length > 0) {
    if (!existingGroupChoices.value.some(g => g.id === server.existingGroupId)) {
      server.existingGroupId = existingGroupChoices.value[0]!.id;
    }
    const chosen = existingGroupChoices.value.find(g => g.id === server.existingGroupId);
    server.sessionAuthority = !chosen?.hasAuthority;
  } else if (mode === 'new') {
    server.sessionAuthority = true;
  } else if (mode === 'none') {
    const netHasAuth = existingNodes.value.some(n => n.network_id === server.groupId && n.session_authority);
    server.sessionAuthority = !netHasAuth;
  }
}

function onExistingGroupSelect(groupId: string) {
  server.existingGroupId = groupId;
  const chosen = existingGroupChoices.value.find(g => g.id === groupId);
  server.sessionAuthority = !chosen?.hasAuthority;
}

function validateStep1(): string {
  if (bot.platform === 'skip') return '';
  const id = bot.id.trim();
  if (!localID.test(id)) return '连接 ID 只能包含字母、数字、点、下划线和短横线，且以字母或数字开头。';
  if (existingConnections.value.some(c => c.id === id)) return `连接 ID「${id}」已存在，请换一个名称。`;

  if (bot.platform === 'qq.official') {
    if (bot.qqMode === 'scan' && !bot.tokenRef.trim()) {
      return '请先完成手机 QQ 扫码绑定，或切换至「手动填写」。';
    }
    if (!/^[1-9][0-9]{0,31}$/.test(bot.accountId.trim())) {
      return bot.qqMode === 'scan'
        ? '请先完成手机 QQ 扫码绑定，或切换至「手动填写」。'
        : '请填写有效的 QQ 官方机器人数字 AppID。';
    }
    if (!bot.tokenRef.trim() && !bot.rawSecret.trim()) {
      return bot.qqMode === 'scan'
        ? '请先完成手机 QQ 扫码绑定获取 AppSecret 凭据。'
        : '请填写 AppSecret（32–4096 字符）或 file:/env: 凭据引用。';
    }
    if (!bot.tokenRef.trim()) {
      const s = bot.rawSecret.trim();
      if (s.length < 32 || s.length > 4096 || /[\r\n\0]/.test(s)) {
        return 'AppSecret 长度须为 32 至 4096 字符，且不能包含换行或空字符。';
      }
    }
  } else if (bot.platform === 'onebot.v11') {
    if (!/^[1-9][0-9]{4,19}$/.test(bot.accountId.trim())) return 'OneBot v11 请填写正确的机器人 QQ 号。';
    if (!/^wss?:\/\/\S+$/i.test(bot.endpoint.trim())) return 'OneBot v11 WebSocket 地址须以 ws:// 或 wss:// 开头。';
    if (!bot.generateSecret && !bot.tokenRef.trim()) {
      const s = bot.rawSecret.trim();
      if (s.length < 32 || s.length > 4096 || /[\r\n\0]/.test(s)) {
        return 'Access Token 须为 32 至 4096 字符，或勾选自动生成随机密钥。';
      }
    }
  } else if (bot.platform === 'discord') {
    if (!/^[1-9][0-9]{5,22}$/.test(bot.accountId.trim())) return 'Discord 请填写数字 Application ID。';
    if (!bot.tokenRef.trim()) {
      const s = bot.rawSecret.trim();
      if (s.length < 32 || s.length > 4096 || /[\r\n\0]/.test(s)) {
        return 'Discord Bot Token 须为 32 至 4096 字符，或填写 file:/env: 凭据引用。';
      }
    }
  }
  return '';
}

function validateStep2(): string {
  if (!server.enabled) {
    return bot.platform === 'skip' ? '请至少配置机器人或服务器节点中的一项。' : '';
  }
  const nodeId = server.nodeId.trim();
  if (!localID.test(nodeId)) return '服务器节点 ID 格式无效。';
  if (existingNodes.value.some(n => n.id === nodeId)) return `服务器节点 ID「${nodeId}」已存在，请换一个名称。`;
  if (!localID.test(server.serverId.trim())) return '子服标识（server_id）格式无效。';

  if (server.groupMode === 'new') {
    const gid = server.groupId.trim();
    if (!localID.test(gid)) return '服务器组 ID 格式无效。';
    if (existingGroupChoices.value.some(g => g.id === gid)) return `服务器组或网络 ID「${gid}」已存在，请切换「加入已有服务器组」或更换 ID。`;
  } else if (server.groupMode === 'existing') {
    if (!server.existingGroupId) return '请选择要加入的服务器组。';
  } else {
    if (existingGroups.value.length > 0) return '当前已启用服务器组配置，请选择新建或加入已有服务器组。';
    if (!localID.test(server.groupId.trim())) return '所属网络 ID（network_id）格式无效。';
  }

  if (!server.generateToken) {
    const tok = server.rawToken.trim();
    if (!secretRef.test(tok) && (tok.length < 32 || tok.length > 4096 || /[\r\n\0]/.test(tok))) {
      return '桥接 Token 须为 32–4096 字符（不含换行），或填写 file:/env: 引用，或勾选自动随机生成。';
    }
  }
  return '';
}

function nextStep() {
  error.value = '';
  const msg = validateStep1();
  if (msg) {
    error.value = msg;
    return;
  }
  step.value = 2;
}

function safeSecretStem(rawId: string, fallback: string): string {
  let base = rawId.replace(/[^A-Za-z0-9_.-]/g, '-').replace(/^\.+|\.+$/g, '');
  if (!base || /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(base.split('.')[0]!)) {
    base = fallback;
  }
  return base.slice(0, 44);
}

async function ensureSecret(
  cacheRef: typeof cachedBotSecret,
  prefix: string,
  rawValue: string
): Promise<{ reference: string; value: string; created: boolean }> {
  const key = `${prefix}::${rawValue}`;
  if (cacheRef.value && cacheRef.value.key === key) {
    return { reference: cacheRef.value.reference, value: cacheRef.value.value, created: true };
  }
  const api = configurationAPI();
  const base = safeSecretStem(prefix, 'secret');
  const candidate = `${base}.token`;
  let res: { reference: string; value?: string };
  try {
    res = await api.secret(candidate, rawValue);
  } catch (err) {
    const apiErr = err as ApiError;
    if (apiErr?.code !== 'REVISION_CONFLICT') throw err;
    res = await api.secret(`${base}-${Date.now().toString(36)}.token`, rawValue);
  }
  const resolvedValue = res.value ?? rawValue;
  cacheRef.value = { key, reference: res.reference, value: resolvedValue };
  return { reference: res.reference, value: resolvedValue, created: true };
}

async function saveAll() {
  if (busy.value) return;
  error.value = '';
  const s1 = validateStep1();
  if (s1) {
    step.value = 1;
    error.value = s1;
    return;
  }
  const s2 = validateStep2();
  if (s2) {
    error.value = s2;
    return;
  }

  busy.value = true;
  try {
    let botTokenRef = bot.tokenRef.trim();
    let botTokenPlain = '';
    let hasNewBotToken = false;
    if (bot.platform !== 'skip' && !botTokenRef) {
      const secretInput = bot.generateSecret ? '' : bot.rawSecret.trim();
      const created = await ensureSecret(cachedBotSecret, bot.id.trim(), secretInput);
      botTokenRef = created.reference;
      if (bot.generateSecret && created.value) {
        botTokenPlain = created.value;
        hasNewBotToken = true;
      }
    }

    let nodeTokenRef = '';
    let nodeTokenPlain = '';
    let hasNewToken = false;
    if (server.enabled) {
      if (server.generateToken) {
        const created = await ensureSecret(cachedNodeSecret, `node-${server.nodeId.trim()}`, '');
        nodeTokenRef = created.reference;
        nodeTokenPlain = created.value;
        hasNewToken = true;
      } else {
        const tok = server.rawToken.trim();
        if (secretRef.test(tok)) {
          nodeTokenRef = tok;
        } else {
          const created = await ensureSecret(cachedNodeSecret, `node-${server.nodeId.trim()}`, tok);
          nodeTokenRef = created.reference;
          nodeTokenPlain = created.value;
          hasNewToken = true;
        }
      }
    }

    const api = configurationAPI();
    let lastError: unknown;
    for (let attempt = 0; attempt < 2; attempt++) {
      const current = await api.settings();
      revision.value = current.revision;
      const nextConnections = clone(current.config.connections || []);
      const nextGroups = clone(current.config.server_groups || []);
      const nextNodes = clone(current.config.nodes || []);
      const patch: ConfigSectionPatch = {};

      if (bot.platform !== 'skip') {
        const conn: BotConnectionConfig = {
          id: bot.id.trim(),
          type: bot.platform,
          enabled: bot.enabled,
          endpoint: bot.platform === 'onebot.v11' ? bot.endpoint.trim() : '',
          token: botTokenRef,
          account_id: bot.accountId.trim(),
          allow_insecure_remote: bot.platform === 'onebot.v11' ? bot.allowInsecureRemote : false,
          options:
            bot.platform === 'qq.official'
              ? { sandbox: bot.sandbox, intents: bot.intents }
              : bot.platform === 'discord'
                ? { intents: bot.intents, shard: [0, 1] }
                : {},
        };
        nextConnections.push(conn);
        patch.connections = nextConnections;
      }

      let targetNetworkId = server.groupId.trim();
      let targetIdentityMode = server.identityMode;
      let groupCreated = false;

      if (server.enabled) {
        if (server.groupMode === 'new') {
          // Backfill any pre-existing implicit networks so Config.Validate passes.
          if (nextGroups.length === 0 && nextNodes.length > 0) {
            const seen = new Set<string>();
            for (const existing of nextNodes) {
              if (!seen.has(existing.network_id)) {
                seen.add(existing.network_id);
                nextGroups.push({
                  id: existing.network_id,
                  name: existing.network_id,
                  identity_mode: existing.identity_mode,
                  whitelist_enabled: true,
                });
              }
            }
          }
          nextGroups.push({
            id: targetNetworkId,
            name: server.groupName.trim() || targetNetworkId,
            identity_mode: server.identityMode,
            whitelist_enabled: server.whitelistEnabled,
          });
          patch.server_groups = nextGroups;
          groupCreated = true;
        } else if (server.groupMode === 'existing') {
          targetNetworkId = server.existingGroupId;
          const grp = nextGroups.find(g => g.id === targetNetworkId);
          const sample = nextNodes.find(n => n.network_id === targetNetworkId);
          targetIdentityMode = (grp?.identity_mode || sample?.identity_mode || server.identityMode) as Player['identity_mode'];
        }

        const alreadyHasAuth = nextNodes.some(n => n.network_id === targetNetworkId && n.session_authority);
        nextNodes.push({
          id: server.nodeId.trim(),
          network_id: targetNetworkId,
          server_id: server.serverId.trim(),
          token: nodeTokenRef,
          identity_mode: targetIdentityMode,
          session_authority: alreadyHasAuth ? false : server.sessionAuthority,
          login_gate: server.loginGate,
          actions: [...server.actions],
        });
        patch.nodes = nextNodes;
      }

      try {
        await api.saveSections(patch, current.revision);
        lastError = null;
        Object.assign(savedSummary, {
          botSaved: bot.platform !== 'skip',
          botId: bot.id.trim(),
          botType: bot.platform !== 'skip' ? bot.platform : '',
          botToken: botTokenPlain,
          botTokenRef,
          hasNewBotToken,
          groupSaved: groupCreated,
          groupId: targetNetworkId,
          nodeSaved: server.enabled,
          nodeId: server.nodeId.trim(),
          networkId: targetNetworkId,
          serverId: server.serverId.trim(),
          identityMode: targetIdentityMode,
          bridgeToken: nodeTokenPlain,
          bridgeTokenRef: nodeTokenRef,
          hasNewToken,
        });
        break;
      } catch (err) {
        lastError = err;
        if (err instanceof ApiError && err.code === 'REVISION_CONFLICT' && attempt === 0) {
          continue;
        }
        throw err;
      }
    }
    if (lastError) throw lastError;

    setDismissed(true);
    await props.context.refresh().catch(() => {});
    stage.value = 'done';
  } catch (err) {
    error.value = err instanceof Error ? err.message : '保存快速配置失败，请检查输入后重试';
  } finally {
    busy.value = false;
  }
}

async function copyText(field: string, value: string) {
  if (!value) return;
  try {
    await navigator.clipboard?.writeText(value);
    copiedField.value = field;
    window.setTimeout(() => {
      if (copiedField.value === field) copiedField.value = '';
    }, 1800);
  } catch {
    /* ignore clipboard failure */
  }
}

function identityModeLabel(mode?: string): string {
  if (mode === 'online') return '正版验证';
  if (mode === 'forwarded') return '代理转发';
  if (mode === 'offline') return '离线模式';
  return mode || '—';
}

function finish(routeId?: string) {
  emit('close');
  if (routeId) emit('navigate', routeId);
}

function onModalClose() {
  if (stage.value === 'done' && (savedSummary.hasNewToken || savedSummary.hasNewBotToken)) return;
  if (stage.value === 'prompt' && dontShowAgain.value) setDismissed(true);
  emit('close');
}

onMounted(() => {
  if (stage.value === 'wizard') {
    void loadCurrentConfig();
  }
});
</script>

<template>
  <UiModal
    :title="modalTitle"
    :subtitle="modalSubtitle"
    :size="stage === 'prompt' ? 'sm' : 'lg'"
    :dismissible="modalDismissible"
    :busy="busy"
    :error="error"
    @close="onModalClose"
  >
    <template v-if="stage === 'prompt'">
      <div class="quickstart-welcome">
        <p class="muted">
          引导你在一个窗口内完成：选择并绑定聊天机器人（QQ 官方支持扫码一键创建）、创建服务器组或游戏节点，并一次性获取服务器桥接 Token。
        </p>
        <ul class="quickstart-highlights">
          <li>QQ 官方机器人支持手机扫码自动填入 <code>AppID</code> 与 <code>AppSecret</code></li>
          <li>保存后立即热重载生效，无需手动修改 YAML 或重启 Core</li>
          <li>支持在顶部工具栏随时重新打开「快速开始」</li>
        </ul>
        <UiCheckbox v-model="dontShowAgain" label="下次打开时不再自动弹出" />
      </div>
    </template>

    <template v-else-if="stage === 'wizard'">
      <p v-if="loading" class="loading" role="status">正在读取当前配置…</p>

      <div v-else-if="step === 1" class="quickstart-body">
        <div class="quickstart-platform-grid">
          <button
            v-for="card in platformCards"
            :key="card.id"
            type="button"
            :class="['type-card', bot.platform === card.id && 'active']"
            @click="selectPlatform(card.id)"
          >
            <span class="type-card-icon"><AppIcon :name="card.icon" /></span>
            <div class="type-card-copy">
              <strong>{{ card.title }}</strong>
              <div class="actions"><UiBadge tone="accent">{{ card.tag }}</UiBadge></div>
              <small>{{ card.desc }}</small>
            </div>
            <span v-if="bot.platform === card.id" class="type-card-check" aria-hidden="true">
              <AppIcon name="check" />
            </span>
          </button>
        </div>

        <template v-if="bot.platform !== 'skip'">
          <div class="form-grid">
            <UiField
              label="连接 ID *"
              :model-value="bot.id"
              placeholder="qq-main"
              hint="用于后续消息路由引用。"
              @update:model-value="val => (bot.id = String(val))"
            />
            <UiField
              v-if="bot.platform !== 'qq.official' || bot.qqMode === 'manual' || bot.boundViaQr"
              :label="bot.platform === 'qq.official' ? '应用 AppID *' : bot.platform === 'discord' ? 'Application ID *' : '机器人 QQ 号 *'"
              :model-value="bot.accountId"
              :readonly="bot.platform === 'qq.official' && bot.boundViaQr"
              :placeholder="bot.platform === 'qq.official' ? '开放平台数字 AppID' : bot.platform === 'discord' ? 'Discord 应用 ID' : '机器人 QQ 号'"
              @update:model-value="val => (bot.accountId = String(val))"
            />
          </div>

          <template v-if="bot.platform === 'qq.official'">
            <div class="group-tabs">
              <button
                type="button"
                :class="['group-tab', bot.qqMode === 'scan' && 'active']"
                @click="bot.qqMode = 'scan'; if (!bot.boundViaQr) { bot.accountId = ''; bot.rawSecret = ''; bot.tokenRef = ''; } error = ''"
              >
                扫码一键创建（推荐）
              </button>
              <button
                type="button"
                :class="['group-tab', bot.qqMode === 'manual' && 'active']"
                @click="bot.qqMode = 'manual'; error = ''"
              >
                手动填写 AppID / AppSecret
              </button>
            </div>

            <QQOfficialQuickBind
              v-if="bot.qqMode === 'scan'"
              :active="false"
              @bound="onQQBound"
            />

            <template v-else>
              <UiSecretField
                label="AppSecret / 凭据引用 *"
                :model-value="bot.rawSecret || bot.tokenRef"
                placeholder="粘贴 32 位以上 AppSecret 或填写 file:qq-main.secret"
                @update:model-value="val => {
                  const t = val.trim();
                  if (t.startsWith('file:') || t.startsWith('env:') || !t) {
                    bot.tokenRef = t;
                    bot.rawSecret = '';
                  } else {
                    bot.tokenRef = '';
                    bot.rawSecret = t;
                  }
                }"
              />
              <UiCheckbox v-model="bot.sandbox" label="使用沙盒环境" />
            </template>
          </template>

          <template v-else-if="bot.platform === 'onebot.v11'">
            <UiField
              label="正向 WebSocket 地址 *"
              :model-value="bot.endpoint"
              placeholder="ws://127.0.0.1:3001"
              @update:model-value="val => (bot.endpoint = String(val))"
            />
            <UiSecretField
              label="Access Token / 凭据引用 *"
              :model-value="bot.generateSecret ? '（保存时自动生成 64 位随机密钥）' : (bot.rawSecret || bot.tokenRef)"
              :readonly="bot.generateSecret"
              placeholder="粘贴 32 位以上密钥，或点击右侧随机生成"
              @update:model-value="val => {
                bot.generateSecret = false;
                const t = val.trim();
                if (t.startsWith('file:') || t.startsWith('env:') || !t) {
                  bot.tokenRef = t;
                  bot.rawSecret = '';
                } else {
                  bot.tokenRef = '';
                  bot.rawSecret = t;
                }
              }"
            >
              <template #append>
                <button type="button" @click="bot.generateSecret = !bot.generateSecret; bot.rawSecret = ''">
                  {{ bot.generateSecret ? '改为手填' : '随机生成' }}
                </button>
              </template>
            </UiSecretField>
            <UiCheckbox
              v-model="bot.allowInsecureRemote"
              label="允许远程明文连接（ws://，连接局域网或非本机协议端时需开启）"
            />
          </template>

          <template v-else-if="bot.platform === 'discord'">
            <UiSecretField
              label="Bot Token / 凭据引用 *"
              :model-value="bot.rawSecret || bot.tokenRef"
              placeholder="粘贴 Discord Bot Token，或填写 file:discord.token"
              @update:model-value="val => {
                const t = val.trim();
                if (t.startsWith('file:') || t.startsWith('env:') || !t) {
                  bot.tokenRef = t;
                  bot.rawSecret = '';
                } else {
                  bot.tokenRef = '';
                  bot.rawSecret = t;
                }
              }"
            />
          </template>

          <UiCheckbox v-model="bot.enabled" label="保存后立即启用此机器人" />
        </template>
      </div>

      <div v-else class="quickstart-body">
        <UiCheckbox v-model="server.enabled" label="同时创建游戏服务器节点" />

        <div v-if="!server.enabled" class="notice">
          <strong>{{ bot.platform === 'skip' ? '请至少选择一项配置' : '本次仅保存机器人配置' }}</strong>
          <p>
            {{
              bot.platform === 'skip'
                ? '你已跳过机器人配置且未勾选创建游戏服务器节点，请勾选上方选项或返回上一步选择机器人平台。'
                : '将跳过创建服务器群组与节点，后续可随时在「服务器群组」和「服务器管理」中添加。'
            }}
          </p>
        </div>

        <template v-if="server.enabled">
          <div class="group-tabs">
            <button
              type="button"
              :class="['group-tab', server.groupMode === 'new' && 'active']"
              @click="onGroupModeChange('new')"
            >
              新建服务器群组
            </button>
            <button
              v-if="existingGroupChoices.length > 0"
              type="button"
              :class="['group-tab', server.groupMode === 'existing' && 'active']"
              @click="onGroupModeChange('existing')"
            >
              加入已有群组
            </button>
            <button
              v-if="existingGroups.length === 0"
              type="button"
              :class="['group-tab', server.groupMode === 'none' && 'active']"
              @click="onGroupModeChange('none')"
            >
              不显式建组
            </button>
          </div>

          <div v-if="server.groupMode === 'new'" class="form-grid">
            <UiField
              label="服务器群组标识 *"
              :model-value="server.groupId"
              placeholder="main"
              hint="仅支持字母、数字、点、下划线和短横线。"
              @update:model-value="val => (server.groupId = String(val))"
            />
            <UiField
              label="服务器群组名称"
              :model-value="server.groupName"
              placeholder="主服"
              @update:model-value="val => (server.groupName = String(val))"
            />
            <UiSelect
              label="验证模式 *"
              :model-value="server.identityMode"
              :items="[
                { value: 'offline', label: 'offline（离线模式）' },
                { value: 'online', label: 'online（正版模式）' },
                { value: 'forwarded', label: 'forwarded（代理转发模式）' },
              ]"
              @update:model-value="val => (server.identityMode = val as Player['identity_mode'])"
            />
            <UiCheckbox v-model="server.whitelistEnabled" label="启用绑定白名单" />
          </div>

          <div v-else-if="server.groupMode === 'existing'" class="form-grid">
            <UiSelect
              label="选择已有服务器群组 *"
              :model-value="server.existingGroupId"
              :items="existingGroupChoices.map(g => ({ value: g.id, label: g.label }))"
              @update:model-value="val => onExistingGroupSelect(String(val))"
            />
            <UiField
              label="继承的验证模式"
              :model-value="effectiveIdentityMode"
              :readonly="true"
              hint="同一服务器群组下的节点必须使用相同的验证模式。"
            />
          </div>

          <div v-else class="form-grid">
            <UiField
              label="所属群组标识 *"
              :model-value="server.groupId"
              placeholder="main"
              hint="对应节点配置中的 network_id。"
              @update:model-value="val => (server.groupId = String(val))"
            />
            <UiSelect
              label="验证模式 *"
              :model-value="server.identityMode"
              :items="[
                { value: 'offline', label: 'offline（离线模式）' },
                { value: 'online', label: 'online（正版模式）' },
                { value: 'forwarded', label: 'forwarded（代理转发模式）' },
              ]"
              @update:model-value="val => (server.identityMode = val as Player['identity_mode'])"
            />
          </div>

          <div class="form-grid">
            <UiField
              label="节点标识 *"
              :model-value="server.nodeId"
              placeholder="survival"
              hint="填写到游戏端插件的 node_id。"
              @update:model-value="val => (server.nodeId = String(val))"
            />
            <UiField
              label="子服标识 *"
              :model-value="server.serverId"
              placeholder="survival"
              hint="填写到游戏端插件的 server_id。"
              @update:model-value="val => (server.serverId = String(val))"
            />
          </div>

          <UiSecretField
            label="节点桥接 Token *"
            :model-value="server.generateToken ? '（保存后将自动生成 64 位随机 Token 并一次性展示）' : server.rawToken"
            :readonly="server.generateToken"
            placeholder="输入 32 位以上自定义 Token 或 file:/env: 引用"
            @update:model-value="val => { server.generateToken = false; server.rawToken = val; }"
          >
            <template #append>
              <button type="button" @click="server.generateToken = !server.generateToken; server.rawToken = ''">
                {{ server.generateToken ? '改为手填' : '随机生成' }}
              </button>
            </template>
          </UiSecretField>

          <div class="choice-list">
            <UiCheckbox v-model="server.loginGate" label="启用登录准入检查（拦截未绑定/黑名单玩家）" />
            <UiCheckbox
              v-model="server.sessionAuthority"
              :disabled="effectiveAuthorityLocked"
              :label="effectiveAuthorityLocked ? '设为会话主节点（该群组已存在主节点）' : '设为会话主节点（负责同步全组在线玩家）'"
            />
          </div>
        </template>
      </div>
    </template>

    <template v-else>
      <div class="quickstart-done">
        <div class="notice">
          <strong>保存成功</strong>
          <p>
            <span v-if="savedSummary.botSaved">机器人 <code>{{ savedSummary.botId }}</code> 已保存并热更新生效；</span>
            <span v-if="savedSummary.groupSaved">服务器群组 <code>{{ savedSummary.groupId }}</code> 已创建；</span>
            <span v-if="savedSummary.nodeSaved">服务器节点 <code>{{ savedSummary.nodeId }}</code> 已创建。</span>
          </p>
        </div>

        <div v-if="savedSummary.botSaved && savedSummary.hasNewBotToken" class="quickstart-token-card">
          <div class="quickstart-token-head">
            <strong>请将以下 Access Token 填入 OneBot 协议端</strong>
            <UiBadge tone="warning">密钥仅展示这一次</UiBadge>
          </div>
          <div class="quickstart-kv-list">
            <div class="quickstart-kv-row">
              <span>凭据引用</span>
              <code>{{ savedSummary.botTokenRef }}</code>
            </div>
            <div class="quickstart-kv-row quickstart-token-highlight">
              <span>Access Token（明文）</span>
              <code class="generated-password-code">{{ savedSummary.botToken }}</code>
              <button type="button" class="primary" @click="copyText('botToken', savedSummary.botToken)">
                <AppIcon name="copy" :size="14" />
                {{ copiedField === 'botToken' ? '已复制' : '复制 Token' }}
              </button>
            </div>
          </div>
        </div>

        <div v-if="savedSummary.nodeSaved" class="quickstart-token-card">
          <div class="quickstart-token-head">
            <strong>请前往游戏服务器配置以下连接参数</strong>
            <UiBadge v-if="savedSummary.hasNewToken" tone="warning">密钥仅展示这一次</UiBadge>
          </div>

          <p v-if="isLoopbackListener" class="notice warning">
            检测到当前 Core 监听本机回环地址。若游戏服务器部署在另一台主机或公网，请前往「配置与凭据 → 网络监听与安全」切换为局域网/公网监听地址，并使用可达的 <code>ws://</code> / <code>wss://</code> 地址。
          </p>

          <div class="quickstart-kv-list">
            <div class="quickstart-kv-row">
              <span>游戏服连接地址</span>
              <code>{{ bridgeEndpoint }}</code>
              <button type="button" @click="copyText('endpoint', bridgeEndpoint)">
                <AppIcon name="copy" :size="14" />
                {{ copiedField === 'endpoint' ? '已复制' : '复制' }}
              </button>
            </div>
            <div class="quickstart-kv-row">
              <span>节点标识</span>
              <code>{{ savedSummary.nodeId }}</code>
              <button type="button" @click="copyText('nodeId', savedSummary.nodeId)">
                <AppIcon name="copy" :size="14" />
                {{ copiedField === 'nodeId' ? '已复制' : '复制' }}
              </button>
            </div>
            <div class="quickstart-kv-row">
              <span>所属群组</span>
              <code>{{ savedSummary.networkId }}</code>
              <button type="button" @click="copyText('networkId', savedSummary.networkId)">
                <AppIcon name="copy" :size="14" />
                {{ copiedField === 'networkId' ? '已复制' : '复制' }}
              </button>
            </div>
            <div class="quickstart-kv-row">
              <span>子服标识 / 验证模式</span>
              <code>{{ savedSummary.serverId }} / {{ identityModeLabel(savedSummary.identityMode) }}</code>
            </div>
            <div class="quickstart-kv-row">
              <span>插件认证信息</span>
              <code>X-SBU-Client: sbu-bridge-v1 · X-SBU-Node-ID: {{ savedSummary.nodeId }} · Authorization: Bearer &lt;密钥&gt;</code>
              <small class="muted quickstart-kv-note">一般游戏端插件只需填写上方的连接地址、节点标识和连接密钥即可；自定义客户端按此请求头鉴权。</small>
            </div>
            <div v-if="savedSummary.hasNewToken" class="quickstart-kv-row quickstart-token-highlight">
              <span>连接密钥（明文）</span>
              <code class="generated-password-code">{{ savedSummary.bridgeToken }}</code>
              <button type="button" class="primary" @click="copyText('token', savedSummary.bridgeToken)">
                <AppIcon name="copy" :size="14" />
                {{ copiedField === 'token' ? '已复制' : '复制密钥' }}
              </button>
            </div>
            <div v-else class="quickstart-kv-row">
              <span>连接密钥引用</span>
              <code>{{ savedSummary.bridgeTokenRef }}</code>
            </div>
          </div>
        </div>

        <div v-if="savedSummary.botType === 'qq.official'" class="qq-bind-checklist">
          <strong>QQ 官方机器人最后 2 步</strong>
          <ul>
            <li>在手机 QQ「联系人 → 机器人」将机器人添加到群聊，再进入群设置 → 机器人设置 → 选择「获取群内全部消息」并开启「允许机器人主动在群聊内发言」。</li>
            <li>若连接提示 IP 不在白名单，请在 <a href="https://q.qq.com/" target="_blank" rel="noopener noreferrer">QQ 开放平台 ↗</a>「开发 → 开发设置 → IP 白名单」添加 Core 所在服务器的公网出口 IP。</li>
            <li>完成入群并 @ 机器人一次后，前往「消息路由」从已观察会话绑定 <code>group_openid</code>（切勿开启离开自动解绑）。</li>
          </ul>
        </div>
      </div>
    </template>

    <template #footer>
      <template v-if="stage === 'prompt'">
        <button type="button" @click="dismissPrompt">暂不设置</button>
        <button type="button" class="primary" @click="startWizard">开始配置</button>
      </template>

      <template v-else-if="stage === 'wizard'">
        <button
          v-if="step === 1 && enteredFromPrompt"
          type="button"
          :disabled="busy"
          @click="stage = 'prompt'; error = ''"
        >
          返回
        </button>
        <button type="button" :disabled="busy" @click="step === 1 ? emit('close') : (step = 1)">
          {{ step === 1 ? '取消' : '上一步' }}
        </button>
        <button
          v-if="step === 1"
          type="button"
          class="primary"
          :disabled="loading || busy"
          @click="nextStep"
        >
          下一步：配置服务器
        </button>
        <button
          v-else
          type="button"
          class="primary"
          :disabled="loading || busy || (!server.enabled && bot.platform === 'skip')"
          @click="saveAll"
        >
          {{ step2SubmitLabel }}
        </button>
      </template>

      <template v-else>
        <button v-if="savedSummary.nodeSaved" type="button" @click="finish('nodes')">前往服务器列表</button>
        <button v-if="savedSummary.botSaved" type="button" @click="finish('routes')">前往消息路由</button>
        <button type="button" class="primary" @click="finish()">我已保存，完成</button>
      </template>
    </template>
  </UiModal>
</template>
