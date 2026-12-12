<script setup lang="ts">
import { computed, type Component } from 'vue';
import {
  Activity,
  ArrowRight,
  Box,
  Check,
  ChevronRight,
  Clock,
  Download,
  Eye,
  EyeOff,
  Image,
  Info,
  LayoutGrid,
  Link2,
  LogOut,
  Menu,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  Plus,
  RefreshCw,
  Route,
  Search,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Terminal,
  TriangleAlert,
  Users,
  X,
} from '@lucide/vue';

export type IconName =
  | 'dashboard'
  | 'server'
  | 'plug'
  | 'route'
  | 'users'
  | 'link'
  | 'terminal'
  | 'box'
  | 'image'
  | 'settings'
  | 'activity'
  | 'clock'
  | 'download'
  | 'info'
  | 'menu'
  | 'search'
  | 'sun'
  | 'moon'
  | 'chevron'
  | 'collapse'
  | 'expand'
  | 'refresh'
  | 'arrow'
  | 'check'
  | 'shield'
  | 'logout'
  | 'close'
  | 'add'
  | 'eye'
  | 'eyeOff'
  | 'alert';

const icons: Record<string, Component> = {
  dashboard: LayoutGrid,
  server: Server,
  plug: Plug,
  route: Route,
  users: Users,
  link: Link2,
  terminal: Terminal,
  box: Box,
  image: Image,
  settings: SlidersHorizontal,
  activity: Activity,
  clock: Clock,
  download: Download,
  info: Info,
  menu: Menu,
  search: Search,
  sun: Sun,
  moon: Moon,
  chevron: ChevronRight,
  collapse: PanelLeftClose,
  expand: PanelLeftOpen,
  refresh: RefreshCw,
  arrow: ArrowRight,
  check: Check,
  shield: ShieldCheck,
  logout: LogOut,
  close: X,
  add: Plus,
  eye: Eye,
  eyeOff: EyeOff,
  alert: TriangleAlert,
};

const props = withDefaults(
  defineProps<{
    name: IconName | string;
    size?: number;
  }>(),
  { size: 20 }
);

const iconComponent = computed(() => icons[props.name] || Box);
</script>

<template>
  <component
    :is="iconComponent"
    :size="size"
    :stroke-width="1.6"
    aria-hidden="true"
  />
</template>
