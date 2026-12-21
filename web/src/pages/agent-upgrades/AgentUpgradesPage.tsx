import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import { Badge, Button, DataTable, MonoDigits, Timestamp, type DataTableColumn } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import {
  classifyAgentUpgradeError,
  listAgentUpgradeBatches,
  type AgentUpgradeBatch,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { AgentReleaseSourceControl } from './AgentReleaseSourceControl'
import { countBatchTargets, totalWaves } from './agentUpgradePresentation'
import { AgentUpgradeStateBadge } from './AgentUpgradeStateBadge'
import { agentUpgradeBatchPath, type AgentUpgradeNavigationState } from './agentUpgradeRoutes'
import './AgentUpgrade.css'

export function AgentUpgradesPage() {
  const [searchParams] = useSearchParams()
  const instanceId = searchParams.get('instance_id')?.trim() || ''
  // The view is keyed per filter; the global source control sits outside it so an open draft survives filter changes.
  return (
    <div className="page agent-upgrade-page">
      <AgentUpgradesView key={instanceId} instanceId={instanceId} />
      <AgentReleaseSourceControl context="page" />
    </div>
  )
}

function AgentUpgradesView({ instanceId }: { instanceId: string }) {
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const [batches, setBatches] = useState<AgentUpgradeBatch[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [failure, setFailure] = useState<AgentUpgradeFailure | null>(null)
  const [readAt, setReadAt] = useState<Date | null>(null)
  const generationRef = useRef(0)

  const load = useCallback(() => {
    const generation = ++generationRef.current
    listAgentUpgradeBatches(instanceId || undefined)
      .then((result) => {
        if (generation !== generationRef.current) return
        setBatches(result)
        setFailure(null)
        setReadAt(new Date())
      })
      .catch((error: unknown) => {
        if (generation === generationRef.current) setFailure(classifyAgentUpgradeError(error))
      })
      .finally(() => {
        if (generation === generationRef.current) setLoading(false)
      })
  }, [instanceId])

  function refresh() {
    setLoading(true)
    load()
  }

  useEffect(() => {
    load()
    return () => {
      generationRef.current += 1
    }
  }, [load])

  const navigationState: AgentUpgradeNavigationState = { agentUpgradeHistory: `${location.pathname}${location.search}` }
  const instanceName = instanceId
    ? batches?.flatMap((batch) => batch.targets).find((target) => target.instance_id === instanceId)?.name || instanceId
    : ''

  const columns: DataTableColumn<AgentUpgradeBatch>[] = [
    {
      key: 'version',
      label: '目标版本',
      render: (row) => (
        <span className="agent-upgrade-history__version">
          <Link className="agent-upgrade-host mono" to={agentUpgradeBatchPath(row.id)} state={navigationState}>
            {row.version}
          </Link>
          {row.rollback_source_id ? <Badge>回滚</Badge> : null}
        </span>
      ),
    },
    { key: 'state', label: '状态', render: (row) => <AgentUpgradeStateBadge kind="batch" state={row.state} /> },
    {
      key: 'wave',
      label: '波次',
      render: (row) => <span>第 <MonoDigits>{row.wave}</MonoDigits> / <MonoDigits>{totalWaves(row.targets)}</MonoDigits> 波</span>,
    },
    {
      key: 'outcome',
      label: '主机结果',
      render: (row) => {
        const counts = countBatchTargets(row.targets)
        return (
          <span className="agent-upgrade-band__counts">
            成功 <MonoDigits>{counts.succeeded}</MonoDigits> / <MonoDigits>{counts.total}</MonoDigits>
            {counts.failed ? <>{' · '}失败 <MonoDigits>{counts.failed}</MonoDigits></> : null}
            {counts.uncertain ? <>{' · '}待对账 <MonoDigits>{counts.uncertain}</MonoDigits></> : null}
            {counts.unresolved - counts.uncertain > 0 ? <>{' · '}进行中 <MonoDigits>{counts.unresolved - counts.uncertain}</MonoDigits></> : null}
          </span>
        )
      },
    },
    {
      key: 'started',
      label: '发起',
      render: (row) => (row.created_at ? <Timestamp value={row.created_at} mode="absolute" /> : '—'),
    },
  ]

  return (
    <>
      <header className="page__head agent-upgrade-page__head">
        <div className="agent-upgrade-page__title">
          <p className="page-panel__eyebrow">监控</p>
          <h1 className="page__title">Agent 升级记录</h1>
        </div>
        <div className="page__actions agent-upgrade-page__actions">
          <Link className="btn md ghost" to="/monitoring">返回监控</Link>
          <p className="agent-upgrade-quiet">
            {readAt ? <>读取 <Timestamp value={readAt} mode="absolute" /></> : null}
          </p>
          <Button variant="ghost" disabled={loading} onClick={refresh}>{loading ? '正在刷新…' : '刷新'}</Button>
        </div>
      </header>

      {instanceId ? (
        <p className="agent-upgrade-filter" role="status">
          仅显示包含 <strong>{instanceName}</strong> 的批次
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              const next = new URLSearchParams(searchParams)
              next.delete('instance_id')
              setSearchParams(next, { replace: true, state: location.state })
            }}
          >
            显示全部
          </Button>
        </p>
      ) : null}

      {batches && failure ? (
        <p className="monitoring-page__source-error" role="alert">
          刷新失败，仍显示上次读取结果。{failure.message}
          {failure.kind === 'forbidden' ? null : <Button variant="ghost" size="sm" onClick={refresh}>重试</Button>}
        </p>
      ) : null}

      <div className="page__work">
        {batches === null ? (
          failure ? (
            <PageState
              kind="error"
              title={failure.kind === 'unavailable' ? 'Agent 升级未启用' : '升级记录不可用'}
              description={failure.message}
              action={failure.kind === 'unavailable' || failure.kind === 'forbidden' ? undefined : <Button variant="ghost" onClick={refresh}>重试</Button>}
            />
          ) : (
            <PageState kind="loading" title="正在加载升级记录…" />
          )
        ) : batches.length === 0 ? (
          <PageState
            kind="empty"
            title={instanceId ? '该实例没有升级批次' : '暂无升级批次'}
            description="在监控列表勾选实例后选择批量操作中的“在线升级 agent…”，或在实例详情的管理菜单中发起。"
          />
        ) : (
          <div className="agent-upgrade-table" role="region" aria-label="升级批次列表" tabIndex={0}>
            <DataTable
              columns={columns}
              rows={batches}
              rowKey={(row) => row.id}
              onRowClick={(row) => navigate(agentUpgradeBatchPath(row.id), { state: navigationState })}
            />
          </div>
        )}
      </div>
    </>
  )
}
