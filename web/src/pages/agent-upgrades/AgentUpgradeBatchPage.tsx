import { visualAttrs } from '../../ui/visualAttrs'
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'

import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Button, Input, Modal, MonoDigits } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  getAgentUpgradeBatch,
  postAgentUpgradeAction,
  type AgentUpgradeAction,
  type AgentUpgradeAudit,
  type AgentUpgradeBatch,
  type AgentUpgradeBatchAction,
  type AgentUpgradeBatchTarget,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { cx, Facts, Icon, Menu, Notice, PageHead, Panel, Spine, SpineItem, State, type MenuItem, type Tone } from '../../ui'
import {
  ACTION_LABELS,
  agentUpgradeReasonLabel,
  agentUpgradeStateCopy,
  auditActionLabel,
  BATCH_ACTIONS,
  batchActions,
  blockedActions,
  countBatchTargets,
  groupByWave,
  releaseExceptions,
  shortDigest,
  TARGET_ACTIONS,
  targetActions,
  totalWaves,
  waveLabel,
} from './agentUpgradePresentation'
import { agentUpgradeBatchPath, agentUpgradeHistoryHref } from './agentUpgradeRoutes'
import { batchTone, formatFullTime, formatShortTime, targetTone } from './waveTrackModel'
import './agent-upgrades.css'

/** Bounded follow-up while permits are outstanding; stops once nothing can change without an operator. */
const ACTIVE_REFRESH_MS = 5_000
const DEFAULT_AUDIT_LIMIT = 6

type PendingAction = {
  action: AgentUpgradeAction
  instanceId?: string
  revision: number
  key: string
}

function actionCopy(
  action: AgentUpgradeAction,
  batch: AgentUpgradeBatch,
  target: AgentUpgradeBatchTarget | undefined,
  exceptions: number,
) {
  const host = target ? target.name || target.instance_id : ''
  switch (action) {
    case 'pause':
      return {
        current: '批次正在推进。',
        result: '停止签发新的许可。',
        impact: '已签发的许可不会被撤回，主机仍可能完成安装；结果以主机回报为准。',
        unchanged: '已完成主机保持新版本；可在没有失败或不确定目标时继续。',
      }
    case 'resume':
      return {
        current: '批次已暂停。',
        result: '继续在当前波次签发许可。',
        impact: '只推进当前波次；后续波次仍需手动放行。',
        unchanged: '已完成和已取消的主机不会重新执行。',
      }
    case 'cancel':
      return {
        current: '批次尚未结束。',
        result: '停止签发新的许可，等待中的主机标为已取消。',
        impact: '已下发、已安装或结果不确定的主机保留到主机回报终态，不会伪装为已取消。',
        unchanged: '已升级的主机不会自动回滚；回滚需对单台主机显式发起。',
      }
    case 'release_wave':
      return exceptions > 0
        ? {
            current: `第 ${batch.wave} 波已结束，其中 ${exceptions} 台失败但已核实未切换或已回滚。`,
            result: `接受例外并放行第 ${batch.wave + 1} 波。`,
            impact: '例外主机保持失败结果并写入审计，最终批次会标为“已完成（有例外）”。',
            unchanged: '是否接受例外以 Center 校验为准；需要填写放行原因。',
          }
        : {
            current: `第 ${batch.wave} 波已全部成功。`,
            result: `放行第 ${batch.wave + 1} 波。`,
            impact: '只放行下一波；再下一波仍需手动放行。',
            unchanged: '失败或待对账会再次暂停批次。',
          }
    case 'retry':
      return {
        current: `${host} 已失败并取得终态证据。`,
        result: '为该主机创建新的尝试。',
        impact: '只重试这一台主机，沿用批次目标版本。',
        unchanged: '批次中其他主机不受影响。',
      }
    case 'rollback':
      return {
        current: `${host} 已安装 ${batch.version}。`,
        result: `创建单台回滚批次，回滚到 ${target?.rollback_version ?? '上一版本'}。`,
        impact: '回滚在新批次中跟踪，同样需要主机 updater 校验许可并回报结果。',
        unchanged: '本批次的结果与历史保持不变，只追加一条审计。',
      }
  }
}

function hostNodeStageText(target: AgentUpgradeBatchTarget): string {
  switch (target.state) {
    case 'pending':
      return '等待放行'
    case 'authorized':
      return '已授权'
    case 'issued':
      return '已下发'
    case 'installed':
      return '已安装待确认'
    case 'uncertain':
      return '待对账'
    case 'succeeded':
      return '已确认'
    case 'failed':
      return target.reason === 'rolled_back' ? '已回滚' : '失败'
    case 'cancelled':
      return '已取消'
    default:
      return agentUpgradeStateCopy('target', target.state).label
  }
}

function hostNodeClass(state: string): string {
  if (state === 'failed') return 'is-failed'
  if (state === 'uncertain') return 'is-uncertain'
  if (state === 'authorized' || state === 'issued' || state === 'installed') return 'is-progress'
  if (state === 'succeeded') return 'is-succeeded'
  return 'is-pending'
}

function gateShortReason(code: string | undefined): string {
  switch (code) {
    case 'canary_failed':
      return '金丝雀未通过'
    case 'wave_not_settled':
      return '本波未完成'
    case 'batch_terminal':
      return '已结束'
    case 'no_exception':
      return '已暂停'
    default:
      return '暂不可放行'
  }
}

type HostStageStep = {
  key: string
  label: string
  time: string | null
  detail?: string
  tone: Tone
  solid: boolean
}

function buildHostStages(target: AgentUpgradeBatchTarget, audit: readonly AgentUpgradeAudit[]): HostStageStep[] {
  const hostAudit = [...audit]
    .filter((entry) => entry.instance_id === target.instance_id)
    .sort((a, b) => Date.parse(a.at) - Date.parse(b.at))

  // 执行阶段只采信当前尝试（target.attempt_id）的证据；重试清空 attempt_id 后绝不复用旧尝试记录（旧记录留在“历史尝试”）
  const currentAttemptId = target.attempt_id.trim()
  const currentAttempt = currentAttemptId
    ? target.attempts.find((a) => a.id === currentAttemptId)
    : undefined
  const findEvent = (actions: readonly string[]) => {
    if (!currentAttemptId) return undefined
    const matches = hostAudit.filter(
      (e) => actions.includes(e.action) && e.attempt_id === currentAttemptId,
    )
    return matches.at(-1)
  }

  const permitEv = findEvent(['permit_issued', 'offer'])
  const sourceEv = findEvent(['source_observed'])
  const installEv = findEvent(['installed', 'rollback_installed'])
  const finalEv = findEvent(['succeeded', 'failed', 'rolled_back', 'uncertain', 'attempt_cancelled'])
  const batchCancelEv = [...audit]
    .sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
    .filter((e) => e.action === 'cancel' && (!e.instance_id || e.instance_id === target.instance_id))
    .at(-1)

  const hasPermitEvidence = Boolean(
    (currentAttemptId && (permitEv || currentAttempt))
      || ['issued', 'installed', 'succeeded', 'failed', 'uncertain'].includes(target.state),
  )
  const permitTime = hasPermitEvidence ? (permitEv?.at ?? currentAttempt?.created_at ?? null) : null
  const steps: HostStageStep[] = []

  // 1. 签发许可（仅凭真实许可/尝试证据标记已签发）
  steps.push({
    key: 'permit',
    label: '签发许可',
    time: permitTime,
    detail: hasPermitEvidence
      ? (target.attempt_id ? `尝试 ${shortDigest(target.attempt_id)}` : '已签发许可')
      : target.state === 'cancelled'
        ? '未签发许可（取消前未下发）'
        : target.state === 'authorized'
          ? '已授权当前波次，等待下发许可'
          : '等待放行波次',
    tone: hasPermitEvidence ? 'ok' : target.state === 'authorized' ? 'notice' : 'idle',
    solid: hasPermitEvidence,
  })

  if (target.state === 'cancelled') {
    steps.push({
      key: 'cancelled',
      label: '已取消',
      time: finalEv?.at ?? currentAttempt?.completed_at ?? batchCancelEv?.at ?? null,
      detail: hasPermitEvidence ? '已终止切换' : (batchCancelEv?.reason || '未下发许可即取消'),
      tone: 'idle',
      solid: true,
    })
    return steps
  }

  // 2. 下发与下载（下载时间不沿用许可签发时间，仅依据真实主机回报证据呈现状态）
  const installed = Boolean(installEv) || target.state === 'installed' || target.state === 'succeeded'
  const rolledBack = target.state === 'failed' && target.reason === 'rolled_back'
  const sourceText = sourceEv?.reason ? agentUpgradeReasonLabel(sourceEv.reason) : null

  const downloadStep: HostStageStep = installed
    ? {
        key: 'download',
        label: '下发与下载',
        time: null,
        detail: sourceText ? `${sourceText} · 已校验并进入安装` : '已校验并进入安装（未单记下载时刻）',
        tone: 'ok',
        solid: true,
      }
    : rolledBack
      ? {
          key: 'download',
          label: '下发与下载',
          time: null,
          detail: sourceText ? `${sourceText} · 安装后已回滚` : '安装后已回滚（未单记下载时刻）',
          tone: 'ok',
          solid: true,
        }
      : target.state === 'failed' && target.reason === 'not_started'
        ? {
            key: 'download',
            label: '下发与下载',
            time: null,
            detail: '主机回报未切换版本，无下载完成证据',
            tone: 'idle',
            solid: false,
          }
        : target.state === 'failed' && target.reason === 'rejected'
          ? {
              key: 'download',
              label: '下发与下载',
              time: null,
              detail: '主机在切换前拒绝许可',
              tone: 'idle',
              solid: false,
            }
          : target.state === 'uncertain'
            ? {
                key: 'download',
                label: '下发与下载',
                time: null,
                detail: sourceText ? `${sourceText} · 安装状态待对账` : '已下发许可，下载与安装结果待对账',
                tone: 'stale',
                solid: false,
              }
            : target.state === 'issued'
              ? {
                  key: 'download',
                  label: '下发与下载',
                  time: null,
                  detail: sourceText ? `${sourceText} · 等待主机安装回报` : '已下发许可，尚未收到下载完成证据',
                  tone: 'notice',
                  solid: false,
                }
              : {
                  key: 'download',
                  label: '下发与下载',
                  time: null,
                  detail: '尚未下发',
                  tone: 'idle',
                  solid: false,
                }

  steps.push(downloadStep)

  // 3. 已安装
  steps.push({
    key: 'installed',
    label: installEv?.action === 'rollback_installed' ? '回滚镜像已安装' : '已安装',
    time: installEv?.at ?? null,
    detail: installed ? '二进制切换完成，等待新会话采样' : target.state === 'failed' && target.reason === 'not_started' ? '未开始安装' : '尚未完成',
    tone: target.state === 'installed' ? 'notice' : installed ? 'ok' : 'idle',
    solid: installed && target.state !== 'installed',
  })

  // 4. 主机确认 / 终态
  if (target.state === 'succeeded') {
    steps.push({
      key: 'confirmed',
      label: '主机确认',
      time: target.confirmed_at ?? finalEv?.at ?? currentAttempt?.completed_at ?? null,
      detail: target.observed_version ? `主机回报 ${target.observed_version}` : '已恢复可信采样',
      tone: 'ok',
      solid: true,
    })
  } else if (target.state === 'failed') {
    steps.push({
      key: 'failed',
      label: target.reason === 'rolled_back' ? '失败并已回滚' : '升级失败',
      time: finalEv?.at ?? currentAttempt?.completed_at ?? null,
      detail: target.reason ? agentUpgradeReasonLabel(target.reason) : '主机回报失败',
      tone: 'critical',
      solid: true,
    })
  } else if (target.state === 'uncertain') {
    steps.push({
      key: 'uncertain',
      label: '待对账',
      time: finalEv?.at ?? null,
      detail: target.reason ? agentUpgradeReasonLabel(target.reason) : '等待主机终态回报',
      tone: 'stale',
      solid: false,
    })
  } else {
    steps.push({
      key: 'pending-confirm',
      label: '主机确认',
      time: null,
      detail: '等待主机恢复采样确认',
      tone: 'idle',
      solid: false,
    })
  }
  return steps
}

export function AgentUpgradeBatchPage() {
  const { batchId = '' } = useParams()
  return <AgentUpgradeBatchView key={batchId} batchId={batchId} />
}

function AgentUpgradeBatchView({ batchId }: { batchId: string }) {
  const location = useLocation()
  const navigate = useNavigate()
  const { copy, copied } = useCopyToClipboard()
  const [batch, setBatch] = useState<AgentUpgradeBatch | null>(null)
  const [readAt, setReadAt] = useState<Date | null>(null)
  const [mountNowMs] = useState(() => Date.now())
  const [loading, setLoading] = useState(true)
  const [loadFailure, setLoadFailure] = useState<AgentUpgradeFailure | null>(null)
  const [selectedHostId, setSelectedHostId] = useState<string | null>(null)
  const [auditExpanded, setAuditExpanded] = useState(false)
  const [pendingAction, setPendingAction] = useState<PendingAction | null>(null)
  const [reason, setReason] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [actionFailure, setActionFailure] = useState<AgentUpgradeFailure | null>(null)

  const generationRef = useRef(0)
  const submittingRef = useRef(false)
  const mountedRef = useRef(true)
  const currentWaveRef = useRef<HTMLDivElement>(null)

  const load = useCallback(() => {
    const generation = ++generationRef.current
    return getAgentUpgradeBatch(batchId)
      .then((result) => {
        if (generation !== generationRef.current) return
        if (result.id !== batchId) {
          setLoadFailure({ kind: 'malformed', message: 'Center 返回了其他批次，未采用此响应。' })
          return
        }
        setBatch(result)
        setReadAt(new Date())
        setLoadFailure(null)
      })
      .catch((error: unknown) => {
        if (generation === generationRef.current) setLoadFailure(classifyAgentUpgradeError(error))
      })
      .finally(() => {
        if (generation === generationRef.current) setLoading(false)
      })
  }, [batchId])

  function refresh() {
    setLoading(true)
    void load()
  }

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      generationRef.current += 1
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const counts = batch ? countBatchTargets(batch.targets) : null
  const followUp = Boolean(batch && counts && (batch.state === 'running' || counts.unresolved > 0)) && !loadFailure

  useEffect(() => {
    if (!followUp || pendingAction || loading) return
    const timer = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return
      setLoading(true)
      void load()
    }, ACTIVE_REFRESH_MS)
    return () => window.clearInterval(timer)
  }, [followUp, pendingAction, loading, readAt, load])

  useEffect(() => {
    currentWaveRef.current?.scrollIntoView?.({ behavior: 'smooth', inline: 'center', block: 'nearest' })
  }, [batch?.wave])

  const auditSorted = useMemo(
    () => (batch ? [...batch.audit].sort((a, b) => Date.parse(b.at) - Date.parse(a.at)) : []),
    [batch],
  )

  const historyHref = agentUpgradeHistoryHref(location.state)

  if (!batch) {
    return (
      <div className="hf-page up-page">
        <PageHead title="Agent 升级批次" />
        <Panel>
          {loadFailure ? (
            <div className="up-state-row" role="alert">
              <div>
                <strong>{loadFailure.kind === 'unavailable' ? 'Agent 升级未启用' : '升级批次不可用'}</strong>
                <p className="hf-dim">{loadFailure.message}</p>
              </div>
              <div className="hf-row">
                <Link className="btn sm secondary" to={historyHref}>升级记录</Link>
                {loadFailure.kind === 'unavailable' || loadFailure.kind === 'not_found' || loadFailure.kind === 'forbidden' ? null : (
                  <Button variant="ghost" size="sm" onClick={refresh}>重试</Button>
                )}
              </div>
            </div>
          ) : (
            <div className="up-state-row" role="status">
              <span className="hf-dim">正在加载升级批次…</span>
            </div>
          )}
        </Panel>
      </div>
    )
  }

  const current = batch
  const summary = countBatchTargets(current.targets)
  const waves = totalWaves(current.targets)
  const groupedWaves = groupByWave(current.targets)
  const readOnly = READ_ONLY_PREVIEW
  const canAct = !readOnly && !loadFailure
  const allowedBatch = canAct ? batchActions(current) : []
  const blockedBatch = canAct ? blockedActions(current, BATCH_ACTIONS) : []
  const exceptions = releaseExceptions(current)
  const rollbackSource = current.rollback_source_id
  const stateCopy = agentUpgradeStateCopy('batch', current.state)
  const bTone = batchTone(current.state)

  // Unique primary action = the single step that advances the batch now.
  const primaryBatchAction: AgentUpgradeBatchAction | null = allowedBatch.includes('release_wave')
    ? 'release_wave'
    : allowedBatch.includes('resume')
      ? 'resume'
      : null

  const primaryLabel = primaryBatchAction === 'release_wave'
    ? (exceptions.length > 0 ? `例外放行第 ${current.wave + 1} 波` : `放行第 ${current.wave + 1} 波`)
    : primaryBatchAction === 'resume'
      ? '继续批次'
      : null

  const names = new Map(current.targets.map((t) => [t.instance_id, t.name || t.instance_id]))
  const selectedTarget = selectedHostId
    ? current.targets.find((t) => t.instance_id === selectedHostId) ?? null
    : null
  const pendingTarget = pendingAction?.instanceId
    ? current.targets.find((t) => t.instance_id === pendingAction.instanceId)
    : undefined
  const stale = pendingAction !== null && pendingAction.revision !== current.revision
  const reasonRequired = pendingAction
    ? (pendingTarget ?? current).action_requires_reason.includes(pendingAction.action)
    : false

  function openAction(action: AgentUpgradeAction, instanceId?: string) {
    if (!canAct || submitting) return
    setPendingAction({
      action,
      revision: current.revision,
      key: crypto.randomUUID(),
      ...(instanceId ? { instanceId } : {}),
    })
    setReason('')
    setActionFailure(null)
  }

  function closeAction() {
    if (submittingRef.current) return
    setPendingAction(null)
    setActionFailure(null)
    refresh()
  }

  async function confirmAction() {
    if (!canAct || !pendingAction || submittingRef.current || stale) return
    const trimmed = reason.trim()
    if (reasonRequired && !trimmed) return
    const request = pendingAction
    submittingRef.current = true
    setSubmitting(true)
    setActionFailure(null)
    try {
      const result = await postAgentUpgradeAction(
        current.id,
        {
          action: request.action,
          revision: request.revision,
          ...(request.instanceId ? { instance_id: request.instanceId } : {}),
          ...(trimmed ? { reason: trimmed } : {}),
        },
        request.key,
      )
      if (!mountedRef.current) return
      if (result.id !== current.id) {
        setPendingAction(null)
        setSelectedHostId(null)
        navigate(agentUpgradeBatchPath(result.id), { state: location.state })
        return
      }
      generationRef.current += 1
      setBatch(result)
      setReadAt(new Date())
      setLoadFailure(null)
      setLoading(false)
      setPendingAction(null)
    } catch (error) {
      if (!mountedRef.current) return
      const failure = classifyAgentUpgradeError(error)
      setActionFailure(
        failure.kind === 'conflict'
          ? { kind: 'conflict', message: '批次已在别处变化，本次请求未执行。已重新读取，请按最新状态重新确认。' }
          : failure,
      )
      if (failure.kind === 'conflict') refresh()
      if (failure.kind === 'forbidden') setLoadFailure(failure)
    } finally {
      submittingRef.current = false
      if (mountedRef.current) setSubmitting(false)
    }
  }

  // Menu items: non-primary allowed actions + blocked actions shown disabled with Center hint
  const menuActionItems: MenuItem[] = []
  const secondaryOrder: AgentUpgradeBatchAction[] = ['release_wave', 'resume', 'pause', 'cancel']
  for (const act of secondaryOrder) {
    if (act === primaryBatchAction) continue
    const label = act === 'release_wave' ? `放行第 ${current.wave + 1} 波` : ACTION_LABELS[act]
    const icon = act === 'pause' ? 'pause' : act === 'resume' ? 'play' : act === 'cancel' ? 'x' : 'arrowRight'
    if (allowedBatch.includes(act)) {
      menuActionItems.push({
        label,
        icon,
        danger: act === 'cancel',
        disabled: submitting,
        onSelect: () => openAction(act),
      })
    } else {
      const blocked = blockedBatch.find((b) => b.action === act)
      if (blocked) {
        menuActionItems.push({
          label,
          icon,
          disabled: true,
          hint: agentUpgradeReasonLabel(blocked.reason),
        })
      }
    }
  }

  const navItems: MenuItem[] = [
    { label: '升级记录列表', icon: 'history', to: historyHref },
    ...(rollbackSource ? [{ label: `来源批次 ${shortDigest(rollbackSource)}`, icon: 'arrowLeft' as const, to: agentUpgradeBatchPath(rollbackSource), state: location.state }] : []),
  ]

  const visibleAudit = auditExpanded ? auditSorted : auditSorted.slice(0, DEFAULT_AUDIT_LIMIT)
  const nowMs = readAt ? readAt.getTime() : mountNowMs
  const copyModel = pendingAction ? actionCopy(pendingAction.action, current, pendingTarget, exceptions.length) : null

  return (
    <div className="hf-page up-page">
      <PageHead
        title={
          <>
            {rollbackSource ? '回滚到' : '升级到'}{' '}
            <span className="mono">{current.version}</span>
          </>
        }
        meta={
          <>
            <State tone={bTone} mark={bTone === 'stale' ? 'icon' : 'dot'}>{stateCopy.label}</State>
            <span className="hf-dim" title={`批次 ${current.id} · 修订 ${current.revision}`}>
              第 <MonoDigits>{current.wave}</MonoDigits> / <MonoDigits>{waves}</MonoDigits> 波 · 成功 <MonoDigits>{summary.succeeded}</MonoDigits>/<MonoDigits>{summary.total}</MonoDigits>
              {summary.failed ? <> · 失败 <MonoDigits>{summary.failed}</MonoDigits></> : null}
              {summary.uncertain ? <> · 待对账 <MonoDigits>{summary.uncertain}</MonoDigits></> : null}
            </span>
          </>
        }
        actions={
          <>
            {primaryBatchAction && primaryLabel ? (
              <Button
                variant="primary"
                size="md"
                disabled={submitting}
                onClick={() => openAction(primaryBatchAction)}
              >
                {primaryLabel}
              </Button>
            ) : null}
            <Menu
              icon="more"
              ariaLabel="批次操作"
              variant="secondary"
              groups={[
                ...(menuActionItems.length ? [{ label: '批次控制', items: menuActionItems }] : []),
                { label: '导航', items: navItems },
              ]}
            />
            <Button
              variant="ghost"
              size="md"
              className="is-icon"
              aria-label="刷新"
              title={readAt ? `上次读取 ${formatFullTime(readAt.toISOString())}` : '刷新'}
              disabled={loading}
              onClick={refresh}
            >
              <Icon name="refresh" size={15} />
            </Button>
          </>
        }
      />

      {loadFailure ? (
        <Notice
          tone="alert"
          action={loadFailure.kind === 'forbidden' ? null : <Button variant="ghost" size="sm" onClick={refresh}>重试</Button>}
        >
          刷新失败，仍显示上次读取结果。{loadFailure.message}
        </Notice>
      ) : null}

      {readOnly ? (
        <Notice tone="idle">只读预览模式，批次和主机操作不可提交。</Notice>
      ) : null}

      {!readOnly && !loadFailure && current.allowed_actions === null ? (
        <Notice tone="stale">Center 未返回此批次的可用操作，暂不提供操作。</Notice>
      ) : null}

      {current.state === 'paused' && summary.unresolved > 0 ? (
        <Notice tone="alert">
          仍有 {summary.unresolved} 个已签发的许可在执行中。
        </Notice>
      ) : null}

      {exceptions.length > 0 && allowedBatch.includes('release_wave') ? (
        <Notice tone="alert">
          第 {current.wave} 波已结束，{exceptions.length} 台失败，Center 允许附原因放行。
        </Notice>
      ) : null}

      {/* Horizontal Wave Track Instrument */}
      <Panel flush className="up-track-panel" aria-label="波次轨道">
        <div className="up-track-scroll">
          {groupedWaves.map(({ wave, targets: waveTargets }, idx) => {
            const doneCount = waveTargets.filter((t) => t.state === 'succeeded').length
            const isCurrent = wave === current.wave
            const hasNext = idx < groupedWaves.length - 1
            const gateReleased = wave < current.wave
            const gateIsActive = wave === current.wave
            const gateReady = gateIsActive && allowedBatch.includes('release_wave')
            const releaseBlocked = current.action_reasons.release_wave
            const gateBlocked = gateIsActive && !gateReady && Boolean(releaseBlocked) && releaseBlocked !== 'no_pending_wave'

            return (
              <Fragment key={wave}>
                <div
                  ref={isCurrent ? currentWaveRef : undefined}
                  className={cx('up-wave-col', isCurrent && 'is-current')}
                  aria-label={waveLabel(wave)}
                >
                  <header className="up-wave-col__head">
                    <span>{wave === 1 ? '第 1 波 金丝雀' : `第 ${wave} 波`}</span>
                    <span className="up-wave-col__ratio mono">{doneCount}/{waveTargets.length}</span>
                  </header>
                  <div className="up-wave-col__nodes">
                    {waveTargets.map((target) => {
                      const tTone = targetTone(target.state)
                      const selected = selectedHostId === target.instance_id
                      return (
                        <button
                          key={target.instance_id}
                          type="button"
                          className={cx('up-node', hostNodeClass(target.state), selected && 'is-selected')}
                          aria-pressed={selected}
                          onClick={() => setSelectedHostId(target.instance_id)}
                        >
                          <span className="up-node__mark">
                            {target.state === 'failed' ? (
                              <span {...visualAttrs({ color: 'var(--t-critical)', display: 'grid' })}><Icon name="critical" size={14} /></span>
                            ) : target.state === 'uncertain' ? (
                              <span {...visualAttrs({ color: 'var(--t-stale)', display: 'grid' })}><Icon name="clock" size={14} /></span>
                            ) : target.state === 'cancelled' ? (
                              <span className="hf-dim" {...visualAttrs({ display: 'grid' })}><Icon name="x" size={13} /></span>
                            ) : (
                              <i
                                className={cx(
                                  'up-node__dot',
                                  target.state === 'pending' && 'is-pending',
                                  (target.state === 'authorized' || target.state === 'issued' || target.state === 'installed') && 'is-progress',
                                )}
                              />
                            )}
                          </span>
                          <span
                            className="up-node__name hf-clip"
                            {...visualAttrs(tTone === 'critical' || tTone === 'stale' ? { color: `var(--t-${tTone})` } : undefined)}
                          >
                            {target.name || target.instance_id}
                          </span>
                          <span className="up-node__stage">{hostNodeStageText(target)}</span>
                        </button>
                      )
                    })}
                  </div>
                </div>

                {hasNext ? (
                  <div
                    className={cx(
                      'up-gate',
                      gateReleased && 'is-open',
                      gateReady && 'is-ready',
                      gateBlocked && 'is-blocked',
                    )}
                    aria-label={`第 ${wave} 波与第 ${wave + 1} 波之间的闸门`}
                  >
                    {gateReady ? (
                      <button
                        type="button"
                        className="up-gate__badge"
                        disabled={submitting}
                        onClick={() => openAction('release_wave')}
                        title={exceptions.length > 0 ? `接受例外并放行第 ${wave + 1} 波` : `放行第 ${wave + 1} 波`}
                      >
                        <Icon name="lock" size={13} />
                        <span>等你放行</span>
                      </button>
                    ) : (
                      <span
                        className="up-gate__badge"
                        title={gateBlocked && releaseBlocked ? agentUpgradeReasonLabel(releaseBlocked) : gateReleased ? '已放行' : '待前一波完成'}
                      >
                        <Icon name={gateReleased ? 'check' : 'lock'} size={13} />
                        <span>{gateReleased ? '已放行' : gateBlocked ? gateShortReason(releaseBlocked) : '未放行'}</span>
                      </span>
                    )}
                  </div>
                ) : null}
              </Fragment>
            )
          })}
        </div>
      </Panel>

      {/* Audit Spine Panel */}
      <Panel flush title="批次审计" count={auditSorted.length} aria-label="批次审计">
        {auditSorted.length === 0 ? (
          <p className="up-audit-empty">暂无审计记录。</p>
        ) : (
          <>
            <Spine className="up-spine">
              {visibleAudit.map((entry, idx) => {
                const isFail = entry.action === 'failed'
                const isWarn = entry.action === 'uncertain' || entry.action === 'cancel'
                const isOk = entry.action === 'succeeded'
                const tone: Tone = isFail ? 'critical' : isWarn ? 'alert' : isOk ? 'ok' : 'idle'
                const hostLabel = entry.instance_id ? (names.get(entry.instance_id) ?? entry.instance_id) : null
                const actorLabel = entry.actor === 'system' || !entry.actor ? 'Center' : entry.actor
                const reasonText = entry.reason && entry.action !== 'rollback_created'
                  ? (entry.actor === 'system' || entry.action === 'source_observed'
                    ? agentUpgradeReasonLabel(entry.reason)
                    : entry.reason)
                  : null
                return (
                  <SpineItem
                    key={`${entry.at}-${entry.action}-${entry.instance_id ?? ''}-${idx}`}
                    time={<span title={formatFullTime(entry.at)}>{formatShortTime(entry.at, nowMs)}</span>}
                    tone={tone}
                    solid={isOk || isFail}
                    trail={<span className="hf-dim">{actorLabel}</span>}
                  >
                    <div className="up-audit-item" title={entry.attempt_id ? `尝试 ${entry.attempt_id}` : undefined}>
                      <span className="up-audit-item__act">{auditActionLabel(entry.action)}</span>
                      {hostLabel ? <span className="hf-sub">{hostLabel}</span> : null}
                      {entry.reason && entry.action === 'rollback_created' ? (
                        <span className="up-audit-item__reason">
                          来源批次{' '}
                          <Link className="text-link mono" to={agentUpgradeBatchPath(entry.reason)} state={location.state}>
                            {shortDigest(entry.reason)}
                          </Link>
                        </span>
                      ) : reasonText ? (
                        <span className="up-audit-item__reason">{reasonText}</span>
                      ) : null}
                    </div>
                  </SpineItem>
                )
              })}
            </Spine>
            {auditSorted.length > DEFAULT_AUDIT_LIMIT ? (
              <div className="up-audit-more">
                <Button variant="ghost" size="sm" onClick={() => setAuditExpanded((v) => !v)}>
                  {auditExpanded ? '收起审计记录' : `展开全部 ${auditSorted.length} 条`}
                </Button>
              </div>
            ) : null}
          </>
        )}
      </Panel>

      {/* Host Detail Drawer (hf-sheet) */}
      <Modal
        open={selectedTarget !== null}
        onClose={() => setSelectedHostId(null)}
        title={selectedTarget ? (selectedTarget.name || selectedTarget.instance_id) : ''}
        contentClassName="hf-sheet"
        size="md"
        footer={
          selectedTarget ? (
            <HostDrawerFooter
              target={selectedTarget}
              canAct={canAct}
              submitting={submitting}
              onAction={(action) => openAction(action, selectedTarget.instance_id)}
            />
          ) : undefined
        }
      >
        {selectedTarget ? (
          <HostDetailSheetBody
            batch={current}
            target={selectedTarget}
            nowMs={nowMs}
            copied={copied}
            onCopy={(text) => void copy(text)}
          />
        ) : null}
      </Modal>

      {/* Action Confirmation Modal */}
      {pendingAction && copyModel ? (
        <ActionConfirmationModal
          open
          title={`${pendingAction.action === 'release_wave' ? `放行第 ${current.wave + 1} 波` : ACTION_LABELS[pendingAction.action]}${pendingTarget ? ` · ${pendingTarget.name || pendingTarget.instance_id}` : ''}`}
          current={copyModel.current}
          result={copyModel.result}
          impact={copyModel.impact}
          unchanged={copyModel.unchanged}
          confirmLabel={actionFailure?.kind === 'network' ? '重试' : '确认'}
          disabled={!canAct || submitting || stale || (reasonRequired && !reason.trim())}
          cancelDisabled={submitting}
          error={
            stale
              ? `批次已更新（修订 ${pendingAction.revision} → ${current.revision}），请关闭后按最新状态重新确认。`
              : actionFailure?.message ?? null
          }
          onCancel={closeAction}
          onConfirm={() => void confirmAction()}
        >
          <p className="hf-note">
            批次 <code className="mono" title={current.id}>{shortDigest(current.id)}</code> · 修订 <MonoDigits>{pendingAction.revision}</MonoDigits>
          </p>
          <Input
            label={reasonRequired ? '原因（必填）' : '原因（可选）'}
            value={reason}
            required={reasonRequired}
            disabled={!canAct || submitting}
            placeholder="记录到批次审计"
            onChange={(event) => setReason(event.target.value)}
          />
        </ActionConfirmationModal>
      ) : null}
    </div>
  )
}

function HostDetailSheetBody({
  batch,
  target,
  nowMs,
  copied,
  onCopy,
}: {
  batch: AgentUpgradeBatch
  target: AgentUpgradeBatchTarget
  nowMs: number
  copied: boolean
  onCopy: (text: string) => void
}) {
  const tTone = targetTone(target.state)
  const stateLabel = agentUpgradeStateCopy('target', target.state).label
  const stages = useMemo(() => buildHostStages(target, batch.audit), [target, batch.audit])
  const historyAttempts = target.attempts.filter((a) => a.id !== target.attempt_id)

  return (
    <div className="up-host-sheet">
      <div className="up-host-top">
        <div className="up-host-ver">
          <div className="up-host-ver__line mono">
            {target.current_version || '—'} → {batch.version}
          </div>
          <div className="up-host-ver__sub">
            {waveLabel(target.wave)}
            {target.arch ? <> · <span className="mono">{target.arch}</span></> : null}
            {target.observed_version
              ? <> · 主机回报 <span className="mono">{target.observed_version}</span></>
              : target.state === 'issued' || target.state === 'installed' || target.state === 'uncertain'
                ? ' · 运行版本待确认'
                : null}
          </div>
        </div>
        <State tone={tTone} mark={tTone === 'stale' ? 'icon' : 'dot'}>{stateLabel}</State>
      </div>

      {target.reason ? (
        <div className="up-reason-box" role="status">
          <div className="up-reason-box__copy">
            <strong>{agentUpgradeReasonLabel(target.reason)}</strong>
            <code className="mono up-reason-box__code">{target.reason}</code>
          </div>
          <Button
            variant="ghost"
            size="sm"
            aria-label="复制错误原文"
            onClick={() => onCopy(`${agentUpgradeReasonLabel(target.reason)} (${target.reason})`)}
          >
            <Icon name={copied ? 'check' : 'copy'} size={13} />
            复制
          </Button>
        </div>
      ) : null}

      <div>
        <h3 className="up-section-label">执行阶段</h3>
        <Panel flush>
          <Spine className="up-spine">
            {stages.map((step) => (
              <SpineItem
                key={step.key}
                time={step.time ? <span title={formatFullTime(step.time)}>{formatShortTime(step.time, nowMs)}</span> : '—'}
                tone={step.tone}
                solid={step.solid}
              >
                <div className="up-audit-item">
                  <span className="up-audit-item__act">{step.label}</span>
                  {step.detail ? <span className="hf-dim">{step.detail}</span> : null}
                </div>
              </SpineItem>
            ))}
          </Spine>
        </Panel>
      </div>

      <div>
        <h3 className="up-section-label">尝试与证据</h3>
        <Facts
          columns={2}
          items={[
            {
              label: '主机详情',
              value: (
                <Link className="text-link" to={`/monitoring/${encodeURIComponent(target.instance_id)}`}>
                  打开主机监控
                </Link>
              ),
            },
            {
              label: '实例 ID',
              value: (
                <span className="up-copy-inline mono">
                  {target.instance_id}
                  <Button variant="ghost" size="sm" aria-label="复制实例 ID" onClick={() => onCopy(target.instance_id)}>
                    <Icon name="copy" size={12} />
                  </Button>
                </span>
              ),
            },
            {
              label: '当前尝试 ID',
              value: target.attempt_id ? (
                <span className="up-copy-inline mono" title={target.attempt_id}>
                  {shortDigest(target.attempt_id)}
                  <Button variant="ghost" size="sm" aria-label="复制尝试 ID" onClick={() => onCopy(target.attempt_id)}>
                    <Icon name="copy" size={12} />
                  </Button>
                </span>
              ) : '—',
            },
            {
              label: '尝试序列',
              value: target.attempt_id && (target.live_sequence !== null || target.batch_sequence !== null)
                ? <span className="mono"><MonoDigits>{target.live_sequence ?? '—'}</MonoDigits> / <MonoDigits>{target.batch_sequence ?? '—'}</MonoDigits></span>
                : '—',
            },
            {
              label: '确认时间',
              value: target.confirmed_at ? (
                <span className="mono" title={formatFullTime(target.confirmed_at)}>{formatShortTime(target.confirmed_at, nowMs)}</span>
              ) : '未确认',
            },
            {
              label: '可回滚版本',
              value: target.rollback_version ? <span className="mono">{target.rollback_version}</span> : '—',
            },
            target.target_digest && {
              label: '目标摘要',
              wide: true,
              value: (
                <span className="up-copy-inline mono" title={target.target_digest}>
                  {shortDigest(target.target_digest)}
                  <Button variant="ghost" size="sm" aria-label="复制摘要" onClick={() => onCopy(target.target_digest)}>
                    <Icon name="copy" size={12} />
                  </Button>
                </span>
              ),
            },
          ]}
        />
      </div>

      {historyAttempts.length > 0 ? (
        <div>
          <h3 className="up-section-label">历史尝试（{historyAttempts.length}）</h3>
          <ol className="up-host-attempts">
            {historyAttempts.map((attempt) => (
              <li key={attempt.id}>
                <code className="mono" title={attempt.id}>{shortDigest(attempt.id)}</code>
                <span>
                  {attempt.outcome && attempt.outcome !== attempt.state
                    ? agentUpgradeReasonLabel(attempt.outcome)
                    : agentUpgradeStateCopy('target', attempt.state).label}
                </span>
                <span className="mono hf-dim" title={formatFullTime(attempt.completed_at ?? attempt.created_at)}>
                  {formatShortTime(attempt.completed_at ?? attempt.created_at, nowMs)}
                </span>
                {attempt.sampled_version ? <span>采样 {attempt.sampled_version}</span> : attempt.reported_version ? <span>回报 {attempt.reported_version}</span> : null}
                {attempt.live_sequence !== null && attempt.batch_sequence !== null ? (
                  <span className="mono">序列 {attempt.live_sequence}/{attempt.batch_sequence}</span>
                ) : null}
              </li>
            ))}
          </ol>
          {target.attempts_truncated ? <p className="hf-note">更早的尝试见批次审计。</p> : null}
        </div>
      ) : null}
    </div>
  )
}

function HostDrawerFooter({
  target,
  canAct,
  submitting,
  onAction,
}: {
  target: AgentUpgradeBatchTarget
  canAct: boolean
  submitting: boolean
  onAction: (action: 'retry' | 'rollback') => void
}) {
  const allowed = canAct ? targetActions(target) : []
  const blocked = canAct ? blockedActions(target, TARGET_ACTIONS) : []
  const retryAllowed = allowed.includes('retry')
  const rollbackAllowed = allowed.includes('rollback')
  const retryBlocked = blocked.find((b) => b.action === 'retry')
  const rollbackBlocked = blocked.find((b) => b.action === 'rollback')

  return (
    <div className="up-host-actions">
      <div className="up-host-actions__btns">
        <Button
          variant={retryAllowed ? 'primary' : 'secondary'}
          size="md"
          disabled={!retryAllowed || submitting}
          aria-label={`重试 ${target.name || target.instance_id}`}
          onClick={() => onAction('retry')}
        >
          重试
        </Button>
        <Button
          variant={rollbackAllowed && !retryAllowed ? 'primary' : 'secondary'}
          size="md"
          disabled={!rollbackAllowed || submitting}
          aria-label={`回滚 ${target.name || target.instance_id}`}
          onClick={() => onAction('rollback')}
        >
          {target.rollback_version ? `回滚到 ${target.rollback_version}` : '回滚'}
        </Button>
      </div>
      {retryBlocked || rollbackBlocked ? (
        <div className="up-host-actions__reasons">
          {retryBlocked ? <span>重试不可用：{agentUpgradeReasonLabel(retryBlocked.reason)}</span> : null}
          {rollbackBlocked ? <span>回滚不可用：{agentUpgradeReasonLabel(rollbackBlocked.reason)}</span> : null}
        </div>
      ) : null}
    </div>
  )
}
