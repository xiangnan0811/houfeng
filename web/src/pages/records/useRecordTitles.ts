import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

import { ApiError } from '../../lib/apiRequest'
import { getRecord } from '../../lib/recordsApi'
import { useAuth } from '../../lib/auth-context'
import { createRecordSecurityController, type RecordSecurityController } from '../../lib/recordSecurity'
import { openIndexedDBDraftBuffer } from './draftBuffer'

export type RecordTitle =
  | { state: 'loading' }
  | { state: 'ready'; title: string }
  /** 当前账号读不到这条记录：没有权限、已删除或已移走，服务端不区分。 */
  | { state: 'hidden' }
  | { state: 'error' }

const CONCURRENCY = 6
const LOADING: RecordTitle = { state: 'loading' }

/** 通知只带记录编号。标题按当前账号的读取权限逐条取，同一条记录只取一次。 */
export function useRecordTitles(ids: readonly string[]) {
  const userId = useAuth().user?.user_id ?? ''
  const store = useMemo(() => openIndexedDBDraftBuffer(), [])
  const key = useMemo(() => [...new Set(ids)].sort().join('\n'), [ids])
  const [round, setRound] = useState(0)
  const scopeKey = `${userId}\0${key}\0${round}`
  const [result, setResult] = useState<{ scopeKey: string; titles: ReadonlyMap<string, RecordTitle> }>(() => ({ scopeKey, titles: new Map() }))
  const titles = useMemo(() => result.scopeKey === scopeKey ? result.titles : new Map<string, RecordTitle>(), [result, scopeKey])
  const settled = useRef(new Set<string>())

  useEffect(() => {
    settled.current.clear()
    const queue = userId && key ? key.split('\n') : []
    const guards: RecordSecurityController[] = []
    let live = true
    const userScope = queue.length ? store.captureScope(userId) : null
    const put = (id: string, value: RecordTitle) => {
      if (!live) return
      if (value.state !== 'error') settled.current.add(id)
      setResult((current) => ({ scopeKey, titles: new Map(current.scopeKey === scopeKey ? current.titles : []).set(id, value) }))
    }
    async function worker() {
      for (let id = queue.shift(); id && live; id = queue.shift()) {
        const recordId = id
        try {
          const [record, capturedUser] = await Promise.all([getRecord(recordId), userScope!])
          if (record.record_id !== recordId || !record.capabilities.read) { put(recordId, { state: 'hidden' }); continue }
          const sourceScope = await store.captureScope(userId, recordId)
          await store.validateScopes([capturedUser, sourceScope])
          if (!live) return
          const guard = createRecordSecurityController(recordId, userId, record.authorization_epoch, () => put(recordId, { state: 'hidden' }))
          guards.push(guard)
          if (!guard.bindRecordId(recordId)) continue
          put(recordId, { state: 'ready', title: record.current.title.trim() || '未命名记录' })
        } catch (error) {
          put(recordId, { state: error instanceof ApiError && [403, 404, 410].includes(error.status) ? 'hidden' : 'error' })
        }
      }
    }
    for (let i = 0; i < Math.min(CONCURRENCY, queue.length); i++) void worker()
    return () => { live = false; guards.forEach((guard) => guard.dispose()) }
  }, [key, round, scopeKey, store, userId])

  const titleOf = useCallback((id: string) => titles.get(id) ?? LOADING, [titles])
  /** 刷新后重新核对：权限可能已经收回。 */
  const reset = useCallback(() => { settled.current.clear(); setRound((value) => value + 1) }, [])
  return { titleOf, reset }
}

export function recordTitleText(title: RecordTitle): string {
  switch (title.state) {
    case 'ready': return title.title
    case 'hidden': return '无法读取这条记录'
    case 'error': return '标题读取失败'
    case 'loading': return '正在读取标题…'
  }
}
