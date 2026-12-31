<script setup lang="ts">
import { computed, reactive } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiChoices from '@/components/UiChoices.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTable from '@/components/UiTable.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import UiUpload from '@/components/UiUpload.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { clone, date, json, safeLink } from '@/utils/format';
import { pluginsAPI, type PluginRecord } from './api';
import type { AppContext, Grant, RenderResult } from '@/types/api';

interface RuntimeNetwork {
  id: string;
  identity_mode?: string;
  nodes?: Array<{ id: string; server_id?: string }>;
  routes?: string[];
}

const capabilityNames: Record<string, string> = {
  events: '订阅事件',
  commands: '注册命令',
  timers: '定时运行',
  storage: '保存插件数据',
  'bindings.read': '读取绑定',
  'bindings.write': '修改绑定与白名单',
  'players.read': '读取玩家资料',
  'inventory.read': '读取背包快照',
  'messages.send': '发送机器人消息',
  'render.request': '生成图片',
  'render.provider': '提供渲染数据',
  'game.chat.send': '发送游戏消息',
  'game.player.kick': '踢出玩家',
  'game.command.execute': '执行控制台命令',
  'game.inventory.read': '采集背包',
  'game.tps.read': '读取 TPS',
  'game.permission.check': '查询权限',
  'game.placeholder.resolve': '解析占位符',
};

const stateNames: Record<string, string> = {
  running: '运行中',
  disabled: '已停用',
  failed: '运行失败',
  starting: '启动中',
  stopped: '已停止',
};

const emptyGrant = (): Grant => ({
  capabilities: [],
  networks: [],
  routes: [],
  nodes: [],
});

const props = defineProps<{
  context: AppContext;
}>();

const s = reactive<{
  plugins: PluginRecord[];
  plugin: PluginRecord | null;
  version: string;
  configuration: string;
  grant: Grant;
  provider: string;
  request: string;
  result: unknown;
  original: string;
}>({
  plugins: [],
  plugin: null,
  version: '',
  configuration: '{}',
  grant: emptyGrant(),
  provider: '',
  request: '{}',
  result: null,
  original: '',
});

const draft = () => json([s.version, s.configuration, s.grant]);
const dirty = () => !!s.plugin && draft() !== s.original;

const view = usePage(props.context, {
  load,
  dirty,
});

const api = pluginsAPI(view.signal);

const selectedVersion = computed(() =>
  s.plugin?.versions.find(item => item.revision === s.version)
);
const projectSource = computed(() => safeLink(selectedVersion.value?.manifest.project_url));

const runtimeNetworks = computed(
  () => props.context.state.networks as unknown as RuntimeNetwork[]
);
const networkChoices = computed(() => runtimeNetworks.value.map(network => ({ id: network.id })));
const allowedNetworks = computed(() =>
  runtimeNetworks.value.filter(network => s.grant.networks.includes(network.id))
);
const nodeChoices = computed(() =>
  allowedNetworks.value.flatMap(network =>
    (network.nodes || []).map(node => ({ value: node.id, label: `${node.id} · ${network.id}` }))
  )
);
const routeChoices = computed(() =>
  [...new Set(allowedNetworks.value.flatMap(network => network.routes || []))].map(id => ({ id }))
);

const versionChoices = computed(() =>
  (s.plugin?.versions || []).map(item => ({
    value: item.revision,
    label: `${item.manifest.version} · ${date(item.imported_at)}`,
  }))
);
const capabilityChoices = computed(() =>
  (selectedVersion.value?.manifest.capabilities || []).map(id => ({
    value: id,
    label: `${capabilityNames[id] || id} (${id})`,
  }))
);
const providerChoices = computed(() =>
  (selectedVersion.value?.manifest.providers || []).map(id => ({ id }))
);

async function load() {
  s.plugins = (await api.list()).items;
}

async function choosePlugin(id: string) {
  if (dirty() && !(await askConfirm({
    title: '放弃未保存的插件修改？',
    message: '重新读取或切换插件会丢弃未保存的配置与授权。确定继续吗？',
    confirmLabel: '放弃并切换',
    cancelLabel: '继续编辑',
    danger: true,
  }))) return;
  const plugin = await api.get(id);
  s.plugin = plugin;
  s.version = plugin.active_revision || plugin.versions.at(-1)?.revision || '';
  s.configuration = json(plugin.configuration ?? {});
  const grant: Grant = { ...emptyGrant(), ...clone(plugin.grant || emptyGrant()) };
  grant.capabilities ||= [];
  grant.networks ||= [];
  grant.routes ||= [];
  grant.nodes ||= [];
  s.grant = grant;
  s.provider = '';
  s.result = null;
  s.original = draft();
}

function changeNetworks(values: string[]) {
  s.grant.networks = values;
  const activeNodes = new Set(nodeChoices.value.map(item => item.value));
  const activeRoutes = new Set(routeChoices.value.map(item => item.id));
  s.grant.nodes = s.grant.nodes.filter(id => activeNodes.has(id));
  s.grant.routes = s.grant.routes.filter(id => activeRoutes.has(id));
}

function changeVersion(value: string) {
  s.version = value;
  const declared = selectedVersion.value?.manifest.capabilities || [];
  s.grant.capabilities = s.grant.capabilities.filter(capability => declared.includes(capability));
  s.provider = '';
  s.result = null;
}

function parseJSON(text: string, label: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`${label}必须是有效的 JSON`);
  }
}

function handleImport(files: File[]) {
  view.run(async () => {
    const file = files[0];
    if (!file) return;
    if (file.size > 64 * 1024 * 1024) throw new Error('插件包不能超过 64 MiB');
    if (dirty() && !(await askConfirm({
      title: '放弃未保存的插件修改？',
      message: '导入后需要重新读取插件，当前未保存的配置与授权会被放弃。确定继续吗？',
      confirmLabel: '放弃并导入',
      cancelLabel: '取消',
      danger: true,
    }))) return;
    const result = await api.import(file);
    await load();
    // The explicit decision above covers a replacement of this draft.
    s.plugin = null;
    await choosePlugin(result.id);
    view.notify('插件包已导入，请核对版本和授权。');
  });
}

function enablePlugin() {
  view.run(async () => {
    if (!s.plugin) return;
    const configuration = parseJSON(s.configuration, '插件配置');
    s.plugin = await api.enable(s.plugin.id, s.plugin.revision, {
      version_revision: s.version,
      grant: clone(s.grant),
      configuration,
    });
    s.original = draft();
    await load();
    view.notify('插件已启用。');
  });
}

function disablePlugin() {
  view.run(async () => {
    if (!s.plugin) return;
    s.plugin = await api.disable(s.plugin.id, s.plugin.revision);
    await load();
    view.notify('插件已停用，可以修改配置与授权。');
  });
}

function removePlugin() {
  view.run(async () => {
    if (!s.plugin) return;
    if (!(await askConfirm({
      title: `卸载插件「${s.plugin.id}」？`,
      message: '将移除该插件包文件，插件数据与最后配置会保留。',
      confirmLabel: '确认卸载',
      cancelLabel: '保留',
      danger: true,
    }))) return;
    await api.remove(s.plugin.id, s.plugin.revision);
    s.plugin = null;
    await load();
    view.notify('插件包已卸载。');
  });
}

function invokeProvider() {
  view.run(async () => {
    if (!s.plugin) return;
    s.result = null;
    s.result = await api.provider(s.plugin.id, s.provider, parseJSON(s.request, '请求'));
  });
}

function sendToTemplatesPreview() {
  props.context.state.previewData = s.result as unknown as RenderResult;
  props.context.navigate('templates');
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="本地插件">
      <p class="muted">
        导入你信任的插件 ZIP。插件初次导入后停用，选择能力和目标范围后再启用；插件配置由各插件自己的 schema 校验。
      </p>
      <UiUpload
        label="导入插件 ZIP"
        accept=".zip"
        :multiple="false"
        :disabled="view.task.busy"
        @select="handleImport"
      />
      <UiTable
        v-if="s.plugins.length"
        :headers="['插件', '运行状态', '丢弃事件', '最后错误', '操作']"
        :has-rows="s.plugins.length > 0"
      >
        <tr v-for="item in s.plugins" :key="item.id">
          <td>{{ item.id }}</td>
          <td>
            <UiBadge :tone="item.state === 'running' ? 'success' : item.last_error ? 'danger' : ''">
              {{ stateNames[item.state || ''] || item.state || '已停用' }}
            </UiBadge>
          </td>
          <td>{{ item.dropped || 0 }}</td>
          <td>{{ item.last_error || '—' }}</td>
          <td>
            <div class="actions">
              <button type="button" @click="view.run(() => choosePlugin(item.id))">
                {{ item.id === s.plugin?.id ? '重新读取' : '管理' }}
              </button>
            </div>
          </td>
        </tr>
      </UiTable>
      <UiEmpty
        v-else
        title="尚未导入插件"
        text="ZIP 根目录需要 plugin.json 和清单声明的 JavaScript 入口。"
      />
    </UiCard>

    <UiCard v-if="s.plugin" :title="`插件管理 · ${s.plugin.id}`">
      <p class="muted">
        插件在 Core 进程中执行。停用后可以切换版本、修改配置和授权；未选择的能力与范围不会授予。
      </p>
      <fieldset class="page-fields" :disabled="!!s.plugin.enabled">
        <UiSelect
          label="包版本"
          :model-value="s.version"
          :items="versionChoices"
          @update:model-value="changeVersion"
        />
        <p v-if="selectedVersion" class="muted">
          {{ selectedVersion.manifest.name }} · 作者：{{ selectedVersion.manifest.author }} · 许可：{{ selectedVersion.manifest.license }}
        </p>
        <p v-if="projectSource">
          <a :href="projectSource" target="_blank" rel="noopener noreferrer">插件项目来源</a>
        </p>
        <UiChoices
          label="允许的能力"
          :model-value="s.grant.capabilities"
          :items="capabilityChoices"
          @update:model-value="v => { s.grant.capabilities = v; }"
        />
        <UiChoices
          label="允许的游戏网络"
          :model-value="s.grant.networks"
          :items="networkChoices"
          @update:model-value="changeNetworks"
        />
        <div class="form-grid">
          <UiChoices
            label="允许的节点"
            :model-value="s.grant.nodes"
            :items="nodeChoices"
            @update:model-value="v => { s.grant.nodes = v; }"
          />
          <UiChoices
            label="允许的消息路由"
            :model-value="s.grant.routes"
            :items="routeChoices"
            @update:model-value="v => { s.grant.routes = v; }"
          />
        </div>
        <p class="muted">
          先选择网络，再选择该网络内的节点和路由。列表使用当前运行配置，新增或修改并保存后会立即同步更新。
        </p>
        <UiTextarea
          label="插件配置 JSON"
          :model-value="s.configuration"
          :rows="10"
          @update:model-value="v => { s.configuration = v; }"
        />
        <details v-if="selectedVersion?.manifest.config_schema">
          <summary>查看插件配置要求</summary>
          <UiPre :value="selectedVersion.manifest.config_schema" />
        </details>
      </fieldset>

      <details v-if="selectedVersion">
        <summary>命令与数据提供器声明</summary>
        <UiPre
          :value="{
            commands: selectedVersion.manifest.commands || [],
            providers: selectedVersion.manifest.providers || [],
          }"
        />
      </details>

      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!!s.plugin.enabled || !selectedVersion"
          @click="enablePlugin"
        >
          按所选权限启用
        </button>
        <button
          type="button"
          :disabled="!s.plugin.enabled"
          @click="disablePlugin"
        >
          停用
        </button>
        <button
          type="button"
          class="danger"
          :disabled="!!s.plugin.enabled"
          @click="removePlugin"
        >
          卸载包
        </button>
      </div>
    </UiCard>

    <UiCard v-if="s.plugin && selectedVersion?.manifest.providers?.length" title="插件数据提供器">
      <UiSelect
        label="提供器"
        :model-value="s.provider"
        :items="providerChoices"
        @update:model-value="v => { s.provider = v; s.result = null; }"
      />
      <UiTextarea
        label="请求 JSON"
        :model-value="s.request"
        @update:model-value="v => { s.request = v; s.result = null; }"
      />
      <div class="actions">
        <button
          type="button"
          :disabled="!s.provider || s.plugin.state !== 'running' || s.version !== s.plugin.active_revision"
          @click="invokeProvider"
        >
          读取数据
        </button>
      </div>
      <UiPre v-if="s.result !== null" :value="s.result" />
      <div class="actions">
        <button
          type="button"
          :disabled="s.result === null"
          @click="sendToTemplatesPreview"
        >
          用于模板预览
        </button>
      </div>
    </UiCard>
  </PageShell>
</template>
