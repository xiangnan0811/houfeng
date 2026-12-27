import { useEffect, useId, useRef, type RefObject } from 'react'
import { useLocation } from 'react-router-dom'
import { MoreLink, Notice } from '../../ui'

import { Button } from '../../components/atoms'
import { capabilityFlagsForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type { VPSOverview } from '../../lib/types'
import { overviewIPQualityActionLabel, overviewOverallPresentation } from '../../lib/vpsOverviewPresentation'
import { withReturnVPSNavigationState } from '../monitoring-detail/monitoringDetailHelpers'
import { subjectNewRecordHref } from '../records/activity/activityQueryState'
import { SubjectLocalNavigation } from '../records/activity/SubjectLocalNavigation'
import { heartbeatLostSince } from './heartbeatLossPresentation'
import { useVPSDetailResources } from './hooks/useVPSDetailResources'
import type { VPSManagementController } from './hooks/useVPSManagementController'
import { VPSDetailSectionNav } from './VPSDetailSectionNav'
import { useVPSVitals } from './useVPSVitals'
import { VPSHostPulse } from './VPSHostPulse'
import { VPSLifeline } from './VPSLifeline'
import { VPSManagementMenu } from './VPSManagementMenu'
import { VPSOverviewAnomalies } from './VPSOverviewAnomalies'
import { VPSOverviewFacts } from './VPSOverviewFacts'
import { VPSOverviewFreshness } from './VPSOverviewFreshness'
import { VPSOverviewIdentityHeader } from './VPSOverviewIdentityHeader'
import { VPSOverviewRecentActivity } from './VPSOverviewRecentActivity'
import { VPSOverviewSummaryGrid } from './VPSOverviewSummaryGrid'
import { VPSRelationMap } from './VPSRelationMap'
import { VPSRenewalPanel } from './VPSRenewalPanel'
import { isVPSOverviewWriteCommand, type VPSOverviewCommand } from './vpsOverviewDestination'
import './VPSAsset.css'

type Props = {
  overview: VPSOverview
  management: VPSManagementController
  managementTriggerRef?: RefObject<HTMLButtonElement | null> | undefined
  onRefresh: () => void
  retrying: boolean
  refreshError?: string | null
}

export function VPSOverviewPageView({ overview, management, managementTriggerRef, onRefresh, retrying, refreshError = null }: Props) {
  const { records } = capabilityFlagsForSession(useAuth())
  const location = useLocation()
  const menuId = useId()
  const resources = useVPSDetailResources(overview)
  const { identity, summary, recent_activity: recent } = overview
  const vpsId = identity.vps_id
  const editable = !READ_ONLY_PREVIEW && identity.lifecycle_status !== 'cancelled' && identity.lifecycle_status !== 'archived'
  const basePath = `/vps/${vpsId}`
  const subject = { kind: 'vps' as const, sourceId: vpsId, view: 'activity' as const, basePath }
  const monitoringCount = overview.relations.find((relation) => relation.kind === 'monitoring_instances')?.count ?? 0
  const vitals = useVPSVitals(overview)
  // 总体结论只是在重复监控时不再单列；来源不同步或结论不同才并列。
  const overall = overviewOverallPresentation(summary, identity.lifecycle_status)
  const overallRepeats = summary.overall.section.state === summary.monitoring.section.state && overall.label === summary.monitoring.status
    || summary.overall.section.state === 'ready' && heartbeatLostSince(summary.monitoring.section) !== null && overall.explanation === '监控心跳过期。'

  // 关联面板内的变更只刷新面板自身；关闭后让页面上的访问路径跟上。
  const { retry } = resources
  const previousPanel = useRef(management.panel)
  useEffect(() => {
    const closed = previousPanel.current
    previousPanel.current = management.panel
    if (management.panel || (closed !== 'services-detail' && closed !== 'domains-detail')) return
    retry('services')
    retry('domains')
  }, [management.panel, retry])

  function runCommand(command: VPSOverviewCommand) {
    if (READ_ONLY_PREVIEW && isVPSOverviewWriteCommand(command)) return
    switch (command) {
      case 'open_subscription': return management.openPanel('subscription')
      case 'open_renewal_decision': return management.openPanel('decision')
      case 'open_management': return management.openMenu()
      case 'retry_overview': return onRefresh()
      case 'open_monitoring_onboarding': return management.openPanel('monitoring-instance-create')
      case 'open_monitoring_instances': return management.openPanel('monitoring-instance-evidence')
      case 'open_services': return management.openPanel('services-detail')
      case 'open_domains': return management.openPanel('domains-detail')
    }
  }

  return (
    <div className="hf-page as-page">
      <VPSOverviewIdentityHeader
        identity={identity}
        {...(editable && records ? {
          newRecordHref: subjectNewRecordHref(subject),
          newRecordState: withReturnVPSNavigationState(location.state, vpsId),
        } : {})}
        {...(managementTriggerRef && editable ? { managementTriggerRef } : {})}
        menuOpen={management.menuOpen}
        menuId={menuId}
        {...(editable ? {
          onManage: () => (management.menuOpen ? management.closeMenu() : management.openMenu()),
          menu: <VPSManagementMenu lifecycleStatus={identity.lifecycle_status} controller={management} menuId={menuId} returnFocusRef={managementTriggerRef} />,
        } : {})}
      />

      <div className="as-nav">
        <SubjectLocalNavigation subject={subject} activeView="activity" overviewHref={basePath} overviewCurrent includeRecordViews={records} />
        <VPSDetailSectionNav />
      </div>

      {refreshError ? (
        <Notice tone="alert" action={<Button size="sm" variant="ghost" disabled={retrying} onClick={onRefresh}>重试</Button>}>
          本次刷新失败，当前仍展示上次成功数据。{refreshError}
        </Notice>
      ) : null}

      <VPSOverviewAnomalies
        vpsId={vpsId}
        anomalies={overview.anomalies}
        heartbeatLostSince={heartbeatLostSince(summary.monitoring.section)}
        onCommand={runCommand}
      />

      <VPSLifeline
        overview={overview}
        detail={vitals.detail}
        timeline={vitals.timeline}
        bills={resources.subscriptions.items}
        billsLoading={resources.subscriptions.status === 'loading'}
        domains={resources.domains.items}
        onOpen={editable ? management.openPanel : undefined}
      />

      <div className="hf-cols">
        <div className="hf-page">
          <section id="vps-section-monitoring" className="hf-panel" aria-labelledby="vps-section-monitoring-title">
            <VPSHostPulse
              vpsId={vpsId}
              vitals={vitals}
              stale={summary.monitoring.section.state === 'stale'}
              onRetry={vitals.retry}
              onConnect={editable ? () => runCommand('open_monitoring_onboarding') : undefined}
            />
            <VPSOverviewSummaryGrid
              summary={summary}
              keys={overallRepeats ? ['monitoring', 'ip_quality'] : ['overall', 'monitoring', 'ip_quality']}
              heading=""
              onRefresh={onRefresh}
              retrying={retrying}
              lifecycleStatus={identity.lifecycle_status}
              monitoringInstanceCount={monitoringCount}
              after={{
                monitoring: (
                  <button type="button" className="hf-more" onClick={() => runCommand('open_monitoring_instances')}>
                    {monitoringCount > 0 ? '查看实例' : '查看关联状态'}
                  </button>
                ),
                ip_quality: <MoreLink to={`${basePath}/ip-quality`} state={location.state}>{overviewIPQualityActionLabel(summary.ip_quality)}</MoreLink>,
              }}
            />
          </section>

          <section id="vps-section-relations" className="hf-panel" aria-labelledby="vps-section-relations-title">
            <VPSRelationMap
              services={resources.services}
              domains={resources.domains}
              onRetry={resources.retry}
              onOpen={(kind) => runCommand(kind === 'services' ? 'open_services' : 'open_domains')}
              onAdd={editable ? (kind) => management.openPanel(kind) : undefined}
            />
          </section>

          <section id="vps-section-activity" className="hf-panel" aria-labelledby="vps-overview-recent-title">
            <VPSOverviewRecentActivity
              items={recent.items}
              activityHref={`${basePath}/activity`}
              section={recent.section}
              assetName={identity.display_name}
              vpsId={vpsId}
              onRefresh={onRefresh}
              retrying={retrying}
              platformDisabled={!records || recent.section.reason_code === 'records_disabled'}
            />
          </section>
        </div>

        <aside className="hf-page" aria-label="续费与资料">
          <section id="vps-section-ops" className="hf-panel" aria-labelledby="vps-section-ops-title">
            <VPSRenewalPanel
              overview={overview}
              subscriptions={resources.subscriptions}
              subscriptionsHref={`/subscriptions?${new URLSearchParams({ vps_id: vpsId, view: 'details' })}`}
              onRetry={() => resources.retry('subscriptions')}
              onDecide={editable ? () => runCommand('open_renewal_decision') : undefined}
              onAdd={editable ? () => runCommand('open_subscription') : undefined}
              trailing={<VPSOverviewFreshness section={summary.renewal.section} sourceLabel="续费" onRetry={onRefresh} retrying={retrying} omitReadyTime />}
            />
          </section>
          <section id="vps-section-identity" className="hf-panel" aria-labelledby="vps-section-identity-title">
            <header className="hf-panel__head">
              <h2 id="vps-section-identity-title">资产信息</h2>
              {editable ? <div className="hf-panel__action"><Button size="sm" variant="secondary" aria-label="编辑资产信息" onClick={() => management.openPanel('facts')}>编辑</Button></div> : null}
            </header>
            <VPSOverviewFacts facts={overview.facts} identity={identity} />
          </section>
        </aside>
      </div>
    </div>
  )
}
