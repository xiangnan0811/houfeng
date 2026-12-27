import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { cx, Facts, Icon, PageHead, Views, type IconName } from '../ui'

import { PageState } from '../components/PageState'
import { Button } from '../components/atoms'
import { isInteractiveRowTarget } from '../components/atoms/rowInteraction'
import {
  dismissRecordNotification,
  getRecordNotificationTarget,
  listRecordNotifications,
  markRecordNotificationRead,
  markRecordNotificationUnread,
} from '../lib/recordCollaborationApi'
import { ApiError } from '../lib/apiRequest'
import { invalidateRecordNotificationUnreadCount } from '../lib/recordInboxUnreadApi'
import type { RecordNotification, RecordNotificationTarget } from '../lib/types'
import { recordTitleText, useRecordTitles, type RecordTitle } from './records/useRecordTitles'
import {
  Ago, DayHead, Moment, RecordSectionNav, RowSkeleton, SectionTitle,
} from './records/RecordSearchParts'
import { clockOf, fullTime, groupByDay, shortDay, walkRows } from './records/recordSearchPresentation'

type InboxState = 'loading' | 'ready' | 'empty' | 'error' | 'revoked' | 'deleted'

const INBOX_BATCH_LIMIT = 100
const BULK_READ_CONCURRENCY = 6

const eventLabels: Record<RecordNotification['event_kind'], string> = {
  record_owner_changed: '负责人更换',
  record_participant_changed: '参与人更换',
  record_follow_up_due: '跟进到期',
  action_assigned: '行动指派',
  action_completed: '行动完成',
  action_cancelled: '行动取消',
  comment_replied: '评论回复',
  comment_mentioned: '评论提及',
  security_access_revoked: '访问权限收紧',
}

const eventIcons: Record<RecordNotification['event_kind'], IconName> = {
  record_owner_changed: 'user', record_participant_changed: 'user', record_follow_up_due: 'clock',
  action_assigned: 'flag', action_completed: 'ok', action_cancelled: 'x',
  comment_replied: 'message', comment_mentioned: 'message', security_access_revoked: 'lock',
}

const reasonLabels: Record<RecordNotification['reason'], string> = {
  owner: '负责人',
  participant: '参与人',
  assignee: '被指派',
  mention: '被提及',
  reply: '收到回复',
  follower: '关注更新',
  security: '安全提醒',
}

function closedFailureState(error: unknown): Extract<InboxState, 'error' | 'revoked' | 'deleted'> {
  if (error instanceof ApiError && error.status === 410) return 'deleted'
  if (error instanceof ApiError && (error.status === 403 || error.status === 404)) return 'revoked'
  return 'error'
}

export function RecordInboxPage() {
  const [state, setState] = useState<InboxState>('loading')
  const [loadingFollowUp, setLoadingFollowUp] = useState(false)
  const [items, setItems] = useState<RecordNotification[]>([])
  const [busyIds, setBusyIds] = useState<ReadonlySet<string>>(() => new Set())
  const [target, setTarget] = useState<{ notificationId: string; value: RecordNotificationTarget } | null>(null)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [onlyUnread, setOnlyUnread] = useState(false)
  const [batchCapped, setBatchCapped] = useState(false)
  const [bulkMarking, setBulkMarking] = useState(false)
  const recordIds = useMemo(() => items.map((item) => item.record_id), [items])
  const { titleOf, reset: resetTitles } = useRecordTitles(recordIds)
  const mountedRef = useRef(true)
  const itemsRef = useRef<RecordNotification[]>([])
  const listGenerationRef = useRef(0)
  const operationSerialRef = useRef(0)
  const operationTokensRef = useRef(new Map<string, number>())
  // 只读的目标查询令牌：刷新时可整体作废并立即解除对应行的忙碌态；写入令牌不在此列。
  const lookupTokensRef = useRef(new Map<string, number>())
  const inFlightServerWritesRef = useRef(new Set<Promise<unknown>>())
  const targetGenerationRef = useRef(0)
  const manualRefreshGenerationRef = useRef(0)

  function trackServerWrite<T>(promise: Promise<T>): Promise<T> {
    const writes = inFlightServerWritesRef.current
    writes.add(promise)
    const cleanup = () => {
      writes.delete(promise)
    }
    promise.then(cleanup, cleanup)
    return promise
  }

  function commitItems(next: RecordNotification[]) {
    itemsRef.current = next
    setItems(next)
  }

  function failClosed(error: unknown) {
    if (!mountedRef.current) return
    listGenerationRef.current += 1
    targetGenerationRef.current += 1
    operationTokensRef.current.clear()
    lookupTokensRef.current.clear()
    setBusyIds(new Set())
    setBulkMarking(false)
    setBatchCapped(false)
    setLoadingFollowUp(false)
    commitItems([])
    setTarget(null)
    setState(closedFailureState(error))
  }

  async function fetchNotifications(generation: number) {
    try {
      while (inFlightServerWritesRef.current.size > 0) {
        await Promise.allSettled([...inFlightServerWritesRef.current])
        if (!mountedRef.current || listGenerationRef.current !== generation) return
      }
      const response = await listRecordNotifications(INBOX_BATCH_LIMIT)
      if (!mountedRef.current || listGenerationRef.current !== generation) return
      const visible = response.items.filter((item) => item.dismissed_at === null)
      setBatchCapped(response.items.length >= INBOX_BATCH_LIMIT)
      commitItems(visible)
      setLoadingFollowUp(false)
      setState(visible.length === 0 ? 'empty' : 'ready')
    } catch (error: unknown) {
      if (mountedRef.current && listGenerationRef.current === generation) failClosed(error)
    }
  }

  function refreshNotifications() {
    const generation = ++listGenerationRef.current
    targetGenerationRef.current += 1
    manualRefreshGenerationRef.current += 1
    const retiredLookups = [...lookupTokensRef.current]
      .filter(([notificationId, token]) => operationTokensRef.current.get(notificationId) === token)
      .map(([notificationId]) => notificationId)
    lookupTokensRef.current.clear()
    for (const notificationId of retiredLookups) operationTokensRef.current.delete(notificationId)
    if (retiredLookups.length > 0) {
      setBusyIds((current) => {
        const next = new Set(current)
        for (const notificationId of retiredLookups) next.delete(notificationId)
        return next
      })
    }
    setBulkMarking(false)
    setBatchCapped(false)
    setLoadingFollowUp(false)
    commitItems([])
    resetTitles()
    setTarget(null)
    setState('loading')
    void fetchNotifications(generation)
  }

  useEffect(() => {
    const operationTokens = operationTokensRef.current
    const lookupTokens = lookupTokensRef.current
    mountedRef.current = true
    const generation = ++listGenerationRef.current
    void fetchNotifications(generation)
    return () => {
      mountedRef.current = false
      listGenerationRef.current += 1
      targetGenerationRef.current += 1
      manualRefreshGenerationRef.current += 1
      operationTokens.clear()
      lookupTokens.clear()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function beginBusy(notificationId: string): number {
    const token = operationSerialRef.current + 1
    operationSerialRef.current = token
    operationTokensRef.current.set(notificationId, token)
    setBusyIds((current) => new Set(current).add(notificationId))
    return token
  }

  function finishBusy(notificationId: string, token: number) {
    if (!mountedRef.current || operationTokensRef.current.get(notificationId) !== token) return
    operationTokensRef.current.delete(notificationId)
    setBusyIds((current) => {
      const next = new Set(current)
      next.delete(notificationId)
      return next
    })
  }

  function invalidateTargetFor(notificationId: string) {
    setTarget((current) => current?.notificationId === notificationId ? null : current)
  }

  function replaceItem(next: RecordNotification) {
    const updated = itemsRef.current.map((item) => item.notification_id === next.notification_id ? next : item)
    commitItems(updated)
  }

  async function changeReadState(item: RecordNotification) {
    const token = beginBusy(item.notification_id)
    invalidateTargetFor(item.notification_id)
    try {
      const next = await trackServerWrite(
        item.read_at === null
          ? markRecordNotificationRead(item.notification_id)
          : markRecordNotificationUnread(item.notification_id),
      )
      if (!sameNotificationIdentity(item, next)) throw new Error('record_notification_identity_mismatch')
      if (mountedRef.current && operationTokensRef.current.get(item.notification_id) === token) {
        invalidateTargetFor(item.notification_id)
        replaceItem(next)
        invalidateRecordNotificationUnreadCount()
      }
    } catch (error: unknown) {
      if (mountedRef.current && operationTokensRef.current.get(item.notification_id) === token) failClosed(error)
    } finally {
      finishBusy(item.notification_id, token)
    }
  }

  async function dismiss(item: RecordNotification) {
    const token = beginBusy(item.notification_id)
    const dismissListGeneration = listGenerationRef.current
    let followUpGeneration: number | null = null
    invalidateTargetFor(item.notification_id)
    try {
      const next = await trackServerWrite(dismissRecordNotification(item.notification_id))
      if (!sameNotificationIdentity(item, next) || next.dismissed_at === null) {
        throw new Error('record_notification_identity_mismatch')
      }
      if (!mountedRef.current || operationTokensRef.current.get(item.notification_id) !== token) {
        return
      }
      invalidateRecordNotificationUnreadCount()
      if (listGenerationRef.current !== dismissListGeneration) {
        return
      }
      invalidateTargetFor(item.notification_id)
      const remaining = itemsRef.current.filter((candidate) => candidate.notification_id !== item.notification_id)
      commitItems(remaining)
      if (remaining.length === 0) {
        followUpGeneration = ++listGenerationRef.current
        setLoadingFollowUp(true)
        const refreshed = await listRecordNotifications(INBOX_BATCH_LIMIT)
        if (!mountedRef.current || listGenerationRef.current !== followUpGeneration) return
        const visible = refreshed.items.filter((candidate) => candidate.dismissed_at === null)
        setBatchCapped(refreshed.items.length >= INBOX_BATCH_LIMIT)
        commitItems(visible)
        setLoadingFollowUp(false)
        setState(visible.length === 0 ? 'empty' : 'ready')
      }
    } catch (error: unknown) {
      if (followUpGeneration !== null) {
        if (mountedRef.current && listGenerationRef.current === followUpGeneration) failClosed(error)
      } else if (mountedRef.current && operationTokensRef.current.get(item.notification_id) === token) {
        failClosed(error)
      }
    } finally {
      if (followUpGeneration !== null && mountedRef.current && listGenerationRef.current === followUpGeneration) {
        setLoadingFollowUp(false)
      }
      finishBusy(item.notification_id, token)
    }
  }

  async function resolveTarget(item: RecordNotification) {
    const token = beginBusy(item.notification_id)
    lookupTokensRef.current.set(item.notification_id, token)
    const generation = targetGenerationRef.current + 1
    targetGenerationRef.current = generation
    const refreshGeneration = manualRefreshGenerationRef.current
    try {
      const value = await getRecordNotificationTarget(item.notification_id)
      if (value.record_id !== item.record_id || value.subject_kind !== item.subject_kind || value.subject_id !== item.subject_id) {
        throw new Error('record_notification_target_mismatch')
      }
      if (mountedRef.current && targetGenerationRef.current === generation &&
        operationTokensRef.current.get(item.notification_id) === token) {
        setTarget({ notificationId: item.notification_id, value })
      }
    } catch (error: unknown) {
      if (
        mountedRef.current &&
        manualRefreshGenerationRef.current === refreshGeneration &&
        operationTokensRef.current.get(item.notification_id) === token
      ) {
        failClosed(error)
      }
    } finally {
      if (lookupTokensRef.current.get(item.notification_id) === token) lookupTokensRef.current.delete(item.notification_id)
      finishBusy(item.notification_id, token)
    }
  }

  async function markLoadedUnreadRead() {
    if (bulkMarking) return
    const targets = itemsRef.current.filter(
      (item) => item.read_at === null && !operationTokensRef.current.has(item.notification_id),
    )
    if (targets.length === 0) return
    const startGeneration = listGenerationRef.current
    setBulkMarking(true)
    let cursor = 0
    let succeeded = 0

    async function worker() {
      while (cursor < targets.length) {
        if (!mountedRef.current || listGenerationRef.current !== startGeneration) return
        const item = targets[cursor++]!
        if (operationTokensRef.current.has(item.notification_id)) continue
        const token = beginBusy(item.notification_id)
        invalidateTargetFor(item.notification_id)
        try {
          const next = await trackServerWrite(markRecordNotificationRead(item.notification_id))
          if (!sameNotificationIdentity(item, next)) throw new Error('record_notification_identity_mismatch')
          if (mountedRef.current && operationTokensRef.current.get(item.notification_id) === token) {
            invalidateTargetFor(item.notification_id)
            replaceItem(next)
            succeeded += 1
          }
        } catch (error: unknown) {
          if (mountedRef.current && operationTokensRef.current.get(item.notification_id) === token) {
            failClosed(error)
          }
          return
        } finally {
          finishBusy(item.notification_id, token)
        }
      }
    }

    try {
      await Promise.all(
        Array.from({ length: Math.min(BULK_READ_CONCURRENCY, targets.length) }, () => worker()),
      )
    } finally {
      if (succeeded > 0) invalidateRecordNotificationUnreadCount()
      if (mountedRef.current && listGenerationRef.current === startGeneration) setBulkMarking(false)
    }
  }

  const unread = items.filter((item) => item.read_at === null)
  const shown = onlyUnread ? unread : items
  const selected = shown.find((item) => item.notification_id === selectedId) ?? shown[0]
  const listReady = state === 'ready' && !loadingFollowUp

  return (
    <div className="hf-page rs-page">
      <PageHead title={<SectionTitle name="协作通知" />} actions={(
        <>
          {listReady && unread.length > 1 ? (
            <Button
              variant="ghost"
              disabled={bulkMarking || busyIds.size > 0}
              title={batchCapped ? `仅将当前已加载的 ${unread.length} 条未读标为已读` : undefined}
              onClick={() => void markLoadedUnreadRead()}
            >
              <Icon name="check" size={15} />
              {batchCapped ? '本批标为已读' : '全部标为已读'}
            </Button>
          ) : null}
          <Button variant="secondary" disabled={state === 'loading'} onClick={refreshNotifications}><Icon name="refresh" size={14} />刷新</Button>
        </>
      )}><RecordSectionNav /></PageHead>

      <section className="hf-panel is-flush rs-reader" aria-label="协作通知">
        {listReady ? (
          <div className="hf-toolbar">
            <Views label="通知视图" value={onlyUnread ? 'unread' : 'all'} onChange={(next) => setOnlyUnread(next === 'unread')}
              items={[{ value: 'all', label: batchCapped ? '本批全部' : '全部', count: items.length }, { value: 'unread', label: batchCapped ? '本批未读' : '未读', count: unread.length }]} />
            {batchCapped ? <><span className="hf-spring" /><span className="rs-inbox__cap">仅显示最新 {INBOX_BATCH_LIMIT} 条</span></> : null}
          </div>
        ) : null}
        {state === 'loading' || loadingFollowUp ? <RowSkeleton label="正在读取记录通知" /> : null}
        {state === 'empty' && !loadingFollowUp ? <PageState kind="empty" title="当前没有待处理通知" description="新的行动指派、回复或提及会出现在这里。" /> : null}
        {state === 'revoked' ? <PageState kind="empty" title="收件箱访问已撤销" description="当前通知内容已收起。" /> : null}
        {state === 'deleted' ? <PageState kind="empty" title="通知目标已删除" description="关联内容不再可用。" /> : null}
        {state === 'error' ? <PageState kind="error" title="记录通知暂不可用" description="请稍后重试；当前内容未展示。" action={<Button size="sm" variant="secondary" onClick={refreshNotifications}>重试</Button>} /> : null}
        {listReady && !selected ? (
          <PageState
            kind="empty"
            title={batchCapped ? '本批没有未读通知' : '没有未读通知'}
            {...(batchCapped ? { description: `仅检查了当前已加载的最新 ${INBOX_BATCH_LIMIT} 条通知；更早的通知中可能仍有未读。` } : {})}
            action={<Button size="sm" variant="secondary" onClick={() => setOnlyUnread(false)}>{batchCapped ? '查看本批全部' : '查看全部'}</Button>}
          />
        ) : null}

        {listReady && selected ? (
          <div className="rs-split">
            <div className="rs-split__list">
              <div className="rs-list" aria-label="记录通知" role="group" onKeyDown={walkRows}>
                {groupByDay(shown, (item) => item.event_at).map((day) => (
                  <section key={day.key}>
                    <DayHead label={day.label} />
                    <ol>
                      {day.rows.map((item) => {
                        const label = eventLabels[item.event_kind]
                        const busy = busyIds.has(item.notification_id)
                        const isUnread = item.read_at === null
                        const active = item === selected
                        const title = titleOf(item.record_id)
                        return (
                          <Fragment key={item.notification_id}>
                          {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                          <li className={cx('rs-row rs-note', isUnread && 'is-unread', active && 'is-active')} aria-current={active || undefined}
                            onClick={(event) => { if (!isInteractiveRowTarget(event.target)) setSelectedId(item.notification_id) }}>
                            <time dateTime={item.event_at} title={fullTime(item.event_at)}>{clockOf(item.event_at)}</time>
                            <Icon name={eventIcons[item.event_kind]} size={16} />
                            <div className="rs-row__name">
                              <button type="button" data-row-link onClick={() => setSelectedId(item.notification_id)} onFocus={() => setSelectedId(item.notification_id)}>{label}{isUnread ? <span className="visually-hidden">（未读）</span> : null}</button>
                              <span className={cx('rs-note__title', title.state !== 'ready' && 'is-muted')} title={title.state === 'ready' ? title.title : undefined}>{recordTitleText(title)}</span>
                            </div>
                            <div className="rs-note__acts">
                              <Button size="sm" variant="ghost" className="is-icon" disabled={busy} title={isUnread ? '标记已读' : '标记未读'}
                                aria-label={`标记“${label}”为${isUnread ? '已读' : '未读'}`} onClick={() => void changeReadState(item)}><Icon name={isUnread ? 'check' : 'bell'} size={14} /></Button>
                              <Button size="sm" variant="ghost" className="is-icon" disabled={busy} title="移除"
                                aria-label={`移除“${label}”`} onClick={() => void dismiss(item)}><Icon name="x" size={14} /></Button>
                            </div>
                          </li>
                          </Fragment>
                        )
                      })}
                    </ol>
                  </section>
                ))}
              </div>
            </div>
            <div className="rs-split__peek">
              <NotificationPeek
                item={selected}
                title={titleOf(selected.record_id)}
                onRetryTitle={resetTitles}
                siblings={items.filter((item) => item.record_id === selected.record_id)}
                target={target?.notificationId === selected.notification_id ? target.value : null}
                busy={busyIds.has(selected.notification_id)}
                onResolve={() => void resolveTarget(selected)}
                onSelect={(id) => { setOnlyUnread(false); setSelectedId(id) }}
              />
            </div>
          </div>
        ) : null}
      </section>
    </div>
  )
}

const targetKinds: Record<RecordNotificationTarget['subject_kind'], string> = { comment: '评论', action: '行动', record: '记录' }

/** What happened, why it reached you, and what else happened to the same record. */
function NotificationPeek({ item, title, onRetryTitle, siblings, target, busy, onResolve, onSelect }: {
  item: RecordNotification
  title: RecordTitle
  onRetryTitle: () => void
  siblings: RecordNotification[]
  target: RecordNotificationTarget | null
  busy: boolean
  onResolve: () => void
  onSelect: (notificationId: string) => void
}) {
  const label = eventLabels[item.event_kind]
  return (
    <article className="rs-peek" aria-label={`通知 ${label}`}>
      <header>
        <div className="rs-peek__bar">
          <span className="rs-kind"><Icon name={eventIcons[item.event_kind]} size={15} />{label}</span>
          <span className="hf-spring" />
          {title.state === 'hidden' ? null : <Link className="btn sm secondary" to={`/records/${item.record_id}`}>打开记录<Icon name="arrowRight" size={13} /></Link>}
        </div>
        <h2 className={title.state === 'ready' ? undefined : 'is-muted'}>{recordTitleText(title)}</h2>
        {title.state === 'hidden' ? <p className="rs-peek__reason">没有读取权限，或记录已被移走。通知本身仍可标记和移除。</p> : null}
        {title.state === 'error' ? <p className="rs-peek__reason">通知内容不受影响。<button type="button" className="btn-text" onClick={onRetryTitle}>重新读取标题</button></p> : null}
        <Facts columns={2} items={[
          { label: '发生', value: <><Moment value={item.event_at} /> <span className="hf-dim">（<Ago value={item.event_at} />）</span></> },
          { label: '为什么通知你', value: <>{reasonLabels[item.reason]}{item.mandatory ? <span className="hf-dim">，必要送达</span> : null}</> },
          { label: '记录编号', value: <code>{item.record_id}</code> },
          { label: '源版本', value: item.source_version },
          { label: '对象', wide: true, value: target
            ? <span role="status">{targetKinds[target.subject_kind]} <code>{target.subject_id}</code></span>
            : <button type="button" className="btn-text" disabled={busy} aria-label={`查看“${label}”的对象`} onClick={onResolve}>{busy ? '正在读取…' : '查看对象'}</button> },
        ]} />
      </header>
      <div className="rs-siblings">
        <h3>这条记录的动态</h3>
        <ol>
          {siblings.map((entry) => (
            <li key={entry.notification_id} className={cx(entry === item && 'is-active', entry.read_at === null && 'is-unread')}>
              <button type="button" aria-current={entry === item || undefined} onClick={() => onSelect(entry.notification_id)}>
                <time dateTime={entry.event_at} title={fullTime(entry.event_at)}>{shortDay(entry.event_at)} {clockOf(entry.event_at)}</time><i /><span>{eventLabels[entry.event_kind]}</span><small>v{entry.source_version}</small>
              </button>
            </li>
          ))}
        </ol>
      </div>
    </article>
  )
}

function sameNotificationIdentity(current: RecordNotification, next: RecordNotification): boolean {
  return current.notification_id === next.notification_id && current.record_id === next.record_id &&
    current.event_kind === next.event_kind && current.subject_kind === next.subject_kind &&
    current.subject_id === next.subject_id && current.source_version === next.source_version &&
    current.reason === next.reason && current.mandatory === next.mandatory && current.event_at === next.event_at
}
