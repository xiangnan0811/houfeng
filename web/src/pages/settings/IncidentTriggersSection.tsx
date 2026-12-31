import { type ReactNode, useRef } from 'react'

import { Toggle } from '../../components/atoms'
import { Panel } from '../../ui'
import {
  buildTriggersForm,
  DEFAULT_INCIDENT_TRIGGERS,
  TRIGGER_FIELDS,
  type TriggerGroup,
  triggerIssues,
  triggerNumber,
  triggersCustomized,
} from './incidentTriggersModel'
import { UnitInput } from './parts'
import { wholeNumber } from './settingsText'
import type { SettingsTriggersForm, TriggerNumberPath } from './types'

type LevelRow = {
  name: string
  note: string
  unit: string
  /** 依次为关注、告警、严重。 */
  cells: readonly [TriggerNumberPath | null, TriggerNumberPath | null, TriggerNumberPath | null]
  control?: ReactNode
}
type TrendField = { path: TriggerNumberPath; name: string; unit: string }

const LEVELS = [['关注', 'tone-notice'], ['告警', 'tone-alert'], ['严重', 'tone-critical']] as const

const PROBE_ROWS: LevelRow[] = [
  { name: '连续失败', note: 'TCP 的严重次数单独设置', unit: '次', cells: ['probe_failure.warning_count', 'probe_failure.alert_count', 'probe_failure.critical_count'] },
  { name: 'TCP 连续失败', note: '关注和告警次数同上', unit: '次', cells: [null, null, 'probe_failure.tcp_critical_count'] },
  { name: 'TCP 多个执行实例失败', note: '连续失败达到关注次数的执行实例数', unit: '个', cells: [null, null, 'probe_failure.tcp_critical_executor_count'] },
  { name: 'HTTP 多个探测项失败', note: '连续失败达到关注次数的探测项数', unit: '项', cells: [null, null, 'probe_failure.http_critical_item_count'] },
]
const TLS_ROWS: LevelRow[] = [
  { name: '剩余天数', note: '不多于所填天数时触发', unit: '天', cells: ['tls_expiry.warning_days', 'tls_expiry.alert_days', 'tls_expiry.critical_days'] },
]
const HOST_TREND_FIELDS: TrendField[][] = [
  [{ path: 'host_trend.ratio', name: '基线倍数', unit: '倍' }, { path: 'host_trend.alert_metric_count', name: '告警所需指标数', unit: '项' }],
  [{ path: 'host_trend.load5_floor', name: 'Load5 最低值', unit: '' }, { path: 'host_trend.load5_delta', name: 'Load5 增幅', unit: '' }],
  [{ path: 'host_trend.iowait_floor_pct', name: 'IOWait 最低值', unit: '%' }, { path: 'host_trend.iowait_delta_pct', name: 'IOWait 增幅', unit: '百分点' }],
  [{ path: 'host_trend.steal_floor_pct', name: 'Steal 最低值', unit: '%' }, { path: 'host_trend.steal_delta_pct', name: 'Steal 增幅', unit: '百分点' }],
]
const LATENCY_TREND_FIELDS: TrendField[][] = [
  [{ path: 'latency_trend.ratio', name: '基线倍数', unit: '倍' }],
  [{ path: 'latency_trend.delta_ms', name: '延迟增幅', unit: 'ms' }, { path: 'latency_trend.floor_ms', name: '延迟绝对值', unit: 'ms' }],
  [{ path: 'latency_trend.alert_item_count', name: '告警所需探测项数', unit: '项' }, { path: 'latency_trend.alert_executor_count', name: '告警所需执行实例数', unit: '个' }],
]

export function IncidentTriggersSection({ value, iowaitWarning, onChange }: {
  /** null：当前 Center 的响应没有这组设置。 */
  value: SettingsTriggersForm | null
  /** 资源阈值里的 IOWait 关注值，用于说明两个条件叠加后的实际效果。 */
  iowaitWarning: string
  onChange: (patch: Partial<SettingsTriggersForm>) => void
}) {
  const groups = useRef<HTMLDivElement>(null)
  if (!value) {
    return (
      <Panel id="st-triggers" title="触发条件">
        <p className="st-foot">当前 Center 未提供这组设置，按内置默认值判定。</p>
      </Panel>
    )
  }

  const form = value
  const issues = triggerIssues(form)
  function groupErrors(group: TriggerGroup) {
    return (
      <div aria-live="polite">
        {issues.map((issue, index) => issue.group === group && (
          <p className="st-msg st-msg--error" id={`st-trigger-error-${index}`} key={issue.message}>{issue.message}</p>
        ))}
      </div>
    )
  }
  const customized = triggersCustomized(form)
  const swapEnabled = form['resource.swap_enabled']
  const floor = triggerNumber(form, 'resource.iowait_notice_floor_pct')
  const warning = wholeNumber(iowaitWarning)
  const resourceRows: LevelRow[] = [
    {
      name: 'Swap',
      note: swapEnabled ? '使用率超过阈值时触发' : '已停用，阈值保留，重新启用后继续使用',
      unit: '%',
      cells: ['resource.swap_warning_pct', null, null],
      control: <Toggle label="启用 Swap 触发条件" checked={swapEnabled} onChange={(checked) => onChange({ 'resource.swap_enabled': checked })} />,
    },
    {
      name: 'IOWait 附加条件',
      note: floor && warning
        ? `与资源阈值的 IOWait 关注（${warning}%）满足任一即触发，目前达到 ${Math.min(floor, warning)}% 就会关注`
        : '与资源阈值的 IOWait 关注满足任一即触发',
      unit: '%',
      cells: ['resource.iowait_notice_floor_pct', null, null],
    },
    { name: 'Steal', note: '告警按 30 分钟平均值判定', unit: '%', cells: ['resource.steal_warning_pct', 'resource.steal_alert_pct', null] },
    { name: '可用内存', note: '30 分钟平均内存使用率达到严重阈值，且窗口内最低可用内存不高于此值，才判为严重', unit: 'MiB', cells: [null, null, 'resource.mem_critical_available_mib'] },
  ]

  function input(path: TriggerNumberPath, unit: string, wide = false) {
    const { label, rule } = TRIGGER_FIELDS[path]
    const errors = issues.flatMap((issue, index) => issue.paths.includes(path) ? [`st-trigger-error-${index}`] : [])
    const unitId = `st-trigger-unit-${path}`
    return (
      <>
        <UnitInput
          unit={unit}
          wide={wide}
          inputMode={rule.integer ? 'numeric' : 'decimal'}
          aria-label={label}
          aria-describedby={(unit ? [unitId, ...errors] : errors).join(' ') || undefined}
          invalid={errors.length > 0}
          value={form[path]}
          onChange={(event) => onChange({ [path]: event.target.value })}
        />
        {unit && <span hidden id={unitId}>单位为{unit === '%' ? '百分比' : unit}</span>}
      </>
    )
  }

  function levelGroup(group: TriggerGroup, title: string, note: string, rows: LevelRow[]) {
    return (
      <section className="st-triggers__group" aria-label={title}>
        <div className="st-triggers__row st-triggers__head">
          <div><h3>{title}</h3>{note}</div>
          {LEVELS.map(([level, tone]) => <span key={level} className={tone}>{level}</span>)}
        </div>
        {rows.map((row) => (
          <div className="st-triggers__row" key={row.name}>
            <div className="st-switch"><div><b>{row.name}</b><small>{row.note}</small></div>{row.control}</div>
            {row.cells.map((path, index) => (
              <span key={LEVELS[index]![0]}>
                {path ? <><span aria-hidden="true" className="st-triggers__level">{LEVELS[index]![0]}</span>{input(path, row.unit)}</> : <span className="st-triggers__none" aria-hidden="true">—</span>}
              </span>
            ))}
          </div>
        ))}
        {groupErrors(group)}
      </section>
    )
  }

  function trendGroup(group: TriggerGroup, title: string, note: string, columns: TrendField[][]) {
    return (
      <section className="st-triggers__group" aria-label={title}>
        <div className="st-triggers__head"><h3>{title}</h3>{note}</div>
        <div className="st-triggers__fields">
          {columns.map((fields) => (
            <div className="st-triggers__pair" key={fields[0]!.path}>
              {fields.map(({ path, name, unit }) => <label className="st-field" key={path}><span>{name}</span>{input(path, unit, true)}</label>)}
            </div>
          ))}
        </div>
        {groupErrors(group)}
      </section>
    )
  }

  return (
    <Panel
      id="st-triggers"
      title="触发条件"
      meta="资源阈值之外的判定条件，对全部主机和目标生效"
      action={<button type="button" className="btn sm secondary" disabled={!customized} onClick={() => {
        onChange(buildTriggersForm(DEFAULT_INCIDENT_TRIGGERS)!)
        groups.current?.querySelector<HTMLButtonElement>('[role="switch"]')?.focus()
      }}>恢复默认触发条件</button>}
    >
      <p className={customized ? 'st-msg st-msg--notice' : 'st-dim st-triggers__compat'}>
        {customized ? '当前填写的是自定义值。' : ''}保存自定义值后，旧版 Center 无法读取这份设置，不能直接切换回旧版。恢复默认触发条件并保存可解除这项限制。升级和协调恢复无需先恢复默认。
      </p>
      <div className="st-triggers__groups" ref={groups}>
        {levelGroup('resource', '资源压力', '除另有说明外，均按 15 分钟平均值判定', resourceRows)}
        {levelGroup('probe_failure', '探测失败', '只统计最近 6 小时的连续失败，取满足条件的最高级别。探测间隔越长，可累计的次数越少。', PROBE_ROWS)}
        {levelGroup('tls_expiry', 'TLS 证书到期', '', TLS_ROWS)}
        {trendGroup('host_trend', '主机趋势劣化', '24 小时均值与前 7 天基线比较，某项指标同时达到倍数、最低值和增幅时关注', HOST_TREND_FIELDS)}
        {trendGroup('latency_trend', '目标延迟趋势', '24 小时均值与前 7 天基线比较，达到倍数，且增幅或绝对值满足其一时关注；探测项数或执行实例数满足其一时告警', LATENCY_TREND_FIELDS)}
      </div>
    </Panel>
  )
}
