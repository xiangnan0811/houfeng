import { useId, type FormEvent } from 'react'

import { Button, Input, Modal } from '../../components/atoms'
import type { MetadataFormState } from './types'

type Props = {
  open: boolean
  form: MetadataFormState
  submitting: boolean
  error: string | null
  canRebase: boolean
  onGroupChange: (value: string) => void
  onLabelChange: (value: string) => void
  onNoteChange: (value: string) => void
  onCancel: () => void
  onRebase: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}

export function TargetMetadataSheet({ open, form, submitting, error, canRebase, onGroupChange, onLabelChange, onNoteChange, onCancel, onRebase, onSubmit }: Props) {
  const formId = useId()
  return (
    <Modal
      open={open}
      onClose={onCancel}
      closeDisabled={submitting}
      title="标签与备注"
      contentClassName="hf-sheet td-sheet"
      footer={(
        <>
          <Button variant="ghost" disabled={submitting} onClick={onCancel}>取消</Button>
          <Button type="submit" form={formId} disabled={submitting}>{submitting ? '正在保存…' : '保存标签与备注'}</Button>
        </>
      )}
    >
      <form id={formId} className="td-form" onSubmit={onSubmit}>
        <Input label="分组" name="metadata-group" value={form.group} onChange={(event) => onGroupChange(event.target.value)} />
        <Input label="标签" name="metadata-labels" placeholder="用逗号分隔" value={form.labels} onChange={(event) => onLabelChange(event.target.value)} />
        <label className="input-field">
          <span className="input-field__label">备注</span>
          <textarea className="input" name="metadata-note" rows={8} value={form.note} onChange={(event) => onNoteChange(event.target.value)} />
        </label>
        {error ? <p className="td-form__error" role="alert" aria-live="assertive">{error}</p> : null}
        {canRebase ? (
          <div className="td-rebase">
            <span>资料在编辑期间已被更新。保留当前填写内容并以新版本为基准，再次保存会覆盖它。</span>
            <Button variant="secondary" size="sm" disabled={submitting} onClick={onRebase}>以当前版本为基准</Button>
          </div>
        ) : null}
      </form>
    </Modal>
  )
}
