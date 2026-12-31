<script setup lang="ts">
import { computed, type Component } from 'vue';
import {
  Activity,
  ArrowRight,
  Box,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Clock,
  Copy,
  Database,
  Download,
  Eye,
  EyeOff,
  FileCog,
  Globe,
  Image,
  Info,
  KeyRound,
  Layers,
  LayoutGrid,
  Link2,
  Lock,
  LogOut,
  Mail,
  Menu,
  Moon,
  Palette,
  Plug,
  Plus,
  RefreshCw,
  Route,
  Search,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Sun,
  Terminal,
  TriangleAlert,
  Upload,
  Users,
  Wifi,
  X,
  Zap,
} from '@lucide/vue';

export type IconName =
  | 'dashboard'
  | 'server'
  | 'layers'
  | 'plug'
  | 'route'
  | 'users'
  | 'link'
  | 'terminal'
  | 'zap'
  | 'box'
  | 'image'
  | 'palette'
  | 'settings'
  | 'fileCog'
  | 'database'
  | 'activity'
  | 'clock'
  | 'download'
  | 'upload'
  | 'info'
  | 'menu'
  | 'search'
  | 'sun'
  | 'moon'
  | 'chevron'
  | 'chevronDown'
  | 'chevronLeft'
  | 'refresh'
  | 'arrow'
  | 'check'
  | 'shield'
  | 'logout'
  | 'close'
  | 'add'
  | 'eye'
  | 'eyeOff'
  | 'alert'
  | 'sparkles'
  | 'globe'
  | 'lock'
  | 'key'
  | 'mail'
  | 'copy'
  | 'wifi';

const icons: Record<string, Component> = {
  dashboard: LayoutGrid,
  server: Server,
  layers: Layers,
  plug: Plug,
  route: Route,
  users: Users,
  link: Link2,
  terminal: Terminal,
  zap: Zap,
  box: Box,
  image: Image,
  palette: Palette,
  settings: SlidersHorizontal,
  fileCog: FileCog,
  database: Database,
  activity: Activity,
  clock: Clock,
  download: Download,
  upload: Upload,
  info: Info,
  menu: Menu,
  search: Search,
  sun: Sun,
  moon: Moon,
  chevron: ChevronRight,
  chevronDown: ChevronDown,
  chevronLeft: ChevronLeft,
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
  sparkles: Sparkles,
  globe: Globe,
  lock: Lock,
  key: KeyRound,
  mail: Mail,
  copy: Copy,
  wifi: Wifi,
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
