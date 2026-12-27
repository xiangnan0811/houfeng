import { useMemo, useRef, useState } from 'react'

import { Button } from '../../components/atoms'
import { STATE_CHANGE_EVENT_TYPE_LABELS, type StateChangeEventRecord } from '../../lib/types'
import { cx, Icon, State, type Tone } from '../../ui'
import { EventsStreamPagination } from './EventsStreamPagination'
import { PAGE_SIZE } from './eventsPageConstants'

type EventsStreamSectionProps = {
  events: StateChangeEventRecord[]
  allEvents: readonly StateChangeEventRecord[]
  exhausted: boolean
  loadingMore: boolean
  loadMoreError?: string | null
  hasActiveFilters: boolean
  page: number
  nameMap: Map<string, string>
  onPageChange: (page: number) => void
  onLoadMore: () => void
  onClearFilters: () => void
  onSelectEvent: (event: StateChangeEventRecord, durationText: string | null) => void
}

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const pad2 = (n: number) => String(n).padStart(2, '0')
const THIRTY_MIN_MS = 30 * 60 * 1000

function dayKey(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return 'unknown'
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

function dayHeading(key: string, nowMs: number): string {
  if (key === 'unknown') return '未知日期'
  const [y, m, d] = key.split('-').map(Number)
  const date = new Date(y!, (m! - 1), d!)
  const now = new Date(nowMs)
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const targetStart = new Date(y!, m! - 1, d!).getTime()
  const diffDays = Math.round((todayStart - targetStart) / 86_400_000)
  const prefix = diffDays === 0 ? '今天 ' : diffDays === 1 ? '昨天 ' : ''
  const yearPrefix = y !== now.getFullYear() ? `${y} 年 ` : ''
  return `${prefix}${yearPrefix}${m} 月 ${d} 日 ${WEEKDAYS[date.getDay()]}`
}

function formatRowClock(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '—'
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function formatFullTitle(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

function formatDurationMs(ms: number): string {
  const mins = Math.round(ms / 60_000)
  if (mins < 1) return '不足 1 分钟'
  if (mins < 60) return `${mins} 分钟`
  const hours = Math.floor(mins / 60)
  const rem = mins % 60
  if (hours < 24) return rem ? `${hours} 小时 ${rem} 分` : `${hours} 小时`
  const days = Math.floor(hours / 24)
  const remH = hours % 24
  return remH ? `${days} 天 ${remH} 小时` : `${days} 天`
}

function isMaintenanceEvent(evt: StateChangeEventRecord): boolean {
  return evt.event_type.includes('maintenance')
}

function isAnomalyEvent(evt: StateChangeEventRecord): boolean {
  return evt.event_type === 'incident_started' || evt.event_type === 'incident_escalated'
}

function eventTone(evt: StateChangeEventRecord): Tone {
  if (evt.event_type === 'incident_recovered') return 'ok'
  if (isMaintenanceEvent(evt)) return 'maintenance'
  if (evt.severity === '严重') return 'critical'
  if (evt.severity === '告警') return 'alert'
  if (evt.severity === '关注') return 'notice'
  return 'idle'
}

function eventKey(evt: StateChangeEventRecord): string {
  return evt.event_id ?? `${evt.created_at}-${evt.incident_id}-${evt.event_type}-${evt.object_id}`
}

function scrollStreamIntoView(node: HTMLElement | null) {
  if (!node || typeof node.scrollIntoView !== 'function') return
  const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  node.scrollIntoView({ block: 'start', behavior: reduced ? 'auto' : 'smooth' })
}

export function EventsStreamSection({
  events,
  allEvents,
  exhausted,
  loadingMore,
  loadMoreError = null,
  hasActiveFilters,
  page,
  nameMap,
  onPageChange,
  onLoadMore,
  onClearFilters,
  onSelectEvent,
}: EventsStreamSectionProps) {
  const listRef = useRef<HTMLDivElement>(null)
  const [nowMs] = useState(() => Date.now())
  const totalPages = Math.max(1, Math.ceil(events.length / PAGE_SIZE))
  const currentPage = Math.min(page, totalPages)
  const startIdx = (currentPage - 1) * PAGE_SIZE
  const displayEvents = events.slice(startIdx, startIdx + PAGE_SIZE)

  // Map incident_id -> earliest started timestamp so recovery rows display duration.
  const incidentStartMap = useMemo(() => {
    const map = new Map<string, number>()
    for (const evt of allEvents) {
      if (!evt.incident_id || !isAnomalyEvent(evt)) continue
      const t = Date.parse(evt.created_at)
      if (!Number.isFinite(t)) continue
      const prev = map.get(evt.incident_id)
      if (prev === undefined || t < prev) map.set(evt.incident_id, t)
    }
    return map
  }, [allEvents])

  const dayGroups = useMemo(() => {
    const groups: Array<{ key: string; items: StateChangeEventRecord[] }> = []
    for (const evt of displayEvents) {
      const k = dayKey(evt.created_at)
      const last = groups.at(-1)
      if (last && last.key === k) last.items.push(evt)
      else groups.push({ key: k, items: [evt] })
    }
    return groups
  }, [displayEvents])

  function goToPage(nextPage: number) {
    if (nextPage === currentPage) return
    onPageChange(nextPage)
    scrollStreamIntoView(listRef.current)
  }

  if (events.length === 0) {
    if (!exhausted) {
      return (
        <div className="ev-empty" role="status">
          <span>{loadMoreError || '当前已加载区间没有匹配事件，仍有更早事件未载入。'}</span>
          <div className="hf-row">
            <Button variant="secondary" size="sm" disabled={loadingMore} onClick={onLoadMore}>
              {loadingMore ? '正在加载后续…' : '加载后续'}
            </Button>
            {hasActiveFilters ? (
              <Button variant="ghost" size="sm" onClick={onClearFilters}>清空筛选</Button>
            ) : null}
          </div>
        </div>
      )
    }
    return (
      <div className="ev-empty" role="status">
        <span>{hasActiveFilters ? '当前筛选条件下没有匹配的事件。' : '还没有状态变更事件。'}</span>
        {hasActiveFilters ? (
          <Button variant="secondary" size="sm" onClick={onClearFilters}>清空筛选</Button>
        ) : null}
      </div>
    )
  }

  return (
    <div ref={listRef} className="ev-stream">
      {dayGroups.map((group) => {
        // Visually link consecutive recovery -> escalated -> started events for the same incident within 30 minutes
        const pairedTop = new Set<number>()
        const pairedMid = new Set<number>()
        const pairedBottom = new Set<number>()
        for (let i = 0; i < group.items.length - 1; i++) {
          const upper = group.items[i]!
          if (upper.event_type !== 'incident_recovered') continue
          const recTime = Date.parse(upper.created_at)
          let j = i + 1
          while (j < group.items.length) {
            const candidate = group.items[j]!
            const sameObj = candidate.object_id === upper.object_id
            const sameInc = !upper.incident_id || !candidate.incident_id || upper.incident_id === candidate.incident_id
            const diff = recTime - Date.parse(candidate.created_at)
            if (isAnomalyEvent(candidate) && sameObj && sameInc && Number.isFinite(diff) && diff >= 0 && diff <= THIRTY_MIN_MS) {
              j++
            } else {
              break
            }
          }
          if (j > i + 1) {
            pairedTop.add(i)
            for (let k = i + 1; k < j - 1; k++) pairedMid.add(k)
            pairedBottom.add(j - 1)
            i = j - 1
          }
        }

        return (
          <section key={group.key} className="ev-day" aria-label={dayHeading(group.key, nowMs)}>
            <header className="ev-day__head">
              <span>{dayHeading(group.key, nowMs)}</span>
              <span className="ev-day__count mono">{group.items.length}</span>
            </header>
            <ol className="ev-list">
              {group.items.map((evt, idx) => {
                const tone = eventTone(evt)
                const objName = nameMap.get(evt.object_id) || evt.object_id
                const isRec = evt.event_type === 'incident_recovered'
                const isMaint = isMaintenanceEvent(evt)
                const isAnom = isAnomalyEvent(evt)
                const startMs = isRec && evt.incident_id ? incidentStartMap.get(evt.incident_id) : undefined
                const recMs = Date.parse(evt.created_at)
                const durationMs = startMs !== undefined && Number.isFinite(recMs) && recMs >= startMs ? recMs - startMs : null
                const durationText = durationMs != null ? `持续 ${formatDurationMs(durationMs)}` : null
                const summary = evt.summary || (STATE_CHANGE_EVENT_TYPE_LABELS[evt.event_type] ?? evt.event_type)
                const pairTop = pairedTop.has(idx)
                const pairMid = pairedMid.has(idx)
                const pairBottom = pairedBottom.has(idx)

                return (
                  <li
                    key={eventKey(evt)}
                    className={cx('ev-row', pairTop && 'is-pair-top', pairMid && 'is-pair-mid', pairBottom && 'is-pair-bottom')}
                    data-tone={tone}
                  >
                    <button
                      type="button"
                      className="ev-row__btn"
                      onClick={() => onSelectEvent(evt, durationText)}
                    >
                      <time className="ev-row__time mono" dateTime={evt.created_at} title={formatFullTitle(evt.created_at)}>
                        {formatRowClock(evt.created_at)}
                      </time>

                      <span className="ev-row__mark" aria-hidden="true">
                        {isMaint ? (
                          <Icon name="wrench" size={13} />
                        ) : isRec ? (
                          <i className="ev-dot is-solid" />
                        ) : isAnom ? (
                          <i className="ev-dot is-hollow" />
                        ) : (
                          <i className="ev-dot is-muted" />
                        )}
                      </span>

                      <span className="ev-row__main">
                        <span className="ev-row__summary hf-clip">{summary}</span>
                        <span className="ev-row__obj hf-clip">{objName}</span>
                      </span>

                      <span className="ev-row__state">
                        {isAnom && evt.severity ? (
                          <State tone={tone} mark="dot">{evt.severity}</State>
                        ) : isRec ? (
                          <State tone="ok" mark="dot">已恢复</State>
                        ) : isMaint ? (
                          <span className="ev-row__tag">维护</span>
                        ) : null}
                      </span>

                      <span className="ev-row__dur">
                        {durationText ? <span className="hf-dim">{durationText}</span> : null}
                      </span>

                      <Icon name="right" size={14} className="ev-row__chev" />
                    </button>
                  </li>
                )
              })}
            </ol>
          </section>
        )
      })}

      <div className="ev-pager-wrap">
        <EventsStreamPagination
          page={currentPage}
          total={events.length}
          exhausted={exhausted}
          loadingMore={loadingMore}
          loadMoreError={loadMoreError}
          onPageChange={goToPage}
          onLoadMore={onLoadMore}
        />
      </div>
    </div>
  )
}
