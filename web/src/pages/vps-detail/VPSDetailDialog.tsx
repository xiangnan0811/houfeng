import type { ReactNode } from 'react'

import { Button } from '../../components/atoms'
import { Modal, type ModalProps } from '../../components/atoms/Modal'
import './VPSDialogs.css'

type Template = 'decision' | 'form' | 'objects'

/** 编辑与关联在右侧抽屉里进行，页面上下文保持可见；只有续费决策是居中的小窗。 */
export function VPSDetailDialog({ template, contentClassName, ...props }: ModalProps & { template?: Template }) {
  const size = props.size ?? (template === 'decision' ? 'md' : template === 'objects' || contentClassName?.includes('--facts') ? 'lg' : undefined)
  return <Modal {...props} {...(size ? { size } : {})} contentClassName={['as-dialog', template !== 'decision' && 'hf-sheet', contentClassName].filter(Boolean).join(' ')} />
}

export function VPSDialogActions({ formId, onCancel, submitting, disabled = false, submitLabel, submittingLabel, cancelLabel = '取消', error, notice }: {
  formId: string
  onCancel: () => void
  submitting: boolean
  disabled?: boolean
  submitLabel: string
  submittingLabel?: string
  cancelLabel?: string
  error?: string | null
  notice?: string | null
}) {
  const busy = submittingLabel ?? (submitLabel.includes('创建') ? '创建中…' : submitLabel.includes('关联') ? '关联中…' : '保存中…')
  return (
    <>
      <p className={error ? 'as-dialog__say is-error' : 'as-dialog__say'} {...(error ? { role: 'alert' } : notice ? { role: 'status' } : {})}>{error || notice}</p>
      <Button type="button" variant="secondary" disabled={submitting} onClick={onCancel}>{cancelLabel}</Button>
      <Button type="submit" form={formId} disabled={submitting || disabled}>{submitting ? busy : submitLabel}</Button>
    </>
  )
}

/** 抽屉表单的一组字段：左侧组名，右侧两列。 */
export function VPSFormSection({ title, children }: { title: string; children: ReactNode }) {
  return <section className="as-form__group"><h4>{title}</h4><div className="as-form__fields">{children}</div></section>
}
