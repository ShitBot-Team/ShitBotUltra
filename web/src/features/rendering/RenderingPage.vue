<script setup lang="ts">
import { computed, reactive, watch } from 'vue';
import AppIcon, { type IconName } from '@/components/AppIcon.vue';
import PageShell from '@/components/PageShell.vue';
import SettingsToolbar from '@/components/SettingsToolbar.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiBanner from '@/components/UiBanner.vue';
import UiCard from '@/components/UiCard.vue';
import UiField from '@/components/UiField.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { useSettings } from '@/composables/useSettings';
import { date, json } from '@/utils/format';
import { renderingAPI, type RenderingTemplateSummary } from './api';
import type {
  AppContext,
  BrowserProbeResult,
  BrowserSourceID,
  BrowserState,
  BrowserVersionItem,
  RenderingConfig,
} from '@/types/api';

type BadgeTone = '' | 'success' | 'warning' | 'danger' | 'error' | 'accent';
type TemplateKey = 'online_template' | 'profile_template' | 'inventory_template' | 'performance_template';

const localID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/;

const templateFields: Array<[TemplateKey, string]> = [
  ['online_template', '在线玩家列表'],
  ['profile_template', '玩家资料'],
  ['inventory_template', '玩家背包'],
  ['performance_template', '服务器性能'],
];

const sourceCards: Array<{
  id: BrowserSourceID;
  title: string;
  tag: string;
  subtitle: string;
  icon: IconName;
}> = [
  {
    id: 'npmmirror',
    title: '国内镜像 (npmmirror)',
    tag: '推荐 · 加速',
    subtitle: '适合国内网络环境，快速拉取 Chrome for Testing 官方镜像包。',
    icon: 'download',
  },
  {
    id: 'official',
    title: 'Google 官方源',
    tag: 'Chrome for Testing',
    subtitle: '直连 Google 存储桶与 Chrome for Testing 清单。',
    icon: 'shield',
  },
  {
    id: 'custom',
    title: '自定义 HTTPS 地址',
    tag: 'ZIP 直链',
    subtitle: '填写企业内网或私有镜像提供的 ChromeHeadlessShell ZIP 地址。',
    icon: 'link',
  },
];

const taskPhases: Record<string, [string, BadgeTone]> = {
  idle: ['空闲', ''],
  downloading: ['正在下载', 'warning'],
  extracting: ['安全解压中', 'warning'],
  probing: ['CDP 版本探测中', 'warning'],
  ready: ['安装完成', 'success'],
  failed: ['下载 / 安装失败', 'danger'],
  canceled: ['已取消', ''],
};

const props = defineProps<{
  context: AppContext;
}>();

const state = reactive<{
  templates: RenderingTemplateSummary[];
  browser: BrowserState | null;
  versions: BrowserVersionItem[];
  versionsSource: string;
  source: BrowserSourceID;
  version: string;
  customURL: string;
  customSHA256: string;
  autoApply: boolean;
  probeResult: BrowserProbeResult | null;
}>({
  templates: [],
  browser: null,
  versions: [],
  versionsSource: '',
  source: 'npmmirror',
  version: 'stable',
  customURL: '',
  customSHA256: '',
  autoApply: true,
  probeResult: null,
});

const view = usePage(props.context, {
  load: () => settings.load(),
  dirty: () => settings.dirty(),
});

const api = renderingAPI(view.signal);

const settings = useSettings(props.context, view, 'rendering', {
  onLoad: async () => {
    const [templatesResult, browserResult] = await Promise.all([
      api.templates(),
      api.browserState().catch(() => props.context.state.browser),
    ]);
    state.templates = templatesResult.items || [];
    if (browserResult) {
      state.browser = browserResult;
      props.context.state.browser = browserResult;
    }
  },
  validate: rendering => {
    if (!!rendering.browser_path !== !!rendering.browser_version) {
      throw new Error('浏览器路径与精确版本需要同时填写，或同时留空');
    }
    const limits: Array<[keyof Pick<RenderingConfig, 'concurrency' | 'queue_size' | 'timeout_seconds'>, string, number, number]> = [
      ['concurrency', '并发数', 1, 4],
      ['queue_size', '队列长度', 1, 64],
      ['timeout_seconds', '任务超时', 1, 120],
    ];
    for (const [key, name, min, max] of limits) {
      if (!Number.isInteger(rendering[key]) || rendering[key] < min || rendering[key] > max) {
        throw new Error(`${name}需要是 ${min}–${max} 范围内的整数`);
      }
    }
    for (const [key, name] of templateFields) {
      if (!localID.test(rendering[key])) {
        throw new Error(`${name}模板需要有效的模板 ID`);
      }
    }
  },
});

const rendering = computed(() => settings.state.draft);

watch(
  () => props.context.state.browser,
  value => {
    if (!value) return;
    const prevPhase = state.browser?.task?.phase;
    state.browser = value;
    if (prevPhase && prevPhase !== value.task?.phase && value.task?.phase === 'ready' && !settings.dirty()) {
      view.run(() => settings.load()).catch(() => {});
    }
  }
);

const bs = computed<BrowserState>(() => {
  return (
    state.browser ||
    props.context.state.browser || {
      platform: '',
      supported: true,
      runtime_enabled: false,
      managed: { installed: false, platform: '' },
      task: { phase: 'idle', progress: 0, downloaded_bytes: 0, total_bytes: 0 },
      sources: [],
    }
  );
});

const managed = computed(() => bs.value.managed || { installed: false, platform: '' });
const task = computed(
  () => bs.value.task || { phase: 'idle' as const, progress: 0, downloaded_bytes: 0, total_bytes: 0 }
);
const downloading = computed(() =>
  ['downloading', 'extracting', 'probing'].includes(task.value.phase)
);
const phaseBadge = computed<[string, BadgeTone]>(
  () => taskPhases[task.value.phase] || [task.value.phase || '空闲', '']
);
const configMatchesManaged = computed(
  () =>
    managed.value.installed &&
    bs.value.configured_browser_path === managed.value.executable &&
    bs.value.configured_browser_version === managed.value.browser_version &&
    bs.value.runtime_enabled
);

const versionSelectItems = computed(() =>
  state.versions.map(item => ({
    value: item.version,
    label: `${item.version} · ${item.channel || 'Release'}${item.recommended ? '（推荐）' : ''}`,
  }))
);

function templateOptions(value: string) {
  const items = state.templates
    .filter(item => item.published)
    .map(item => ({ id: item.id, label: item.id }));
  if (value && !items.some(item => item.id === value)) {
    items.unshift({ id: value, label: `${value} · 当前值，未找到已发布版本` });
  }
  return items;
}

function selectSource(id: BrowserSourceID) {
  state.source = id;
  if (id === 'custom' && state.version === 'stable') state.version = 'custom';
  if (id !== 'custom' && state.version === 'custom') state.version = 'stable';
}

async function refreshBrowser() {
  const fresh = await api.browserState();
  state.browser = fresh;
  props.context.state.browser = fresh;
  props.context.state.rendering = {
    ...props.context.state.rendering,
    enabled: !!fresh.runtime_enabled,
    browser_path: fresh.runtime_browser_path || '',
    browser_version: fresh.runtime_browser_version || '',
  };
}

async function fetchVersions() {
  if (state.source === 'custom') return;
  const list = await api.browserVersions(state.source);
  state.versions = list.items || [];
  state.versionsSource = list.source;
  const rec = state.versions.find(item => item.recommended) || state.versions[0];
  if (rec && (!state.version || state.version === 'stable')) state.version = rec.version;
  view.notify(
    state.versions.length
      ? `已获取 ${state.versions.length} 个可用 ChromeHeadlessShell 版本。`
      : '未找到当前平台的预编译版本。'
  );
}

async function startDownload() {
  const payload =
    state.source === 'custom'
      ? {
          source: 'custom',
          download_url: state.customURL.trim(),
          version: state.version === 'stable' ? 'custom' : state.version.trim(),
          sha256: state.customSHA256.trim(),
          apply: state.autoApply,
        }
      : {
          source: state.source,
          version: (state.version || 'stable').trim(),
          sha256: state.customSHA256.trim(),
          apply: state.autoApply,
        };
  const next = await api.downloadBrowser(payload);
  state.browser = next;
  props.context.state.browser = next;
  view.notify('ChromeHeadlessShell 下载任务已启动。');
}

async function cancelDownload() {
  const next = await api.cancelDownload();
  state.browser = next;
  props.context.state.browser = next;
  view.notify('已发送取消下载请求。');
}

async function probePath(targetPath: string, fillDraft = true) {
  const result = await api.probeBrowser(targetPath);
  state.probeResult = result;
  if (fillDraft && settings.state.draft) {
    settings.state.draft.browser_path = result.executable;
    settings.state.draft.browser_version = result.product;
  }
  view.notify(`探测成功：${result.product}`);
}

async function applyConfigNow(browserPath: string, browserVersion: string) {
  if (
    settings.dirty() &&
    !(await askConfirm({
      title: '应用浏览器配置并刷新？',
      message: '直接应用将保存浏览器路径和版本并刷新当前草稿，其他未保存改动会被重置。确定继续吗？',
      confirmLabel: '继续应用',
      cancelLabel: '取消',
      danger: true,
    }))
  ) {
    return;
  }
  const res = await api.applyBrowser(settings.state.revision, {
    browser_path: browserPath || '',
    browser_version: browserVersion || '',
  });
  if (settings.state.draft !== null) {
    settings.state.original = json(settings.state.draft);
  }
  await refreshBrowser();
  await settings.load();
  view.notify(res.live_enabled ? '已保存配置并立即启用图片渲染。' : '已保存配置。');
}

function updateRenderingField<K extends keyof RenderingConfig>(key: K, value: RenderingConfig[K]) {
  if (settings.state.draft) {
    settings.state.draft[key] = value;
  }
}

function probeCurrentPath() {
  if (!settings.state.draft) return Promise.resolve();
  return probePath(settings.state.draft.browser_path, true);
}

function applyCurrentConfig() {
  if (!settings.state.draft) return Promise.resolve();
  return applyConfigNow(settings.state.draft.browser_path, settings.state.draft.browser_version);
}

async function uninstallManaged() {
  if (
    !(await askConfirm({
      title: '卸载托管浏览器？',
      message: '确认卸载 Core 服务端托管的 ChromeHeadlessShell？若当前配置指向该浏览器，将同步清空路径并关闭渲染。',
      confirmLabel: '确认卸载',
      cancelLabel: '保留',
      danger: true,
    }))
  ) {
    return;
  }
  const next = await api.uninstallBrowser();
  state.browser = next;
  props.context.state.browser = next;
  state.probeResult = null;
  await settings.load();
  view.notify('已卸载托管 ChromeHeadlessShell。');
}
</script>

<template>
  <PageShell :task="view.task">
    <p v-if="!rendering" class="muted">正在读取配置…</p>
    <template v-else>
      <UiCard
        title="ChromeHeadlessShell 专用浏览器"
        subtitle="由 Core 直接托管并校验，解决路径配置与手动查找精确版本的繁琐问题。"
      >
        <div class="actions">
          <UiBadge :tone="bs.runtime_enabled ? 'success' : 'warning'">
            {{ bs.runtime_enabled ? '运行渲染：已启用' : '运行渲染：未启用' }}
          </UiBadge>
          <UiBadge :tone="managed.installed ? 'success' : ''">
            {{ managed.installed ? `专用浏览器：${managed.version}` : '专用浏览器：未安装' }}
          </UiBadge>
          <UiBadge v-if="bs.platform" :tone="bs.supported ? 'accent' : 'warning'">
            {{ `目标平台：${bs.platform}` }}
          </UiBadge>
        </div>

        <UiBanner
          v-if="!bs.supported"
          tone="warning"
          :title="`当前平台 (${bs.platform}) 暂不提供官方预编译 ChromeHeadlessShell`"
          description="你仍可使用“自定义 HTTPS ZIP 地址”下载自编译包，或在下方手动配置系统 Chromium / Chrome 路径。"
        />

        <div class="browser-hero-card">
          <div class="browser-hero-meta">
            <span class="browser-hero-icon" aria-hidden="true">
              <AppIcon name="image" />
            </span>
            <div class="browser-hero-copy">
              <div class="browser-hero-title">
                <strong>ChromeHeadlessShell</strong>
                <UiBadge :tone="managed.installed ? 'success' : ''">
                  {{ managed.installed ? '已安装' : '未安装' }}
                </UiBadge>
              </div>
              <template v-if="managed.installed">
                <p class="muted">
                  {{ `版本：${managed.version} · CDP 标识：${managed.browser_version || '未知'}` }}
                </p>
                <p class="muted">
                  {{ `位置：${managed.executable}${managed.installed_at ? ' · 安装于 ' + date(managed.installed_at) : ''}` }}
                </p>
              </template>
              <p v-else class="muted">
                Core 内置的轻量专用无头浏览器方案。一键下载解压到 data/browsers/ 后自动探测精确版本并启用图片渲染。
              </p>
            </div>
          </div>
          <div v-if="managed.installed" class="actions">
            <button
              v-if="!configMatchesManaged"
              type="button"
              class="primary"
              :disabled="downloading"
              @click="view.run(() => applyConfigNow('', ''))"
            >
              应用并启用
            </button>
            <button
              type="button"
              :disabled="downloading"
              @click="view.run(() => probePath('', true))"
            >
              重新探测版本
            </button>
            <button
              type="button"
              class="danger"
              :disabled="downloading"
              @click="view.run(uninstallManaged)"
            >
              卸载浏览器
            </button>
          </div>
        </div>

        <div v-if="task.phase && task.phase !== 'idle'" class="browser-progress-box">
          <div class="browser-progress-head">
            <div class="actions">
              <UiBadge :tone="phaseBadge[1]">{{ phaseBadge[0] }}</UiBadge>
              <UiBadge v-if="task.version">{{ task.version }}</UiBadge>
              <UiBadge v-if="task.source">{{ task.source }}</UiBadge>
            </div>
            <strong>{{ `${Math.round(task.progress || 0)}%` }}</strong>
          </div>
          <progress class="progress" :value="Math.round(task.progress || 0)" max="100" />
          <p class="muted">{{ task.message || task.error || '正在处理…' }}</p>
          <div v-if="downloading" class="actions">
            <button type="button" class="danger" @click="view.run(cancelDownload)">
              取消下载
            </button>
          </div>
        </div>

        <div class="form-section">
          <h3>下载与安装</h3>
          <div class="type-card-grid">
            <button
              v-for="item in sourceCards"
              :key="item.id"
              type="button"
              :class="['type-card', state.source === item.id && 'active']"
              :disabled="downloading"
              @click="selectSource(item.id)"
            >
              <span class="type-card-icon">
                <AppIcon :name="item.icon" />
              </span>
              <div class="type-card-copy">
                <strong>{{ item.title }}</strong>
                <div class="actions">
                  <UiBadge :tone="state.source === item.id ? 'accent' : ''">{{ item.tag }}</UiBadge>
                </div>
                <small>{{ item.subtitle }}</small>
              </div>
              <span v-if="state.source === item.id" class="type-card-check" aria-hidden="true">
                <AppIcon name="check" :size="12" />
              </span>
            </button>
          </div>

          <div v-if="state.source === 'custom'" class="form-grid">
            <UiField
              label="HTTPS ZIP 下载地址 *"
              :model-value="state.customURL"
              placeholder="https://example.com/chrome-headless-shell-linux64.zip"
              hint="仅允许安全 HTTPS 地址；需包含对应平台的 chrome-headless-shell 可执行文件。"
              @update:model-value="v => { state.customURL = String(v); }"
            />
            <UiField
              label="版本标识（可选）"
              :model-value="state.version"
              placeholder="142.0.7444.59 或 custom"
              @update:model-value="v => { state.version = String(v); }"
            />
          </div>
          <template v-else>
            <UiField
              label="目标版本号（默认 stable 自动获取最新稳定版）"
              :model-value="state.version"
              placeholder="stable 或例如 142.0.7444.59"
              hint="可保持 stable 一键下载，或先点击右侧获取官方/镜像清单中的具体版本。"
              @update:model-value="v => { state.version = String(v); }"
            >
              <template #append>
                <button
                  type="button"
                  :disabled="downloading || !bs.supported"
                  @click="view.run(fetchVersions)"
                >
                  获取可用版本
                </button>
              </template>
            </UiField>
            <UiSelect
              v-if="state.versions.length"
              :label="`已加载清单（${state.versionsSource} · ${state.versions.length} 个版本）`"
              :model-value="state.versions.some(item => item.version === state.version) ? state.version : ''"
              :items="versionSelectItems"
              placeholder="从列表快速选择版本"
              @update:model-value="value => { if (value) state.version = value; }"
            />
          </template>

          <details>
            <summary>高级校验选项（SHA-256 校验，可选）</summary>
            <UiField
              label="预期 ZIP 包 SHA-256（64 位十六进制，留空跳过）"
              :model-value="state.customSHA256"
              placeholder="可选：输入预期的 64 位小写十六进制 SHA-256 摘要"
              @update:model-value="v => { state.customSHA256 = String(v); }"
            />
          </details>

          <UiSwitchRow
            title="安装完成后自动写入配置并立即启用"
            subtitle="无需手动复制路径与 CDP 版本号，安装通过后即可直接预览和发送渲染图片。"
            :model-value="state.autoApply"
            :disabled="downloading"
            @update:model-value="v => { state.autoApply = v; }"
          />

          <div class="actions">
            <button
              type="button"
              class="primary"
              :disabled="downloading || (!bs.supported && state.source !== 'custom')"
              @click="view.run(startDownload)"
            >
              {{ downloading ? '下载与安装进行中…' : '一键下载并安装 ChromeHeadlessShell' }}
            </button>
            <button type="button" @click="view.run(refreshBrowser)">刷新状态</button>
          </div>
        </div>
      </UiCard>

      <UiCard title="手动浏览器路径与版本探测">
        <SettingsToolbar
          section="rendering"
          :revision="settings.state.revision"
          :dirty="settings.dirty()"
          :draft="settings.state.draft"
          :busy="view.task.busy"
          @save="view.run(() => settings.save())"
          @reload="view.run(() => settings.load(true))"
        />
        <div class="actions">
          <UiBadge :tone="bs.runtime_enabled ? 'success' : ''">
            {{ bs.runtime_enabled ? '当前运行配置：已启用' : '当前运行配置：未启用' }}
          </UiBadge>
          <UiBadge>
            {{ rendering.browser_path ? '配置文件：已设置浏览器' : '配置文件：未设置浏览器' }}
          </UiBadge>
        </div>
        <p class="muted">
          如果不使用上方托管 ChromeHeadlessShell，也可以填写本机 Chrome / Chromium 路径并点击“探测浏览器版本”自动识别精确 product 字符串。
        </p>
        <div class="form-grid">
          <UiField
            label="浏览器可执行文件路径"
            :model-value="rendering.browser_path"
            placeholder="data/browsers/.../chrome-headless-shell 或系统 Chrome / Chromium 路径"
            hint="支持绝对路径或相对 Core 配置目录的相对路径。"
            @update:model-value="v => updateRenderingField('browser_path', String(v))"
          />
          <UiField
            label="浏览器精确版本"
            :model-value="rendering.browser_version"
            placeholder="HeadlessChrome/142.0.7444.59 或 Chrome/实际版本号"
            hint="必须与 CDP Browser.getVersion 返回的 product 一致。"
            @update:model-value="v => updateRenderingField('browser_version', String(v))"
          />
        </div>
        <div class="actions">
          <button
            type="button"
            :disabled="downloading"
            @click="view.run(probeCurrentPath)"
          >
            探测当前路径版本 (CDP Probe)
          </button>
          <button
            type="button"
            :disabled="downloading || !rendering.browser_path || !rendering.browser_version"
            @click="view.run(applyCurrentConfig)"
          >
            应用并立即热启用
          </button>
        </div>
        <UiBanner
          v-if="state.probeResult"
          tone="success"
          :title="`已识别浏览器：${state.probeResult.product}`"
          :description="`解析路径：${state.probeResult.resolved_path}`"
        />
      </UiCard>

      <UiCard title="队列与资源">
        <div class="form-grid">
          <UiField
            label="并发渲染任务"
            type="number"
            :min="1"
            :max="4"
            :step="1"
            :model-value="rendering.concurrency"
            @update:model-value="v => updateRenderingField('concurrency', v as number)"
          />
          <UiField
            label="等待队列长度"
            type="number"
            :min="1"
            :max="64"
            :step="1"
            :model-value="rendering.queue_size"
            @update:model-value="v => updateRenderingField('queue_size', v as number)"
          />
          <UiField
            label="单个任务超时（秒）"
            type="number"
            :min="1"
            :max="120"
            :step="1"
            :model-value="rendering.timeout_seconds"
            @update:model-value="v => updateRenderingField('timeout_seconds', v as number)"
          />
        </div>
        <p class="muted">
          较高的并发需要更多内存。队列满或渲染失败时，会向机器人回复文字结果；保存后立即热更新生效并持久化至缓存与数据库。
        </p>
      </UiCard>

      <UiCard title="默认图片模板">
        <div class="form-grid">
          <UiSelect
            v-for="[key, name] in templateFields"
            :key="key"
            :label="name"
            :model-value="rendering[key]"
            :items="templateOptions(rendering[key])"
            @update:model-value="value => { if (value) updateRenderingField(key, value); }"
          />
        </div>
        <p class="muted">
          选择已发布的模板。当前值缺少已发布版本时会保留显示，可到模板管理导入并发布。
        </p>
        <div class="actions">
          <button type="button" @click="context.navigate('templates')">
            前往图片模板管理
          </button>
        </div>
      </UiCard>
    </template>
  </PageShell>
</template>
