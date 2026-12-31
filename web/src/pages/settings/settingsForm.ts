// Form model and validation, carried over from the production SettingsPage unchanged.
import { ApiError } from '../../lib/api'
import type {
  FeishuSettingsInput,
  IncidentDefaults,
  IPQualitySettingsUpdateInput,
  IPQualitySourceCredential,
  SettingsRecord,
  SettingsTelegramInput,
  SettingsUpdateInput,
} from '../../lib/types'
import { buildTriggersForm, buildTriggersUpdate } from './incidentTriggersModel'
import {
  buildMonitoringOverrideDrafts,
  buildTargetLabelOverrideDrafts,
  buildTargetTypeOverrideDrafts,
  compileOverrideRules,
} from './overrideRulesModel'
import type { SettingsFormState, SettingsIPQualityForm } from './types'

export type NotificationChannel = 'telegram' | 'feishu'

export function describeError(error: unknown, fallback: string) {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

export function deploymentSweepSeconds(settings: SettingsRecord) {
  const seconds = settings.incident_sweep.deployment_seconds
  return Number.isInteger(seconds) && seconds > 0 ? seconds : 5
}

export function buildFormState(settings: SettingsRecord): SettingsFormState {
  return {
    telegramBotToken: '',
    telegramChatId: settings.telegram.chat_id,
    telegramMode: settings.telegram.mode,
    incidentSweepMode: settings.incident_sweep.mode,
    feishuEnabled: settings.feishu.enabled,
    feishuWebhookPresent: settings.feishu.webhook_url_present,
    feishuWebhookUrl: '',
    hostSampleFrequencyTier: settings.host_sample_frequency_tier,
    probeFrequencyDefaults: {
      tcp: settings.probe_frequency_defaults.tcp,
      http: settings.probe_frequency_defaults.http,
      tls: settings.probe_frequency_defaults.tls,
    },
    incidentDefaults: {
      heartbeatIntervalSeconds: String(settings.incident_defaults.heartbeat_interval_seconds),
      staleThresholdIntervals: String(settings.incident_defaults.stale_threshold_intervals),
      sweepIntervalSeconds: String(settings.incident_defaults.sweep_interval_seconds),
      notifyOnStarted: settings.incident_defaults.notify_on_started,
      notifyOnEscalated: settings.incident_defaults.notify_on_escalated,
      notifyOnRecovered: settings.incident_defaults.notify_on_recovered,
      cpuWarningPct: String(settings.incident_defaults.cpu_warning_pct),
      cpuAlertPct: String(settings.incident_defaults.cpu_alert_pct),
      cpuCriticalPct: String(settings.incident_defaults.cpu_critical_pct),
      memWarningPct: String(settings.incident_defaults.mem_warning_pct),
      memAlertPct: String(settings.incident_defaults.mem_alert_pct),
      memCriticalPct: String(settings.incident_defaults.mem_critical_pct),
      diskWarningPct: String(settings.incident_defaults.disk_warning_pct),
      diskAlertPct: String(settings.incident_defaults.disk_alert_pct),
      diskCriticalPct: String(settings.incident_defaults.disk_critical_pct),
      inodeWarningPct: String(settings.incident_defaults.inode_warning_pct),
      inodeAlertPct: String(settings.incident_defaults.inode_alert_pct),
      inodeCriticalPct: String(settings.incident_defaults.inode_critical_pct),
      iowaitWarningPct: String(settings.incident_defaults.iowait_warning_pct),
      iowaitCriticalPct: String(settings.incident_defaults.iowait_critical_pct),
      load5Warning: String(settings.incident_defaults.load5_warning),
      load5Critical: String(settings.incident_defaults.load5_critical),
    },
    triggers: buildTriggersForm(settings.incident_defaults.triggers),
    monitoringInstanceLabelOverrides: buildMonitoringOverrideDrafts(settings.override_rules.monitoring_instance_labels),
    targetTypeOverrides: buildTargetTypeOverrideDrafts(settings.override_rules.target_types),
    targetLabelOverrides: buildTargetLabelOverrideDrafts(settings.override_rules.target_labels),
    retentionPolicy: {
      rawLayerDays: String(settings.retention_policy.raw_layer_days),
      aggregateLayerDays: String(settings.retention_policy.aggregate_layer_days),
      liveHeartbeatDays: settings.retention_policy.live_heartbeat_days ? String(settings.retention_policy.live_heartbeat_days) : '',
    },
    ipQuality: {
      enabled: settings.ip_quality_settings.enabled,
      frequencySeconds: String(settings.ip_quality_settings.frequency_seconds),
      staleAfterSeconds: String(settings.ip_quality_settings.stale_after_seconds),
      timeoutSeconds: String(settings.ip_quality_settings.timeout_seconds),
      servicesText: settings.ip_quality_settings.services.join(', '),
      mailEnabled: settings.ip_quality_settings.mail_enabled,
      ipapiKey: '',
      ipapiClear: false,
      abuseipdbKey: '',
      abuseipdbClear: false,
      maxmindAccountId: '',
      maxmindLicenseKey: '',
      maxmindClear: false,
    },
  }
}

function telegramChannelVisible(settings: SettingsRecord, form: SettingsFormState) {
  if (form.telegramMode === 'override' || form.telegramMode === 'disabled') return true
  if (settings.telegram.mode === 'override' || settings.telegram.mode === 'disabled') return true
  if (settings.telegram.deployment.configured) return true
  return form.telegramBotToken.trim() !== ''
}

export function deriveActiveChannels(settings: SettingsRecord, form: SettingsFormState) {
  const active = new Set<NotificationChannel>()
  if (telegramChannelVisible(settings, form)) active.add('telegram')
  if (form.feishuEnabled || form.feishuWebhookPresent || form.feishuWebhookUrl.trim()) active.add('feishu')
  return active
}

function parsePositiveInteger(value: string, label: string) {
  const n = value.trim()
  if (!/^[1-9]\d*$/.test(n)) throw new Error(`${label}必须为正整数。`)
  return Number.parseInt(n, 10)
}

function parseRawRetentionDays(value: string) {
  const days = parsePositiveInteger(value, '原始层天数')
  if (days < 30) throw new Error('原始层天数必须至少为 30 天。')
  if (days > 365) throw new Error('原始层天数不能超过 365 天。')
  return days
}

function buildRetentionPolicy(form: SettingsFormState['retentionPolicy'], current: SettingsRecord['retention_policy']) {
  const rawDays = parseRawRetentionDays(form.rawLayerDays)
  const liveDays = form.liveHeartbeatDays.trim() ? parsePositiveInteger(form.liveHeartbeatDays, '实时心跳天数') : 0
  if (liveDays > rawDays) throw new Error('实时心跳天数不能超过原始层天数。')
  return {
    raw_layer_days: rawDays,
    aggregate_layer_days: parsePositiveInteger(form.aggregateLayerDays, '聚合层天数'),
    ...(liveDays || current.live_heartbeat_days !== undefined ? { live_heartbeat_days: liveDays } : {}),
  }
}

function parsePositiveNumber(value: string, label: string) {
  const num = Number(value.trim())
  if (!Number.isFinite(num) || num <= 0) throw new Error(`${label}必须为正数。`)
  return num
}

function assertThreeLevelThresholdOrder(metric: string, warning: number, alert: number, critical: number) {
  if (!(warning < alert && alert < critical)) {
    throw new Error(`${metric} 阈值必须满足 关注 < 告警 < 严重。`)
  }
}

function assertTwoLevelThresholdOrder(metric: string, warning: number, critical: number) {
  if (!(warning < critical)) {
    throw new Error(`${metric} 阈值必须满足 关注 < 严重。`)
  }
}

function parseCommaList(value: string, label: string) {
  const items = value
    .split(',')
    .map((item) => item.trim().toLowerCase())
    .filter(Boolean)
  if (items.length === 0) throw new Error(`${label}不能为空。`)
  return Array.from(new Set(items))
}

function buildTelegramUpdate(form: SettingsFormState, current: SettingsRecord): SettingsTelegramInput | undefined {
  const mode = form.telegramMode
  const token = form.telegramBotToken.trim()
  const chatID = form.telegramChatId.trim()
  const modeChanged = mode !== current.telegram.mode
  const chatChanged = chatID !== current.telegram.chat_id
  if (!modeChanged && token === '' && !chatChanged) return undefined
  if (mode !== 'override') return modeChanged ? { mode } : undefined
  if (token.includes('*')) throw new Error('Bot Token 不能使用掩码。')
  if (chatID === '') throw new Error('页面覆盖需要填写 Chat ID。')
  if (!current.telegram.token_present && token === '') throw new Error('页面覆盖需要提供 Bot Token。')
  const telegram: SettingsTelegramInput = { mode: 'override' }
  if (token !== '') telegram.bot_token = token
  if (chatChanged) telegram.chat_id = chatID
  return telegram
}

function sweepModeChanged(form: SettingsFormState, current: SettingsRecord) {
  if (form.incidentSweepMode !== current.incident_sweep.mode) return true
  if (form.incidentSweepMode !== 'override') return false
  return form.incidentDefaults.sweepIntervalSeconds.trim() !== String(current.incident_defaults.sweep_interval_seconds)
}

function buildIncidentDefaults(f: SettingsFormState, inheritedSweepSeconds: number) {
  const incidentDefaults = {
    heartbeat_interval_seconds: parsePositiveInteger(f.incidentDefaults.heartbeatIntervalSeconds, '失联计算周期'),
    stale_threshold_intervals: parsePositiveInteger(f.incidentDefaults.staleThresholdIntervals, '失联阈值'),
    sweep_interval_seconds: parsePositiveInteger(
      f.incidentSweepMode === 'inherit' ? String(inheritedSweepSeconds) : f.incidentDefaults.sweepIntervalSeconds,
      '扫描间隔',
    ),
    notify_on_started: f.incidentDefaults.notifyOnStarted,
    notify_on_escalated: f.incidentDefaults.notifyOnEscalated,
    notify_on_recovered: f.incidentDefaults.notifyOnRecovered,
    cpu_warning_pct: parsePositiveInteger(f.incidentDefaults.cpuWarningPct, 'CPU 关注'),
    cpu_alert_pct: parsePositiveInteger(f.incidentDefaults.cpuAlertPct, 'CPU 告警'),
    cpu_critical_pct: parsePositiveInteger(f.incidentDefaults.cpuCriticalPct, 'CPU 严重'),
    mem_warning_pct: parsePositiveInteger(f.incidentDefaults.memWarningPct, '内存关注'),
    mem_alert_pct: parsePositiveInteger(f.incidentDefaults.memAlertPct, '内存告警'),
    mem_critical_pct: parsePositiveInteger(f.incidentDefaults.memCriticalPct, '内存严重'),
    disk_warning_pct: parsePositiveInteger(f.incidentDefaults.diskWarningPct, '磁盘关注'),
    disk_alert_pct: parsePositiveInteger(f.incidentDefaults.diskAlertPct, '磁盘告警'),
    disk_critical_pct: parsePositiveInteger(f.incidentDefaults.diskCriticalPct, '磁盘严重'),
    inode_warning_pct: parsePositiveInteger(f.incidentDefaults.inodeWarningPct, 'Inode 关注'),
    inode_alert_pct: parsePositiveInteger(f.incidentDefaults.inodeAlertPct, 'Inode 告警'),
    inode_critical_pct: parsePositiveInteger(f.incidentDefaults.inodeCriticalPct, 'Inode 严重'),
    iowait_warning_pct: parsePositiveInteger(f.incidentDefaults.iowaitWarningPct, 'IOWait 关注'),
    iowait_critical_pct: parsePositiveInteger(f.incidentDefaults.iowaitCriticalPct, 'IOWait 严重'),
    load5_warning: parsePositiveNumber(f.incidentDefaults.load5Warning, 'Load5 关注'),
    load5_critical: parsePositiveNumber(f.incidentDefaults.load5Critical, 'Load5 严重'),
  }
  assertThreeLevelThresholdOrder('CPU', incidentDefaults.cpu_warning_pct, incidentDefaults.cpu_alert_pct, incidentDefaults.cpu_critical_pct)
  assertThreeLevelThresholdOrder('内存', incidentDefaults.mem_warning_pct, incidentDefaults.mem_alert_pct, incidentDefaults.mem_critical_pct)
  assertThreeLevelThresholdOrder('磁盘', incidentDefaults.disk_warning_pct, incidentDefaults.disk_alert_pct, incidentDefaults.disk_critical_pct)
  assertThreeLevelThresholdOrder('Inode', incidentDefaults.inode_warning_pct, incidentDefaults.inode_alert_pct, incidentDefaults.inode_critical_pct)
  assertTwoLevelThresholdOrder('IOWait', incidentDefaults.iowait_warning_pct, incidentDefaults.iowait_critical_pct)
  assertTwoLevelThresholdOrder('Load5', incidentDefaults.load5_warning, incidentDefaults.load5_critical)
  return incidentDefaults
}

export function readGlobalIncident(form: SettingsFormState, inheritedSweepSeconds: number): IncidentDefaults | null {
  try {
    return buildIncidentDefaults(form, inheritedSweepSeconds)
  } catch {
    return null
  }
}

// 凭据：空草稿=省略（保留）；清除=空字符串；新值=替换。掩码永远不作为 Key 回传。
function credentialUpdate(draft: string, clear: boolean, current: IPQualitySourceCredential, label: string): string | undefined {
  const key = draft.trim()
  if (key !== '') {
    if (key.includes('*') || (current.masked_summary !== '' && key === current.masked_summary)) throw new Error(`${label} Key 不能使用掩码。`)
    return key
  }
  return clear && current.configured ? '' : undefined
}

// GeoLite 账号 ID 与 License Key 成对写入：任一填写则两者都必须填写并一起替换；清除时两者同时为空字符串；
// 都留空即保留。掩码永远不作为凭据回传。
function maxmindUpdate(f: SettingsIPQualityForm, current: IPQualitySourceCredential): { maxmind_account_id: string, maxmind_license_key: string } | undefined {
  const accountId = f.maxmindAccountId.trim()
  const licenseKey = f.maxmindLicenseKey.trim()
  if (accountId === '' && licenseKey === '') {
    return f.maxmindClear && current.configured ? { maxmind_account_id: '', maxmind_license_key: '' } : undefined
  }
  if (accountId === '' || licenseKey === '') throw new Error('GeoLite 账号 ID 与 License Key 需同时填写。')
  for (const value of [accountId, licenseKey]) {
    if (value.includes('*') || (current.masked_summary !== '' && value === current.masked_summary)) throw new Error('GeoLite 凭据不能使用掩码。')
  }
  return { maxmind_account_id: accountId, maxmind_license_key: licenseKey }
}

function buildIPQualitySettings(f: SettingsFormState, cur: SettingsRecord): IPQualitySettingsUpdateInput {
  const frequencySeconds = parsePositiveInteger(f.ipQuality.frequencySeconds, 'IP 质量采集周期')
  if (frequencySeconds < 60) throw new Error('IP 质量采集周期必须至少为 60 秒。')
  const staleAfterSeconds = parsePositiveInteger(f.ipQuality.staleAfterSeconds, 'IP 质量过期窗口')
  if (staleAfterSeconds < frequencySeconds) throw new Error('IP 质量过期窗口必须大于或等于采集周期。')
  const timeoutSeconds = parsePositiveInteger(f.ipQuality.timeoutSeconds, 'IP 质量请求超时')
  if (timeoutSeconds > 300) throw new Error('IP 质量请求超时必须不超过 300 秒。')

  const update: IPQualitySettingsUpdateInput = {
    enabled: f.ipQuality.enabled,
    frequency_seconds: frequencySeconds,
    stale_after_seconds: staleAfterSeconds,
    timeout_seconds: timeoutSeconds,
    services: parseCommaList(f.ipQuality.servicesText, 'IP 质量采集服务集合'),
    mail_enabled: f.ipQuality.mailEnabled,
  }
  const sources = cur.ip_quality_settings.sources
  const ipapiKey = credentialUpdate(f.ipQuality.ipapiKey, f.ipQuality.ipapiClear, sources.ipapi_is, 'ipapi.is')
  const abuseipdbKey = credentialUpdate(f.ipQuality.abuseipdbKey, f.ipQuality.abuseipdbClear, sources.abuseipdb, 'AbuseIPDB')
  const maxmind = maxmindUpdate(f.ipQuality, sources.maxmind)
  if (ipapiKey !== undefined || abuseipdbKey !== undefined || maxmind !== undefined) {
    update.sources = {
      ...(ipapiKey !== undefined ? { ipapi_is_key: ipapiKey } : {}),
      ...(abuseipdbKey !== undefined ? { abuseipdb_key: abuseipdbKey } : {}),
      ...(maxmind ?? {}),
    }
  }
  return update
}

export function buildUpdateInput(form: SettingsFormState, cur: SettingsRecord): SettingsUpdateInput {
  const telegram = buildTelegramUpdate(form, cur)
  const feishu: FeishuSettingsInput = { enabled: form.feishuEnabled }
  const feishuWebhookUrl = form.feishuWebhookUrl.trim()
  if (feishuWebhookUrl !== '') {
    feishu.webhook_url = feishuWebhookUrl
  }

  const incidentDefaults = buildIncidentDefaults(form, deploymentSweepSeconds(cur))
  const triggers = buildTriggersUpdate(form.triggers, cur.incident_defaults.triggers)
  const compiled = compileOverrideRules({
    monitoring: form.monitoringInstanceLabelOverrides,
    targetTypes: form.targetTypeOverrides,
    targetLabels: form.targetLabelOverrides,
    globalIncident: incidentDefaults,
  })
  if (compiled.errors.length > 0) {
    throw new Error(compiled.errors[0]?.message ?? '覆盖规则无效。')
  }
  const update: SettingsUpdateInput = {
    feishu,
    host_sample_frequency_tier: form.hostSampleFrequencyTier,
    probe_frequency_defaults: { tcp: form.probeFrequencyDefaults.tcp, http: form.probeFrequencyDefaults.http, tls: form.probeFrequencyDefaults.tls },
    incident_defaults: triggers ? { ...incidentDefaults, triggers } : incidentDefaults,
    override_rules: compiled.rules,
    retention_policy: buildRetentionPolicy(form.retentionPolicy, cur.retention_policy),
    ip_quality_settings: buildIPQualitySettings(form, cur),
  }
  if (telegram) update.telegram = telegram
  if (sweepModeChanged(form, cur)) update.incident_sweep_mode = form.incidentSweepMode
  return update
}

function rebaseRecord<T extends Record<string, string | boolean>>(submitted: T, live: T, response: T): T {
  const next = { ...response }
  for (const key of Object.keys(submitted) as (keyof T)[]) {
    if (live[key] !== submitted[key]) next[key] = live[key]
  }
  return next
}

function rebaseAtomic<T>(submitted: T, live: T, response: T): T {
  return JSON.stringify(live) === JSON.stringify(submitted) ? response : live
}

export function rebaseSettingsForm(submitted: SettingsFormState, live: SettingsFormState, response: SettingsFormState): SettingsFormState {
  const tokenEdited = live.telegramBotToken !== submitted.telegramBotToken
  const telegramEdited = tokenEdited
    || live.telegramMode !== submitted.telegramMode
    || live.telegramChatId !== submitted.telegramChatId
  const sweepEdited = live.incidentSweepMode !== submitted.incidentSweepMode
    || live.incidentDefaults.sweepIntervalSeconds !== submitted.incidentDefaults.sweepIntervalSeconds
  const incidentDefaults = rebaseRecord(submitted.incidentDefaults, live.incidentDefaults, response.incidentDefaults)
  incidentDefaults.sweepIntervalSeconds = sweepEdited
    ? live.incidentDefaults.sweepIntervalSeconds
    : response.incidentDefaults.sweepIntervalSeconds
  return {
    telegramBotToken: tokenEdited ? live.telegramBotToken : '',
    telegramChatId: telegramEdited ? live.telegramChatId : response.telegramChatId,
    telegramMode: telegramEdited ? live.telegramMode : response.telegramMode,
    incidentSweepMode: sweepEdited ? live.incidentSweepMode : response.incidentSweepMode,
    feishuEnabled: live.feishuEnabled === submitted.feishuEnabled ? response.feishuEnabled : live.feishuEnabled,
    feishuWebhookPresent: live.feishuWebhookPresent === submitted.feishuWebhookPresent ? response.feishuWebhookPresent : live.feishuWebhookPresent,
    feishuWebhookUrl: live.feishuWebhookUrl !== submitted.feishuWebhookUrl ? live.feishuWebhookUrl : '',
    hostSampleFrequencyTier: live.hostSampleFrequencyTier === submitted.hostSampleFrequencyTier ? response.hostSampleFrequencyTier : live.hostSampleFrequencyTier,
    probeFrequencyDefaults: rebaseRecord(submitted.probeFrequencyDefaults, live.probeFrequencyDefaults, response.probeFrequencyDefaults),
    incidentDefaults,
    triggers: submitted.triggers && live.triggers && response.triggers
      ? rebaseRecord(submitted.triggers, live.triggers, response.triggers)
      : response.triggers,
    monitoringInstanceLabelOverrides: rebaseAtomic(submitted.monitoringInstanceLabelOverrides, live.monitoringInstanceLabelOverrides, response.monitoringInstanceLabelOverrides),
    targetTypeOverrides: rebaseAtomic(submitted.targetTypeOverrides, live.targetTypeOverrides, response.targetTypeOverrides),
    targetLabelOverrides: rebaseAtomic(submitted.targetLabelOverrides, live.targetLabelOverrides, response.targetLabelOverrides),
    retentionPolicy: rebaseRecord(submitted.retentionPolicy, live.retentionPolicy, response.retentionPolicy),
    ipQuality: rebaseRecord(submitted.ipQuality, live.ipQuality, response.ipQuality),
  }
}
