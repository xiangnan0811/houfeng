import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'

import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { Button, DataTable, Input, MonoDigits, Timestamp, type DataTableColumn } from '../../components/atoms'
import { ObservabilityNotice } from '../../components/observability'
import { PageState } from '../../components/PageState'
import {
  classifyAgentUpgradeError,
  getAgentUpgradeBatch,
  postAgentUpgradeAction,
  type AgentUpgradeAction,
  type AgentUpgradeBatch,
  type AgentUpgradeBatchTarget,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import {
  ACTION_LABELS,
  agentUpgradeReasonLabel,
  agentUpgradeStateCopy,
  auditActionLabel,
  batchActions,
  releaseExceptions,
  blockedActions,
  BATCH_ACTIONS,
  TARGET_ACTIONS,
  countBatchTargets,
  groupByWave,
  shortDigest,
  targetActions,
  totalWaves,
  waveLabel,
} from './agentUpgradePresentation'
import { AgentUpgradeStateBadge } from './AgentUpgradeStateBadge'
import { agentUpgradeBatchPath, agentUpgradeHistoryHref } from './agentUpgradeRoutes'
import './AgentUpgrade.css'

/** Bounded follow-up while permits are outstanding; stops once nothing can change without an operator. */
const ACTIVE_REFRESH_MS = 5_000

type PendingAction = {
  action: AgentUpgradeAction
  instanceId?: string
  revision: number
  key: string
}

function actionCopy(action: AgentUpgradeAction, batch: AgentUpgradeBatch, target: AgentUpgradeBatchTarget | undefined, exceptions: number) {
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

export function AgentUpgradeBatchPage() {
  const { batchId = '' } = useParams()
  return <AgentUpgradeBatchView key={batchId} batchId={batchId} />
}

function AgentUpgradeBatchView({ batchId }: { batchId: string }) {
  const location = useLocation()
  const navigate = useNavigate()
  const [batch, setBatch] = useState<AgentUpgradeBatch | null>(null)
  const [readAt, setReadAt] = useState<Date | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadFailure, setLoadFailure] = useState<AgentUpgradeFailure | null>(null)
  const [pendingAction, setPendingAction] = useState<PendingAction | null>(null)
  const [reason, setReason] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [actionFailure, setActionFailure] = useState<AgentUpgradeFailure | null>(null)
  const generationRef = useRef(0)
  const submittingRef = useRef(false)
  const mountedRef = useRef(true)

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
    // Interval rather than timeout: a tick skipped while the tab is hidden still re-checks on the next one.
    const timer = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return
      setLoading(true)
      void load()
    }, ACTIVE_REFRESH_MS)
    return () => window.clearInterval(timer)
  }, [followUp, pendingAction, loading, readAt, load])

  const historyHref = agentUpgradeHistoryHref(location.state)

  if (!batch) {
    if (loadFailure) {
      return (
        <div className="page agent-upgrade-page">
          <PageState
            kind={loadFailure.kind === 'not_found' ? 'notfound' : 'error'}
            title={loadFailure.kind === 'unavailable' ? 'Agent 升级未启用' : '升级批次不可用'}
            description={loadFailure.message}
            action={(
              <>
                <Link className="btn md ghost" to={historyHref}>返回升级记录</Link>
                {loadFailure.kind === 'unavailable' || loadFailure.kind === 'not_found' || loadFailure.kind === 'forbidden' ? null : (
                  <Button variant="ghost" onClick={refresh}>重试</Button>
                )}
              </>
            )}
          />
        </div>
      )
    }
    return (
      <div className="page agent-upgrade-page">
        <PageState kind="loading" title="正在加载升级批次…" />
      </div>
    )
  }

  const current = batch
  const summary = countBatchTargets(current.targets)
  const waves = totalWaves(current.targets)
  const readOnly = READ_ONLY_PREVIEW
  const canAct = !readOnly && !loadFailure
  const allowedBatch = canAct ? batchActions(current) : []
  const pendingTarget = pendingAction?.instanceId
    ? current.targets.find((target) => target.instance_id === pendingAction.instanceId)
    : undefined
  const stale = pendingAction !== null && pendingAction.revision !== current.revision
  const exceptions = releaseExceptions(current)
  // Center states which actions need an operator reason at this revision.
  const reasonRequired = pendingAction
    ? (pendingTarget ?? current).action_requires_reason.includes(pendingAction.action)
    : false
  const names = new Map(current.targets.map((target) => [target.instance_id, target.name || target.instance_id]))

  function openAction(action: AgentUpgradeAction, instanceId?: string) {
    if (!canAct || submittingRef.current) return
    setPendingAction({ action, revision: current.revision, key: crypto.randomUUID(), ...(instanceId ? { instanceId } : {}) })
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
      const result = await postAgentUpgradeAction(current.id, {
        action: request.action,
        revision: request.revision,
        ...(request.instanceId ? { instance_id: request.instanceId } : {}),
        ...(trimmed ? { reason: trimmed } : {}),
      }, request.key)
      if (!mountedRef.current) return
      if (result.id !== current.id) {
        // Rollback is tracked as a new single-host batch; the original keeps its outcome.
        setPendingAction(null)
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
      setActionFailure(failure.kind === 'conflict'
        ? { kind: 'conflict', message: '批次已在别处变化，本次请求未执行。已重新读取，请按最新状态重新确认。' }
        : failure)
      if (failure.kind === 'conflict') refresh()
      if (failure.kind === 'forbidden') setLoadFailure(failure)
    } finally {
      submittingRef.current = false
      if (mountedRef.current) setSubmitting(false)
    }
  }

  const targetColumns: DataTableColumn<AgentUpgradeBatchTarget>[] = [
    {
      key: 'host',
      label: '主机',
      render: (row) => (
        <Link className="agent-upgrade-host" to={`/monitoring/${encodeURIComponent(row.instance_id)}`}>
          {row.name || row.instance_id}
        </Link>
      ),
    },
    { key: 'arch', label: '架构', width: 72, cellClassName: 'mono', render: (row) => row.arch || '—' },
    {
      key: 'version',
      label: '版本',
      render: (row) => (
        <div className="agent-upgrade-version">
          <span className="mono">{row.current_version || '—'} → {current.version}</span>
          {row.observed_version ? (
            <span className="agent-upgrade-quiet">主机回报 <span className="mono">{row.observed_version}</span></span>
          ) : row.state === 'issued' || row.state === 'installed' || row.state === 'uncertain' ? (
            <span className="agent-upgrade-quiet">运行版本待确认</span>
          ) : null}
        </div>
      ),
    },
    {
      key: 'state',
      label: '结果',
      render: (row) => (
        <div className="agent-upgrade-state">
          <AgentUpgradeStateBadge kind="target" state={row.state} />
          {row.reason ? <span className="agent-upgrade-state__reason">{agentUpgradeReasonLabel(row.reason)}</span> : null}
        </div>
      ),
    },
    {
      key: 'evidence',
      label: '证据',
      render: (row) => <TargetEvidence target={row} />,
    },
    {
      key: 'actions',
      width: 180,
      label: <span className="visually-hidden">主机操作</span>,
      align: 'right',
      render: (row) => {
        const actions = canAct ? targetActions(row) : []
        const blocked = canAct ? blockedActions(row, TARGET_ACTIONS) : []
        if (actions.length === 0 && blocked.length === 0) return null
        return (
          <div className="agent-upgrade-row-actions">
            {actions.map((action) => (
              <Button
                key={action}
                variant="ghost"
                size="sm"
                disabled={submitting}
                aria-label={`${ACTION_LABELS[action]} ${row.name || row.instance_id}`}
                onClick={() => openAction(action, row.instance_id)}
              >
                {action === 'rollback' && row.rollback_version ? `回滚到 ${row.rollback_version}` : ACTION_LABELS[action]}
              </Button>
            ))}
            {blocked.map(({ action, reason }) => (
              <span key={action} className="agent-upgrade-blocked">
                {ACTION_LABELS[action]}不可用：{agentUpgradeReasonLabel(reason)}
              </span>
            ))}
          </div>
        )
      },
    },
  ]

  const copy = pendingAction ? actionCopy(pendingAction.action, current, pendingTarget, exceptions.length) : null
  const blockedBatch = canAct ? blockedActions(current, BATCH_ACTIONS) : []
  const terminal = current.state === 'succeeded' || current.state === 'cancelled' || current.state === 'completed_with_exceptions'
  const nextWaveReady = allowedBatch.includes('release_wave')
  const audit = [...current.audit].sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
  const rollbackSource = current.rollback_source_id

  return (
    <div className="page agent-upgrade-page">
      <header className="page__head agent-upgrade-page__head">
        <div className="agent-upgrade-page__title">
          <p className="page-panel__eyebrow">{rollbackSource ? 'Agent 回滚批次' : 'Agent 升级批次'}</p>
          <h1 className="page__title">
            {rollbackSource ? '回滚到' : '升级到'} <span className="mono">{current.version}</span>
          </h1>
        </div>
        <div className="page__actions agent-upgrade-page__actions">
          <Link className="btn md ghost" to={historyHref}>升级记录</Link>
          <p className="agent-upgrade-quiet">
            {readAt ? <>读取 <Timestamp value={readAt} mode="absolute" /></> : null}
          </p>
          <Button variant="ghost" disabled={loading} onClick={refresh}>{loading ? '正在刷新…' : '刷新'}</Button>
        </div>
      </header>

      <div className="agent-upgrade-band" aria-label="批次状态">
        <AgentUpgradeStateBadge kind="batch" state={current.state} />
        <span>第 <MonoDigits>{current.wave}</MonoDigits> / <MonoDigits>{waves}</MonoDigits> 波</span>
        <span>每波 <MonoDigits>{current.wave_size}</MonoDigits> 台</span>
        <span className="agent-upgrade-band__counts">
          成功 <MonoDigits>{summary.succeeded}</MonoDigits>
          {' · '}进行中 <MonoDigits>{summary.unresolved - summary.uncertain}</MonoDigits>
          {' · '}等待 <MonoDigits>{summary.pending}</MonoDigits>
          {summary.failed ? <>{' · '}失败 <MonoDigits>{summary.failed}</MonoDigits></> : null}
          {summary.uncertain ? <>{' · '}待对账 <MonoDigits>{summary.uncertain}</MonoDigits></> : null}
          {summary.cancelled ? <>{' · '}已取消 <MonoDigits>{summary.cancelled}</MonoDigits></> : null}
          {' / '}共 <MonoDigits>{summary.total}</MonoDigits> 台
        </span>
        <span className="agent-upgrade-quiet">修订 <MonoDigits>{current.revision}</MonoDigits></span>
      </div>

      <div className="agent-upgrade-notices">
        {loadFailure ? (
          <ObservabilityNotice
            tone="alert"
            mark="读取失败"
            role="alert"
            title="刷新失败，以下为上次读取结果。"
            detail={loadFailure.message}
            action={loadFailure.kind === 'forbidden' ? undefined : <Button variant="ghost" size="sm" onClick={refresh}>重试</Button>}
          />
        ) : null}
        {!terminal && summary.failed + summary.uncertain > 0 ? (
          <ObservabilityNotice
            tone="critical"
            mark="需处理"
            role="alert"
            title={`${summary.failed} 台失败，${summary.uncertain} 台待对账。`}
            detail="批次不会自动继续。待对账的主机需等待主机签名终态回报；失败主机可在批次暂停后重试，核实未切换或已回滚的失败可附原因放行下一波。"
          />
        ) : null}
        {current.state === 'completed_with_exceptions' ? (
          <ObservabilityNotice
            tone="alert"
            mark="有例外"
            title={`批次已结束，${summary.failed} 台保持失败结果。`}
            detail="这些主机已核实未切换或已回滚，失败结果如实保留在审计中。"
          />
        ) : null}
        {current.state === 'paused' && summary.unresolved > 0 ? (
          <ObservabilityNotice
            tone="maintenance"
            mark="已暂停"
            title={`仍有 ${summary.unresolved} 个已签发的许可在执行中。`}
            detail="暂停只停止签发新许可，不撤回已下发的许可；这些主机的结果以回报为准。"
          />
        ) : null}
        {current.state === 'cancelled' && summary.unresolved > 0 ? (
          <ObservabilityNotice
            tone="offline"
            mark="已取消"
            title={`仍有 ${summary.unresolved} 台在等待主机回报终态。`}
            detail="取消不会伪造结果；这些主机在回报前保留原状态。"
          />
        ) : null}
        {nextWaveReady ? (
          <ObservabilityNotice
            tone="notice"
            mark="待放行"
            title={exceptions.length > 0
              ? `${waveLabel(current.wave)}已结束，${exceptions.length} 台失败，Center 允许附原因放行。`
              : `${waveLabel(current.wave)}已全部成功。`}
            detail={current.action_requires_reason.includes('release_wave') ? '放行下一波需要填写原因。' : '下一波需要手动放行。'}
          />
        ) : null}
        {current.allowed_actions === null && !readOnly ? (
          <ObservabilityNotice
            tone="offline"
            mark="无操作"
            title="Center 未返回此批次的可用操作，暂不提供操作。"
            detail="刷新后仍如此，说明 Center 版本与此页面不一致。"
          />
        ) : null}
      </div>

      {allowedBatch.length > 0 ? (
        <div className="agent-upgrade-toolbar" role="group" aria-label="批次操作">
          {allowedBatch.map((action) => (
            <Button
              key={action}
              variant={action === 'release_wave' ? 'primary' : 'secondary'}
              size="sm"
              disabled={submitting}
              onClick={() => openAction(action)}
            >
              {action === 'release_wave' ? `放行第 ${current.wave + 1} 波` : ACTION_LABELS[action]}
            </Button>
          ))}
        </div>
      ) : null}
      {blockedBatch.length > 0 ? (
        <ul className="agent-upgrade-blocked-list" aria-label="暂不可用的批次操作">
          {blockedBatch.map(({ action, reason }) => (
            <li key={action} className="agent-upgrade-blocked">
              {ACTION_LABELS[action]}不可用：{agentUpgradeReasonLabel(reason)}
            </li>
          ))}
        </ul>
      ) : null}

      <div className="agent-upgrade-waves">
        {groupByWave(current.targets).map(({ wave, targets }) => {
          const waveCounts = countBatchTargets(targets)
          return (
            <section key={wave} className="agent-upgrade-wave" aria-labelledby={`agent-upgrade-wave-${wave}`}>
              <header className="agent-upgrade-wave__head">
                <h2 id={`agent-upgrade-wave-${wave}`} className="agent-upgrade-wave__title">{waveLabel(wave)}</h2>
                <span className="agent-upgrade-quiet">
                  {wave > current.wave ? '未放行 · ' : wave === current.wave ? '当前波次 · ' : ''}
                  成功 {waveCounts.succeeded} / {waveCounts.total}
                </span>
              </header>
              <div className="agent-upgrade-table agent-upgrade-table--wave" role="region" aria-label={`${waveLabel(wave)}主机结果`} tabIndex={0}>
                <DataTable columns={targetColumns} rows={targets} rowKey={(row) => row.instance_id} />
              </div>
            </section>
          )
        })}
      </div>

      <section className="agent-upgrade-audit" aria-labelledby="agent-upgrade-audit-title">
        <h2 id="agent-upgrade-audit-title" className="agent-upgrade-wave__title">审计</h2>
        {audit.length === 0 ? (
          <p className="agent-upgrade-quiet">暂无审计记录。</p>
        ) : (
          <ol className="agent-upgrade-audit__list">
            {audit.map((entry, index) => (
              <li key={`${entry.at}-${entry.action}-${entry.instance_id ?? ''}-${index}`} className="agent-upgrade-audit__item">
                <Timestamp value={entry.at} mode="absolute" className="agent-upgrade-audit__time" />
                <span className="agent-upgrade-audit__action">{auditActionLabel(entry.action)}</span>
                {entry.instance_id ? <span>{names.get(entry.instance_id) ?? entry.instance_id}</span> : null}
                {entry.attempt_id ? <code className="mono" title={entry.attempt_id}>{shortDigest(entry.attempt_id)}</code> : null}
                <span className="agent-upgrade-quiet">{entry.actor === 'system' || !entry.actor ? 'Center' : entry.actor}</span>
                {entry.reason && entry.action === 'rollback_created' ? (
                  // A rollback batch records the batch it was created from.
                  <span className="agent-upgrade-audit__reason">
                    来源批次 <Link className="agent-upgrade-host mono" to={agentUpgradeBatchPath(entry.reason)} state={location.state}>{shortDigest(entry.reason)}</Link>
                  </span>
                ) : entry.reason ? (
                  <span className="agent-upgrade-audit__reason">
                    {/* System events carry Center reason codes; operator reasons are free text. */}
                    {entry.actor === 'system' || entry.action === 'source_observed' ? agentUpgradeReasonLabel(entry.reason) : entry.reason}
                  </span>
                ) : null}
              </li>
            ))}
          </ol>
        )}
      </section>

      {pendingAction && copy ? (
        <ActionConfirmationModal
          open
          title={`${pendingAction.action === 'release_wave' ? `放行第 ${current.wave + 1} 波` : ACTION_LABELS[pendingAction.action]}${pendingTarget ? ` · ${pendingTarget.name || pendingTarget.instance_id}` : ''}`}
          current={copy.current}
          result={copy.result}
          impact={copy.impact}
          unchanged={copy.unchanged}
          confirmLabel={actionFailure?.kind === 'network' ? '重试' : '确认'}
          disabled={!canAct || submitting || stale || (reasonRequired && !reason.trim())}
          cancelDisabled={submitting}
          error={stale
            ? `批次已更新（修订 ${pendingAction.revision} → ${current.revision}），请关闭后按最新状态重新确认。`
            : actionFailure?.message ?? null}
          onCancel={closeAction}
          onConfirm={() => void confirmAction()}
        >
          <p className="agent-upgrade-quiet">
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

function TargetEvidence({ target }: { target: AgentUpgradeBatchTarget }) {
  const history = target.attempts.filter((attempt) => attempt.id !== target.attempt_id)
  return (
    <>
      <dl className="agent-upgrade-evidence">
        <div><dt>尝试</dt><dd className="mono" title={target.attempt_id || undefined}>{target.attempt_id ? shortDigest(target.attempt_id) : '—'}</dd></div>
        {target.attempt_id && (target.live_sequence !== null || target.batch_sequence !== null) ? (
          <div><dt>序列</dt><dd><MonoDigits>{target.live_sequence ?? '—'}</MonoDigits> / <MonoDigits>{target.batch_sequence ?? '—'}</MonoDigits></dd></div>
        ) : null}
        <div><dt>确认</dt><dd>{target.confirmed_at ? <Timestamp value={target.confirmed_at} mode="absolute" /> : '未确认'}</dd></div>
      </dl>
      {history.length > 0 ? (
        <details className="agent-upgrade-attempts">
          <summary>历史尝试（{history.length}）</summary>
          <ol>
            {history.map((attempt) => (
              <li key={attempt.id}>
                <code className="mono" title={attempt.id}>{shortDigest(attempt.id)}</code>
                {' · '}{attempt.outcome && attempt.outcome !== attempt.state
                  ? agentUpgradeReasonLabel(attempt.outcome)
                  : agentUpgradeStateCopy('target', attempt.state).label}
                {' · '}<Timestamp value={attempt.completed_at ?? attempt.created_at} mode="absolute" />
                {attempt.sampled_version ? <> · 采样 {attempt.sampled_version}</> : attempt.reported_version ? <> · 回报 {attempt.reported_version}</> : null}
                {attempt.live_sequence !== null && attempt.batch_sequence !== null ? <> · 序列 {attempt.live_sequence} / {attempt.batch_sequence}</> : null}
              </li>
            ))}
          </ol>
          {target.attempts_truncated ? <p>更早的尝试见批次审计。</p> : null}
        </details>
      ) : null}
    </>
  )
}
