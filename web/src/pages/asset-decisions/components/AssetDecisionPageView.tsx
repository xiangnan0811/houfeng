import type { ComponentProps } from 'react'
import { useMemo } from 'react'
import { Link } from 'react-router-dom'

import { Button, Modal, SegmentedControl } from '../../../components/atoms'
import { FilterChip } from '../../../components/filters'
import type {
  AssetDecisionGroupSummary,
  VPSAssetRecord,
} from '../../../lib/types'
import { RENEWAL_WINDOWS, WORKBENCH_TABS } from '../constants'
import { compactGroupJudgement, groupPressureLabel, formatGroupMonthlyCost } from '../formatters'
import { allSourcesAvailable, sourceAvailabilityLabel } from '../utils'
import type {
  MainWorkbenchView,
  RenewalWindow,
  SecondaryWorkbench,
} from '../types'
import { GroupDetailModal } from '../modals/GroupDetailModal'
import { ManualGroupDetailModal } from '../modals/ManualGroupDetailModal'
import { RecordDetailModal } from '../modals/RecordDetailModal'
import { RenewalDecisionModal } from '../modals/RenewalDecisionModal'
import { TemplateDetailModal } from '../modals/TemplateDetailModal'
import type { PortfolioWorkbench } from './PortfolioWorkbench'
import type { SecondaryWorkbenches } from './SecondaryWorkbenches'
import { RecordsWorkbench } from './workbenches/RecordsWorkbench'
import { RenewalsWorkbench } from './workbenches/RenewalsWorkbench'
import { ScenariosWorkbench } from './workbenches/ScenariosWorkbench'
import { SingleQueueWorkbench } from './workbenches/SingleQueueWorkbench'
import { AssetDecisionScatter } from './AssetDecisionScatter'
import { cx, Facts, Icon, Menu, Notice, PageHead, Panel, State, Views } from '../../../ui'
import '../decisions.css'

type AssetDecisionPageViewProps = {
  decisionNotice: string | null
  allVPS: readonly VPSAssetRecord[]
  allVPSLoading: boolean
  allVPSError: string | null
  onRetryAllVPS: () => void
  peakLoadByVPS: ReadonlyMap<string, number | null>
  portfolio: ComponentProps<typeof PortfolioWorkbench>
  onRetryOverview: () => void
  onRetryGroups: () => void
  secondary: ComponentProps<typeof SecondaryWorkbenches>
  groupModal: ComponentProps<typeof GroupDetailModal>
  manualGroupModal: ComponentProps<typeof ManualGroupDetailModal>
  templateModal: ComponentProps<typeof TemplateDetailModal>
  renewalModal: ComponentProps<typeof RenewalDecisionModal>
  recordModal: ComponentProps<typeof RecordDetailModal>
}

const WINDOW_ITEMS = RENEWAL_WINDOWS.map((days) => ({
  value: String(days),
  label: `${days} 天`,
}))

const SECONDARY_TITLES: Partial<Record<SecondaryWorkbench, string>> = {
  records: '已保存的决定',
  scenarios: '自定义组合与场景模板',
  renewals: '续费窗口明细',
  single_queue: '逐台处理队列',
}

function memberSquareTone(vps: VPSAssetRecord | undefined): 'critical' | 'alert' | 'neutral' {
  if (!vps) return 'neutral'
  if (vps.renewal_decision === 'cancel') return 'critical'
  if (vps.current_monitoring?.current_health_status === '严重') return 'critical'
  if (vps.current_monitoring?.current_health_status === '告警') return 'alert'
  if (vps.renewal_decision === 'unreviewed') return 'alert'
  return 'neutral'
}

function memberLetter(vps: VPSAssetRecord | undefined, id: string): string {
  const name = vps?.display_name?.trim() || id
  return name.slice(0, 1).toUpperCase()
}

export function AssetDecisionPageView({
  decisionNotice,
  allVPS,
  allVPSLoading,
  allVPSError,
  onRetryAllVPS,
  peakLoadByVPS,
  portfolio,
  onRetryOverview,
  onRetryGroups,
  secondary,
  groupModal,
  manualGroupModal,
  templateModal,
  renewalModal,
  recordModal,
}: AssetDecisionPageViewProps) {
  const overview = portfolio.portfolioState.overview
  const recordsCount = secondary.recordsState.records.length
  const vpsLookup = useMemo(() => {
    const map = new Map<string, VPSAssetRecord>(secondary.vpsByID)
    for (const v of allVPS) map.set(v.vps_id, v)
    return map
  }, [allVPS, secondary.vpsByID])

  const scatterQueue = useMemo(() => {
    if (portfolio.contextFilterChips.length === 0) return secondary.visibleDecisionQueue
    const allowed = new Set(allVPS.map((v) => v.vps_id))
    return secondary.visibleDecisionQueue.filter((item) => allowed.has(item.vps.vps_id))
  }, [portfolio.contextFilterChips.length, allVPS, secondary.visibleDecisionQueue])

  const groupViewItems = useMemo(
    () =>
      WORKBENCH_TABS.map((item) => {
        const count =
          item.value === 'needs_decision' ? overview?.needs_decision_count
            : item.value === 'renewal' ? overview?.renewal_group_count
              : item.value === 'region' ? overview?.region_group_count
                : item.value === 'provider' ? overview?.provider_group_count
                  : item.value === 'cost' ? overview?.cost_group_count
                    : item.value === 'evidence' ? overview?.evidence_group_count
                      : undefined
        return {
          value: item.value as MainWorkbenchView,
          label: item.label,
          count,
          tone: item.value === 'needs_decision' && (count ?? 0) > 0 ? ('alert' as const) : undefined,
        }
      }),
    [overview],
  )

  const secondaryDrawerOpen = secondary.secondaryWorkbench !== null

  return (
    <div className="hf-page ad-page">
      <PageHead
        title="资产决策"
        meta={
          <SegmentedControl
            label="续费窗口"
            items={WINDOW_ITEMS}
            value={String(portfolio.renewalWindow)}
            onChange={(val) => portfolio.onChangeRenewalWindow(val)}
          />
        }
        actions={
          <>
            <Button
              variant="secondary"
              size="md"
              onClick={() => secondary.onSetSelectedSecondaryWorkbench('records')}
            >
              保存的决定
              {!secondary.recordsState.loading && !secondary.recordsState.error ? (
                <span className="hf-count">{recordsCount}</span>
              ) : null}
            </Button>
            <Menu
              icon="more"
              ariaLabel="更多资产决策工具"
              variant="secondary"
              groups={[
                {
                  label: '工作台',
                  items: [
                    {
                      label: '自定义组合',
                      icon: 'stack',
                      hint: secondary.manualGroupsState.loading ? undefined : `${secondary.manualGroupsState.groups.length} 组`,
                      onSelect: () => secondary.onSetSelectedSecondaryWorkbench('scenarios'),
                    },
                    {
                      label: '场景模板',
                      icon: 'grid',
                      hint: secondary.templatesState.loading ? undefined : `${secondary.templatesState.templates.length} 个`,
                      onSelect: () => secondary.onSetSelectedSecondaryWorkbench('scenarios'),
                    },
                    {
                      label: '续费窗口明细',
                      icon: 'calendar',
                      hint: secondary.queueState.renewalsLoading ? undefined : `${secondary.queueState.renewals.length} 条`,
                      onSelect: () => secondary.onSetSelectedSecondaryWorkbench('renewals'),
                    },
                    {
                      label: '逐台处理队列',
                      icon: 'list',
                      hint: `${secondary.totalDecisionQueue} 台`,
                      onSelect: () => secondary.onSetSelectedSecondaryWorkbench('single_queue'),
                    },
                  ],
                },
                {
                  label: '资产页面',
                  items: [
                    { label: 'VPS 库存', icon: 'cpu', to: '/vps' },
                    { label: '订阅列表', icon: 'card', to: '/subscriptions' },
                  ],
                },
              ]}
            />
          </>
        }
      />

      {decisionNotice && !recordModal.open ? (
        <Notice tone="ok">{decisionNotice}</Notice>
      ) : null}

      {/* Main Instrument: Quadrant Scatter (1fr) + Priority Queue (340px) */}
      <AssetDecisionScatter
        allVPS={allVPS}
        subscriptions={secondary.queueState.subscriptions}
        decisionQueue={scatterQueue}
        peakLoadByVPS={peakLoadByVPS}
        renewalWindow={portfolio.renewalWindow as RenewalWindow}
        loading={allVPSLoading || secondary.queueState.queueLoading}
        error={allVPSError || secondary.queueState.queueError}
        onRetry={onRetryAllVPS}
        onSelectVPS={secondary.onSelectVPS}
      />

      <section className="ad-lead" aria-label="资产组合决策当前判断">
        <Notice tone={portfolio.portfolioLead.tone === 'critical' ? 'critical' : portfolio.portfolioLead.tone === 'alert' ? 'alert' : 'idle'} action={
          portfolio.portfolioLead.kind === 'work' && portfolio.portfolioLead.actionLabel
            ? <Button variant="secondary" size="sm" onClick={portfolio.onOpenPortfolioLead}>{portfolio.portfolioLead.actionLabel}</Button>
            : undefined
        }>
          <strong>{portfolio.portfolioLead.title}</strong>：{portfolio.portfolioLead.summary}
          {portfolio.portfolioLead.kind === 'scoped-empty' ? ` ${portfolio.portfolioLead.contextLabel}` : null}
        </Notice>
        {portfolio.portfolioLead.kind === 'work' ? (
          <details className="ad-facts">
            <summary>查看组合事实与证据</summary>
            <div className="ad-facts__body" aria-label="资产组合决策当前事实">
              <Facts columns={4} items={[
                { label: '组合组数', value: portfolio.portfolioState.overviewLoading ? '读取中' : portfolio.portfolioState.overviewError ? '不可用' : overview?.group_count ?? (portfolio.portfolioState.groupsError ? '不可用' : portfolio.portfolioState.groups.length) },
                { label: '续费组', value: <State tone={(overview?.renewal_group_count ?? 0) > 0 ? 'notice' : 'idle'}>{portfolio.portfolioState.overviewLoading ? '读取中' : portfolio.portfolioState.overviewError ? '不可用' : overview?.renewal_group_count ?? 0}</State> },
                { label: '执行偏差', value: <State tone={portfolio.closedLoopAnomalies > 0 ? 'critical' : portfolio.partialErrorCount > 0 ? 'alert' : 'idle'}>{portfolio.closedLoopAnomalies} · {portfolio.portfolioLead.riskLabel}</State> },
                { label: '数据来源', value: <State tone={overview && allSourcesAvailable(overview.source_availability) ? 'ok' : 'idle'}>{portfolio.portfolioState.overviewLoading ? '读取中' : portfolio.portfolioState.overviewError ? '不可用' : overview ? allSourcesAvailable(overview.source_availability) ? '已全部读取' : sourceAvailabilityLabel(overview.source_availability) : '读取中'}</State> },
              ]} />
              <p className="hf-note">{portfolio.portfolioLead.contextLabel} · {portfolio.portfolioLead.renewalLabel} · {portfolio.portfolioLead.evidenceLabel}</p>
              <Link className="text-link" to={`/asset-decisions?view=evidence&renew_within_days=${portfolio.renewalWindow}&scenario=evidence_cleanup`}>资料缺口</Link>
            </div>
          </details>
        ) : null}
      </section>
      {portfolio.portfolioState.overviewError ? (
        <Notice tone="alert" action={<Button variant="secondary" size="sm" onClick={onRetryOverview}>重试组合概览</Button>}>
          组合概览不可用：{portfolio.portfolioState.overviewError}
        </Notice>
      ) : null}
      {portfolio.closedLoopPartialErrors.length > 0 ? (
        <Notice tone="alert">{portfolio.closedLoopPartialErrors.join('、')}暂不可用，当前仅展示已加载数据。</Notice>
      ) : null}

      {/* Groups Section (single flush panel) */}
      <Panel flush className="ad-groups-panel" aria-label="资产决策分组">
        <div className="hf-toolbar">
          <Views<MainWorkbenchView>
            label="资产决策分组视图"
            value={portfolio.portfolioView}
            items={groupViewItems}
            onChange={portfolio.onSetWorkbenchView}
          />
          <div className="hf-spring" />
          <span className="ad-groups-count hf-dim">
            {portfolio.portfolioState.groupsLoading
              ? '读取中…'
              : portfolio.portfolioState.groupsError
                ? '不可用'
                : `${portfolio.portfolioState.groups.length} 组`}
          </span>
        </div>

        {portfolio.contextFilterChips.length > 0 ? (
          <div className="ad-context-chips" aria-label="资产决策上下文筛选">
            {portfolio.contextFilterChips.map((chip) => (
              <FilterChip
                key={chip.key}
                label={`${chip.label}: ${chip.value}`}
                onRemove={() => portfolio.onClearContextFilter(chip.key)}
              />
            ))}
            <button type="button" className="filter-bar__clear" onClick={portfolio.onClearAllContextFilters}>
              清除上下文
            </button>
          </div>
        ) : null}

        {portfolio.portfolioState.groupsLoading ? (
          <div className="ad-groups-state" role="status">正在加载决策组…</div>
        ) : portfolio.portfolioState.groupsError ? (
          <div className="ad-groups-state" role="alert">
            <span>决策组不可用：{portfolio.portfolioState.groupsError}</span>
            <Button variant="secondary" size="sm" onClick={onRetryGroups}>重试决策组</Button>
          </div>
        ) : portfolio.portfolioState.groups.length === 0 ? (
          <div className="ad-groups-state" role="status">
            <span>当前视图暂无需要处理的分组。</span>
            {portfolio.portfolioView !== 'needs_decision' || portfolio.closedLoopPartialErrors.length > 0 || portfolio.portfolioState.overviewError ? (
              <Button variant="secondary" size="sm" onClick={() => portfolio.portfolioView === 'needs_decision' ? onRetryGroups() : portfolio.onSetWorkbenchView('needs_decision')}>
                查看需要决策
              </Button>
            ) : null}
          </div>
        ) : (
          <ul className="ad-group-list" aria-label="待决定的分组列表">
            {portfolio.portfolioState.groups.map((group) => (
              <GroupListRow
                key={group.group_id}
                group={group}
                vpsLookup={vpsLookup}
                onOpen={() => portfolio.onOpenGroup(group.group_id)}
              />
            ))}
          </ul>
        )}
      </Panel>

      {/* Secondary Workbenches Sheet (saved records / custom groups & templates / renewals / queue) */}
      <Modal
        open={secondaryDrawerOpen}
        onClose={() => secondary.onSetSelectedSecondaryWorkbench(null)}
        title={secondary.secondaryWorkbench ? SECONDARY_TITLES[secondary.secondaryWorkbench] ?? '' : ''}
        contentClassName="hf-sheet"
        size="lg"
      >
        {secondary.secondaryWorkbench === 'records' ? (
          <RecordsWorkbench
            recordsState={secondary.recordsState}
            onOpenRecord={secondary.onOpenRecord}
          />
        ) : secondary.secondaryWorkbench === 'scenarios' ? (
          <ScenariosWorkbench
            templatesState={secondary.templatesState}
            manualGroupsState={secondary.manualGroupsState}
            onOpenTemplate={secondary.onOpenTemplate}
            onOpenManualGroup={secondary.onOpenManualGroup}
          />
        ) : secondary.secondaryWorkbench === 'renewals' ? (
          <RenewalsWorkbench
            queueState={secondary.queueState}
            vpsByID={vpsLookup}
            renewalWindow={secondary.renewalWindow}
          />
        ) : secondary.secondaryWorkbench === 'single_queue' ? (
          <SingleQueueWorkbench {...secondary} />
        ) : null}
      </Modal>

      {/* Detail sheets (all hf-sheet xl / md) */}
      <GroupDetailModal {...groupModal} peakLoadByVPS={peakLoadByVPS} />
      <ManualGroupDetailModal {...manualGroupModal} peakLoadByVPS={peakLoadByVPS} />
      <TemplateDetailModal {...templateModal} />
      <RenewalDecisionModal {...renewalModal} />
      <RecordDetailModal {...recordModal} />
    </div>
  )
}

function GroupListRow({
  group,
  vpsLookup,
  onOpen,
}: {
  group: AssetDecisionGroupSummary
  vpsLookup: ReadonlyMap<string, VPSAssetRecord>
  onOpen: () => void
}) {
  const priorityIds = group.comparison_insight?.priority_vps_ids
    ?? group.decision_recommendation?.priority_vps_ids
    ?? []
  const shownIds = priorityIds.slice(0, 4)
  const overflow = Math.max(0, group.member_count - shownIds.length)
  // “需要决策” is already the name of the view; say what presses instead.
  const judgement = compactGroupJudgement(group)
  const conclusion = judgement === '需要决策' ? groupPressureLabel(group) : judgement
  const cost = formatGroupMonthlyCost(group)

  return (
    <li className="ad-grow">
      <button type="button" className="ad-grow__btn" onClick={onOpen}>
        <div className="ad-grow__main">
          <strong className="ad-grow__title hf-clip">{group.title}</strong>
          <span className="ad-grow__sub hf-clip" title={conclusion}>{conclusion}</span>
        </div>

        <div className="ad-grow__members" aria-label={`共 ${group.member_count} 台成员`}>
          {shownIds.map((id) => {
            const vps = vpsLookup.get(id)
            const tone = memberSquareTone(vps)
            return (
              <span
                key={id}
                className={cx('ad-msq', `is-${tone}`)}
                title={vps?.display_name || id}
              >
                {memberLetter(vps, id)}
              </span>
            )
          })}
          {overflow > 0 ? (
            <span className="ad-msq is-more mono" title={`共 ${group.member_count} 台`}>
              +{overflow}
            </span>
          ) : null}
        </div>

        <span className="ad-grow__cost mono">{cost}</span>
        <Icon name="right" size={14} className="ad-grow__chev" />
      </button>
    </li>
  )
}
