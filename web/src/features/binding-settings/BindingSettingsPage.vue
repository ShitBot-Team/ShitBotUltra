<script setup lang="ts">
import { computed } from 'vue';
import PageShell from '@/components/PageShell.vue';
import SettingsToolbar from '@/components/SettingsToolbar.vue';
import UiBadge from '@/components/UiBadge.vue';
import UiCard from '@/components/UiCard.vue';
import UiField from '@/components/UiField.vue';
import UiSwitchRow from '@/components/UiSwitchRow.vue';
import { usePage } from '@/composables/usePage';
import { useSettings } from '@/composables/useSettings';
import type { AppContext, BindingConfig } from '@/types/api';

const props = defineProps<{
  context: AppContext;
}>();

type NumericBindingKey =
  | 'code_ttl_seconds'
  | 'max_attempts'
  | 'attempt_window_seconds'
  | 'max_players_per_identity';

const limits: readonly [NumericBindingKey, string, number, number][] = [
  ['code_ttl_seconds', '验证码有效期', 30, 3600],
  ['max_attempts', '最大尝试次数', 1, 100],
  ['attempt_window_seconds', '尝试次数统计窗口', 30, 86400],
  ['max_players_per_identity', '每个身份绑定的玩家数', 1, 100],
];

const view = usePage(props.context, {
  load: () => settings.load(),
  dirty: () => settings.dirty(),
});

const settings = useSettings(props.context, view, 'binding', {
  validate: (binding: BindingConfig) => {
    for (const [key, name, min, max] of limits) {
      const val = binding[key];
      if (!Number.isInteger(val) || val < min || val > max) {
        throw new Error(`${name}需要是 ${min}–${max} 范围内的整数`);
      }
    }
  },
});

const nodes = computed(() => settings.state.config.nodes || []);
const loginGateCount = computed(() => nodes.value.filter(node => node.login_gate).length);
const kickAllowedCount = computed(
  () => nodes.value.filter(node => node.actions?.includes('player.kick')).length
);
</script>

<template>
  <PageShell :task="view.task">
    <p v-if="!settings.state.draft" class="muted">正在读取配置…</p>
    <template v-else>
      <UiCard title="绑定与准入">
        <SettingsToolbar
          section="binding"
          :revision="settings.state.revision"
          :dirty="settings.dirty()"
          :draft="settings.state.draft"
          @save="view.run(() => settings.save())"
          @reload="view.run(() => settings.load(true))"
        />
        <div class="form-grid">
          <UiSwitchRow
            title="启用绑定与白名单准入检查"
            subtitle="未绑定玩家加入受保护节点时将被拦截并提示一次性验证码。"
            v-model="settings.state.draft.enabled"
          />
          <UiSwitchRow
            title="解绑后尝试踢出在线玩家"
            subtitle="当玩家解除账号绑定时通知在线节点断开当前会话。"
            v-model="settings.state.draft.kick_on_unbind"
          />
        </div>
        <p class="muted">
          以上为全局默认策略：玩家首次进入游戏获取一次性验证码，再在机器人会话中发送 /bind 玩家名 验证码。白名单、黑名单与绑定按服务器群组 / 网络隔离，可在“服务器群组”页面为单个群组覆写绑定限制与白名单开关。
        </p>
      </UiCard>

      <UiCard title="验证码与尝试限制">
        <div class="form-grid">
          <UiField
            label="验证码有效期（秒）"
            :model-value="settings.state.draft.code_ttl_seconds"
            type="number"
            :min="30"
            :max="3600"
            :step="1"
            hint="过期后需要在游戏中重新获取。"
            @update:model-value="value => { if (settings.state.draft) settings.state.draft.code_ttl_seconds = value as number; }"
          />
          <UiField
            label="最大尝试次数"
            :model-value="settings.state.draft.max_attempts"
            type="number"
            :min="1"
            :max="100"
            :step="1"
            @update:model-value="value => { if (settings.state.draft) settings.state.draft.max_attempts = value as number; }"
          />
          <UiField
            label="尝试次数统计窗口（秒）"
            :model-value="settings.state.draft.attempt_window_seconds"
            type="number"
            :min="30"
            :max="86400"
            :step="1"
            @update:model-value="value => { if (settings.state.draft) settings.state.draft.attempt_window_seconds = value as number; }"
          />
          <UiField
            label="每个社交身份最多绑定玩家数"
            :model-value="settings.state.draft.max_players_per_identity"
            type="number"
            :min="1"
            :max="100"
            :step="1"
            hint="QQ 官方身份按应用作用域隔离，不与数字 QQ 号自动合并。"
            @update:model-value="value => { if (settings.state.draft) settings.state.draft.max_players_per_identity = value as number; }"
          />
        </div>
      </UiCard>

      <UiCard title="相关节点配置">
        <div class="actions">
          <UiBadge>{{ loginGateCount }} / {{ nodes.length }} 个节点开启登录检查</UiBadge>
          <UiBadge>{{ kickAllowedCount }} 个节点允许踢出玩家</UiBadge>
        </div>
        <p class="muted">
          以上统计来自当前配置，保存后立即热更新生效并持久化至缓存与数据库。实际登录拦截取决于节点 login_gate 与游戏端实现；踢人还需要节点授予 player.kick 能力。
        </p>
        <div class="actions">
          <button type="button" @click="view.run(() => context.navigate('groups'))">
            配置群组独立策略
          </button>
          <button type="button" @click="view.run(() => context.navigate('nodes'))">
            查看节点设置
          </button>
          <button type="button" @click="view.run(() => context.navigate('bindings'))">
            管理绑定与白名单
          </button>
        </div>
      </UiCard>
    </template>
  </PageShell>
</template>
