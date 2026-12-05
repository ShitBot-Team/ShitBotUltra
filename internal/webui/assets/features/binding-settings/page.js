import { h } from '../../shared/vue.js';
import { definePage, usePage } from '../../composables/page.js';
import { useSettings } from '../../composables/settings.js';
import { section, help, field, grid, switchRow, badge, row } from '../../components/ui.js';

const limits = [
  ['code_ttl_seconds', '验证码有效期', 30, 3600],
  ['max_attempts', '最大尝试次数', 1, 100],
  ['attempt_window_seconds', '尝试次数统计窗口', 30, 86400],
  ['max_players_per_identity', '每个身份绑定的玩家数', 1, 100]
];

export default definePage(context => {
  const view = usePage(context);
  const settings = useSettings(context, view, 'binding', {
    validate: binding => {
      for (const [key, name, min, max] of limits) {
        if (!Number.isInteger(binding[key]) || binding[key] < min || binding[key] > max) throw new Error(`${name}需要是 ${min}–${max} 范围内的整数`);
      }
    }
  });
  return {
    view, load: settings.load, dirty: settings.dirty,
    render() {
      const binding = settings.state.draft;
      if (!binding) return [help('正在读取配置…')];
      const nodes = settings.state.config.nodes || [];
      return [
        section('绑定与准入', [
          settings.toolbar(),
          grid([
            switchRow('启用绑定与白名单准入检查', '未绑定玩家加入受保护节点时将被拦截并提示一次性验证码。', binding.enabled, value => binding.enabled = value),
            switchRow('解绑后尝试踢出在线玩家', '当玩家解除账号绑定时通知在线节点断开当前会话。', binding.kick_on_unbind, value => binding.kick_on_unbind = value)
          ]),
          help('玩家首次进入游戏获取一次性验证码，再在机器人会话中发送 /bind 玩家名 验证码。白名单与绑定按游戏网络隔离。')
        ]),
        section('验证码与尝试限制', [
          grid([
            field('验证码有效期（秒）', binding.code_ttl_seconds, value => binding.code_ttl_seconds = value, { type: 'number', min: 30, max: 3600, step: 1, hint: '过期后需要在游戏中重新获取。' }),
            field('最大尝试次数', binding.max_attempts, value => binding.max_attempts = value, { type: 'number', min: 1, max: 100, step: 1 }),
            field('尝试次数统计窗口（秒）', binding.attempt_window_seconds, value => binding.attempt_window_seconds = value, { type: 'number', min: 30, max: 86400, step: 1 }),
            field('每个社交身份最多绑定玩家数', binding.max_players_per_identity, value => binding.max_players_per_identity = value, { type: 'number', min: 1, max: 100, step: 1, hint: 'QQ 官方身份按应用作用域隔离，不与数字 QQ 号自动合并。' })
          ])
        ]),
        section('相关节点配置', [
          row([
            badge(`${nodes.filter(node => node.login_gate).length} / ${nodes.length} 个节点开启登录检查`),
            badge(`${nodes.filter(node => node.actions?.includes('player.kick')).length} 个节点允许踢出玩家`)
          ]),
          help('以上统计来自配置文件，保存后需重启 Core。实际登录拦截取决于节点 login_gate 与游戏端实现；踢人还需要节点授予 player.kick 能力。'),
          h('div', { class: 'actions' }, [
            view.button('查看节点设置', () => context.navigate('nodes')),
            view.button('管理绑定与白名单', () => context.navigate('bindings'))
          ])
        ])
      ];
    }
  };
});
