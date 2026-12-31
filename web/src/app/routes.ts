import type { Component } from 'vue';
import type { IconName } from '@/components/AppIcon.vue';

export interface NavGroup {
  id: string;
  label: string;
}

export interface RouteDef {
  id: string;
  group: string;
  title: string;
  description: string;
  icon: IconName;
  load: () => Promise<{ default: Component }>;
}

export const groups: NavGroup[] = [
  { id: 'workspace', label: '工作台' },
  { id: 'connections', label: '连接与路由' },
  { id: 'data', label: '玩家与数据' },
  { id: 'automation', label: '命令与扩展' },
  { id: 'system', label: '核心设置' },
];

export const routes: RouteDef[] = [
  {
    id: 'overview',
    group: 'workspace',
    title: '运行概览',
    description: '查看 Core 服务端运行状态、在线玩家与服务器资源占用。',
    icon: 'dashboard',
    load: () => import('@/features/overview/OverviewPage.vue'),
  },
  {
    id: 'events',
    group: 'workspace',
    title: '事件记录',
    description: '查看当前会话中的 Core 服务端管理事件。',
    icon: 'activity',
    load: () => import('@/features/events/EventsPage.vue'),
  },
  {
    id: 'groups',
    group: 'connections',
    title: '服务器群组',
    description: '管理服务器群组、组内节点连接、独立白名单/黑名单、绑定规则与专属命令。',
    icon: 'layers',
    load: () => import('@/features/groups/GroupsPage.vue'),
  },
  {
    id: 'nodes',
    group: 'connections',
    title: '服务器管理',
    description: '管理 Minecraft 节点、所属群组、验证模式与动作权限。',
    icon: 'server',
    load: () => import('@/features/nodes/NodesPage.vue'),
  },
  {
    id: 'adapters',
    group: 'connections',
    title: '机器人适配器',
    description: '配置聊天机器人连接，查看实时连接健康状态。',
    icon: 'plug',
    load: () => import('@/features/adapters/AdaptersPage.vue'),
  },
  {
    id: 'routes',
    group: 'connections',
    title: '消息路由',
    description: '配置群聊与服务器群组之间的消息转发与命令规则。',
    icon: 'route',
    load: () => import('@/features/routes/RoutesPage.vue'),
  },
  {
    id: 'players',
    group: 'data',
    title: '玩家与背包',
    description: '查看玩家会话、在线时长、背包快照与密码重置记录。',
    icon: 'users',
    load: () => import('@/features/players/PlayersPage.vue'),
  },
  {
    id: 'bindings',
    group: 'data',
    title: '绑定与白名单',
    description: '按服务器群组管理账号绑定与白名单准入。',
    icon: 'link',
    load: () => import('@/features/bindings/BindingsPage.vue'),
  },
  {
    id: 'binding-settings',
    group: 'data',
    title: '绑定规则',
    description: '配置全局验证码、数量限制与解绑行为。',
    icon: 'shield',
    load: () => import('@/features/binding-settings/BindingSettingsPage.vue'),
  },
  {
    id: 'imports',
    group: 'data',
    title: '白名单导入',
    description: '预览、解决冲突，再迁移旧版 SQLite 数据。',
    icon: 'upload',
    load: () => import('@/features/imports/ImportsPage.vue'),
  },
  {
    id: 'commands',
    group: 'automation',
    title: '自定义命令',
    description: '配置群聊命令模板、参数规则、角色与冷却。',
    icon: 'terminal',
    load: () => import('@/features/commands/CommandsPage.vue'),
  },
  {
    id: 'actions',
    group: 'automation',
    title: '远程动作',
    description: '向已连接的在线节点发送一次性管理动作。',
    icon: 'zap',
    load: () => import('@/features/actions/ActionsPage.vue'),
  },
  {
    id: 'tasks',
    group: 'automation',
    title: '定时任务',
    description: '管理定时调度、手动执行与历史执行记录。',
    icon: 'clock',
    load: () => import('@/features/tasks/TasksPage.vue'),
  },
  {
    id: 'plugins',
    group: 'automation',
    title: '本地插件',
    description: '管理本地扩展包的版本、配置和权限授权。',
    icon: 'box',
    load: () => import('@/features/plugins/PluginsPage.vue'),
  },
  {
    id: 'templates',
    group: 'automation',
    title: '图片模板',
    description: '编辑草稿、生成预览与管理已发布模板。',
    icon: 'image',
    load: () => import('@/features/templates/TemplatesPage.vue'),
  },
  {
    id: 'rendering',
    group: 'system',
    title: '渲染设置',
    description: '配置无头浏览器、渲染队列与默认图片模板。',
    icon: 'palette',
    load: () => import('@/features/rendering/RenderingPage.vue'),
  },
  {
    id: 'config',
    group: 'system',
    title: '配置与凭据',
    description: '管理网络监听、密码重置与邮件、数据库、凭据与原始配置。',
    icon: 'fileCog',
    load: () => import('@/features/config/ConfigPage.vue'),
  },
  {
    id: 'updates',
    group: 'system',
    title: '版本更新',
    description: '检查 Core 服务端版本，查看更新日志与任务。',
    icon: 'download',
    load: () => import('@/features/updates/UpdatesPage.vue'),
  },
  {
    id: 'about',
    group: 'system',
    title: '关于项目',
    description: '项目来源、开源许可与第三方致谢。',
    icon: 'info',
    load: () => import('@/features/about/AboutPage.vue'),
  },
];

export const findRoute = (id: string): RouteDef | undefined => routes.find(route => route.id === id);
