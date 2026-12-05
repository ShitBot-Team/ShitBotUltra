# WebUI 功能开发指南

Core 控制台完全构建在 [internal/webui/assets/](../internal/webui/assets/) 的本地 Vue 3 ES Modules 之上，严格遵循内容安全策略（CSP）：**不使用运行时模板编译、不引入外链 CDN、不编写内联 `style` 属性**。`web/` 目录负责为同一套源码提供 TypeScript DTO 约束与可选 Vite 优化打包。

---

## 目录职责划分

| 路径 | 职责说明 |
| --- | --- |
| `app/routes.js` | 分组定义、导航图标与页面动态 `import()` 入口（新增页面只需改这里） |
| `app/session.js` | 登录状态、全局网络/连接摘要、SSE 事件订阅及登出清理 |
| `app/shell.js`、`app/login.js` | 侧边栏导航、顶部栏、后台任务气泡与登录页 |
| `api/client.js`、`api/events.js` | 统一的 Bearer 请求客户端、超时/取消、错误码映射与 SSE 重连 |
| `components/` | 表单、表格、分页、上传、开关及 `collectionPage` 通用列表编辑器 |
| `composables/{page,settings}.js` | 页面级 `AbortSignal` 生命周期、忙碌锁、未保存提示与分区 ETag 表单保存 |
| `features/<name>/` | 各功能页面（`page.js`）与接口适配（`api.js`） |
| `styles/` | 主题变量（`tokens.css`）、全局布局与功能独立样式 |

---

## 新增一个功能页面

1. **后端先行**：先在 Core 服务与 [api/admin/v1/openapi.yaml](../api/admin/v1/openapi.yaml) 定义接口与校验规则，再编写前端。
2. **创建模块**：在 `features/<name>/` 下新建 `page.js` 和 `api.js`。页面内部状态用局部 `reactive` 管理，请求函数接收来自 `usePage(context)` 的 `view.signal`。
3. **遵循页面生命周期**：默认导出 `definePage(context => ({ view, load, render, dirty, dispose }))`，其中 `load`、`dirty`（离开未保存提醒）与 `dispose`（释放 Blob URL / 定时器）按需提供。
4. **注册路由**：在 `app/routes.js` 增加一条路由元数据即可接入搜索、直达路由与按需加载。

最简页面骨架：

```js
import { reactive } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { section, table } from '../../components/ui.js';
import { featureAPI } from './api.js';

export default definePage(context => {
  const view = usePage(context);
  const api = featureAPI(view.signal);
  const state = reactive({ items: [] });

  return {
    view,
    async load() {
      state.items = (await api.list()).items;
    },
    render() {
      return [
        section('功能记录', [
          table(['名称'], state.items.map(item => [item.name]))
        ])
      ];
    }
  };
});
```

如果是“配置列表”类页面（如节点、路由、命令、定时任务），推荐直接复用 `collectionPage` 组件，并在提交前使用当前页草稿构造 `create` 默认值与 `validate` 提示，避免重复编写增删改与 ETag 冲突处理。

---

## 开发与安全约定

- **所有请求走 `api/client.js`**：仅请求同源 `/api/v1/`；绝对不要把管理员 Token 写入 `localStorage`、URL 参数或调试日志。
- **不吞掉并发冲突**：写操作收到 `REVISION_CONFLICT`（HTTP 409）时，保留用户当前草稿并明确提示冲突，不要在后台静默用新版本重试覆盖他人改动。
- **正确区分草稿与运行快照**：表单配置体现的是磁盘上待生效的 `config.yaml`；节点在线状态、在线玩家、远程可执行动作权限一律以当前运行中状态为准。
- **防 XSS 与 CSP 合规**：外链使用 `safeLink` 限制协议为 `http:` / `https:`；模板内容仅通过受控 JSON 文本编辑器修改，不在控制台域内直接执行模板 HTML/JS；样式全部收进 `styles/*.css`。
- **双模式验证**：修改完代码后，既可以不经过构建直接跑 `go test ./internal/webui`，也可以在发布或 PR 前跑一次 `cd web && npm ci && npm run build` 确认 TS 类型与打包均无报错。
