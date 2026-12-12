export * from '../contracts';
import type {
  Binding,
  BrowserState,
  BotConnectionConfig,
  GameNodeConfig,
  MessageRouteConfig,
  CommandConfig,
  TaskConfig,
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
  default_admin_token?: boolean;
  public_listener?: boolean;
  started_at?: string;
  uptime_seconds?: number;
  config_path?: string;
  storage_path?: string;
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

export interface UpdateState {
  enabled: boolean;
  phase?: string;
  current_version?: string;
  latest_version?: string;
  available?: boolean;
  message?: string;
  checked_at?: string;
  sha256?: string;
  error?: string;
  release_url?: string;
  release_notes?: string;
  asset_name?: string;
  asset_size?: number;
}

export interface AppEvent<T = unknown> {
  id?: string | number;
  type: string;
  time?: string;
  at?: string;
  data: T;
}

export interface SecretCreateResult {
  name: string;
  reference: string;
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

export interface SessionState {
  authenticated: boolean;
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
  restartRequired: boolean;
  configurationError: string;
  previewData: RenderResult | null;
}

export interface PageHooks {
  refresh: () => Promise<unknown> | void;
  dirty: () => boolean;
}

export interface AppContext {
  state: SessionState;
  login: (credential: string) => Promise<void>;
  changeAdminToken: (newToken: string, generate?: boolean) => Promise<string>;
  logout: () => void;
  refresh: () => Promise<void>;
  setHooks: (hooks: PageHooks) => void;
  clearHooks: (hooks: PageHooks) => void;
  isDirty: () => boolean;
  refreshPage: () => Promise<unknown> | void;
  setNavigate: (fn: (id: string, fromHash?: boolean) => Promise<void> | void) => void;
  navigate: (id: string) => Promise<void> | void;
}
