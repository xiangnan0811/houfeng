import { visualAttrs } from '../../ui/visualAttrs'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'

import { Button, Modal } from '../../components/atoms'
import {
  classifyAgentUpgradeError,
  listAgentUpgradeBatches,
  type AgentUpgradeBatch,
  type AgentUpgradeFailure,
} from '../../lib/agentUpgradeApi'
import { cx, Icon, Notice, PageHead, Panel, Readout, State } from '../../ui'
import { AgentReleaseSourceControl } from './AgentReleaseSourceControl'
import { agentUpgradeBatchPath, type AgentUpgradeNavigationState } from './agentUpgradeRoutes'
import { WaveSquares } from './WaveTrack'
import {
  batchCompactResult,
  batchTone,
  compareSemverDesc,
  formatFullTime,
  formatShortTime,
} from './waveTrackModel'
import './agent-upgrades.css'

export function AgentUpgradesPage() {
  const [searchParams] = useSearchParams()
  const instanceId = searchParams.get('instance_id')?.trim() || ''
  const [sourceOpen, setSourceOpen] = useState(false)

  return (
    <div className="hf-page up-page">
      <AgentUpgradesView
        key={instanceId}
        instanceId={instanceId}
        onOpenSource={() => setSourceOpen(true)}
      />
      <Modal
        open={sourceOpen}
        onClose={() => setSourceOpen(false)}
        title="下载来源与 Center 缓存"
        contentClassName="hf-sheet"
        size="md"
      >
        <AgentReleaseSourceControl context="page" embedded />
      </Modal>
    </div>
  )
}

type VersionBucket = {
  version: string
  count: number
  isLatest: boolean
  isUnknown: boolean
}

function deriveFleetVersions(batches: readonly AgentUpgradeBatch[]): {
  latestVersion: string
  latestCount: number
  totalHosts: number
  unknownCount: number
  buckets: VersionBucket[]
} | null {
  // Derive strictly from existing batch target observed_version reports; never fabricate.
  const hostMap = new Map<string, string>()
  const sortedBatches = [...batches].sort((a, b) => Date.parse(b.created_at ?? '') - Date.parse(a.created_at ?? ''))
  for (const b of sortedBatches) {
    for (const t of b.targets) {
      if (!hostMap.has(t.instance_id)) {
        hostMap.set(t.instance_id, t.observed_version || '')
      } else if (!hostMap.get(t.instance_id) && t.observed_version) {
        hostMap.set(t.instance_id, t.observed_version)
      }
    }
  }
  const reportedVersions = [...hostMap.values()].filter(Boolean)
  if (hostMap.size === 0 || reportedVersions.length === 0) return null

  const counts = new Map<string, number>()
  let unknownCount = 0
  for (const v of hostMap.values()) {
    if (!v) unknownCount++
    else counts.set(v, (counts.get(v) ?? 0) + 1)
  }
  const versions = [...counts.keys()].sort(compareSemverDesc)
  const latestVersion = versions[0]!
  const buckets: VersionBucket[] = versions.map((version, idx) => ({
    version,
    count: counts.get(version)!,
    isLatest: idx === 0,
    isUnknown: false,
  }))
  if (unknownCount > 0) {
    buckets.push({ version: '待确认', count: unknownCount, isLatest: false, isUnknown: true })
  }
  return {
    latestVersion,
    latestCount: counts.get(latestVersion) ?? 0,
    totalHosts: hostMap.size,
    unknownCount,
    buckets,
  }
}

function AgentUpgradesView({
  instanceId,
  onOpenSource,
}: {
  instanceId: string
  onOpenSource: () => void
}) {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const [batches, setBatches] = useState<AgentUpgradeBatch[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [failure, setFailure] = useState<AgentUpgradeFailure | null>(null)
  const [readAt, setReadAt] = useState<Date | null>(null)
  const [mountNowMs] = useState(() => Date.now())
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

  const navigationState: AgentUpgradeNavigationState = {
    agentUpgradeHistory: `${location.pathname}${location.search}`,
  }
  const instanceName = instanceId
    ? batches?.flatMap((b) => b.targets).find((t) => t.instance_id === instanceId)?.name || instanceId
    : ''

  const versionSummary = useMemo(
    () => (!instanceId && batches?.length ? deriveFleetVersions(batches) : null),
    [instanceId, batches],
  )

  const recentTimeline = useMemo(() => {
    if (!batches?.length) return []
    return [...batches]
      .sort((a, b) => Date.parse(a.created_at ?? '') - Date.parse(b.created_at ?? ''))
      .slice(-8)
  }, [batches])

  const activeCount = useMemo(
    () => (batches ?? []).filter((b) => b.state === 'running' || b.state === 'paused' || b.state === 'failed').length,
    [batches],
  )

  const nowMs = readAt ? readAt.getTime() : mountNowMs

  return (
    <>
      <PageHead
        title="Agent 升级记录"
        meta={
          <>
            {batches ? `${batches.length} 个批次` : null}
            {activeCount > 0 ? <span className="up-head-active">{activeCount} 个待处理</span> : null}
            {readAt ? (
              <span className="hf-dim" title={formatFullTime(readAt.toISOString())}>
                读取 {formatShortTime(readAt.toISOString(), nowMs)}
              </span>
            ) : null}
          </>
        }
        actions={
          <>
            <Button variant="secondary" size="md" onClick={onOpenSource}>
              <Icon name="download" size={14} />
              下载来源
            </Button>
            <Button
              variant="ghost"
              size="md"
              className="is-icon"
              aria-label="刷新"
              title="刷新升级记录"
              disabled={loading}
              onClick={refresh}
            >
              <Icon name="refresh" size={15} />
            </Button>
          </>
        }
      />

      {instanceId ? (
        <Notice
          tone="idle"
          action={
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
          }
        >
          仅显示包含 <strong>{instanceName}</strong> 的升级批次
        </Notice>
      ) : null}

      {batches && failure ? (
        <Notice
          tone="alert"
          action={failure.kind === 'forbidden' ? null : <Button variant="ghost" size="sm" onClick={refresh}>重试</Button>}
        >
          刷新失败，仍显示上次读取结果。{failure.message}
        </Notice>
      ) : null}

      {/* Top Instrument Panel (~132px): Fleet observed version bar, or Recent 8 Batches timeline */}
      {batches && batches.length > 0 ? (
        <Panel className="up-hero" aria-label={versionSummary ? '主机版本分布' : '最近批次时间轴'}>
          {versionSummary ? (
            <div className="up-hero__grid">
              <div className="up-hero__readout">
                <Readout
                  value={`${versionSummary.latestCount} / ${versionSummary.totalHosts}`}
                  size="l"
                />
                <div className="up-hero__caption">
                  <span>已报 <strong className="mono">{versionSummary.latestVersion}</strong></span>
                  {versionSummary.unknownCount > 0 ? (
                    <span className="hf-dim"> · {versionSummary.unknownCount} 台待确认</span>
                  ) : null}
                </div>
              </div>
              <div className="up-hero__chart">
                <div className="up-dist-bar" role="img" aria-label={`共 ${versionSummary.totalHosts} 台，${versionSummary.latestCount} 台已报 ${versionSummary.latestVersion}`}>
                  {versionSummary.buckets.map((bucket) => (
                    <div
                      key={bucket.version}
                      className={cx(
                        'up-dist-seg',
                        bucket.isLatest && 'is-latest',
                        bucket.isUnknown && 'is-unknown',
                      )}
                      {...visualAttrs({ flexGrow: bucket.count })}
                      title={`${bucket.version}：${bucket.count} 台`}
                    >
                      <span className="up-dist-seg__ver mono">{bucket.version}</span>
                      <span className="up-dist-seg__cnt mono">{bucket.count}</span>
                    </div>
                  ))}
                </div>
                <div className="up-dist-foot">
                  <span>统计自现有批次的主机回报版本</span>
                  {activeCount > 0 ? (
                    <span className="up-dist-foot__warn">{activeCount} 个批次等待处理或对账</span>
                  ) : (
                    <span>最近批次均已终结</span>
                  )}
                </div>
              </div>
            </div>
          ) : (
            <div className="up-hero__grid">
              <div className="up-hero__readout">
                <Readout value={recentTimeline.length} unit="批" size="l" />
                <div className="up-hero__caption">
                  <span>最近 {recentTimeline.length} 个批次时间轴</span>
                </div>
              </div>
              <div className="up-hero__chart">
                <div className="up-timeline">
                  <div className="up-timeline__rail" />
                  <div className="up-timeline__dots">
                    {recentTimeline.map((b) => {
                      const tone = batchTone(b.state)
                      const res = batchCompactResult(b.state, b.targets, b.wave)
                      return (
                        <Link
                          key={b.id}
                          to={agentUpgradeBatchPath(b.id)}
                          state={navigationState}
                          className={cx('up-tl-node', `is-${tone}`)}
                          title={`${b.version} · ${res.label} · ${formatFullTime(b.created_at)}`}
                        >
                          <span className="up-tl-node__ver mono">{b.version}</span>
                          <i className="up-tl-node__dot" />
                          <time className="mono">{formatShortTime(b.created_at, nowMs)}</time>
                        </Link>
                      )
                    })}
                  </div>
                </div>
              </div>
            </div>
          )}
        </Panel>
      ) : null}

      {/* Main Flush Panel: Batch List */}
      <Panel flush className="up-list-panel" aria-label="升级批次列表">
        {batches === null ? (
          failure ? (
            <div className="up-state-row" role="alert">
              <div>
                <strong>{failure.kind === 'unavailable' ? 'Agent 升级未启用' : '升级记录不可用'}</strong>
                <p className="hf-dim">{failure.message}</p>
              </div>
              {failure.kind === 'unavailable' || failure.kind === 'forbidden' ? null : (
                <Button variant="secondary" size="sm" onClick={refresh}>重试</Button>
              )}
            </div>
          ) : (
            <div className="up-state-row" role="status">
              <span className="hf-dim">正在加载升级记录…</span>
            </div>
          )
        ) : batches.length === 0 ? (
          <div className="up-state-row">
            <span className="hf-sub">
              {instanceId ? '该监控实例还没有升级批次。' : '还没有 Agent 升级批次，可在监控列表勾选主机发起。'}
            </span>
            <Link className="btn sm primary" to="/monitoring">去监控列表</Link>
          </div>
        ) : (
          <div className="up-batch-list" role="list">
            <div className="up-batch-row up-batch-row--head" aria-hidden="true">
              <span>目标版本</span>
              <span>波次轨道</span>
              <span>结果</span>
              <span className="up-col-right">发起</span>
              <span />
            </div>
            {batches.map((b) => {
              const result = batchCompactResult(b.state, b.targets, b.wave)
              return (
                <div key={b.id} role="listitem">
                  <Link
                    to={agentUpgradeBatchPath(b.id)}
                    state={navigationState}
                    className="up-batch-row"
                    title={`批次 ${b.id} · ${b.version} · ${result.label}`}
                  >
                    <span className="up-batch-ver">
                      <span className="mono up-batch-ver__num">{b.version}</span>
                      {b.rollback_source_id ? <span className="up-rollback-tag">回滚</span> : null}
                    </span>
                    <span className="up-batch-track">
                      <WaveSquares targets={b.targets} />
                    </span>
                    <span className="up-batch-res">
                      <State tone={result.tone} mark={result.tone === 'stale' ? 'icon' : 'dot'}>
                        {result.label}
                      </State>
                    </span>
                    <time
                      className="up-batch-time mono up-col-right"
                      dateTime={b.created_at ?? undefined}
                      title={formatFullTime(b.created_at)}
                    >
                      {formatShortTime(b.created_at, nowMs)}
                    </time>
                    <Icon name="right" size={14} className="up-batch-chev" />
                  </Link>
                </div>
              )
            })}
          </div>
        )}
      </Panel>
    </>
  )
}
