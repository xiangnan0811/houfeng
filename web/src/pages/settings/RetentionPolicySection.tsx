import { visualAttrs } from '../../ui/visualAttrs'
import type { ReactNode } from 'react'

import { Panel } from '../../ui'
import { UnitInput } from './parts'
import { wholeNumber } from './settingsText'
import type { SettingsRetentionPolicyForm } from './types'

// 时间轴分段：3 天、30 天、1 年之间按对数展开，最右侧是长期。
const STOPS: [number, number][] = [[3, 20], [30, 46], [365, 76], [3650, 94]]
const TICKS: [number, string][] = [[0, '现在'], [20, '72 小时'], [46, '30 天'], [76, '1 年'], [100, '长期']]

function position(days: number): number {
  if (days <= 3) return days / 3 * 20
  for (let i = 1; i < STOPS.length; i += 1) {
    const [d0, x0] = STOPS[i - 1]!
    const [d1, x1] = STOPS[i]!
    if (days <= d1) return x0 + Math.log(days / d0) / Math.log(d1 / d0) * (x1 - x0)
  }
  return 94
}

function Layer({ name, detail, bars, children }: { name: ReactNode; /** 刻度只供看图；读屏用这句话说明各段边界。 */ detail?: string; bars: { to: number; label: string; level: number; soft?: boolean }[]; children?: ReactNode }) {
  return (
    <div className="st-layer">
      <span className="st-layer__name">{name}{detail ? <span className="visually-hidden">：{detail}</span> : null}</span>
      <span className="st-layer__track">
        {bars.map((bar, index) => {
          const left = bars[index - 1]?.to ?? 0
          return <i key={bar.label} className={['st-layer__bar', bar.soft && 'is-soft', bar.to === 100 && 'is-open'].filter(Boolean).join(' ')} data-level={bar.level} {...visualAttrs({ left: `${left}%`, width: `calc(${bar.to - left}% - 2px)` })}><span>{bar.label}</span></i>
        })}
      </span>
      <span className="st-layer__edit">{children}</span>
    </div>
  )
}

export function RetentionPolicySection({ value, saved, onChange }: {
  value: SettingsRetentionPolicyForm
  /** 已保存的日基线天数：缩短时提示会清理数据。 */
  saved: number
  onChange: (patch: Partial<SettingsRetentionPolicyForm>) => void
}) {
  const raw = wholeNumber(value.rawLayerDays)
  const daily = wholeNumber(value.aggregateLayerDays)
  const live = value.liveHeartbeatDays.trim() === '' ? raw : wholeNumber(value.liveHeartbeatDays)
  const rawValid = raw !== null && raw >= 30 && raw <= 365
  const liveValid = live !== null && (raw === null || live <= raw)
  return (
    <Panel id="st-retention" title="数据保留" meta="越旧的数据汇总得越粗，标准部署按此自动执行">
      <div className="st-retention">
        <div className="st-layer st-layer--axis" aria-hidden="true">
          <span />
          <span className="st-layer__track">{TICKS.map(([at, label]) => <i key={label} {...visualAttrs({ left: `${at}%` })}>{label}</i>)}</span>
          <span />
        </div>
        <Layer name="主机历史" detail="72 小时内保留明细，30 天内每 5 分钟汇总，1 年内每小时汇总，之后每 UTC 日长期保留" bars={[{ to: 20, label: '明细', level: 1 }, { to: 46, label: '每 5 分钟', level: 2 }, { to: 76, label: '每小时', level: 3 }, { to: 100, label: '每 UTC 日', level: 4 }]} />
        <Layer name="心跳历史" detail="72 小时内保留明细，之后每小时汇总并长期保留" bars={[{ to: 20, label: '明细', level: 1 }, { to: 100, label: '每小时', level: 3 }]} />
        <Layer name="事件、审计与业务历史" bars={[{ to: 100, label: '完整保留，含 IP 质量报告', level: 4 }]} />
        <Layer name="探测原始数据" bars={[{ to: position(rawValid ? raw : 30), label: '明细', level: 1 }]}>
          <UnitInput unit="天" aria-label="探测原始层保留天数" invalid={!rawValid} value={value.rawLayerDays} onChange={(e) => onChange({ rawLayerDays: e.target.value })} />
        </Layer>
        <Layer name={<>日基线<small>主机与探测共用</small></>} bars={[{ to: position(daily ?? 365), label: '每日基线', level: 4 }]}>
          <UnitInput unit="天" aria-label="主机和探测日基线保留天数" invalid={!daily} value={value.aggregateLayerDays} onChange={(e) => onChange({ aggregateLayerDays: e.target.value })} />
        </Layer>
        <Layer name={<>实时心跳<small>仅旧部署使用</small></>} bars={[{ to: position(liveValid && live ? live : 30), label: value.liveHeartbeatDays.trim() ? '明细' : '跟随探测原始数据', level: 1, soft: true }]}>
          <UnitInput unit="天" aria-label="旧部署实时心跳保留天数" placeholder="跟随" invalid={!liveValid} value={value.liveHeartbeatDays} onChange={(e) => onChange({ liveHeartbeatDays: e.target.value })} />
        </Layer>
      </div>
      {!rawValid ? <Hint error>探测原始数据须保留 30–365 天。</Hint> : null}
      {!liveValid ? <Hint error>实时心跳天数不能超过探测原始数据。</Hint> : null}
      {daily !== null && daily < saved ? <Hint>日基线从 {saved} 天缩短到 {daily} 天，保存后会同时清理主机和探测的过期基线。</Hint> : null}
      <p className="st-foot">旧部署的主机和心跳明细沿用探测原始数据的天数，恢复和证据所需的心跳不受实时心跳天数影响。</p>
    </Panel>
  )
}

function Hint({ error, children }: { error?: boolean; children: ReactNode }) {
  return <p className={`st-msg st-msg--${error ? 'error' : 'notice'} st-msg--inset`}>{children}</p>
}
