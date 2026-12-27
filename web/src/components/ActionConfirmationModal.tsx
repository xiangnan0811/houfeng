import type { ReactNode } from 'react'
import { Icon } from '../ui'
import { Button, Modal } from './atoms'
import './shared.css'

export type ActionConfirmationModalProps = {
  open: boolean
  title: string
  current: string
  result: string
  impact: string
  unchanged: string
  confirmLabel: string
  cancelLabel?: string
  error?: string | null
  disabled?: boolean
  cancelDisabled?: boolean
  /** 进行中不可关闭：右上角关闭真正禁用，Esc 与遮罩点击不再关闭。默认保持可关闭。 */
  closeDisabled?: boolean
  onConfirm: () => void
  onCancel: () => void
  children?: ReactNode
}

/** 先说会变成什么，再说代价，最后说不受影响的部分。 */
export function ActionConfirmationModal({ open, title, current, result, impact, unchanged, confirmLabel, cancelLabel, error = null, disabled = false, cancelDisabled, closeDisabled = false, onConfirm, onCancel, children }: ActionConfirmationModalProps) {
  return (
    <Modal open={open} onClose={onCancel} title={title} dialogRole="alertdialog" size="md" closeDisabled={closeDisabled} contentClassName="hf-confirm-modal"
      footer={<>
        <Button variant="ghost" disabled={cancelDisabled ?? disabled} onClick={onCancel}>{cancelLabel ?? '取消'}</Button>
        <Button variant="primary" disabled={disabled} onClick={onConfirm}>{confirmLabel}</Button>
      </>}>
      <div className="hf-confirm">
        <p className="hf-confirm__from">{current}</p>
        <p className="hf-confirm__to">{result.replace(/^操作后[：:]\s*/, '')}</p>
        <ul>
          <li><Icon name="alert" size={15} /><span>{impact}</span></li>
          <li><Icon name="lock" size={15} /><span>{unchanged}</span></li>
        </ul>
        {children}
        {error ? <p className="hf-confirm__error" role="alert">{error}</p> : null}
      </div>
    </Modal>
  )
}
