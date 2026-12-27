import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, useState } from 'react'

import type { SubscriptionRecord, VPSAssetRecord, VPSTimeline } from '../../lib/types'
import { archiveClosingSubscriptions, archiveDayLabel, archiveServiceSpanLabel, subscriptionMonthlySummary } from './archivePageHelpers'
import { cx, Icon, Readout, type IconName } from '../../ui'

type Props = {
  vps: VPSAssetRecord
  timeline: VPSTimeline | null
  subscriptions: readonly SubscriptionRecord[]
  subscriptionsLoading: boolean
  subscriptionsError: string | null
}

type ArchMark = {
  key: string
  at: number
  title: string
  detail?: string | undefined
  time: string
  icon: IconName
  /** Where its words sit, in % of the axis; null when they would run into the previous ones. */
  label: number | null
}

function parseMs(value?: string | null): number | null {
  if (!value) return null
  const trimmed = value.trim()
  if (!trimmed) return null
  const ms = /^\d{4}-\d{2}-\d{2}$/.test(trimmed) ? Date.parse(`${trimmed}T00:00:00`) : Date.parse(trimmed)
  return Number.isFinite(ms) ? ms : null
}

/** Narrowest the axis gets on a desktop window; label room is judged against it. */
const AXIS_WIDTH = 590

export function ArchiveLifeline({
  vps,
  timeline,
  subscriptions,
  subscriptionsLoading,
  subscriptionsError,
}: Props) {
  const [nowMs] = useState(Date.now)
  const model = useMemo(() => {
    const subStarts = subscriptions.map((s) => parseMs(s.started_at)).filter((v): v is number => v != null)
    const startMs = subStarts.length ? Math.min(...subStarts) : (parseMs(vps.created_at) ?? nowMs - 30 * 86_400_000)
    const startIso = new Date(startMs).toISOString()
    const archivedMs = parseMs(vps.archived_at)
    const endMs = archivedMs ?? parseMs(vps.updated_at) ?? nowMs
    const endIso = new Date(endMs).toISOString()

    const check = vps.auto_renew_check ?? 'unchecked'
    const hasRiskTail = Boolean(archivedMs && (check === 'unchecked' || check === 'enabled' || subscriptions.some((s) => s.status === 'active')))
    const endAt = hasRiskTail ? 82 : 94
    const span = Math.max(86_400_000, endMs - startMs)
    const pos = (ms: number) => Math.max(4, Math.min(endAt - 3, 4 + ((ms - startMs) / span) * (endAt - 7)))

    const rawMarks: Array<{ ms: number; title: string; detail?: string | undefined; icon: IconName }> = []
    if (timeline) {
      for (const p of timeline.price_histories) {
        const ms = parseMs(p.changed_at || p.created_at)
        if (ms) rawMarks.push({ ms, title: '价格变更', icon: 'card' })
      }
      for (const s of timeline.spec_snapshots) {
        const ms = parseMs(s.captured_at || s.created_at)
        if (ms) rawMarks.push({ ms, title: s.product_name || '规格变更', icon: 'disk' })
      }
      for (const d of timeline.renewal_decisions) {
        const ms = parseMs(d.decided_at || d.created_at)
        if (ms) rawMarks.push({ ms, title: '续费决策', detail: d.reason || undefined, icon: 'scale' })
      }
      for (const log of timeline.experience_logs) {
        const ms = parseMs(log.occurred_at || log.created_at)
        if (ms) rawMarks.push({ ms, title: log.summary, icon: 'book' })
      }
    }
    rawMarks.sort((a, b) => a.ms - b.ms)

    const marks: ArchMark[] = []
    let labelledTo = 0
    for (const item of rawMarks) {
      if (item.ms < startMs || item.ms > endMs) continue
      const at = pos(item.ms)
      const prev = marks.at(-1)
      if (prev && Math.abs(at - prev.at) < 4) continue
      const width = Math.min(168, 30 + [...item.title].reduce((sum, char) => sum + (char > '\u00ff' ? 11 : 6.4), 0)) / AXIS_WIDTH * 100
      const centre = Math.max(width / 2, Math.min(101 - width / 2, at))
      const label = centre - width / 2 > labelledTo + 1 ? centre : null
      if (label != null) labelledTo = centre + width / 2
      marks.push({
        label,
        key: `${item.ms}-${item.title}`,
        at,
        title: item.title,
        detail: item.detail,
        time: archiveDayLabel(new Date(item.ms).toISOString()),
        icon: item.icon,
      })
    }

    const serviceDays = Math.max(0, Math.round((endMs - startMs) / 86_400_000))
    const spanLabel = archiveServiceSpanLabel(startIso, endIso)
    const closing = archiveClosingSubscriptions([...subscriptions], vps.archived_at)
    const monthlyText = subscriptionsLoading && subscriptions.length === 0
      ? '读取中…'
      : subscriptionsError && subscriptions.length === 0
        ? '加载失败'
        : subscriptionMonthlySummary(closing, '无订阅')
    const latestSub = [...subscriptions].sort((a, b) => (parseMs(b.renew_at || b.started_at) ?? 0) - (parseMs(a.renew_at || a.started_at) ?? 0))[0]

    return {
      startIso,
      endIso,
      archivedMs,
      hasRiskTail,
      endAt,
      marks: marks.slice(0, 6),
      serviceDays,
      spanLabel,
      monthlyText,
      latestSub,
    }
  }, [vps, timeline, subscriptions, subscriptionsLoading, subscriptionsError, nowMs])

  return (
    <section className="hf-panel is-flush ar-life" aria-label="归档服役生命线">
      <div className="ar-life__end">
        <span>服役</span>
        <Readout size="l" value={model.serviceDays} unit="天" />
        <span className="mono">{archiveDayLabel(model.startIso)} 起租</span>
      </div>

      <div className="ar-life__axis">
        <div className="ar-life__track" {...visualAttrs({ left: '4%', width: `${model.endAt - 4}%` })} />
        {model.hasRiskTail ? (
          <div className="ar-life__risk" {...visualAttrs({ left: `${model.endAt}%`, right: '4%' })} title="自动续费尚未确认关闭">
            <span>待核对</span>
          </div>
        ) : null}

        {/* Start dot */}
        <span className="ar-life__node is-start" {...visualAttrs({ left: '4%' })} title={`起租 ${archiveDayLabel(model.startIso)}`}>
          <i />
          <em>起租</em>
        </span>

        {/* Intermediate change marks */}
        {model.marks.map((m) => m.label != null ? (
          <span key={`label-${m.key}`} className="ar-life__mark-lbl" {...visualAttrs({ left: `${m.label}%` })} title={m.title}>
            <Icon name={m.icon} size={11} />
            <span>{m.title}</span>
          </span>
        ) : null)}
        {model.marks.map((m) => (
          <span
            key={m.key}
            className="ar-life__mark"
            {...visualAttrs({ left: `${m.at}%` })}
            title={`${m.time} · ${m.title}${m.detail ? `：${m.detail}` : ''}`}
          >
            <i />
          </span>
        ))}

        {/* Archive end dot */}
        <span
          className={cx('ar-life__node is-end', !model.archivedMs && 'is-unknown')}
          {...visualAttrs({ left: `${model.endAt}%` })}
          title={model.archivedMs ? `归档于 ${archiveDayLabel(model.endIso)}` : '未记录归档日期'}
        >
          <i />
          <em>{model.archivedMs ? `归档 ${archiveDayLabel(model.endIso).slice(5)}` : '未记录'}</em>
        </span>

        {/* Latest bill caption below the axis */}
        <div className="ar-life__bill">
          {model.latestSub ? (
            <>
              <span>最后一笔账单：{model.latestSub.display_name || '订阅'}</span>
              <span className="mono">
                {archiveDayLabel(model.latestSub.started_at)} → {archiveDayLabel(model.latestSub.renew_at)}
              </span>
              {model.latestSub.status === 'active' ? <strong className="ar-head-warn">仍为生效状态</strong> : null}
            </>
          ) : (
            <span>无历史订阅账单记录</span>
          )}
        </div>
      </div>

      <div className="ar-life__end is-right">
        <span>末期月费</span>
        <Readout size="m" value={model.monthlyText} />
        <span>
          {subscriptions.length > 0 ? `${subscriptions.length} 笔账单` : '无账单'}
          {model.spanLabel ? ` · ${model.spanLabel}` : ''}
        </span>
      </div>
    </section>
  )
}
