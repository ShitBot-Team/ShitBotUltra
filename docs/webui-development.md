# WebUI 开发说明

源码位于 [web/src/](../web/src/)（Vue 3 `<script setup lang="ts">` + TypeScript + Tailwind CSS v4），构建产物提交到 [internal/webui/dist/](../internal/webui/dist/)，由 Go 编译时直接打进二进制。

受 CSP 限制，不要使用运行时模板编译、外链 CDN 或静态内联 `style="..."` 属性；动态样式尽量用 Tailwind 类名或 CSS 变量。

## 目录结构

| 路径 | 职责 |
| --- | --- |
| `web/src/app/routes.ts` | 侧边栏分组、图标和页面动态加载入口 |
| `web/src/composables/useSession.ts` | 登录状态、全局摘要、SSE 订阅与登出清理 |
| `web/src/app/{AppShell,LoginView}.vue` | 侧栏、顶栏、任务气泡与登录页 |
| `web/src/api/{client,core,events}.ts` | 统一请求封装（Bearer Token、取消、错误映射、SSE 重连） |
| `web/src/components/` | 通用组件及 `CollectionShell.vue` 列表编辑器 |
| `web/src/composables/{usePage,useSettings,useTheme}.ts` | 取消信号、防连点、未保存提示和分区 ETag 保存 |
| `web/src/features/<name>/` | 各功能页面（`*Page.vue` + `api.ts`） |
| `web/src/style.css` | Tailwind CSS v4 与主题样式 |

## 新增页面

先在后端和 [openapi.yaml](../api/admin/v1/openapi.yaml) 定义好接口，再在 `web/src/features/<name>/` 新建 `api.ts` 和 `*Page.vue`（列表配置页复用 `CollectionShell.vue`）：

```ts
// api.ts
import { request } from '@/api/client';

export function featureAPI(signal: AbortSignal) {
  return {
    list: () => request<{ items: Array<{ name: string }> }>('/example', { signal }),
  };
}
```

```vue
<!-- ExamplePage.vue -->
<script setup lang="ts">
import { ref } from 'vue';
import PageShell from '@/components/PageShell.vue';
import UiCard from '@/components/UiCard.vue';
import UiTable from '@/components/UiTable.vue';
import { usePage } from '@/composables/usePage';
import { featureAPI } from './api';
import type { AppContext } from '@/types/api';

const props = defineProps<{ context: AppContext }>();
const items = ref<Array<{ name: string }>>([]);

const view = usePage(props.context, {
  load: async (signal) => {
    items.value = (await featureAPI(signal).list()).items;
  },
});
</script>

<template>
  <PageShell :task="view.task">
    <UiCard title="功能记录">
      <UiTable :headers="['名称']" :has-rows="items.length > 0">
        <tr v-for="item in items" :key="item.name">
          <td>{{ item.name }}</td>
        </tr>
      </UiTable>
    </UiCard>
  </PageShell>
</template>
```

（若 `usePage` 实际通过 `view.signal` 传信号，记得在 `load` 回调内部再调用 `featureAPI(view.signal)`，别在 `usePage` 前引用未初始化的 `const api`。）最后在 `web/src/app/routes.ts` 加一条路由元数据。

## 开发约定

所有请求走 `api/client.ts`（同源 `/api/v1/`），不要把管理口令存进 `localStorage`、URL 或日志。收到 409（`REVISION_CONFLICT`）时保留草稿并提示冲突，不要静默重试覆盖。表单体现磁盘上的 `config.yaml`，在线状态和可执行动作以运行接口为准。外链经 `safeLink` 限制为 `http:` / `https:`，不要在控制台域内直接执行上传模板的 HTML/JS。

调试时在 `web/` 执行 `npm run dev`（注意 `web/vite.config.ts` 的 `/api` 代理默认指向 `http://127.0.0.1:8080`；本机 Core 若跑在默认 `17880`，可先用 `--port 8080` 启动 Core 或临时改代理端口）。提交前执行 `cd web && npm ci && npm run build` 更新 `internal/webui/dist/`，再运行 `go test ./internal/webui`。
