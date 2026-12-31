import { visualAttrs } from '../../ui/visualAttrs'
import { type PointerEvent, useState } from 'react'

import { SegmentedControl } from '../../components/atoms'
import type { ConfigSource, IncidentSweepMode } from '../../lib/types'
import { Panel } from '../../ui'
import { UnitInput } from './parts'
import { durationText, sourceLabel, wholeNumber } from './settingsText'
import type { SettingsIncidentDefaultsForm } from './types'

type Form = SettingsIncidentDefaultsForm
type Key = keyof Form
type Level = '关注' | '告警' | '严重'
type Metric = { name: string; load?: boolean; levels: { level: Level; key: Key }[] }

const three = (name: string, prefix: string): Metric => ({
  name,
  levels: [['关注', 'WarningPct'], ['告警', 'AlertPct'], ['严重', 'CriticalPct']].map(([level, suffix]) => ({ level: level as Level, key: `${prefix}${suffix}` as Key })),
})
const METRICS: Metric[] = [
  three('CPU', 'cpu'), three('内存', 'mem'), three('磁盘', 'disk'), three('Inode', 'inode'),
  { name: 'IOWait', levels: [{ level: '关注', key: 'iowaitWarningPct' }, { level: '严重', key: 'iowaitCriticalPct' }] },
  { name: 'Load5', load: true, levels: [{ level: '关注', key: 'load5Warning' }, { level: '严重', key: 'load5Critical' }] },
]
const LEVELS: Level[] = ['关注', '告警', '严重']
const TONE: Record<Level, string> = { 关注: 'notice', 告警: 'alert', 严重: 'critical' }

export function OutageSection({ value, sweepMode, sweepSource, deploymentSeconds, onChange, onSweepModeChange }: {
  value: Form
  sweepMode: IncidentSweepMode
  sweepSource: ConfigSource
  deploymentSeconds: number
  onChange: (patch: Partial<Form>) => void
  onSweepModeChange: (mode: IncidentSweepMode) => void
}) {
  const period = wholeNumber(value.heartbeatIntervalSeconds)
  const count = wholeNumber(value.staleThresholdIntervals)
  const base = period && count ? period * count : null
  const inherited = sweepMode === 'inherit'
  const marks = [
    { at: 0, tone: 'ok', time: '0', label: '最后一次可信心跳' },
    { at: 1, tone: 'notice', time: base && durationText(base), label: '判定失联 · 关注' },
    { at: 2, tone: 'alert', time: base && durationText(base * 2), label: '升级为告警' },
    { at: 4, tone: 'critical', time: base && durationText(base * 4), label: '升级为严重' },
  ]
  return (
    <Panel id="st-outage" title="失联判定" meta="连续 3 次实时心跳后恢复，回填的心跳不算">
      <div className="st-equation">
        <label><span>计算周期</span><UnitInput unit="秒" aria-label="失联计算周期秒数" invalid={!period} value={value.heartbeatIntervalSeconds} onChange={(e) => onChange({ heartbeatIntervalSeconds: e.target.value })} /></label>
        <i aria-hidden="true">×</i>
        <label><span>未收到心跳</span><UnitInput unit="次" aria-label="失联判定阈值" invalid={!count} value={value.staleThresholdIntervals} onChange={(e) => onChange({ staleThresholdIntervals: e.target.value })} /></label>
        <i aria-hidden="true">=</i>
        <output><b>{base ? durationText(base) : '—'}</b>后判定失联</output>
      </div>
      <ol className="st-outage" aria-label="失联升级时间">
        {marks.map((mark) => (
          <li key={mark.at} className={`tone-${mark.tone}`} {...visualAttrs({ left: `${mark.at * 21}%` })}><b>{mark.time ?? '—'}</b><span>{mark.label}</span></li>
        ))}
      </ol>
      <div className="st-sweep">
        <span className="st-sweep__name">扫描间隔<small>多久检查一次全部主机</small></span>
        <SegmentedControl
          label="扫描间隔配置方式"
          value={sweepMode}
          onChange={onSweepModeChange}
          items={[{ value: 'inherit', label: '继承部署' }, { value: 'override', label: '页面覆盖' }]}
        />
        <UnitInput
          unit="秒"
          aria-label="扫描间隔秒数"
          readOnly={inherited}
          value={inherited ? String(deploymentSeconds) : value.sweepIntervalSeconds}
          onChange={(e) => { if (!inherited) onChange({ sweepIntervalSeconds: e.target.value }) }}
        />
        <span className="st-dim">当前来源：{sourceLabel(sweepSource)}</span>
      </div>
    </Panel>
  )
}

function ThresholdTrack({ metric, values, onSet }: { metric: Metric; values: number[]; onSet: (key: Key, value: string) => void }) {
  // 拖动期间固定刻度，避免 Load5 上限随读数变化时分界在指针下跳动。
  const [drag, setDrag] = useState<{ index: number; scale: number } | null>(null)
  const last = values.at(-1) ?? 0
  const scale = drag?.scale ?? (metric.load ? Math.max(8, Math.ceil(last * 1.4)) : 100)
  const step = metric.load ? 0.5 : 1
  const position = (value: number) => Math.min(100, Math.max(0, value / scale * 100))

  function valueAt(event: PointerEvent<HTMLDivElement>, max: number) {
    const box = event.currentTarget.getBoundingClientRect()
    return Math.min(1, Math.max(0, (event.clientX - box.left) / box.width)) * max
  }
  function place(event: PointerEvent<HTMLDivElement>, active: { index: number; scale: number }) {
    const low = (values[active.index - 1] ?? 0) + step
    const high = active.index + 1 < values.length ? values[active.index + 1]! - step : active.scale
    if (high < low) return
    const next = Math.min(high, Math.max(low, Math.round(valueAt(event, active.scale) / step) * step))
    onSet(metric.levels[active.index]!.key, String(next))
  }
  function start(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return
    const at = valueAt(event, scale)
    const index = values.reduce((best, value, i) => (Math.abs(value - at) < Math.abs(values[best]! - at) ? i : best), 0)
    const active = { index, scale }
    setDrag(active)
    event.currentTarget.setPointerCapture(event.pointerId)
    place(event, active)
  }
  // 鼠标可以直接拖动分界；键盘和读屏使用右侧的数字框。
  return (
    <div className="st-track" aria-hidden="true" onPointerDown={start} onPointerMove={(event) => { if (drag) place(event, drag) }} onPointerUp={() => setDrag(null)} onPointerCancel={() => setDrag(null)}>
      {values.map((value, index) => (
        <span key={metric.levels[index]!.key} className={`st-track__zone tone-${TONE[metric.levels[index]!.level]}`} {...visualAttrs({ left: `${position(value)}%`, right: `${100 - (index + 1 < values.length ? position(values[index + 1]!) : 100)}%` })} />
      ))}
      {values.map((value, index) => (
        <span key={metric.levels[index]!.key} className={`st-track__knob tone-${TONE[metric.levels[index]!.level]}`} {...visualAttrs({ left: `${position(value)}%` })} />
      ))}
    </div>
  )
}

export function ThresholdSection({ value, iowaitFloor, onChange }: {
  value: Form
  /** 触发条件里的 IOWait 附加关注值；低于这里的关注值时会先触发。 */
  iowaitFloor: number | null
  onChange: (patch: Partial<Form>) => void
}) {
  const iowaitWarning = wholeNumber(value.iowaitWarningPct)
  return (
    <Panel id="st-thresholds" title="资源阈值" meta="拖动分界，或直接填写数值">
      <div className="st-thresholds">
        <div className="st-thresholds__row st-thresholds__head">
          <span /><span />{LEVELS.map((level) => <span key={level} className={`tone-${TONE[level]}`}>{level}</span>)}
        </div>
        {METRICS.map((metric) => {
          const numbers = metric.levels.map(({ key }) => Number(value[key]))
          const valid = numbers.every((n) => Number.isFinite(n) && n > 0 && (metric.load || (Number.isInteger(n) && n <= 100)))
          const ordered = valid && numbers.every((n, i) => i === 0 || n > numbers[i - 1]!)
          return (
            <div className="st-thresholds__row" key={metric.name}>
              <b>{metric.name}</b>
              {ordered
                ? <ThresholdTrack metric={metric} values={numbers} onSet={(key, next) => onChange({ [key]: next })} />
                : <span className="st-thresholds__error">{valid ? `须满足 ${metric.levels.map((item) => item.level).join(' < ')}` : metric.load ? '须为正数' : '须为 1–100 的整数'}</span>}
              {LEVELS.map((level) => {
                const field = metric.levels.find((item) => item.level === level)
                return field ? (
                  <UnitInput
                    key={level}
                    unit={metric.load ? '' : '%'}
                    inputMode={metric.load ? 'decimal' : 'numeric'}
                    aria-label={`${metric.name} ${level}阈值`}
                    invalid={!ordered}
                    value={value[field.key] as string}
                    onChange={(e) => onChange({ [field.key]: e.target.value })}
                  />
                ) : <span key={level} className="st-thresholds__none">—</span>
              })}
            </div>
          )
        })}
      </div>
      {iowaitFloor && iowaitWarning && iowaitFloor < iowaitWarning ? <p className="st-foot">IOWait 达到 {iowaitFloor}% 就会关注，来自下方“触发条件”中的附加条件。</p> : null}
    </Panel>
  )
}
