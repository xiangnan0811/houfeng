import { visualAttrs } from '../../ui/visualAttrs'
import { type FormEvent, useId, useRef, useState } from 'react'

import { Facts, MoreLink, Panel, State, toneOf } from '../../ui'
import { Timestamp } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { ApiError } from '../../lib/apiRequest'
import { recordTrashPolicyErrorMessage, updateRecordTrashPolicy } from '../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyStatus } from '../../lib/types'
import {
  buildRecordTrashUpdate,
  RECORD_TRASH_STATE_COPY,
  formatDecimalBytes,
  formatExactBytes,
  managedUsagePercent,
  recordTrashCleanupActive,
  recordTrashDraft,
  type RecordTrashDraft,
  type RecordTrashDraftErrors,
} from '../records/trash/recordTrashPresentation'
import { useRecordTrashPolicy } from '../records/trash/useRecordTrashPolicy'
import { recordTrashPagePath } from '../records/trash/recordTrashRoutes'
import { Forbidden } from './Forbidden'
import { Message, ShortTime, UnitInput } from './parts'
import { RecordTrashActivation, type RecordTrashActivationReread } from './RecordTrashActivation'

type DraftSlot = { version: number; draft: RecordTrashDraft }

/**
 * 回收站保留规则：以读取到的 version 保存，冲突时载入最新规则而不静默覆盖。
 * permanentDeleteSupported 来自会话的部署能力，只影响不支持自动清理时的指引。
 */
export function RecordTrashSettingsSection({ permanentDeleteSupported }: { permanentDeleteSupported: boolean }) {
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
  const formRef = useRef<HTMLFormElement>(null)

  const status: RecordTrashPolicyStatus | null = load.phase === 'forbidden' ? null : load.status
  // 草稿绑定读取到的 version；服务端规则变化（保存、冲突重读）后改用新规则。
  const draft = status && slot?.version === status.version ? slot.draft : status ? recordTrashDraft(status) : null

  if (load.phase === 'forbidden') return <Forbidden kind="record-trash" />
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
      formRef.current?.querySelector<HTMLInputElement>(built.errors.retentionDays ? '[name=days]' : '[name=capacity]')?.focus()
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

  const usage = managedUsagePercent(status)
  const cleaning = recordTrashCleanupActive(status)
  const over = status.managed_bytes !== null && status.managed_bytes > status.capacity_bytes
  const bytes = (value: number | null) => <span title={value === null ? undefined : formatExactBytes(value)}>{formatDecimalBytes(value)}</span>

  return (
    <div className="st-backup st-backup--trash" aria-busy={load.phase === 'loading'}>
      <Panel
        title="回收站"
        meta={activationUnconfirmed ? null : <State tone={toneOf(copy.tone)}>{copy.label}</State>}
        action={<MoreLink to={recordTrashPagePath()}>管理回收站</MoreLink>}
      >
        {load.phase === 'error' ? <Message tone="error">{load.message} <button type="button" className="btn-text" onClick={reload}>重试</button></Message> : null}
        {activationUnconfirmed ? <p className="st-foot">正在核对自动清理的实际状态…</p> : (
          <>
            <div className="st-capacity">
              <span>可管理占用</span>
              <b>{bytes(status.managed_bytes)}</b>
              <small>{usage === null ? '占用未知' : over ? '已超出上限' : `${usage}%`}，上限 {bytes(status.capacity_bytes)}</small>
              <span className={over ? 'st-capacity__bar is-over' : 'st-capacity__bar'} {...(usage === null ? { 'aria-hidden': true } : { role: 'meter', 'aria-label': '可管理占用比例', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': usage })}><i {...visualAttrs({ width: `${usage ?? 0}%` })} /></span>
            </div>
            <Facts
              columns={3}
              items={[
                { label: '记录数', value: <>{status.total_count === null ? '未知' : `${status.total_count} 条`}{status.overdue_count ? <small className="st-warn">{status.overdue_count} 条已到期</small> : null}</> },
                { label: '回收站合计', value: bytes(status.total_bytes) },
                { label: '受保护', value: <>{bytes(status.protected_bytes)}{status.protected_count !== null ? ` · ${status.protected_count} 条` : ''}</> },
                { label: '待物理清理', value: status.pending_count === null ? '未知' : `${status.pending_count} 项` },
                { label: '已物理释放', value: bytes(status.physical_released_bytes) },
                status.enabled && { label: '宽限期内', value: status.grace_count === null ? '未知' : `${status.grace_count} 条` },
                cleaning && { label: '最早到期', value: status.next_expiry_at ? <Timestamp value={status.next_expiry_at} mode="relative" /> : '暂无可清理记录' },
                cleaning && { label: '最早可能自动清理', value: status.earliest_cleanup_at ? <Timestamp value={status.earliest_cleanup_at} mode="relative" /> : '暂无' },
                status.enabled && status.enabled_at && { label: '本次启用', value: <ShortTime value={status.enabled_at} /> },
                status.first_enabled_at && { label: '首次启用', value: <ShortTime value={status.first_enabled_at} /> },
              ]}
            />
            {status.status === 'blocked' || unavailable ? <Message tone="notice">{copy.description}</Message> : null}
          </>
        )}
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
      </Panel>

      <form ref={formRef} onSubmit={(event) => void handleSubmit(event)} aria-label="保留规则" noValidate>
        <Panel title="保留规则">
          <div className="st-form">
            <label className="st-field"><span>保留天数</span>
              <UnitInput wide unit="天" name="days" aria-label="保留天数" aria-describedby={daysHintId} invalid={!!errors.retentionDays} disabled={unavailable} readOnly={locked} value={draft.retentionDays} onChange={(event) => patch({ retentionDays: event.target.value })} />
              <small id={daysHintId} className={errors.retentionDays ? 'is-error' : undefined}>{errors.retentionDays ?? '1–36,500 天，默认 30 天'}</small>
            </label>
            <label className="st-field"><span>容量上限</span>
              <UnitInput wide unit="MB" name="capacity" aria-label="容量上限" aria-describedby={capacityHintId} invalid={!!errors.capacityMb} disabled={unavailable} readOnly={locked} value={draft.capacityMb} onChange={(event) => patch({ capacityMb: event.target.value })} />
              <small id={capacityHintId} className={errors.capacityMb ? 'is-error' : undefined}>{errors.capacityMb ?? '1–1,000,000,000 MB，默认 1,000 MB'}</small>
            </label>
            <p className="st-foot">1 MB 按 1,000,000 字节计。修改规则不会缩短已冻结的宽限期，新移入的记录至少保留 24 小时。</p>
          </div>
          <footer className="st-panel__foot">
            {unavailable ? <Message tone="notice">策略不可用时不能保存规则。</Message> : null}
            {conflictText ? <Message tone="error">{conflictText}</Message> : null}
            {message ? <Message tone={message.tone}>{message.text}</Message> : dirty && !conflictText ? <span className="st-dim st-push">有未保存的修改</span> : null}
            <button className={dirty ? 'btn primary' : 'btn secondary'} type="submit" disabled={locked || unavailable || load.phase === 'loading'}>{saving ? '保存中…' : '保存规则'}</button>
          </footer>
        </Panel>
      </form>
    </div>
  )
}
