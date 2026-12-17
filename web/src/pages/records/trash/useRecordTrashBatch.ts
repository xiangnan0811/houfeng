import { useCallback, useEffect, useRef, useState } from 'react'

import { ApiError } from '../../../lib/apiRequest'
import { executeRecordPermanentDeletion, previewRecordPermanentDeletion, restoreRecordFromTrash } from '../../../lib/recordsApi'
import type {
  RecordDeletionOperation,
  RecordDeletionPreview,
  RecordDeletionTrashBasis,
  RecordLifecycleBasis,
  RecordTrashItem,
} from '../../../lib/types'
import {
  classifyRecordDeletionExecuteError,
  classifyRecordDeletionPreviewError,
  classifyRecordDeletionStatusError,
  type RecordDeletionFailure,
  waitForRecordDeletion,
} from './recordDeletionFlow'

export type RecordTrashBatchStatus =
  | 'queued'
  | 'previewing'
  | 'previewed'
  | 'preview_failed'
  | 'submitting'
  | 'purging'
  | 'purged'
  | 'restored'
  | 'failed'

export type RecordTrashBatchRow = {
  record_id: string
  title: string
  action: 'restore' | 'delete'
  status: RecordTrashBatchStatus
  failure: RecordDeletionFailure | null
  /** 只保存在内存中：一次性删除令牌不写入任何持久存储。 */
  preview: RecordDeletionPreview | null
  operation: RecordDeletionOperation | null
  /** 恢复请求的幂等键与 CAS 依据；重试时原样复用。 */
  restore: { key: string; body: RecordLifecycleBasis } | null
  /**
   * 删除行在用户选择时读取到的版本与回收周期。首次预览与每次重新预览都原样带上，
   * 从不取自刷新后的列表：选中后被恢复或再次移入的记录只能重新选择。恢复行为 null。
   */
  trash_basis: RecordDeletionTrashBasis | null
}

export type RecordTrashDeleteReview = {
  rows: RecordTrashBatchRow[]
  /** previewing 仍在逐条获取预览；ready 可以确认。 */
  phase: 'previewing' | 'ready'
}

type RecordTrashDeleteTarget = Pick<RecordTrashBatchRow, 'record_id' | 'title'> & { trash_basis: RecordDeletionTrashBasis }

function queuedRow(item: Pick<RecordTrashItem, 'record_id' | 'title'>, action: RecordTrashBatchRow['action']): RecordTrashBatchRow {
  return { record_id: item.record_id, title: item.title, action, status: 'queued', failure: null, preview: null, operation: null, restore: null, trash_basis: null }
}

function selectedTrashBasis(item: RecordTrashItem): RecordDeletionTrashBasis {
  return {
    current_revision_id: item.current_revision_id,
    lock_version: item.lock_version,
    authorization_epoch: item.authorization_epoch,
    trashed_at: item.trashed_at,
  }
}
function restoreFailure(error: unknown): RecordDeletionFailure {
  if (error instanceof ApiError) {
    if (error.status === 403 || error.status === 404 || error.status === 410) return { kind: 'denied', message: '记录不存在或当前账号无权恢复。', retry: 'none' }
    if (error.status === 409) return { kind: 'changed', message: '记录状态已变化，未恢复；刷新后可重新选择。', retry: 'none' }
    if (error.status === 400 || error.status === 422) return { kind: 'failed', message: '恢复请求被拒绝。', retry: 'none' }
  }
  return { kind: 'failed', message: '恢复结果未确认，可原样重试（不会重复恢复）。', retry: 'same' }
}

/** 结果已定（成功或不可在此重试）的行。 */
export function recordTrashBatchRowSettled(row: RecordTrashBatchRow): boolean {
  return row.status === 'purged' || row.status === 'restored' || (row.status === 'failed' && row.failure?.retry === 'none')
}

export function recordTrashBatchRowRetryable(row: RecordTrashBatchRow): boolean {
  return row.status === 'failed' && row.failure !== null && row.failure.retry !== 'none'
}

/**
 * 提交或任务状态尚未确定的行：仍在提交 / 在线删除，或只能原样重试 / 重新读取状态。
 * 这类行握有唯一可用的令牌、幂等键或任务号，清除结果与新的批量操作都不得覆盖它们。
 */
export function recordTrashBatchRowUnresolved(row: RecordTrashBatchRow): boolean {
  if (row.status === 'queued' || row.status === 'submitting' || row.status === 'purging') return true
  return row.status === 'failed' && (row.failure?.retry === 'same' || row.failure?.retry === 'status')
}

/**
 * 不得加入新的批量删除或恢复的行：结果未定的行，以及已删除 / 已恢复的行（列表刷新失败时它们仍可能显示在回收站中）。
 * 只有确定未提交成功（需重新选择或重新预览）的行可以重新选择。
 */
export function recordTrashBatchRowBlocksNewBatch(row: RecordTrashBatchRow): boolean {
  return recordTrashBatchRowUnresolved(row) || row.status === 'purged' || row.status === 'restored'
}

export type RecordTrashBatch = {
  review: RecordTrashDeleteReview | null
  restoreCandidates: RecordTrashItem[] | null
  progress: RecordTrashBatchRow[]
  running: boolean
  startDeleteReview: (items: RecordTrashItem[]) => Promise<void>
  cancelReview: () => void
  confirmDelete: () => void
  startRestore: (items: RecordTrashItem[]) => void
  cancelRestore: () => void
  confirmRestore: () => void
  retryUnresolved: () => void
  clearProgress: () => void
}

/**
 * 回收站批量恢复与永久删除。所有请求逐条顺序发出，避免同时争用服务端的删除决策锁；
 * 删除先逐条预览（带选择时的回收站依据）、由用户明确确认后再逐条提交。已受理的删除在关闭页面后
 * 由服务端继续完成，未提交的选择不会被自动发出。确认后每条所选记录的结果都保留在进度中。
 */
export function useRecordTrashBatch({ onSettled }: { onSettled: () => void }): RecordTrashBatch {
  const [review, setReview] = useState<RecordTrashDeleteReview | null>(null)
  const [restoreCandidates, setRestoreCandidates] = useState<RecordTrashItem[] | null>(null)
  const [progress, setProgress] = useState<RecordTrashBatchRow[]>([])
  const [running, setRunning] = useState(false)
  const mountedRef = useRef(true)
  const pollsRef = useRef(new Map<string, AbortController>())
  /** 进度的同步副本：重试在一次提交结束后需要立刻读取各行的新结果。 */
  const progressRef = useRef<RecordTrashBatchRow[]>([])
  const reviewTokenRef = useRef<object | null>(null)
  const runningRef = useRef(false)
  const settledRef = useRef(onSettled)

  useEffect(() => {
    settledRef.current = onSettled
  }, [onSettled])

  useEffect(() => {
    mountedRef.current = true
    const polls = pollsRef.current
    return () => {
      mountedRef.current = false
      reviewTokenRef.current = null
      for (const controller of polls.values()) controller.abort()
      polls.clear()
    }
  }, [])

  const updateProgress = useCallback((update: (rows: RecordTrashBatchRow[]) => RecordTrashBatchRow[]) => {
    if (!mountedRef.current) return
    progressRef.current = update(progressRef.current)
    setProgress(progressRef.current)
  }, [])

  const patchProgress = useCallback((recordId: string, patch: Partial<RecordTrashBatchRow>) => {
    updateProgress((rows) => rows.map((row) => (row.record_id === recordId ? { ...row, ...patch } : row)))
  }, [updateProgress])

  /** 当前不得加入新批量操作的记录；每次发起或确认时从进度的同步副本读取。 */
  const heldRecordIds = useCallback(() => new Set(progressRef.current.filter(recordTrashBatchRowBlocksNewBatch).map((row) => row.record_id)), [])

  const poll = useCallback((recordId: string, operation: RecordDeletionOperation) => {
    pollsRef.current.get(recordId)?.abort()
    if (operation.state === 'online_purged') {
      patchProgress(recordId, { status: 'purged', operation, failure: null })
      settledRef.current()
      return
    }
    patchProgress(recordId, { status: 'purging', operation, failure: null })
    const controller = new AbortController()
    pollsRef.current.set(recordId, controller)
    waitForRecordDeletion(operation, controller.signal, (next) => patchProgress(recordId, { operation: next }))
      .then((done) => {
        if (!done || !mountedRef.current) return
        patchProgress(recordId, { status: 'purged', operation: done })
        settledRef.current()
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        patchProgress(recordId, { status: 'failed', failure: classifyRecordDeletionStatusError(error) })
      })
      .finally(() => {
        if (pollsRef.current.get(recordId) === controller) pollsRef.current.delete(recordId)
      })
  }, [patchProgress])

  /**
   * 顺序执行提交阶段；rows 是本轮要提交的行（删除带预览令牌，恢复带键与依据），重试时原样复用。
   * 返回 false 表示因登录失效或页面卸载而中途停止。
   */
  const submit = useCallback(async (rows: RecordTrashBatchRow[]): Promise<boolean> => {
    runningRef.current = true
    setRunning(true)
    try {
      for (const row of rows) {
        if (!mountedRef.current) return false
        patchProgress(row.record_id, { status: 'submitting', failure: null })
        if (row.action === 'restore' && row.restore) {
          try {
            await restoreRecordFromTrash(row.record_id, row.restore.body, row.restore.key)
            patchProgress(row.record_id, { status: 'restored' })
          } catch (error: unknown) {
            if (error instanceof ApiError && error.status === 401) return false
            patchProgress(row.record_id, { status: 'failed', failure: restoreFailure(error) })
          }
          continue
        }
        if (row.action === 'delete' && row.preview) {
          try {
            const operation = await executeRecordPermanentDeletion(row.record_id, {
              reservation_id: row.preview.reservation_id,
              deletion_request_token: row.preview.deletion_request_token,
            })
            poll(row.record_id, operation)
          } catch (error: unknown) {
            if (error instanceof ApiError && error.status === 401) return false
            patchProgress(row.record_id, { status: 'failed', failure: classifyRecordDeletionExecuteError(error) })
          }
        }
      }
      return mountedRef.current
    } finally {
      runningRef.current = false
      if (mountedRef.current) {
        setRunning(false)
        settledRef.current()
      }
    }
  }, [patchProgress, poll])

  /**
   * 逐条获取真实预览，每条带上选择时的回收站依据；预览失败的行不能确认。
   * owner 为 retry 时审阅属于进度中待重新预览的行，预览失败会如实写回这些行；新的选择只影响本次审阅。
   */
  const openReview = useCallback(async (targets: RecordTrashDeleteTarget[], owner: 'selection' | 'retry') => {
    if (runningRef.current || targets.length === 0) return
    const token = {}
    reviewTokenRef.current = token
    let rows = targets.map((target): RecordTrashBatchRow => ({ ...queuedRow(target, 'delete'), trash_basis: target.trash_basis }))
    const publish = () => { if (reviewTokenRef.current === token && mountedRef.current) setReview({ rows, phase: 'previewing' }) }
    publish()
    for (const target of targets) {
      if (reviewTokenRef.current !== token) return
      rows = rows.map((row): RecordTrashBatchRow => (row.record_id === target.record_id ? { ...row, status: 'previewing' } : row))
      publish()
      let patch: Partial<RecordTrashBatchRow>
      try {
        patch = { status: 'previewed', preview: await previewRecordPermanentDeletion(target.record_id, undefined, target.trash_basis) }
      } catch (error: unknown) {
        if (error instanceof ApiError && error.status === 401) return
        const failure = classifyRecordDeletionPreviewError(error)
        patch = { status: 'preview_failed', failure }
        // 重试打开的审阅：原令牌已被服务端明确判定失效，预览失败是确定结果（如选中后被恢复），即使随后取消审阅也如实更新。
        if (owner === 'retry' && progressRef.current.some((row) => (
          row.record_id === target.record_id && row.action === 'delete' && row.status === 'failed' && row.failure?.retry === 'review'
        ))) {
          patchProgress(target.record_id, { failure, preview: null })
        }
      }
      rows = rows.map((row): RecordTrashBatchRow => (row.record_id === target.record_id ? { ...row, ...patch } : row))
      publish()
    }
    if (reviewTokenRef.current === token && mountedRef.current) setReview({ rows, phase: 'ready' })
  }, [patchProgress])

  /** 打开删除审阅：依据取自本次选择的行，之后的重新预览沿用同一依据。结果未定或已处理完的记录不会加入。 */
  const startDeleteReview = useCallback((items: RecordTrashItem[]) => {
    const held = heldRecordIds()
    return openReview(
      items
        .filter((item) => !held.has(item.record_id))
        .map((item) => ({ record_id: item.record_id, title: item.title, trash_basis: selectedTrashBasis(item) })),
      'selection',
    )
  }, [heldRecordIds, openReview])

  /** 放弃审阅：预览令牌随之丢弃，不会提交任何删除。 */
  const cancelReview = useCallback(() => {
    reviewTokenRef.current = null
    setReview(null)
  }, [])

  /**
   * 用户明确确认：只提交已成功预览的行；预览失败的行带着各自原因进入进度，
   * 可重新预览的稍后经“重试未完成项”再次审阅确认。审阅关闭，进度在页面上继续显示。
   */
  const confirmDelete = useCallback(() => {
    if (!review || review.phase !== 'ready' || runningRef.current) return
    // 审阅期间进度中的行不会被覆盖：结果未定或已处理完的记录即使出现在审阅中也不提交、不改写。
    const held = heldRecordIds()
    const owned = review.rows.filter((row) => !held.has(row.record_id))
    const rows = owned.filter((row) => row.status === 'previewed' && row.preview)
    if (rows.length === 0) return
    const outcomes = owned.flatMap((row): RecordTrashBatchRow[] => {
      if (row.status === 'previewed' && row.preview) return [{ ...row, status: 'queued' }]
      if (row.status === 'preview_failed' && row.failure) return [{ ...row, status: 'failed', preview: null }]
      return []
    })
    reviewTokenRef.current = null
    setReview(null)
    const reviewed = new Set(owned.map((row) => row.record_id))
    updateProgress((current) => [...current.filter((row) => !reviewed.has(row.record_id)), ...outcomes])
    void submit(rows)
  }, [heldRecordIds, review, submit, updateProgress])

  /** 打开恢复确认；结果未定或已处理完的记录不会加入。 */
  const startRestore = useCallback((items: RecordTrashItem[]) => {
    if (runningRef.current) return
    const held = heldRecordIds()
    const candidates = items.filter((item) => !held.has(item.record_id))
    if (candidates.length === 0) return
    setRestoreCandidates(candidates)
  }, [heldRecordIds])

  const cancelRestore = useCallback(() => setRestoreCandidates(null), [])

  const confirmRestore = useCallback(() => {
    if (!restoreCandidates || runningRef.current) return
    const held = heldRecordIds()
    const rows = restoreCandidates.filter((item) => !held.has(item.record_id)).map((item) => ({
      ...queuedRow(item, 'restore'),
      restore: {
        key: crypto.randomUUID(),
        body: {
          current_revision_id: item.current_revision_id,
          lock_version: item.lock_version,
          authorization_epoch: item.authorization_epoch,
        },
      },
    }))
    setRestoreCandidates(null)
    if (rows.length === 0) return
    const submitted = new Set(rows.map((row) => row.record_id))
    updateProgress((current) => [...current.filter((row) => !submitted.has(row.record_id)), ...rows])
    void submit(rows)
  }, [heldRecordIds, restoreCandidates, submit, updateProgress])

  /**
   * 重试未完成项，各类别互不阻塞：只缺状态的行重新读取；可原样重试的行用同一令牌 / 幂等键重新提交；
   * 随后需要重新预览的删除行（含本轮重新提交后被服务端明确判定失效的行）用原选择依据重新打开审阅，
   * 必须再次确认。原样重试再次失败不会推迟其他行的重新审阅。
   */
  const retryUnresolved = useCallback(() => {
    if (runningRef.current || reviewTokenRef.current) return
    const retryable = progressRef.current.filter(recordTrashBatchRowRetryable)
    if (retryable.length === 0) return
    const included = new Set(retryable.map((row) => row.record_id))
    for (const row of retryable) {
      if (row.failure?.retry === 'status' && row.operation) poll(row.record_id, row.operation)
    }
    const resubmit = retryable.filter((row) => row.failure?.retry === 'same')
    void (async () => {
      if (resubmit.length > 0 && !(await submit(resubmit))) return
      const reviewTargets = progressRef.current.flatMap((row): RecordTrashDeleteTarget[] => (
        included.has(row.record_id) && row.action === 'delete' && row.trash_basis
          && recordTrashBatchRowRetryable(row) && row.failure?.retry === 'review'
          ? [{ record_id: row.record_id, title: row.title, trash_basis: row.trash_basis }]
          : []
      ))
      if (reviewTargets.length > 0) await openReview(reviewTargets, 'retry')
    })()
  }, [openReview, poll, submit])

  /** 清除已定结果；结果未定的行（含其原令牌、幂等键与任务号）保留，仍可重试或继续读取状态。 */
  const clearProgress = useCallback(() => {
    if (runningRef.current) return
    updateProgress((rows) => rows.filter(recordTrashBatchRowUnresolved))
  }, [updateProgress])

  return {
    review,
    restoreCandidates,
    progress,
    running,
    startDeleteReview,
    cancelReview,
    confirmDelete,
    startRestore,
    cancelRestore,
    confirmRestore,
    retryUnresolved,
    clearProgress,
  }
}
