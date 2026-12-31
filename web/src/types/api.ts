export * from '../contracts';
import type {
  Binding,
  BrowserState,
  BotConnectionConfig,
  GameNodeConfig,
  MessageRouteConfig,
  CommandConfig,
  TaskConfig,
  DatabaseConfig,
  ServerGroupConfig,
  HostMetrics,
  ServerPerformanceMetrics,
  NetworkSummary,
  NodeConnection,
  ObservedConversation,
  Player,
  RenderResult,
  TaskRun,
  TaskSnapshot,
  Identity,
} from '../contracts';

export interface StatusInfo {
  state?: string;
  version?: string;
  admin_api_version?: number;
  bridge_protocol_version?: number;
  default_admin_token?: boolean;
  has_custom_admin_token?: boolean;
  public_listener?: boolean;
  started_at?: string;
  uptime_seconds?: number;
  config_path?: string;
  storage_path?: string;
  host_metrics?: HostMetrics;
  nodes?: NodeConnection[];
}

export interface AdapterConnection {
  id: string;
  type: string;
  enabled: boolean;
  state: string;
  connected: boolean;
  account_id?: string;
  endpoint?: string;
  last_error?: string;
  since?: string;
}

export interface ConnectionsState {
  nodes: NodeConnection[];
  adapters: AdapterConnection[];
}

export interface TelemetryPayload {
  host_metrics?: HostMetrics;
  nodes?: NodeConnection[];
  adapters?: AdapterConnection[];
}

export interface NetworksResponse {
  items: NetworkSummary[];
}

export interface WebUIState {
  enabled: boolean;
  listen?: string;
}

export interface RenderingRuntimeState {
  enabled: boolean;
  browser_path?: string;
  browser_version?: string;
}

export interface ReleaseNoteEntry {
  version: string;
  name?: string;
  url: string;
  notes: string;
  published_at?: string;
}

export interface ChangelogResponse {
  repository: string;
  from_version: string;
  to_version: string;
  items: ReleaseNoteEntry[];
}

export interface UpdateRelease {
  version: string;
  url: string;
  notes: string;
  changelog?: ReleaseNoteEntry[];
  asset_name: string;
  size: number;
  sha256: string;
  available: boolean;
}

export interface UpdateState {
  enabled: boolean;
  can_install: boolean;
  repository: string;
  current_version: string;
  phase: string;
  task_id?: string;
  checked_at?: string;
  release?: UpdateRelease;
  last_error?: string;
  backup?: string;
}

export type NetworkAccessMode = 'loopback' | 'lan' | 'public';

export interface NetworkAccessState {
  listen: string;
  mode: NetworkAccessMode;
  allowed_hosts: string[];
  allow_insecure_remote: boolean;
  tls_configured: boolean;
  has_custom_admin_token: boolean;
  restart_required: boolean;
}

export interface NetworkAccessUpdatePayload {
  mode: NetworkAccessMode;
  listen?: string;
  allowed_hosts?: string[];
  allow_insecure_remote?: boolean;
  new_token?: string;
}

export interface PasswordResetRecord {
  id: string;
  network_id: string;
  node_id: string;
  player_name: string;
  actor?: Identity;
  delivery_mode: string;
  status: string;
  require_force_change: boolean;
  error_code?: string;
  message?: string;
  created_at: string;
  completed_at: string;
}

export interface PlayerEmailBinding {
  network_id: string;
  player_name: string;
  email: string;
  updated_at: string;
}

export interface PasswordResetTriggerPayload {
  network_id: string;
  node_id?: string;
  player_name: string;
  new_password?: string;
  delivery_mode?: string;
  require_force_change?: boolean;
  reason?: string;
  change_only?: boolean;
}

export interface PasswordResetOutcome {
  record_id: string;
  network_id: string;
  node_id: string;
  player_name: string;
  execution_mode: string;
  delivery_mode: string;
  delivered_via: string[];
  warnings?: string[];
  require_force_change: boolean;
  force_change_applied?: boolean;
  plugin?: string;
  generated_password?: string;
}

export interface SMTPTestPayload {
  host: string;
  port: number;
  security: string;
  username: string;
  password?: string;
  password_ref?: string;
  from_address: string;
  from_name: string;
  recipient_domain: string;
  allow_insecure_remote?: boolean;
  test_recipient?: string;
}

export interface AppEvent<T = unknown> {
  id?: string | number;
  type: string;
  time?: string;
  at?: string;
  data: T;
}

export interface SecretCreateResult {
  name?: string;
  reference: string;
  value?: string;
}

export interface ConfigValidateResult {
  valid: boolean;
  warnings?: string[];
  errors?: string[];
  restart_required?: boolean;
}

export interface PlayerSession {
  network_id: string;
  player: Player;
  online: boolean;
  node_id?: string;
  server_id?: string;
  first_seen_at?: string;
  last_seen_at?: string;
  total_playtime_seconds?: number;
  session_started_at?: string;
  owner?: Identity;
  whitelist_only?: boolean;
  status?: string;
}

export interface PlayersListResponse {
  items: PlayerSession[];
  total?: number;
}

export interface InventoryItem {
  slot?: number;
  id: string;
  name?: string;
  count: number;
  display_name?: string;
}

export interface InventorySnapshot {
  network_id: string;
  server_id: string;
  player_name: string;
  captured_at: string;
  items?: InventoryItem[];
  armor?: InventoryItem[];
  offhand?: InventoryItem[];
  ender_chest?: InventoryItem[];
  health?: number;
  food?: number;
  level?: number;
  raw?: unknown;
}

export interface BindingsListResponse {
  items: Binding[];
  total?: number;
}

export interface ImportSource {
  id: string;
  name: string;
  size: number;
  sha256: string;
  created_at: string;
  format?: string;
}

export interface ImportReport {
  id: string;
  source_id?: string;
  network_id: string;
  state: string;
  created_at: string;
  committed_at?: string;
  restored_at?: string;
  summary?: Record<string, number>;
  conflicts?: unknown[];
  warnings?: string[];
  backup_path?: string;
  items?: unknown[];
}

export interface PluginSummary {
  id: string;
  name?: string;
  version?: string;
  description?: string;
  author?: string;
  enabled: boolean;
  revision: string;
  state?: string;
  error?: string;
  capabilities?: string[];
  networks?: string[];
  routes?: string[];
  nodes?: string[];
}

export interface PluginDetail extends PluginSummary {
  manifest?: Record<string, unknown>;
  grant?: {
    capabilities: string[];
    networks: string[];
    routes: string[];
    nodes: string[];
  };
  providers?: Record<string, unknown>;
}

export interface TemplateSummary {
  id: string;
  name?: string;
  description?: string;
  revision: string;
  published_revision?: string;
  has_draft?: boolean;
  defaults?: Record<string, unknown>;
  slots?: string[];
}

export interface TemplateDetail extends TemplateSummary {
  files?: string[];
  versions?: Array<{ revision: string; created_at?: string; note?: string }>;
  providers?: Record<string, unknown>;
}

export interface TaskRunsResponse {
  items: TaskRun[];
  total?: number;
}

export interface ConversationsResponse {
  items: ObservedConversation[];
}

export interface NodeDraft extends GameNodeConfig {
  _rawSecret?: string;
  _generateSecret?: boolean;
  _secretPreview?: string;
}

export interface AdapterDraft extends BotConnectionConfig {
  _rawSecret?: string;
  _generateSecret?: boolean;
  _secretPreview?: string;
}

export type CollectionRecord =
  | NodeDraft
  | AdapterDraft
  | MessageRouteConfig
  | CommandConfig
  | TaskConfig;

export type WsConnectionPhase =
  | 'idle'
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'disconnected'
  | 'unauthorized';

export interface WsConnectionState {
  phase: WsConnectionPhase;
  attempt: number;
  nextRetrySeconds: number;
  reason: string;
  everConnected: boolean;
  lastConnectedAt: string;
  lastDisconnectedAt: string;
}

export interface SessionState {
  authenticated: boolean;
  tokenlessLocalhost: boolean;
  autoConnecting: boolean;
  autoConnectError: string;
  mustChangeToken: boolean;
  publicListener: boolean;
  status: StatusInfo;
  connections: ConnectionsState;
  networks: NetworkSummary[];
  network: string;
  webui: WebUIState;
  rendering: RenderingRuntimeState;
  browser: BrowserState;
  updates: UpdateState;
  events: AppEvent[];
  streamState: string;
  ws: WsConnectionState;
  wsModalOpen: boolean;
  wsModalDismissed: boolean;
  restartRequired: boolean;
  configVersion: number;
  configurationError: string;
  previewData: RenderResult | null;
}

export interface PageHooks {
  refresh: () => Promise<unknown> | void;
  dirty: () => boolean;
}

export interface ServerGroupDetail {
  id: string;
  name: string;
  identity_mode: Player['identity_mode'];
  whitelist_enabled: boolean;
  binding: {
    enabled: boolean;
    code_ttl_seconds: number;
    max_attempts: number;
    attempt_window_seconds: number;
    max_players_per_identity: number;
    kick_on_unbind: boolean;
  };
  notes?: string;
  counts: {
    players: number;
    online: number;
    bound: number;
    whitelist_only: number;
    unlisted: number;
  };
  nodes: NodeConnection[];
  routes: MessageRouteConfig[];
  commands: CommandConfig[];
  blacklist_count: number;
}

export interface BlacklistEntry {
  network_id: string;
  player_name: string;
  player_uuid?: string;
  reason?: string;
  operator?: Identity;
  created_at: string;
}

export interface CommandSimulationRequest {
  command_name: string;
  node_id?: string;
  route_id?: string;
  args: string[];
  player_name?: string;
}

export interface CommandSimulationResult {
  allowed: boolean;
  group_id: string;
  node_id: string;
  command_name: string;
  rendered_command?: string;
  node_connected: boolean;
  capability_ready: boolean;
  in_cooldown: boolean;
  resolved_player?: string;
  checks: string[];
  error_code?: string;
  error_message?: string;
}

export interface CommandDiagnostic {
  name: string;
  group_id: string;
  node_id: string;
  route_ids?: string[];
  require_binding: boolean;
  cooldown_seconds: number;
  node_connected: boolean;
  allow_execute: boolean;
  capability_ready: boolean;
  ready: boolean;
  issues: string[];
}

export interface DatabaseStatus {
  driver: string;
  connected: boolean;
  latency_ms: number;
  max_open: number;
  max_idle: number;
  has_secret: boolean;
  error?: string;
}

export interface DatabaseTestResult {
  ok: boolean;
  driver: string;
  latency_ms: number;
}

export interface QQOfficialBindTask {
  id: string;
  qrcode_url: string;
  interval_seconds: number;
  expires_at: string;
}

export interface QQOfficialBindPollResult {
  status: 'pending' | 'created' | 'expired' | 'error';
  app_id?: string;
  secret_reference?: string;
  code?: string;
  message?: string;
}

export interface AppContext {
  state: SessionState;
  login: (credential: string) => Promise<void>;
  autoConnectLocalhost: () => Promise<boolean>;
  applyAdminToken: (newToken: string) => Promise<void>;
  changeAdminToken: (newToken: string, generate?: boolean) => Promise<string>;
  logout: () => void;
  refresh: () => Promise<void>;
  setHooks: (hooks: PageHooks) => void;
  clearHooks: (hooks: PageHooks) => void;
  isDirty: () => boolean;
  refreshPage: () => Promise<unknown> | void;
  setNavigate: (fn: (id: string, fromHash?: boolean) => Promise<void> | void) => void;
  navigate: (id: string) => Promise<void> | void;
  reconnectNow: () => void;
  openWsModal: () => void;
  dismissWsModal: () => void;
}
