import type { IncidentTriggers, IncidentTriggersPatch } from '../../lib/types'
import type { SettingsTriggersForm, TriggerNumberPath, TriggerPath } from './types'

export type TriggerGroup = keyof IncidentTriggers
export type TriggerIssue = { group: TriggerGroup; paths: readonly TriggerNumberPath[]; message: string }

type Rule = { integer: boolean; accepts: (value: number) => boolean; text: string }
type TriggerValues = Record<TriggerPath, number | boolean>

/** 与 internal/center/settings/incident_triggers.go 的 DefaultIncidentTriggers 一致。 */
export const DEFAULT_INCIDENT_TRIGGERS: IncidentTriggers = {
  resource: { swap_enabled: true, swap_warning_pct: 10, steal_warning_pct: 5, steal_alert_pct: 10, iowait_notice_floor_pct: 10, mem_critical_available_mib: 512 },
  host_trend: { ratio: 1.8, load5_floor: 1.6, load5_delta: 0.6, iowait_floor_pct: 8, iowait_delta_pct: 4, steal_floor_pct: 3, steal_delta_pct: 2, alert_metric_count: 2 },
  probe_failure: { warning_count: 2, alert_count: 3, critical_count: 5, tcp_critical_count: 6, tcp_critical_executor_count: 2, http_critical_item_count: 2 },
  tls_expiry: { warning_days: 30, alert_days: 14, critical_days: 3 },
  latency_trend: { ratio: 1.8, delta_ms: 100, floor_ms: 250, alert_item_count: 2, alert_executor_count: 2 },
}

const INTEGER = /^[1-9]\d*$/
const DECIMAL = /^(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/

const PERCENT: Rule = { integer: true, accepts: (value) => value <= 100, text: '须为 1–100 的整数' }
const COUNT: Rule = { integer: true, accepts: (value) => value <= 2_147_483_647, text: '须为 1–2147483647 的整数' }
const METRICS: Rule = { integer: true, accepts: (value) => value <= 3, text: '须为 1–3 的整数' }
const SHARE: Rule = { integer: false, accepts: (value) => value > 0 && value <= 100, text: '须大于 0 且不超过 100' }
const LOAD: Rule = { integer: false, accepts: (value) => value > 0 && Number.isFinite(value), text: '须为正数' }
const RATIO: Rule = { integer: false, accepts: (value) => value > 1 && Number.isFinite(value), text: '须大于 1' }

export const TRIGGER_FIELDS: Record<TriggerNumberPath, { label: string; rule: Rule }> = {
  'resource.swap_warning_pct': { label: 'Swap 关注阈值', rule: PERCENT },
  'resource.iowait_notice_floor_pct': { label: 'IOWait 附加关注阈值', rule: PERCENT },
  'resource.steal_warning_pct': { label: 'Steal 关注阈值', rule: PERCENT },
  'resource.steal_alert_pct': { label: 'Steal 告警阈值', rule: PERCENT },
  'resource.mem_critical_available_mib': { label: '内存严重的可用内存上限', rule: COUNT },
  'probe_failure.warning_count': { label: '探测连续失败关注次数', rule: COUNT },
  'probe_failure.alert_count': { label: '探测连续失败告警次数', rule: COUNT },
  'probe_failure.critical_count': { label: '探测连续失败严重次数', rule: COUNT },
  'probe_failure.tcp_critical_count': { label: 'TCP 连续失败严重次数', rule: COUNT },
  'probe_failure.tcp_critical_executor_count': { label: 'TCP 严重所需执行实例数', rule: COUNT },
  'probe_failure.http_critical_item_count': { label: 'HTTP 严重所需探测项数', rule: COUNT },
  'tls_expiry.warning_days': { label: 'TLS 到期关注天数', rule: COUNT },
  'tls_expiry.alert_days': { label: 'TLS 到期告警天数', rule: COUNT },
  'tls_expiry.critical_days': { label: 'TLS 到期严重天数', rule: COUNT },
  'host_trend.ratio': { label: '主机趋势基线倍数', rule: RATIO },
  'host_trend.alert_metric_count': { label: '主机趋势告警指标数', rule: METRICS },
  'host_trend.load5_floor': { label: 'Load5 趋势最低值', rule: LOAD },
  'host_trend.load5_delta': { label: 'Load5 趋势增幅', rule: LOAD },
  'host_trend.iowait_floor_pct': { label: 'IOWait 趋势最低值', rule: SHARE },
  'host_trend.iowait_delta_pct': { label: 'IOWait 趋势增幅', rule: SHARE },
  'host_trend.steal_floor_pct': { label: 'Steal 趋势最低值', rule: SHARE },
  'host_trend.steal_delta_pct': { label: 'Steal 趋势增幅', rule: SHARE },
  'latency_trend.ratio': { label: '延迟趋势基线倍数', rule: RATIO },
  'latency_trend.delta_ms': { label: '延迟趋势增幅', rule: COUNT },
  'latency_trend.floor_ms': { label: '延迟趋势绝对值', rule: COUNT },
  'latency_trend.alert_item_count': { label: '延迟趋势告警探测项数', rule: COUNT },
  'latency_trend.alert_executor_count': { label: '延迟趋势告警执行实例数', rule: COUNT },
}
const NUMBER_PATHS = Object.keys(TRIGGER_FIELDS) as TriggerNumberPath[]
const GROUPS: readonly TriggerGroup[] = ['resource', 'probe_failure', 'tls_expiry', 'host_trend', 'latency_trend']

/** 每组 paths 必须从小到大严格递增。 */
const ORDERS: readonly TriggerIssue[] = [
  { group: 'resource', paths: ['resource.steal_warning_pct', 'resource.steal_alert_pct'], message: 'Steal 阈值必须满足 关注 < 告警。' },
  { group: 'probe_failure', paths: ['probe_failure.warning_count', 'probe_failure.alert_count', 'probe_failure.critical_count'], message: '探测连续失败次数必须满足 关注 < 告警 < 严重。' },
  { group: 'probe_failure', paths: ['probe_failure.alert_count', 'probe_failure.tcp_critical_count'], message: 'TCP 连续失败次数必须满足 告警 < 严重。' },
  { group: 'tls_expiry', paths: ['tls_expiry.critical_days', 'tls_expiry.alert_days', 'tls_expiry.warning_days'], message: 'TLS 剩余天数必须满足 关注 > 告警 > 严重。' },
]

function flatten(triggers: IncidentTriggers): TriggerValues {
  return Object.fromEntries(
    Object.entries(triggers).flatMap(([group, leaves]) => (
      Object.entries(leaves as Record<string, number | boolean>).map(([leaf, value]) => [`${group}.${leaf}`, value])
    )),
  ) as TriggerValues
}

const DEFAULTS = flatten(DEFAULT_INCIDENT_TRIGGERS)
const PATHS = Object.keys(DEFAULTS) as TriggerPath[]

/** 旧 Center 的响应没有 triggers，表单为 null：不展示输入，也不回传。 */
export function buildTriggersForm(triggers: IncidentTriggers | undefined): SettingsTriggersForm | null {
  if (!triggers) return null
  const values = flatten(triggers)
  const form: Record<string, string | boolean> = {}
  for (const path of PATHS) form[path] = typeof values[path] === 'boolean' ? values[path] : String(values[path])
  return form as SettingsTriggersForm
}

export function triggerNumber(form: SettingsTriggersForm, path: TriggerNumberPath): number | null {
  const { rule } = TRIGGER_FIELDS[path]
  const text = form[path].trim()
  if (!(rule.integer ? INTEGER : DECIMAL).test(text)) return null
  const value = Number(text)
  return rule.accepts(value) ? value : null
}

/** 按页面分组顺序列出问题，保存时报第一条，页面在各组内就地显示。 */
export function triggerIssues(form: SettingsTriggersForm): TriggerIssue[] {
  return GROUPS.flatMap((group) => {
    const invalid = NUMBER_PATHS
      .filter((path) => path.startsWith(`${group}.`) && triggerNumber(form, path) === null)
      .map((path) => ({ group, paths: [path], message: `${TRIGGER_FIELDS[path].label}${TRIGGER_FIELDS[path].rule.text}。` }))
    const misordered = ORDERS.filter((order) => {
      if (order.group !== group) return false
      const values = order.paths.map((path) => triggerNumber(form, path))
      return !values.includes(null) && values.some((value, index) => index > 0 && value! <= values[index - 1]!)
    })
    return [...invalid, ...misordered]
  })
}

function formValue(form: SettingsTriggersForm, path: TriggerPath): number | boolean | null {
  return path === 'resource.swap_enabled' ? form[path] : triggerNumber(form, path)
}

export function triggersCustomized(form: SettingsTriggersForm): boolean {
  return PATHS.some((path) => formValue(form, path) !== DEFAULTS[path])
}

/**
 * 只发送改动的字段，其余由服务端保留当前值，不覆盖他人同时保存的修改。
 * 改回全部默认值是例外：完整发送默认值，确保服务端清除自定义扩展。
 */
export function buildTriggersUpdate(form: SettingsTriggersForm | null, saved: IncidentTriggers | undefined): IncidentTriggersPatch | undefined {
  if (!form || !saved) return undefined
  const issue = triggerIssues(form)[0]
  if (issue) throw new Error(issue.message)
  const before = flatten(saved)
  const changed = PATHS.filter((path) => formValue(form, path) !== before[path])
  if (changed.length === 0) return undefined
  if (!triggersCustomized(form)) return DEFAULT_INCIDENT_TRIGGERS
  const patch: Record<string, Record<string, number | boolean | null>> = {}
  for (const path of changed) {
    const [group, leaf] = path.split('.') as [string, string]
    patch[group] = { ...patch[group], [leaf]: formValue(form, path) }
  }
  return patch as IncidentTriggersPatch
}
