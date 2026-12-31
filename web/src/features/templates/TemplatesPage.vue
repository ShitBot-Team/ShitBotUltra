<script setup lang="ts">
import { computed, reactive } from 'vue';
import NetworkPicker from '@/components/NetworkPicker.vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiBanner from '@/components/UiBanner.vue';
import UiCard from '@/components/UiCard.vue';
import UiEmpty from '@/components/UiEmpty.vue';
import UiField from '@/components/UiField.vue';
import UiPre from '@/components/UiPre.vue';
import UiSelect from '@/components/UiSelect.vue';
import UiTextarea from '@/components/UiTextarea.vue';
import UiUpload from '@/components/UiUpload.vue';
import { usePage } from '@/composables/usePage';
import { askConfirm } from '@/composables/useConfirm';
import { date, json, safeLink } from '@/utils/format';
import { templatesAPI, type TemplateManifest, type TemplateRecord } from './api';
import type { AppContext, RenderResult } from '@/types/api';

interface RuntimeNetwork {
  id: string;
  nodes?: Array<{ id: string; server_id: string }>;
}

const builtinProviders = ['core.online', 'core.profile', 'core.inventory', 'core.performance'].map(
  id => ({ id })
);

const props = defineProps<{
  context: AppContext;
}>();

const initialPreviewData = json(props.context.state.previewData ?? {});
props.context.state.previewData = null;

const s = reactive<{
  templates: TemplateRecord[];
  template: TemplateRecord | null;
  templateRevision: string;
  templateFiles: string[];
  templateFile: string;
  templateText: string;
  templateDirty: boolean;
  renderData: string;
  provider: string;
  providerPlayer: string;
  providerServer: string;
  defaultCSS: string;
  defaultTheme: string;
  defaultLocale: string;
  imageURL: string;
  imageResult: RenderResult | null;
  defaultsOriginal: string;
}>({
  templates: [],
  template: null,
  templateRevision: '',
  templateFiles: [],
  templateFile: '',
  templateText: '',
  templateDirty: false,
  renderData: initialPreviewData,
  provider: 'core.online',
  providerPlayer: '',
  providerServer: '',
  defaultCSS: '',
  defaultTheme: '{}',
  defaultLocale: 'zh-CN',
  imageURL: '',
  imageResult: null,
  defaultsOriginal: '',
});

const defaultsDraft = () => json([s.defaultCSS, s.defaultTheme, s.defaultLocale]);
const dirty = () => s.templateDirty || (!!s.template && defaultsDraft() !== s.defaultsOriginal);

function clearPreview() {
  if (s.imageURL) URL.revokeObjectURL(s.imageURL);
  s.imageURL = '';
  s.imageResult = null;
}

const view = usePage(props.context, {
  load: loadTemplates,
  dirty,
  dispose: clearPreview,
});

const api = templatesAPI(view.signal);

const selectedVersion = computed(() =>
  s.template?.versions.find(item => item.revision === s.templateRevision)
);
const projectSource = computed(() => safeLink(selectedVersion.value?.manifest.project_url));
const versionItems = computed(() =>
  (s.template?.versions || []).map(v => ({
    value: v.revision,
    label: `${v.manifest.version} · ${v.revision.slice(0, 12)}${v.builtin ? ' · 内置' : ''}`,
  }))
);
const fileItems = computed(() => s.templateFiles.map(id => ({ id })));
const currentNetwork = computed(
  () => view.network() as unknown as RuntimeNetwork | undefined
);
const serverItems = computed(() =>
  [...new Set((currentNetwork.value?.nodes || []).map(node => node.server_id))].map(id => ({ id }))
);

function activeManifest(item: TemplateRecord): TemplateManifest | undefined {
  return (
    item.versions?.find(v => v.revision === item.published)?.manifest ||
    item.versions?.[0]?.manifest
  );
}

function parseJSON(text: string, label: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`${label}必须是有效的 JSON`);
  }
}

async function loadTemplates() {
  s.templates = (await api.list()).items;
}

async function loadTemplateFiles() {
  if (!s.template) return;
  s.templateFiles = (await api.files(s.template.id, s.templateRevision)).items;
}

async function chooseTemplate(id: string) {
  if (dirty() && !(await askConfirm({
    title: '放弃未保存的模板草稿？',
    message: '切换模板会丢弃未保存的文件与样式草稿。确定继续吗？',
    confirmLabel: '放弃并切换',
    cancelLabel: '继续编辑',
    danger: true,
  }))) return;
  s.template = await api.get(id);
  clearPreview();
  s.templateRevision =
    s.template.draft || s.template.published || s.template.versions[0]?.revision || '';
  s.defaultCSS = s.template.defaults?.css || '';
  s.defaultTheme = json(s.template.defaults?.theme ?? {});
  s.defaultLocale = s.template.defaults?.locale || 'zh-CN';
  s.templateFile = '';
  s.templateText = '';
  s.templateDirty = false;
  s.defaultsOriginal = defaultsDraft();
  await loadTemplateFiles();
}

async function readTemplateFile(name: string) {
  if (!name || !s.template) return;
  if (s.templateDirty && !(await askConfirm({
    title: '放弃未保存的文件草稿？',
    message: '读取文件会覆盖当前未保存的文件草稿。确定继续吗？',
    confirmLabel: '放弃并读取',
    cancelLabel: '继续编辑',
    danger: true,
  }))) return;
  const data = await api.file(s.template.id, s.templateRevision, name);
  s.templateFile = name;
  s.templateText = data.text;
  s.templateDirty = false;
}

async function loadPreviewImage(result: RenderResult) {
  const blob = await api.image(result.resource_id);
  clearPreview();
  s.imageURL = URL.createObjectURL(blob);
  s.imageResult = result;
}

function onNetworkChange() {
  s.providerServer = '';
  s.renderData = '{}';
  clearPreview();
}

function handleImport(files: File[]) {
  view.run(async () => {
    const file = files[0];
    if (!file) return;
    if (file.size > 64 * 1024 * 1024) throw new Error('模板包不能超过 64 MiB');
    if (dirty() && !(await askConfirm({
      title: '放弃未保存的模板草稿？',
      message: '导入后将重新读取模板，当前未保存的文件与样式草稿会被放弃。确定继续吗？',
      confirmLabel: '放弃并导入',
      cancelLabel: '取消',
      danger: true,
    }))) return;
    const value = await api.import(file);
    await loadTemplates();
    s.templateDirty = false;
    s.template = null;
    await chooseTemplate(value.id);
  });
}

function onSelectVersion(value: string) {
  view.run(async () => {
    if (!value) return;
    if (s.templateDirty && !(await askConfirm({
      title: '放弃未保存的文件草稿？',
      message: '切换版本会丢弃当前未保存的草稿。确定继续吗？',
      confirmLabel: '放弃并切换',
      cancelLabel: '继续编辑',
      danger: true,
    }))) return;
    s.templateRevision = value;
    clearPreview();
    s.templateFile = '';
    s.templateText = '';
    s.templateDirty = false;
    await loadTemplateFiles();
  });
}

function publishSelected() {
  view.run(async () => {
    if (!s.template) return;
    if (!(await askConfirm({
      title: `发布模板「${s.template.id}」？`,
      message: '确定将当前选中的内容版本设为线上发布版本吗？',
      confirmLabel: '确认发布',
      cancelLabel: '取消',
    }))) return;
    s.template = await api.publish(s.template.id, s.template.revision, s.templateRevision);
    await loadTemplates();
    view.notify('模板发布版本已更新。');
  });
}

function restoreBuiltin() {
  view.run(async () => {
    if (!s.template) return;
    if (!(await askConfirm({
      title: '恢复内置模板？',
      message: '将把发布版本恢复为最近的内置模板（历史草稿仍会保留）。',
      confirmLabel: '确认恢复',
      cancelLabel: '取消',
      danger: true,
    }))) return;
    s.template = await api.restore(s.template.id, s.template.revision);
    await loadTemplates();
    view.notify('已恢复内置发布版本，历史草稿仍保留。');
  });
}

function saveDraft() {
  view.run(async () => {
    if (!s.template) return;
    if (!s.templateFile) throw new Error('请指定文件路径');
    s.template = await api.draft(
      s.template.id,
      s.template.revision,
      s.templateRevision,
      { [s.templateFile]: s.templateText }
    );
    s.templateRevision = s.template.draft;
    s.templateDirty = false;
    await loadTemplateFiles();
    await loadTemplates();
    view.notify('草稿已保存，尚未改变发布版本。');
  });
}

function deleteDraftFile() {
  view.run(async () => {
    if (!s.template || !s.templateFile) return;
    if (!(await askConfirm({
      title: '删除草稿文件？',
      message: `确定在新草稿中删除「${s.templateFile}」？`,
      confirmLabel: '确认删除',
      cancelLabel: '取消',
      danger: true,
    }))) return;
    s.template = await api.draft(
      s.template.id,
      s.template.revision,
      s.templateRevision,
      { [s.templateFile]: null }
    );
    s.templateRevision = s.template.draft;
    s.templateFile = '';
    s.templateText = '';
    s.templateDirty = false;
    await loadTemplateFiles();
    await loadTemplates();
  });
}

function saveDefaults() {
  view.run(async () => {
    if (!s.template) return;
    s.template = await api.defaults(s.template.id, s.template.revision, {
      theme: parseJSON(s.defaultTheme, '主题'),
      css: s.defaultCSS,
      locale: s.defaultLocale,
    });
    s.defaultsOriginal = defaultsDraft();
    view.notify('样式已保存，后续渲染将使用这些默认值。');
  });
}

function fetchProviderData() {
  view.run(async () => {
    const networkId = props.context.state.network;
    if (!networkId) throw new Error('请选择游戏网络');
    if (['core.profile', 'core.inventory'].includes(s.provider) && !s.providerPlayer) {
      throw new Error('请填写玩家名');
    }
    if (s.provider === 'core.inventory' && !s.providerServer) {
      throw new Error('请选择背包所在服务器');
    }
    clearPreview();
    s.renderData = json(
      await api.provider(s.provider, {
        network_id: networkId,
        player_name: s.providerPlayer,
        server_id: s.providerServer,
      })
    );
  });
}

function generatePreview() {
  view.run(async () => {
    if (!s.template) return;
    if (s.templateDirty) throw new Error('请先保存文件草稿，再生成预览');
    clearPreview();
    const result = await api.render({
      template_id: s.template.id,
      revision: s.templateRevision,
      data: parseJSON(s.renderData, '渲染数据'),
      ignore_defaults: true,
      theme: parseJSON(s.defaultTheme, '主题'),
      css: s.defaultCSS,
      locale: s.defaultLocale,
    });
    await loadPreviewImage(result);
    view.notify('图片已生成；临时资源有效期 10 分钟。');
  });
}
</script>

<template>
  <PageShell :task="view.task">
    <UiBanner
      v-if="!context.state.rendering.enabled"
      tone="warning"
      title="图片渲染器未配置或未启用"
      description="当前无法生成模板预览图片，机器人指令会自动回退为文字回复；你仍然可以在这里管理与编辑模板。"
    >
      <template #action>
        <button type="button" class="primary" @click="context.navigate('rendering')">
          前往安装 / 配置 ChromeHeadlessShell
        </button>
      </template>
    </UiBanner>

    <UiCard title="模板目录">
      <p class="muted">
        ZIP 根目录需要 template.json 与 HTML 入口。导入后先预览，再选择发布；旧版本可以重新发布以回滚。
      </p>
      <UiUpload
        label="导入模板 ZIP"
        accept=".zip"
        :multiple="false"
        :disabled="view.task.busy"
        @select="handleImport"
      />
      <div v-if="s.templates.length" class="entity-grid">
        <article
          v-for="item in s.templates"
          :key="item.id"
          :class="['entity-card', s.template?.id === item.id && 'selected']"
        >
          <div class="actions">
            <h3>{{ activeManifest(item)?.name || item.id }}</h3>
            <UiBadge v-if="activeManifest(item)?.version" tone="accent">
              v{{ activeManifest(item)!.version }}
            </UiBadge>
          </div>
          <p class="muted">
            {{ activeManifest(item) ? `${item.id} · 作者：${activeManifest(item)!.author}` : item.id }}
          </p>
          <div class="actions">
            <UiBadge :tone="item.published ? 'success' : ''">
              {{ item.published ? `已发布 · ${item.published.slice(0, 12)}` : '未发布' }}
            </UiBadge>
            <UiBadge>{{ `${item.versions?.length || 0} 个版本` }}</UiBadge>
          </div>
          <div class="actions">
            <button
              type="button"
              :class="{ primary: s.template?.id !== item.id }"
              @click="view.run(() => chooseTemplate(item.id))"
            >
              {{ s.template?.id === item.id ? '当前编辑中' : '管理与预览' }}
            </button>
          </div>
        </article>
      </div>
      <UiEmpty
        v-else
        title="尚未安装模板"
        text="导入本地 HTML/CSS 模板包后即可编辑与发布。"
      />
    </UiCard>

    <UiCard v-if="s.template" :title="`模板版本 · ${s.template.id}`">
      <UiSelect
        label="内容版本"
        :model-value="s.templateRevision"
        :items="versionItems"
        @update:model-value="onSelectVersion"
      />
      <p v-if="selectedVersion" class="muted">
        {{ selectedVersion.manifest.name }} · 作者：{{ selectedVersion.manifest.author }} · 许可：{{ selectedVersion.manifest.license }}
      </p>
      <p v-if="projectSource">
        <a :href="projectSource" target="_blank" rel="noopener noreferrer">模板项目来源</a>
      </p>
      <UiPre
        v-if="selectedVersion?.manifest.attributions?.length"
        :value="selectedVersion.manifest.attributions"
      />
      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!s.templateRevision || s.templateDirty"
          @click="publishSelected"
        >
          发布所选版本
        </button>
        <button
          type="button"
          :disabled="!s.template.versions.some(v => v.builtin)"
          @click="restoreBuiltin"
        >
          恢复内置版本
        </button>
      </div>
      <p v-if="s.templateDirty" class="muted">
        有未保存的文件内容。先保存为新草稿，再发布或生成预览。
      </p>
    </UiCard>

    <UiCard v-if="s.template" title="文件草稿">
      <UiSelect
        label="读取包内文件"
        :model-value="s.templateFile"
        :items="fileItems"
        @update:model-value="value => view.run(() => readTemplateFile(value))"
      />
      <UiField
        label="文件路径（也可填写新文件路径）"
        :model-value="s.templateFile"
        @update:model-value="v => { s.templateFile = String(v); s.templateDirty = true; clearPreview(); }"
      />
      <UiTextarea
        label="文件内容"
        :model-value="s.templateText"
        :rows="16"
        @update:model-value="v => { s.templateText = v; s.templateDirty = true; clearPreview(); }"
      />
      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!s.templateDirty || !s.templateFile"
          @click="saveDraft"
        >
          保存为新草稿
        </button>
        <button
          type="button"
          class="danger"
          @click="deleteDraftFile"
        >
          删除草稿文件
        </button>
      </div>
    </UiCard>

    <UiCard v-if="s.template" title="默认样式">
      <div class="form-grid">
        <UiTextarea
          label="主题 JSON"
          :model-value="s.defaultTheme"
          :rows="6"
          @update:model-value="v => { s.defaultTheme = v; clearPreview(); }"
        />
        <UiTextarea
          label="自定义 CSS"
          :model-value="s.defaultCSS"
          :rows="6"
          @update:model-value="v => { s.defaultCSS = v; clearPreview(); }"
        />
        <UiField
          label="语言"
          :model-value="s.defaultLocale"
          @update:model-value="v => { s.defaultLocale = String(v); clearPreview(); }"
        />
      </div>
      <div class="actions">
        <button
          type="button"
          :disabled="defaultsDraft() === s.defaultsOriginal"
          @click="saveDefaults"
        >
          保存默认样式
        </button>
      </div>
    </UiCard>

    <UiCard v-if="s.template" title="渲染预览">
      <p class="muted">
        {{
          context.state.rendering.enabled
            ? '预览使用所选内容版本与当前样式草稿，可以先预览再保存默认样式。文件编辑须先保存为新草稿。'
            : '尚未配置 Chromium。请在“渲染设置”配置浏览器路径与版本并保存启用后即可预览。'
        }}
      </p>
      <div class="form-grid">
        <NetworkPicker :context="context" @change="onNetworkChange" />
        <UiSelect
          label="内置数据来源"
          :model-value="s.provider"
          :items="builtinProviders"
          @update:model-value="v => { s.provider = v; }"
        />
        <UiField
          label="玩家名（资料 / 背包）"
          :model-value="s.providerPlayer"
          @update:model-value="v => { s.providerPlayer = String(v); }"
        />
        <UiSelect
          label="服务器（背包）"
          :model-value="s.providerServer"
          :items="serverItems"
          @update:model-value="v => { s.providerServer = v; }"
        />
      </div>
      <div class="actions">
        <button type="button" @click="fetchProviderData">读取数据快照</button>
      </div>
      <UiTextarea
        label="渲染数据 JSON"
        :model-value="s.renderData"
        :rows="12"
        @update:model-value="v => { s.renderData = v; clearPreview(); }"
      />
      <div class="actions">
        <button
          type="button"
          class="primary"
          :disabled="!context.state.rendering.enabled || s.templateDirty || !s.templateRevision"
          @click="generatePreview"
        >
          生成预览图片
        </button>
      </div>
    </UiCard>

    <UiCard v-if="s.imageURL" title="图片预览">
      <img class="preview" :src="s.imageURL" alt="模板渲染结果">
      <p v-if="s.imageResult" class="muted">
        {{ s.imageResult.width }} × {{ s.imageResult.height }} · {{ Math.ceil(s.imageResult.size / 1024) }} KiB · 生成于 {{ date(s.imageResult.created_at) }}
      </p>
      <div class="actions">
        <a
          :href="s.imageURL"
          :download="`template-preview.${s.imageResult?.mime === 'image/jpeg' ? 'jpg' : 'png'}`"
        >
          下载预览图片
        </a>
        <button type="button" @click="clearPreview">关闭预览</button>
      </div>
    </UiCard>
  </PageShell>
</template>
