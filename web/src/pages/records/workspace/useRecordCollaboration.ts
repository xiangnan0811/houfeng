import { useEffect, useRef, useState } from 'react'

import type { RecordActionCreateValues, RecordActionUpdateValues } from '../../../components/RecordActionPanel'
import type { RecordCommentSubmit, RecordCommentSubmitOutcome } from '../../../components/RecordCommentThread'
import type { RecordCollaborationSurfaceState } from '../../../components/RecordCollaborationState'
import { ApiError } from '../../../lib/apiRequest'
import {
  createRecordAction,
  createRecordComment,
  editRecordComment,
  getRecordWatch,
  listRecordActions,
  listRecordComments,
  redactRecordComment,
  setRecordWatch,
  transitionRecordAction,
  updateRecordAction,
} from '../../../lib/recordCollaborationApi'
import type {
  RecordAction,
  RecordActionTransition,
  RecordComment,
  RecordFollowerPreference,
  RecordWatch,
} from '../../../lib/types'
import type { RecordWorkspaceMode } from '../hooks/useRecordDraft'

export type RecordCollaboration = {
  state: RecordCollaborationSurfaceState
  busy: boolean
  actions: RecordAction[]
  comments: RecordComment[]
  watch: RecordWatch | null
  createAction: (values: RecordActionCreateValues, onDone?: () => void) => void
  updateAction: (action: RecordAction, values: RecordActionUpdateValues) => void
  transitionAction: (action: RecordAction, transition: RecordActionTransition) => void
  submitComment: (input: RecordCommentSubmit) => Promise<RecordCommentSubmitOutcome>
  redactComment: (comment: RecordComment) => void
  setWatchPreference: (preference: RecordFollowerPreference) => void
}

/**
 * 记录工作区的协作状态与请求编排：组件保持受控，本 hook 只在已存在的记录上读取
 * 行动、评论与关注，并在每次写入后以服务端列表为准刷新。
 */
export function useRecordCollaboration(recordId: string | undefined, mode: RecordWorkspaceMode): RecordCollaboration {
  const [actions, setActions] = useState<RecordAction[]>([])
  const [comments, setComments] = useState<RecordComment[]>([])
  const [watch, setWatch] = useState<RecordWatch | null>(null)
  const [state, setState] = useState<RecordCollaborationSurfaceState>(
    !recordId || mode === 'new' ? 'empty' : 'loading',
  )
  const [busy, setBusy] = useState(false)
  const [loadedRecordId, setLoadedRecordId] = useState<string>()
  const generationRef = useRef(0)

  useEffect(() => {
    const generation = ++generationRef.current
    if (!recordId || mode === 'new') {
      return
    }
    let active = true
    Promise.all([
      listRecordActions(recordId),
      listRecordComments(recordId),
      getRecordWatch(recordId),
    ]).then(([actionList, commentList, nextWatch]) => {
      if (!active) return
      setActions(actionList.items)
      setComments(commentList.comments)
      setWatch(nextWatch)
      setLoadedRecordId(recordId)
      setBusy(false)
      setState('ready')
    }).catch((error: unknown) => {
      if (!active) return
      setLoadedRecordId(recordId)
      setBusy(false)
      if (error instanceof ApiError && (error.status === 403 || error.status === 404)) setState('revoked')
      else setState('error')
    })
    return () => {
      active = false
      if (generationRef.current === generation) generationRef.current += 1
      // 门控关闭（如归档）后再打开时不能先露出上次的列表：等新读取完成。
      setLoadedRecordId(undefined)
    }
  }, [mode, recordId])

  /**
   * 执行一次写入并按代际丢弃过期结果。`recoverable` 识别可由作者就地修正的拒绝
   * （例如评论校验失败的 422）：此时保持协作面就绪，由调用方保留本地草稿；
   * 其余失败仍转为错误态，沿用拒绝/消失后的清理。
   */
  function run<T>(
    request: () => Promise<T>,
    apply: (result: T) => void,
    recoverable?: (error: unknown) => boolean,
  ): Promise<RecordCommentSubmitOutcome> {
    if (!recordId || recordId !== loadedRecordId || state !== 'ready') return Promise.resolve('stale')
    const generation = generationRef.current
    setBusy(true)
    return request()
      .then((result): RecordCommentSubmitOutcome => {
        if (generationRef.current !== generation) return 'stale'
        apply(result)
        return 'saved'
      })
      .catch((error: unknown): RecordCommentSubmitOutcome => {
        if (generationRef.current !== generation) return 'stale'
        if (recoverable?.(error)) return 'invalid'
        setState('error')
        return 'failed'
      })
      .finally(() => {
        if (generationRef.current === generation) setBusy(false)
      })
  }

  function refreshActions(mutate: () => Promise<unknown>, onDone?: () => void) {
    if (!recordId) return
    void run(() => mutate().then(() => listRecordActions(recordId)), (response) => {
      setActions(response.items)
      onDone?.()
    })
  }

  function refreshComments(mutate: () => Promise<unknown>, recoverable?: (error: unknown) => boolean) {
    if (!recordId) return Promise.resolve<RecordCommentSubmitOutcome>('stale')
    return run(() => mutate().then(() => listRecordComments(recordId)), (response) => setComments(response.comments), recoverable)
  }

  return {
    state: !recordId || mode === 'new' ? 'empty' : loadedRecordId !== recordId ? 'loading' : state,
    busy: loadedRecordId === recordId && busy,
    actions: loadedRecordId === recordId && state === 'ready' ? actions : [],
    comments: loadedRecordId === recordId && state === 'ready' ? comments : [],
    watch: loadedRecordId === recordId && state === 'ready' ? watch : null,
    createAction: (values, onDone) => {
      if (!recordId) return
      refreshActions(() => createRecordAction(recordId, values, crypto.randomUUID()), onDone)
    },
    updateAction: (action, values) => {
      if (!recordId) return
      refreshActions(() => updateRecordAction(recordId, action.action_id, values, values.version, crypto.randomUUID()))
    },
    transitionAction: (action, transition) => {
      if (!recordId) return
      refreshActions(() => transitionRecordAction(recordId, action.action_id, transition, action.version, crypto.randomUUID()))
    },
    submitComment: (input) => {
      if (!recordId) return Promise.resolve('stale')
      return refreshComments(() => (input.mode === 'edit'
        ? editRecordComment(recordId, input.comment_id, {
          body_markdown: input.body_markdown,
          mention_user_ids: input.mention_user_ids,
        }, input.version, crypto.randomUUID())
        : createRecordComment(recordId, {
          body_markdown: input.body_markdown,
          reply_to_comment_id: input.reply_to_comment_id,
          mention_user_ids: input.mention_user_ids,
        }, crypto.randomUUID())),
        // 只有评论内容/提及校验失败（422）可就地修正后重试；拒绝与消失仍走错误态清理。
        (error) => error instanceof ApiError && error.status === 422)
    },
    redactComment: (comment) => {
      if (!recordId) return
      void refreshComments(() => redactRecordComment(recordId, comment.comment_id, comment.version, crypto.randomUUID()))
    },
    setWatchPreference: (preference) => {
      if (!recordId || !watch) return
      void run(() => setRecordWatch(recordId, preference, watch.version, crypto.randomUUID()), setWatch)
    },
  }
}
