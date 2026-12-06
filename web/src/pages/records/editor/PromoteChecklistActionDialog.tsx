import { useEffect, useId, useRef, useState, type ReactNode } from 'react'

import { Button, Modal } from '../../../components/atoms'
import { extractTaskItems } from '../../../lib/documentMarkdown'
import type { RecordActionPromotionPhase } from '../workspace/useRecordCollaboration'

type PromoteChecklistActionDialogProps = {
  open: boolean
  source: string
  phase: RecordActionPromotionPhase
  /** 本次提升首次提交时冻结的原标题；没有进行中的提升或协作权限失效时为 null。 */
  operationTitle: string | null
  /** 其他协作写入进行中：重试按钮暂不可用。 */
  retryBlocked?: boolean
  onClose: () => void
  onConfirm: (values: { title: string; details: string }) => void
  onRetryConfirmation: () => void
  onRetryRefresh: () => void
}

type PhaseFlags = Partial<Record<RecordActionPromotionPhase, true>>

// 用户可以选择、预览的阶段；其余阶段请求已发出或不可用，选择与预览都冻结。
const SELECTABLE: PhaseFlags = { waiting: true, ready: true, rejected: true }
// 请求已发出后的进行中阶段：不可关闭、不可重复提交。
const IN_FLIGHT: PhaseFlags = { submitting: true, refreshing: true }
// 服务端已确认创建：冻结标题用已创建的表述。
const CREATED: PhaseFlags = { refreshing: true, 'refresh-failed': true, created: true }
// 由用户操作引起的阶段变化：焦点落在本阶段的状态提示上，避免停在已禁用或已消失的控件。
// waiting → ready / unavailable 是协作数据首次读取结束，不属于此列，焦点保持原处。
const OPERATIONAL: PhaseFlags = {
  submitting: true,
  rejected: true,
  unconfirmed: true,
  refreshing: true,
  'refresh-failed': true,
  created: true,
}

const PROGRESS_COPY: Partial<Record<RecordActionPromotionPhase, string>> = {
  submitting: '正在创建行动项',
  refreshing: '行动项已创建，正在刷新列表',
  created: '行动项已创建',
}

export function PromoteChecklistActionDialog({
  open,
  source,
  phase,
  operationTitle,
  retryBlocked = false,
  onClose,
  onConfirm,
  onRetryConfirmation,
  onRetryRefresh,
}: PromoteChecklistActionDialogProps) {
  const items = extractTaskItems(source)
  const [selected, setSelected] = useState(0)
  const [previewed, setPreviewed] = useState(false)
  // 本次打开内由确认按钮发起的提交：只有它保留原选择器；重试确认或重新打开时只显示冻结的原标题。
  const [submittedHere, setSubmittedHere] = useState(false)
  const [seen, setSeen] = useState({ open, phase })
  // 重新打开或协作不可用时丢弃上一次的选择与预览，不把旧意图带进新的确认。
  if (seen.open !== open || seen.phase !== phase) {
    if ((open && !seen.open) || phase === 'unavailable') {
      setSelected(0)
      setPreviewed(false)
    }
    if ((open && !seen.open) || phase !== 'submitting') setSubmittedHere(false)
    setSeen({ open, phase })
  }
  const waitingId = useId()
  const retryBlockedId = useId()
  const messageRef = useRef<HTMLParagraphElement>(null)
  const confirmRef = useRef<HTMLButtonElement>(null)
  const previewRef = useRef<HTMLButtonElement>(null)
  const focusAfterPreviewRef = useRef(false)
  const phaseRef = useRef(phase)
  useEffect(() => {
    const previous = phaseRef.current
    phaseRef.current = phase
    if (!open || previous === phase) return
    if (OPERATIONAL[phase]) {
      messageRef.current?.focus()
      return
    }
    // 协作读取结束或权限失效时不抢焦点；只有原焦点所在控件已随新状态消失，才补到对话框内的提示或动作按钮。
    const fallback = messageRef.current ?? confirmRef.current ?? previewRef.current
    const dialog = fallback?.closest('[role="alertdialog"]')
    if (fallback && dialog && !dialog.contains(document.activeElement)) fallback.focus()
  }, [open, phase])
  useEffect(() => {
    // 预览按钮点击后即被确认按钮替换：焦点接到可用的确认按钮，协作未就绪时接到读取提示。
    if (!previewed || !focusAfterPreviewRef.current) return
    focusAfterPreviewRef.current = false
    const confirm = confirmRef.current
    ;(confirm && !confirm.disabled ? confirm : messageRef.current)?.focus()
  }, [previewed])

  const current = items[selected]
  const selectable = SELECTABLE[phase] === true
  const inFlight = IN_FLIGHT[phase] === true
  const unavailable = phase === 'unavailable'
  const created = CREATED[phase] === true
  const showPicker = selectable || (phase === 'submitting' && submittedHere)
  const canConfirm = phase === 'ready' || phase === 'rejected'
  const progress = PROGRESS_COPY[phase]
  const dismissLabel = phase === 'unconfirmed' || created ? '返回编辑' : '取消'
  const retryDescribedBy = retryBlocked ? retryBlockedId : undefined

  let message: ReactNode = null
  if (unavailable) {
    message = <p ref={messageRef} className="text-muted" role="status" tabIndex={-1}>当前无法创建行动项</p>
  } else if (progress) {
    message = <p ref={messageRef} className="text-muted" role="status" tabIndex={-1}>{progress}</p>
  } else if (phase === 'rejected') {
    message = <p ref={messageRef} className="inline-alert err" role="alert" tabIndex={-1}>未能创建行动项</p>
  } else if (phase === 'unconfirmed') {
    message = <p ref={messageRef} className="inline-alert warn" role="alert" tabIndex={-1}>暂无法确认行动项是否已创建</p>
  } else if (phase === 'refresh-failed') {
    message = <p ref={messageRef} className="inline-alert warn" role="status" tabIndex={-1}>行动项已创建，列表暂未刷新</p>
  } else if (phase === 'waiting' && current) {
    message = <p id={waitingId} ref={messageRef} className="text-muted" role="status" tabIndex={-1}>正在读取协作数据</p>
  }

  let body: ReactNode = null
  if (showPicker) {
    body = items.length === 0 ? <p>当前正文没有可提升的勾选条目。</p> : (
      <>
        <fieldset className="action-confirm__callouts" disabled={!selectable}>
          <legend>选择勾选条目</legend>
          {items.map((item, index) => (
            <label key={`${item.text}-${index}`}>
              <input
                type="radio"
                name="promote-item"
                checked={selected === index}
                onChange={() => {
                  setSelected(index)
                  setPreviewed(false)
                }}
              />
              <span>{item.text}</span>
            </label>
          ))}
        </fieldset>
        {previewed && current ? (
          <p className="inline-alert info">
            {`将创建标题为“${current.text}”的行动项。确认后不会改写正文，也不会勾选或删除该条目。`}
          </p>
        ) : (
          <p className="text-muted">提升前必须预览并确认，正文保持不变。</p>
        )}
      </>
    )
  } else if (!unavailable && operationTitle !== null) {
    // 恢复阶段只呈现首次提交时冻结的原标题，不读取当前正文的勾选条目。
    body = (
      <p className="inline-alert info">
        {created
          ? `已创建标题为“${operationTitle}”的行动项。正文未改写，该条目也未被勾选或删除。`
          : `待确认标题为“${operationTitle}”的行动项。重试确认沿用原请求，正文保持不变。`}
      </p>
    )
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="提升为行动项"
      size="md"
      dialogRole="alertdialog"
      closeDisabled={inFlight}
      footer={
        <div className="page-form-actions">
          <Button variant="ghost" disabled={inFlight} onClick={onClose}>{dismissLabel}</Button>
          {selectable && current && !previewed ? (
            <Button
              ref={previewRef}
              variant="secondary"
              onClick={() => {
                focusAfterPreviewRef.current = true
                setPreviewed(true)
              }}
            >
              预览行动项
            </Button>
          ) : null}
          {showPicker && current && previewed ? (
            <Button
              ref={confirmRef}
              disabled={!canConfirm}
              aria-describedby={phase === 'waiting' ? waitingId : undefined}
              onClick={() => {
                if (!canConfirm) return
                setSubmittedHere(true)
                onConfirm({ title: current.text, details: current.text })
              }}
            >
              确认创建行动项
            </Button>
          ) : null}
          {phase === 'unconfirmed' ? (
            <Button disabled={retryBlocked} aria-describedby={retryDescribedBy} onClick={onRetryConfirmation}>
              重试确认
            </Button>
          ) : null}
          {phase === 'refresh-failed' ? (
            <Button disabled={retryBlocked} aria-describedby={retryDescribedBy} onClick={onRetryRefresh}>
              重试读取行动项
            </Button>
          ) : null}
        </div>
      }
    >
      <div className="action-confirm__body">
        {body}
        {message}
        {retryBlocked && (phase === 'unconfirmed' || phase === 'refresh-failed') ? (
          <p id={retryBlockedId} className="text-muted">其他协作操作进行中，完成后可重试</p>
        ) : null}
      </div>
    </Modal>
  )
}
