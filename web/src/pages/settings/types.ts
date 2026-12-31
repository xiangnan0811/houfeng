import type {
  IncidentSweepMode,
  IncidentTriggers,
  MonitoringInstanceLabelOverrideRule,
  ProbeFrequencyDefaults,
  TargetLabelOverrideRule,
  TargetTypeOverrideRule,
  TelegramSettingsMode,
} from '../../lib/types'

export type SettingsIncidentDefaultsForm = {
  heartbeatIntervalSeconds: string
  staleThresholdIntervals: string
  sweepIntervalSeconds: string
  notifyOnStarted: boolean
  notifyOnEscalated: boolean
  notifyOnRecovered: boolean
  cpuWarningPct: string
  cpuAlertPct: string
  cpuCriticalPct: string
  memWarningPct: string
  memAlertPct: string
  memCriticalPct: string
  diskWarningPct: string
  diskAlertPct: string
  diskCriticalPct: string
  inodeWarningPct: string
  inodeAlertPct: string
  inodeCriticalPct: string
  iowaitWarningPct: string
  iowaitCriticalPct: string
  load5Warning: string
  load5Critical: string
}

/** 接口字段路径，如 resource.swap_warning_pct；override 规则不包含这组字段。 */
export type TriggerPath = {
  [Group in keyof IncidentTriggers]: `${Group}.${keyof IncidentTriggers[Group] & string}`
}[keyof IncidentTriggers]
export type TriggerNumberPath = Exclude<TriggerPath, 'resource.swap_enabled'>
export type SettingsTriggersForm = Record<TriggerNumberPath, string> & { 'resource.swap_enabled': boolean }

export type SettingsRetentionPolicyForm = {
  rawLayerDays: string
  aggregateLayerDays: string
  liveHeartbeatDays: string
}

export type SettingsIPQualityForm = {
  enabled: boolean
  frequencySeconds: string
  staleAfterSeconds: string
  timeoutSeconds: string
  servicesText: string
  mailEnabled: boolean
  // 凭据草稿：空字符串=不修改；clear=true 表示保存时清除。从不预填掩码。
  ipapiKey: string
  ipapiClear: boolean
  abuseipdbKey: string
  abuseipdbClear: boolean
  // GeoLite 账号 ID 与 License Key 成对：两个草稿都从不预填；清除时一并清除。
  maxmindAccountId: string
  maxmindLicenseKey: string
  maxmindClear: boolean
}

export type OverrideScope = 'monitoring_instance_labels' | 'target_types' | 'target_labels'

export type StoredOverrideRule =
  | MonitoringInstanceLabelOverrideRule
  | TargetTypeOverrideRule
  | TargetLabelOverrideRule

export type FrequencyLeafDraft = {
  mode: 'inherit' | 'override'
  value: string
}

export type NumberLeafDraft = {
  mode: 'inherit' | 'override'
  text: string
}

export type TriBoolean = 'inherit' | 'on' | 'off'

export type IncidentIntegerKey =
  | 'heartbeat_interval_seconds'
  | 'stale_threshold_intervals'
  | 'sweep_interval_seconds'
  | 'cpu_warning_pct'
  | 'cpu_alert_pct'
  | 'cpu_critical_pct'
  | 'mem_warning_pct'
  | 'mem_alert_pct'
  | 'mem_critical_pct'
  | 'disk_warning_pct'
  | 'disk_alert_pct'
  | 'disk_critical_pct'
  | 'inode_warning_pct'
  | 'inode_alert_pct'
  | 'inode_critical_pct'
  | 'iowait_warning_pct'
  | 'iowait_critical_pct'
  | 'load5_warning'
  | 'load5_critical'

export type NotifyLeafKey = 'notify_on_started' | 'notify_on_escalated' | 'notify_on_recovered'

export type OverrideLeavesDraft = {
  hostSampleFrequencyTier: FrequencyLeafDraft
  probe: {
    tcp: FrequencyLeafDraft
    http: FrequencyLeafDraft
    tls: FrequencyLeafDraft
  }
  incidentNumbers: Record<IncidentIntegerKey, NumberLeafDraft>
  notifyOnStarted: TriBoolean
  notifyOnEscalated: TriBoolean
  notifyOnRecovered: TriBoolean
}

/** One settings-owned rule. `original` and `touched` stay off the wire. */
export type OverrideRuleDraft = {
  key: string
  scope: OverrideScope
  selector: string
  original: StoredOverrideRule | null
  touched: string[]
  leaves: OverrideLeavesDraft
}

export type SettingsFormState = {
  telegramBotToken: string
  telegramChatId: string
  telegramMode: TelegramSettingsMode
  incidentSweepMode: IncidentSweepMode
  feishuEnabled: boolean
  feishuWebhookPresent: boolean
  feishuWebhookUrl: string
  hostSampleFrequencyTier: string
  probeFrequencyDefaults: ProbeFrequencyDefaults
  incidentDefaults: SettingsIncidentDefaultsForm
  /** null：当前 Center 的响应没有触发条件。 */
  triggers: SettingsTriggersForm | null
  monitoringInstanceLabelOverrides: OverrideRuleDraft[]
  targetTypeOverrides: OverrideRuleDraft[]
  targetLabelOverrides: OverrideRuleDraft[]
  retentionPolicy: SettingsRetentionPolicyForm
  ipQuality: SettingsIPQualityForm
}
