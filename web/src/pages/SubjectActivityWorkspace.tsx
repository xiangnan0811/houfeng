import { visualAttrs } from '../ui/visualAttrs'
import { useMemo, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'

import { Button } from '../components/atoms'
import { SUBJECT_KIND_LABELS, SOURCE_KIND_LABELS, SOURCE_STATE_LABELS, timelineChannel, type TimelineChannel } from '../components/timelineChannel'
import { capabilityFlagsForSession } from '../lib/auth-client'
import { useAuth } from '../lib/auth-context'
import type { SubjectActivityItem, SubjectActivityView } from '../lib/types'
import { withReturnVPSNavigationState, withReturnVPSQuery, validateReturnVPSId } from './monitoring-detail/monitoringDetailHelpers'
import {
  parseSubjectActivityRoute,
  subjectActivityCursorFromSearchParams,
  subjectActivityFiltersFromSearchParams,
  subjectActivityParamsFromState,
  subjectNewRecordHref,
  type SubjectActivityFilters as ActivityFilters,
} from './records/activity/activityQueryState'
import { SubjectActivityFilters } from './records/activity/SubjectActivityFilters'
import { SubjectLocalNavigation } from './records/activity/SubjectLocalNavigation'
import { useSubjectActivity } from './records/activity/useSubjectActivity'
import { presentGeneratedEvidenceTitle } from './records/evidence/evidencePresentation'
import { SubjectEvidenceWall } from './records/evidence/SubjectEvidenceWall'
import { cx, Icon, Notice, PageHead, Panel, State } from '../ui'
import { dayLabel } from './records/recordSearchPresentation'
import { useRecordTitles, type RecordTitle } from './records/useRecordTitles'
import './records/evidence/SubjectWorkspace.css'

type Props = {
  view: SubjectActivityView
}

const pad2 = (n: number) => String(n).padStart(2, '0')

function dayKey(iso: string): string {
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return '未知日期'
  const d = new Date(ms)
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

function clockText(iso: string): string {
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return '—'
  const d = new Date(ms)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function itemHref(item: SubjectActivityItem, channel: TimelineChannel): string | null {
  if (channel === 'system') return null
  const recordId = item.record_id?.trim()
  const revisionId = item.revision_id?.trim()
  const evidenceId = item.evidence_snapshot_id?.trim()
    || item.subjects.find((s) => s.identity.evidence_snapshot_id)?.identity.evidence_snapshot_id
  if (channel === 'evidence' && evidenceId) return `/evidence/${encodeURIComponent(evidenceId)}`
  if (channel === 'human' && recordId && revisionId) return `/records/${encodeURIComponent(recordId)}/revisions/${encodeURIComponent(revisionId)}`
  if (channel === 'human' && recordId) return `/records/${encodeURIComponent(recordId)}`
  return null
}

function itemSecondary(item: SubjectActivityItem, channel: TimelineChannel): string {
  const parts: string[] = []
  if (channel === 'evidence') {
    const id = item.subjects.find((s) => s.identity.coverage || s.identity.bucket || s.identity.quality)?.identity
    if (id?.coverage) parts.push(`覆盖 ${id.coverage}`)
    if (id?.bucket) parts.push(`桶 ${id.bucket}`)
    if (id?.quality) parts.push(id.quality)
  }
  const summary = item.presentation.summary?.trim()
  if (summary && !parts.includes(summary)) parts.push(summary)
  const srcLabel = SOURCE_KIND_LABELS[item.source_kind]
  if (srcLabel && parts.length === 0) parts.push(srcLabel)
  return parts.join(' · ')
}

type DayRow =
  | { kind: 'single'; item: SubjectActivityItem }
  | { kind: 'folded'; key: string; head: SubjectActivityItem; rest: SubjectActivityItem[] }

/** 连续同记录的三条以上动态：首条展开，后续合并为“这条记录又有 N 次更新”，点开展开。 */
function groupAndFoldByDay(items: readonly SubjectActivityItem[], enableFold: boolean): Array<{ day: string; rows: DayRow[] }> {
  const days: Array<{ day: string; items: SubjectActivityItem[] }> = []
  for (const item of items) {
    const day = dayKey(item.event_at)
    const last = days[days.length - 1]
    if (last && last.day === day) last.items.push(item)
    else days.push({ day, items: [item] })
  }

  return days.map(({ day, items: dayItems }) => {
    if (!enableFold) {
      return { day, rows: dayItems.map((item) => ({ kind: 'single' as const, item })) }
    }
    const rows: DayRow[] = []
    let i = 0
    while (i < dayItems.length) {
      const start = dayItems[i]!
      const recId = start.record_id?.trim()
      if (!recId) {
        rows.push({ kind: 'single', item: start })
        i += 1
        continue
      }
      let j = i + 1
      while (j < dayItems.length && dayItems[j]!.record_id?.trim() === recId) j += 1
      const runLen = j - i
      if (runLen >= 3) {
        rows.push({
          kind: 'folded',
          key: `${day}:${recId}:${start.activity_id}`,
          head: start,
          rest: dayItems.slice(i + 1, j),
        })
      } else {
        for (let k = i; k < j; k += 1) rows.push({ kind: 'single', item: dayItems[k]! })
      }
      i = j
    }
    return { day, rows }
  })
}

function DayHeading({ rows, fallback }: { rows: readonly DayRow[]; fallback: string }) {
  const first = rows[0]
  const at = first ? (first.kind === 'single' ? first.item : first.head).event_at : ''
  if (!Number.isFinite(Date.parse(at))) return <header className="ev-spine-day__head">{fallback}</header>
  const [day, rest] = dayLabel(at)
  return <header className="ev-spine-day__head">{day}<span>{rest}</span></header>
}

function SpineItemRow({
  item,
  linkState,
  titleOf,
  lead = 'event',
}: {
  item: SubjectActivityItem
  linkState: unknown
  titleOf: (recordId: string) => RecordTitle
  /** What the first line names: the thing that happened, or the record it happened to. */
  lead?: 'event' | 'record'
}) {
  const channel = timelineChannel(item)
  const href = itemHref(item, channel)
  const event = channel === 'evidence'
    ? presentGeneratedEvidenceTitle(item.presentation.title || '证据捕获')
    : (item.presentation.title || '动态更新')
  const recordId = channel === 'human' ? item.record_id?.trim() : undefined
  const known = recordId ? titleOf(recordId) : undefined
  // Unreadable records keep the plain event wording.
  const record = known?.state === 'ready' && known.title !== event ? known.title : null
  const title = record && lead === 'record' ? record : event
  const sub = [record ? (lead === 'record' ? event : record) : null, itemSecondary(item, channel)].filter(Boolean).join(' · ')

  const content = (
    <>
      <time className="ev-spine-time mono">{clockText(item.event_at)}</time>
      <span
        className={cx('ev-mark', `is-${channel}`)}
        title={channel === 'human' ? '人工记录' : channel === 'evidence' ? '证据快照' : '系统事实'}
        aria-hidden="true"
      >
        <i />
      </span>
      <span className="ev-spine-body">
        <span className="ev-spine-title">{item.backfilled ? <span className="ev-spine-replay">回填</span> : null}{title}</span>
        {sub ? <span className="ev-spine-sub">{sub}</span> : null}
      </span>
      {href ? <Icon name="right" size={14} className="ev-spine-arrow" /> : <span />}
    </>
  )

  return (
    <li className="ev-spine-item">
      {href ? (
        <Link to={href} state={linkState} className="ev-spine-row">
          {content}
        </Link>
      ) : (
        <div className="ev-spine-row">{content}</div>
      )}
    </li>
  )
}

/**
 * 主体三页（活动 / 记录 / 证据）：
 * - 顶栏主体名 + 状态，右端新建记录（primary），取消“返回详情”按钮（返回靠面包屑和 Tabs 的“概览”）
 * - Tabs 紧接顶栏，筛选放 Tabs 同一行右端
 * - 活动为 flush Spine 按天分组（圆/方/菱区分来源，连续 ≥3 条同记录动态折叠）
 * - 证据为两列 168px 材料墙（真实微缩图 + 加入比较 + 底部比较栏）
 * - 记录空状态为单行骨架内“还没有记录”+ 新建记录
 */
export function SubjectActivityWorkspace({ view }: Props) {
  const auth = useAuth()
  const { comparison } = capabilityFlagsForSession(auth)
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const [expandedFolds, setExpandedFolds] = useState<ReadonlySet<string>>(new Set())

  const route = useMemo(() => parseSubjectActivityRoute(location.pathname), [location.pathname])
  const filters = useMemo(() => subjectActivityFiltersFromSearchParams(searchParams), [searchParams])
  const cursor = useMemo(() => subjectActivityCursorFromSearchParams(searchParams), [searchParams])

  const subject = route ?? { kind: 'vps' as const, sourceId: '', view, basePath: '' }
  const { state, commands } = useSubjectActivity({
    kind: subject.kind,
    sourceId: subject.sourceId,
    view,
    filters,
    ...(cursor ? { cursor } : {}),
  })

  const dayGroups = useMemo(
    () => groupAndFoldByDay(state.items, view === 'activity'),
    [state.items, view],
  )
  const recordIds = useMemo(() => state.items.flatMap((item) => timelineChannel(item) === 'human' && item.record_id?.trim() ? [item.record_id.trim()] : []), [state.items])
  const { titleOf } = useRecordTitles(recordIds)

  if (!route || route.view !== view) {
    return (
      <div className="hf-page ev-page">
        <PageHead title="主体工作区" />
        <Panel>
          <div className="ev-state-row" role="alert">
            <span>仅支持 VPS、监控实例与入口探测的活动 / 记录 / 证据路由。</span>
            <Link className="btn sm secondary" to="/records">返回运维记录</Link>
          </div>
        </Panel>
      </div>
    )
  }

  const navigationState = route.kind === 'target' ? undefined : location.state
  const returnVPSId = validateReturnVPSId(searchParams.get('return_vps'))
  const activitySearch = (next: ActivityFilters) => {
    const params = subjectActivityParamsFromState(next)
    if (returnVPSId) params.set('return_vps', returnVPSId)
    return params
  }
  const writeFilters = (next: ActivityFilters) => {
    setSearchParams(activitySearch(next), { replace: true, state: navigationState })
  }

  // 所有主体均提供「概览」Tab 返回主体详情，不再额外放「返回详情」按钮
  const overviewHref = withReturnVPSQuery(route.basePath, returnVPSId)
  const newRecordHref = subjectNewRecordHref(route)
  const newRecordState = route.kind === 'target' ? undefined : withReturnVPSNavigationState(location.state, returnVPSId)
  const filterSearch = activitySearch(filters).toString()
  const navSearch = filterSearch ? `?${filterSearch}` : ''

  const subjectName = state.subject?.identity.display_name?.trim() || route.sourceId
  const degradedSources = state.sourceStatuses.filter((s) => s.state !== 'ready')
  const hasFilters = Object.keys(filters).length > 0

  return (
    <div className="hf-page ev-page">
      <PageHead
        title={subjectName}
        meta={
          <>
            <span>{SUBJECT_KIND_LABELS[route.kind]}</span>
            {state.subject?.status === 'tombstoned' ? <State tone="critical">已删除主体</State> : null}
            {state.subject?.identity.hostname ? <span className="mono hf-dim">{state.subject.identity.hostname}</span> : null}
          </>
        }
        actions={
          <>
            {state.freshness?.new_items_available ? (
              <Button variant="secondary" size="md" onClick={() => commands.refresh()}>
                有新动态，刷新
              </Button>
            ) : null}
            {view === 'evidence' && comparison ? (
              <Link className="btn md secondary" to="/records/compare" state={navigationState}>横向比较</Link>
            ) : null}
            <Link className="btn md primary" to={newRecordHref} state={newRecordState}>
              新建记录
            </Link>
          </>
        }
      />

      {/* Tabs directly under PageHead, with 3 FilterSelects aligned right on the SAME row */}
      <div className="ev-nav-row">
        <SubjectLocalNavigation
          subject={route}
          activeView={view}
          overviewHref={overviewHref}
          search={navSearch}
        />
        <div className="ev-filters">
          <SubjectActivityFilters
            value={filters}
            onChange={writeFilters}
            disabled={state.status === 'loading'}
            view={view}
          />
        </div>
      </div>

      {degradedSources.length > 0 ? (
        <Notice tone="alert">
          部分来源暂不可用，时间线可能不完整（{degradedSources.map((s) => `${SOURCE_KIND_LABELS[s.source_kind] ?? s.source_kind}：${SOURCE_STATE_LABELS[s.state] ?? s.state}`).join('、')}）。
        </Notice>
      ) : null}

      {state.status === 'loading' && state.items.length === 0 ? (
        <Panel><div className="ev-state-row" role="status">正在加载{view === 'evidence' ? '证据' : view === 'records' ? '记录' : '活动'}…</div></Panel>
      ) : null}

      {state.status === 'unavailable' ? (
        <Panel>
          <div className="ev-state-row" role="alert">
            <span>{state.errorMessage || '投影暂不可用'}</span>
            <Button size="sm" variant="secondary" onClick={() => commands.refresh()}>重试</Button>
          </div>
        </Panel>
      ) : null}

      {state.status === 'error' ? (
        state.items.length === 0 ? (
          <Panel>
            <div className="ev-state-row" role="alert">
              <span>{state.errorMessage || '加载失败'}</span>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => {
                  setSearchParams(activitySearch(filters), { replace: true, state: navigationState })
                  if (!cursor) commands.refresh()
                }}
              >
                重置分页并重试
              </Button>
            </div>
          </Panel>
        ) : (
          <Notice
            tone="critical"
            action={
              <Button
                size="sm"
                variant="secondary"
                onClick={() => {
                  setSearchParams(activitySearch(filters), { replace: true, state: navigationState })
                  if (!cursor) commands.refresh()
                }}
              >
                重置分页并重试
              </Button>
            }
          >
            <span role="alert">
              {state.errorMessage || '加载更多失败'}
              {state.errorCode ? <code className="mono hf-dim" {...visualAttrs({ marginLeft: 8 })}>{state.errorCode}</code> : null}
            </span>
          </Notice>
        )
      ) : null}

      {state.status === 'empty' ? (
        <Panel>
          <div className="ev-state-row" role="status">
            <span>
              {view === 'records'
                ? (hasFilters ? '当前筛选下没有匹配的记录。' : '还没有记录')
                : view === 'evidence'
                  ? (hasFilters ? '当前筛选下没有匹配的证据。' : '还没有采集到证据快照。')
                  : (hasFilters ? '当前筛选下没有匹配的活动。' : '还没有与该主体相关的活动。')}
            </span>
            {hasFilters ? (
              <Button size="sm" variant="secondary" onClick={() => writeFilters({})}>清除筛选</Button>
            ) : view === 'records' ? (
              <Link className="btn sm primary" to={newRecordHref} state={newRecordState}>新建记录</Link>
            ) : null}
          </div>
        </Panel>
      ) : null}

      {state.status === 'ready' || (state.status === 'error' && state.items.length > 0) ? (
        view === 'evidence' ? (
          <>
            <SubjectEvidenceWall items={state.items} canCompare={comparison} linkState={navigationState} />
            {state.nextCursor ? (
              <div className="ev-more-row">
                <Button size="sm" variant="secondary" disabled={state.loadingMore} onClick={() => commands.append()}>
                  {state.loadingMore ? '加载中…' : '加载更多'}
                </Button>
              </div>
            ) : null}
          </>
        ) : (
          <Panel flush aria-label={view === 'records' ? '主体记录时间线' : '主体活动时间线'}>
            {dayGroups.map((group) => (
              <section key={group.day} className="ev-spine-day">
                <DayHeading rows={group.rows} fallback={group.day} />
                <ol className="ev-spine-list">
                  {group.rows.map((row) => {
                    if (row.kind === 'single') {
                      return <SpineItemRow key={row.item.activity_id} item={row.item} linkState={navigationState} titleOf={titleOf} lead={view === 'records' ? 'record' : 'event'} />
                    }
                    const open = expandedFolds.has(row.key)
                    return (
                      <li key={row.key} className="ev-spine-item">
                        <ol className="ev-spine-list">
                          <SpineItemRow item={row.head} linkState={navigationState} titleOf={titleOf} lead={view === 'records' ? 'record' : 'event'} />
                          {open ? (
                            row.rest.map((sub) => (
                              <SpineItemRow key={sub.activity_id} item={sub} linkState={navigationState} titleOf={titleOf} lead={view === 'records' ? 'record' : 'event'} />
                            ))
                          ) : (
                            <li className="ev-spine-item">
                              <button
                                type="button"
                                className="ev-spine-fold"
                                onClick={() => setExpandedFolds((curr) => new Set([...curr, row.key]))}
                              >
                                <span />
                                <span className="ev-spine-fold__dots" aria-hidden="true" />
                                <span>这条记录又有 {row.rest.length} 次更新</span>
                                <Icon name="down" size={13} className="ev-spine-arrow" />
                              </button>
                            </li>
                          )}
                        </ol>
                      </li>
                    )
                  })}
                </ol>
              </section>
            ))}
            {state.nextCursor ? (
              <div className="ev-more-row">
                <Button size="sm" variant="secondary" disabled={state.loadingMore} onClick={() => commands.append()}>
                  {state.loadingMore ? '加载中…' : '加载更多'}
                </Button>
              </div>
            ) : null}
          </Panel>
        )
      ) : null}
    </div>
  )
}
