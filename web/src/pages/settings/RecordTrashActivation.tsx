import { useState } from 'react'
import { useNavigate } from 'react-router-dom'

import { Badge, Button, Modal, Toggle } from '../../components/atoms'
import { ApiError } from '../../lib/apiRequest'
import {
  recordTrashActivationOutcomeUnknown,
  recordTrashPolicyErrorMessage,
  setRecordTrashActivation,
} from '../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyStatus } from '../../lib/types'
import { formatDecimalBytes, recordTrashBoundary } from '../records/trash/recordTrashPresentation'
import { recordTrashPagePath } from '../records/trash/recordTrashRoutes'

type BoundaryChoice = 'defer' | 'view' | 'suggested'

export type RecordTrashActivationReread = 'conflict' | 'unconfirmed'

type RecordTrashActivationProps = {
  status: RecordTrashPolicyStatus
  /** 规则保存进行中或重读未完成时不能切换。 */
  locked: boolean
  /** 当前部署是否提供手动永久删除；决定不支持自动清理时的指引。 */
  permanentDeleteSupported: boolean
  onActivated: (previous: RecordTrashPolicyStatus, updated: RecordTrashPolicyStatus) => void
  /**
   * 需要重读已保存的状态：conflict 版本或回收站状态已变化，由用户重新决定；
   * unconfirmed 请求可能已提交但响应丢失或无效，重读前不能把开关当作旧值。
   */
  onReread: (reason: RecordTrashActivationReread) => void
}

/**
 * 自动清理开关，与保存规则相互独立。
 * 空回收站直接启用；有记录但都在规则内时内联说明完整宽限期并直接启用；
 * 已有到期或超容量记录（或统计未知）时先弹出选择，用户选择启用方式前不会发出启用请求。
 * 关闭始终可用，即使运行条件不健康。切换结果不确定时先重读，读回前不显示开关的旧状态。
 */
export function RecordTrashActivation({ status, locked, permanentDeleteSupported, onActivated, onReread }: RecordTrashActivationProps) {
  const navigate = useNavigate()
  const [submitting, setSubmitting] = useState<BoundaryChoice | 'direct' | null>(null)
  const [dialogOpen, setDialogOpen] = useState(false)
  const [message, setMessage] = useState<{ tone: 'error' | 'success'; text: string } | null>(null)
  // 结果不确定时的状态对象；父组件重读成功后会换成新对象，此前开关不算已确定。
  const [unconfirmedFrom, setUnconfirmedFrom] = useState<RecordTrashPolicyStatus | null>(null)
  const boundary = recordTrashBoundary(status)
  const busy = submitting !== null
  const canEnable = status.status !== 'unavailable'
  const settling = unconfirmedFrom === status

  async function apply(enabled: boolean, acknowledged: boolean, choice: BoundaryChoice | 'direct') {
    setSubmitting(choice)
    setMessage(null)
    setUnconfirmedFrom(null)
    try {
      const updated = await setRecordTrashActivation({ version: status.version, enabled, acknowledged })
      setDialogOpen(false)
      onActivated(status, updated)
      setMessage({ tone: 'success', text: updated.enabled ? '自动清理已启用' : '自动清理已关闭' })
      if (updated.enabled && choice === 'view') navigate(recordTrashPagePath({ review: 'activation' }))
      if (updated.enabled && choice === 'suggested') navigate(recordTrashPagePath({ review: 'activation', select: 'suggested' }))
    } catch (error: unknown) {
      setDialogOpen(false)
      if (recordTrashActivationOutcomeUnknown(error)) {
        // 提交可能已经生效（例如响应丢失）：不报“失败”，也不自动重发，重读已保存的版本与开关状态。
        setUnconfirmedFrom(status)
        onReread('unconfirmed')
        return
      }
      setMessage({ tone: 'error', text: recordTrashPolicyErrorMessage(error, 'activate') })
      if (error instanceof ApiError && error.status === 409) onReread('conflict')
    } finally {
      setSubmitting(null)
    }
  }

  function toggle(next: boolean) {
    if (busy || locked || settling) return
    setMessage(null)
    setUnconfirmedFrom(null)
    if (!next) {
      void apply(false, false, 'direct')
      return
    }
    if (!canEnable) return
    if (boundary === 'attention' || boundary === 'unknown') {
      setDialogOpen(true)
      return
    }
    void apply(true, false, 'direct')
  }

  if (!status.supported) {
    return (
      <div className="record-trash-activation">
        <p className="record-trash-activation__note">
          {permanentDeleteSupported
            ? '当前部署不支持自动清理。回收站记录不会被自动删除，可在回收站管理页恢复或手动永久删除。'
            : '当前部署不支持自动清理，也不提供永久删除。回收站记录会一直保留，可在回收站管理页恢复。'}
        </p>
      </div>
    )
  }

  return (
    <div className="record-trash-activation">
      <div className="record-trash-activation__row">
        <div className="record-trash-activation__copy">
          <span className="record-trash-activation__label">自动清理回收站</span>
          <span className="record-trash-activation__hint">
            {settling
              ? '上次切换的结果未确认，正在核对已保存的状态。'
              : status.enabled
                ? '关闭后不再发起新的自动清理；已经开始的清理会继续完成。再次启用时，现有记录会重新获得完整宽限期。'
                : '默认关闭。启用后按保留期限与容量上限自动永久删除记录，受保护数据除外。'}
          </span>
        </div>
        {settling ? (
          <Badge variant="state" tone="alert" withDot>结果未确认</Badge>
        ) : (
          <Toggle
            checked={status.enabled}
            label="自动清理回收站"
            disabled={busy || locked || (!status.enabled && !canEnable)}
            onChange={toggle}
          />
        )}
      </div>
      {settling ? (
        <p className="settings-save-footer__message settings-save-footer__message--error" role="alert" data-testid="record-trash-activation-unconfirmed">
          切换自动清理的结果未确认，可能已经生效。正在重新读取已保存的状态，读取成功前不能再次切换。
        </p>
      ) : null}
      {unconfirmedFrom !== null && !settling ? (
        <p className="settings-save-footer__message" role="status" data-testid="record-trash-activation-unconfirmed">
          已重新读取已保存的状态：自动清理当前{status.enabled ? '已启用' : '未启用'}。如与预期不同，请按当前状态重新操作。
        </p>
      ) : null}
      {!settling && !status.enabled && boundary === 'within' ? (
        <p className="record-trash-activation__note" data-testid="record-trash-grace-note">
          启用后，回收站中现有的 {status.total_count} 条记录从启用时起获得完整 {status.retention_days} 天保留期，期满前不会被自动删除；之后移入的记录至少保留 24 小时。
        </p>
      ) : null}
      {!settling && !status.enabled && boundary === 'empty' ? (
        <p className="record-trash-activation__note">回收站当前为空。启用后，新移入的记录按规则保留，至少 24 小时。</p>
      ) : null}
      {!settling && !status.enabled && !canEnable ? (
        <p className="record-trash-activation__note">策略不可用时不能启用自动清理。</p>
      ) : null}
      {submitting === 'direct' ? <p className="record-trash-activation__note" role="status">正在切换自动清理…</p> : null}
      {message ? (
        <p
          className={`settings-save-footer__message settings-save-footer__message--${message.tone}`}
          role={message.tone === 'error' ? 'alert' : 'status'}
        >
          {message.text}
        </p>
      ) : null}
      {dialogOpen ? (
        <Modal
          open
          onClose={() => { if (!busy) setDialogOpen(false) }}
          title="回收站已有需要处理的记录"
          dialogRole="alertdialog"
          size="md"
          closeDisabled={busy}
          footer={(
            <div className="record-trash-activation__choices">
              <Button variant="ghost" disabled={busy} onClick={() => setDialogOpen(false)}>取消</Button>
              <Button variant="secondary" disabled={busy} onClick={() => void apply(true, true, 'defer')}>
                {submitting === 'defer' ? '正在启用…' : '启用，稍后处理'}
              </Button>
              <Button variant="secondary" disabled={busy} onClick={() => void apply(true, true, 'view')}>
                {submitting === 'view' ? '正在启用…' : '启用并查看回收站'}
              </Button>
              <Button variant="primary" disabled={busy} onClick={() => void apply(true, true, 'suggested')}>
                {submitting === 'suggested' ? '正在启用…' : '启用并立即处理建议项'}
              </Button>
            </div>
          )}
        >
          <div className="page-stack record-trash-activation__dialog">
            {boundary === 'unknown' ? (
              <p className="record-muted">暂时无法确认回收站中是否有已到期或超出容量的记录。</p>
            ) : (
              <dl className="record-trash-facts" aria-label="需要处理的情况">
                <div className="record-trash-facts__item">
                  <dt>已到期</dt>
                  <dd>{status.overdue_count} 条</dd>
                </div>
                <div className="record-trash-facts__item">
                  <dt>超出容量</dt>
                  <dd>{status.over_capacity_bytes ? formatDecimalBytes(status.over_capacity_bytes) : '未超出'}</dd>
                </div>
                <div className="record-trash-facts__item">
                  <dt>回收站合计</dt>
                  <dd>{status.total_count} 条</dd>
                </div>
              </dl>
            )}
            <p className="record-muted">
              启用后，回收站中现有的记录从现在起获得完整 {status.retention_days} 天宽限期，宽限期内不会被自动删除。期满后，到期记录与超出容量时最早移入的记录会被自动永久删除。
            </p>
            <ul className="record-trash-activation__options">
              <li><strong>启用，稍后处理</strong>：只启用，现有记录享受完整宽限期。</li>
              <li><strong>启用并查看回收站</strong>：启用后打开回收站，自行决定恢复或删除。</li>
              <li><strong>启用并立即处理建议项</strong>：启用后打开回收站并预选建议处理的记录；可修改选择，永久删除前仍需再次确认。</li>
            </ul>
            <p className="record-muted">取消或关闭此对话框不会启用自动清理。</p>
          </div>
        </Modal>
      ) : null}
    </div>
  )
}
