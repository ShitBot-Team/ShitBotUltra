<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import { coreAPI } from '@/api/core';
import PageShell from '@/components/PageShell.vue';
import SettingsToolbar from '@/components/SettingsToolbar.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiField from '@/components/UiField.vue';
import UiPre from '@/components/UiPre.vue';
import UiSecretField from '@/components/UiSecretField.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiStatusBadge from '@/components/UiStatusBadge.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import { usePage } from '@/composables/usePage';
import { useSettings } from '@/composables/useSettings';
import { configurationAPI } from './api';
import type { AppContext, DatabaseConfig, DatabaseStatus, Document, SecretCreateResult } from '@/types/api';

interface ConfigSaveResponse {
  document: Document;
  restart_required: boolean;
}

interface SecretResponse extends SecretCreateResult {
  value?: string;
}

const props = defineProps<{
  context: AppContext;
}>();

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

const configDirty = computed(() => s.text !== s.original);
const dirty = () => configDirty.value || dbSettings.dirty() || !!s.secretValue;
const validSecretName = computed(
  () =>
    /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(s.secretName) &&
    !s.secretName.endsWith('.') &&
    !/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/i.test(s.secretName.split('.')[0])
);

const dbStatus = ref<DatabaseStatus | null>(null);
const dbTestResult = ref('');

const view = usePage(props.context, {
  load,
  dirty,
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

async function load() {
  if (configDirty.value && !confirm('重新读取将丢弃当前配置草稿。继续？')) return;
  const [doc, status] = await Promise.all([
    api.document(),
    core.databaseStatus().catch(() => null),
  ]);
  s.text = s.original = doc.text;
  s.revision = doc.revision;
  dbStatus.value = status;
  await dbSettings.load();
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

function validateConfig() {
  view.run(async () => {
    await api.validate(s.text);
    view.notify('配置规则校验通过，尚未保存。');
  });
}

function saveConfig() {
  view.run(async () => {
    const result = (await api.save(s.text, s.revision)) as unknown as ConfigSaveResponse;
    s.text = s.original = result.document.text;
    s.revision = result.document.revision;
    props.context.state.restartRequired = result.restart_required;
    view.notify('配置已保存并备份。');
  });
}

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
    const minLen = s.secretName.endsWith('.dsn') ? 8 : 32;
    if (value && (value.length < minLen || value.length > 4096 || /[\r\n\0]/.test(value))) {
      throw new Error(`凭据内容须为 ${minLen}–4096 字符，不能包含换行`);
    }
    s.secret = (await api.secret(s.secretName, s.secretValue)) as unknown as SecretResponse;
    s.secretValue = '';
    s.revealSecret = false;
    view.notify('凭据已创建，请把下面的引用填入连接或数据库配置。');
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
      !confirm('关闭后刷新页面将无法打开控制台，需要通过管理 API 或重启宿主恢复。继续？')
    ) {
      return;
    }
    props.context.state.webui = await core.setWebUI(enabled);
    view.notify('本次会话的页面开关已更新。');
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
    view.notify('管理 Token 已更新并保存。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="数据库存储配置">
      <p class="muted">
        支持 SQLite（内置单文件）、MySQL 8+ 与 PostgreSQL 14+。修改驱动或连接串并保存后需重启 Core 生效；建议先在下方创建 <code>.dsn</code> 凭据文件（填入 <code>file:db.dsn</code>），避免把数据库密码明文放进 <code>config.yaml</code>。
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
          @save="view.run(async () => { await dbSettings.save(); const doc = await api.document(); s.text = s.original = doc.text; s.revision = doc.revision; })"
          @reload="view.run(() => dbSettings.load())"
        />
      </template>
    </UiCard>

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

    <UiCard title="创建连接凭据">
      <p class="muted">
        配置只保存 file: 或 env: 引用。先创建凭据，再把引用填写到服务器或机器人适配器表单；已存在的文件不会被覆盖。QQ 官方请粘贴应用的 AppSecret，留空生成的随机值用于自行管理的节点与 OneBot。
      </p>
      <div class="form-grid">
        <UiField
          label="凭据文件名"
          :model-value="s.secretName"
          placeholder="qq-official.secret"
          hint="1–64 位字母、数字、点、下划线或短横线，以字母或数字开头；不使用 Windows 设备名或以点结尾。"
          @update:model-value="v => { s.secretName = String(v); }"
        />
        <UiSecretField
          label="凭据内容（留空生成）"
          :model-value="s.secretValue"
          hint="手动填写时须为 32–4096 字符，不能包含换行。"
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

    <UiCard title="页面服务">
      <p class="muted">
        本次会话的页面开关不改变管理 API；下次启动的默认值由配置中的 webui 控制。
      </p>
      <div class="actions">
        <UiStatusBadge :value="context.state.webui.enabled ? 'enabled' : 'disabled'" />
        <button type="button" @click="toggleWebUI">
          {{ context.state.webui.enabled ? '关闭页面服务' : '开启页面服务' }}
        </button>
      </div>
    </UiCard>

    <UiCard title="修改管理员 Token">
      <p class="muted">
        更换用于登录 WebUI 与 Desktop 的管理 Token（不能为 admin123，至少 8 个字符）。
      </p>
      <form @submit.prevent="updateAdminToken">
        <div class="form-grid">
          <UiField
            label="新管理 Token"
            :model-value="s.adminNewToken"
            :type="s.revealAdminToken ? 'text' : 'password'"
            placeholder="输入新 Token 或留空点击右侧随机生成"
            @update:model-value="v => { s.adminNewToken = String(v); }"
          />
          <div class="actions">
            <button type="button" @click="generateAdminToken">随机生成</button>
            <button type="submit" class="primary">更新管理 Token</button>
          </div>
        </div>
      </form>
      <UiPre
        v-if="s.latestAdminToken"
        :value="`新管理 Token（请妥善保存）：${s.latestAdminToken}`"
      />
    </UiCard>
  </PageShell>
</template>
