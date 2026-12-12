# WebUI 功能开发指南

Core 控制台完全构建在 [web/src/](../web/src/) 的 **Vue 3 (`<script setup lang="ts">`) + TypeScript + Tailwind CSS v4** 之上，严格遵循内容安全策略（CSP）：**不使用运行时模板编译、不引入外链 CDN、不编写内联 `style` 属性**。执行 `npm run build` 后将打包输出到 [internal/webui/dist/](../internal/webui/dist/)，由 Go `embed.FS` 直接嵌入二进制。

---

## 目录职责划分

| 路径 | 职责说明 |
| --- | --- |
| `web/src/app/routes.ts` | 分组定义、导航图标与页面动态 `import()` 入口（新增页面只需改这里） |
| `web/src/composables/useSession.ts` | 登录状态、全局网络/连接摘要、SSE 事件订阅及登出清理 |
| `web/src/app/{AppShell,LoginView}.vue` | 侧边栏导航、顶部栏、后台任务气泡与登录页 |
| `web/src/api/{client,core,events}.ts` | 统一的 Bearer 请求客户端、超时/取消、错误码映射与 SSE 重连 |
| `web/src/components/` | 表单、表格、分页、上传、开关及 `CollectionShell.vue` 通用列表编辑器 |
| `web/src/composables/{usePage,useSettings,useTheme}.ts` | 页面级 `AbortSignal` 生命周期、忙碌锁、未保存提示与分区 ETag 表单保存 |
| `web/src/features/<name>/` | 各功能页面（`*Page.vue`）与接口适配（`api.ts`） |
| `web/src/style.css` | Tailwind CSS v4（`@import "tailwindcss";`）、主题变量与全局布局/组件样式 |

---

## 新增一个功能页面

1. **后端先行**：先在 Core 服务与 [api/admin/v1/openapi.yaml](../api/admin/v1/openapi.yaml) 定义接口与校验规则，再编写前端。
2. **创建模块**：在 `web/src/features/<name>/` 下新建 `*Page.vue` 和 `api.ts`。页面内部状态用局部 `reactive` / `ref` 管理，请求函数接收来自 `usePage(context)` 的 `view.signal`。
3. **遵循页面生命周期**：组件接收 `defineProps<{ context: AppContext }>()`，通过 `usePage(context, { load, dirty, dispose })` 接入顶部刷新、离开未保存确认与资源释放（`Blob URL` / 定时器），并用 `<PageShell :task="view.task">` 包裹页面主体。
4. **注册路由**：在 `web/src/app/routes.ts` 增加一条路由元数据即可接入搜索、直达路由与按需加载。

最简页面骨架：

```vue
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
  load: async () => {
    items.value = (await api.list()).items;
  },
});
const api = featureAPI(view.signal);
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

如果是“配置列表”类页面（如节点、路由、命令、定时任务），推荐直接复用 `CollectionShell.vue` 组件，并在提交前使用当前页草稿构造 `create` 默认值与 `validate` 提示，避免重复编写增删改与 ETag 冲突处理。

---

## 开发与安全约定

- **所有请求走 `api/client.ts`**：仅请求同源 `/api/v1/`；绝对不要把管理员 Token 写入 `localStorage`、URL 参数或调试日志。
- **不吞掉并发冲突**：写操作收到 `REVISION_CONFLICT`（HTTP 409）时，保留用户当前草稿并明确提示冲突，不要在后台静默用新版本重试覆盖他人改动。
- **正确区分草稿与运行快照**：表单配置体现的是磁盘上待生效的 `config.yaml`；节点在线状态、在线玩家、远程可执行动作权限一律以当前运行中状态为准。
- **防 XSS 与 CSP 合规**：外链使用 `safeLink` 限制协议为 `http:` / `https:`；模板内容仅通过受控 JSON 文本编辑器修改，不在控制台域内直接执行模板 HTML/JS；样式使用 Tailwind CSS v4 工具类与 `web/src/style.css`，禁止编写内联 `style` 属性。
- **构建与验证**：开发调试可用 `cd web && npm run dev`；提交前务必运行 `cd web && npm ci && npm run build` 生成最新的 `internal/webui/dist/` 并执行 `go test ./internal/webui`。
