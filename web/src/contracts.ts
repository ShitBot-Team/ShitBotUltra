// Stable public DTOs for hosts embedding or extending the management client.
// The full wire contract is api/admin/v1/openapi.yaml.
export interface Identity { platform: string; scope: string; id: string }
export interface Player { name: string; uuid?: string; identity_mode: 'online' | 'forwarded' | 'offline' }
export interface Binding { network_id: string; player: Player; owner?: Identity; created_at: string; updated_at: string }
export interface Document { text: string; revision: string }
export interface Grant { capabilities: string[]; networks: string[]; routes: string[]; nodes: string[] }
export interface RenderResult { resource_id: string; mime: 'image/png' | 'image/jpeg'; width: number; height: number; sha256: string; size: number; created_at: string; expires_at: string }
export interface ErrorResponse { error: { code: string; message: string } }

// Configuration editors use one revision shared with the YAML source editor.
export type NodeAction =
  | 'chat.send'
  | 'player.kick'
  | 'command.execute'
  | 'inventory.read'
  | 'tps.read'
  | 'permission.check'
  | 'placeholder.resolve'
  | 'password.reset'
  | 'password.change';
export interface BotConnectionConfig {
  id: string; type: string; enabled: boolean; endpoint: string; token: string;
  account_id: string; allow_insecure_remote: boolean; options?: Record<string, unknown>;
}
export interface GameNodeConfig {
  id: string; network_id: string; server_id: string; token: string;
  identity_mode: Player['identity_mode']; session_authority: boolean; login_gate: boolean; actions: NodeAction[];
}
export interface Conversation extends Identity { kind: 'private' | 'group' | 'channel' | 'thread' }
export interface ObservedConversation { connection_id: string; conversation: Conversation; last_seen_at: string }
export interface QQOfficialOptions { sandbox?: boolean; intents?: number; shard?: [number, number] }
export interface DiscordOptions { intents?: number; shard?: [number, number] }
export interface DatabaseConfig {
  driver: 'sqlite' | 'mysql' | 'postgres' | string;
  dsn: string;
  max_open_conns?: number;
  max_idle_conns?: number;
}
export interface ServerGroupConfig {
  id: string;
  name?: string;
  identity_mode?: Player['identity_mode'] | '';
  whitelist_enabled?: boolean;
  binding?: BindingConfig;
  notes?: string;
}
export interface MessageRouteConfig {
  id: string; connection_id: string; conversation: Conversation; node_ids: string[];
  to_game: boolean; to_bot: boolean; commands: boolean; command_prefix?: string; notifications: boolean;
  unbind_on_leave: boolean; bot_prefix: string; game_prefix: string;
}
export interface CommandConfig {
  name: string; group_id?: string; node_id: string; route_ids?: string[]; template: string; arguments: string[]; roles: string[];
  require_binding: boolean; cooldown_seconds: number;
}
export interface TaskSchedule { kind: 'interval' | 'daily'; every_seconds?: number; at?: string; timezone?: string }
export interface TaskAction { kind: 'bot.message' | 'chat.send' | 'command.execute'; route_id?: string; node_id?: string; text: string }
export interface TaskConfig { id: string; name: string; enabled: boolean; schedule: TaskSchedule; action: TaskAction }
export interface BindingConfig {
  enabled: boolean; code_ttl_seconds: number; max_attempts: number;
  attempt_window_seconds: number; max_players_per_identity: number; kick_on_unbind: boolean;
}
export interface RenderingConfig {
  browser_path: string; browser_version: string; concurrency: number; queue_size: number; timeout_seconds: number;
  online_template: string; profile_template: string; inventory_template: string; performance_template: string;
}
export interface SMTPConfig {
  enabled: boolean;
  host: string;
  port: number;
  security: 'ssl' | 'starttls' | 'none' | string;
  username: string;
  password: string;
  from_address: string;
  from_name: string;
  recipient_domain: string;
  subject_template?: string;
  body_template?: string;
  allow_insecure_remote?: boolean;
}
export interface PasswordResetConfig {
  enabled: boolean;
  cooldown_seconds: number;
  temporary_password_length: number;
  allow_custom_password: boolean;
  require_force_change: boolean;
  delivery_mode: 'auto' | 'private_message' | 'email' | 'both' | 'reply' | 'admin' | string;
  execution_mode: 'auto' | 'bridge' | 'command' | string;
  command_template: string;
  target_node_id?: string;
  smtp: SMTPConfig;
}
export interface ConfigurationSections {
  database?: DatabaseConfig; server_groups?: ServerGroupConfig[] | null;
  connections: BotConnectionConfig[] | null; nodes: GameNodeConfig[] | null;
  routes: MessageRouteConfig[] | null; commands: CommandConfig[] | null;
  tasks: TaskConfig[]; binding: BindingConfig; rendering: RenderingConfig;
  password_reset?: PasswordResetConfig;
}
export interface Configuration extends ConfigurationSections {
  config_version: 1; webui: boolean; inventory_retention_days: number;
  http: { listen: string; admin_token: string; allowed_hosts: string[] | null; tls_cert?: string; tls_key?: string; allow_insecure_remote: boolean };
}
export interface SettingsDocument { revision: string; config: Configuration; restart_required: boolean }
export interface ConfigSectionPatch {
  database?: DatabaseConfig; server_groups?: ServerGroupConfig[];
  connections?: BotConnectionConfig[]; nodes?: GameNodeConfig[]; routes?: MessageRouteConfig[]; commands?: CommandConfig[];
  tasks?: TaskConfig[]; binding?: Partial<BindingConfig>; rendering?: Partial<RenderingConfig>;
  password_reset?: PasswordResetConfig;
}
export interface ServerPerformanceMetrics {
  measured_at: string;
  tps?: number | null;
  tps_5m?: number;
  tps_15m?: number;
  mspt?: number;
  online_players: number;
  max_players: number;
  used_memory_bytes?: number;
  max_memory_bytes?: number;
  cpu_percent?: number;
  system_used_memory_bytes?: number;
  system_total_memory_bytes?: number;
}
export interface HostMetrics {
  measured_at: string;
  uptime_seconds: number;
  os: string;
  arch: string;
  num_cpu: number;
  cpu_percent?: number;
  memory_rss_bytes?: number;
  heap_alloc_bytes: number;
  heap_sys_bytes: number;
  sys_bytes: number;
  goroutines: number;
  database_driver?: string;
}
export type CompatibilityStatus =
  | 'latest'
  | 'compatible'
  | 'outdated'
  | 'ahead'
  | 'incompatible'
  | 'unknown';
export interface NodeCompatibility {
  status: CompatibilityStatus;
  core_version?: string;
  core_protocol_version: number;
  min_protocol_version: number;
  max_protocol_version: number;
  client_protocol_version?: number;
  client_mc_api_version?: string;
  client_adapter_version?: string;
  min_mc_api_version?: string;
  latest_mc_api_version?: string;
  min_adapter_version?: string;
  latest_adapter_version?: string;
  update_required: boolean;
  update_available: boolean;
  message?: string;
  update_url?: string;
  features?: string[];
}
export interface NodeConnection {
  id: string; network_id: string; server_id: string; connected: boolean; boot_id?: string; platform?: string;
  protocol_version?: number; mc_api_version?: string; adapter_version?: string; minecraft_version?: string;
  features?: string[]; compatibility?: NodeCompatibility;
  last_error_code?: string; last_error_message?: string; last_attempt_at?: string;
  capabilities: string[]; allowed_actions: NodeAction[]; since?: string;
  telemetry?: ServerPerformanceMetrics;
}
export interface PlayerCounts { players: number; online: number; bound: number; whitelist_only: number; unlisted: number }
export interface NetworkSummary { id: string; identity_mode: Player['identity_mode']; nodes: number; connected: number; counts: PlayerCounts }
export interface Dashboard {
  generated_at: string; counts: PlayerCounts; networks: NetworkSummary[];
  host_metrics?: HostMetrics; node_statuses?: NodeConnection[];
  nodes: number; connected_nodes: number; adapters: number; enabled_adapters: number; connected_adapters: number;
  routes: number; commands: number;
}

export interface TaskSnapshot {
  revision: string; paused: boolean; reason: string;
  items: { config: TaskConfig; next_at?: string; running: boolean }[];
}
export interface TaskRun {
  id: string; task_id: string; task_name: string; revision: string;
  action_kind: TaskAction['kind']; target_id: string; trigger: 'scheduled' | 'manual';
  scheduled_at: string; created_at: string; started_at?: string; finished_at?: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'unknown' | 'skipped' | 'canceled';
  error_code: string; message: string;
}
export type BrowserSourceID = 'npmmirror' | 'official' | 'custom';
export interface BrowserSourceInfo { id: BrowserSourceID; name: string; recommended: boolean }
export interface ManagedBrowserInfo {
  installed: boolean; version?: string; channel?: string; platform: string; source?: string;
  executable?: string; resolved_executable?: string; browser_version?: string; sha256?: string; size?: number; installed_at?: string;
}
export interface BrowserTaskState {
  phase: 'idle' | 'downloading' | 'extracting' | 'probing' | 'ready' | 'failed' | 'canceled';
  source?: string; version?: string; channel?: string; download_url?: string;
  downloaded_bytes: number; total_bytes: number; progress: number; message?: string; error?: string; updated_at?: string;
}
export interface BrowserState {
  platform: string; supported: boolean; runtime_enabled: boolean;
  runtime_browser_path?: string; runtime_browser_version?: string;
  configured_browser_path?: string; configured_browser_version?: string;
  managed: ManagedBrowserInfo; task: BrowserTaskState; sources: BrowserSourceInfo[];
}
export interface BrowserVersionItem { version: string; channel?: string; revision?: string; platform: string; url: string; recommended?: boolean }
export interface BrowserVersions { source: string; platform: string; supported: boolean; fetched_at: string; items: BrowserVersionItem[] }
export interface BrowserProbeResult { executable: string; resolved_path: string; product: string; revision?: string; user_agent?: string; js_version?: string }
export interface BrowserApplyResult { applied: boolean; live_enabled: boolean; browser_path: string; browser_version: string; settings: SettingsDocument }
