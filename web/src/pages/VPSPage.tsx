import { Fragment, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import {
  Button,
  Modal,
  SegmentedControl,
  StatusGlyph,
  isInteractiveRowTarget,
  type HealthState,
} from '../components/atoms'
import { FilterChip, FilterSelect, type FilterSelectOption } from '../components/filters'
import { PageState as PageStateView } from '../components/PageState'
import { VPSCreateModal } from '../components/VPSCreateModal'
import { ApiError, listProviders, listSubscriptions, listVPSAssets } from '../lib/api'
import { formatDate, formatMoney, formatOptional } from '../lib/format'
import { periodLabel, renewalModeFromLegacy, renewalModeLabel } from '../lib/assetOptions'
import { overviewImportanceLabel } from '../lib/vpsOverviewPresentation'
import {
  isKnownHealthStatus,
  monitoringInstanceEffectiveHealth,
  monitoringInstanceGlyphState,
  monitoringInstanceHasHeartbeatEvidence,
} from './monitoring/monitoringHelpers'
import {
  VPS_LIFECYCLE_STATUS_LABELS,
  VPS_RENEWAL_DECISION_LABELS,
  type ProviderRecord,
  type SubscriptionRecord,
  type VPSAssetRecord,
  type VPSCurrentMonitoringSummary,
  type VPSLifecycleStatus,
  type VPSRenewalDecision,
} from '../lib/types'
import {
  IPQualityBadge,
  LifecycleBadge,
  RenewalBadge,
  UsageBadge,
} from './assetPageBadges'
import {
  buildVPSQualityIssues,
  daysUntilDate,
  groupSubscriptionsByVPS,
  hasMissingVPSFacts,
  isSubscriptionInRenewalWindow,
  lifecycleLabel,
  renewalLabel,
  renewalTimingLabel,
  selectPrimarySubscription,
  subscriptionStatusLabel,
  usageLabel,
  vpsLocationLabel,
  type AssetQualityIssue,
} from './assetPageUtils'
import { buildInventoryOverview } from './vps-inventory/inventoryOverview'
import { VPSInventoryOverview } from './vps-inventory/VPSInventoryOverview'
import './vps-detail/VPSDetailWorkspace.css'

const WORKSPACE_STORAGE_KEY = 'houfeng.vps.workspace'

type VPSWorkspace = 'workbench' | 'ledger'
type VPSGroupBy = 'flat' | 'provider' | 'region'

type VPSQuickView =
  | 'all'
  | 'renewal'
  | 'unreviewed'
  | 'unlinked'
  | 'cancellation_attention'
  | 'missing_subscription'
  | 'missing_facts'

type SubscriptionEvidenceStatus = 'loading' | 'ready' | 'error'

type InventoryRow = {
  vps: VPSAssetRecord
  subscription: SubscriptionRecord | null
  subscriptionEvidence: SubscriptionEvidenceStatus
  qualityIssues: AssetQualityIssue[]
  renewalDue: boolean
}

type PageState = {
  inventoryLoading: boolean
  inventoryError: string | null
  providersLoading: boolean
  providersError: string | null
  subscriptionsLoading: boolean
  subscriptionsError: string | null
  vps: VPSAssetRecord[]
  providers: ProviderRecord[]
  subscriptions: SubscriptionRecord[]
}

type FilterState = {
  view: VPSQuickView
  provider_id: string | null
  lifecycle_status: VPSLifecycleStatus | null
  usage_tag: string | null
  renewal_decision: VPSRenewalDecision | null
}

const INITIAL_PAGE_STATE: PageState = {
  inventoryLoading: true,
  inventoryError: null,
  providersLoading: true,
  providersError: null,
  subscriptionsLoading: true,
  subscriptionsError: null,
  vps: [],
  providers: [],
  subscriptions: [],
}

const INITIAL_FILTER_STATE: FilterState = {
  view: 'all',
  provider_id: null,
  lifecycle_status: null,
  usage_tag: null,
  renewal_decision: null,
}

function vpsDetailHref(vpsID: string, view: VPSQuickView): string {
  const pathname = `/vps/${encodeURIComponent(vpsID)}`
  return view === 'unlinked' ? `${pathname}?workbench=monitoring` : pathname
}

const LIFECYCLE_OPTIONS = Object.entries(VPS_LIFECYCLE_STATUS_LABELS)
  .filter(([value]) => value !== 'archived')
  .map(([value, label]) => ({
    value,
    label,
  }))
const RENEWAL_OPTIONS = Object.entries(VPS_RENEWAL_DECISION_LABELS).map(([value, label]) => ({
  value,
  label,
}))
const QUICK_VIEW_VALUES: VPSQuickView[] = [
  'all',
  'renewal',
  'unreviewed',
  'unlinked',
  'cancellation_attention',
  'missing_subscription',
  'missing_facts',
]
const WORKSPACE_ITEMS = [
  { value: 'workbench' as const, label: '表格视图' },
  { value: 'ledger' as const, label: '目录视图' },
]
const GROUP_BY_ITEMS = [
  { value: 'flat' as const, label: '平铺' },
  { value: 'provider' as const, label: '按厂商' },
  { value: 'region' as const, label: '按地区' },
]

function describeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

function parseFilters(searchParams: URLSearchParams): FilterState {
  const lifecycle = searchParams.get('lifecycle_status') as VPSLifecycleStatus | null
  const usage = searchParams.get('usage_tag')
  const renewal = searchParams.get('renewal_decision') as VPSRenewalDecision | null
  const view = searchParams.get('view') as VPSQuickView | null
  return {
    view: view && QUICK_VIEW_VALUES.includes(view) ? view : 'all',
    provider_id: searchParams.get('provider_id') || null,
    lifecycle_status: lifecycle && lifecycle in VPS_LIFECYCLE_STATUS_LABELS ? lifecycle : null,
    usage_tag: usage || null,
    renewal_decision: renewal && renewal in VPS_RENEWAL_DECISION_LABELS ? renewal : null,
  }
}

function writeFilters(params: URLSearchParams, filters: FilterState) {
  if (filters.view !== 'all') params.set('view', filters.view)
  else params.delete('view')
  if (filters.provider_id) params.set('provider_id', filters.provider_id)
  else params.delete('provider_id')
  if (filters.lifecycle_status) params.set('lifecycle_status', filters.lifecycle_status)
  else params.delete('lifecycle_status')
  if (filters.usage_tag) params.set('usage_tag', filters.usage_tag)
  else params.delete('usage_tag')
  if (filters.renewal_decision) params.set('renewal_decision', filters.renewal_decision)
  else params.delete('renewal_decision')
}

function parseWorkspace(value: string | null): VPSWorkspace | null {
  return value === 'workbench' || value === 'ledger' ? value : null
}

function parseGroupBy(value: string | null): VPSGroupBy {
  return value === 'provider' || value === 'region' ? value : 'flat'
}

function readStoredWorkspace(): VPSWorkspace {
  try {
    return parseWorkspace(window.localStorage.getItem(WORKSPACE_STORAGE_KEY)) ?? 'ledger'
  } catch {
    return 'ledger'
  }
}

function writeStoredWorkspace(value: VPSWorkspace) {
  try {
    window.localStorage.setItem(WORKSPACE_STORAGE_KEY, value)
  } catch {
    // Preference is optional; switching still works from URL/state.
  }
}

function assetDecisionHrefForFilters(filters: FilterState): string {
  const params = new URLSearchParams()
  params.set('view', filters.provider_id ? 'provider' : 'needs_decision')
  params.set('renew_within_days', '30')
  if (filters.provider_id) params.set('provider_id', filters.provider_id)
  if (filters.view === 'renewal') {
    params.set('view', 'renewal')
  }
  if (filters.renewal_decision === 'cancel' || filters.view === 'cancellation_attention') {
    params.set('scenario', 'migration_retirement')
  } else if (filters.view === 'missing_subscription' || filters.view === 'unlinked' || filters.view === 'missing_facts') {
    params.set('view', 'evidence')
    params.set('scenario', 'evidence_cleanup')
  }
  return `/asset-decisions?${params.toString()}`
}

function hasActiveFilters(filters: FilterState): boolean {
  return Boolean(
    filters.view !== 'all' ||
      filters.provider_id ||
      filters.lifecycle_status ||
      filters.usage_tag ||
      filters.renewal_decision,
  )
}

function providerFilterOptions(providers: ProviderRecord[]): FilterSelectOption[] {
  return providers.map((provider) => ({
    value: provider.provider_id,
    label: provider.name,
  }))
}

/** 与订阅总览的缺订阅口径一致：没有任何 active 订阅即缺订阅；历史主订阅仍保留用于展示。 */
function lacksActiveSubscription(row: InventoryRow): boolean {
  return row.subscriptionEvidence === 'ready' && row.subscription?.status !== 'active'
}

function buildInventoryRows(
  vpsRows: VPSAssetRecord[],
  subscriptionsByVPS: Map<string, SubscriptionRecord[]>,
  subscriptionEvidence: SubscriptionEvidenceStatus,
): InventoryRow[] {
  return vpsRows
    .filter((vps) => vps.lifecycle_status !== 'archived')
    .map((vps) => {
    const subscription =
      subscriptionEvidence === 'ready'
        ? selectPrimarySubscription(subscriptionsByVPS, vps.vps_id)
        : null
    return {
      vps,
      subscription,
      subscriptionEvidence,
      qualityIssues: buildVPSQualityIssues(vps, subscription, {
        includeMissingSubscription: subscriptionEvidence === 'ready',
      }),
      renewalDue:
        subscriptionEvidence === 'ready' &&
        isSubscriptionInRenewalWindow(subscription, 30),
    }
  })
}

function applyInventoryFilters(rows: InventoryRow[], filters: FilterState): InventoryRow[] {
  return rows
    .filter((row) => {
      if (filters.provider_id && row.vps.provider_id !== filters.provider_id) return false
      if (filters.lifecycle_status && row.vps.lifecycle_status !== filters.lifecycle_status) return false
      if (filters.usage_tag && !(row.vps.usage_tags ?? []).includes(filters.usage_tag)) return false
      if (filters.renewal_decision && row.vps.renewal_decision !== filters.renewal_decision) return false
      return matchesQuickView(row, filters.view)
    })
    .sort((left, right) => {
      const leftRank = inventoryRank(left)
      const rightRank = inventoryRank(right)
      if (leftRank !== rightRank) return rightRank - leftRank
      const leftDays = daysUntilDate(left.subscription?.renew_at) ?? Number.POSITIVE_INFINITY
      const rightDays = daysUntilDate(right.subscription?.renew_at) ?? Number.POSITIVE_INFINITY
      if (leftDays !== rightDays) return leftDays - rightDays
      return left.vps.display_name.localeCompare(right.vps.display_name)
    })
}

function matchesQuickView(row: InventoryRow, view: VPSQuickView): boolean {
  if (view === 'all') return true
  if (view === 'renewal') return row.renewalDue
  if (view === 'unreviewed') return row.vps.renewal_decision === 'unreviewed'
  if (view === 'unlinked') return row.vps.active_monitoring_instance_link_count <= 0
  if (view === 'cancellation_attention') return hasCancellationAttention(row)
  if (view === 'missing_subscription') return lacksActiveSubscription(row)
  if (view === 'missing_facts') return hasMissingVPSFacts(row.vps)
  return true
}

function cancellationAttentionReason(row: InventoryRow): string | null {
  if (row.vps.renewal_decision !== 'cancel') return null
  const check = row.vps.auto_renew_check ?? 'unchecked'
  if (check === 'unchecked') return '已决定不续费，请核对服务商自动续费'
  if (check === 'enabled') return '服务商自动续费仍开启，可能继续扣费'
  return null
}

function hasCancellationAttention(row: InventoryRow): boolean {
  return cancellationAttentionReason(row) !== null
}

function inventoryRank(row: InventoryRow): number {
  let rank = 0
  if (hasCancellationAttention(row)) rank += 160
  if (row.vps.renewal_decision === 'unreviewed') rank += 120
  if (row.renewalDue) rank += 100
  if (lacksActiveSubscription(row)) rank += 80
  if (row.vps.active_monitoring_instance_link_count <= 0) rank += 60
  if (hasMissingVPSFacts(row.vps)) rank += 30
  return rank
}

function quickViewLabel(value: VPSQuickView): string {
  if (value === 'all') return '全部'
  if (value === 'renewal') return '30天续费'
  if (value === 'unreviewed') return '未评估'
  if (value === 'unlinked') return '未关联'
  if (value === 'cancellation_attention') return '自动续费待核对'
  if (value === 'missing_subscription') return '缺订阅'
  if (value === 'missing_facts') return '缺信息'
  return '全部'
}

function renewalGlyphState(value: string): HealthState {
  if (value === 'keep') return 'normal'
  if (value === 'unreviewed') return 'notice'
  if (value === 'cancel') return 'offline'
  return 'offline'
}

function RenewalMark({ value }: { value: string }) {
  return (
    <span className="vps-lifecycle">
      <span aria-hidden="true"><StatusGlyph state={renewalGlyphState(value)} size="sm" /></span>
      {renewalLabel(value)}
    </span>
  )
}

function quietText(value: string, quiet: boolean) {
  return quiet ? <span className="vps-quiet-fact">{value}</span> : value
}

function renderRenewalDate(row: InventoryRow) {
  if (row.subscriptionEvidence === 'loading') return <span className="vps-workbench__pending">订阅加载中</span>
  if (row.subscriptionEvidence === 'error') return <span className="vps-workbench__pending">订阅加载失败</span>
  if (!row.subscription) return <span className="vps-quiet-fact">无订阅</span>
  if (!row.subscription.renew_at) return <span className="vps-quiet-fact">无续费日</span>
  const days = daysUntilDate(row.subscription.renew_at)
  const date = formatDate(row.subscription.renew_at)
  // 逾期直接写在屏幕上，不只放在悬停提示里；天数与后端同按 UTC 日历日。
  if (days != null && days < 0) {
    return (
      <span className="vps-workbench__due vps-workbench__due--overdue">
        <span className="vps-mono">{date}</span>
        <span aria-hidden="true"><StatusGlyph state="alert" size="sm" /></span>
        <span>{renewalTimingLabel(days)}</span>
      </span>
    )
  }
  if (days != null && days <= 30) {
    const dueLabel = '30天内续费'
    return (
      <span className="vps-workbench__due" title={dueLabel}>
        <StatusGlyph state="notice" size="sm" ariaLabel={dueLabel} />
        <span className="vps-mono">{date}</span>
      </span>
    )
  }
  return <span className="vps-mono">{date}</span>
}

function providerName(providerID: string | null, providers: ProviderRecord[]): string {
  if (!providerID) return ''
  return providers.find((provider) => provider.provider_id === providerID)?.name ?? providerID
}

type InventoryGroup = {
  key: string
  label: string
  rows: InventoryRow[]
}

const UNSPECIFIED_GROUP_LABELS = new Set(['未指定服务商', '位置缺失'])

function groupInventoryRows(
  rows: InventoryRow[],
  groupBy: VPSGroupBy,
  providers: ProviderRecord[],
): InventoryGroup[] {
  if (groupBy === 'flat') return [{ key: 'flat', label: '', rows }]
  const groups = new Map<string, InventoryGroup>()
  for (const row of rows) {
    let key: string
    let label: string
    if (groupBy === 'provider') {
      const providerID = row.vps.provider_id ?? null
      // 已知 provider_id 以服务商目录为准；未解析的资产才回退到 VPS 兼容名称。
      const catalogName = providerID
        ? providers.find((provider) => provider.provider_id === providerID)?.name.trim() ?? ''
        : ''
      label = catalogName || row.vps.provider_name.trim() || providerID || '未指定服务商'
      key = providerID ? `provider:${providerID}` : `provider-name:${label}`
    } else {
      label = vpsLocationLabel(row.vps)
      key = `region:${label}`
    }
    const existing = groups.get(key)
    if (existing) existing.rows.push(row)
    else groups.set(key, { key, label, rows: [row] })
  }
  return Array.from(groups.values()).sort((a, b) => {
    const aMissing = UNSPECIFIED_GROUP_LABELS.has(a.label)
    const bMissing = UNSPECIFIED_GROUP_LABELS.has(b.label)
    if (aMissing !== bMissing) return aMissing ? 1 : -1
    return a.label.localeCompare(b.label, 'zh-CN')
  })
}

function matchesSearch(row: InventoryRow, query: string, providers: ProviderRecord[]): boolean {
  const needle = query.trim().toLowerCase()
  if (!needle) return true
  const vps = row.vps
  return [
    vps.display_name,
    vps.ipv4,
    vps.ipv6,
    vps.ssh_host,
    providers.find((provider) => provider.provider_id === vps.provider_id)?.name ?? '',
    vps.provider_name,
    vps.country,
    vps.region,
    vps.city,
    vps.datacenter,
    ...(vps.usage_tags ?? []),
    ...vps.labels,
  ].some((part) => part.toLowerCase().includes(needle))
}

function validityLabel(vps: VPSAssetRecord): string {
  if (vps.validity_mode === 'unlimited') return '无固定期限'
  if (vps.validity_mode === 'fixed' && vps.expires_at) return formatDate(vps.expires_at)
  return '未知'
}

function compactParts(parts: Array<string | null | undefined>): string[] {
  return parts.map((part) => (part ?? '').trim()).filter(Boolean)
}

function compactLine(parts: Array<string | null | undefined>): string {
  return compactParts(parts).join(' · ')
}

function DottedLine({ parts }: { parts: Array<string | null | undefined> }) {
  const items = compactParts(parts)
  return (
    <span className="vps-dotted">
      {items.map((item, index) => (
        <span key={index} className="vps-dotted__item">
          {item}
          {index < items.length - 1 ? <span className="vps-dotted__sep" aria-hidden="true">·</span> : null}
        </span>
      ))}
    </span>
  )
}

function vpsPlaceParts(vps: VPSAssetRecord): string[] {
  const location = [vps.country, vps.region, vps.city].map((part) => part.trim()).filter(Boolean)
  const datacenter = vps.datacenter.trim()
  if (location.length === 0 && !datacenter) return ['位置缺失']
  if (location.length === 0) return [datacenter]
  if (!datacenter) return location
  return [...location, datacenter]
}

function vpsSpecParts(vps: VPSAssetRecord): string[] {
  const parts = [vps.product_name, vps.os_name, vps.virtualization].map((part) => part.trim()).filter(Boolean)
  return parts.length > 0 ? parts : ['规格未填写']
}

function vpsSpecLabel(vps: VPSAssetRecord): string {
  const parts = [vps.product_name, vps.os_name, vps.virtualization]
    .map((part) => part.trim())
    .filter(Boolean)
  return parts.length > 0 ? parts.join(' · ') : '规格未填写'
}

function vpsPlaceLabel(vps: VPSAssetRecord): string {
  const location = vpsLocationLabel(vps)
  const datacenter = vps.datacenter.trim()
  if (!datacenter) return location
  if (location === '位置缺失') return datacenter
  return `${location} · ${datacenter}`
}

function vpsPrimaryAddress(vps: VPSAssetRecord): string {
  return vps.ipv4.trim() || vps.ssh_host.trim() || vps.ipv6.trim() || '—'
}


function subscriptionParts(row: InventoryRow, subscriptionsError: string | null): string[] {
  if (row.subscriptionEvidence === 'loading') return ['加载中…']
  if (row.subscriptionEvidence === 'error') {
    return [subscriptionsError ? '加载失败：' + subscriptionsError : '加载失败']
  }
  if (!row.subscription) return ['无订阅']
  const subscription = row.subscription
  return compactParts([
    formatMoney(subscription.price, subscription.currency),
    periodLabel(subscription.billing_period_unit, subscription.billing_period_length, subscription.billing_months),
    subscription.renew_at ? '续费日 ' + formatDate(subscription.renew_at) : '无续费日',
    subscriptionStatusLabel(subscription.status),
    renewalModeLabel(renewalModeFromLegacy(subscription)),
  ])
}

function subscriptionFact(row: InventoryRow, subscriptionsError: string | null): string {
  return subscriptionParts(row, subscriptionsError).join(' · ')
}

function inspectorNotice(selectedID: string | null): string | null {
  return selectedID ? '选中项不在当前筛选结果中' : null
}

function VPSInspectorFacts({ row, subscriptionsError }: { row: InventoryRow; subscriptionsError: string | null }) {
  const vps = row.vps
  return (
    <div className="vps-inspector__groups">
      <section className="vps-inspector__group" aria-labelledby="vps-inspector-identity">
        <h3 id="vps-inspector-identity" className="vps-inspector__group-title">资产身份</h3>
        <dl className="vps-inspector__dl">
          <dt>IPv4</dt>
          <dd className="vps-mono">{vps.ipv4.trim() || '—'}</dd>
          {vps.ipv6.trim() ? (
            <>
              <dt>IPv6</dt>
              <dd className="vps-mono">{vps.ipv6.trim()}</dd>
            </>
          ) : null}
          {vps.ssh_host.trim() ? (
            <>
              <dt>SSH</dt>
              <dd className="vps-mono">
                {compactLine([
                  vps.ssh_user.trim() ? `${vps.ssh_user.trim()}@${vps.ssh_host.trim()}` : vps.ssh_host.trim(),
                  String(vps.ssh_port || ''),
                ])}
              </dd>
            </>
          ) : null}
          <dt>服务商</dt>
          <dd>{formatOptional(vps.provider_name)}</dd>
          <dt>位置</dt>
          <dd>{vpsPlaceLabel(vps)}</dd>
          <dt>规格</dt>
          <dd>{vpsSpecLabel(vps)}</dd>
        </dl>
      </section>
      <section className="vps-inspector__group vps-inspector__group--tall" aria-labelledby="vps-inspector-business">
        <h3 id="vps-inspector-business" className="vps-inspector__group-title">经营与续费</h3>
        <dl className="vps-inspector__dl">
          <dt>用途</dt>
          <dd><UsageBadge value={(vps.usage_tags ?? []).join('、')} /></dd>
          <dt>VPS 有效期</dt>
          <dd>{validityLabel(vps)}</dd>
          <dt>订阅</dt>
          <dd>{subscriptionFact(row, subscriptionsError)}</dd>
          {vps.importance.trim() ? (
            <>
              <dt>重要性</dt>
              <dd>{overviewImportanceLabel(vps.importance)}</dd>
            </>
          ) : null}
          {vps.labels.length > 0 ? (
            <>
              <dt>标签</dt>
              <dd>{vps.labels.join('、')}</dd>
            </>
          ) : null}
        </dl>
      </section>
      <section className="vps-inspector__group" aria-labelledby="vps-inspector-evidence">
        <h3 id="vps-inspector-evidence" className="vps-inspector__group-title">监控与证据</h3>
        <dl className="vps-inspector__dl">
          <dt>关联</dt>
          <dd>
            {`监控实例 ${vps.active_monitoring_instance_link_count}`}
            {typeof vps.running_monitoring_instance_count === 'number' ? ` · 运行中监控 ${vps.running_monitoring_instance_count}` : ''}
            {typeof vps.running_target_count === 'number' ? ` · 运行中探测 ${vps.running_target_count}` : ''}
          </dd>
          <dt>IP 质量</dt>
          <dd><IPQualityBadge {...(vps.ip_quality_summary === undefined ? {} : { summary: vps.ip_quality_summary })} /></dd>
        </dl>
      </section>
      {vps.note.trim() ? (
        <section className="vps-inspector__group vps-inspector__group--wide" aria-labelledby="vps-inspector-note">
          <h3 id="vps-inspector-note" className="vps-inspector__group-title">备注</h3>
          <p className="vps-inspector__note">{vps.note}</p>
        </section>
      ) : null}
    </div>
  )
}

function VPSInspector({
  row,
  visibleRows,
  subscriptionEvidence,
  detailHref,
  currentInventoryHref,
  subscriptionsError,
  notice,
  onSelect,
}: {
  row: InventoryRow | null
  visibleRows: InventoryRow[]
  subscriptionEvidence: SubscriptionEvidenceStatus
  detailHref: string | null
  currentInventoryHref: string
  subscriptionsError: string | null
  notice: string | null
  onSelect: (vpsID: string) => void
}) {
  const attention = row ? cancellationAttentionReason(row) : null
  const overview = useMemo(
    () => buildInventoryOverview(visibleRows, subscriptionEvidence),
    [visibleRows, subscriptionEvidence],
  )
  return (
    <section className="vps-inspector" aria-label="VPS 检查器">
      <div className="vps-inspector__inner">
        {row && detailHref ? (
          <>
            <header className="vps-inspector__head">
              <div className="vps-inspector__identity">
                <h2 className="vps-inspector__title">{row.vps.display_name}</h2>
                <p className="vps-inspector__status">
                  <LifecycleBadge value={row.vps.lifecycle_status} />
                  <RenewalBadge value={row.vps.renewal_decision} />
                </p>
              </div>
              <Link
                className="btn sm secondary vps-inspector__action"
                to={detailHref}
                state={{ vpsInventoryHref: currentInventoryHref }}
              >
                打开 VPS 详情
              </Link>
            </header>
            {attention ? (
              <p className="vps-accordion__notice vps-inspector__notice">
                <span aria-hidden="true"><StatusGlyph state="notice" size="sm" /></span>
                <span>{attention}</span>
              </p>
            ) : null}
            <VPSInspectorFacts row={row} subscriptionsError={subscriptionsError} />
          </>
        ) : visibleRows.length === 0 ? (
          <>
            {notice ? <p className="vps-overview__notice">{notice}</p> : null}
            <p className="vps-inspector__empty">暂无匹配的 VPS</p>
          </>
        ) : (
          <VPSInventoryOverview overview={overview} notice={notice} onSelect={onSelect} />
        )}
      </div>
    </section>
  )
}

function accordionPanelId(vpsID: string) {
  return `vps-accordion-${vpsID}`
}

function VPSQuickFacts({ row, subscriptionsError }: { row: InventoryRow; subscriptionsError: string | null }) {
  const vps = row.vps
  const sshHost = vps.ssh_host.trim()
  const usage = usageLabel((vps.usage_tags ?? []).join('、'))
  const placeParts = vpsPlaceParts(vps)
  const provider = formatOptional(vps.provider_name)
  const ipv4 = vps.ipv4.trim()
  const validity = validityLabel(vps)
  const monitoringLinked = vps.active_monitoring_instance_link_count > 0
  const subscriptionEmpty = row.subscriptionEvidence === 'ready' && !row.subscription
  return (
    <div className="vps-accordion__groups">
      <section className="vps-accordion__group">
        <h2 className="vps-accordion__group-title">资产身份</h2>
        <dl className="vps-accordion__dl">
          <dt>IPv4</dt>
          <dd className="vps-mono">{quietText(ipv4 || '—', !ipv4)}</dd>
          {vps.ipv6.trim() ? (
            <>
              <dt>IPv6</dt>
              <dd className="vps-mono">{vps.ipv6.trim()}</dd>
            </>
          ) : null}
          {sshHost ? (
            <>
              <dt>SSH</dt>
              <dd className="vps-mono">
                {(vps.ssh_user.trim() ? vps.ssh_user.trim() + '@' + sshHost : sshHost) + (vps.ssh_port ? ':' + vps.ssh_port : '')}
              </dd>
            </>
          ) : null}
          <dt>服务商</dt>
          <dd>{quietText(provider, provider === '—')}</dd>
          <dt>位置</dt>
          <dd className={placeParts.length === 1 && placeParts[0] === '位置缺失' ? 'vps-quiet-fact' : undefined}>
            <DottedLine parts={placeParts} />
          </dd>
          {/* 手机紧凑卡片隐藏了“位置与规格”列，规格在展开区补回；宽屏行内已有，不重复。 */}
          <dt className="vps-workbench__compact-only">规格</dt>
          <dd className={vpsSpecParts(vps)[0] === '规格未填写' ? 'vps-workbench__compact-only vps-quiet-fact' : 'vps-workbench__compact-only'}>
            <DottedLine parts={vpsSpecParts(vps)} />
          </dd>
        </dl>
      </section>
      <section className="vps-accordion__group">
        <h2 className="vps-accordion__group-title">经营与续费</h2>
        <dl className="vps-accordion__dl">
          <dt>用途</dt>
          <dd>{quietText(usage, usage === '未标注用途')}</dd>
          <dt>续费意向</dt>
          <dd><RenewalMark value={vps.renewal_decision} /></dd>
          <dt>VPS 有效期</dt>
          <dd>{quietText(validity, validity === '未知')}</dd>
          <dt>订阅</dt>
          <dd className={subscriptionEmpty ? 'vps-quiet-fact' : undefined}>
            <DottedLine parts={subscriptionParts(row, subscriptionsError)} />
          </dd>
        </dl>
      </section>
      <section className="vps-accordion__group">
        <h2 className="vps-accordion__group-title">监控与证据</h2>
        <dl className="vps-accordion__dl">
          {vps.current_monitoring ? (
            // 紧凑卡片隐藏了监控列，展开区补回状态；宽屏行内已有，不重复。
            <>
              <dt className="vps-workbench__compact-only">监控状态</dt>
              <dd className="vps-workbench__compact-only"><CurrentMonitoringMark monitoring={vps.current_monitoring} /></dd>
            </>
          ) : null}
          <dt>监控实例</dt>
          <dd>
            {monitoringLinked ? (
              <DottedLine parts={[
                '已关联 ' + vps.active_monitoring_instance_link_count + ' 个',
                typeof vps.running_monitoring_instance_count === 'number' && vps.running_monitoring_instance_count > 0
                  ? '运行中 ' + vps.running_monitoring_instance_count
                  : '',
              ]} />
            ) : (
              <span className="vps-quiet-fact">未关联</span>
            )}
          </dd>
          <dt>IP 质量</dt>
          <dd>
            <IPQualityBadge
              appearance="text"
              {...(vps.ip_quality_summary === undefined ? {} : { summary: vps.ip_quality_summary })}
            />
          </dd>
        </dl>
      </section>
    </div>
  )
}

function VPSWorkbenchAccordionRow({
  row,
  detailHref,
  currentInventoryHref,
  subscriptionsError,
}: {
  row: InventoryRow
  detailHref: string
  currentInventoryHref: string
  subscriptionsError: string | null
}) {
  const attention = cancellationAttentionReason(row)
  return (
    <tr className="vps-workbench__accordion">
      <td colSpan={5}>
        <div
          className="vps-accordion"
          id={accordionPanelId(row.vps.vps_id)}
          role="region"
          aria-label="VPS 快速查看"
        >
          <div className="vps-accordion__bar">
            {attention ? (
              <p className="vps-accordion__notice">
                <span aria-hidden="true"><StatusGlyph state="notice" size="sm" /></span>
                <span>{attention}</span>
              </p>
            ) : <span />}
            <Link
              className="vps-accordion__detail"
              to={detailHref}
              state={{ vpsInventoryHref: currentInventoryHref }}
            >
              打开 VPS 详情
              <svg className="vps-accordion__detail-icon" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
                <path d="M3.5 8h9M9 4.5 12.5 8 9 11.5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </Link>
          </div>
          <VPSQuickFacts row={row} subscriptionsError={subscriptionsError} />
        </div>
      </td>
    </tr>
  )
}



/**
 * 运行操作状态（已退役 / 待接入 / 维护中 / 暂停）沿用监控页同一函数的结论；其余按可信心跳判定：
 * 从未收到心跳是「未收到心跳」，心跳越过失联阈值是「失联」（最后一次健康结论不再代表现在，
 * 健康是否可用都一样），心跳新鲜时才显示健康词或「未知」。
 */
function currentMonitoringState(monitoring: VPSCurrentMonitoringSummary): { label: string; glyph: HealthState } {
  const health = monitoringInstanceEffectiveHealth(monitoring)
  if (health !== '未知' && !isKnownHealthStatus(health)) return { label: health, glyph: monitoringInstanceGlyphState(monitoring) }
  if (!monitoringInstanceHasHeartbeatEvidence(monitoring)) return { label: '未收到心跳', glyph: 'offline' }
  if (monitoring.heartbeat_stale) return { label: '失联', glyph: 'offline' }
  return { label: health, glyph: monitoringInstanceGlyphState(monitoring) }
}

/** 状态点仅作装饰，文字说明状态。 */
function CurrentMonitoringMark({ monitoring }: { monitoring: VPSCurrentMonitoringSummary }) {
  const state = currentMonitoringState(monitoring)
  return (
    <span className="vps-lifecycle">
      <span aria-hidden="true"><StatusGlyph state={state.glyph} size="sm" /></span>
      监控 {state.label}
    </span>
  )
}

export function VPSPage() {
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const filters = useMemo(() => parseFilters(searchParams), [searchParams])
  const searchQuery = searchParams.get('q') ?? ''
  const selectedID = searchParams.get('selected')
  const urlWorkspace = parseWorkspace(searchParams.get('workspace'))
  const workspace = urlWorkspace ?? readStoredWorkspace()
  const groupBy = parseGroupBy(searchParams.get('group'))
  const [draftFilters, setDraftFilters] = useState<FilterState>(filters)
  const [filterDrawerOpen, setFilterDrawerOpen] = useState(false)
  const [state, setState] = useState<PageState>(INITIAL_PAGE_STATE)
  const usageSuggestions = useMemo(() => [...new Set(state.vps.flatMap((vps) => vps.usage_tags ?? []))].sort(), [state.vps])
  const usageOptions = useMemo(() => [...new Set([...usageSuggestions, ...(filters.usage_tag ? [filters.usage_tag] : [])])].map((tag) => ({ value: tag, label: tag })), [usageSuggestions, filters.usage_tag])
  // 工作台“创建第一台 VPS”带 ?create=1 进入时直接打开创建对话框，不必再点一次同名按钮。
  const createRequested = searchParams.get('create') === '1'
  const [createOpen, setCreateOpen] = useState(createRequested)
  // 已在 /vps 时经客户端导航带上 create=1，组件不会重新挂载：在渲染时据参数打开，随后由下方 effect 移除参数。
  if (createRequested && !createOpen) setCreateOpen(true)
  const [accordionOpen, setAccordionOpen] = useState(false)
  const [inventoryReloadKey, setInventoryReloadKey] = useState(0)
  const [providersReloadKey, setProvidersReloadKey] = useState(0)
  const [subscriptionsReloadKey, setSubscriptionsReloadKey] = useState(0)
  const currentInventoryHref = `/vps${location.search}`
  useEffect(() => {
    if (urlWorkspace) writeStoredWorkspace(urlWorkspace)
  }, [urlWorkspace])

  // create 只是一次性的打开意图：消费后从地址中移除，刷新或返回时不会再次弹出。
  useEffect(() => {
    if (!createRequested) return
    const next = new URLSearchParams(searchParams)
    next.delete('create')
    setSearchParams(next, { replace: true, state: location.state })
  }, [createRequested, searchParams, setSearchParams, location.state])

  useEffect(() => {
    let cancelled = false
    listVPSAssets()
      .then((vps) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          inventoryLoading: false,
          inventoryError: null,
          vps,
        }))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          inventoryLoading: false,
          inventoryError: describeError(error, '加载 VPS 资产失败'),
          vps: [],
        }))
      })
    return () => {
      cancelled = true
    }
  }, [inventoryReloadKey])

  useEffect(() => {
    let cancelled = false
    listProviders()
      .then((providers) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          providersLoading: false,
          providersError: null,
          providers,
        }))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          providersLoading: false,
          providersError: describeError(error, '加载服务商列表失败'),
          providers: [],
        }))
      })
    return () => {
      cancelled = true
    }
  }, [providersReloadKey])

  useEffect(() => {
    let cancelled = false
    listSubscriptions({ sort: 'renew_at', order: 'asc' })
      .then((subscriptions) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          subscriptionsLoading: false,
          subscriptionsError: null,
          subscriptions,
        }))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          subscriptionsLoading: false,
          subscriptionsError: describeError(error, '加载订阅证据失败'),
          subscriptions: [],
        }))
      })
    return () => {
      cancelled = true
    }
  }, [subscriptionsReloadKey])

  function retryInventory() {
    setState((current) => ({ ...current, inventoryLoading: true, inventoryError: null }))
    setInventoryReloadKey((key) => key + 1)
  }

  function retryProviders() {
    setState((current) => ({ ...current, providersLoading: true, providersError: null }))
    setProvidersReloadKey((key) => key + 1)
  }

  function retrySubscriptions() {
    setState((current) => ({ ...current, subscriptionsLoading: true, subscriptionsError: null }))
    setSubscriptionsReloadKey((key) => key + 1)
  }

  const subscriptionsByVPS = useMemo(
    () => groupSubscriptionsByVPS(state.subscriptions),
    [state.subscriptions],
  )
  const subscriptionEvidence: SubscriptionEvidenceStatus = state.subscriptionsLoading
    ? 'loading'
    : state.subscriptionsError
      ? 'error'
      : 'ready'
  const inventoryRows = useMemo(
    () => buildInventoryRows(state.vps, subscriptionsByVPS, subscriptionEvidence),
    [state.vps, subscriptionsByVPS, subscriptionEvidence],
  )
  const filteredRows = useMemo(
    () => applyInventoryFilters(inventoryRows, filters),
    [inventoryRows, filters],
  )
  const visibleRows = useMemo(
    () => filteredRows.filter((row) => matchesSearch(row, searchQuery, state.providers)),
    [filteredRows, searchQuery, state.providers],
  )
  const groupedRows = useMemo(
    () => groupInventoryRows(visibleRows, groupBy, state.providers),
    [visibleRows, groupBy, state.providers],
  )
  const selectedRow = visibleRows.find((row) => row.vps.vps_id === selectedID) ?? null
  const providerSelectOptions = providerFilterOptions(state.providers)
  const active = hasActiveFilters(filters)
  const subscriptionDependentView = filters.view === 'renewal' || filters.view === 'missing_subscription'
  const subscriptionViewBlocked = subscriptionDependentView && subscriptionEvidence !== 'ready' && state.vps.length > 0
  const missingSubscriptionCount = subscriptionEvidence === 'ready'
    ? inventoryRows.filter(lacksActiveSubscription).length
    : null
  const unreviewedCount = inventoryRows.filter((row) => row.vps.renewal_decision === 'unreviewed').length
  const unlinkedCount = inventoryRows.filter((row) => row.vps.active_monitoring_instance_link_count <= 0).length
  const cancellationAttentionCount = inventoryRows.filter(hasCancellationAttention).length
  const missingFactsCount = inventoryRows.filter((row) => hasMissingVPSFacts(row.vps)).length
  const renewalDueCount = subscriptionEvidence === 'ready'
    ? inventoryRows.filter((row) => row.renewalDue).length
    : null
  const quickViews = [
    { value: 'all', label: '全部', count: inventoryRows.length },
    { value: 'renewal', label: '30天续费', ...(renewalDueCount == null ? {} : { count: renewalDueCount }) },
    { value: 'unreviewed', label: '未评估', count: unreviewedCount },
    { value: 'unlinked', label: '未关联', count: unlinkedCount },
    { value: 'cancellation_attention', label: '自动续费待核对', count: cancellationAttentionCount },
    { value: 'missing_subscription', label: '缺订阅', ...(missingSubscriptionCount == null ? {} : { count: missingSubscriptionCount }) },
    { value: 'missing_facts', label: '缺信息', count: missingFactsCount },
  ] satisfies Array<{ value: VPSQuickView; label: string; count?: number }>

  function patchSearchParams(patch: (params: URLSearchParams) => void, flushSync = false) {
    const next = new URLSearchParams(searchParams)
    patch(next)
    setSearchParams(next, { replace: true, flushSync })
  }

  function setFilter<K extends keyof FilterState>(key: K, value: FilterState[K]) {
    const nextFilters = { ...filters, [key]: value }
    patchSearchParams((params) => writeFilters(params, nextFilters))
  }

  function setWorkspace(next: VPSWorkspace) {
    writeStoredWorkspace(next)
    patchSearchParams((params) => {
      params.set('workspace', next)
    })
  }

  function setGroupBy(next: VPSGroupBy) {
    patchSearchParams((params) => {
      if (next === 'flat') params.delete('group')
      else params.set('group', next)
    })
  }

  function setSelected(vpsID: string) {
    patchSearchParams((params) => {
      params.set('selected', vpsID)
    })
  }

  function selectOrToggle(vpsID: string) {
    if (selectedID === vpsID) {
      setAccordionOpen((open) => !open)
      return
    }
    setSelected(vpsID)
    setAccordionOpen(true)
  }

  function setSearchQuery(value: string) {
    patchSearchParams((params) => {
      const next = value.trim()
      if (next) params.set('q', value)
      else params.delete('q')
    }, true)
  }

  function clearFilters() {
    patchSearchParams((params) => writeFilters(params, INITIAL_FILTER_STATE))
  }

  function openFilterDrawer() {
    setDraftFilters(filters)
    setFilterDrawerOpen(true)
  }

  function applyDrawerFilters() {
    patchSearchParams((params) => writeFilters(params, draftFilters))
    setFilterDrawerOpen(false)
  }

  // 库存为空时整个画布换成首次使用空状态；这里只处理筛选后为空。
  const listEmptyMessage = { title: '当前筛选没有匹配 VPS', detail: searchQuery.trim() ? '改搜索或清空筛选。' : '清空筛选或新建 VPS。' }
  const inspectorNoticeText = inspectorNotice(selectedID)
  const selectedDetailHref = selectedRow ? vpsDetailHref(selectedRow.vps.vps_id, filters.view) : null

  return (
    <div className="page vps-page">
      <header className="page__head">
        <h1 className="page__title">VPS 资产</h1>
        <div className="page__actions">
          <Link className="btn md secondary" to={assetDecisionHrefForFilters(filters)}>进入组合决策</Link>
          <Link className="btn md secondary" to="/archive">查看归档</Link>
          <button type="button" className="btn md secondary" onClick={openFilterDrawer}>筛选</button>
          <button type="button" className="btn md primary" onClick={() => setCreateOpen(true)}>
            {state.vps.length === 0 ? '创建第一台 VPS' : '添加 VPS'}
          </button>
        </div>
      </header>

      <div className="vps-page__tools">
        <SegmentedControl
          label="VPS 工作视图"
          items={WORKSPACE_ITEMS}
          value={workspace}
          onChange={setWorkspace}
        />
        <SegmentedControl
          label="分组方式"
          items={GROUP_BY_ITEMS}
          value={groupBy}
          onChange={setGroupBy}
        />
        <input
          className="vps-page__search"
          type="search"
          aria-label="搜索 VPS"
          placeholder="搜索名称、IP、服务商、位置"
          value={searchQuery}
          autoComplete="off"
          onChange={(event) => setSearchQuery(event.target.value)}
        />
        <p className="vps-page__stats">
          <span className="vps-mono">{inventoryRows.length}</span> 台
          {!subscriptionViewBlocked && visibleRows.length !== inventoryRows.length ? (
            <> · 显示 <span className="vps-mono">{visibleRows.length}</span></>
          ) : null}
        </p>
      </div>

      <div className="page-filters">
        <SegmentedControl
          label="VPS 快速视图"
          items={quickViews}
          value={filters.view}
          onChange={(view) => setFilter('view', view)}
        />
      </div>

      {active && (
        <div className="filter-bar">
          {filters.view !== 'all' && <FilterChip label={`视图: ${quickViewLabel(filters.view)}`} onRemove={() => setFilter('view', 'all')} />}
          {filters.provider_id && <FilterChip label={`服务商: ${providerName(filters.provider_id, state.providers)}`} onRemove={() => setFilter('provider_id', null)} />}
          {filters.lifecycle_status && <FilterChip label={`生命周期: ${lifecycleLabel(filters.lifecycle_status)}`} onRemove={() => setFilter('lifecycle_status', null)} />}
          {filters.usage_tag && <FilterChip label={`用途: ${usageLabel(filters.usage_tag)}`} onRemove={() => setFilter('usage_tag', null)} />}
          {filters.renewal_decision && <FilterChip label={`续费: ${renewalLabel(filters.renewal_decision)}`} onRemove={() => setFilter('renewal_decision', null)} />}
          <button type="button" className="filter-clear" onClick={clearFilters}>清除全部</button>
        </div>
      )}

      {state.providersError && !state.providersLoading ? (
        <div className="vps-page__notice" role="status">
          <span>服务商列表加载失败。{state.providersError}</span>
          <button type="button" className="btn sm secondary" onClick={retryProviders}>重试</button>
        </div>
      ) : null}

      {subscriptionEvidence === 'error' && !subscriptionViewBlocked ? (
        <div className="vps-page__notice" role="status">
          <span>订阅加载失败。{state.subscriptionsError}</span>
          <button type="button" className="btn sm secondary" onClick={retrySubscriptions}>重试</button>
        </div>
      ) : null}

      <div
        className="vps-canvas"
        data-workspace={workspace}
        {...(!state.inventoryLoading && !state.inventoryError && state.vps.length === 0 ? { 'data-empty': '' } : {})}
      >
        {state.inventoryLoading ? (
          <div className="vps-canvas__state">
            <PageStateView kind="loading" title="正在加载 VPS…" surface="empty" compact />
          </div>
        ) : state.inventoryError ? (
          <div className="vps-canvas__state">
            <PageStateView
              kind="error"
              title="VPS 库存不可用"
              description={state.inventoryError}
              technicalSummary={state.inventoryError}
              action={<button type="button" className="btn sm secondary" onClick={retryInventory}>重试</button>}
              surface="empty"
              compact
            />
          </div>
        ) : subscriptionViewBlocked && subscriptionEvidence === 'loading' ? (
          <div className="vps-canvas__state">
            <PageStateView kind="loading" title="正在加载订阅证据…" surface="empty" compact />
          </div>
        ) : subscriptionViewBlocked && subscriptionEvidence === 'error' ? (
          <div className="vps-canvas__state">
            <PageStateView
              kind="error"
              title="订阅证据不可用"
              description={state.subscriptionsError ?? '加载订阅证据失败'}
              technicalSummary={state.subscriptionsError}
              action={<button type="button" className="btn sm secondary" onClick={retrySubscriptions}>重试</button>}
              surface="empty"
              compact
            />
          </div>
        ) : state.vps.length === 0 ? (
          // 首次使用：库存为空时不铺两栏空白，统一用居中空状态指向创建入口。
          <div className="vps-canvas__state">
            <PageStateView
              kind="empty"
              surface="empty"
              title="还没有录入 VPS"
              description="点击“创建第一台 VPS”录入后，这里会显示清单、续费排期与分布。"
            />
          </div>
        ) : workspace === 'workbench' ? (
          <div className="vps-workbench">
            <div className="vps-workbench__list" role="region" aria-label="VPS 清单">
              {visibleRows.length === 0 ? (
                <div className="vps-canvas__empty">
                  <strong>{listEmptyMessage.title}</strong>
                  <div>{listEmptyMessage.detail}</div>
                </div>
              ) : (
                <table className="vps-workbench__table">
                  <colgroup>
                    <col className="vps-workbench__col--identity" />
                    <col className="vps-workbench__col--place" />
                    <col className="vps-workbench__col--status" />
                    <col className="vps-workbench__col--renewal" />
                    <col className="vps-workbench__col--evidence" />
                  </colgroup>
                  <thead>
                    <tr>
                      <th scope="col">机器</th>
                      <th scope="col">位置与规格</th>
                      <th scope="col">状态与用途</th>
                      <th scope="col">续费</th>
                      <th scope="col">监控与证据</th>
                    </tr>
                  </thead>
                  {groupedRows.map((group) => (
                    <tbody key={group.key}>
                      {groupBy !== 'flat' ? (
                        <tr className="vps-workbench__group-row">
                          <th colSpan={5} scope="rowgroup">
                            <span className="vps-workbench__group-title">{group.label}</span>
                            <span className="vps-workbench__group-count">{group.rows.length} 台</span>
                          </th>
                        </tr>
                      ) : null}
                      {group.rows.map((row) => {
                      const selected = row.vps.vps_id === selectedID
                      const expanded = selected && accordionOpen
                      const attention = cancellationAttentionReason(row)
                      const detailHref = vpsDetailHref(row.vps.vps_id, filters.view)
                      const address = vpsPrimaryAddress(row.vps)
                      const placeParts = vpsPlaceParts(row.vps)
                      const specParts = vpsSpecParts(row.vps)
                      const placeMissing = placeParts.length === 1 && placeParts[0] === '位置缺失'
                      const specMissing = specParts.length === 1 && specParts[0] === '规格未填写' 
                      const usage = usageLabel((row.vps.usage_tags ?? []).join('、'))
                      const linked = row.vps.active_monitoring_instance_link_count > 0
                      return (
                        <Fragment key={row.vps.vps_id}>
                          {/* a11y-allow-nonsemantic-click: primary-link-row-enhancement */}
                          <tr
                            className="vps-workbench__row row-clickable"
                            aria-selected={selected}
                            onClick={(event) => {
                              if (isInteractiveRowTarget(event.target)) return
                              selectOrToggle(row.vps.vps_id)
                            }}
                          >
                            <td>
                              <div className="vps-workbench__identity-head">
                                <button
                                  type="button"
                                  className="vps-workbench__name"
                                  aria-label={'选择 ' + row.vps.display_name}
                                  aria-pressed={selected}
                                  aria-expanded={expanded}
                                  aria-controls={expanded ? accordionPanelId(row.vps.vps_id) : undefined}
                                  onClick={() => selectOrToggle(row.vps.vps_id)}
                                >
                                  <svg className="vps-workbench__chevron" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
                                    <path d="M6 3.5 10.5 8 6 12.5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                                  </svg>
                                  <span className="vps-workbench__name-text">{row.vps.display_name}</span>
                                </button>
                                <Link
                                  className="vps-direct-detail-link text-link text-link--action"
                                  to={detailHref}
                                  state={{ vpsInventoryHref: currentInventoryHref }}
                                  aria-label={`查看 ${row.vps.display_name} 详情`}
                                >
                                  详情
                                </Link>
                              </div>
                              <div className="vps-workbench__meta">
                                <span className={address === '—' ? 'vps-mono vps-quiet-fact' : 'vps-mono'}>{address}</span>
                                {groupBy !== 'provider' && row.vps.provider_name.trim() ? ' · ' + row.vps.provider_name : ''}
                              </div>
                            </td>
                            <td>
                              <div className="vps-workbench__kicker">位置与规格</div>
                              <div className={placeMissing ? 'vps-workbench__line vps-workbench__line--quiet' : 'vps-workbench__line'}><DottedLine parts={placeParts} /></div>
                              <div className={specMissing ? 'vps-workbench__meta vps-workbench__meta--quiet' : 'vps-workbench__meta'}><DottedLine parts={specParts} /></div>
                            </td>
                            <td>
                              <div className="vps-workbench__kicker">状态与用途</div>
                              <div className="vps-workbench__line"><span className="vps-lifecycle"><span aria-hidden="true"><StatusGlyph state={row.vps.lifecycle_status === 'active' ? 'normal' : 'offline'} size="sm" /></span>{lifecycleLabel(row.vps.lifecycle_status)}</span></div>
                              <div className={usage === '未标注用途' ? 'vps-workbench__meta vps-workbench__meta--quiet' : 'vps-workbench__meta'}>{usage}</div>
                            </td>
                            <td>
                              <div className="vps-workbench__kicker">续费</div>
                              <div className="vps-workbench__line"><RenewalMark value={row.vps.renewal_decision} /></div>
                              <div className="vps-workbench__meta">
                                {renderRenewalDate(row)}
                                {attention ? (
                                  <span className="vps-workbench__follow">
                                    <span className="vps-workbench__attention" title={attention}>
                                      <span aria-hidden="true"><StatusGlyph state="notice" size="sm" /></span>
                                      自动续费待核对
                                    </span>
                                  </span>
                                ) : null}
                              </div>
                              {row.subscription ? (
                                <div className="vps-workbench__meta vps-workbench__compact-only vps-workbench__row-price">
                                  {compactParts([
                                    formatMoney(row.subscription.price, row.subscription.currency),
                                    periodLabel(row.subscription.billing_period_unit, row.subscription.billing_period_length, row.subscription.billing_months),
                                  ]).join(' · ')}
                                </div>
                              ) : null}
                            </td>
                            <td>
                              <div className="vps-workbench__kicker">监控与证据</div>
                              <div className={linked ? 'vps-workbench__line' : 'vps-workbench__line vps-workbench__line--quiet'}>
                                {row.vps.current_monitoring ? (
                                  <CurrentMonitoringMark monitoring={row.vps.current_monitoring} />
                                ) : linked ? '监控 ' + row.vps.active_monitoring_instance_link_count : '未关联监控'}
                              </div>
                              <div className="vps-workbench__meta">
                                <IPQualityBadge
                                  appearance="text"
                                  {...(row.vps.ip_quality_summary === undefined ? {} : { summary: row.vps.ip_quality_summary })}
                                />
                              </div>
                            </td>
                          </tr>
                          {expanded ? (
                            <VPSWorkbenchAccordionRow
                              row={row}
                              detailHref={detailHref}
                              currentInventoryHref={currentInventoryHref}
                              subscriptionsError={state.subscriptionsError}
                            />
                          ) : null}
                        </Fragment>
                      )
                        })}
                    </tbody>
                  ))}
                </table>
              )}
            </div>
          </div>
        ) : (
          <div className="vps-ledger">
            <aside className="vps-ledger__dir">
              <div className="vps-ledger__head">
                <h2 className="vps-ledger__title">{visibleRows.length} 台机器</h2>
              </div>
              <div className="vps-ledger__items" role="region" aria-label="VPS 目录">
                {visibleRows.length === 0 ? (
                  <p className="vps-canvas__empty">{listEmptyMessage.title} {listEmptyMessage.detail}</p>
                ) : (
                  groupedRows.map((group) => (
                    <Fragment key={group.key}>
                      {groupBy !== 'flat' ? (
                        <div className="vps-ledger__group-head">
                          <span className="vps-ledger__group-title">{group.label}</span>
                          <span className="vps-ledger__group-count">{group.rows.length} 台</span>
                        </div>
                      ) : null}
                      {group.rows.map((row) => {
                        const selected = row.vps.vps_id === selectedID
                        const attention = cancellationAttentionReason(row)
                        const detailHref = vpsDetailHref(row.vps.vps_id, filters.view)
                        return (
                          <div key={row.vps.vps_id} className="vps-ledger__row">
                            <button
                              type="button"
                              className="vps-ledger__item"
                              aria-label={`选择 ${row.vps.display_name}`}
                              aria-pressed={selected}
                              onClick={() => setSelected(row.vps.vps_id)}
                            >
                              <span className="vps-ledger__item-name">{row.vps.display_name}</span>
                              <span className="vps-ledger__item-line">
                                <span className="vps-mono">{vpsPrimaryAddress(row.vps)}</span>
                                {(() => {
                                  const parts = groupBy === 'provider'
                                    ? [vpsPlaceLabel(row.vps)]
                                    : [row.vps.provider_name, vpsPlaceLabel(row.vps)]
                                  const suffix = compactLine(parts)
                                  return suffix ? ` · ${suffix}` : ''
                                })()}
                              </span>
                              <span className="vps-ledger__item-st">
                                <LifecycleBadge value={row.vps.lifecycle_status} />
                                <RenewalBadge value={row.vps.renewal_decision} />
                                {attention ? <span className="vps-ledger__item-attention">{attention}</span> : null}
                              </span>
                            </button>
                            <Link
                              className="vps-direct-detail-link text-link text-link--action"
                              to={detailHref}
                              state={{ vpsInventoryHref: currentInventoryHref }}
                              aria-label={`查看 ${row.vps.display_name} 详情`}
                            >
                              详情
                            </Link>
                          </div>
                        )
                      })}
                    </Fragment>
                  ))
                )}
              </div>
            </aside>
            <VPSInspector
              row={selectedRow}
              visibleRows={visibleRows}
              subscriptionEvidence={subscriptionEvidence}
              detailHref={selectedDetailHref}
              currentInventoryHref={currentInventoryHref}
              subscriptionsError={state.subscriptionsError}
              notice={inspectorNoticeText}
              onSelect={setSelected}
            />
          </div>
        )}
      </div>

      <VPSCreateModal
        usageSuggestions={usageSuggestions}
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        providers={state.providers}
        providersLoading={state.providersLoading}
        providersError={state.providersError}
        onCreated={(vps) => navigate(`/vps/${vps.vps_id}`, { state: { vpsInventoryHref: currentInventoryHref } })}
        onProviderCreated={(p) => setState((s) => ({ ...s, providers: [...s.providers, p] }))}
      />

      <Modal
        open={filterDrawerOpen}
        onClose={() => setFilterDrawerOpen(false)}
        title="高级筛选"
        ariaLabel="VPS 高级筛选"
      >
        <div className="asset-filter-drawer">
          <FilterSelect
            label="服务商"
            value={draftFilters.provider_id}
            options={providerSelectOptions}
            onChange={(value) => setDraftFilters({ ...draftFilters, provider_id: value })}
          />
          <FilterSelect
            label="生命周期"
            value={draftFilters.lifecycle_status}
            options={LIFECYCLE_OPTIONS}
            onChange={(value) => setDraftFilters({ ...draftFilters, lifecycle_status: value as VPSLifecycleStatus | null })}
          />
          <FilterSelect
            label="用途"
            value={draftFilters.usage_tag}
            options={usageOptions}
            onChange={(value) => setDraftFilters({ ...draftFilters, usage_tag: value })}
          />
          <FilterSelect
            label="续费决策"
            value={draftFilters.renewal_decision}
            options={RENEWAL_OPTIONS}
            onChange={(value) => setDraftFilters({ ...draftFilters, renewal_decision: value as VPSRenewalDecision | null })}
          />
          <div className="asset-filter-drawer__actions">
            <Button
              variant="secondary"
              onClick={() => {
                setDraftFilters(INITIAL_FILTER_STATE)
              }}
            >
              重置
            </Button>
            <Button onClick={applyDrawerFilters}>应用筛选</Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
