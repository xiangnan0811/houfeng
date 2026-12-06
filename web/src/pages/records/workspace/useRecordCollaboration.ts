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
  RecordActionInput,
  RecordActionTransition,
  RecordComment,
  RecordFollowerPreference,
  RecordWatch,
} from '../../../lib/types'
import type { RecordWorkspaceMode } from '../hooks/useRecordDraft'

/**
 * 勾选条目提升为行动项的呈现阶段。前三项由协作面状态推出；其余对应一次提升操作：
 * 提交中、已被明确拒绝、结果未确认、已收到创建回执正在/未能刷新列表、已创建。
 */
export type RecordActionPromotionPhase =
  | 'waiting'
  | 'ready'
  | 'unavailable'
  | 'submitting'
  | 'rejected'
  | 'unconfirmed'
  | 'refreshing'
  | 'refresh-failed'
  | 'created'

type PromotionOperationPhase = Exclude<RecordActionPromotionPhase, 'waiting' | 'ready' | 'unavailable'>

export type RecordCollaboration = {
  state: RecordCollaborationSurfaceState
  /**
   * 行动列表自身的呈现状态：创建回执后的列表读取失败只收起行动列表，评论与关注保持可用；
   * 共享错误后一次成功的行动列表读取重新放出列表与行动命令，评论与关注仍为错误。
   */
  actionState: RecordCollaborationSurfaceState
  busy: boolean
  actions: RecordAction[]
  comments: RecordComment[]
  watch: RecordWatch | null
  promotion: RecordActionPromotionPhase
  /** 已发出（或待确认）的提升请求中冻结的标题；没有已发出的请求时为 null。 */
  promotionTitle: string | null
  createAction: (values: RecordActionCreateValues) => void
  updateAction: (action: RecordAction, values: RecordActionUpdateValues) => void
  transitionAction: (action: RecordAction, transition: RecordActionTransition) => void
  submitComment: (input: RecordCommentSubmit) => Promise<RecordCommentSubmitOutcome>
  redactComment: (comment: RecordComment) => void
  setWatchPreference: (preference: RecordFollowerPreference) => void
  submitPromotion: (values: RecordActionCreateValues) => void
  retryPromotionConfirmation: () => void
  retryPromotionRefresh: () => void
  dismissPromotion: () => void
}

/** 首次提交时冻结的请求：结果未确认时只能用同一正文与同一幂等键重试。 */
type PromotionAttempt = {
  recordId: string
  generation: number
  input: RecordActionInput
  key: string
}

function authorityLost(error: unknown): error is ApiError {
  return error instanceof ApiError && (error.status === 403 || error.status === 404 || error.status === 410)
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
  // 行动列表是否以最近一次授权读取为准可展示；共享错误会同时收起它，只有新的行动列表读取能重新放出。
  const [actionListState, setActionListState] = useState<'ready' | 'error'>('ready')
  const [busy, setBusy] = useState(false)
  const [loadedRecordId, setLoadedRecordId] = useState<string>()
  const [promotion, setPromotion] = useState<{ recordId: string; phase: PromotionOperationPhase; title: string } | null>(null)
  const generationRef = useRef(0)
  // 同步在途闸：同一渲染帧内的重复触发在 React 提交 busy 之前就被挡下。
  const inFlightRef = useRef(false)
  const promotionTokenRef = useRef(0)
  // 结果未确认时冻结的请求；拒绝、收到回执或工作区范围变化时清除。
  const attemptRef = useRef<PromotionAttempt | null>(null)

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
      setActionListState('ready')
      setLoadedRecordId(recordId)
      setBusy(false)
      setState('ready')
    }).catch((error: unknown) => {
      if (!active) return
      setLoadedRecordId(recordId)
      setBusy(false)
      if (authorityLost(error)) {
        setState(error.status === 410 ? 'deleted' : 'revoked')
        return
      }
      setActionListState('error')
      setState('error')
    })
    return () => {
      active = false
      if (generationRef.current === generation) generationRef.current += 1
      // 工作区范围变化：在途结果作废，提升意图与冻结请求一并清除。
      inFlightRef.current = false
      attemptRef.current = null
      promotionTokenRef.current += 1
      setPromotion(null)
      // 门控关闭（如归档）后再打开时不能先露出上次的列表：等新读取完成。
      setLoadedRecordId(undefined)
    }
  }, [mode, recordId])

  const scoped = Boolean(recordId) && mode !== 'new' && loadedRecordId === recordId
  const exposedState: RecordCollaborationSurfaceState = !recordId || mode === 'new' ? 'empty' : !scoped ? 'loading' : state
  const ready = exposedState === 'ready'
  const actionState: RecordCollaborationSurfaceState = !scoped || state === 'revoked' || state === 'deleted' ? exposedState : actionListState
  const actionsReady = actionState === 'ready'

  /**
   * 执行一次写入并按代际丢弃过期结果。`available` 是该写入所在协作面的就绪闸。`recoverable`
   * 识别可由作者就地修正的拒绝（例如评论校验失败的 422）：此时保持协作面就绪，由调用方保留本地草稿；
   * 403/opaque 404/410 与提升相同地清除受保护状态与意图；其余失败转为错误态。
   */
  function run<T>(
    available: boolean,
    request: () => Promise<T>,
    apply: (result: T) => void,
    recoverable?: (error: unknown) => boolean,
  ): Promise<RecordCommentSubmitOutcome> {
    if (!recordId || recordId !== loadedRecordId || !available || inFlightRef.current) return Promise.resolve('stale')
    const generation = generationRef.current
    inFlightRef.current = true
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
        if (authorityLost(error)) {
          closeForAuthority(error)
          return 'failed'
        }
        setActionListState('error')
        setState('error')
        return 'failed'
      })
      .finally(() => {
        if (generationRef.current !== generation) return
        inFlightRef.current = false
        setBusy(false)
      })
  }

  function refreshActions(mutate: () => Promise<unknown>) {
    if (!recordId) return
    void run(actionsReady, () => mutate().then(() => listRecordActions(recordId)), (response) => {
      setActions(response.items)
      setActionListState('ready')
    })
  }

  function refreshComments(mutate: () => Promise<unknown>, recoverable?: (error: unknown) => boolean) {
    if (!recordId) return Promise.resolve<RecordCommentSubmitOutcome>('stale')
    return run(ready, () => mutate().then(() => listRecordComments(recordId)), (response) => setComments(response.comments), recoverable)
  }

  /** 403/opaque 404/410：清除受保护的协作数据与提升意图，并让在途与后续结果全部作废。 */
  function closeForAuthority(error: ApiError) {
    generationRef.current += 1
    promotionTokenRef.current += 1
    inFlightRef.current = false
    attemptRef.current = null
    setPromotion(null)
    setActions([])
    setComments([])
    setWatch(null)
    setBusy(false)
    setState(error.status === 410 ? 'deleted' : 'revoked')
  }

  /** 获取提升操作令牌；之后每次落地都要同时核对工作区代际与令牌。 */
  function beginPromotion(targetRecordId: string, phase: 'submitting' | 'refreshing', title: string) {
    const token = ++promotionTokenRef.current
    const generation = generationRef.current
    inFlightRef.current = true
    setBusy(true)
    setPromotion({ recordId: targetRecordId, phase, title })
    return () => generationRef.current === generation && promotionTokenRef.current === token
  }

  function settlePromotion(phase: PromotionOperationPhase) {
    inFlightRef.current = false
    setBusy(false)
    setPromotion((current) => current && { ...current, phase })
  }

  /** 读取行动列表：只发 GET，成功以服务端返回的真实列表为准，不补造新行。 */
  function readPromotedActions(targetRecordId: string, current: () => boolean) {
    setPromotion((pending) => pending && { ...pending, phase: 'refreshing' })
    listRecordActions(targetRecordId).then((list) => {
      if (!current()) return
      setActions(list.items)
      setActionListState('ready')
      settlePromotion('created')
    }, (error: unknown) => {
      if (!current()) return
      if (authorityLost(error)) {
        closeForAuthority(error)
        return
      }
      setActions([])
      setActionListState('error')
      settlePromotion('refresh-failed')
    })
  }

  function sendPromotion(attempt: PromotionAttempt, replay: boolean) {
    const current = beginPromotion(attempt.recordId, 'submitting', attempt.input.title)
    createRecordAction(attempt.recordId, attempt.input, attempt.key).then((receipt) => {
      if (!current()) return
      // 回执须指向本记录的创建；否则与解码失败一样无法确认，保留原请求待重试。
      if (receipt.record_id !== attempt.recordId || receipt.event_kind !== 'created') {
        settlePromotion('unconfirmed')
        return
      }
      attemptRef.current = null
      readPromotedActions(attempt.recordId, current)
    }, (error: unknown) => {
      if (!current()) return
      if (authorityLost(error)) {
        closeForAuthority(error)
        return
      }
      // 重试确认被拒绝不能说明原请求是否已生效：仍保持未确认，只允许同键重试。
      // 只有请求本身被校验拒绝（400/422）才能确定没有创建；冲突、进行中、5xx、网络中断与回执解码失败都无法确认结果。
      if (!replay && error instanceof ApiError && (error.status === 400 || error.status === 422)) {
        attemptRef.current = null
        settlePromotion('rejected')
        return
      }
      settlePromotion('unconfirmed')
    })
  }

  const operation = promotion && scoped && promotion.recordId === recordId ? promotion.phase : null
  const promotionPhase: RecordActionPromotionPhase = operation && (operation !== 'rejected' || actionsReady)
    ? operation
    : actionState === 'loading' || (actionsReady && busy)
      ? 'waiting'
      : actionsReady ? 'ready' : 'unavailable'

  return {
    state: exposedState,
    actionState,
    busy: scoped && busy,
    actions: actionsReady ? actions : [],
    comments: ready ? comments : [],
    watch: ready ? watch : null,
    promotion: promotionPhase,
    // 被明确拒绝后请求作废，选择回到用户手中；其余阶段的请求已冻结。
    promotionTitle: promotion && operation && operation !== 'rejected' ? promotion.title : null,
    createAction: (values) => {
      if (!recordId) return
      refreshActions(() => createRecordAction(recordId, values, crypto.randomUUID()))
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
      void run(ready, () => setRecordWatch(recordId, preference, watch.version, crypto.randomUUID()), setWatch)
    },
    submitPromotion: (values) => {
      if (!recordId || recordId !== loadedRecordId || !actionsReady || inFlightRef.current) return
      // 结果未确认或已创建待刷新的操作还没结清：不能换新幂等键再发一次。
      if (attemptRef.current || (promotion?.recordId === recordId && promotion.phase !== 'rejected' && promotion.phase !== 'created')) return
      const attempt: PromotionAttempt = {
        recordId,
        generation: generationRef.current,
        input: {
          title: values.title,
          details: values.details,
          assignee_id: values.assignee_id,
          due_at: values.due_at,
          subject_revision_id: values.subject_revision_id,
        },
        key: crypto.randomUUID(),
      }
      attemptRef.current = attempt
      sendPromotion(attempt, false)
    },
    retryPromotionConfirmation: () => {
      const attempt = attemptRef.current
      if (!attempt || attempt.recordId !== recordId || attempt.recordId !== loadedRecordId || attempt.generation !== generationRef.current) return
      if (inFlightRef.current || promotion?.phase !== 'unconfirmed') return
      sendPromotion(attempt, true)
    },
    retryPromotionRefresh: () => {
      if (!recordId || recordId !== loadedRecordId || inFlightRef.current) return
      if (promotion?.recordId !== recordId || promotion.phase !== 'refresh-failed') return
      readPromotedActions(recordId, beginPromotion(recordId, 'refreshing', promotion.title))
    },
    dismissPromotion: () => {
      // 只清除已结清的反馈；未确认与列表待刷新留到当前工作区再次打开时继续处理。
      setPromotion((current) => (current?.phase === 'rejected' || current?.phase === 'created' ? null : current))
    },
  }
}
