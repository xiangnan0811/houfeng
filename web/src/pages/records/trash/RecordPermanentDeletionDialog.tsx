import { type ReactNode, useEffect, useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'

import { Button, Modal } from '../../../components/atoms'
import { ApiError } from '../../../lib/apiRequest'
import { executeRecordPermanentDeletion, previewRecordPermanentDeletion } from '../../../lib/recordsApi'
import type { RecordDeletionOperation, RecordDeletionPreview } from '../../../lib/types'
import { RecordDeletionDisclosure, RecordDeletionOnlineOnlyNotice } from './RecordDeletionDisclosure'
import {
  classifyRecordDeletionExecuteError,
  classifyRecordDeletionPreviewError,
  classifyRecordDeletionStatusError,
  type RecordDeletionFailure,
  waitForRecordDeletion,
} from './recordDeletionFlow'
import { recordTrashPagePath } from './recordTrashRoutes'

type Phase =
  | { step: 'intro' }
  | { step: 'cleared' }
  | { step: 'previewing' }
  | { step: 'preview_failed'; failure: RecordDeletionFailure }
  | { step: 'review'; preview: RecordDeletionPreview }
  | { step: 'submitting'; preview: RecordDeletionPreview }
  | { step: 'execute_failed'; preview: RecordDeletionPreview; failure: RecordDeletionFailure }
  | { step: 'purging'; operation: RecordDeletionOperation }
  | { step: 'status_failed'; operation: RecordDeletionOperation; failure: RecordDeletionFailure }
  | { step: 'purged'; operation: RecordDeletionOperation }

type RecordPermanentDeletionDialogProps = {
  recordId: string
  recordTitle: string
  /** 可管理回收站的账号完成后回到回收站，其他账号回到记录列表。 */
  canManageTrash: boolean
  /**
   * 工作区正文已因清理事件或访问撤销而收起。已发出的删除请求与任务状态只保存在本弹窗内存中，继续显示到完成；
   * 尚未提交时丢弃预览（含一次性令牌），只提示记录已收起。
   */
  contentCleared?: boolean
  onClose: () => void
}

/**
 * 单条记录的手动永久删除：先取得服务端预览并展示披露，用户勾选知情后再明确确认。
 * 失败时只原样重试同一令牌，或要求重新预览并再次确认；从不在后台自动重新预览后提交。
 * 删除受理后关闭页面不影响服务端继续处理。本弹窗挂在记录正文之外：自己的删除触发的清理事件收起正文时，
 * 提交、原样重试与任务状态仍留在这里。
 */
export function RecordPermanentDeletionDialog({ recordId, recordTitle, canManageTrash, contentCleared = false, onClose }: RecordPermanentDeletionDialogProps) {
  const navigate = useNavigate()
  const ackId = useId()
  const [phase, setPhase] = useState<Phase>({ step: 'intro' })
  const [acknowledged, setAcknowledged] = useState(false)
  const mountedRef = useRef(true)
  const pollRef = useRef<AbortController | null>(null)
  const statusRef = useRef<HTMLParagraphElement>(null)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      pollRef.current?.abort()
    }
  }, [])

  const exitPath = canManageTrash ? recordTrashPagePath() : '/records'
  const exitLabel = canManageTrash ? '返回回收站' : '返回记录列表'
  const accepted = phase.step === 'purging' || phase.step === 'status_failed' || phase.step === 'purged'
  const busy = phase.step === 'previewing' || phase.step === 'submitting'
  // 请求已发出或可能已受理（结果未确认、只能原样重试）时，正文收起也不能丢掉这次请求。
  const requestSent = accepted || phase.step === 'submitting' || (phase.step === 'execute_failed' && phase.failure.retry === 'same')

  if (contentCleared && !requestSent && phase.step !== 'cleared') {
    setAcknowledged(false)
    setPhase({ step: 'cleared' })
  }

  useEffect(() => {
    if (phase.step === 'purging' || phase.step === 'purged' || phase.step === 'submitting' || phase.step === 'cleared') statusRef.current?.focus()
  }, [phase.step])

  async function loadPreview() {
    setAcknowledged(false)
    setPhase({ step: 'previewing' })
    try {
      const preview = await previewRecordPermanentDeletion(recordId)
      // 等待期间正文已收起时不再采用这份预览。
      if (mountedRef.current) setPhase((current) => current.step === 'previewing' ? { step: 'review', preview } : current)
    } catch (error: unknown) {
      if (!mountedRef.current || (error instanceof ApiError && error.status === 401)) return
      const failure = classifyRecordDeletionPreviewError(error)
      setPhase((current) => current.step === 'previewing' ? { step: 'preview_failed', failure } : current)
    }
  }

  function track(operation: RecordDeletionOperation) {
    pollRef.current?.abort()
    if (operation.state === 'online_purged') {
      setPhase({ step: 'purged', operation })
      return
    }
    setPhase({ step: 'purging', operation })
    const controller = new AbortController()
    pollRef.current = controller
    waitForRecordDeletion(operation, controller.signal, (next) => {
      if (mountedRef.current && next.state === 'online_purging') setPhase({ step: 'purging', operation: next })
    }).then((done) => {
      if (done && mountedRef.current) setPhase({ step: 'purged', operation: done })
    }).catch((error: unknown) => {
      if (controller.signal.aborted || !mountedRef.current) return
      setPhase({ step: 'status_failed', operation, failure: classifyRecordDeletionStatusError(error) })
    })
  }

  async function confirm(preview: RecordDeletionPreview) {
    if (!acknowledged) return
    setPhase({ step: 'submitting', preview })
    try {
      const operation = await executeRecordPermanentDeletion(recordId, {
        reservation_id: preview.reservation_id,
        deletion_request_token: preview.deletion_request_token,
      })
      if (mountedRef.current) track(operation)
    } catch (error: unknown) {
      if (!mountedRef.current || (error instanceof ApiError && error.status === 401)) return
      setPhase({ step: 'execute_failed', preview, failure: classifyRecordDeletionExecuteError(error) })
    }
  }

  function close() {
    if (busy) return
    // 删除已受理后当前页面的记录即将不存在，关闭即离开。
    if (accepted) navigate(exitPath)
    else onClose()
  }

  const preview = phase.step === 'review' || phase.step === 'submitting' || phase.step === 'execute_failed' ? phase.preview : null
  const failure = phase.step === 'preview_failed' || phase.step === 'execute_failed' || phase.step === 'status_failed' ? phase.failure : null

  let actions: ReactNode
  if (phase.step === 'intro' || phase.step === 'previewing') {
    actions = (
      <>
        <Button variant="secondary" disabled={busy} onClick={close}>取消</Button>
        <Button variant="primary" disabled={busy} onClick={() => void loadPreview()}>
          {phase.step === 'previewing' ? '正在获取预览…' : '获取删除预览'}
        </Button>
      </>
    )
  } else if (phase.step === 'cleared') {
    actions = <Button variant="secondary" onClick={close}>关闭</Button>
  } else if (phase.step === 'preview_failed') {
    actions = (
      <>
        <Button variant="secondary" onClick={close}>关闭</Button>
        {phase.failure.retry === 'review' ? <Button variant="primary" onClick={() => void loadPreview()}>重新获取预览</Button> : null}
      </>
    )
  } else if (phase.step === 'review' || phase.step === 'submitting' || phase.step === 'execute_failed') {
    const retry = phase.step === 'execute_failed' ? phase.failure.retry : null
    actions = (
      <>
        <Button variant="secondary" disabled={busy} onClick={close}>取消</Button>
        {retry === 'review' ? (
          <Button variant="primary" onClick={() => void loadPreview()}>重新获取预览</Button>
        ) : retry === 'none' ? null : (
          <Button variant="danger" disabled={busy || !acknowledged} onClick={() => void confirm(phase.preview)}>
            {phase.step === 'submitting' ? '正在提交…' : retry === 'same' ? '重试确认' : '确认永久删除'}
          </Button>
        )}
      </>
    )
  } else if (phase.step === 'status_failed') {
    actions = (
      <>
        <Button variant="secondary" onClick={close}>{exitLabel}</Button>
        {phase.failure.retry === 'status' ? <Button variant="primary" onClick={() => track(phase.operation)}>重新读取状态</Button> : null}
      </>
    )
  } else {
    actions = <Button variant={phase.step === 'purged' ? 'primary' : 'secondary'} onClick={close}>{exitLabel}</Button>
  }

  return (
    <Modal
      open
      onClose={close}
      title="永久删除记录"
      dialogRole="alertdialog"
      size="md"
      closeDisabled={busy}
      persistent={preview !== null && !busy}
      footer={<div className="record-deletion-dialog__actions">{actions}</div>}
    >
      <div className="record-deletion-dialog page-stack">
        <p className="record-deletion-dialog__target">
          <span className="record-deletion-dialog__target-label">记录</span>
          <span className="record-deletion-dialog__target-title">{recordTitle || recordId}</span>
        </p>
        {accepted || phase.step === 'cleared' ? null : <RecordDeletionOnlineOnlyNotice />}
        {phase.step === 'cleared' ? (
          <p ref={statusRef} tabIndex={-1} className="record-muted" role="status">
            记录内容已在当前页面收起（可能已在其他地方删除，或访问已变化），未提交删除请求。
          </p>
        ) : null}
        {preview ? (
          <>
            <RecordDeletionDisclosure preview={preview} />
            {phase.step !== 'execute_failed' || phase.failure.retry === 'same' ? (
              <label className="record-deletion-dialog__ack" htmlFor={ackId}>
                <input
                  id={ackId}
                  type="checkbox"
                  checked={acknowledged}
                  disabled={busy}
                  onChange={(event) => setAcknowledged(event.target.checked)}
                />
                我已了解这条记录将从在线系统永久删除
              </label>
            ) : null}
          </>
        ) : null}
        {phase.step === 'submitting' ? <p ref={statusRef} tabIndex={-1} className="record-muted" role="status">正在提交删除请求…</p> : null}
        {phase.step === 'purging' ? (
          <p ref={statusRef} tabIndex={-1} className="record-deletion-dialog__progress" role="status">
            正在在线删除…删除已受理，关闭页面后服务端仍会继续完成。
          </p>
        ) : null}
        {phase.step === 'purged' ? (
          <p ref={statusRef} tabIndex={-1} className="record-deletion-dialog__done" role="status">
            已从在线系统删除。备份、已下载文件与外部副本可能仍然保留。
          </p>
        ) : null}
        {failure ? <p className="watchtower-runtime-error" role="alert">{failure.message}</p> : null}
      </div>
    </Modal>
  )
}
