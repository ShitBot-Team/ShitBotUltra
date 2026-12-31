import type { CompatibilityStatus, NodeCompatibility, NodeConnection } from '@/types/api';

export function compatLabel(status?: CompatibilityStatus | string): string {
  switch (status) {
    case 'latest':
      return '最新';
    case 'compatible':
      return '兼容';
    case 'outdated':
      return '可更新';
    case 'ahead':
      return '较新（兼容）';
    case 'incompatible':
      return '不适配 · 需更新';
    default:
      return '未知';
  }
}

export function compatTone(status?: CompatibilityStatus | string): 'success' | 'accent' | 'warning' | 'danger' | '' {
  switch (status) {
    case 'latest':
      return 'success';
    case 'compatible':
    case 'ahead':
      return 'accent';
    case 'outdated':
      return 'warning';
    case 'incompatible':
      return 'danger';
    default:
      return '';
  }
}

export function nodeVersionSummary(node?: NodeConnection): string {
  if (!node) return '—';
  const parts: string[] = [];
  if (node.mc_api_version) parts.push(`MC API ${node.mc_api_version}`);
  if (node.adapter_version && node.adapter_version !== 'unknown') parts.push(`插件 ${node.adapter_version}`);
  if (node.minecraft_version && node.minecraft_version !== 'unknown') parts.push(`MC ${node.minecraft_version}`);
  if (node.protocol_version) parts.push(`v${node.protocol_version}`);
  return parts.join(' · ') || '—';
}

export function nodeCompat(node?: NodeConnection): NodeCompatibility | undefined {
  return node?.compatibility;
}
