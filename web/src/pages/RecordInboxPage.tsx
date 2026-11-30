import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'

import { PageState } from '../components/PageState'
import { Button, MonoDigits, Timestamp } from '../components/atoms'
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

type InboxState = 'loading' | 'ready' | 'empty' | 'error' | 'revoked' | 'deleted'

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
      const response = await listRecordNotifications(50)
      if (!mountedRef.current || listGenerationRef.current !== generation) return
      const visible = response.items.filter((item) => item.dismissed_at === null)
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
    setLoadingFollowUp(false)
    commitItems([])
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
        const refreshed = await listRecordNotifications(50)
        if (!mountedRef.current || listGenerationRef.current !== followUpGeneration) return
        const visible = refreshed.items.filter((candidate) => candidate.dismissed_at === null)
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

  return (
    <div className="page record-inbox-page">
      <header className="page__head">
        <h1 className="page__title">记录协作收件箱</h1>
        <div className="page__actions" aria-label="通知摘要">
          <span className="text-sm text-muted">可见通知</span>
          <MonoDigits>{items.length}</MonoDigits>
          <Button size="md" variant="secondary" disabled={state === 'loading'} onClick={refreshNotifications}>刷新</Button>
          <Link className="btn md secondary" to="/records">返回运维记录</Link>
        </div>
      </header>

      {state === 'loading' || loadingFollowUp ? <PageState kind="loading" title="正在读取记录通知" /> : null}
      {state === 'empty' && !loadingFollowUp ? <PageState kind="empty" surface="empty" title="当前没有待处理通知" description="新的行动指派、回复或提及会出现在这里。" /> : null}
      {state === 'revoked' ? <PageState kind="empty" title="收件箱访问已撤销" description="当前通知内容已收起。" /> : null}
      {state === 'deleted' ? <PageState kind="empty" title="通知目标已删除" description="关联内容不再可用。" /> : null}
      {state === 'error' ? <PageState kind="error" title="记录通知暂不可用" description="请稍后重试；当前内容未展示。" /> : null}

      {state === 'ready' && !loadingFollowUp ? (
        <ol className="record-inbox-list" aria-label="记录通知">
          {items.map((item) => {
            const label = eventLabels[item.event_kind]
            const busy = busyIds.has(item.notification_id)
            const unread = item.read_at === null
            const selectedTarget = target?.notificationId === item.notification_id ? target.value : null
            return (
              <li key={item.notification_id} className={unread ? 'record-inbox-item is-unread' : 'record-inbox-item'}>
                <span className="record-inbox-item__signal" aria-hidden="true" />
                <div className="record-inbox-item__body">
                  <header className="record-inbox-item__title">
                    <strong>{label}</strong>
                    <span className={`badge badge--info ${item.mandatory ? 'tone--notice record-inbox-item__mandatory' : 'record-inbox-item__optional'}`}>
                      {item.mandatory ? '必要送达' : '关注送达'}
                    </span>
                  </header>
                  <p className="record-inbox-item__reason">
                    <span>{reasonLabels[item.reason]}</span>
                    <code>{item.record_id}</code>
                  </p>
                  <p className="record-inbox-item__meta">
                    <Timestamp value={item.event_at} mode="both" />
                    <span className="record-inbox-item__sep" aria-hidden="true">·</span>
                    <span className={unread ? 'record-inbox-item__state is-unread' : 'record-inbox-item__state'}>{unread ? '未读' : '已读'}</span>
                    <span className="record-inbox-item__sep" aria-hidden="true">·</span>
                    <span>源版本 <MonoDigits>{item.source_version}</MonoDigits></span>
                  </p>
                  {selectedTarget ? (
                    <p className="record-inbox-item__target" role="status">
                      目标：{selectedTarget.subject_kind === 'comment' ? '评论' : selectedTarget.subject_kind === 'action' ? '行动' : '记录'} {selectedTarget.subject_id}
                    </p>
                  ) : null}
                </div>
                <div className="record-inbox-item__commands">
                  <Button size="sm" variant="secondary" disabled={busy}
                    aria-label={`查看“${label}”的对象`} onClick={() => void resolveTarget(item)}>查看对象</Button>
                  <Link className="btn sm secondary" to={`/records/${item.record_id}`}>打开记录</Link>
                  <Button size="sm" variant="ghost" disabled={busy}
                    aria-label={`标记“${label}”为${item.read_at === null ? '已读' : '未读'}`}
                    onClick={() => void changeReadState(item)}>{item.read_at === null ? '标记已读' : '标记未读'}</Button>
                  <Button size="sm" variant="ghost" disabled={busy}
                    aria-label={`移除“${label}”`} onClick={() => void dismiss(item)}>移除</Button>
                </div>
              </li>
            )
          })}
        </ol>
      ) : null}
    </div>
  )
}

function sameNotificationIdentity(current: RecordNotification, next: RecordNotification): boolean {
  return current.notification_id === next.notification_id && current.record_id === next.record_id &&
    current.event_kind === next.event_kind && current.subject_kind === next.subject_kind &&
    current.subject_id === next.subject_id && current.source_version === next.source_version &&
    current.reason === next.reason && current.mandatory === next.mandatory && current.event_at === next.event_at
}
