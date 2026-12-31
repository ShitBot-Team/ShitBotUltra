<script setup lang="ts">
import { computed } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiTable from '@/components/UiTable.vue';
import { usePage } from '@/composables/usePage';
import { date, formatVersion, safeLink } from '@/utils/format';
import type { AppContext } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

const view = usePage(props.context, {
  load: () => props.context.refresh(),
});

const renderingLabel = computed(() => {
  if (props.context.state.rendering.enabled) return '已启用';
  return props.context.state.browser?.managed?.installed ? '已安装未启用' : '未配置';
});

function repoLink(path = ''): string | undefined {
  return safeLink(`https://github.com/ShitBot-Team/ShitBotUltra/${path}`);
}

const templatesLink = safeLink('https://github.com/BaizhouziYou/easybot-image-templates');
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="ShitBotUltra">
      <p>Copyright (C) 2026 ShitBot-Team and contributors.</p>
      <p class="muted">
        Core 管理控制台 · {{ formatVersion(context.state.status.version) }}
      </p>
      <p>
        <a :href="repoLink('')" target="_blank" rel="noopener noreferrer">项目源码</a>
        ·
        <a :href="repoLink('blob/main/LICENSE')" target="_blank" rel="noopener noreferrer">AGPL-3.0-only 许可</a>
        ·
        <a :href="repoLink('blob/main/THIRD_PARTY_NOTICES.md')" target="_blank" rel="noopener noreferrer">第三方声明</a>
      </p>
      <p class="muted">
        若你使用修改后的发行版，请向发行者获取该版本对应的源码。
      </p>
    </UiCard>

    <UiCard title="运行实例">
      <dl class="detail-list">
        <dt>Core 版本</dt>
        <dd>{{ formatVersion(context.state.status.version) }}</dd>
        <dt>Bridge 协议</dt>
        <dd>v{{ context.state.status.bridge_protocol_version || 1 }}</dd>
        <dt>启动时间</dt>
        <dd>{{ date(context.state.status.started_at) }}</dd>
        <dt>数据库引擎</dt>
        <dd>{{ (context.state.status.host_metrics?.database_driver || 'sqlite').toUpperCase() }}</dd>
        <dt>渲染服务</dt>
        <dd>
          <UiBadge :tone="context.state.rendering.enabled ? 'success' : ''">
            {{ renderingLabel }}
          </UiBadge>
        </dd>
      </dl>
    </UiCard>

    <UiCard title="第三方致谢">
      <UiTable
        :headers="['组件', '作者 / 项目', '许可']"
        :has-rows="true"
      >
        <tr>
          <td>Vue 3</td>
          <td>Evan You 与 Vue contributors</td>
          <td>MIT</td>
        </tr>
        <tr>
          <td>Tailwind CSS v4</td>
          <td>Tailwind Labs and contributors</td>
          <td>MIT</td>
        </tr>
        <tr>
          <td>@lucide/vue</td>
          <td>Lucide Contributors</td>
          <td>ISC</td>
        </tr>
        <tr>
          <td>baizhou.online / profile / performance 模板</td>
          <td>
            <a :href="templatesLink" target="_blank" rel="noopener noreferrer">BaiZhouziYou / EasyBot Image Templates</a>
          </td>
          <td>AGPL-3.0-only；附加说明随模板保留</td>
        </tr>
      </UiTable>
      <p class="muted">
        控制台界面由 ShitBotUltra 自行实现。各图片模板的来源、许可与署名可在模板详情中查看。
      </p>
    </UiCard>
  </PageShell>
</template>
