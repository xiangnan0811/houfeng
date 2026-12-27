import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'

import { Button, Modal, MonoDigits, TabPanel, Tabs } from '../components/atoms'
import { DependencyStatusCorrection } from '../components/DependencyStatusCorrection'
import {
  ApiError,
  getVPSArchiveReview,
  getVPSTimeline,
  listSubscriptions,
  restoreVPSFromArchive,
} from '../lib/api'
import { formatDateTime, formatOptional } from '../lib/format'
import type { ArchiveReview, SubscriptionRecord, VPSTimeline } from '../lib/types'
import { useCopyToClipboard } from '../lib/useCopyToClipboard'
import { vpsLocationLabel } from './assetPageUtils'
import { VPSLifecycleWorkspace } from './vps-detail/VPSLifecycleWorkspace'
import { archiveDayLabel, archiveTimelineEntries } from './archive/archivePageHelpers'
import { ArchiveCloseoutPanel } from './archive/ArchiveCloseoutPanel'
import { ArchiveLifeline } from './archive/ArchiveLifeline'
import {
  ArchiveSubsection,
  ArchiveTimeline,
  ArchiveUserRecords,
  DomainsTable,
  MonitoringHistoryTable,
  ServicesTable,
  SubscriptionTable,
  TargetHistoryTable,
} from './archive/ArchiveReviewPanels'
import { Facts, Icon, Notice, PageHead, Panel } from '../ui'
import './archive/archive.css'

type AsyncState<T> = {
  loading: boolean
  error: string | null
  data: T
}

type ArchiveTab = 'records' | 'billing' | 'assets' | 'monitoring' | 'timeline'

const ARCHIVE_TABS_ID = 'archive-review'

function describeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

function parseEventTime(t?: string | null): number {
  if (!t) return -Infinity
  const parsed = Date.parse(t)
  return Number.isNaN(parsed) ? -Infinity : parsed
}

function formatArchivedMeta(iso?: string | null): string {
  if (!iso) return '未记录归档时间'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '已归档'
  const now = new Date()
  const pad2 = (n: number) => String(n).padStart(2, '0')
  const sameYear = d.getFullYear() === now.getFullYear()
  return sameYear
    ? `已归档 ${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
    : `已归档 ${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

export function ArchiveDetailPage() {
  const { vpsId } = useParams()
  return (
    <ArchiveDetailPageContent
      key={vpsId ?? 'missing-vps-id'}
      {...(vpsId === undefined ? {} : { vpsId })}
    />
  )
}

function ArchiveDetailPageContent({ vpsId }: { vpsId?: string }) {
  const navigate = useNavigate()
  const location = useLocation()
  const { copy, copied } = useCopyToClipboard()

  const [reviewState, setReviewState] = useState<AsyncState<ArchiveReview | null>>({
    loading: true,
    error: null,
    data: null,
  })
  const [timelineState, setTimelineState] = useState<AsyncState<VPSTimeline | null>>({
    loading: true,
    error: null,
    data: null,
  })
  const [subscriptionsState, setSubscriptionsState] = useState<AsyncState<SubscriptionRecord[] | null>>({
    loading: true,
    error: null,
    data: null,
  })
  const [restoreSubmitting, setRestoreSubmitting] = useState(false)
  const [restoreError, setRestoreError] = useState<string | null>(null)
  const [restoreOpen, setRestoreOpen] = useState(false)
  const [restoreReason, setRestoreReason] = useState('')
  const [archiveNotice, setArchiveNotice] = useState<string | null>(null)
  const [statusTarget, setStatusTarget] = useState<{ kind: 'service' | 'domain'; id: string; name: string; status: string } | null>(null)
  const [specsOpen, setSpecsOpen] = useState(false)
  const [tab, setTab] = useState<ArchiveTab>('records')

  const restoreTriggerRef = useRef<HTMLButtonElement>(null)
  const restoreSubmittingRef = useRef(false)
  const reviewGenRef = useRef(0)
  const timelineGenRef = useRef(0)
  const subsGenRef = useRef(0)

  const fetchTimeline = useCallback((id: string, gen: number) => {
    getVPSTimeline(id)
      .then((timeline) => {
        if (gen === timelineGenRef.current) setTimelineState({ loading: false, error: null, data: timeline })
      })
      .catch((error: unknown) => {
        if (gen === timelineGenRef.current) {
          setTimelineState({ loading: false, error: describeError(error, '加载变更历史失败'), data: null })
        }
      })
  }, [])

  const fetchSubscriptions = useCallback((id: string, gen: number) => {
    listSubscriptions({ vps_id: id, sort: 'renew_at', order: 'asc', asset_scope: 'all' })
      .then((subscriptions) => {
        if (gen === subsGenRef.current) setSubscriptionsState({ loading: false, error: null, data: subscriptions })
      })
      .catch((error: unknown) => {
        if (gen === subsGenRef.current) {
          setSubscriptionsState((prev) => ({
            loading: false,
            error: describeError(error, '加载历史账单失败'),
            data: prev.data,
          }))
        }
      })
  }, [])

  const fetchReview = useCallback((id: string, gen: number) => {
    getVPSArchiveReview(id)
      .then((review) => {
        if (gen !== reviewGenRef.current) return
        if (review.vps.lifecycle_status !== 'archived') {
          navigate('/vps/' + encodeURIComponent(review.vps.vps_id), { replace: true, state: location.state })
          return
        }
        setReviewState({ loading: false, error: null, data: review })
        fetchTimeline(id, ++timelineGenRef.current)
        fetchSubscriptions(id, ++subsGenRef.current)
      })
      .catch((error: unknown) => {
        if (gen !== reviewGenRef.current) return
        setReviewState({ loading: false, error: describeError(error, '加载归档详情失败'), data: null })
      })
  }, [navigate, location.state, fetchTimeline, fetchSubscriptions])

  useEffect(() => {
    if (!vpsId) return
    reviewGenRef.current += 1
    timelineGenRef.current += 1
    subsGenRef.current += 1
    fetchReview(vpsId, reviewGenRef.current)
    return () => {
      ++reviewGenRef.current
      ++timelineGenRef.current
      ++subsGenRef.current
    }
  }, [vpsId, fetchReview])

  const handleRetryReview = useCallback(() => {
    if (!vpsId) return
    setReviewState({ loading: true, error: null, data: null })
    fetchReview(vpsId, ++reviewGenRef.current)
  }, [vpsId, fetchReview])

  const handleRetryTimeline = useCallback(() => {
    if (!vpsId) return
    setTimelineState({ loading: true, error: null, data: null })
    fetchTimeline(vpsId, ++timelineGenRef.current)
  }, [vpsId, fetchTimeline])

  const handleRetrySubscriptions = useCallback(() => {
    if (!vpsId) return
    setSubscriptionsState((prev) => ({ ...prev, loading: true, error: null }))
    fetchSubscriptions(vpsId, ++subsGenRef.current)
  }, [vpsId, fetchSubscriptions])

  async function handleRestore() {
    if (restoreSubmittingRef.current || !reviewState.data) return
    const reason = restoreReason.trim()
    if (!reason) {
      setRestoreError('需要填写恢复原因。')
      return
    }
    const targetVpsId = reviewState.data.vps.vps_id
    const currentGen = reviewGenRef.current
    restoreSubmittingRef.current = true
    setRestoreSubmitting(true)
    setRestoreError(null)
    try {
      await restoreVPSFromArchive(targetVpsId, { reason })
      if (currentGen !== reviewGenRef.current) return
      navigate(`/vps/${encodeURIComponent(targetVpsId)}?reorganize=1`, { replace: true, state: location.state })
    } catch (error: unknown) {
      if (currentGen !== reviewGenRef.current) return
      setRestoreError(describeError(error, '恢复归档 VPS 失败'))
    } finally {
      if (currentGen === reviewGenRef.current) {
        restoreSubmittingRef.current = false
        setRestoreSubmitting(false)
      }
    }
  }

  if (!vpsId) {
    return (
      <div className="hf-page ar-page">
        <PageHead title="归档详情" />
        <Panel>
          <div className="ar-state-row" role="alert">
            <span>缺少归档 VPS ID。</span>
            <Link className="btn sm secondary" to="/archive">返回归档列表</Link>
          </div>
        </Panel>
      </div>
    )
  }

  if (reviewState.loading) {
    return (
      <div className="hf-page ar-page">
        <PageHead title="归档详情" />
        <Panel>
          <div className="ar-state-row" role="status">正在加载归档详情…</div>
        </Panel>
      </div>
    )
  }

  if (reviewState.error || !reviewState.data) {
    return (
      <div className="hf-page ar-page">
        <PageHead title="归档详情" />
        <Panel>
          <div className="ar-state-row" role="alert">
            <span>归档详情加载失败：{reviewState.error ?? '未找到记录'}</span>
            <div className="hf-row">
              <Button variant="secondary" size="sm" onClick={handleRetryReview}>重试</Button>
              <Link className="btn sm ghost" to="/archive">归档列表</Link>
            </div>
          </div>
        </Panel>
      </div>
    )
  }

  const review = reviewState.data
  const vps = review.vps
  const isArchived = vps.lifecycle_status === 'archived'
  const reviewSnapshotSubscriptions = review.subscriptions.map((s) => s.record)
  const effectiveSubscriptions = subscriptionsState.data !== null ? subscriptionsState.data : reviewSnapshotSubscriptions
  const isUsingSnapshotFallback = subscriptionsState.data === null && reviewSnapshotSubscriptions.length > 0 && subscriptionsState.error !== null

  const sortedSubscriptions = [...effectiveSubscriptions].sort((a, b) => (
    parseEventTime(b.renew_at || b.started_at) - parseEventTime(a.renew_at || a.started_at)
  ))
  const timeline = timelineState.data
  const sortedExperienceLogs = timeline
    ? [...timeline.experience_logs].sort((a, b) => parseEventTime(b.occurred_at || b.created_at) - parseEventTime(a.occurred_at || a.created_at))
    : []
  const timelineEntries = timeline ? archiveTimelineEntries(timeline) : []

  const sshUser = vps.ssh_user ? `${vps.ssh_user}@` : ''
  const sshPort = vps.ssh_port ? ` -p ${vps.ssh_port}` : ''
  const sshCommand = vps.ssh_host ? `ssh ${sshUser}${vps.ssh_host}${sshPort}` : ''
  const locationLabel = `${vpsLocationLabel(vps)}${vps.datacenter ? ` · ${vps.datacenter}` : ''}`
  const system = [vps.os_name, vps.virtualization].filter(Boolean).join(' · ')

  const tabs = [
    { value: 'records' as const, label: '使用记录', count: sortedExperienceLogs.length },
    { value: 'billing' as const, label: '账单', count: effectiveSubscriptions.length },
    { value: 'assets' as const, label: '服务与域名', count: review.services.length + review.domains.length },
    { value: 'monitoring' as const, label: '监控与探测', count: review.monitoring_instance_links.length + review.target_links.length },
    { value: 'timeline' as const, label: '时间线', count: timelineEntries.length },
  ]

  return (
    <div className="hf-page ar-page">
      <PageHead
        title={<span title={vps.vps_id}>{vps.display_name}</span>}
        meta={
          <>
            <span title={vps.archived_at ? formatDateTime(vps.archived_at) : undefined}>
              {formatArchivedMeta(vps.archived_at)}
            </span>
            <span className="hf-dim">
              {[formatOptional(vps.provider_name), locationLabel].filter(Boolean).join(' · ')}
            </span>
          </>
        }
        actions={
          isArchived ? (
            <Button
              ref={restoreTriggerRef}
              variant="secondary"
              size="md"
              onClick={() => {
                setRestoreError(null)
                setRestoreOpen(true)
              }}
            >
              恢复管理
            </Button>
          ) : null
        }
      />

      {archiveNotice ? <Notice tone="ok">{archiveNotice}</Notice> : null}

      {/* Archive Lifeline (~120px, matching VPS detail style) */}
      <ArchiveLifeline
        vps={vps}
        timeline={timeline}
        subscriptions={effectiveSubscriptions}
        subscriptionsLoading={subscriptionsState.loading}
        subscriptionsError={subscriptionsState.error}
      />

      {/* Two columns 1.85:1 */}
      <div className="hf-cols ar-detail-cols">
        <Panel flush className="ar-tabs-panel">
          <div className="ar-tabs-head">
            <Tabs
              label="归档详情分区"
              idBase={ARCHIVE_TABS_ID}
              items={tabs}
              value={tab}
              onChange={(value) => setTab(value as ArchiveTab)}
              variant="underline"
            />
          </div>

          <TabPanel idBase={ARCHIVE_TABS_ID} value={tab} className="ar-tab-body">
            {tab === 'records' ? (
              timelineState.loading ? (
                <div className="ar-state-row" role="status">正在加载使用记录…</div>
              ) : timelineState.error ? (
                <div className="ar-state-row" role="alert">
                  <span>使用记录加载失败：{timelineState.error}</span>
                  <Button variant="secondary" size="sm" onClick={handleRetryTimeline}>重试</Button>
                </div>
              ) : (
                <ArchiveUserRecords records={sortedExperienceLogs} />
              )
            ) : null}

            {tab === 'billing' ? (
              <div className="ar-tab-stack">
                {subscriptionsState.error ? (
                  <div className="ar-tab-notice">
                    <Notice
                      tone="alert"
                      action={<Button variant="ghost" size="sm" onClick={handleRetrySubscriptions}>重试</Button>}
                    >
                      {isUsingSnapshotFallback
                        ? `实时账单加载失败，暂显示归档快照。`
                        : `历史账单加载失败：${subscriptionsState.error}`}
                    </Notice>
                  </div>
                ) : null}
                <SubscriptionTable subscriptions={sortedSubscriptions} />
              </div>
            ) : null}

            {tab === 'assets' ? (
              <div className="ar-tab-stack">
                <ArchiveSubsection title="服务" count={review.services.length}>
                  <ServicesTable
                    services={review.services}
                    onCorrect={(s) => setStatusTarget({ kind: 'service', id: s.service_id, name: s.name, status: s.status })}
                  />
                </ArchiveSubsection>
                <ArchiveSubsection title="域名" count={review.domains.length}>
                  <DomainsTable
                    domains={review.domains}
                    onCorrect={(d) => setStatusTarget({ kind: 'domain', id: d.domain_id, name: d.domain_name, status: d.status })}
                  />
                </ArchiveSubsection>
                <div className="ar-assoc-wrap">
                  <VPSLifecycleWorkspace vpsId={vps.vps_id} archived kind="service" />
                  <VPSLifecycleWorkspace vpsId={vps.vps_id} archived kind="domain" />
                </div>
              </div>
            ) : null}

            {tab === 'monitoring' ? (
              <div className="ar-tab-stack">
                <ArchiveSubsection title="历史监控实例" count={review.monitoring_instance_links.length}>
                  <MonitoringHistoryTable vpsId={vps.vps_id} links={review.monitoring_instance_links} />
                </ArchiveSubsection>
                <ArchiveSubsection title="历史入口探测" count={review.target_links.length}>
                  <TargetHistoryTable targets={review.target_links} />
                </ArchiveSubsection>
              </div>
            ) : null}

            {tab === 'timeline' ? (
              timelineState.loading ? (
                <div className="ar-state-row" role="status">正在加载时间线…</div>
              ) : timelineState.error ? (
                <div className="ar-state-row" role="alert">
                  <span>时间线加载失败：{timelineState.error}</span>
                  <Button variant="secondary" size="sm" onClick={handleRetryTimeline}>重试</Button>
                </div>
              ) : (
                <ArchiveTimeline entries={timelineEntries} />
              )
            ) : null}
          </TabPanel>
        </Panel>

        <aside className="ar-detail-aside" aria-label="归档收尾与访问规格">
          <ArchiveCloseoutPanel
            vps={vps}
            onChanged={() => fetchReview(vps.vps_id, ++reviewGenRef.current)}
          />

          {/* Access & Specs: Facts, SSH copyable, collapsed by default */}
          <Panel flush className="ar-specs-panel">
            <button
              type="button"
              className="ar-specs-toggle"
              aria-expanded={specsOpen}
              onClick={() => setSpecsOpen((v) => !v)}
            >
              <span>访问与规格</span>
              <span className="hf-dim mono">{vps.ipv4 || vps.product_name || '展开'}</span>
              <Icon name={specsOpen ? 'up' : 'down'} size={14} />
            </button>
            {specsOpen ? (
              <div className="ar-specs-body">
                <Facts
                  columns={2}
                  items={[
                    { label: '服务商', value: formatOptional(vps.provider_name) },
                    { label: '产品', value: formatOptional(vps.product_name) },
                    { label: '位置', value: locationLabel },
                    system && { label: '系统', value: system },
                    { label: 'IPv4', value: <MonoDigits>{formatOptional(vps.ipv4)}</MonoDigits> },
                    vps.ipv6 && { label: 'IPv6', value: <MonoDigits>{vps.ipv6}</MonoDigits> },
                    {
                      label: 'SSH',
                      wide: true,
                      value: sshCommand ? (
                        <span className="ar-copy-inline mono">
                          {sshCommand}
                          <Button variant="ghost" size="sm" aria-label="复制 SSH 命令" onClick={() => void copy(sshCommand)}>
                            <Icon name={copied ? 'check' : 'copy'} size={12} />
                          </Button>
                        </span>
                      ) : '—',
                    },
                    vps.usage_tags?.length ? { label: '用途', value: vps.usage_tags.join('、') } : null,
                    {
                      label: 'VPS ID',
                      value: (
                        <span className="ar-copy-inline mono">
                          {vps.vps_id}
                          <Button variant="ghost" size="sm" aria-label="复制 VPS ID" onClick={() => void copy(vps.vps_id)}>
                            <Icon name="copy" size={12} />
                          </Button>
                        </span>
                      ),
                    },
                    vps.archived_at && { label: '归档日期', value: <span className="mono">{archiveDayLabel(vps.archived_at)}</span> },
                  ]}
                />
              </div>
            ) : null}
          </Panel>
        </aside>
      </div>

      {statusTarget ? (
        <DependencyStatusCorrection
          open
          kind={statusTarget.kind}
          objectId={statusTarget.id}
          displayName={statusTarget.name}
          currentStatus={statusTarget.status}
          parentLifecycle={vps.lifecycle_status}
          onClose={() => setStatusTarget(null)}
          onCompleted={() => {
            setStatusTarget(null)
            setArchiveNotice('依赖状态已更正。')
            fetchReview(vps.vps_id, ++reviewGenRef.current)
          }}
        />
      ) : null}

      {/* Restore Confirmation Modal */}
      <Modal
        open={restoreOpen}
        onClose={() => {
          if (restoreSubmittingRef.current) return
          setRestoreOpen(false)
          restoreTriggerRef.current?.focus()
        }}
        title="确认恢复归档 VPS"
        dialogRole="alertdialog"
        size="md"
        persistent={restoreSubmitting}
        footer={
          <>
            <Button
              variant="secondary"
              disabled={restoreSubmitting}
              onClick={() => {
                if (restoreSubmittingRef.current) return
                setRestoreOpen(false)
                restoreTriggerRef.current?.focus()
              }}
            >
              取消
            </Button>
            <Button variant="primary" disabled={restoreSubmitting} onClick={() => void handleRestore()}>
              {restoreSubmitting ? '恢复中…' : '确认恢复'}
            </Button>
          </>
        }
      >
        <div className="ar-restore-modal">
          <p className="ar-restore-lead">
            恢复后进入闲置状态，关联订阅、监控、服务、域名和历史记录保持不变。
          </p>
          <p className="hf-note">
            历史监控保持退役，不会自动重启采集；恢复后跳转到详情页整理记录。
          </p>
          <label className="input-field">
            <span className="input-field__label input-field__label--required">恢复原因</span>
            <input
              className="input"
              aria-label="恢复原因"
              placeholder="例如：重新启用为备用构建机"
              value={restoreReason}
              disabled={restoreSubmitting}
              onChange={(event) => setRestoreReason(event.target.value)}
            />
          </label>
          {restoreError ? <Notice tone="critical">{restoreError}</Notice> : null}
        </div>
      </Modal>
    </div>
  )
}
