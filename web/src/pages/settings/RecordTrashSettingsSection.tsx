import { type FormEvent, useId, useRef, useState } from 'react'

import { Badge } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { ApiError } from '../../lib/apiRequest'
import { recordTrashPolicyErrorMessage, updateRecordTrashPolicy } from '../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyStatus } from '../../lib/types'
import { RecordTrashPolicyFacts } from '../records/trash/RecordTrashPolicyFacts'
import {
  buildRecordTrashUpdate,
  RECORD_TRASH_STATE_COPY,
  recordTrashDraft,
  type RecordTrashDraft,
  type RecordTrashDraftErrors,
} from '../records/trash/recordTrashPresentation'
import { useRecordTrashPolicy } from '../records/trash/useRecordTrashPolicy'
import { RecordTrashActivation, type RecordTrashActivationReread } from './RecordTrashActivation'

type DraftSlot = { version: number; draft: RecordTrashDraft }

/**
 * 回收站保留规则：以读取到的 version 保存，冲突时载入最新规则而不静默覆盖。
 * permanentDeleteSupported 来自会话的部署能力，只影响不支持自动清理时的指引。
 */
export function RecordTrashSettingsSection({ permanentDeleteSupported }: { permanentDeleteSupported: boolean }) {
  const headingId = useId()
  const daysHintId = useId()
  const capacityHintId = useId()
  const { load, reload, replace } = useRecordTrashPolicy()
  const [slot, setSlot] = useState<DraftSlot | null>(null)
  const [errors, setErrors] = useState<RecordTrashDraftErrors>({})
  const [saving, setSaving] = useState(false)
  const [message, setMessage] = useState<{ tone: 'error' | 'success'; text: string } | null>(null)
  // 保存冲突时的旧状态对象；只有之后成功读取到新的状态才算载入了最新规则。
  const [conflict, setConflict] = useState<RecordTrashPolicyStatus | null>(null)
  // 切换自动清理遇到 409 或结果不确定时的旧状态；重读成功前不能再次切换。
  const [activationReread, setActivationReread] = useState<{ previous: RecordTrashPolicyStatus; reason: RecordTrashActivationReread } | null>(null)
  const daysRef = useRef<HTMLInputElement>(null)
  const capacityRef = useRef<HTMLInputElement>(null)

  const status: RecordTrashPolicyStatus | null = load.phase === 'forbidden' ? null : load.status
  // 草稿绑定读取到的 version；服务端规则变化（保存、冲突重读）后改用新规则。
  const draft = status && slot?.version === status.version ? slot.draft : status ? recordTrashDraft(status) : null

  if (load.phase === 'forbidden') {
    return (
      <section className="settings-section" aria-labelledby={headingId}>
        <h2 className="ss-title" id={headingId}>无权管理回收站策略</h2>
        <p className="ss-desc">只有当前有效的主管理员可以查看和修改回收站保留规则。</p>
      </section>
    )
  }
  if (!status || !draft) {
    return load.phase === 'error' ? (
      <PageState
        kind="error"
        title="回收站策略不可用"
        description={load.message}
        action={<button type="button" className="btn sm secondary" onClick={reload}>重试</button>}
        surface="empty"
        compact
      />
    ) : <PageState kind="loading" title="正在加载回收站策略…" surface="empty" compact />
  }

  const copy = RECORD_TRASH_STATE_COPY[status.status]
  const unavailable = status.status === 'unavailable'
  const baseline = recordTrashDraft(status)
  const dirty = draft.retentionDays.trim() !== baseline.retentionDays || draft.capacityMb.trim() !== baseline.capacityMb
  const currentStatus = status
  const conflictPending = conflict !== null && !(load.phase === 'ready' && load.status !== conflict)
  const conflictText = conflict === null
    ? null
    : !conflictPending
      ? '规则已被其他会话修改，已载入最新规则，请确认后再保存。'
      : load.phase === 'error'
        ? '规则已被其他会话修改，最新规则读取失败。重新读取成功前不能保存。'
        : '规则已被其他会话修改，正在载入最新规则…'
  const activationPending = activationReread !== null && !(load.phase === 'ready' && load.status !== activationReread.previous)
  // 结果不确定时旧状态不再可信：重读成功前不显示旧的状态徽标。
  const activationUnconfirmed = activationPending && activationReread?.reason === 'unconfirmed'
  const locked = saving || conflictPending || activationPending

  function patch(next: Partial<RecordTrashDraft>) {
    setSlot({ version: currentStatus.version, draft: { ...(draft ?? baseline), ...next } })
    setErrors({})
    setMessage(null)
    setConflict(null)
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (locked || unavailable || load.phase === 'loading' || !draft) return
    const built = buildRecordTrashUpdate(draft, currentStatus.version)
    if (built.input === null) {
      setErrors(built.errors)
      setMessage(null)
      ;(built.errors.retentionDays ? daysRef : capacityRef).current?.focus()
      return
    }
    setSaving(true)
    setMessage(null)
    setConflict(null)
    try {
      const updated = await updateRecordTrashPolicy(built.input)
      replace(updated)
      setSlot(null)
      setMessage({ tone: 'success', text: '回收站规则已保存' })
    } catch (error: unknown) {
      if (error instanceof ApiError && error.status === 409) {
        // 版本已变化：立即提示冲突并重读；重读成功前保持只读，草稿随新 version 改用服务端规则。
        setSlot(null)
        setConflict(currentStatus)
        reload()
      } else {
        setMessage({ tone: 'error', text: recordTrashPolicyErrorMessage(error, 'save') })
      }
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="record-trash-settings">
      <section className="settings-section" aria-labelledby={headingId} aria-busy={load.phase === 'loading'}>
        <div className="record-trash-summary__head">
          <h2 className="ss-title record-trash-settings__title" id={headingId}>回收站保留</h2>
          {activationUnconfirmed ? null : <Badge variant="state" tone={copy.tone} withDot>{copy.label}</Badge>}
        </div>
        <p className="ss-desc">{activationUnconfirmed ? '正在核对自动清理的实际状态…' : copy.description}</p>
        {load.phase === 'error' ? (
          <div className="record-trash-summary__error">
            <p className="settings-save-footer__message settings-save-footer__message--error" role="alert">{load.message}</p>
            <button type="button" className="btn sm secondary" onClick={reload}>重试</button>
          </div>
        ) : null}
        {activationUnconfirmed ? null : <RecordTrashPolicyFacts status={status} />}
        <RecordTrashActivation
          status={status}
          locked={locked || load.phase === 'loading'}
          permanentDeleteSupported={permanentDeleteSupported}
          onActivated={(previous, updated) => {
            replace(updated)
            setActivationReread(null)
            // 开关与规则相互独立：规则未变时，未保存的规则草稿随新版本保留。
            setSlot((current) => current && current.version === previous.version
              && updated.retention_days === previous.retention_days && updated.capacity_bytes === previous.capacity_bytes
              ? { version: updated.version, draft: current.draft }
              : current)
          }}
          onReread={(reason) => {
            setActivationReread({ previous: currentStatus, reason })
            reload()
          }}
        />
      </section>

      <section className="settings-section" aria-labelledby={`${headingId}-rules`}>
        <form onSubmit={(event) => void handleSubmit(event)} aria-labelledby={`${headingId}-rules`} noValidate>
          <h2 className="ss-title" id={`${headingId}-rules`}>保留规则</h2>
          <p className="ss-desc">
            按逻辑占用计算，容量使用十进制 MB（1 MB = 1,000,000 字节）。修改规则不会缩短已冻结的宽限期，新移入的记录至少保留 24 小时；受保护的历史数据不计入可管理占用。
          </p>
          <div className="settings-row-group settings-row-group--2">
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${headingId}-days`}>保留天数</label>
              <span className="sr-value">
                <input
                  ref={daysRef}
                  id={`${headingId}-days`}
                  className={['input', 'input--compact', errors.retentionDays ? 'input--error' : ''].filter(Boolean).join(' ')}
                  inputMode="numeric"
                  autoComplete="off"
                  aria-invalid={errors.retentionDays ? true : undefined}
                  aria-describedby={daysHintId}
                  disabled={unavailable}
                  readOnly={locked}
                  value={draft.retentionDays}
                  onChange={(event) => patch({ retentionDays: event.target.value })}
                /> 天
              </span>
              <span className={errors.retentionDays ? 'input-field__error' : 'input-field__hint'} id={daysHintId}>
                {errors.retentionDays ?? '1–36,500 天，默认 30 天'}
              </span>
            </div>
            <div className="settings-row settings-row--block">
              <label className="sr-label" htmlFor={`${headingId}-capacity`}>容量上限</label>
              <span className="sr-value">
                <input
                  ref={capacityRef}
                  id={`${headingId}-capacity`}
                  className={['input', 'input--compact', 'record-trash-settings__capacity', errors.capacityMb ? 'input--error' : ''].filter(Boolean).join(' ')}
                  inputMode="numeric"
                  autoComplete="off"
                  aria-invalid={errors.capacityMb ? true : undefined}
                  aria-describedby={capacityHintId}
                  disabled={unavailable}
                  readOnly={locked}
                  value={draft.capacityMb}
                  onChange={(event) => patch({ capacityMb: event.target.value })}
                /> MB
              </span>
              <span className={errors.capacityMb ? 'input-field__error' : 'input-field__hint'} id={capacityHintId}>
                {errors.capacityMb ?? '1–1,000,000,000 MB，默认 1,000 MB'}
              </span>
            </div>
          </div>
          <div className="settings-save-footer subscription-settings__footer">
            {dirty ? <span className="settings-save-footer__hint">有未保存的修改</span> : null}
            <div>
              {unavailable ? <p className="settings-save-footer__message">策略不可用时不能保存规则。</p> : null}
              {conflictText ? (
                <p className="settings-save-footer__message settings-save-footer__message--error" role="alert">{conflictText}</p>
              ) : null}
              {message ? (
                <p
                  className={`settings-save-footer__message settings-save-footer__message--${message.tone}`}
                  role={message.tone === 'error' ? 'alert' : 'status'}
                >
                  {message.text}
                </p>
              ) : null}
            </div>
            <button className="btn md primary" type="submit" disabled={locked || unavailable || load.phase === 'loading'}>
              {saving ? '保存中…' : '保存规则'}
            </button>
          </div>
        </form>
      </section>
    </div>
  )
}
