import type { DiagnosticMode, Observation, Offer } from "../lib/diagnostics";
export interface Account {
  id: string;
  name: string;
  role: "admin" | "user" | string;
  authorized: boolean;
  created_at: string;
  username?: string;
  telegram_id?: string;
}

export interface AuthMeResponse {
  account: Account;
  csrf_token?: string;
  source?: string;
}

export interface SystemInfo {
  retention_days: number;
  has_targets: boolean;
  telegram_enabled: boolean;
  backends_online: number;
  backends_total: number;
}

export interface Failure {
  code?: string;
  message?: string;
  detail?: string;
}

export interface KernelVersion {
  name?: string;
  version?: string;
}

export interface BackendView {
  diagnostics?: Offer;
  id: string;
  name: string;
  kind: "local" | "remote" | "agent" | "miaospeed" | string;
  state: "online" | "offline" | "degraded" | "unknown" | string;
  kernel?: KernelVersion;
  last_seen?: string;
  failure?: Failure | null;
  version?: string;
  platform?: string;
  targets_missing?: boolean;
  hidden?: boolean;
  agent_build?: string;
  legacy_agent?: boolean;
  probe_latency_ms?: number;
  probe_checked_at?: string | null;
  consecutive_failures?: number;
}

export interface BackendCheckItem {
  id: string;
  name: string;
  kind: BackendView["kind"];
  state: BackendView["state"];
  latency_ms?: number;
  checked_at?: string | null;
  version?: string;
  kernel?: KernelVersion;
  consecutive_failures?: number;
  summary?: string;
  error?: string;
}

export interface BackendCheckResult {
  group_id?: string;
  checked_at: string;
  total: number;
  online: number;
  degraded: number;
  offline: number;
  backends: BackendCheckItem[];
}

export interface AgentCommands {
  image: string;
  compose: string;
  docker: string;
  shell: string;
}

export interface KoipyOptionConfigs {
  STUNURL?: string;
  DownloadURL?: string;
  DownloadDuration?: number;
  DownloadThreading?: number;
  PingAverageOver?: number;
  PingAddress?: string;
  TaskRetry?: number;
  DNSServers?: string[];
  TaskTimeout?: number;
  ApiVersion?: number;
  UploadURL?: string;
  UploadDuration?: number;
  UploadThreading?: number;
}

export interface KoipySlaveView {
  mode: "forward" | "reverse" | string;
  source: "web" | "config" | string;
  address?: string;
  path?: string;
  invoker?: string;
  has_proxy?: boolean;
  proxy_hint?: string;
  speed_files?: string[];
  pool_size?: number;
  tls?: boolean;
  skip_cert_verify?: boolean;
  mtls?: boolean;
  has_ca?: boolean;
  has_client_cert?: boolean;
  has_client_key?: boolean;
  api_version: number;
  option?: KoipyOptionConfigs;
  has_token: boolean;
  token_hint?: string;
  has_build_token: boolean;
  build_token_hint?: string;
  reverse_path?: string;
  reverse_url?: string;
  connected?: boolean;
  control_connected?: boolean;
  active_sessions?: number;
}

export interface KoipySlaveSpec {
  id: string;
  name: string;
  mode: "forward" | "reverse";
  address?: string;
  path?: string;
  token?: string;
  clear_token?: boolean;
  build_token?: string;
  clear_build_token?: boolean;
  invoker?: string;
  proxy?: string;
  clear_proxy?: boolean;
  speed_files?: string[];
  pool_size?: number;
  tls?: boolean;
  skip_cert_verify?: boolean;
  mtls?: boolean;
  ca_pem?: string;
  clear_ca?: boolean;
  cert_pem?: string;
  clear_client_cert?: boolean;
  key_pem?: string;
  clear_client_key?: boolean;
  api_version: number;
  option?: KoipyOptionConfigs;
  hidden?: boolean;
  max_concurrent_nodes?: number;
  default_download_seconds?: number;
  default_upload_seconds?: number;
  max_download_seconds?: number;
  max_upload_seconds?: number;
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
  source?: string;
  create_only?: boolean;
}

export interface SpeedLimits {
  default_download_seconds: number;
  default_upload_seconds: number;
  max_download_seconds: number;
  max_upload_seconds: number;
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
}

export interface SpeedEffective {
  default_download_seconds: number;
  default_upload_seconds: number;
  max_download_seconds?: number;
  max_upload_seconds?: number;
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
}

export interface FrozenSpeed {
  download_seconds: number;
  upload_seconds: number;
  download_threads?: number;
  upload_threads?: number;
}

export interface SpeedSummary {
  backends: Record<string, SpeedEffective>;
  names: Record<string, string>;
  combined: SpeedEffective;
}

export interface TargetSpec {
  purpose: string;
  url: string;
  size_bytes?: number;
  match?: string;
  service?: string;
  item_id?: string;
  http_header?: string;
}

export interface TargetPreset {
  id: string;
  name: string;
  description: string;
  targets: TargetSpec[];
}

export interface BGPSummary {
  asn: number;
  holder?: string;
  announced?: boolean;
  ipv4_prefixes?: number;
  ipv6_prefixes?: number;
  neighbours?: number;
  observed_at?: string;
  partial: boolean;
}

export interface AdminDiagnosticSummary {
  enabled: boolean;
  entry_count: number;
  probe?: string;
  target?: string;
  family?: number;
  protocol?: string;
  port?: number;
  max_nodes?: number;
}

export interface AdminBackendDetail extends BackendView {
  address?: string;
  base_url?: string;
  max_concurrent_nodes: number;
  targets: TargetSpec[];
  has_token?: boolean;
  token_hint?: string;
  has_build_token?: boolean;
  build_token_hint?: string;
  default_download_seconds: number;
  default_upload_seconds: number;
  max_download_seconds: number;
  max_upload_seconds: number;
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
  speed_configurable: boolean;
  diagnostic_summary?: AdminDiagnosticSummary | null;
  migration?: AgentCommands | null;
  koipy?: KoipySlaveView | null;
}

export interface AgentEnrollment {
  id: string;
  name: string;
  created_by: string;
  created_at: string;
  expires_at: string;
}

export interface AgentEnrollmentIssued extends AgentEnrollment {
  code: string;
  version: string;
  commands: AgentCommands;
}

export interface TestItem {
  id: string;
  label: string;
  label_en?: string;
  description?: string;
  category?: string;
  group?: string;
  kind?: string;
  unit?: string;
  direction?: string;
  version?: string;
  script_id?: string;
  enabled: boolean;
  reason?: string;
}

export interface QuickPreset {
  id: string;
  name: string;
  description: string;
  items: string[];
  sort_by?: string;
}

export interface NodeFilter {
  include?: string[];
  exclude?: string[];
  include_regex?: string;
  exclude_regex?: string;
  protocols?: string[];
}

export interface PayloadBytes {
  download_bytes: number;
  upload_bytes: number;
}

export type BackendDispatchMode = "parallel" | "pipeline" | "serial";

export interface TaskParams {
  latency_samples?: number;
  timeout_seconds?: number;
  diagnostic?: DiagnosticMode;
  download_seconds?: number;
  upload_seconds?: number;
  download_threads?: number;
  upload_threads?: number;
  single_timeout_seconds?: number;
  script_timeout_seconds?: number;
  concurrency?: number;
  sort_by?: string;
  backend_mode?: "" | BackendDispatchMode | string;
}

export type ReportTheme = "light" | "dark" | "ocean" | "paper";
export type SpeedUnit = "MB/s" | "Mbps";
export type ReportStyle = "modern" | "classic" | "minimal";
export type SingleNodeView = "card" | "table";
export type ReportColorPreset =
  | "default"
  | "vivid"
  | "high_contrast"
  | "ocean_grad";
export type ReportLatencyColor =
  | "follow"
  | "emerald"
  | "teal"
  | "sky"
  | "amber"
  | "orange"
  | "rose";
export type ReportSpeedColor =
  | "follow"
  | "emerald"
  | "teal"
  | "sky"
  | "violet"
  | "orange"
  | "rose";
export type ReportScaleTiers = 7 | 9;

export type BackendSelectionMode =
  | "auto_single"
  | "pinned"
  | "manual_required"
  | "none"
  | string;

export interface ReportPreferences {
  scale?: number;
  theme?: ReportTheme | string;
  style?: ReportStyle | string;
  speed_unit?: SpeedUnit | string;
  single_node_view?: SingleNodeView | string;
  title?: string;
  brand?: string;
  footer?: string;
  hide_columns?: string[];
  sort_by?: string;
  mask_ip?: boolean;
  page_size?: number;
  view_mode?: "" | "matrix" | "topology" | string;
  watermark_enabled?: boolean;
  watermark_text?: string;
  watermark_opacity?: number;
  color_preset?: ReportColorPreset | string;
  latency_color?: ReportLatencyColor | string;
  speed_color?: ReportSpeedColor | string;
  scale_tiers?: ReportScaleTiers | number;
  latency_thresholds?: number[];
  speed_thresholds?: number[];
}

export interface UserPreferences {
  default_rule_id?: string;
  default_items?: string[];
  default_backends?: string[];
  last_backends?: string[];
  last_items?: string[];
  last_filter?: NodeFilter;
  last_params?: TaskParams;
  report_prefs?: ReportPreferences;
  updated_at?: string;
}

export interface Rule {
  id: string;
  number?: number;
  owner_id: string;
  group_id?: string;
  name: string;
  description?: string;
  is_default?: boolean;
  sort_by?: string;
  filter: NodeFilter;
  items?: string[];
  backends: string[];
  params: TaskParams;
  per_node_limit?: PayloadBytes | null;
  created_at: string;
  updated_at: string;
}

export interface GroupLimits {
  tasks: number;
  upload_bytes: number;
  download_bytes: number;
}

export interface BackendQuotaView {
  id: string;
  name: string;
  scope_limits: GroupLimits;
  scope_used: GroupLimits;
  scope_reserved: GroupLimits;
  scope_remaining: GroupLimits;
  total_limits?: GroupLimits | null;
  total_used?: GroupLimits | null;
  total_reserved?: GroupLimits | null;
  total_remaining?: GroupLimits | null;
  remaining: GroupLimits;
}

export interface UsageView {
  period: string;
  limits: GroupLimits;
  used: GroupLimits;
  reserved: GroupLimits;
  remaining: GroupLimits;
  pending_reconciliation: number;
  legacy_unknown: boolean;
  member_names?: Record<string, string>;
  members?: Record<string, GroupLimits>;
  backends?: BackendQuotaView[];
  editable: boolean;
}

export interface CatalogView {
  group_id?: string;
  backends: BackendView[];
  default_backends: string[];
  default_backends_pinned?: string[];
  backend_selection_mode?: BackendSelectionMode;
  default_items?: string[];
  default_items_source?: "custom" | "rule" | "preset" | string;
  items: TestItem[];
  backend_items: Record<string, Record<string, string>>;
  backend_speed?: Record<string, SpeedEffective>;
  speed: SpeedSummary;
  max_concurrency: Record<string, number>;
  default_params: TaskParams;
  quick_presets: QuickPreset[];
  rules: Rule[];
  preferences: UserPreferences;
  report_defaults: ReportPreferences;
  group_report_prefs?: ReportPreferences | null;
  usage: UsageView;
  retention_days: number;
  max_backends: number;
  /** Why the space has no usable backend: ok | unallocated | not_enabled | offline. */
  backend_state?: "ok" | "unallocated" | "not_enabled" | "offline" | string;
}

export interface NodeInfo {
  instance_id: string;
  name: string;
  protocol: string;
  source?: {
    kind?: string;
    reference?: string;
  };
}

export interface InvalidEntry {
  index?: number;
  name?: string;
  code?: string;
  message: string;
}

export interface SubscriptionUserInfo {
  upload: number;
  download: number;
  total: number;
  expire: number;
}

export interface SubInfoResponse {
  available: boolean;
  source?: string;
  subscription_info?: SubscriptionUserInfo | null;
  message?: string;
}

export interface InputRequest {
  kind: string;
  value: string;
  file_name?: string;
}

export interface PreviewRequest {
  diagnostic_versions?: Record<string, string>;
  draft_id?: string;
  revision?: number;
  group_id?: string;
  continuation_id?: string;
  per_node_limit?: PayloadBytes | null;
  params?: TaskParams;
  input: InputRequest;
  filter?: NodeFilter;
  items?: string[];
  required_items?: string[];
  backends?: string[];
  selected_node_ids?: string[];
}

export interface SubmitRequest {
  diagnostic_versions?: Record<string, string>;
  draft_id?: string;
  revision?: number;
  group_id?: string;
  continuation_id?: string;
  per_node_limit?: PayloadBytes | null;
  input?: InputRequest;
  filter?: NodeFilter;
  items?: string[];
  required_items?: string[];
  backends?: string[];
  params?: TaskParams;
  selected_node_ids?: string[];
  rule_id?: string;
  subscription_id?: string;
  ephemeral?: boolean;
  direct?: boolean;
}

export interface RetestRequest {
  diagnostic_versions?: Record<string, string>;
  diagnostic?: DiagnosticMode;
  node_id?: string;
  node_ids?: string[];
  failed_only?: boolean;
}

export interface PreviewResponse {
  draft_id: string;
  draft_number?: number;
  revision: number;
  group_id?: string;
  estimate: GroupLimits;
  usage: UsageView;
  filter: NodeFilter;
  params: TaskParams;
  selected_backends: string[];
  per_node_limit?: PayloadBytes | null;
  restrictions?: string[];
  input: { kind: string; value?: string; file_name?: string };
  recognized: number;
  valid: number;
  filtered: number;
  nodes: NodeInfo[];
  candidates: NodeInfo[];
  selection: { offered: TestItem[]; selected: string[] };
  unavailable?: string[];
  backends?: BackendView[];
  backend_items: Record<string, Record<string, string>>;
  backend_speed?: Record<string, SpeedEffective>;
  failures?: Failure[];
  invalid?: InvalidEntry[];
  warnings?: string[];
  duplicate_names?: string[];
  subscription_info?: SubscriptionUserInfo | null;
}

export interface BackendProgress {
  total: number;
  done: number;
  failed: number;
  skipped: number;
  nodes_done: number;
  nodes_total: number;
}

export interface TaskProgress {
  started_at?: string | null;
  nodes_done?: number;
  nodes_total?: number;
  total: number;
  done: number;
  failed: number;
  skipped: number;
}

export interface TaskStatus {
  diagnostic_mode?: DiagnosticMode;
  task_id: string;
  title?: string;
  report_number?: number;
  backends?: string[];
  backend_names?: Record<string, string>;
  item_labels?: string[];
  source_kind?: string;
  source_label?: string;
  group_id?: string;
  actor_id: string;
  subscription_id?: string;
  schedule_id?: string;
  created_at: string;
  updated_at: string;
  state: "pending" | "running" | "partial" | "completed" | "failed" | "canceling" | "canceled" | string;
  progress: TaskProgress;
  queue_position?: number;
  queue_length?: number;
  backend_progress?: Record<string, BackendProgress>;
  failure?: Failure | null;
  ephemeral?: boolean;
  expires_at?: string | null;
  can_export_nodes?: boolean;
}

export interface TaskListResponse {
  tasks: TaskStatus[];
  total?: number;
}

export interface NetworkInfo {
  ip?: string;
  family?: string;
  country?: string;
  region?: string;
  region_en?: string;
  flag?: string;
  asn?: number;
  organization?: string;
  label?: string;
}

export interface Sample {
  offset: number;
  value: number;
}

export interface IPQuality {
  score?: number;
  risk_level?: string;
  ip_type?: string;
  native?: boolean;
  proxy?: boolean;
  vpn?: boolean;
  tor?: boolean;
  tags?: string[];
}

export interface BackendOutcome {
  state: string;
  code?: string;
  reason?: string;
  reason_en?: string;
  detail?: string;
  notice?: string;
  notice_en?: string;
}

export interface Measurement {
  diagnostic?: Observation;
  task_id: string;
  node_id: string;
  backend_id: string;
  item_id: string;
  kind: string;
  unit: string;
  direction?: string;
  status: string;
  failure_owner?: string;
  has_value: boolean;
  value: number;
  samples?: Sample[];
  has_text?: boolean;
  text?: string;
  script_color?: string;
  script_background?: string;
  message?: string;
  reason?: string;
  reason_en?: string;
  network_note?: string;
  network_note_en?: string;
  service_region?: string;
  site_region?: string;
  partial_label?: string;
  evidence?: string;
  payload_bytes?: number;
  threads?: number;
  nat_type?: string;
  ip_quality?: IPQuality | null;
  unlock_relation?: "native" | "cross_region" | string;
  exit_region?: string;
  entrances?: NetworkInfo[];
  network?: NetworkInfo | null;
  stats?: {
    count: number;
    min: number;
    max: number;
    mean: number;
    total?: number;
    stddev?: number;
    peak: number;
    loss_percent: number;
  } | null;
  tested_at?: string;
}

export interface BackendRun {
  backend_id: string;
  state: string;
  attempt: number;
  failure?: Failure | null;
  updated_at: string;
  notices?: string[];
}

export interface ReportMeta {
  app_version?: string;
  backend_versions?: Record<string, string>;
  elapsed_seconds?: number;
  has_elapsed?: boolean;
  total_traffic_bytes?: number;
  download_threads?: number;
  upload_threads?: number;
  ping_count?: number;
  filter_summary?: string;
  sort_by?: string;
}

export interface TaskResult {
  diagnostic_params?: TaskParams;
  task_id: string;
  title?: string;
  state: string;
  actor_id: string;
  subscription_id?: string;
  schedule_id?: string;
  created_at: string;
  started_at?: string | null;
  group_id?: string;
  ephemeral?: boolean;
  expires_at?: string | null;
  can_export_nodes?: boolean;
  sort_by?: string;
  node_order: string[];
  node_names: Record<string, string>;
  node_keys?: Record<string, string>;
  node_protocols?: Record<string, string>;
  node_entrances?: Record<string, NetworkInfo[]>;
  node_entrance_notes?: Record<string, string>;
  node_entrance_notes_en?: Record<string, string>;
  backends: string[];
  backend_names?: Record<string, string>;
  backend_states?: Record<string, BackendOutcome>;
  backend_speed?: Record<string, FrozenSpeed>;
  selected_items: string[];
  selection?: { offered: TestItem[]; selected: string[] };
  measurements: Measurement[];
  backend_runs?: BackendRun[];
  failure?: Failure | null;
  meta?: ReportMeta | null;
}

export interface SkippedExportNode {
  instance_id?: string;
  name: string;
  protocol: string;
  reason: string;
  reason_en?: string;
}

export interface ExportNodesRequest {
  format?: "mihomo_yaml" | "share_links" | "base64" | "singbox_json";
  naming?: "original" | "with_metrics";
  preview_only?: boolean;
  backend_id?: string;
  backend_mode?: "single" | "any" | "all";
  search?: string;
  status?: "all" | "healthy" | "issues" | "partial";
  protocols?: string[];
  max_latency_ms?: number;
  min_download_mbps?: number;
  require_unlocks?: string[];
  require_full_unlock?: boolean;
  node_ids?: string[];
}

export interface ExportNodesResponse {
  format: string;
  naming: string;
  filename: string;
  content_type: string;
  total_nodes: number;
  matched_count: number;
  exported_count: number;
  skipped_count: number;
  skipped?: SkippedExportNode[];
  content?: string;
  links?: string[];
}

export interface ProbeMatch {
  status_codes?: number[];
  body_regex?: string;
  header_regex?: string;
  url_regex?: string;
}

export interface CustomProbe {
  id: string;
  name: string;
  name_en?: string;
  group?: string;
  description?: string;
  enabled: boolean;
  order?: number;
  url: string;
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  follow_redirects?: boolean;
  timeout_seconds?: number;
  restricted?: ProbeMatch;
  full?: ProbeMatch;
  partial?: ProbeMatch;
  restricted_url_regex?: string;
  full_url_regex?: string;
  partial_url_regex?: string;
  partial_label?: string;
  region_regex?: string;
  region_source?: string;
}

export interface ProbePresetPack {
  id: string;
  name: string;
  name_en?: string;
  region?: string;
  description?: string;
  recommended?: boolean;
  probes: CustomProbe[];
}

export interface RetentionStatus {
  days: number;
  stored_tasks: number;
  ephemeral_tasks: number;
  oldest_task_at?: string | null;
  last_cleanup_at?: string | null;
  last_purged_count: number;
}

export interface SubStoreSettings {
  base_url: string;
  target: string;
  subscription_name: string;
  convert_content: boolean;
  timeout_seconds: number;
}

export interface TelegramSettings {
  token?: string;
  clear_token?: boolean;
  has_token?: boolean;
  token_hint?: string;
  username: string;
  mini_app_name: string;
  base_url: string;
  file_base_url: string;
  page_size: number;
  upload_kib_per_second: number;
  disable_auto_report: boolean;
}

export interface CompatReverseTarget {
  id: string;
  url: string;
  token?: string;
  clear_token?: boolean;
  has_token?: boolean;
  token_hint?: string;
  build_token?: string;
  clear_build_token?: boolean;
  has_build_token?: boolean;
  build_token_hint?: string;
  skip_cert_verify?: boolean;
  ca_file?: string;
  ca_pem?: string;
  clear_ca?: boolean;
  has_ca?: boolean;
  upload_enabled?: boolean;
  max_concurrent_nodes?: number;
  pool_size?: number;
  backend_id?: string;
  version?: string;
  enabled: boolean;
}

export interface CompatReverseClientStatus {
  id: string;
  url: string;
  connected: boolean;
  control_connected: boolean;
  active_sessions: number;
  pool_target: number;
  last_error?: string;
  last_connected_at?: string | null;
}

export interface CompatSettings {
  enabled: boolean;
  listen: string;
  path: string;
  token?: string;
  clear_token?: boolean;
  has_token?: boolean;
  token_hint?: string;
  build_token?: string;
  clear_build_token?: boolean;
  has_build_token?: boolean;
  build_token_hint?: string;
  upload_enabled: boolean;
  max_concurrent_nodes?: number;
  backend_id: string;
  version: string;
  reverse_targets?: CompatReverseTarget[];
}

export interface RuntimeStatus {
  telegram_running: boolean;
  telegram_error?: string;
  compat_running: boolean;
  compat_url?: string;
  compat_error?: string;
  compat_reverse?: CompatReverseClientStatus[];
}

export interface GeoSourceStatus {
  kind: string;
  source?: string;
  updated_at?: string;
  error?: string;
}

export interface TaskSettings {
  max_backends: number;
  max_concurrent_tasks?: number;
  serialize_same_backend_bandwidth?: boolean;
  submit_rate_limit_per_minute?: number;
  group_submit_rate_limit_per_minute?: number;
  health_probe_interval_seconds?: number;
  health_probe_failure_threshold?: number;
}

export interface SystemSettingsView {
  retention: RetentionStatus;
  targets: TargetSpec[];
  target_presets: TargetPreset[];
  custom_probes: CustomProbe[];
  probe_preset_packs: ProbePresetPack[];
  report_defaults: ReportPreferences;
  substore: SubStoreSettings;
  telegram: TelegramSettings;
  compat: CompatSettings;
  runtime: RuntimeStatus;
  speed: SpeedLimits;
  task: TaskSettings;
  geo?: GeoSourceStatus[];
}

export interface SetupStatus {
  needs_setup: boolean;
  retention_days?: number;
  has_targets?: boolean;
  target_presets?: TargetPreset[];
  probe_preset_packs?: ProbePresetPack[];
}

export interface GroupAllocation {
  id: string;
  name: string;
  enabled: boolean;
  backends: string[];
  limits: GroupLimits;
  max_concurrency?: number;
}

export interface GroupPolicy {
  enabled: boolean;
  backends: string[];
  limits: GroupLimits;
  max_concurrency?: number;
  listed_only: boolean;
  telegram_users?: string[];
  private_details: boolean;
  direct_image?: boolean;
  default_items?: string[];
  default_backends?: string[];
  allow_public_share?: boolean;
  report_prefs?: ReportPreferences | null;
  schedules_enabled?: boolean | null;
  max_schedules?: number;
}

export interface TaskShare {
  id: string;
  task_id: string;
  token: string;
  share_path: string;
  created_by: string;
  created_at: string;
  expires_at: string;
  revoked_at?: string | null;
  active: boolean;
}

export interface SharedMeta {
  expires_at: string;
  read_only: boolean;
}

export interface SharedTaskView {
  share: SharedMeta;
  status: TaskStatus;
  result: TaskResult;
  report_prefs?: ReportPreferences;
}

export interface APITokenView {
  id: string;
  user_id: string;
  name: string;
  token_prefix: string;
  created_by: string;
  created_at: string;
  expires_at?: string | null;
  last_used_at?: string | null;
  revoked_at?: string | null;
  active: boolean;
  expired?: boolean;
}

export interface APITokenCreated extends APITokenView {
  token: string;
}

export interface Group extends GroupAllocation {
  policy: GroupPolicy;
}

/** One allocated backend in the group space management view. Hidden backends
 *  carry no name/state for anyone but an instance administrator; a deleted
 *  backend carries only its id. */
export interface AllocatedBackend {
  id: string;
  name?: string;
  state?: BackendView["state"];
  enabled: boolean;
  hidden?: boolean;
}

/** GET /v1/groups/{id}/policy (group or instance administrators only). */
export interface GroupManageView extends Group {
  allocated_backends?: AllocatedBackend[];
  default_direct_image?: boolean;
}

export interface AuditEntry {
  at: string;
  actor: string;
  actor_name?: string;
  group_id?: string;
  action: string;
  subject: string;
}

export interface ScriptDetail {
  id: string;
  name: string;
  version: string;
  description?: string;
  kind?: string;
  format?: "" | "auto" | "shione" | "miaospeed" | string;
  item_id: string;
  enabled: boolean;
  code?: string;
  timeout_seconds?: number;
  builtin?: boolean;
}

export interface LinkChallenge {
  code?: string;
  telegram_id: string;
  proved: boolean;
  expires_at: string;
  personal_tasks: number;
  personal_rules: number;
}

export interface InvitePresetOption {
  kind: "quick" | "rule" | "custom" | string;
  id: string;
  name: string;
  description?: string;
  items?: string[];
  sort_by?: string;
}

export interface InviteBackendSummary {
  diagnostics?: Offer;
  id: string;
  name: string;
  state: "online" | "offline" | "degraded" | "unknown" | string;
}

export type InviteState =
  | "open"
  | "claimed"
  | "pending_confirm"
  | "submitted"
  | "canceled"
  | "expired"
  | string;

export interface InviteContext {
  id: string;
  state: InviteState;
  role: "invitee" | "sponsor" | string;
  can_submit: boolean;
  group_id: string;
  group_title: string;
  sponsor_name: string;
  recipient_id: number;
  recipient_name?: string;
  quota_scope: "group" | "personal" | string;
  quota_label: string;
  personal_group_report: boolean;
  require_confirm: boolean;
  allow_pick: boolean;
  preset: InvitePresetOption;
  available_presets?: InvitePresetOption[];
  offered_items?: TestItem[];
  speed?: SpeedEffective | null;
  backends: InviteBackendSummary[];
  available_backends?: InviteBackendSummary[];
  max_backends?: number;
  backend_selection_mode?: BackendSelectionMode;
  items?: string[];
  filter: NodeFilter;
  filter_locked: boolean;
  expires_at: string;
  claim_expires_at?: string | null;
  server_now: string;
  draft_id?: string;
  draft_revision?: number;
  draft_preview?: PreviewResponse;
  diagnostic?: DiagnosticMode;
  draft_nodes?: number;
  task_id?: string;
  report_prefs?: ReportPreferences;
}

export interface InvitePreviewResponse extends PreviewResponse {
  preset: InvitePresetOption;
  claim_expires_at?: string | null;
}

export interface InviteSubmitRequest {
  diagnostic?: DiagnosticMode;
  draft_id?: string;
  revision?: number;
  input?: {
    kind: string;
    value: string;
    file_name?: string;
  };
  filter?: NodeFilter;
  preset_kind?: string;
  preset_id?: string;
  items?: string[];
  backends?: string[];
  download_threads?: number;
  upload_threads?: number;
}

export interface InviteSubmitResponse {
  id: string;
  state: InviteState;
  task_id?: string;
  draft_id?: string;
  draft_nodes?: number;
  status?: TaskStatus | null;
}

// ---------------------------------------------------------------------------
// Subscriptions, Scheduled Inspections, Trends & Notification Governance (R3, R8)

export type SubscriptionSourceKind = "url" | "share_links" | "native_yaml" | string;

export interface SubscriptionLastSummary {
  state: TaskStatus["state"];
  nodes_total: number;
  nodes_healthy: number;
  nodes_failed: number;
  pass_rate: number;
  avg_latency_ms?: number;
  min_latency_ms?: number;
  avg_download_mbps?: number;
  peak_download_mbps?: number;
  avg_upload_mbps?: number;
  peak_upload_mbps?: number;
  unlock_hits?: number;
  unlock_summary?: Record<string, number>;
}

export interface Subscription {
  id: string;
  user_id: string;
  group_id?: string;
  name: string;
  note?: string;
  tags: string[];
  source_kind: SubscriptionSourceKind;
  source_preview: string;
  source?: string;
  default_rule_id?: string;
  default_preset_id?: string;
  default_items?: string[];
  default_backends?: string[];
  sub_info?: SubscriptionUserInfo | null;
  sub_info_updated_at?: string | null;
  last_task_id?: string;
  last_run_at?: string | null;
  last_summary?: SubscriptionLastSummary | null;
  schedule_count?: number;
  can_edit: boolean;
  created_at: string;
  updated_at: string;
}

export interface SubscriptionInput {
  group_id?: string;
  name: string;
  note?: string;
  tags?: string[];
  source_kind: SubscriptionSourceKind;
  source?: string;
  default_rule_id?: string;
  default_preset_id?: string;
  default_items?: string[];
  default_backends?: string[];
}

export interface SubscriptionListResponse {
  subscriptions: Subscription[];
  can_manage: boolean;
  zero_retention: boolean;
  retention_days: number;
}

export interface SubscriptionRefreshResponse {
  available: boolean;
  subscription: Subscription;
  message?: string;
}

export interface SubscriptionRunRequest {
  backends?: string[];
  items?: string[];
  rule_id?: string;
  preset_id?: string;
  filter?: NodeFilter;
  params?: TaskParams;
  per_node_limit?: PayloadBytes | null;
  ephemeral?: boolean;
  direct?: boolean;
}

export interface SubscriptionMetricPoint {
  id: number;
  subscription_id: string;
  schedule_id?: string;
  task_id?: string;
  recorded_at: string;
  state: TaskStatus["state"];
  nodes_total: number;
  nodes_healthy: number;
  nodes_failed: number;
  pass_rate: number;
  avg_latency_ms: number;
  min_latency_ms: number;
  avg_download_mbps: number;
  peak_download_mbps: number;
  avg_upload_mbps: number;
  peak_upload_mbps: number;
  unlock_hits: number;
  unlock_summary?: Record<string, number>;
}

export type TrendWindow = "7d" | "30d" | "90d" | "all";

export interface SubscriptionTrendsResponse {
  subscription_id: string;
  window: TrendWindow | string;
  zero_retention: boolean;
  retention_days: number;
  points: SubscriptionMetricPoint[];
}

export interface AlertConfig {
  enabled: boolean;
  min_pass_rate?: number;
  alert_on_all_failed?: boolean;
  max_min_latency_ms?: number;
  required_unlocks?: string[];
  notify_telegram?: boolean;
  notify_webhook?: boolean;
  telegram_chat_id?: number;
}

export interface Schedule {
  id: string;
  user_id: string;
  group_id?: string;
  subscription_id: string;
  subscription_name?: string;
  name: string;
  cron_expr: string;
  enabled: boolean;
  backends: string[];
  items?: string[];
  rule_id?: string;
  filter: NodeFilter;
  params: TaskParams;
  alert_config: AlertConfig;
  consecutive_failures: number;
  paused_reason?: string;
  last_run_at?: string | null;
  last_task_id?: string;
  last_status?: string;
  next_run_at?: string | null;
  next_runs?: string[];
  can_edit: boolean;
  created_at: string;
  updated_at: string;
}

export interface ScheduleInput {
  group_id?: string;
  subscription_id: string;
  name: string;
  cron_expr: string;
  enabled?: boolean;
  backends?: string[];
  items?: string[];
  rule_id?: string;
  filter?: NodeFilter;
  params?: TaskParams;
  alert_config?: AlertConfig;
}

export interface ScheduleListResponse {
  schedules: Schedule[];
  can_manage: boolean;
  schedules_enabled: boolean;
  group_schedules_enabled: boolean;
  min_cron_interval_minutes: number;
  max_schedules: number;
  zero_retention: boolean;
  telegram_configured: boolean;
  webhook_configured: boolean;
}

export interface CronPreviewRequest {
  cron_expr: string;
  count?: number;
}

export interface CronPreviewResponse {
  valid: boolean;
  cron_expr: string;
  next_runs?: string[];
  min_interval_minutes: number;
  actual_min_minutes?: number;
  timezone: string;
  error?: string;
}

export interface NotificationSettings {
  schedules_enabled: boolean;
  min_cron_interval_minutes: number;
  max_schedules_per_user: number;
  max_schedules_per_group: number;
  max_consecutive_failures: number;
  telegram_enabled: boolean;
  public_base_url?: string;
  webhook_enabled: boolean;
  webhook_url?: string;
  clear_webhook_url?: boolean;
  has_webhook_url?: boolean;
  webhook_url_hint?: string;
  webhook_secret?: string;
  clear_webhook_secret?: boolean;
  has_webhook_secret?: boolean;
  webhook_secret_hint?: string;
}

export interface NotificationOverviewStats {
  subscriptions_total: number;
  schedules_total: number;
  schedules_enabled: number;
  schedules_paused: number;
  telegram_bot_running: boolean;
}

export interface NotificationSettingsView extends NotificationSettings {
  stats: NotificationOverviewStats;
}

export interface TestNotificationRequest {
  channel?: "webhook" | "telegram" | string;
  webhook_url?: string;
  webhook_secret?: string;
  telegram_chat_id?: number;
}

export interface TestNotificationResult {
  ok: boolean;
  channel: string;
  status_code?: number;
  latency_ms: number;
  error?: string;
}
