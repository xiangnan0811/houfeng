import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'

import { Button } from '../../components/atoms'
import type { SubscriptionRecord, VPSAssetRecord } from '../../lib/types'
import { formatDateTime } from '../../lib/format'
import { vpsLocationLabel } from '../assetPageUtils'
import { archiveClosingSubscriptions, archiveDayLabel, subscriptionMonthlySummary } from './archivePageHelpers'
import { cx, Icon, Notice, Panel, SearchField, State, Views } from '../../ui'
import { classifyArchiveCloseout, LOADING_FOLLOWUPS, type FollowupLoadState } from './archiveCloseoutModel'

type ArchiveView = 'all' | 'pending' | 'closed'

type ArchiveVPSWorkspaceProps = {
  vpsRows: VPSAssetRecord[]
  subscriptionsState: {
    loading: boolean
    error: string | null
    data: SubscriptionRecord[]
  }
  followupsByVps: ReadonlyMap<string, FollowupLoadState>
  onRetryFollowup: (vpsId: string) => void
  onRetrySubscriptions: () => void
}

function parseDayMs(value?: string | null): number | null {
  if (!value) return null
  const trimmed = value.trim()
  if (!trimmed) return null
  const ms = /^\d{4}-\d{2}-\d{2}$/.test(trimmed) ? Date.parse(`${trimmed}T00:00:00`) : Date.parse(trimmed)
  return Number.isFinite(ms) ? ms : null
}

function quarterTicks(startMs: number, endMs: number): Array<{ at: number; label: string }> {
  const span = Math.max(1, endMs - startMs)
  const start = new Date(startMs)
  const cur = new Date(start.getFullYear(), Math.floor(start.getMonth() / 3) * 3, 1)
  if (cur.getTime() < startMs) cur.setMonth(cur.getMonth() + 3)

  const raw: Array<{ at: number; label: string }> = []
  let guard = 0
  while (cur.getTime() < endMs - span * 0.08 && guard++ < 40) {
    const at = ((cur.getTime() - startMs) / span) * 100
    if (at >= 9) {
      const q = Math.floor(cur.getMonth() / 3) + 1
      const yr = String(cur.getFullYear()).slice(-2)
      raw.push({ at, label: `${yr} Q${q}` })
    }
    cur.setMonth(cur.getMonth() + 3)
  }
  const step = raw.length > 7 ? 2 : 1
  return raw.filter((_, i) => i % step === 0)
}

export function ArchiveVPSWorkspace({
  vpsRows,
  subscriptionsState,
  followupsByVps,
  onRetryFollowup,
  onRetrySubscriptions,
}: ArchiveVPSWorkspaceProps) {
  const [view, setView] = useState<ArchiveView>('all')
  const [query, setQuery] = useState('')

  const subsByVps = useMemo(() => {
    const map = new Map<string, SubscriptionRecord[]>()
    for (const s of subscriptionsState.data) {
      const list = map.get(s.vps_id) ?? []
      list.push(s)
      map.set(s.vps_id, list)
    }
    return map
  }, [subscriptionsState.data])

  const [nowMs] = useState(Date.now)

  const enriched = useMemo(() => {
    return vpsRows.map((vps) => {
      const subs = subsByVps.get(vps.vps_id) ?? []
      const followupState = followupsByVps.get(vps.vps_id) ?? LOADING_FOLLOWUPS
      const subStarts = subs.map((s) => parseDayMs(s.started_at)).filter((v): v is number => v != null)
      const startMs = subStarts.length ? Math.min(...subStarts) : (parseDayMs(vps.created_at) ?? nowMs - 365 * 86_400_000)
      const endMs = parseDayMs(vps.archived_at)
      const status = classifyArchiveCloseout(vps, subs, followupState, !subscriptionsState.loading && !subscriptionsState.error)
      const closing = archiveClosingSubscriptions(subs, vps.archived_at)
      const costText = subscriptionsState.loading && subs.length === 0
        ? '加载中…'
        : subscriptionsState.error && subs.length === 0
          ? '未加载'
          : closing.length > 0
            ? subscriptionMonthlySummary(closing, '—')
            : '—'
      return { vps, subs, startMs, endMs, status, costText }
    })
  }, [vpsRows, subsByVps, followupsByVps, subscriptionsState.loading, subscriptionsState.error, nowMs])

  const counts = useMemo(() => {
    let pending = 0
    let closed = 0
    let failed = 0
    for (const row of enriched) {
      if (row.status.bucket === 'pending') pending++
      else if (row.status.bucket === 'closed') closed++
      if (row.status.canRetryFollowups) failed++
    }
    return { all: enriched.length, pending, closed, failed }
  }, [enriched])

  const filtered = useMemo(() => {
    const kw = query.trim().toLowerCase()
    return enriched.filter((row) => {
      if (view === 'pending' && row.status.bucket !== 'pending') return false
      if (view === 'closed' && row.status.bucket !== 'closed') return false
      if (!kw) return true
      const hay = [
        row.vps.display_name,
        row.vps.provider_name,
        row.vps.city,
        row.vps.region,
        row.vps.country,
        row.vps.product_name,
        ...(row.vps.usage_tags ?? []),
        row.vps.vps_id,
      ].join(' ').toLowerCase()
      return hay.includes(kw)
    })
  }, [enriched, view, query])

  const axis = useMemo(() => {
    const starts = enriched.map((r) => r.startMs)
    const minStart = starts.length ? Math.min(...starts) : nowMs - 365 * 86_400_000
    const span = Math.max(86_400_000 * 30, nowMs - minStart)
    const startMs = nowMs - span
    return { startMs, endMs: nowMs, span, ticks: quarterTicks(startMs, nowMs) }
  }, [enriched, nowMs])

  const pct = (ms: number) => Math.max(0, Math.min(100, ((ms - axis.startMs) / axis.span) * 100))

  return (
    <Panel flush className="ar-panel" aria-label="归档服务器服役甘特列表">
      <div className="hf-toolbar">
        <Views<ArchiveView>
          label="归档收尾视图"
          value={view}
          onChange={setView}
          items={[
            { value: 'all', label: '全部', count: counts.all },
            { value: 'pending', label: '待收尾', count: counts.pending, tone: 'alert' },
            { value: 'closed', label: '已收尾', count: counts.closed },
          ]}
        />
        <div className="hf-spring" />
        <SearchField
          label="搜索归档资产"
          placeholder="名称、服务商或地区…"
          value={query}
          onChange={setQuery}
        />
      </div>

      {subscriptionsState.error ? (
        <div className="ar-sub-err">
          <Notice
            tone="alert"
            action={<Button variant="ghost" size="sm" onClick={onRetrySubscriptions}>重试加载订阅</Button>}
          >
            历史订阅加载失败（{subscriptionsState.error}），已保留归档台账。
          </Notice>
        </div>
      ) : null}

      {/* Shared Gantt timeline header */}
      <div className="ar-row ar-row--head" aria-hidden="true">
        <span>归档资产</span>
        <div className="ar-axis">
          <span className="ar-axis__start mono">{archiveDayLabel(new Date(axis.startMs).toISOString()).slice(2, 7)}</span>
          {axis.ticks.map((t) => (
            <span key={t.label} className="ar-axis__tick mono" {...visualAttrs({ left: `${t.at}%` })}>
              {t.label}
            </span>
          ))}
          <span className="ar-axis__end">今天</span>
        </div>
        <span className="ar-col-right">末期月费</span>
        <span>收尾状态</span>
        <span />
      </div>

      {filtered.length === 0 ? (
        <div className="ar-state-row" role="status">
          <span>当前筛选条件下没有匹配的归档资产。</span>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              setView('all')
              setQuery('')
            }}
          >
            重置筛选
          </Button>
        </div>
      ) : (
        <ul className="ar-list" aria-label="归档 VPS 列表">
          {filtered.map(({ vps, startMs, endMs, status, costText }) => {
            const left = pct(startMs)
            const endPos = endMs != null ? pct(endMs) : Math.min(92, Math.max(left + 16, pct(startMs + 365 * 86_400_000)))
            const solidWidth = Math.max(1.5, endPos - left)
            const subtitle = [vps.provider_name || '服务商未记录', vpsLocationLabel(vps)].filter(Boolean).join(' · ')
            const fullArchiveTip = vps.archived_at ? `归档于 ${formatDateTime(vps.archived_at)}` : '未记录归档时间'

            return (
              <li key={vps.vps_id} className="ar-item">
                <div className="ar-row ar-row--link">
                  <Link
                    to={`/archive/${encodeURIComponent(vps.vps_id)}`}
                    className="ar-id ar-row__hit"
                    title={`${vps.display_name} · ID ${vps.vps_id} · ${fullArchiveTip}`}
                  >
                    <strong className="ar-id__name hf-clip">{vps.display_name}</strong>
                    <span className="ar-id__sub hf-clip">{subtitle}</span>
                  </Link>

                  {/* Service span Gantt bar */}
                  <div className="ar-gantt" aria-label={`服役时段 ${archiveDayLabel(new Date(startMs).toISOString())} 至 ${vps.archived_at ? archiveDayLabel(vps.archived_at) : '未记录'}`}>
                    {axis.ticks.map((t) => (
                      <i key={t.label} className="ar-gantt__grid" {...visualAttrs({ left: `${t.at}%` })} />
                    ))}
                    <span
                      className={cx('ar-bar', status.unrecordedEnd && 'is-fade')}
                      {...visualAttrs({ left: `${left}%`, width: `${solidWidth}%` })}
                    />
                    {!status.unrecordedEnd ? (
                      <i className={cx('ar-dot', status.billingRisk && 'is-risk')} {...visualAttrs({ left: `${endPos}%` })} />
                    ) : (
                      <span className="ar-bar-tag is-dim" {...visualAttrs({ left: `${Math.min(82, endPos + 1.2)}%` })}>
                        未记录
                      </span>
                    )}
                    {!status.unrecordedEnd && status.billingRisk ? (
                      <>
                        <span
                          className="ar-risk-tail"
                          {...visualAttrs({ left: `${endPos}%`, width: `${Math.max(0, 100 - endPos)}%` })}
                        />
                        <span
                          className="ar-bar-tag is-warn"
                          {...visualAttrs(endPos > 82 ? { right: 0 } : { left: `${endPos + 1.5}%` })}
                        >
                          待核对
                        </span>
                      </>
                    ) : null}
                  </div>

                  <span className="ar-cost mono ar-col-right">{costText}</span>

                  <span className="ar-status" title={status.followupError}>
                    <State tone={status.tone} mark="dot">{status.label}</State>
                    {status.canRetryFollowups ? (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="ar-retry-btn"
                        aria-label={`重试加载 ${vps.display_name} 待办`}
                        onClick={() => onRetryFollowup(vps.vps_id)}
                      >
                        重试
                      </Button>
                    ) : null}
                  </span>

                  <Icon name="right" size={14} className="ar-chev" />
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </Panel>
  )
}
