import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'

import type { MonitoringInstanceRuntimeAction } from '../../components/monitoring-detail'
import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Button, Input, MonoDigits, Timestamp, type ButtonSize, type ButtonVariant } from '../../components/atoms'
import { requiresSharedImpactConfirmation } from '../../lib/assetLifecycle'
import type { MonitoringInstanceManagementReview, MonitoringInstanceRecord } from '../../lib/types'
import { Icon, type IconName } from '../../ui'
import { visualAttrs } from '../../ui/visualAttrs'
import { AgentUpgradePlanDialog } from '../agent-upgrades/AgentUpgradePlanDialog'
import { AgentUpgradeSetupDialog } from '../agent-upgrades/AgentUpgradeSetupDialog'
import { agentUpgradeBatchPath, agentUpgradeInstanceHistoryPath } from '../agent-upgrades/agentUpgradeRoutes'
import { MONITORING_MANAGEMENT_REVIEW_STALE_MESSAGE } from './monitoringDetailConstants'
import type { FrozenDestructiveSubject, ManagementActionOutcome } from './types'

function positionMenu(menu: HTMLElement, values: Parameters<typeof visualAttrs>[0]) {
  for (const [key, value] of Object.entries(visualAttrs(values) ?? {})) menu.setAttribute(key, String(value))
}

type ManagementConfirmation = { preview_digest: string; confirm_shared_impact: boolean; idempotency_key?: string }
type ManagementActionResult = Promise<ManagementActionOutcome | void> | ManagementActionOutcome | void
type ManagementDialogAction = 'retire'

type Props = {
  monitoringInstance: MonitoringInstanceRecord
  runtimeActions: Array<{ action: MonitoringInstanceRuntimeAction; label: string }>
  runtimeSubmitting: boolean
  onRuntimeAction: (action: MonitoringInstanceRuntimeAction) => void
  registerActionRef: (action: MonitoringInstanceRuntimeAction, element: HTMLButtonElement | null) => void
  onOpenOnboarding: () => void
  onboardingActionLabel: string
  onOpenCommands: () => void
  onOpenMetadata: () => void
  triggerVariant?: ButtonVariant
  triggerSize?: ButtonSize
  review: MonitoringInstanceManagementReview | null
  loading: boolean
  error: string | null
  submittingAction: ManagementDialogAction | null
  actionError: string | null
  confirmationResetKey?: number
  onLoadReview: (force?: boolean) => void
  onRetire: (reason: string, confirmation: ManagementConfirmation) => ManagementActionResult
}

const COUNT_ITEMS: Array<{ key: keyof MonitoringInstanceManagementReview['counts']; label: string }> = [
  { key: 'heartbeat_count', label: '心跳' },
  { key: 'host_sample_count', label: '主机样本' },
  { key: 'probe_observation_count', label: '探测观测' },
  { key: 'host_sample_daily_aggregate_count', label: '日聚合' },
  { key: 'ip_quality_report_count', label: 'IP 质量' },
  { key: 'active_incident_count', label: '活跃异常' },
  { key: 'state_change_event_count', label: '事件' },
  { key: 'notification_record_count', label: '通知' },
  { key: 'asset_lifecycle_action_step_count', label: '生命周期动作' },
  { key: 'command_action_audit_count', label: '命令审计' },
  { key: 'active_vps_link_count', label: 'VPS 关联' },
]

const RUNTIME_ICONS: Record<MonitoringInstanceRuntimeAction, IconName> = {
  'enter-maintenance': 'wrench',
  'exit-maintenance': 'wrench',
  pause: 'pause',
  resume: 'play',
}

function dialogCopy() {
  return {
    title: '退役监控实例',
    current: '当前：实例仍可接入或采集。',
    result: '之后：生命周期变为已退役，停止采集、告警和命令。',
    impact: '已有会话仅保留最小在线证据权限；待执行命令会被清理并保留审计。',
    unchanged: '历史观测与接入阶段永久归属于当前 VPS。重新接入需要签发新会话。',
    confirmLabel: '确认退役',
  }
}

function freezeSubject(monitoringInstance: MonitoringInstanceRecord): FrozenDestructiveSubject {
  return {
    monitoringInstanceId: monitoringInstance.monitoring_instance_id,
    displayName: monitoringInstance.display_name,
    updatedAt: monitoringInstance.updated_at,
  }
}

function menuItems(root: HTMLElement | null): HTMLElement[] {
  return Array.from(root?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []).filter(
    element => !element.hasAttribute('disabled') && element.getAttribute('aria-disabled') !== 'true',
  )
}

export function MonitoringDetailManagementMenu({
  monitoringInstance,
  runtimeActions,
  runtimeSubmitting,
  onRuntimeAction,
  registerActionRef,
  onOpenOnboarding,
  onboardingActionLabel,
  onOpenCommands,
  onOpenMetadata,
  triggerVariant = 'secondary',
  triggerSize = 'md',
  review,
  loading,
  error,
  submittingAction,
  actionError,
  confirmationResetKey = 0,
  onLoadReview,
  onRetire,
}: Props) {
  const location = useLocation()
  const navigate = useNavigate()
  const generatedId = useId()
  const menuId = `monitoring-detail-management-${generatedId}`
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLUListElement>(null)
  const mountedRef = useRef(true)
  const retireKeyRef = useRef('')
  const submissionRef = useRef(false)
  const [open, setOpen] = useState(false)
  const [dialogAction, setDialogAction] = useState<ManagementDialogAction | null>(null)
  const [frozenSubject, setFrozenSubject] = useState<FrozenDestructiveSubject | null>(null)
  const [reason, setReason] = useState('')
  const [confirmedKey, setConfirmedKey] = useState<string | null>(null)
  const [versionError, setVersionError] = useState<string | null>(null)
  const [staleNotice, setStaleNotice] = useState<string | null>(null)
  const [upgradeDialog, setUpgradeDialog] = useState<'plan' | 'setup' | null>(null)

  const archived = Boolean(monitoringInstance.archived_at) || monitoringInstance.vps_lifecycle_status === 'archived'
  const retired = archived || monitoringInstance.lifecycle_status === '已退役'
  const copy = dialogAction ? dialogCopy() : null
  const reasonRequired = Boolean(dialogAction)
  const currentDigest = review?.preview_digest ?? ''
  const activeKey =
    dialogAction && currentDigest
      ? `${monitoringInstance.monitoring_instance_id}:${dialogAction}:${currentDigest}:${confirmationResetKey}`
      : null
  const sharedConfirmed = Boolean(activeKey && confirmedKey === activeKey)
  const sharedRequired = Boolean(
    review &&
      requiresSharedImpactConfirmation(
        review.dependency_impacts ?? [],
        'monitoring_instance',
        monitoringInstance.monitoring_instance_id,
      ),
  )
  const reviewReady = Boolean(review?.preview_digest) && !error && !loading
  const confirmDisabled =
    !reviewReady ||
    retired ||
    review?.action_reviews.retire.allowed !== true ||
    submittingAction !== null ||
    (reasonRequired && !reason.trim()) ||
    (sharedRequired && !sharedConfirmed)

  const closeMenu = (restoreFocus = false) => {
    setOpen(false)
    if (restoreFocus) {
      queueMicrotask(() => triggerRef.current?.focus())
    }
  }

  useEffect(() => {
    mountedRef.current = true
    return () => { mountedRef.current = false }
  }, [])

  // Keep trigger registered as focus target when menu is closed so pause/runtime confirmation can restore focus reliably.
  useEffect(() => {
    if (open) return
    const trigger = triggerRef.current
    for (const action of ['enter-maintenance', 'exit-maintenance', 'pause', 'resume'] as const) {
      registerActionRef(action, trigger)
    }
  }, [open, registerActionRef])

  useLayoutEffect(() => {
    if (!open) return
    const menu = menuRef.current
    const trigger = triggerRef.current
    if (!menu || !trigger) return

    const place = () => {
      const rect = trigger.getBoundingClientRect()
      const vw = document.documentElement.clientWidth
      const vh = window.innerHeight
      const margin = 12
      const roomBelow = vh - rect.bottom - margin
      const roomAbove = rect.top - margin
      const openAbove = roomBelow < menu.scrollHeight && roomAbove > roomBelow
      const maxHeight = Math.max(120, openAbove ? roomAbove : roomBelow)
      positionMenu(menu, { maxHeight })
      const width = menu.offsetWidth
      const contentStart = document.getElementById('main-content')?.getBoundingClientRect().left ?? 0
      const left = Math.min(Math.max(rect.right - width, contentStart + margin), vw - width - margin)
      const opposite = openAbove ? 'top' : 'bottom'
      menu.removeAttribute(`data-${opposite}`)
      positionMenu(menu, openAbove ? { left, bottom: vh - rect.top + 6 } : { left, top: rect.bottom + 6 })
    }

    place()
    window.addEventListener('resize', place)
    window.addEventListener('scroll', place, true)
    menuItems(menu)[0]?.focus()

    const onPointer = (event: MouseEvent) => {
      if (
        !menuRef.current?.contains(event.target as Node) &&
        !triggerRef.current?.contains(event.target as Node)
      ) {
        closeMenu()
      }
    }
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      const items = menuItems(menuRef.current)
      if (event.key === 'Tab') { closeMenu(); return }
      if (event.key === 'Escape') { event.preventDefault(); closeMenu(true); return }
      if (!items.length) return
      const index = Math.max(0, items.findIndex(item => item === document.activeElement))
      if (event.key === 'ArrowDown') { event.preventDefault(); items[(index + 1) % items.length]?.focus(); return }
      if (event.key === 'ArrowUp') { event.preventDefault(); items[(index - 1 + items.length) % items.length]?.focus(); return }
      if (event.key === 'Home') { event.preventDefault(); items[0]?.focus(); return }
      if (event.key === 'End') { event.preventDefault(); items[items.length - 1]?.focus() }
    }

    document.addEventListener('mousedown', onPointer)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', place, true)
      document.removeEventListener('mousedown', onPointer)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])

  function clearDialog() {
    setDialogAction(null)
    setFrozenSubject(null)
    setReason('')
    setConfirmedKey(null)
    setVersionError(null)
    setStaleNotice(null)
  }

  function openDialog(action: ManagementDialogAction) {
    retireKeyRef.current = crypto.randomUUID()
    setFrozenSubject(freezeSubject(monitoringInstance))
    setDialogAction(action)
    setReason('')
    setConfirmedKey(null)
    setVersionError(null)
    setStaleNotice(null)
    onLoadReview(true)
  }

  function closeDialog() {
    if (submittingAction !== null) return
    clearDialog()
  }

  async function confirmDialog() {
    if (submissionRef.current || !dialogAction || !frozenSubject || confirmDisabled || !review?.preview_digest) return
    if (
      monitoringInstance.monitoring_instance_id !== frozenSubject.monitoringInstanceId ||
      monitoringInstance.updated_at !== frozenSubject.updatedAt
    ) {
      setVersionError('实例已更新，请关闭后重新确认。')
      onLoadReview(true)
      return
    }
    const trimmedReason = reason.trim()
    const confirmation = {
      preview_digest: review.preview_digest,
      confirm_shared_impact: sharedRequired ? sharedConfirmed : false,
      idempotency_key: retireKeyRef.current,
    }
    const actionMonitoringInstanceId = frozenSubject.monitoringInstanceId
    setStaleNotice(null)
    submissionRef.current = true
    let outcome: ManagementActionOutcome | void
    try {
      outcome = await onRetire(trimmedReason, confirmation)
    } finally {
      submissionRef.current = false
    }
    if (!mountedRef.current || monitoringInstance.monitoring_instance_id !== actionMonitoringInstanceId) return
    if (outcome === 'stale') {
      setConfirmedKey(null)
      setStaleNotice(MONITORING_MANAGEMENT_REVIEW_STALE_MESSAGE)
      return
    }
    if (outcome === 'failed') return
    clearDialog()
  }

  return (
    <div className="md-mgmt" ref={rootRef}>
      <Button
        ref={triggerRef}
        variant={triggerVariant}
        size={triggerSize}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        onClick={() => {
          const next = !open
          setOpen(next)
          if (next) onLoadReview()
        }}
      >
        管理
        <Icon name="down" size={13} />
      </Button>

      {open ? (
        <ul
          ref={menuRef}
          id={menuId}
          className="hf-menu md-mgmt__menu"
          role="menu"
          aria-label="管理"
          aria-orientation="vertical"
        >
          {retired ? null : (
            <li role="group" aria-label="运行控制" className="md-mgmt__group">
              <p>运行控制</p>
              {runtimeActions.map(({ action, label }) => (
                <button
                  key={action}
                  ref={element => registerActionRef(action, element)}
                  type="button"
                  role="menuitem"
                  disabled={runtimeSubmitting}
                  onClick={() => {
                    closeMenu()
                    onRuntimeAction(action)
                  }}
                >
                  <Icon name={RUNTIME_ICONS[action]} size={15} />
                  <span>{label}</span>
                </button>
              ))}
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeMenu()
                  onOpenOnboarding()
                }}
              >
                <Icon name="link" size={15} />
                <span>{onboardingActionLabel}</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeMenu()
                  onOpenCommands()
                }}
              >
                <Icon name="terminal" size={15} />
                <span>执行诊断命令…</span>
              </button>
              <Link
                role="menuitem"
                to={`/command-audit?monitoring_instance=${encodeURIComponent(monitoringInstance.monitoring_instance_id)}`}
                state={location.state}
                onClick={() => closeMenu()}
              >
                <Icon name="history" size={15} />
                <span>查看命令审计</span>
              </Link>
            </li>
          )}

          {retired ? null : (
            <li role="group" aria-label="Agent 在线升级" className="md-mgmt__group">
              <p>Agent 在线升级</p>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeMenu()
                  setUpgradeDialog('plan')
                }}
              >
                <Icon name="upload" size={15} />
                <span>在线升级 agent…</span>
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  triggerRef.current?.focus()
                  closeMenu()
                  setUpgradeDialog('setup')
                }}
              >
                <Icon name="settings" size={15} />
                <span>准备在线升级…</span>
              </button>
              <Link
                role="menuitem"
                to={agentUpgradeInstanceHistoryPath(monitoringInstance.monitoring_instance_id)}
                onClick={() => closeMenu()}
              >
                <Icon name="list" size={15} />
                <span>查看升级记录</span>
              </Link>
            </li>
          )}

          {retired && !archived && monitoringInstance.vps_lifecycle_status === 'active' ? (
            <li role="group" className="md-mgmt__group">
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeMenu()
                  onOpenOnboarding()
                }}
              >
                <Icon name="link" size={15} />
                <span>重新接入 agent…</span>
              </button>
            </li>
          ) : null}

          <li role="group" aria-label="资料" className="md-mgmt__group">
            <p>资料</p>
            <button
              type="button"
              role="menuitem"
              disabled={retired}
              onClick={() => {
                closeMenu()
                onOpenMetadata()
              }}
            >
              <Icon name="edit" size={15} />
              <span>编辑分组、标签与备注</span>
            </button>
            {archived ? <div className="md-mgmt__note">所属 VPS 已归档，监控历史只读</div> : null}
          </li>

          <li role="group" aria-label="生命周期" className="md-mgmt__group">
            <p>生命周期 · {monitoringInstance.lifecycle_status}</p>
            {actionError ? <div className="md-mgmt__note is-err" role="alert">{actionError}</div> : null}
            {error ? (
              <div className="md-mgmt__note is-err" role="alert">
                {error}
                <Button variant="ghost" size="sm" onClick={() => onLoadReview(true)}>重试</Button>
              </div>
            ) : loading && !review ? (
              <div className="md-mgmt__note" role="status">正在加载审查…</div>
            ) : review && !retired && review.action_reviews.retire.allowed ? (
              <button
                type="button"
                role="menuitem"
                className="is-danger"
                disabled={submittingAction !== null}
                onClick={() => {
                  closeMenu()
                  openDialog('retire')
                }}
              >
                <Icon name="archive" size={15} />
                <span>退役</span>
              </button>
            ) : null}
          </li>
        </ul>
      ) : null}

      {dialogAction && copy ? (
        <ActionConfirmationModal
          open
          title={copy.title}
          current={copy.current}
          result={copy.result}
          impact={copy.impact}
          unchanged={copy.unchanged}
          confirmLabel={copy.confirmLabel}
          disabled={confirmDisabled}
          cancelDisabled={submittingAction !== null}
          error={versionError || actionError || staleNotice}
          onCancel={closeDialog}
          onConfirm={confirmDialog}
        >
          {review ? (
            <div className="md-retire-review">
              <p className="hf-note">
                以下为与该实例相关的现有记录数，退役本身不删除这些记录：心跳、样本、观测、事件、通知与命令审计作为历史证据保留，各自的保留策略不变。退役会管理关闭活跃异常、结束当前 VPS 关联并取消待执行命令。
              </p>
              <details className="md-retire-counts">
                <summary>
                  相关记录统计（共{' '}
                  {COUNT_ITEMS.reduce((sum, item) => sum + (review.counts[item.key] ?? 0), 0)} 条）
                </summary>
                <div className="md-retire-counts__grid" aria-label="管理审查计数">
                  {COUNT_ITEMS.map(item => (
                    <div key={item.key}>
                      <span>{item.label}</span>
                      <MonoDigits>{review.counts[item.key]}</MonoDigits>
                    </div>
                  ))}
                </div>
              </details>
              {review.active_vps_links.length > 0 ? (
                <p className="hf-note">
                  关联 VPS：{review.active_vps_links.map(link => link.display_name).join('、')}
                </p>
              ) : null}
              {sharedRequired ? (
                <label className="md-retire-check">
                  <input
                    type="checkbox"
                    checked={sharedConfirmed}
                    onChange={event => setConfirmedKey(event.target.checked && activeKey ? activeKey : null)}
                  />
                  <span>确认此监控实例对多台 VPS 的当前或残留影响</span>
                </label>
              ) : null}
              {review.action_reviews[dialogAction].blockers.length > 0 ||
              review.action_reviews[dialogAction].warnings.length > 0 ? (
                <ul className="md-retire-list">
                  {review.action_reviews[dialogAction].blockers.map(blocker => (
                    <li key={`blocker-${blocker}`}>{blocker}</li>
                  ))}
                  {review.action_reviews[dialogAction].warnings.map(warning => (
                    <li key={`warning-${warning}`}>{warning}</li>
                  ))}
                </ul>
              ) : null}
              {monitoringInstance.archived_at ? (
                <p className="hf-note">
                  归档时间 <Timestamp value={monitoringInstance.archived_at} />
                  {'；原因：'}
                  {monitoringInstance.archived_reason || '未记录'}
                </p>
              ) : null}
            </div>
          ) : null}
          {reasonRequired ? (
            <Input
              label="原因"
              value={reason}
              onChange={event => setReason(event.target.value)}
              placeholder="记录这次管理操作的原因"
            />
          ) : null}
        </ActionConfirmationModal>
      ) : null}

      <AgentUpgradePlanDialog
        open={upgradeDialog === 'plan'}
        subjects={[{ instance_id: monitoringInstance.monitoring_instance_id, name: monitoringInstance.display_name }]}
        onClose={() => setUpgradeDialog(null)}
        onCreated={batch => {
          setUpgradeDialog(null)
          navigate(agentUpgradeBatchPath(batch.id))
        }}
      />
      <AgentUpgradeSetupDialog
        open={upgradeDialog === 'setup'}
        instanceId={monitoringInstance.monitoring_instance_id}
        displayName={monitoringInstance.display_name}
        onClose={() => setUpgradeDialog(null)}
      />
    </div>
  )
}
