import type { CommentRenderModelV1 } from './commentMarkdown'

export type MonitoringInstanceRecord = {
  vps_id?: string
  vps_lifecycle_status?: VPSLifecycleStatus
  is_current?: boolean
  ever_connected?: boolean
  last_trusted_online_at?: string | null
  heartbeat_reconnect_until?: string | null
  monitoring_instance_id: string
  display_name: string
  group: string
  region: string
  city: string
  provider: string
  lifecycle_status: string
  monitoring_status: string
  binding_status: string
  labels: string[]
  note: string
  current_health_status: string
  last_heartbeat_at?: string
  last_sync_at?: string
  current_active_incident_count: number
  current_primary_issue_summary: string
  last_action?: LastAction | null
  archived_at?: string | null
  archived_reason?: string
  created_at: string
  updated_at: string
  /** 资料（group / labels / note）编辑的 If-Match 令牌；updated_at 会被同步推进，不能用于资料并发控制。 */
  metadata_updated_at: string
}

export type MonitoringInstanceListScope = 'active' | 'retired' | 'all'

export type MonitoringInstancePhase = {
  session_id: string
  capability: string
  fingerprint_hash: string
  started_at: string
  ended_at?: string | null
  last_trusted_online_at?: string | null
  ever_connected: boolean
}

export type MonitoringInstanceManagementVPSLink = {
  link_id: string
  vps_id: string
  display_name: string
  lifecycle_status: string
  usage_status?: string
  usage_tags?: string[]
  acquisition_source?: string
  linked_at: string
  note: string
}

export type MonitoringInstanceManagementCounts = {
  heartbeat_count: number
  host_sample_count: number
  probe_observation_count: number
  host_sample_daily_aggregate_count: number
  ip_quality_report_count: number
  active_incident_count: number
  state_change_event_count: number
  notification_record_count: number
  asset_lifecycle_action_step_count: number
  command_action_audit_count: number
  active_vps_link_count: number
}

export type DependencyClassification =
  | 'current'
  | 'residual'
  | 'paused'
  | 'historical'
  | 'needs_confirmation'

export type DependencyImpact = {
  object_type: string
  object_id: string
  vps_id: string
  vps_lifecycle_status: string
  relation_type: string
  relation_id: string
  relation_status: string
  classification: DependencyClassification | string
}

export type SharedObjectReference = {
  object_type: string
  object_id: string
}

export type GlobalActionConfirmation = {
  preview_digest: string
  confirm_shared_impact: boolean
}

export type MonitoringInstanceManagementActionKey =
  | 'retire'
  | 'restore'
  | 'archive'
  | 'restore_from_archive'
  | 'permanent_cleanup'

export type MonitoringInstanceManagementActionReview = {
  allowed: boolean
  blockers: string[]
  warnings: string[]
}

export type MonitoringInstanceManagementReview = {
  record: MonitoringInstanceRecord
  active_vps_links: MonitoringInstanceManagementVPSLink[]
  counts: MonitoringInstanceManagementCounts
  action_reviews: Record<MonitoringInstanceManagementActionKey, MonitoringInstanceManagementActionReview>
  dependency_impacts: DependencyImpact[]
  preview_digest: string
  empty_mistake_candidate: boolean
}

export type MonitoringInstanceLifecycleManagementInput = GlobalActionConfirmation & {
  reason: string
}

export type MonitoringInstanceArchiveInput = GlobalActionConfirmation & {
  reason: string
  confirmation_name: string
}

export type MonitoringInstancePermanentCleanupInput = GlobalActionConfirmation & {
  reason: string
  confirmation_name: string
}

export type MonitoringInstancePermanentCleanupResult = {
  monitoring_instance_id: string
  counts: MonitoringInstanceManagementCounts
  deleted_reference_count: number
  deleted: boolean
}

export type LastAction = {
  action_id: string
  command_id: string
  status: 'pending' | 'done'
  sensitivity?: 'standard' | 'sensitive'
  queued_at?: string
  stdout?: string
  stderr?: string
  exit_code?: number
  completed_at?: string
  output_expires_at?: string
  output_expired?: boolean
}

export type CommandAuditWindow = '24h' | '7d' | '30d' | 'all' | 'custom'
export type CommandAuditOutcome = 'rejected' | 'queued' | 'dispatched' | 'succeeded' | 'failed' | 'cancelled'

export type CommandAuditEvent = {
  audit_id: string
  event_type: 'queued' | 'dispatched' | 'completed' | 'rejected' | 'cancelled'
  source: 'web' | 'agent_sync'
  occurred_at: string
  exit_code?: number
  rejection_reason?: 'sensitive_confirmation_required'
}

export type CommandAuditMonitoringInstance = {
  id: string
  name: string
  deleted: boolean
}

export type CommandAuditActor = {
  user_id: string
  username: string
  display_name: string
}

export type CommandAuditAction = {
  id: string
  action_id?: string
  monitoring_instance: CommandAuditMonitoringInstance
  command_id: string
  sensitivity: 'standard' | 'sensitive'
  outcome: CommandAuditOutcome
  actor: CommandAuditActor | null
  started_at: string
  events: CommandAuditEvent[]
}

export type CommandAuditListResponse = {
  items: CommandAuditAction[]
  next_cursor?: string
}

export type CommandAuditListFilter = {
  cursor?: string
  window?: CommandAuditWindow
  started_from?: string
  started_to?: string
  monitoring_instance?: string
  command_id?: string
  sensitivity?: 'standard' | 'sensitive'
  outcome?: CommandAuditOutcome
  actor?: string
  action_id?: string
  limit?: number
}

export type OnboardingPhase =
  | '未开始接入'
  | '已绑定，等待稳定观测'
  | '接入完成'
  | '绑定冲突待处理'

export type PendingBindingMetadata = {
  fingerprint: string
  first_seen_at?: string
  last_seen_at?: string
  attempt_count: number
}

export type MonitoringInstanceInstallCommandIssue = {
  command: string
  issued_at: string
  expires_at: string
  installer_url: string
  public_base_url: string
  agent_version: string
  release_repo: string
  /** Release-source revision the command was built from; absent from an older Center. */
  release_source_revision?: number
}

export type UpdateMonitoringInstanceMetadataInput = {
  labels: string[]
  group?: string
  note: string
}

export type CreateMonitoringInstanceInput = {
  display_name: string
  group: string
  region: string
  city: string
  provider: string
  labels: string[]
  note: string
}

export type MonitoringInstanceOnboardingState = MonitoringInstanceRecord & {
  phase: OnboardingPhase
  has_host_sample: boolean
  has_accepted_observation: boolean
  enrollment_token_issued_at?: string
  current_binding_fingerprint_summary?: string
  pending_binding?: PendingBindingMetadata
}

export type ContainerInfo = {
  id: string
  name: string
  image: string
  status: string
  cpu_pct?: number
  mem_pct?: number
}

type HostIOObservations = {
  disk_await_ms?: number | null
  disk_queue_depth?: number | null
  /** Kernel I/O pressure avg10 percentages. */
  io_psi_some_pct?: number | null
  io_psi_full_pct?: number | null
}

export type HostSample = HostIOObservations & {
  monitoring_instance_id: string
  observed_at: string
  received_at: string
  agent_version: string
  fingerprint: string
  cpu_usage_pct: number
  cpu_rates_valid?: boolean | null
  load_1: number
  load_5: number
  load_15: number
  mem_used_pct: number
  mem_available_bytes: number
  mem_total_bytes: number
  swap_used_pct: number
  disk_used_pct: number
  disk_total_bytes: number
  inode_used_pct: number
  net_in_bytes_per_sec: number
  net_out_bytes_per_sec: number
  network_rates_valid?: boolean | null
  cpu_iowait_pct: number
  cpu_steal_pct: number
  disk_read_bytes_per_sec: number
  disk_write_bytes_per_sec: number
  disk_busy_pct: number
  uptime_seconds: number
  maintenance_context: boolean
  is_backfilled: boolean
  sync_batch_id: string
  containers?: ContainerInfo[]
}

export type MonitoringRuntimeWindow = {
  key: string
  started_at: string
  ended_at: string
  bucket_count: number
  available_started_at: string | null
  available_ended_at: string | null
  sample_count: number
}

/**
 * Which network accounting produced a rate. `uplink`: the Agent's selected
 * default-route interface; `legacy`: older Agents' sum over every interface.
 */
export type NetworkRateScope = 'uplink' | 'legacy'

export type HostMetricPoint = HostIOObservations & {
  observed_at: string
  precision_seconds?: number
  sample_count: number
  cpu_usage_pct: number | null
  mem_used_pct: number | null
  disk_used_pct: number | null
  inode_used_pct: number | null
  load_5: number | null
  cpu_iowait_pct: number | null
  net_in_bytes_per_sec: number | null
  net_out_bytes_per_sec: number | null
  load_1?: number | null
  load_15?: number | null
  swap_used_pct?: number | null
  disk_busy_pct?: number | null
  disk_read_bytes_per_sec?: number | null
  disk_write_bytes_per_sec?: number | null
  /** Present only when every valid network row in the bucket shares one scope; mixed buckets null the rates and omit it. */
  network_rate_scope?: NetworkRateScope
}

export type HostSampleStreamMessage = {
  type: 'host_sample'
  monitoring_instance_id: string
  sample: HostSample
  received_at: string
}

export type OnlineEvidenceStreamMessage = {
  type: 'online_evidence'
  monitoring_instance_id: string
  last_trusted_online_at: string | null
  read_at: string
}

export type TelemetryPoint = {
  /** Detail snapshots reference the original curve before any timestamp deduplication. */
  PointIndex?: number
  At: string
  NetworkScope?: string
  Values?: Record<string, number>
  Maintenance?: boolean
  Backfilled?: boolean
  Event?: boolean
}

export type TelemetryStat = {
  N: number
  EstimatedBytes?: number
  CoveredSeconds?: number
  Sum: number
  Min: number
  Max: number
  MinAt: string
  MaxAt: string
}

export type TelemetryWindow = {
  /** Source precisions represented by a detail projection's archive summary. */
  source_spans?: number[]
  kind: 'host' | 'heartbeat'
  bucket_at: string
  approximate?: boolean
  span_seconds: number
  payload: {
    N: number
    First: string
    Last: string
    Backfilled: number
    Maintenance: number
    Stats?: Record<string, TelemetryStat> | null
    Points?: TelemetryPoint[] | null
    Events?: TelemetryPoint[] | null
    NetworkScope?: string
    LiveFirst?: string
    LiveLast?: string
    MaxGapMS: number
    Gaps: number
    Partial: boolean
  }
}

export type MonitoringInstanceRuntimeFacts = {
  monitoring_instance_id: string
  read_at?: string
  window?: MonitoringRuntimeWindow
  latest_host_sample: HostSample | null
  host_metric_points?: HostMetricPoint[]
  history_windows?: TelemetryWindow[]
  heartbeat_history?: TelemetryWindow[]
  recent_host_samples?: HostSample[]
}

export type TargetType = 'service' | 'china_reference'

export type TargetRunStatus = '启用' | '维护中' | '暂停'

export type TargetObservationFreshnessState =
  | 'inactive'
  | 'uncovered'
  | 'unobserved'
  | 'pending'
  | 'fresh'
  | 'partial'
  | 'stale'

export type ProbeObservationFreshnessState = 'pending' | 'fresh' | 'stale'

export type ProbeObservationFreshness = {
  probe_item_id: string
  state: ProbeObservationFreshnessState
  effective_frequency_tier: FrequencyTier
  stale_after_seconds: number
  last_observed_at: string | null
  expected_since: string
  deadline_at: string
}

export type TargetObservationFreshness = {
  state: TargetObservationFreshnessState
  evaluated_at: string
  enabled_probe_count: number
  fresh_probe_count: number
  pending_probe_count: number
  stale_probe_count: number
  probes: ProbeObservationFreshness[]
}

export type TargetRecord = {
  target_id: string
  lifecycle_status: 'active' | 'retired'
  name: string
  target_type: TargetType
  host: string
  base_port?: number
  execution_monitoring_instance_labels: string[]
  run_status: TargetRunStatus
  group: string
  labels: string[]
  note: string
  current_health_status: string
  current_active_incident_count: number
  enabled_probe_count: number
  observation_freshness: TargetObservationFreshness
  matching_executor_count: number
  last_success_at?: string
  last_failure_at?: string
  current_primary_issue_summary: string
  created_at: string
  updated_at: string
}

export type UpdateTargetMetadataInput = {
  group?: string
  labels: string[]
  note: string
}

export type CreateTargetInput = {
  name: string
  target_type: TargetType
  host: string
  base_port?: number
  execution_monitoring_instance_labels: string[]
  run_status: TargetRunStatus
  group: string
  labels: string[]
  note: string
}

export type ProbeKind = 'tcp' | 'http' | 'tls'

export type FrequencyTier = '5s' | '1m' | '5m' | '15m' | '6h'

export type ProbeItemRecord = {
  probe_item_id: string
  target_id: string
  probe_kind: ProbeKind
  enabled: boolean
  frequency_tier: FrequencyTier
  timeout_seconds: number
  config: Record<string, unknown>
  created_at: string
  updated_at: string
}

export type CreateProbeItemInput = {
  probe_kind: ProbeKind
  enabled: boolean
  frequency_tier: FrequencyTier
  timeout_seconds: number
  config: Record<string, unknown>
}

export type UpdateProbeItemInput = CreateProbeItemInput

export type ProbeObservation = {
  monitoring_instance_id: string
  target_id: string
  probe_item_id: string
  probe_kind: ProbeKind
  observed_at: string
  received_at: string
  agent_version: string
  fingerprint: string
  result_kind: string
  latency_ms: number | null
  http_status: number | null
  tls_expiry_days: number | null
  error_code?: string
  error_summary?: string
  maintenance_context: boolean
  is_backfilled: boolean
  sync_batch_id: string
}

export type TargetRuntimeFacts = {
  target_id: string
  latest_probe_observations: ProbeObservation[]
  recent_probe_observations: ProbeObservation[]
}

export type ObservabilityObjectType = 'monitoring_instance' | 'target'

export type IncidentSeverity = '正常' | '关注' | '告警' | '严重'

export type StateChangeEventType =
  | 'incident_started'
  | 'incident_escalated'
  | 'incident_recovered'
  | 'monitoring_instance_binding_rebind_confirmed'
  | 'monitoring_instance_binding_pending_rejected'
  | 'monitoring_instance_binding_reset'
  | 'monitoring_instance_lifecycle_updated'
  | 'monitoring_instance_retired'
  | 'monitoring_instance_retirement_reconciled'
  | 'monitoring_instance_restored_to_observing'
  | 'monitoring_instance_restored_from_archive'
  | 'monitoring_instance_monitoring_maintenance_entered'
  | 'monitoring_instance_monitoring_maintenance_exited'
  | 'monitoring_instance_monitoring_paused'
  | 'monitoring_instance_monitoring_resumed'
  | 'target_maintenance_entered'
  | 'target_maintenance_exited'
  | 'target_paused'
  | 'target_resumed'
  | 'target_archived'
  | 'target_restored_to_paused'

export const STATE_CHANGE_EVENT_TYPE_LABELS: Record<StateChangeEventType, string> = {
  incident_started: '异常开始',
  incident_escalated: '异常升级',
  incident_recovered: '异常恢复',
  monitoring_instance_binding_rebind_confirmed: '确认重新绑定',
  monitoring_instance_binding_pending_rejected: '拒绝待确认指纹',
  monitoring_instance_binding_reset: '绑定已重置',
  monitoring_instance_lifecycle_updated: '监控实例生命周期已更新',
  monitoring_instance_retired: '监控实例已退役',
  monitoring_instance_retirement_reconciled: '监控实例退役残留已整理',
  monitoring_instance_restored_to_observing: '监控实例恢复到观察中',
  monitoring_instance_restored_from_archive: '监控实例已从归档恢复',
  monitoring_instance_monitoring_maintenance_entered: '监控实例进入维护',
  monitoring_instance_monitoring_maintenance_exited: '监控实例退出维护',
  monitoring_instance_monitoring_paused: '监控实例暂停监控',
  monitoring_instance_monitoring_resumed: '监控实例恢复监控',
  target_maintenance_entered: '目标进入维护',
  target_maintenance_exited: '目标退出维护',
  target_paused: '目标已暂停',
  target_resumed: '目标已恢复',
  target_archived: '目标已归档',
  target_restored_to_paused: '目标已恢复为暂停',
}

export type StateChangeEventRecord = {
  event_id?: string
  incident_id: string
  incident_class: string
  object_type: ObservabilityObjectType
  object_id: string
  event_type: StateChangeEventType
  severity: IncidentSeverity | ''
  summary: string
  created_at: string
}

export type EventListResponse = {
  items: StateChangeEventRecord[]
}

export type DashboardOverview = {
  snapshot_generated_at: string
  total_monitoring_instance_count: number
  total_target_count: number
  abnormal_monitoring_instance_count: number
  abnormal_target_count: number
  unobserved_target_count: number
  stale_target_count: number
  severe_monitoring_instance_count: number
  severe_target_count: number
  maintenance_monitoring_instance_count: number
  maintenance_target_count: number
  pending_onboarding_monitoring_instance_count: number
  paused_monitoring_instance_count: number
  retired_monitoring_instance_count: number
  paused_target_count: number
  archived_target_count: number
  recent_new_incident_count: number
  recent_recovery_count: number
  group_summaries: DashboardGroupSummary[]
  notification_status: DashboardNotificationStatus
  asset_summary: DashboardAssetSummary
  abnormal_monitoring_instances: DashboardMonitoringInstanceSummary[]
  abnormal_targets: DashboardTargetSummary[]
  recent_events: StateChangeEventRecord[]
  /**
   * 24-element array of per-hour incident_started counts. Index 0 is 23
   * hours ago, index 23 is the current hour. Optional — older backends
   * (and unit-test fixtures) may omit it; consumers should treat missing
   * as "no trend data, hide sparkline".
   */
  new_incident_trend_24h?: number[]
  /**
   * 24-element array of per-hour incident_recovered counts. Same indexing
   * as new_incident_trend_24h.
   */
  recovery_trend_24h?: number[]
}

export type DashboardGroupSummary = {
  group: string
  monitoring_instance_count: number
  target_count: number
  abnormal_monitoring_instance_count: number
  abnormal_target_count: number
  unobserved_target_count: number
  severe_monitoring_instance_count: number
  stale_target_count: number
  severe_target_count: number
  maintenance_monitoring_instance_count: number
  maintenance_target_count: number
}

export type DashboardNotificationStatus = {
  telegram_configured: boolean
  feishu_configured: boolean
}

export type DashboardAssetSummary = {
  renewal_due_30d_subscription_count: number
  renewal_due_30d_vps_count: number
  unreviewed_vps_count: number
  no_renewal_vps_count: number
  archived_vps_count: number
  auto_renew_check_vps_count: number
  pending_followup_count: number
  unlinked_vps_count: number
  abnormal_linked_vps_count: number
  cost_by_currency: DashboardAssetCostByCurrency[]
  base_currency?: string
  monthly_cost_base?: number
  yearly_cost_base?: number
  budget_risk_count?: number
}

export type DashboardAssetCostByCurrency = {
  currency: string
  monthly_total: number
  yearly_total: number
}

export type DashboardMonitoringInstanceSummary = {
  monitoring_instance_id: string
  display_name: string
  group: string
  region: string
  city: string
  provider: string
  lifecycle_status: string
  monitoring_status: string
  current_health_status: IncidentSeverity
  last_heartbeat_at?: string
  current_active_incident_count: number
  current_primary_issue_summary: string
}

export type DashboardTargetSummary = {
  target_id: string
  name: string
  target_type: string
  host: string
  base_port?: number
  run_status: string
  group: string
  current_health_status: IncidentSeverity
  observation_freshness: TargetObservationFreshness
  last_success_at?: string
  last_failure_at?: string
  current_active_incident_count: number
  current_primary_issue_summary: string
}

export type ActiveIncidentRecord = {
  incident_id: string
  incident_class: string
  object_type: ObservabilityObjectType
  object_id: string
  severity: IncidentSeverity
  started_at: string
  last_evaluated_at: string
  source_summary: string
}

export type EventListFilter = {
  object_type?: ObservabilityObjectType | ''
  object_id?: string
  severity?: IncidentSeverity | ''
  event_type?: StateChangeEventType | ''
  created_from?: string
  created_to?: string
  label?: string
  notification_only?: boolean
  recovery_only?: boolean
  maintenance_only?: boolean
  include_backfilled?: boolean
  limit?: number
}

export type IncidentListFilter = {
  object_type?: ObservabilityObjectType | ''
  object_id?: string
  severity?: IncidentSeverity | ''
  limit?: number
}

export type ConfigSource = 'default' | 'deployment' | 'database'

export type TelegramSettingsMode = 'inherit' | 'override' | 'disabled'

export type IncidentSweepMode = 'inherit' | 'override'

export type SettingsTelegramDeployment = {
  configured: boolean
  chat_id: string
  token_present: boolean
  token_masked_summary?: string
}

export type SettingsTelegramResponse = {
  mode: TelegramSettingsMode
  source: ConfigSource
  active: boolean
  chat_id: string
  token_present: boolean
  token_masked_summary?: string
  deployment: SettingsTelegramDeployment
}

export type FeishuSettingsResponse = {
  enabled: boolean
  webhook_url_present: boolean
  webhook_url_masked_summary?: string
}

export type FeishuSettingsInput = {
  enabled?: boolean
  webhook_url?: string
}

export type SettingsTelegramInput = {
  mode: TelegramSettingsMode
  bot_token?: string
  chat_id?: string
}

export type IncidentSweepSettings = {
  mode: IncidentSweepMode
  source: ConfigSource
  deployment_seconds: number
}

export type DeploymentSettingGroup =
  | 'process'
  | 'database'
  | 'notifications'
  | 'monitoring'
  | 'authentication'
  | 'records'
  | 'storage'

export type DeploymentSettingSource = 'environment' | 'file' | 'default' | 'unset'

export type DeploymentSettingApplication =
  | 'startup'
  | 'bootstrap_only'
  | 'fallback'
  | 'inactive'
  | 'reservation_only'

export type DeploymentSettingItem = {
  key: string
  group: DeploymentSettingGroup
  source: DeploymentSettingSource
  value: string | null
  configured: boolean
  sensitive: boolean
  application: DeploymentSettingApplication
}

export type DeploymentSettingsSnapshot = {
  items: DeploymentSettingItem[]
}

export type ProbeFrequencyDefaults = {
  tcp: string
  http: string
  tls: string
}

export type IncidentTriggers = {
  resource: {
    swap_enabled: boolean
    swap_warning_pct: number
    steal_warning_pct: number
    steal_alert_pct: number
    iowait_notice_floor_pct: number
    mem_critical_available_mib: number
  }
  host_trend: {
    ratio: number
    load5_floor: number
    load5_delta: number
    iowait_floor_pct: number
    iowait_delta_pct: number
    steal_floor_pct: number
    steal_delta_pct: number
    alert_metric_count: number
  }
  probe_failure: {
    warning_count: number
    alert_count: number
    critical_count: number
    tcp_critical_count: number
    tcp_critical_executor_count: number
    http_critical_item_count: number
  }
  tls_expiry: {
    warning_days: number
    alert_days: number
    critical_days: number
  }
  latency_trend: {
    ratio: number
    delta_ms: number
    floor_ms: number
    alert_item_count: number
    alert_executor_count: number
  }
}

// 省略的分组或字段由服务端保留当前值；不发送 null。
export type IncidentTriggersPatch = {
  [Group in keyof IncidentTriggers]?: Partial<IncidentTriggers[Group]>
}

export type IncidentDefaults = {
  // GET 始终返回完整有效值；旧 Center 的响应没有这一项。
  triggers?: IncidentTriggers
  heartbeat_interval_seconds: number
  stale_threshold_intervals: number
  sweep_interval_seconds: number
  notify_on_started: boolean
  notify_on_escalated: boolean
  notify_on_recovered: boolean
  cpu_warning_pct: number
  cpu_alert_pct: number
  cpu_critical_pct: number
  mem_warning_pct: number
  mem_alert_pct: number
  mem_critical_pct: number
  disk_warning_pct: number
  disk_alert_pct: number
  disk_critical_pct: number
  inode_warning_pct: number
  inode_alert_pct: number
  inode_critical_pct: number
  iowait_warning_pct: number
  iowait_critical_pct: number
  load5_warning: number
  load5_critical: number
}

export type ProbeFrequencyOverride = {
  tcp?: string
  http?: string
  tls?: string
}

export type IncidentDefaultsOverride = {
  heartbeat_interval_seconds?: number
  stale_threshold_intervals?: number
  sweep_interval_seconds?: number
  notify_on_started?: boolean
  notify_on_escalated?: boolean
  notify_on_recovered?: boolean
  cpu_warning_pct?: number
  cpu_alert_pct?: number
  cpu_critical_pct?: number
  mem_warning_pct?: number
  mem_alert_pct?: number
  mem_critical_pct?: number
  disk_warning_pct?: number
  disk_alert_pct?: number
  disk_critical_pct?: number
  inode_warning_pct?: number
  inode_alert_pct?: number
  inode_critical_pct?: number
  iowait_warning_pct?: number
  iowait_critical_pct?: number
  load5_warning?: number
  load5_critical?: number
}

export type SettingsOverrideFields = {
  host_sample_frequency_tier?: string
  probe_frequency_defaults?: ProbeFrequencyOverride
  incident_defaults?: IncidentDefaultsOverride
}

export type MonitoringInstanceLabelOverrideRule = {
  label: string
  overrides: SettingsOverrideFields
}

export type TargetTypeOverrideRule = {
  target_type: string
  overrides: SettingsOverrideFields
}

export type TargetLabelOverrideRule = {
  label: string
  overrides: SettingsOverrideFields
}

export type OverrideRules = {
  monitoring_instance_labels: MonitoringInstanceLabelOverrideRule[]
  target_types: TargetTypeOverrideRule[]
  target_labels: TargetLabelOverrideRule[]
}

export type RetentionPolicy = {
  raw_layer_days: number
  aggregate_layer_days: number
  live_heartbeat_days?: number
}

export type SubscriptionCostSettings = {
  base_currency: string
  exchange_rate_provider: 'frankfurter' | 'fixer' | string
  fixer_configured: boolean
  fixer_masked_summary?: string
  default_reminder_offsets_days: number[]
  max_reminder_lead_days: number
  exchange_rate_stale_after_hours: number
}

export type SubscriptionCostSettingsUpdateInput = {
  base_currency?: string
  exchange_rate_provider?: 'frankfurter' | 'fixer' | string
  fixer_api_key?: string
  default_reminder_offsets_days?: number[]
  max_reminder_lead_days?: number
  exchange_rate_stale_after_hours?: number
}

export type SettingsRecord = {
  telegram: SettingsTelegramResponse
  feishu: FeishuSettingsResponse
  host_sample_frequency_tier: string
  probe_frequency_defaults: ProbeFrequencyDefaults
  incident_defaults: IncidentDefaults
  incident_sweep: IncidentSweepSettings
  override_rules: OverrideRules
  retention_policy: RetentionPolicy
  ip_quality_settings: IPQualitySettings
  subscription_cost_settings: SubscriptionCostSettings
  settings_source: 'default' | 'database'
}

export type IPQualitySourceCredential = {
  configured: boolean
  masked_summary: string
}

export type IPQualitySettings = {
  enabled: boolean
  frequency_seconds: number
  stale_after_seconds: number
  timeout_seconds: number
  services: string[]
  mail_enabled: boolean
  sources: {
    ipapi_is: IPQualitySourceCredential
    abuseipdb: IPQualitySourceCredential
    // GeoLite 官方查询：账号 ID 与 License Key 成对配置，只返回配置状态与掩码。
    maxmind: IPQualitySourceCredential
  }
}

// 凭据字段：省略=保留；空字符串=清除；非空=替换。不发送 null，也从不回传掩码。
// GeoLite 账号 ID 与 License Key 成对：首次配置两者齐全；清除时两者同时为空字符串。
export type IPQualitySettingsUpdateInput = {
  enabled: boolean
  frequency_seconds: number
  stale_after_seconds: number
  timeout_seconds: number
  services: string[]
  mail_enabled: boolean
  sources?: {
    ipapi_is_key?: string
    abuseipdb_key?: string
    maxmind_account_id?: string
    maxmind_license_key?: string
  }
}

export type MonitoringInstanceSparklinesResponse = {
  history_bucket_alignment?: 'may_be_approximate'
  monitoring_instances: Record<string, Record<string, (number | null)[]>>
}

export type MonitoringInstanceRuntimeSummary = {
  observed_at: string
  received_at: string
  uptime_seconds: number
  net_in_bytes_per_sec: number | null
  net_out_bytes_per_sec: number | null
}

export type MonitoringInstanceRuntimeSummariesResponse = {
  read_at: string
  monitoring_instances: Record<string, MonitoringInstanceRuntimeSummary | null>
}

export type TargetSparklinesResponse = {
  targets: Record<string, { latency: (number | null)[] }>
  bucket_presence?: Record<string, { latency: boolean[] }>
}

export type ProviderRecord = {
  provider_id: string
  name: string
  website: string
  panel_url: string
  account_hint: string
  country: string
  note: string
  rating: number | null
  labels: string[]
  created_at: string
  updated_at: string
}

export type CreateProviderInput = {
  name: string
  website: string
  panel_url: string
  account_hint: string
  country: string
  note: string
  rating?: number | null
  labels: string[]
}

export type UpdateProviderInput = Partial<CreateProviderInput>

export type VPSLifecycleStatus = 'active' | 'archived'
export type VPSUsageStatus = string
export type VPSValidityMode = 'fixed' | 'unlimited' | 'unknown'
export type VPSAutoRenewCheck = 'unchecked' | 'enabled' | 'disabled' | 'never_enabled' | 'unsupported'

export const VPS_AUTO_RENEW_CHECK_LABELS: Record<VPSAutoRenewCheck, string> = {
  unchecked: '尚未核对',
  enabled: '仍然开启',
  disabled: '已关闭',
  never_enabled: '从未开启',
  unsupported: '服务商不支持',
}
export type VPSRenewalDecision = 'unreviewed' | 'keep' | 'cancel'

export type RenewalSubscriptionLinkageStatus =
  | 'none'
  | 'subscription_updated'
  | 'subscription_already_cancelled'
  | 'no_active_subscription'
  | 'multiple_active_subscriptions'

export type SubscriptionStatus = 'active' | 'paused' | 'cancelled' | 'expired' | 'unknown'

export type BillingPeriodUnit = 'day' | 'week' | 'month' | 'year'

export type RenewalMode = 'auto' | 'manual' | 'auto_cancelled'

export type ISODate = string

export type AssetServiceType = 'web' | 'api' | 'database' | 'worker' | 'proxy' | 'other'

export type AssetServiceStatus = 'active' | 'paused' | 'retired' | 'unknown'

export type AssetDomainStatus = 'active' | 'paused' | 'retired' | 'unknown'

export type DependencyCorrectionStatus = Exclude<AssetServiceStatus, 'unknown'>

export type VPSExperienceCategory =
  | 'note'
  | 'stability'
  | 'network'
  | 'support'
  | 'billing'
  | 'migration'
  | 'cancellation'

export type VPSExperienceSeverity = 'info' | 'warning' | 'critical'

export const VPS_LIFECYCLE_STATUS_LABELS: Record<VPSLifecycleStatus, string> = {
  active: '管理中', archived: '已归档',
}
export const VPS_USAGE_STATUS_LABELS: Record<string, string> = {}
export const VPS_RENEWAL_DECISION_LABELS: Record<VPSRenewalDecision, string> = {
  unreviewed: '待决定', keep: '继续续费', cancel: '决定不续费',
}

export const SUBSCRIPTION_STATUS_LABELS: Record<SubscriptionStatus, string> = {
  active: '生效中',
  paused: '已暂停',
  cancelled: '已取消',
  expired: '已过期',
  unknown: '未确认',
}

export const VPS_EXPERIENCE_CATEGORY_LABELS: Record<VPSExperienceCategory, string> = {
  note: '备注',
  stability: '稳定性',
  network: '网络',
  support: '服务支持',
  billing: '账单',
  migration: '迁移',
  cancellation: '取消',
}

export const VPS_EXPERIENCE_SEVERITY_LABELS: Record<VPSExperienceSeverity, string> = {
  info: '信息',
  warning: '关注',
  critical: '严重',
}

export const ASSET_SERVICE_TYPE_LABELS: Record<AssetServiceType, string> = {
  web: 'Web',
  api: 'API',
  database: '数据库',
  worker: 'Worker',
  proxy: '代理',
  other: '其他',
}

export const ASSET_SERVICE_STATUS_LABELS: Record<AssetServiceStatus, string> = {
  active: '运行中',
  paused: '已暂停',
  retired: '已退役',
  unknown: '未确认',
}

export const ASSET_DOMAIN_STATUS_LABELS: Record<AssetDomainStatus, string> = {
  active: '使用中',
  paused: '已暂停',
  retired: '已退役',
  unknown: '未确认',
}

export type ArchivedStateSnapshotSource = 'archive' | 'migration_observation'

export type ArchivedStateSnapshot = {
  lifecycle_status: VPSLifecycleStatus | string
  usage_status?: VPSUsageStatus | string
  usage_tags?: string[]
  acquisition_source?: string
  renewal_decision: VPSRenewalDecision | string
  captured_at: string
  source: ArchivedStateSnapshotSource
}

export type VPSAssetRecord = {
  vps_id: string
  display_name: string
  provider_id?: string | null
  provider_name: string
  product_name: string
  order_ref: string
  country: string
  region: string
  city: string
  datacenter: string
  ipv4: string
  ipv6: string
  ssh_host: string
  ssh_port: number
  ssh_user: string
  os_name: string
  virtualization: string
  lifecycle_status: VPSLifecycleStatus
  usage_status?: VPSUsageStatus
  usage_tags?: string[]
  acquisition_source?: string
  validity_mode?: VPSValidityMode
  expires_at?: string | null
  auto_renew_check?: VPSAutoRenewCheck
  auto_renew_checked_at?: string | null
  renewal_reason?: string
  renewal_review_at?: string | null
  renewal_decision: VPSRenewalDecision
  importance: string
  labels: string[]
  note: string
  active_monitoring_instance_link_count: number
  /** 当前（未退役）监控实例的状态事实；没有当前实例时缺省。状态文案与监控页同一函数推导。 */
  current_monitoring?: VPSCurrentMonitoringSummary
  running_monitoring_instance_count?: number
  running_target_count?: number
  ip_quality_summary?: IPQualitySummary | null
  created_at: string
  updated_at: string
  archived_at?: string | null
  archived_state_snapshot?: ArchivedStateSnapshot | null
}

export type IPQualityScore = {
  id: string
  label: string
  raw_value: string
  unit: string
  scope: 'ip' | 'company_network' | 'asn'
  direction: 'higher_risk' | 'higher_trust' | 'unspecified'
  source_label: string
  value: number | null
  min: number | null
  max: number | null
}

export type IPQualityProviderDetails = {
  queried_ip: string
  observed_at: string
  method: 'agent_public' | 'center_api'
  api_tier: 'anonymous' | 'authenticated'
  country_code: string
  region: string
  city: string
  postal_code: string
  timezone: string
  latitude: number | null
  longitude: number | null
  registered_country_code: string
  asn: string
  as_name: string
  as_domain: string
  as_country_code: string
  route: string
  company_name: string
  company_domain: string
  is_mobile: boolean | null
  is_anycast: boolean | null
  is_bogon: boolean | null
  scores: IPQualityScore[]
  field_states: Record<string, 'known' | 'unsupported' | 'unknown' | 'error'>
}

export type IPQualityServiceCheck = {
  id: string
  label: string
  status: 'available' | 'restricted' | 'unknown'
  region: string
  error_code: string
  rule: string
  http_status: number | null
}

export type IPQualityMailResult = {
  provider: string
  domain: string
  status: 'reachable' | 'refused' | 'timeout' | 'no_mx' | 'no_address' | 'unknown' | 'skipped'
  mx_host: string
  target_ip: string
  error_code: string
  mx_preference: number | null
  greeting_code: number | null
  latency_ms: number | null
  observed_at: string
}

export type IPQualityBlacklistResult = {
  source: string
  category: 'spam' | 'abuse' | 'network'
  status: 'listed' | 'not_listed' | 'unknown' | 'unsupported'
  query_method: 'dnsbl' | 'dataset'
  error_code: string
  reference_url: string
  matched_range: string
  codes: string[]
  observed_at: string
  dataset_at: string | null
}

export type IPQualityRegistration = {
  status: string
  rir: string
  network_handle: string
  start_address: string
  end_address: string
  network_name: string
  network_country_code: string
  registrant_country_code: string
  registrant_name: string
  source_url: string
  registered_at: string | null
  updated_at: string | null
}

export type IPQualityASN = {
  status: string
  number: string
  name: string
  domain: string
  type: string
  country_code: string
  rir: string
  source_url: string
  route: string
  registered_at: string | null
  updated_at: string | null
  observed_at: string | null
  ipv4_prefixes: string | null
  ipv4_addresses: string | null
  ipv6_prefixes: string | null
  ipv6_48s: string | null
  origins: string[]
}

export type IPQualityIPTypeStatus = 'native' | 'broadcast' | 'unknown' | 'conflict'

// 原生/广播：IPQuality 地理比较口径（注册国 vs 使用国），不是物理 anycast、住宅/机房或风险判定。
// basis=abuse_contact_country 表示 IPinfo 滥用联系国家后备，不是官方注册国。
export type IPQualityIPType = {
  status: IPQualityIPTypeStatus | string
  basis?: 'registered_country' | 'abuse_contact_country' | string
  provider?: string
  method?: string
  country_code?: string
  comparison_country_code?: string
  upstream_commit?: string
  fork_revision?: number
}

export type IPQualityProductSummary = {
  risk_flags: string[]
  high_risk_sources: string[]
  restricted_services: string[]
  blacklist_listed_count: number
  blacklist_checked_count: number
  service_available_count: number
  service_partial_count: number
  service_restricted_count: number
  service_unknown_count: number
  // 旧地理一致性证据：只用于历史报告，不再充当 IP 类型。
  geo_status: 'consistent' | 'discrepant' | 'unknown' | 'conflict'
  // 新报告的 IP 类型；旧报告缺失时不重分类。
  ip_type?: IPQualityIPType | null
}

export type IPQualityProductState = 'pending' | 'running' | 'complete' | 'partial' | 'failed' | 'skipped'

export type IPQualityProductView = {
  revision: number
  report_id: string
  ip_address: string
  ip_version: number
  state: IPQualityProductState
  agent_observed_at: string
  completed_at: string | null
  ptr_names: string[]
  providers: IPQualityProviderResult[]
  mail: IPQualityMailResult[]
  blacklists: IPQualityBlacklistResult[]
  registration: IPQualityRegistration
  asn: IPQualityASN
  summary: IPQualityProductSummary
}

export type IPQualityProviderResult = {
  provider: string
  status?: string
  source_type?: string
  latency_ms?: number | null
  usage_type?: string
  company_type?: string
  risk_level?: string
  risk_score?: string
  region_code?: string
  region_name?: string
  is_proxy?: boolean | null
  is_tor?: boolean | null
  is_vpn?: boolean | null
  is_server?: boolean | null
  is_abuser?: boolean | null
  is_robot?: boolean | null
  error_code?: string
  error_summary?: string
  extra_json?: unknown
  details?: IPQualityProviderDetails | null
}

export type IPQualityServiceUnlock = {
  service: string
  source?: string
  status: string
  probe_status?: string
  latency_ms?: number | null
  region?: string
  unlock_type?: string
  error_code?: string
  error_summary?: string
  extra_json?: unknown
  checks?: IPQualityServiceCheck[]
}

export type IPQualityCoverage = {
  expected_provider_count: number
  successful_provider_count: number
  failed_provider_count: number
  skipped_provider_count: number
  not_configured_provider_count: number
  expected_service_count: number
  successful_service_count: number
  failed_service_count: number
  skipped_service_count: number
  not_configured_service_count: number
}

export type IPQualitySummary = {
  report_id?: string
  vps_id?: string
  observed_at: string
  ip_address: string
  ip_version: number
  status: string
  risk_level?: string
  use_region_code?: string
  use_region_name?: string
  asn?: string
  organization?: string
  stale: boolean
  ambiguous: boolean
  assignment_mode?: string
  error_code?: string
  error_summary?: string
  provider_count: number
  unlockable_count: number
  coverage?: IPQualityCoverage | null
  product_revision?: number
  intelligence_state?: IPQualityProductState
  product_summary?: IPQualityProductSummary | null
}

export type IPQualityReport = {
  report_id: string
  monitoring_instance_id: string
  observed_at: string
  received_at: string
  agent_version: string
  fingerprint: string
  sync_batch_id: string
  ip_address: string
  ip_version: number
  status: string
  asn?: string
  organization?: string
  latitude?: number | null
  longitude?: number | null
  use_region_code?: string
  use_region_name?: string
  registered_region_code?: string
  registered_region_name?: string
  risk_level?: string
  error_code?: string
  error_summary?: string
  is_backfilled: boolean
  created_at: string
  raw_json?: unknown
  coverage?: IPQualityCoverage | null
  diagnostics_json?: unknown
}

export type IPQualityIPVersion = 4 | 6

// available：本轮有该族本地地址或强制出口发现成功；unavailable：成功枚举接口但无该族地址；unknown：无法判断或无本轮元数据。
export type IPQualityFamilyAvailability = 'available' | 'unavailable' | 'unknown'

// single_family：revision5 只采所选单族；dual_stack：一轮 IPv4 + IPv6；legacy_single_family：旧 agent 单族报告。
export type IPQualityCollectionScope = 'single_family' | 'dual_stack' | 'legacy_single_family'

// 该族最新一次尝试的终态；不携带占位 IP，也不携带原始错误文本。
export type IPQualityFamilyAttempt = {
  observed_at: string
  stale: boolean
  report_status: string
  error_code?: string
  collection_scope: IPQualityCollectionScope | string
  collection_id?: string
}

export type IPQualityFamilyStatus = {
  ip_version: IPQualityIPVersion
  availability: IPQualityFamilyAvailability | string
  latest_attempt: IPQualityFamilyAttempt | null
  latest_report_summary: IPQualitySummary | null
}

export type VPSIPQualityReport = {
  // 所选族；summary/latest_report/provider_results/service_unlocks/history 全部只属于它。
  selected_ip_version: IPQualityIPVersion
  // 服务端统一默认族算法给出的默认族。
  default_ip_version: IPQualityIPVersion
  // 固定 [IPv4, IPv6] 两项，仅用于族导航与尝试状态。
  families: IPQualityFamilyStatus[]
  summary?: IPQualitySummary | null
  latest_report?: IPQualityReport | null
  provider_results: IPQualityProviderResult[]
  service_unlocks: IPQualityServiceUnlock[]
  history: IPQualitySummary[]
  product?: IPQualityProductView | null
}

export type IPQualityCollectRequestStatus = 'pending' | 'dispatched' | 'completed' | 'expired' | 'failed'

// 立即采集的族集合：只允许 [4]、[6]、[4,6]。
export type IPQualityCollectIPVersions = readonly [4] | readonly [6] | readonly [4, 6]

export type IPQualityCollectUnavailableReason =
  | 'disabled'
  | 'no_monitoring_instance'
  | 'agent_not_bound'
  | 'monitoring_paused'

export type IPQualityCollectFamilyResult = {
  ip_version: IPQualityIPVersion
  availability: IPQualityFamilyAvailability | string
  report_status: string
  error_code?: string
}

export type IPQualityCollectRequest = {
  request_id: string
  monitoring_instance_id: string
  status: IPQualityCollectRequestStatus
  // 本请求的族集合（[4]/[6]/[4,6]）；旧 Center 省略时视为双栈。
  requested_ip_versions?: number[]
  requested_at: string
  expires_at: string
  dispatched_at?: string
  completed_at?: string
  report_status?: string
  error_summary?: string
  // failed 的安全原因码，例如 unsupported_agent。
  error_code?: string
  // 没有回传结果时省略；legacy_single_family 表示只收到旧 agent 的单族报告。
  collection_scope?: IPQualityCollectionScope | string
  collection_id?: string
  family_results?: IPQualityCollectFamilyResult[]
}

export type IPQualityCollectStatus = {
  enabled: boolean
  available: boolean
  unavailable_reason?: IPQualityCollectUnavailableReason | string
  monitoring_instance_id?: string
  agent_last_sync_at?: string
  request?: IPQualityCollectRequest | null
}

export type RenewalSubscriptionLinkage = {
  status: RenewalSubscriptionLinkageStatus
  candidate_count: number
  subscription_id?: string
  updated: boolean
  message: string
}

export type VPSAssetUpdateResult = VPSAssetRecord & {
  renewal_subscription_linkage?: RenewalSubscriptionLinkage | null
}

export type AssetDecisionGroupType =
  | 'renewal_attention'
  | 'cancellation_attention'
  | 'region_portfolio'
  | 'provider_portfolio'
  | 'cost_pressure'
  | 'evidence_gap'

export type AssetDecisionView =
  | 'needs_decision'
  | 'renewal'
  | 'region'
  | 'provider'
  | 'cost'
  | 'evidence'

export type AssetDecisionSuggestedRole =
  | 'primary_candidate'
  | 'standby_candidate'
  | 'observe_candidate'
  | 'retire_candidate'
  | 'evidence_needed'

export type AssetDecisionSuggestedAction =
  | 'review'
  | 'keep'
  | 'observe'
  | 'migrate'
  | 'cancel'
  | 'open_archive_preview'
  | 'complete_evidence'

export type AssetDecisionEvidenceKind =
  | 'renewal_due'
  | 'idle_paid'
  | 'missing_subscription'
  | 'missing_monitoring'
  | 'carries_service'
  | 'cancellation_linkage'
  | 'budget_risk'
  | 'abnormal_monitoring'
  | 'missing_provider'
  | 'missing_location'
  | 'missing_access'
  | 'exchange_rate_stale'
  | 'no_service_context'
  | 'subscription_unavailable'
  | 'current_fact_missing'
  | 'ip_quality_missing'
  | 'ip_quality_stale'
  | 'ip_quality_risk'
  | 'ip_egress_mismatch'
  | 'media_unlock_blocked'

export type AssetDecisionSourceAvailability = {
  subscriptions: boolean
  services: boolean
  domains: boolean
  monitoring: boolean
  targets: boolean
}

export type AssetDecisionCostByCurrency = {
  currency: string
  monthly_total: number
  yearly_total: number
}

export type AssetDecisionEvidenceChip = {
  kind: AssetDecisionEvidenceKind
  label: string
  tone: 'normal' | 'notice' | 'alert' | 'critical' | string
  details?: string
}

export type AssetDecisionEvidenceQualityTier =
  | 'strong'
  | 'usable'
  | 'weak'
  | 'blocked'

export type AssetDecisionEvidenceDecisionBias =
  | 'keep'
  | 'observe'
  | 'complete_evidence'
  | 'retire'
  | 'migrate'
  | 'review'

export type AssetDecisionEvidenceAssessment = {
  confidence_score: number
  pressure_score: number
  readiness_score: number
  quality_tier: AssetDecisionEvidenceQualityTier
  decision_bias: AssetDecisionEvidenceDecisionBias
  support_signal_count: number
  risk_signal_count: number
  gap_signal_count: number
  summary: string
}

export type AssetDecisionRecommendationReason = {
  kind: string
  label: string
  tone: 'normal' | 'notice' | 'alert' | 'critical' | string
  details?: string
}

export type AssetDecisionRecommendation = {
  summary: string
  next_step: string
  reasons: AssetDecisionRecommendationReason[]
  blockers: AssetDecisionRecommendationReason[]
  priority_vps_ids: string[]
  confidence_label: string
}

export type AssetDecisionComparisonPrimaryAxis =
  | 'renewal'
  | 'cost'
  | 'service_context'
  | 'monitoring'
  | 'evidence'
  | 'lifecycle'
  | 'review'

export type AssetDecisionComparisonLane =
  | 'primary'
  | 'standby'
  | 'observe'
  | 'retire'
  | 'evidence'
  | 'review'

export type AssetDecisionComparisonSignal = {
  kind: string
  label: string
  tone: 'normal' | 'notice' | 'alert' | 'critical' | 'neutral' | string
  details?: string
}

export type AssetDecisionComparisonLaneCount = {
  lane: AssetDecisionComparisonLane
  count: number
}

export type AssetDecisionComparisonInsight = {
  summary: string
  primary_axis: AssetDecisionComparisonPrimaryAxis
  lane_counts: AssetDecisionComparisonLaneCount[]
  priority_vps_ids: string[]
  tradeoffs: AssetDecisionComparisonSignal[]
}

export type AssetDecisionMemberComparisonInsight = {
  rank: number
  lane: AssetDecisionComparisonLane
  summary: string
  strengths: AssetDecisionComparisonSignal[]
  risks: AssetDecisionComparisonSignal[]
  gaps: AssetDecisionComparisonSignal[]
  tradeoffs: AssetDecisionComparisonSignal[]
}

export type AssetDecisionGroupSummary = {
  group_id: string
  group_type: AssetDecisionGroupType
  view: AssetDecisionView
  title: string
  scope_key: string
  scope_label: string
  priority: number
  member_count: number
  lifecycle_counts: Partial<Record<VPSLifecycleStatus, number>>
  usage_counts?: Partial<Record<VPSUsageStatus, number>>
  usage_tag_counts?: Record<string, number>
  renewal_decision_counts: Partial<Record<VPSRenewalDecision, number>>
  renewal_window_count: number
  unreviewed_count: number
  migrate_count: number
  cancel_count: number
  cancellation_attention_count: number
  idle_count: number
  standby_count: number
  in_use_count: number
  service_count: number
  domain_count: number
  target_count: number
  running_target_count: number
  monitoring_link_count: number
  abnormal_monitoring_count: number
  active_incident_count: number
  primary_issue_summary: string
  monthly_cost_by_currency: AssetDecisionCostByCurrency[]
  monthly_cost_base?: number | null
  yearly_cost_base?: number | null
  base_currency?: string
  evidence_chips: AssetDecisionEvidenceChip[]
  evidence_assessment: AssetDecisionEvidenceAssessment
  decision_recommendation?: AssetDecisionRecommendation
  comparison_insight?: AssetDecisionComparisonInsight
}

export type AssetDecisionGroupMember = {
  vps: VPSAssetRecord
  primary_subscription?: SubscriptionRecord | null
  subscription_count: number
  active_subscription_count: number
  inactive_subscription_count: number
  service_count: number
  domain_count: number
  target_count: number
  running_target_count: number
  monitoring_link_count: number
  running_monitoring_count: number
  abnormal_monitoring_count: number
  active_incident_count: number
  primary_issue_summary: string
  cancellation_attention_reason?: string
  suggested_role: AssetDecisionSuggestedRole
  suggested_action: AssetDecisionSuggestedAction
  evidence_chips: AssetDecisionEvidenceChip[]
  evidence_assessment: AssetDecisionEvidenceAssessment
  decision_recommendation?: AssetDecisionRecommendation
  comparison_insight?: AssetDecisionMemberComparisonInsight
  renewal_within_window: boolean
  source_availability: AssetDecisionSourceAvailability
}

export type AssetDecisionGroupDetail = AssetDecisionGroupSummary & {
  members: AssetDecisionGroupMember[]
}

export type AssetDecisionManualGroupStatus = 'active' | 'archived'

export type AssetDecisionManualGroupScenario =
  | 'general'
  | 'primary_standby'
  | 'budget_reduction'
  | 'provider_review'
  | 'region_review'
  | 'migration_retirement'
  | 'evidence_cleanup'

export type AssetDecisionSourceType = 'auto_group' | 'manual_group'

export type AssetDecisionManualGroupSummary = {
  manual_group_id: string
  status: AssetDecisionManualGroupStatus
  scenario: AssetDecisionManualGroupScenario
  title: string
  goal: string
  note: string
  source_type: 'manual' | 'auto_group' | string
  source_group_id?: string
  source_group_type?: AssetDecisionGroupType
  source_view?: AssetDecisionView
  scope_key?: string
  scope_label?: string
  renew_within_days: number
  member_count: number
  lifecycle_counts: Partial<Record<VPSLifecycleStatus, number>>
  usage_counts?: Partial<Record<VPSUsageStatus, number>>
  usage_tag_counts?: Record<string, number>
  renewal_decision_counts: Partial<Record<VPSRenewalDecision, number>>
  renewal_window_count: number
  unreviewed_count: number
  migrate_count: number
  cancel_count: number
  cancellation_attention_count: number
  idle_count: number
  standby_count: number
  in_use_count: number
  service_count: number
  domain_count: number
  target_count: number
  running_target_count: number
  monitoring_link_count: number
  abnormal_monitoring_count: number
  active_incident_count: number
  primary_issue_summary: string
  monthly_cost_by_currency: AssetDecisionCostByCurrency[]
  monthly_cost_base?: number | null
  yearly_cost_base?: number | null
  base_currency?: string
  evidence_chips: AssetDecisionEvidenceChip[]
  evidence_assessment: AssetDecisionEvidenceAssessment
  decision_recommendation?: AssetDecisionRecommendation
  comparison_insight?: AssetDecisionComparisonInsight
  source_availability: AssetDecisionSourceAvailability
  created_at: string
  updated_at: string
  archived_at?: string | null
}

export type AssetDecisionManualGroupMember = AssetDecisionGroupMember & {
  manual_group_id: string
  vps_id: string
  intended_role: AssetDecisionSuggestedRole
  intended_action: AssetDecisionSuggestedAction
  reason: string
  note: string
  sort_order: number
  evidence_snapshot: AssetDecisionEvidenceSnapshot
  current_fact_found: boolean
  created_at: string
  updated_at: string
}

export type AssetDecisionManualGroupDetail = AssetDecisionManualGroupSummary & {
  members: AssetDecisionManualGroupMember[]
}

export type AssetDecisionOverview = {
  snapshot_generated_at: string
  renew_within_days: number
  group_count: number
  member_vps_count: number
  needs_decision_count: number
  renewal_group_count: number
  region_group_count: number
  provider_group_count: number
  cost_group_count: number
  evidence_group_count: number
  top_groups: AssetDecisionGroupSummary[]
  type_counts: Partial<Record<AssetDecisionGroupType, number>>
  view_counts: Partial<Record<AssetDecisionView, number>>
  source_availability: AssetDecisionSourceAvailability
}

export type AssetDecisionGroupListFilter = {
  view?: AssetDecisionView | '' | null
  renew_within_days?: number | null
  provider_id?: string | null
  vps_id?: string | null
  country?: string | null
  region?: string | null
  city?: string | null
  scenario?: AssetDecisionManualGroupScenario | '' | null
}

export type AssetDecisionScenarioTemplateStatus = 'active' | 'archived'

export type AssetDecisionScenarioTemplateMember = {
  template_id?: string
  member_id?: string
  vps_id?: string
  intended_role?: AssetDecisionSuggestedRole
  intended_action?: AssetDecisionSuggestedAction
  reason: string
  note: string
  sort_order: number
  created_at: string
  updated_at: string
}

export type AssetDecisionScenarioTemplateSummary = {
  template_id: string
  builtin: boolean
  status: AssetDecisionScenarioTemplateStatus
  scenario: AssetDecisionManualGroupScenario
  title: string
  goal: string
  note: string
  source_manual_group_id?: string
  member_count: number
  created_at: string
  updated_at: string
  archived_at?: string | null
}

export type AssetDecisionScenarioTemplateDetail = AssetDecisionScenarioTemplateSummary & {
  members: AssetDecisionScenarioTemplateMember[]
}

export type CreateAssetDecisionScenarioTemplateMemberInput = {
  vps_id?: string
  intended_role?: AssetDecisionSuggestedRole
  intended_action?: AssetDecisionSuggestedAction
  reason?: string
  note?: string
  sort_order?: number
}

export type CreateAssetDecisionScenarioTemplateInput = {
  status?: AssetDecisionScenarioTemplateStatus
  scenario?: AssetDecisionManualGroupScenario
  title?: string
  goal?: string
  note?: string
  source_manual_group_id?: string
  members?: CreateAssetDecisionScenarioTemplateMemberInput[]
}

export type PatchAssetDecisionScenarioTemplateInput = {
  status?: AssetDecisionScenarioTemplateStatus
  scenario?: AssetDecisionManualGroupScenario
  title?: string
  goal?: string
  note?: string
}

export type CreateManualGroupFromScenarioTemplateInput = {
  renew_within_days?: number
  status?: AssetDecisionManualGroupStatus
  scenario?: AssetDecisionManualGroupScenario
  title?: string
  goal?: string
  note?: string
  members?: CreateAssetDecisionManualGroupMemberInput[]
}

export type AssetDecisionRecordStatus =
  | 'draft'
  | 'decided'
  | 'in_progress'
  | 'completed'
  | 'abandoned'

export type AssetDecisionFollowupStatus =
  | 'todo'
  | 'in_progress'
  | 'blocked'
  | 'done'
  | 'skipped'

export type AssetDecisionEvidenceSnapshot = Record<string, unknown>

export type AssetDecisionExecutionReadbackStatus =
  | 'open'
  | 'aligned'
  | 'drift'
  | 'blocked'
  | 'needs_evidence'
  | 'inactive'

export type AssetDecisionExecutionReadbackIssue = {
  kind: string
  label: string
  tone: 'normal' | 'notice' | 'alert' | 'critical' | string
  details?: string
}

export type AssetDecisionExecutionCurrentFacts = {
  found: boolean
  lifecycle_status?: VPSLifecycleStatus
  usage_status?: VPSUsageStatus
  usage_tags?: string[]
  acquisition_source?: string
  validity_mode?: VPSValidityMode
  expires_at?: string | null
  auto_renew_check?: VPSAutoRenewCheck
  auto_renew_checked_at?: string | null
  renewal_reason?: string
  renewal_review_at?: string | null
  renewal_decision?: VPSRenewalDecision
  active_subscription_count: number
  service_count: number
  domain_count: number
  effective_service_count: number
  effective_domain_count: number
  unknown_service_count: number
  unknown_domain_count: number
  target_count: number
  running_target_count: number
  monitoring_link_count: number
  running_monitoring_count: number
  abnormal_monitoring_count: number
  active_incident_count: number
  ip_quality_summary?: IPQualitySummary | null
  ip_quality_provider_risk_signal_count?: number
  ip_quality_blocked_services?: string[]
  source_availability: AssetDecisionSourceAvailability
}

export type AssetDecisionMemberExecutionReadback = {
  status: AssetDecisionExecutionReadbackStatus
  summary: string
  issues: AssetDecisionExecutionReadbackIssue[]
  current_facts: AssetDecisionExecutionCurrentFacts
}

export type AssetDecisionRecordExecutionReadback = {
  status: AssetDecisionExecutionReadbackStatus
  summary: string
  open_count: number
  aligned_count: number
  drift_count: number
  blocked_count: number
  needs_evidence_count: number
}

export type AssetDecisionExecutionPlanLane =
  | 'cancel_retire'
  | 'migration'
  | 'keep_observe'
  | 'evidence'
  | 'review'

export type AssetDecisionExecutionPlanStepKind =
  | 'open_archive_preview'
  | 'open_vps_detail'
  | 'open_subscription_context'
  | 'review_record'

export type AssetDecisionExecutionPlanTone =
  | 'critical'
  | 'alert'
  | 'notice'
  | 'normal'
  | 'neutral'

export type AssetDecisionExecutionPlanLaneCount = {
  lane: AssetDecisionExecutionPlanLane
  count: number
}

export type AssetDecisionRecordExecutionPlan = {
  summary: string
  lane_counts: AssetDecisionExecutionPlanLaneCount[]
  actionable_count: number
  blocked_count: number
}

export type AssetDecisionMemberExecutionPlan = {
  lane: AssetDecisionExecutionPlanLane
  step_kind: AssetDecisionExecutionPlanStepKind
  tone: AssetDecisionExecutionPlanTone
  summary: string
  step_label: string
  issue_count: number
  blocked: boolean
  actionable: boolean
}

export type AssetDecisionRecordSummary = {
  record_id: string
  title: string
  goal: string
  status: AssetDecisionRecordStatus
  source_type: AssetDecisionSourceType | string
  source_group_id: string
  source_group_type: AssetDecisionGroupType
  source_view: AssetDecisionView
  scope_key: string
  scope_label: string
  renew_within_days: number
  member_count: number
  followup_todo_count: number
  followup_in_progress_count: number
  followup_blocked_count: number
  followup_done_count: number
  followup_skipped_count: number
  evidence_snapshot: AssetDecisionEvidenceSnapshot
  execution_readback: AssetDecisionRecordExecutionReadback
  execution_plan: AssetDecisionRecordExecutionPlan
  created_at: string
  updated_at: string
  decided_at?: string | null
  completed_at?: string | null
}

export type AssetDecisionRecordMember = {
  record_id: string
  vps_id: string
  display_name: string
  suggested_role: AssetDecisionSuggestedRole
  decided_role: AssetDecisionSuggestedRole
  suggested_action: AssetDecisionSuggestedAction
  decided_action: AssetDecisionSuggestedAction
  reason: string
  followup_status: AssetDecisionFollowupStatus
  followup_note: string
  followup_updated_at?: string | null
  evidence_snapshot: AssetDecisionEvidenceSnapshot
  execution_readback: AssetDecisionMemberExecutionReadback
  execution_plan: AssetDecisionMemberExecutionPlan
  created_at: string
  updated_at: string
}

export type AssetDecisionRecordDetail = AssetDecisionRecordSummary & {
  members: AssetDecisionRecordMember[]
}

export type CreateAssetDecisionRecordMemberInput = {
  vps_id: string
  decided_role?: AssetDecisionSuggestedRole
  decided_action?: AssetDecisionSuggestedAction
  reason?: string
}

export type CreateAssetDecisionRecordInput = {
  source_type?: AssetDecisionSourceType
  source_group_id: string
  renew_within_days: number
  title?: string
  goal?: string
  status?: AssetDecisionRecordStatus
  members?: CreateAssetDecisionRecordMemberInput[]
}

export type PatchAssetDecisionRecordInput = {
  title?: string
  goal?: string
  status?: AssetDecisionRecordStatus
  members?: Array<{
    vps_id: string
    followup_status?: AssetDecisionFollowupStatus
    followup_note?: string
  }>
}

export type CreateAssetDecisionManualGroupMemberInput = {
  vps_id: string
  intended_role?: AssetDecisionSuggestedRole
  intended_action?: AssetDecisionSuggestedAction
  reason?: string
  note?: string
  sort_order?: number
}

export type CreateAssetDecisionManualGroupInput = {
  source_type?: 'manual' | 'auto_group'
  source_group_id?: string
  renew_within_days?: number
  status?: AssetDecisionManualGroupStatus
  scenario?: AssetDecisionManualGroupScenario
  title?: string
  goal?: string
  note?: string
  members?: CreateAssetDecisionManualGroupMemberInput[]
}

export type PatchAssetDecisionManualGroupInput = {
  status?: AssetDecisionManualGroupStatus
  scenario?: AssetDecisionManualGroupScenario
  title?: string
  goal?: string
  note?: string
}

export type PatchAssetDecisionManualGroupMemberInput = {
  intended_role?: AssetDecisionSuggestedRole
  intended_action?: AssetDecisionSuggestedAction
  reason?: string
  note?: string
  sort_order?: number
}

export type LifecycleActionStepStatus = 'completed' | 'skipped' | 'failed'

export type LifecycleActionStep = {
  step_id: string
  action_id: string
  object_type: 'vps' | 'subscription' | 'monitoring_instance' | 'target' | string
  object_id: string
  step_type:
    | 'vps_lifecycle'
    | 'subscription_status'
    | 'subscription_renew_at'
    | 'monitoring_instance_lifecycle'
    | 'monitoring_instance_monitoring'
    | 'target_run_status'
    | string
  status: LifecycleActionStepStatus
  before_state: Record<string, unknown>
  after_state: Record<string, unknown>
  message: string
  executed_at?: string | null
  created_at: string
}

export type LifecycleActionRecord = {
  action_id: string
  vps_id: string
  action_type: 'cancel_vps' | 'extend_validity' | 'archive_vps' | 'restore_vps' | 'start_migration' | 'correct_dependency_status' | string
  status: 'completed' | 'failed' | string
  reason: string
  effective_date?: string | null
  created_at: string
  confirmed_at?: string | null
  completed_at?: string | null
  summary?: Record<string, unknown>
}

export type LifecycleActionResult = {
  action: LifecycleActionRecord
  steps: LifecycleActionStep[]
}

export type SubscriptionImpact = {
  record: SubscriptionRecord
  role: 'active' | 'inactive' | 'attention' | string
  recommended_action: string
  message: string
}

export type TargetImpact = {
  target_id: string
  name: string
  run_status: TargetRunStatus | string
  service_ids: string[]
  domain_ids: string[]
  last_linked_at?: string | null
}

export type RecommendedLifecycleStep = {
  object_type: 'vps' | 'subscription' | 'monitoring_instance' | 'target' | string
  object_id: string
  step_type:
    | 'vps_lifecycle'
    | 'subscription_status'
    | 'subscription_renew_at'
    | 'monitoring_instance_lifecycle'
    | 'monitoring_instance_monitoring'
    | 'target_run_status'
    | string
  from_state: string
  to_state: string
  required: boolean
  message: string
}

export type CancellationPreview = {
  vps: VPSAssetRecord
  subscriptions: SubscriptionImpact[]
  monitoring_instance_links: VPSMonitoringInstanceSummary[]
  services: AssetServiceRecord[]
  domains: AssetDomainRecord[]
  target_links: TargetImpact[]
  recommended_steps: RecommendedLifecycleStep[]
  warnings: string[]
  blockers: string[]
  preview_digest: string
  dependency_impacts: DependencyImpact[]
  evaluated_on: string
}

export type ArchiveBlockerDetail = {
  code: string
  object_type: string
  object_id: string
  display_name: string
  current_state: string
  blocked_action: string
  resolution_action: string
}

export type ArchiveReview = {
  preview_digest?: string
  online_evidence?: {
    observed_at: string
    receiver_generation: string
    receiver_healthy: boolean
    healthy_since: string | null
    last_health_check_at: string | null
    earliest_archive_at: string | null
    never_connected: boolean
    manual_confirmation_required: boolean
    instances: Array<{ monitoring_instance_id: string; session_id?: string; ever_connected: boolean; session_started_at?: string; last_trusted_online_at: string | null }>
  }
  vps: VPSAssetRecord
  subscriptions: SubscriptionImpact[]
  monitoring_instance_links: VPSMonitoringInstanceSummary[]
  services: AssetServiceRecord[]
  domains: AssetDomainRecord[]
  target_links: TargetImpact[]
  warnings: string[]
  blockers: string[]
  blocker_details: ArchiveBlockerDetail[]
  eligible: boolean
}

export type ApplyArchiveInput = {
  preview_digest: string
  idempotency_key: string
  never_connected_confirmation: boolean
  confirmation_name: string
  reason: string
}

export type RestoreArchiveInput = {
  reason: string
}

export type StartMigrationInput = {
  reason: string
}

export type DependencyStatusCorrectionInput = {
  status: DependencyCorrectionStatus
  reason: string
}

export type TargetLifecycleReview = {
  dependency_impacts: DependencyImpact[]
  preview_digest: string
}

export type MonitoringInstanceLifecycleActionInput = {
  monitoring_instance_id: string
  lifecycle_status?: string
  monitoring_status?: string
}

export type TargetLifecycleActionInput = {
  target_id: string
  run_status: TargetRunStatus | string
}

export type ApplyCancellationInput = {
  reason: string
  effective_date?: string | null
  subscription_ids: string[]
  vps_lifecycle_status: 'to_cancel' | 'cancelled'
  monitoring_instance_actions: MonitoringInstanceLifecycleActionInput[]
  target_actions: TargetLifecycleActionInput[]
  preview_digest: string
  confirmed_shared_objects: SharedObjectReference[]
}

export type ExtendVPSValidityInput = {
  extend_to: string
  reason: string
  fee: number
  fee_currency: string
  source_type: string
}

export type LinkedVPSContext = {
  vps_id: string
  display_name: string
  lifecycle_status: VPSLifecycleStatus
  renewal_decision: VPSRenewalDecision
  subscription_state: SubscriptionStatus | 'missing' | string
  message: string
}

export type AssetContextForTarget = {
  target_id: string
  linked_vps_count: number
  cancellation_attention: boolean
  summaries: LinkedVPSContext[]
  service_ids: string[]
  domain_ids: string[]
}

export type CreateVPSAssetInput = {
  display_name: string
  provider_id?: string | null
  provider_name: string
  product_name: string
  order_ref: string
  country: string
  region: string
  city: string
  datacenter: string
  ipv4: string
  ipv6: string
  ssh_host: string
  ssh_port?: number
  ssh_user: string
  os_name: string
  virtualization: string
  lifecycle_status?: VPSLifecycleStatus
  usage_status?: VPSUsageStatus
  usage_tags?: string[]
  acquisition_source?: string
  validity_mode?: VPSValidityMode
  expires_at?: string | null
  auto_renew_check?: VPSAutoRenewCheck
  auto_renew_checked_at?: string | null
  renewal_reason?: string
  renewal_review_at?: string | null
  renewal_decision?: VPSRenewalDecision
  importance: string
  labels: string[]
  note: string
}

export type UpdateVPSAssetInput = Partial<{
  display_name: string
  provider_id: string | null
  provider_name: string
  product_name: string
  order_ref: string
  country: string
  region: string
  city: string
  datacenter: string
  ipv4: string
  ipv6: string
  ssh_host: string
  ssh_port: number
  ssh_user: string
  os_name: string
  virtualization: string
  lifecycle_status: VPSLifecycleStatus
  usage_status?: VPSUsageStatus
  usage_tags?: string[]
  acquisition_source?: string
  validity_mode?: VPSValidityMode
  expires_at?: string | null
  auto_renew_check?: VPSAutoRenewCheck
  auto_renew_checked_at?: string | null
  renewal_reason?: string
  renewal_review_at?: string | null
  renewal_decision: VPSRenewalDecision
  importance: string
  labels: string[]
  note: string
}>

export type VPSAssetListFilter = {
  provider_id?: string | null
  lifecycle_status?: VPSLifecycleStatus | '' | null
  usage_tag?: string | null
  renewal_decision?: VPSRenewalDecision | '' | null
  asset_scope?: AssetScope | null
}

export type VPSMonitoringInstanceSummary = {
  vps_id?: string
  vps_lifecycle_status?: VPSLifecycleStatus
  is_current?: boolean
  ever_connected?: boolean
  last_trusted_online_at?: string | null
  monitoring_instance_id: string
  display_name: string
  group: string
  region: string
  city: string
  provider: string
  lifecycle_status: string
  monitoring_status: string
  binding_status: string
  current_health_status: IncidentSeverity | string
  last_heartbeat_at?: string | null
  last_sync_at?: string | null
  current_active_incident_count: number
  current_primary_issue_summary: string
  linked_at: string
  note: string
  archived_at?: string | null
}

export type VPSMonitoringInstanceLinkRecord = {
  link_id: string
  vps_id: string
  monitoring_instance_id: string
  linked_at: string
  unlinked_at?: string | null
  note: string
}

export type CreateVPSMonitoringInstanceInput = {
  display_name?: string
  group?: string
  region?: string
  city?: string
  provider?: string
  labels?: string[]
  note?: string
  link_note?: string
  clear_fields?: Array<'region' | 'city' | 'provider'>
}

export type CreateVPSMonitoringInstanceResponse = MonitoringInstanceRecord & {
  link: VPSMonitoringInstanceLinkRecord
}

export type VPSAssetDetail = VPSAssetRecord & {
  monitoring_instance_links: VPSMonitoringInstanceSummary[]
}

export type VPSDecisionHistoryRecord = {
  decision_id: string
  vps_id: string
  from_decision?: VPSRenewalDecision | null
  to_decision: VPSRenewalDecision
  reason: string
  decided_at: string
  created_at: string
}

export type VPSPriceHistoryRecord = {
  price_history_id: string
  subscription_id: string
  vps_id: string
  from_price: number
  to_price: number
  from_currency: string
  to_currency: string
  from_billing_cycle: string
  to_billing_cycle: string
  from_billing_months: number
  to_billing_months: number
  from_billing_period_unit?: BillingPeriodUnit | string
  to_billing_period_unit?: BillingPeriodUnit | string
  from_billing_period_length?: number
  to_billing_period_length?: number
  from_monthly_price: number
  to_monthly_price: number
  from_renew_at?: string | null
  to_renew_at?: string | null
  from_auto_renew: boolean
  to_auto_renew: boolean
  from_auto_renew_cancelled: boolean
  to_auto_renew_cancelled: boolean
  from_renewal_mode?: RenewalMode | string
  to_renewal_mode?: RenewalMode | string
  from_status: SubscriptionStatus
  to_status: SubscriptionStatus
  changed_at: string
  created_at: string
}

export type VPSIPHistoryRecord = {
  ip_history_id: string
  vps_id: string
  from_ipv4: string
  to_ipv4: string
  from_ipv6: string
  to_ipv6: string
  changed_at: string
  created_at: string
}

export type VPSSpecSnapshotRecord = {
  snapshot_id: string
  vps_id: string
  product_name: string
  ssh_host: string
  ssh_port: number
  ssh_user: string
  os_name: string
  virtualization: string
  captured_at: string
  created_at: string
}

export type VPSExperienceLogRecord = {
  experience_log_id: string
  vps_id: string
  category: VPSExperienceCategory
  severity: VPSExperienceSeverity
  summary: string
  details: string
  occurred_at: string
  created_at: string
}

export type AssetServiceRecord = {
  service_id: string
  vps_id: string
  target_id?: string | null
  name: string
  service_type: AssetServiceType
  status: AssetServiceStatus
  url: string
  port?: number | null
  labels: string[]
  note: string
  created_at: string
  updated_at: string
}

export type CreateAssetServiceInput = {
  vps_id?: string
  target_id?: string | null
  name: string
  service_type?: AssetServiceType
  status?: AssetServiceStatus
  url?: string
  port?: number | null
  labels?: string[]
  note?: string
}

export type AssetServiceListFilter = {
  vps_id?: string | null
  target_id?: string | null
  service_type?: AssetServiceType | '' | null
  status?: AssetServiceStatus | '' | null
}

export type AssetDomainRecord = {
  domain_id: string
  vps_id: string
  service_id?: string | null
  target_id?: string | null
  domain_name: string
  purpose: string
  status: AssetDomainStatus
  registrar: string
  expires_at?: string | null
  auto_renew: boolean
  https_enabled: boolean
  labels: string[]
  note: string
  created_at: string
  updated_at: string
}

export type CreateAssetDomainInput = {
  vps_id?: string
  service_id?: string | null
  target_id?: string | null
  domain_name: string
  purpose?: string
  status?: AssetDomainStatus
  registrar?: string
  expires_at?: string | null
  auto_renew?: boolean
  https_enabled?: boolean
  labels?: string[]
  note?: string
}

export type AssetDomainListFilter = {
  vps_id?: string | null
  service_id?: string | null
  target_id?: string | null
  status?: AssetDomainStatus | '' | null
}

export type CreateVPSExperienceLogInput = {
  category: VPSExperienceCategory
  severity: VPSExperienceSeverity
  summary: string
  details?: string
  occurred_at?: string | null
}

export type VPSTimeline = {
  vps_id: string
  renewal_decisions: VPSDecisionHistoryRecord[]
  price_histories: VPSPriceHistoryRecord[]
  ip_histories: VPSIPHistoryRecord[]
  spec_snapshots: VPSSpecSnapshotRecord[]
  experience_logs: VPSExperienceLogRecord[]
}

export type VPSSummary = {
  vps_id: string
  display_name: string
  provider_id?: string | null
  provider_name: string
  country: string
  region: string
  city: string
  lifecycle_status: VPSLifecycleStatus | string
  usage_status?: VPSUsageStatus | string
  usage_tags?: string[]
  acquisition_source?: string
  renewal_decision: VPSRenewalDecision | string
  importance: string
  labels: string[]
  archived_at?: string | null
  linked_at: string
  note: string
}

export type SubscriptionRecord = {
  subscription_id: string
  vps_id: string
  price: number
  currency: string
  billing_cycle: string
  billing_months: number
  billing_period_unit?: BillingPeriodUnit | string
  billing_period_length?: number
  monthly_price: number
  started_at?: string | null
  renew_at?: string | null
  auto_renew: boolean
  auto_renew_cancelled: boolean
  renewal_mode?: RenewalMode | string
  status: SubscriptionStatus
  payment_method: string
  display_name?: string
  cost_category?: string
  labels?: string[]
  trial_ends_at?: string | null
  ends_at?: string | null
  note: string
  monthly_price_base?: number | null
  yearly_price_base?: number | null
  base_currency?: string
  exchange_rate?: number | null
  exchange_rate_date?: string | null
  exchange_rate_status?: ExchangeRateStatus
  budget_status?: SubscriptionBudgetStatus | string
  next_reminder_at?: string | null
  created_at: string
  updated_at: string
}

export type SubscriptionBudgetStatus = 'disabled' | 'ok' | 'warning' | 'over' | 'unknown'

export type CreateSubscriptionInput = {
  vps_id: string
  price: number
  currency: string
  billing_cycle: string
  billing_months: number
  billing_period_unit?: BillingPeriodUnit | string
  billing_period_length?: number
  started_at?: string | null
  renew_at?: string | null
  auto_renew: boolean
  auto_renew_cancelled: boolean
  renewal_mode?: RenewalMode | string
  status?: SubscriptionStatus
  payment_method: string
  display_name?: string
  cost_category?: string
  labels?: string[]
  trial_ends_at?: string | null
  ends_at?: string | null
  note: string
}

export type CreateVPSSubscriptionInput = {
  price: number
  currency: string
  billing_cycle: string
  billing_months: number
  billing_period_unit?: BillingPeriodUnit | string
  billing_period_length?: number
  started_at?: ISODate | null
  renew_at?: ISODate | null
  auto_renew: boolean
  auto_renew_cancelled: boolean
  renewal_mode?: RenewalMode | string
  payment_method: string
  note: string
  display_name?: string
}

export type UpdateSubscriptionInput = Partial<CreateSubscriptionInput>

export type SubscriptionListFilter = {
  vps_id?: string | null
  status?: SubscriptionStatus | '' | null
  renew_before?: string | null
  renew_after?: string | null
  renew_within_days?: number | null
  currency?: string | null
  provider_id?: string | null
  budget_status?: SubscriptionBudgetStatus | '' | null
  auto_renew?: boolean | null
  payment_method?: string | null
  label?: string | null
  renewal_decision?: string | null
  sort?: 'renew_at' | '' | null
  order?: 'asc' | 'desc' | '' | null
  asset_scope?: AssetScope | null
}

export type AssetScope = 'current' | 'archived' | 'historical' | 'all'

export type SubscriptionBreakdownItem = {
  key: string
  label: string
  monthly_cost: number
  yearly_cost: number
  subscription_count: number
}

export type SubscriptionRenewalQueueItem = {
  subscription_id: string
  vps_id: string
  vps_display_name: string
  display_name: string
  provider_name: string
  renew_at?: string | null
  monthly_price_base?: number | null
  yearly_price_base?: number | null
  base_currency: string
  currency: string
  renewal_decision: string
  lifecycle_status: string
  exchange_rate_status: ExchangeRateStatus
}

export type MissingSubscriptionAsset = {
  vps_id: string
  display_name: string
  provider_id?: string
  provider_name: string
  lifecycle_status: string
  renewal_decision: string
}

export type SubscriptionCostRow = {
	 auto_renew_check?: VPSAutoRenewCheck
  subscription_id: string
  vps_id: string
  vps_display_name: string
  provider_id: string
  provider_name: string
  display_name: string
  cost_category: string
  labels: string[]
  price: number
  currency: string
  monthly_price: number
  monthly_price_base?: number | null
  yearly_price_base?: number | null
  base_currency: string
  exchange_rate?: number | null
  exchange_rate_date?: string | null
  exchange_rate_status: ExchangeRateStatus
  renew_at?: string | null
  next_reminder_at?: string | null
  status: string
  payment_method: string
  country: string
  region: string
  lifecycle_status: string
  renewal_decision: string
  budget_status: SubscriptionBudgetStatus | string
}

export type SubscriptionBudgetRecord = {
  budget_id: string
  scope_type: 'global' | 'provider' | 'label' | 'category' | 'vps' | string
  scope_id: string
  name: string
  base_currency: string
  monthly_limit?: number | null
  yearly_limit?: number | null
  warning_pct: number
  enabled: boolean
  note: string
  current_monthly_spend: number | null
  current_yearly_spend: number | null
  status: SubscriptionBudgetStatus
  created_at: string
  updated_at: string
}

export type CreateSubscriptionBudgetInput = {
  scope_type: string
  scope_id: string
  name: string
  base_currency: string
  monthly_limit?: number | null
  yearly_limit?: number | null
  warning_pct: number
  enabled: boolean
  note: string
}

export type PatchSubscriptionBudgetInput = Partial<CreateSubscriptionBudgetInput> & {
  budget_id: string
}

export type SubscriptionMonthlyBudgetRecord = {
  budget_month: string
  base_currency: string
  monthly_limit: number
  warning_pct: number
  note: string
  created_at: string
  updated_at: string
}

export type UpsertSubscriptionMonthlyBudgetInput = {
  budget_month?: string
  base_currency: string
  monthly_limit: number
  warning_pct: number
  note: string
}

export type SubscriptionMonthlyBudgetBulkScope = 'all_history' | 'recent_year' | 'current_year'

export type BulkUpsertSubscriptionMonthlyBudgetInput = {
  scope: SubscriptionMonthlyBudgetBulkScope
  base_currency: string
  monthly_limit: number
  warning_pct: number
  note: string
}

export type BulkUpsertSubscriptionMonthlyBudgetResult = {
  scope: SubscriptionMonthlyBudgetBulkScope
  start_month: string
  end_month: string
  records: SubscriptionMonthlyBudgetRecord[]
}

export type SubscriptionOverview = {
	archived_potential_costs?: SubscriptionCostRow[]
	archived_missing_subscription_assets?: MissingSubscriptionAsset[]
	archived_unknown_amount_count?: number
	archived_potential_monthly_cost?: number | null
	current_unknown_amount_count?: number
  snapshot_generated_at: string
  base_currency: string
  total_monthly_cost: number
  total_yearly_cost: number
  active_subscription_count: number
  renewal_due_14d_count: number
  renewal_due_30d_count: number
  budget_risk_count: number
  current_missing_rate_count: number
  current_stale_rate_count: number
  decision_attention_count: number
  missing_subscription_vps_count: number
  upcoming_renewals: SubscriptionRenewalQueueItem[]
  /** 续费日早于 UTC 当天、且未决定不续费的订阅；最旧在前，最多 12 条，总数见 overdue_renewal_count。旧版 center 不返回。 */
  overdue_renewals?: SubscriptionRenewalQueueItem[]
  overdue_renewal_count?: number
  provider_breakdown: SubscriptionBreakdownItem[]
  currency_breakdown: SubscriptionBreakdownItem[]
  category_breakdown: SubscriptionBreakdownItem[]
  budget_risks: SubscriptionBudgetRecord[]
  vps_costs: SubscriptionCostRow[]
  missing_subscription_assets: MissingSubscriptionAsset[]
}

export type SubscriptionSeriesPoint = {
  bucket: string
  monthly_cost: number
  renewal_count: number
  budget_limit?: number | null
  budget_currency?: string
  budget_warning_pct?: number
  data_insufficient: boolean
  /** 该月有非基准币种订阅在月末之前没有汇率记录，按此后最早的汇率估算。旧版 center 不返回。 */
  rate_estimated?: boolean
}

export type SubscriptionStatistics = {
  window: 'month' | 'quarter' | 'year' | string
  base_currency: string
  total_monthly_cost: number
  total_yearly_cost: number
  provider_breakdown: SubscriptionBreakdownItem[]
  currency_breakdown: SubscriptionBreakdownItem[]
  category_breakdown: SubscriptionBreakdownItem[]
  payment_breakdown: SubscriptionBreakdownItem[]
  region_breakdown: SubscriptionBreakdownItem[]
  cost_month_buckets: SubscriptionSeriesPoint[]
  renewal_month_buckets: SubscriptionSeriesPoint[]
  budget_statuses: SubscriptionBudgetRecord[]
}

export type ExchangeRateStatus = 'identity' | 'fresh' | 'stale' | 'missing'

export type ExchangeRateRefreshStatus = 'idle' | 'queued' | 'running' | 'failed'

export type ExchangeRatePairStatus = {
  provider: string
  base_currency: string
  quote_currency: string
  rate_status: ExchangeRateStatus
  refresh_status: ExchangeRateRefreshStatus
  last_attempt_at?: string
  next_retry_at?: string
  attempt_count: number
  error_summary?: string
}

export type ExchangeRateStatusSnapshot = {
  items: ExchangeRatePairStatus[]
}

export type SettingsUpdateInput = {
  telegram?: SettingsTelegramInput
  feishu: FeishuSettingsInput
  host_sample_frequency_tier: string
  probe_frequency_defaults: ProbeFrequencyDefaults
  incident_defaults: Omit<IncidentDefaults, 'triggers'> & { triggers?: IncidentTriggersPatch }
  incident_sweep_mode?: IncidentSweepMode
  override_rules: OverrideRules
  retention_policy: RetentionPolicy
  ip_quality_settings: IPQualitySettingsUpdateInput
  subscription_cost_settings?: SubscriptionCostSettingsUpdateInput
}

// Records v1 transport contracts.
export type EvidenceKindName =
  | 'ip_quality.report'
  | 'monitoring.host'
  | 'monitoring.probe'
  | 'monitoring.event'
  | 'subscription.cost'
  | 'command.audit'
  | 'comparison.result'

export type EvidenceTimeWindow = {
  start: string
  end: string
}

export type EvidenceIdentitySnapshot = {
  type: string
  id: string
  display_name?: string
  provider?: string
  region?: string
  purpose?: string
  version?: string
  target_type?: string
}

export type EvidenceQuality = {
  status: 'complete' | 'partial' | 'degraded' | 'unknown'
  sample_count: number
  gap_count: number
  maintenance_count: number
  backfilled_count: number
  bucket_count: number
  data_point_count: number
  peak_count: number
  truncated: boolean
  partial: boolean
}

export type EvidenceUnits = {
  status: 'applicable' | 'not_applicable'
  values: Record<string, string>
  reason?: string
}

export type EvidenceQuota = {
  status: 'allowed' | 'warning' | 'exceeded' | 'unavailable'
  reason?: string
}

export type EvidenceRetention = {
  immutable: boolean
  scope: 'record_revision'
  source_deletion: 'snapshot_retained_source_unavailable'
}

export type EvidenceFieldDecision = {
  path: string
  sensitivity: 'normal' | 'sensitive_topology' | 'forbidden'
  action: 'included' | 'stripped' | 'masked' | 'forbidden'
}

// 新目标记录的服务端预留。generation 0 是普通域、正数是可认证域；语法和本对象都不证明认证状态，
// 客户端只原样保存、原样回传，不能据此推断出生证明。
export type RecordAllocationPurpose = 'record_create' | 'evidence_preview' | 'comparison_save'

export type RecordAllocation = {
  allocation_id: string
  reservation_id: string
  record_id: string
  purpose: RecordAllocationPurpose
  request_digest: string
  generation: number
  idempotency_key: string
}

export type RecordAllocationInput = {
  purpose: RecordAllocationPurpose
  request_digest: string
}

export type EvidenceCapturePreviewInput = {
  record_id?: string
  // 新目标首次预览返回的预留；之后同一目标的预览原样带上。已有记录不带。
  allocation?: RecordAllocation
  kind: EvidenceKindName
  schema_version: number
  source_type: string
  source_id: string
  requested_window: EvidenceTimeWindow
  metrics: string[]
  precision_seconds: number
  sensitive_topology_fields: string[]
}

type EvidenceEnvelopeTransport = {
  record_id: string
  snapshot_id: string
  kind: EvidenceKindName
  schema_version: number
  subject: EvidenceIdentitySnapshot
  source: EvidenceIdentitySnapshot
  requested_window: EvidenceTimeWindow
  actual_window: EvidenceTimeWindow
  observed_at: string
  source_revision: string
  source_watermark: string
  producer_version: string
  calculation_version: string
  units: EvidenceUnits
  quality: EvidenceQuality
  sensitivity: 'normal' | 'sensitive_topology' | 'forbidden'
  actual_precision_seconds: number
  bucket_width_seconds: number
  quota: EvidenceQuota
  retention: EvidenceRetention
  redaction: EvidenceFieldDecision[]
  renderer_version: string
}

export type EvidenceCapturePreview = EvidenceEnvelopeTransport & {
  capture_intent_id: string
  estimated_canonical_bytes: number
  previewed_at: string
  valid_until: string
  allocation?: RecordAllocation
}

export type EvidenceSnapshotRead = EvidenceEnvelopeTransport & {
  captured_at: string
  referenced_at: string
  source_available: boolean
  title: string
  read_model: unknown
}

export type EvidenceCaptureReference = {
  record_id: string
  capture_intent_id: string
}

export type RecordLifecycle = 'active' | 'archived' | 'trashed'

export type RecordType =
  | 'troubleshooting'
  | 'maintenance'
  | 'migration'
  | 'provider_communication'
  | 'billing'
  | 'important_finding'
  | 'note'

export type RecordBusinessStatus =
  | 'pending_investigation'
  | 'investigating'
  | 'verifying'
  | 'resolved'
  | 'closed'
  | 'cancelled'
  | 'planned'
  | 'executing'
  | 'completed'
  | 'pending_contact'
  | 'waiting_provider'
  | 'waiting_internal'
  | 'pending_review'
  | 'processing'

export type RecordStatusGroup =
  | 'pending'
  | 'in_progress'
  | 'waiting'
  | 'verification'
  | 'completed'
  | 'cancelled'

export type RecordSubjectKind = 'vps' | 'monitoring_instance' | 'target'
export type RecordRelationRole = 'affected' | 'context' | 'evidence_source'
export type RecordVisibilityKind = 'project' | 'restricted'
export type RecordVisibilityRole = 'project_admin' | 'viewer'
export type RecordSort = 'updated_at_desc' | 'updated_at_asc'

export type RecordVisibility = {
  kind: RecordVisibilityKind
  allowed_roles: RecordVisibilityRole[]
  allowed_group_ids: string[]
}

export type RecordSubjectReference = {
  registry_version: number
  kind: RecordSubjectKind
  role: RecordRelationRole
  source_id: string
  primary: boolean
}

export type RecordTemplate = {
  id: string
  version: number
}

export type AttachmentUploadState =
  | 'created'
  | 'uploading'
  | 'quarantined'
  | 'available'
  | 'rejected'
  | 'expired'

export type AttachmentQuota = {
  logical_bytes: number
  reserved_bytes: number
  physical_bytes: number
  effective_record_bytes: number
  project_warning: boolean
}

type AttachmentUploadTargetBase = {
  upload_url: string
  method: 'PUT'
  required_headers: string[]
}

export type AttachmentUploadTarget = AttachmentUploadTargetBase & ({
  transport: 'local'
  temporary_object_key?: never
} | {
  transport: 's3'
  temporary_object_key: string
})

export type CreateAttachmentUploadInput = {
  draft_id: string
  display_name: string
  media_type: string
  declared_size_bytes: number
}

export type AttachmentUploadSession = {
  upload_id: string
  attachment_id: string
  state: 'created' | 'uploading'
  expires_at: string
  quota: AttachmentQuota
  target: AttachmentUploadTarget
}

export type AttachmentUploadCompletion = {
  upload_id: string
  attachment_id: string
  state: 'quarantined' | 'available'
  quota: AttachmentQuota
}

export type AttachmentMetadata = {
  attachment_id: string
  state: AttachmentUploadState
  display_name: string
  media_type: string
  size_bytes: number
  preview_available: boolean
}

export type AttachmentContentVariant = 'original' | 'preview'

export type RecordDraftPayload = {
  title: string
  body_markdown: string
  markdown_dialect_version: 1
  record_type: RecordType
  business_status: RecordBusinessStatus | ''
  impact_level: string
  occurred_at?: string | null
  completed_at?: string | null
  visibility: RecordVisibility
  subjects: RecordSubjectReference[]
  tags: string[]
  attachment_ids: string[]
  owner_id: string
  participant_ids: string[]
  follow_up_at?: string | null
  template?: RecordTemplate | null
  save_reason: string
}

export type RecordSubjectIdentity = {
  display_name: string
  provider?: string
  region?: string
  purpose?: string
  version?: string
  target_type?: string
}

export type RecordSubject = RecordSubjectReference & {
  identity: RecordSubjectIdentity
}

export type RecordParticipant = {
  participant_id: string
  display_name: string
}

/**
 * Why a revision may arrive without a server render model: `unsupported` means the
 * body uses Markdown the document dialect cannot represent, so the client renders
 * from source instead of treating the absence as an empty document.
 */
export type RecordRenderModelStatus = 'ready' | 'unsupported'

export type RecordRevision = {
  record_id: string
  revision_id: string
  base_revision_id?: string
  revision_no: number
  title: string
  body_markdown: string
  render_model?: unknown
  render_model_status?: RecordRenderModelStatus
  markdown_dialect_version: 1
  record_type: RecordType
  business_status?: RecordBusinessStatus
  status_group?: RecordStatusGroup
  impact_level: string
  occurred_at?: string
  completed_at?: string
  visibility: RecordVisibility
  subjects: RecordSubject[]
  tags: string[]
  attachment_ids: string[]
  evidence_snapshot_ids?: string[]
  owner_id?: string
  participants: RecordParticipant[]
  follow_up_at?: string
  template?: RecordTemplate
  author_id: string
  save_reason: string
  created_at: string
}

export type RecordCapabilities = {
  read: boolean
  update: boolean
  archive: boolean
  restore: boolean
  trash?: boolean
  restore_from_trash?: boolean
  draft: boolean
  permanent_delete: boolean
}

export type RecordDetail = {
  record_id: string
  lifecycle: RecordLifecycle
  current_revision_id: string
  lock_version: number
  authorization_epoch: number
  current: RecordRevision
  capabilities: RecordCapabilities
  created_at: string
  updated_at: string
  archived_at?: string
  trashed_at?: string | null
}

/** 回收站自动策略状态；只有 active 会按规则自动清理。 */
export type RecordTrashPolicyState = 'disabled' | 'active' | 'blocked' | 'unavailable'

/** 单条回收站记录的保留详情，只在当前账号可读取该记录时返回。 */
export type RecordTrashRecordRetention = {
  trashed_at: string
  protected: boolean
  expected_expiry_at: string | null
  /** 启用自动清理时冻结的宽限期截止；没有宽限期时为 null。 */
  grace_until: string | null
  /** 已超过保留期限（无论是否仍在宽限期内）。 */
  overdue: boolean
  /** 最早可能被自动清理的时间；未启用、受保护或无法确定时为 null。 */
  earliest_cleanup_at: string | null
}

/** GET/PUT /api/settings/record-trash 的扁平响应。字节为逻辑占用（十进制），不等于物理释放。 */
export type RecordTrashPolicyStatus = {
  version: number
  retention_days: number
  capacity_bytes: number
  status: RecordTrashPolicyState
  first_enabled_at: string | null
  managed_bytes: number | null
  protected_bytes: number | null
  total_bytes: number | null
  protected_count: number | null
  pending_count: number | null
  physical_released_bytes: number | null
  next_expiry_at: string | null
  /** 当前部署是否支持自动清理（普通本地部署）；false 时不提供启用开关。 */
  supported: boolean
  /** 用户是否已启用自动清理；与当前是否可运行（status）分开。 */
  enabled: boolean
  enabled_at: string | null
  /** 统计的服务端观测时间。 */
  observed_at: string | null
  /** 全部可自动清理记录中最早可能被清理的时间；只有 active 时提供，否则为 null。 */
  earliest_cleanup_at: string | null
  /** 仍在宽限期且已到期或超容量的记录最早可能被清理的时间，仅供工作台提醒；只有 active 时提供。 */
  attention_cleanup_at: string | null
  total_count: number | null
  overdue_count: number | null
  over_capacity_bytes: number | null
  grace_count: number | null
  /** 宽限期内仍有到期或超容量问题的可管理记录数。 */
  attention_count: number | null
  record?: RecordTrashRecordRetention
}

/** PUT /api/settings/record-trash/activation；acknowledged 表示用户已看过当前回收站的到期/超容量情况。 */
export type RecordTrashActivationInput = {
  version: number
  enabled: boolean
  acknowledged: boolean
}

/** GET /api/settings/record-trash/items 的单行：服务端已按当前账号授权过滤的全部回收站记录。 */
export type RecordTrashItem = {
  record_id: string
  title: string
  current_revision_id: string
  lock_version: number
  authorization_epoch: number
  trashed_at: string
  logical_bytes: number
  protected: boolean
  overdue: boolean
  grace_until: string | null
  earliest_cleanup_at: string | null
  /** 服务端建议立即处理（到期或为满足容量需要）；受保护记录永不建议。 */
  suggested: boolean
}

export type RecordTrashPolicyUpdateInput = {
  version: number
  retention_days: number
  capacity_bytes: number
}

export type RecordListResponse = {
  items: RecordDetail[]
  next_cursor?: string
}

export type RecordRevisionListResponse = {
  items: RecordRevision[]
}

export type RecordExportKind = 'markdown' | 'comparison_json' | 'evidence_json' | 'archive' | 'pdf'
export type RecordExportMode = 'safe' | 'sensitive_topology'

export type RecordExportUnavailable = {
  kind: string
  id: string
  reason: string
}

export type RecordExportExpectedFile = {
  name: string
  media_type: string
  byte_size: number
}

export type RecordExportPreview = {
  preview_id: string
  preview_token: string
  export_kind: RecordExportKind
  export_mode: RecordExportMode
  inventory_digest: string
  expected_files: RecordExportExpectedFile[]
  unavailable: RecordExportUnavailable[]
  render_status?: string
  comparison_summary?: Record<string, unknown>
  expires_at: string
}

export type RecordExportPreviewInput = {
  record_id: string
  revision_id?: string
  snapshot_id?: string
  export_kind: RecordExportKind
  export_mode: RecordExportMode
  include_activity?: boolean
}

export type RecordExportView = {
  export_id: string
  job_state: string
  export_kind: RecordExportKind
  media_type?: string
  byte_size?: number
  expires_at: string
}

export type RecordImportRemap = {
  entity_kind: string
  source_id: string
  target_id: string
}

export type RecordImportQuarantine = {
  kind: string
  schema: string
  digest: string
  byte_size: number
  reason: string
  observed_at?: string
}

/** Server echo of the one subject chosen before dry-run. It is not an authorization snapshot. */
export type RecordImportDestinationSubject = {
  subject_kind: RecordSubjectKind
  subject_id: string
}

export type RecordImportPlan = {
  plan_id: string
  job_state: string
  lock_version: number
  destination_subject: RecordImportDestinationSubject
  remaps: RecordImportRemap[]
  quarantine: RecordImportQuarantine[]
  object_count: number
  expires_at: string
  certification_pending?: boolean
}

export type RecordImportApplyResult = {
  plan_id: string
  job_state: string
  record_ids: string[]
  certification_pending?: boolean
}

export type RecordFollowUpState = 'none' | 'scheduled' | 'overdue'
export type RecordActionState = 'none' | 'open' | 'overdue'
export type RecordSubjectPlacement = 'primary' | 'related'

/**
 * A subject filter travels as the positional string `kind:source_id:role:placement`.
 * An omitted segment means "any", so `vps::context` asks for every record where
 * some VPS is context.
 */
export type RecordSearchSubjectFilter = {
  kind?: RecordSubjectKind
  source_id?: string
  role?: RecordRelationRole
  placement?: RecordSubjectPlacement
}

export type RecordSearchFilter = {
  q?: string
  type?: RecordType[]
  status?: RecordBusinessStatus[]
  status_group?: RecordStatusGroup[]
  lifecycle?: RecordLifecycle[]
  owner?: string[]
  participant?: string[]
  tag?: string[]
  subject?: RecordSearchSubjectFilter[]
  follow_up?: RecordFollowUpState
  action?: RecordActionState
  occurred_from?: string
  occurred_to?: string
  updated_from?: string
  updated_to?: string
  sort?: RecordSort
  limit?: number
  cursor?: string
}

export type RecordSearchResponse = {
  items: RecordDetail[]
  next_cursor?: string
  /**
   * The index generation the page was read from. A cursor is bound to it, so a
   * republished index rejects the cursor rather than silently changing pages.
   */
  generation: number
}

export type RecordMutationResult = {
  record_id: string
  revision_id: string
  revision_no: number
  lock_version: number
  authorization_epoch: number
  lifecycle: RecordLifecycle
  created: boolean
  replayed: boolean
  committed_at: string
  /** APP has committed; the independent birth confirmation remains pending. */
  certification_pending?: boolean
}

export type RecordLifecycleBasis = Readonly<{
  current_revision_id: string
  lock_version: number
  authorization_epoch: number
}>

export type RecordLifecycleResult = {
  record_id: string
  current_revision_id: string
  lock_version: number
  authorization_epoch: number
  lifecycle: RecordLifecycle
  replayed: boolean
  changed_at: string
}

export type RecordDraft = {
  draft_id: string
  record_id?: string
  base_revision_id?: string
  payload: RecordDraftPayload
  version: number
  etag: string
  warning_at: string
  created_at: string
  updated_at: string
  expires_at: string
}

export type RecordDraftListResponse = {
  items: RecordDraft[]
  next_cursor?: string
}

// Text, lifecycle, and type filtering live on the search endpoint. The list
// endpoint rejects them outright, so they must not survive here as options the
// caller can set and silently lose.
export type RecordListFilter = {
  sort?: RecordSort
  limit?: number
  cursor?: string
}

export type RecordRevisionListFilter = {
  limit?: number
}

export type RecordDraftListFilter = {
  limit?: number
  cursor?: string
}

export type CreateRecordDraftInput = ({
  record_id?: never
  base_revision_id?: never
} | {
  record_id: string
  base_revision_id: string
}) & {
  payload: RecordDraftPayload
}

export type PatchRecordDraftInput = {
  payload: RecordDraftPayload
  // 只在用户解决修订冲突后携带：把已有记录草稿原子改到已确认的当前头，头再变则返回 409。
  base_revision_id?: string
}

// 修订的证据是请求里的有序全集：沿用已有快照必须逐项带上，后端不会自动继承上一修订。
export type RecordEvidenceItemInput =
  | { capture_intent_id: string; existing_snapshot_id?: never }
  | { existing_snapshot_id: string; capture_intent_id?: never }

export type PublishRecordInput = {
  draft_id: string
  draft_etag: string
  evidence_items?: RecordEvidenceItemInput[]
}

// 新建记录：record_id 与 allocation 必须是同一个服务端预留（带证据时来自首次证据预览）；修订请求不接受这两个字段。
export type CreateRecordInput = PublishRecordInput & {
  record_id: string
  allocation: RecordAllocation
}

export type PublishRecordRevisionInput = PublishRecordInput & {
  base_revision_id: string
  lock_version: number
  authorization_epoch: number
}

export type RestoreRecordRevisionInput = {
  save_reason: string
}

export type RecordDraftConflictRecovery = {
  server_draft: RecordDraft
  local_payload: RecordDraftPayload
}

export type RecordRevisionConflictRecovery = {
  server_revision_id: string
  server_lock_version: number
  server_authorization_epoch: number
  // 在旧基准上创建草稿时服务端还没有草稿，此时省略。
  draft?: RecordDraft
}

export type RecordErrorRecovery = RecordDraftConflictRecovery | RecordRevisionConflictRecovery

export type RecordDeletionScope =
  | 'record_core'
  | 'record_attachments'
  | 'record_evidence'
  | 'record_markdown_client'
  | 'record_search'
  | 'record_activity_projection'
  | 'record_comparison'
  | 'record_collaboration'
  | 'record_portability'

export type RecordSurvivingCopyKind =
  | 'other_record'
  | 'delivered_export'
  | 'delivered_notification'
  | 'offline_browser_buffer'
  | 'possible_external_delivery'

export type RecordDeletionKnownSurvivingCopy = {
  scope: RecordDeletionScope
  kind: RecordSurvivingCopyKind
  count_status: 'known'
  copy_count: number
}

// Only Markdown-client offline browser buffers may be uncountable; they report
// a null count rather than a fabricated 0 or 1.
export type RecordDeletionUnknownSurvivingCopy = {
  scope: 'record_markdown_client'
  kind: 'offline_browser_buffer'
  count_status: 'unknown'
  copy_count: null
}

export type RecordDeletionSurvivingCopy =
  | RecordDeletionKnownSurvivingCopy
  | RecordDeletionUnknownSurvivingCopy

export type RecordDeletionManagedBackup = {
  retained_copy_count: number
  maximum_retention_days: number
  latest_expires_at: string | null
}

/** 托管备份清单；unavailable 表示无法确认备份中是否仍有副本，不代表没有。 */
export type RecordDeletionBackupInventory =
  | { availability: 'available'; managed_backup: RecordDeletionManagedBackup }
  | { availability: 'unavailable'; managed_backup: null }

/** 永久删除预览（V2）：只删除在线数据，备份、下载、外部投递与离线副本可能保留。 */
export type RecordDeletionPreview = {
  reservation_id: string
  deletion_request_token: string
  expires_at: string
  online_purge_scopes: RecordDeletionScope[]
  surviving_copies: RecordDeletionSurvivingCopy[]
  completion_scope: 'online_only'
  backup_inventory: RecordDeletionBackupInventory
}

/**
 * 回收站批量预览与重新预览时带上选中时的回收站依据；服务端在锁内核对记录仍属于同一回收周期且版本一致，
 * 否则返回 409 deletion_preview_stale。详情页单条预览不带依据（请求体为 {}）。
 */
export type RecordDeletionTrashBasis = {
  current_revision_id: string
  lock_version: number
  authorization_epoch: number
  trashed_at: string
}

export type RecordDeletionPreviewInput = {
  trash_basis?: RecordDeletionTrashBasis
}

/** 执行时原样带回预览的 reservation 与一次性令牌；令牌只放在 Idempotency-Key 头，不持久化。 */
export type RecordDeletionExecuteInput = {
  reservation_id: string
  deletion_request_token: string
}

export type RecordDeletionState = 'online_purging' | 'online_purged'

export type RecordDeletionOperation = {
  operation_id: string
  state: RecordDeletionState
}

export type RecordActionStatus = 'open' | 'completed' | 'cancelled'
export type RecordActionTransition = 'complete' | 'cancel' | 'reopen'

export type RecordAction = {
  action_id: string
  record_id: string
  version: number
  status: RecordActionStatus
  title: string
	details: string
  assignee_id: string
  due_at: string | null
  completed_at: string | null
  subject_revision_id: string
  created_at: string
  updated_at: string
}

export type RecordActionListResponse = { items: RecordAction[] }

export type RecordActionInput = {
  title: string
  details: string
  assignee_id: string
  due_at: string | null
  subject_revision_id: string
}

export type RecordActionMutation = {
  action_id: string
  record_id: string
  version: number
  status: RecordActionStatus
  event_kind: 'created' | 'updated' | 'completed' | 'cancelled' | 'reopened'
  replayed: boolean
  changed_at: string
}

export type RecordCommentState = 'active' | 'redacted'

export type RecordComment = {
  comment_id: string
  record_id: string
  author_id: string
  version: number
  state: RecordCommentState
  body_markdown: string | null
  render_model: CommentRenderModelV1 | null
  reply_to_comment_id: string
  mention_user_ids: string[]
  created_at: string
  updated_at: string
  redacted_at: string | null
}

export type RecordCommentListResponse = { comments: RecordComment[] }

export type RecordCommentInput = {
  body_markdown: string
  reply_to_comment_id: string
  mention_user_ids: string[]
}

export type RecordCommentMutation = {
  comment_id: string
  record_id: string
  version: number
  state: RecordCommentState
  event_kind: 'created' | 'edited' | 'redacted'
  replayed: boolean
  changed_at: string
}

export type RecordFollowerPreference = 'default' | 'watching' | 'muted'

export type RecordWatch = {
  record_id: string
  user_id: string
  version: number
  preference: RecordFollowerPreference
  sources: {
    author: boolean
    owner: boolean
    participant: boolean
    comment: boolean
    mention: boolean
    action: boolean
  }
  updated_at: string | null
}

export type RecordNotification = {
  notification_id: string
  record_id: string
  event_kind: 'record_owner_changed' | 'record_participant_changed' | 'record_follow_up_due' | 'action_assigned' | 'action_completed' | 'action_cancelled' | 'comment_replied' | 'comment_mentioned' | 'security_access_revoked'
  subject_kind: 'record' | 'action' | 'comment'
  subject_id: string
  source_version: number
  reason: 'owner' | 'participant' | 'assignee' | 'mention' | 'reply' | 'follower' | 'security'
  mandatory: boolean
  event_at: string
  read_at: string | null
  dismissed_at: string | null
}

export type RecordNotificationListResponse = { items: RecordNotification[] }
export type RecordNotificationUnreadResponse = { unread_count: number }
export type RecordNotificationTarget = {
  record_id: string
  subject_kind: 'record' | 'action' | 'comment'
  subject_id: string
}

/** Subject activity view — server predicate, not a separate list. */
export type SubjectActivityView = 'activity' | 'records' | 'evidence'

export type SubjectActivityVersionScope = 'history' | 'current'

export type SubjectActivitySourceKind =
  | 'record_domain'
  | 'evidence_snapshot'
  | 'asset_history'
  | 'monitoring_event'
  | 'command_audit'

export type SubjectActivityEventKind =
  | 'record_created'
  | 'record_revised'
  | 'record_restored'
  | 'record_archived'
  | 'record_unarchived'
  | 'record_trashed'
  | 'record_trash_restored'
  | 'record_owner_changed'
  | 'record_participant_changed'
  | 'record_follow_up_changed'
  | 'comment_created'
  | 'comment_edited'
  | 'comment_redacted'
  | 'action_created'
  | 'action_updated'
  | 'action_completed'
  | 'action_cancelled'
  | 'action_reopened'
  | 'evidence_captured'
  | 'asset_fact_changed'
  | 'monitoring_state_changed'
  | 'command_executed'

export type SubjectActivitySubjectStatus = 'live' | 'tombstoned'

export type SubjectActivityFilter = {
  view?: SubjectActivityView
  source?: SubjectActivitySourceKind[]
  event_kind?: SubjectActivityEventKind[]
  from?: string
  to?: string
  versions?: SubjectActivityVersionScope
  limit?: number
  cursor?: string
}

export type SubjectActivityActor = {
  actor_id: string
  display_name?: string
}

export type SubjectActivitySubjectSnapshot = {
  kind: RecordSubjectKind
  source_id: string
  role: string
  primary: boolean
  identity: Record<string, string>
  live_route?: string
  tombstoned: boolean
}

export type SubjectActivityPresentation = {
  version: number
  title: string
  summary?: string
}

export type SubjectActivityItem = {
  activity_id: string
  event_kind: SubjectActivityEventKind
  event_at: string
  recorded_at: string
  source_kind: SubjectActivitySourceKind
  backfilled: boolean
  actor?: SubjectActivityActor
  subjects: SubjectActivitySubjectSnapshot[]
  presentation: SubjectActivityPresentation
  corrects_activity_id?: string
  /** Optional route refs when the server includes them for deep links. */
  record_id?: string
  revision_id?: string
  evidence_snapshot_id?: string
}

export type SubjectActivityHeader = {
  kind: RecordSubjectKind
  source_id: string
  identity: Record<string, string>
  live_route?: string
  status: SubjectActivitySubjectStatus
}

export type SubjectActivityFreshness = {
  state: string
  visible_observed_at: string | null
  new_items_available: boolean
  reason_code: string
}

export type SubjectActivitySourceStatus = {
  source_kind: SubjectActivitySourceKind
  state: string
  reason_code: string
}

export type SubjectActivityListResponse = {
  subject: SubjectActivityHeader
  view: SubjectActivityView
  snapshot_cursor: string
  freshness: SubjectActivityFreshness
  items: SubjectActivityItem[]
  source_statuses: SubjectActivitySourceStatus[]
  next_cursor?: string
}

export const VPS_OVERVIEW_CAPABILITY_RECORDS_V2_READ = 'records_v2_read'

export type VPSOverviewSectionStatus = 'ready' | 'stale' | 'unavailable'

export type VPSOverviewSectionState = {
  state: VPSOverviewSectionStatus
  observed_at: string | null
  last_success_at: string | null
  reason_code: string
}

export type VPSOverviewSummaryCell = {
  status: string
  detail?: string
  // 仅 IP 质量单元：默认族报告的地址族；缺失时不猜。
  ip_version?: IPQualityIPVersion
  // 仅 IP 质量单元：revision1 报告的服务端事实摘要；status 为 risk 时由它说明命中项。
  product_revision?: number
  product_summary?: IPQualityProductSummary
  section: VPSOverviewSectionState
}

export type VPSOverviewIdentity = {
  vps_id: string
  display_name: string
  provider_name: string
  product_name: string
  country: string
  region: string
  city: string
  datacenter: string
  ipv4: string
  ipv6: string
  lifecycle_status: string
  usage_status?: string
  usage_tags?: string[]
  acquisition_source?: string
  validity_mode?: string
  expires_at?: string | null
  auto_renew_check?: string
  auto_renew_checked_at?: string | null
  renewal_reason?: string
  renewal_review_at?: string | null
  renewal_decision: string
  importance: string
  labels: string[]
  updated_at: string
}

export type VPSOverviewAnomalyRuleID =
  | 'monitoring.health.abnormal.v1'
  | 'monitoring.incidents.open.v1'
  | 'monitoring.unlinked.v1'
  | 'ip_quality.risk.elevated.v1'
  | 'ip_quality.stale.v1'
  | 'ip_quality.partial.v1'
  | 'ip_quality.missing.v1'
  | 'renewal.due.soon.v1'
  | 'renewal.overdue.v1'
  | 'renewal.cancel.auto_renew_unverified.v1'
  | 'renewal.subscription.missing.v1'
  | 'lifecycle.blocker.v1'
  | 'source.unavailable.v1'

export type VPSOverviewAnomalyActionID =
  | 'open_monitoring'
  | 'open_incidents'
  | 'open_ip_quality'
  | 'open_subscription'
  | 'open_renewal_decision'
  | 'open_management'
  | 'retry_overview'
  | 'open_monitoring_instances'

export type VPSOverviewAnomalyAction = {
  id: VPSOverviewAnomalyActionID
  label: string
  route?: string
}

export type VPSOverviewAnomalySeverity = 'critical' | 'warning' | 'notice' | 'info'

export type VPSOverviewAnomaly = {
  rule_id: VPSOverviewAnomalyRuleID
  severity: VPSOverviewAnomalySeverity
  title: string
  detail?: string
  source: string
  event_at?: string | null
  primary_action?: VPSOverviewAnomalyAction | null
  secondary_actions: VPSOverviewAnomalyAction[]
}

export type VPSOverviewFact = {
  key: string
  label: string
  value: string
}

export type VPSOverviewRelationKind =
  | 'monitoring_instances'
  | 'subscriptions'
  | 'services'
  | 'domains'

export type VPSOverviewRelation = {
  kind: VPSOverviewRelationKind
  count: number
  status?: string
  route?: string
  label: string
  section: VPSOverviewSectionState
}

export type VPSOverviewRecentActivity = {
  section: VPSOverviewSectionState
  items: SubjectActivityItem[]
  snapshot_cursor?: string
}

export type VPSOverview = {
  generated_at: string
  identity: VPSOverviewIdentity
  anomalies: VPSOverviewAnomaly[]
  summary: {
    overall: VPSOverviewSummaryCell
    monitoring: VPSOverviewSummaryCell
    ip_quality: VPSOverviewSummaryCell
    renewal: VPSOverviewSummaryCell
  }
  recent_activity: VPSOverviewRecentActivity
  facts: VPSOverviewFact[]
  relations: VPSOverviewRelation[]
  capabilities: string[]
}

export type ComparisonSubjectKind = 'vps' | 'monitoring_instance' | 'target'

export type ComparisonSubjectRef = {
  kind: ComparisonSubjectKind
  id: string
}

export type ComparisonKindRef = {
  kind: EvidenceKindName
  schema_version: number
}

export type ComparisonAlignment = 'actual_coverage' | 'common_overlap'

export type ComparisonReason =
  | 'metadata_only'
  | 'kind_missing'
  | 'metric_missing'
  | 'coverage_partial'
  | 'coverage_truncated'
  | 'common_overlap_unsupported'
  | 'common_overlap_empty'
  | 'schema_incompatible'
  | 'unit_incompatible'
  | 'precision_incompatible'
  | 'source_tombstoned'
  | 'source_unavailable'
  | 'snapshot_unreadable'

export type ComparisonCandidateRequest = {
  subjects: ComparisonSubjectRef[]
  requested_window: EvidenceTimeWindow
  kinds?: ComparisonKindRef[]
}

export type ComparisonCandidateItem = {
  subject: ComparisonSubjectRef
  snapshot_id: string
  record_id: string
  revision_ids: string[]
  kind: EvidenceKindName
  schema_version: number
  canonical_hash: string
  requested_window: EvidenceTimeWindow
  actual_window: EvidenceTimeWindow
  quality_status: EvidenceQuality['status']
  captured_at: string
  recommendation: string
}

export type ComparisonCandidateResponse = {
  subjects: ComparisonSubjectRef[]
  candidates: ComparisonCandidateItem[]
}

export type ComparisonFixedItemInput = {
  snapshot_id?: string
  record_id?: string
  revision_id?: string
  snapshot_ids?: string[]
}

export type ComparisonEvaluateRequest = {
  items: ComparisonFixedItemInput[]
  baseline_index: number
  alignment: ComparisonAlignment
  requested_window: EvidenceTimeWindow
  tolerance_seconds: number
  bucket_seconds?: number
  detail?: {
    kind: EvidenceKindName
    schema_version: number
    metric?: string
  }
}

export type ComparisonRevisionMetadata = {
  record_type: string
  business_status: string
  status_group: string
  impact_level: string
  occurred_at: string | null
}

export type ComparisonResolvedItem = {
  snapshot_id: string
  canonical_hash: string
  kind: EvidenceKindName
  schema_version: number
  revision_context: 'bound' | 'not_applicable'
  record_id?: string
  revision_id?: string
  source_record_id: string
  subject_kind?: ComparisonSubjectKind
  subject_id?: string
  revision?: ComparisonRevisionMetadata
}

export type ComparisonFinding = {
  item_index: number
  kind?: EvidenceKindName
  schema_version?: number
  reason: ComparisonReason
}

export type ComparisonPairwise = {
  item_index: number
  kind: EvidenceKindName
  schema_version: number
  compatible: boolean
  reason: string
  values: Record<string, unknown>
}

export type ComparisonPoint = {
  start: string
  end: string
  value: number
}

export type ComparisonSeries = {
  item_index: number
  metric_id: string
  segments: ComparisonPoint[][]
  unit: string
}

export type ComparisonSaveEligibility = {
  eligible: boolean
  blockers: ComparisonReason[]
}

export type ComparisonIntent = {
  token: string
  key_id: string
  issued_at: string
  expires_at: string
}

export type ComparisonEvaluateResponse = {
  digest: string
  items: ComparisonResolvedItem[]
  review: ComparisonFinding[]
  available_kinds: ComparisonKindRef[]
  pairwise: ComparisonPairwise[]
  series: ComparisonSeries[]
  save_eligibility: ComparisonSaveEligibility
  comparison_intent?: ComparisonIntent
}

export type SaveComparisonRecordInput = {
  record_id: string
  draft_id: string
  draft_etag: string
  comparison_intent: string
  allocation: RecordAllocation
}

export type SaveComparisonRevisionInput = {
  draft_id: string
  draft_etag: string
  base_revision_id: string
  lock_version: number
  authorization_epoch: number
  comparison_intent: string
}

export type VPSAssociationRecord = {
  association_id: string
  object_id: string
  vps_id: string
  target_id?: string | null
  service_id?: string | null
  address: string
  port?: number | null
  started_at: string
  ended_at?: string | null
  end_reason: string
  ended_by: string
  snapshot: Record<string, unknown>
}
export type VPSFollowupRecord = {
  followup_id: string
  vps_id: string
  kind: string
  dedupe_key: string
  status: 'pending' | 'resolved' | 'ignored'
  summary: string
  details: Record<string, unknown>
  resolution_reason: string
  resolved_by: string
  created_at: string
  updated_at: string
  resolved_at?: string | null
}

export type AccessUserSummary = {
  user_id: string
  username: string
  display_name: string
  role: string
  is_supervisor: boolean
  disabled_at: string | null
  created_at: string
}

export type AccessGroupSummary = {
  group_id: string
  display_name: string
}

/** Normal rows are a flat user summary, including is_supervisor:false and disabled_at:null; missing is absent or false. Dangling rows are exactly { user_id, missing: true }. */
export type AccessMemberSummary =
  | { user_id: string; missing: true }
  | AccessUserSummary

export type CreateAccessUserInput = {
  username: string
  password: string
  display_name: string
}

export type CreateAccessGroupInput = {
  display_name: string
}

export type RenameAccessGroupInput = {
  display_name: string
}

export type ResetAccessUserPasswordInput = {
  password: string
}

export type VPSCurrentMonitoringSummary = {
  monitoring_instance_id: string
  lifecycle_status: string
  monitoring_status: string
  binding_status: string
  current_health_status: string
  last_trusted_online_at: string | null
  /** 最近可信心跳已越过与事件评估相同的失联阈值（后端按持久化心跳策略判定）；没有心跳时为 false。 */
  heartbeat_stale: boolean
}
