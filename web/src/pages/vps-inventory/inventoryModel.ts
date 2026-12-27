// Inventory rules shared by the table, the directory and the renewal horizon. Behaviour matches web/src/pages/VPSPage.tsx.
import type { HealthState } from '../../components/atoms'
import type { FilterSelectOption } from '../../components/filters'
import { ApiError } from '../../lib/api'
import { periodLabel } from '../../lib/assetOptions'
import { formatDate } from '../../lib/format'
import {
  VPS_LIFECYCLE_STATUS_LABELS,
  VPS_RENEWAL_DECISION_LABELS,
  type ProviderRecord,
  type SubscriptionRecord,
  type VPSAssetRecord,
  type VPSCurrentMonitoringSummary,
  type VPSLifecycleStatus,
  type VPSRenewalDecision,
} from '../../lib/types'
import {
  daysUntilDate,
  hasMissingVPSFacts,
  isSubscriptionInRenewalWindow,
  selectPrimarySubscription,
} from '../assetPageUtils'
import {
  isKnownHealthStatus,
  monitoringInstanceEffectiveHealth,
  monitoringInstanceGlyphState,
  monitoringInstanceHasHeartbeatEvidence,
} from '../monitoring/monitoringHelpers'

export function pricePeriod(subscription: SubscriptionRecord): string {
  return periodLabel(subscription.billing_period_unit, subscription.billing_period_length, subscription.billing_months)
}

const WORKSPACE_STORAGE_KEY = 'houfeng.vps.workspace'

export type VPSWorkspace = 'workbench' | 'ledger'
export type VPSGroupBy = 'flat' | 'provider' | 'region'

export type VPSQuickView =
  | 'all'
  | 'renewal'
  | 'unreviewed'
  | 'unlinked'
  | 'cancellation_attention'
  | 'missing_subscription'
  | 'missing_facts'

export type SubscriptionEvidenceStatus = 'loading' | 'ready' | 'error'

export type InventoryRow = {
  vps: VPSAssetRecord
  subscription: SubscriptionRecord | null
  subscriptionEvidence: SubscriptionEvidenceStatus
  renewalDue: boolean
}

export type FilterState = {
  view: VPSQuickView
  provider_id: string | null
  lifecycle_status: VPSLifecycleStatus | null
  usage_tag: string | null
  renewal_decision: VPSRenewalDecision | null
}

export const INITIAL_FILTER_STATE: FilterState = {
  view: 'all',
  provider_id: null,
  lifecycle_status: null,
  usage_tag: null,
  renewal_decision: null,
}

export const LIFECYCLE_OPTIONS = Object.entries(VPS_LIFECYCLE_STATUS_LABELS)
  .filter(([value]) => value !== 'archived')
  .map(([value, label]) => ({
    value,
    label,
  }))
export const RENEWAL_OPTIONS = Object.entries(VPS_RENEWAL_DECISION_LABELS).map(([value, label]) => ({
  value,
  label,
}))
export const QUICK_VIEW_VALUES: VPSQuickView[] = [
  'all',
  'renewal',
  'unreviewed',
  'unlinked',
  'cancellation_attention',
  'missing_subscription',
  'missing_facts',
]

export type InventoryGroup = {
  key: string
  label: string
  rows: InventoryRow[]
}

const UNSPECIFIED_GROUP_LABELS = new Set(['未指定服务商', '位置缺失'])

export function describeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

export function parseFilters(searchParams: URLSearchParams): FilterState {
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

export function writeFilters(params: URLSearchParams, filters: FilterState) {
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

export function parseWorkspace(value: string | null): VPSWorkspace | null {
  return value === 'workbench' || value === 'ledger' ? value : null
}

export function parseGroupBy(value: string | null): VPSGroupBy {
  return value === 'provider' || value === 'region' ? value : 'flat'
}

export function readStoredWorkspace(): VPSWorkspace {
  try {
    return parseWorkspace(window.localStorage.getItem(WORKSPACE_STORAGE_KEY)) ?? 'ledger'
  } catch {
    return 'ledger'
  }
}

export function writeStoredWorkspace(value: VPSWorkspace) {
  try {
    window.localStorage.setItem(WORKSPACE_STORAGE_KEY, value)
  } catch {
    // Preference is optional; switching still works from URL/state.
  }
}

export function assetDecisionHrefForFilters(filters: FilterState): string {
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

export function hasActiveFilters(filters: FilterState): boolean {
  return Boolean(
    filters.view !== 'all' ||
      filters.provider_id ||
      filters.lifecycle_status ||
      filters.usage_tag ||
      filters.renewal_decision,
  )
}

export function providerFilterOptions(providers: ProviderRecord[]): FilterSelectOption[] {
  return providers.map((provider) => ({
    value: provider.provider_id,
    label: provider.name,
  }))
}

/** 与订阅总览的缺订阅口径一致：没有任何 active 订阅即缺订阅；历史主订阅仍保留用于展示。 */
export function lacksActiveSubscription(row: InventoryRow): boolean {
  return row.subscriptionEvidence === 'ready' && row.subscription?.status !== 'active'
}

export function buildInventoryRows(
  vpsRows: VPSAssetRecord[],
  subscriptionsByVPS: Map<string, SubscriptionRecord[]>,
  subscriptionEvidence: SubscriptionEvidenceStatus,
): InventoryRow[] {
  return vpsRows
    .filter((vps) => vps.lifecycle_status !== 'archived')
    .map((vps) => {
      const subscription = subscriptionEvidence === 'ready' ? selectPrimarySubscription(subscriptionsByVPS, vps.vps_id) : null
      return { vps, subscription, subscriptionEvidence, renewalDue: isSubscriptionInRenewalWindow(subscription, 30) }
    })
}

export function applyInventoryFilters(rows: InventoryRow[], filters: FilterState): InventoryRow[] {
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

export function matchesQuickView(row: InventoryRow, view: VPSQuickView): boolean {
  if (view === 'all') return true
  if (view === 'renewal') return row.renewalDue
  if (view === 'unreviewed') return row.vps.renewal_decision === 'unreviewed'
  if (view === 'unlinked') return row.vps.active_monitoring_instance_link_count <= 0
  if (view === 'cancellation_attention') return hasCancellationAttention(row)
  if (view === 'missing_subscription') return lacksActiveSubscription(row)
  if (view === 'missing_facts') return hasMissingVPSFacts(row.vps)
  return true
}

export function cancellationAttentionReason(row: InventoryRow): string | null {
  if (row.vps.renewal_decision !== 'cancel') return null
  const check = row.vps.auto_renew_check ?? 'unchecked'
  if (check === 'unchecked') return '已决定不续费，请核对服务商自动续费'
  if (check === 'enabled') return '服务商自动续费仍开启，可能继续扣费'
  return null
}

export function hasCancellationAttention(row: InventoryRow): boolean {
  return cancellationAttentionReason(row) !== null
}

export function inventoryRank(row: InventoryRow): number {
  let rank = 0
  if (hasCancellationAttention(row)) rank += 160
  if (row.vps.renewal_decision === 'unreviewed') rank += 120
  if (row.renewalDue) rank += 100
  if (lacksActiveSubscription(row)) rank += 80
  if (row.vps.active_monitoring_instance_link_count <= 0) rank += 60
  if (hasMissingVPSFacts(row.vps)) rank += 30
  return rank
}

export function quickViewLabel(value: VPSQuickView): string {
  if (value === 'all') return '全部'
  if (value === 'renewal') return '30天续费'
  if (value === 'unreviewed') return '未评估'
  if (value === 'unlinked') return '未关联'
  if (value === 'cancellation_attention') return '自动续费待核对'
  if (value === 'missing_subscription') return '缺订阅'
  if (value === 'missing_facts') return '缺信息'
  return '全部'
}

export function providerName(providerID: string | null, providers: ProviderRecord[]): string {
  if (!providerID) return ''
  return providers.find((provider) => provider.provider_id === providerID)?.name ?? providerID
}

export function groupInventoryRows(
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
      // Group by region within its country, without merging same-named regions across countries.
      const country = row.vps.country.trim()
      const region = row.vps.region.trim()
      label = [country, region].filter(Boolean).join(' · ') || '位置缺失'
      key = `region:${country.toLowerCase()}:${region.toLowerCase()}`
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

export function matchesSearch(row: InventoryRow, query: string, providers: ProviderRecord[]): boolean {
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

export function validityLabel(vps: VPSAssetRecord): string {
  if (vps.validity_mode === 'unlimited') return '无固定期限'
  if (vps.validity_mode === 'fixed' && vps.expires_at) return formatDate(vps.expires_at)
  return '未知'
}

export function compactParts(parts: Array<string | null | undefined>): string[] {
  return parts.map((part) => (part ?? '').trim()).filter(Boolean)
}

export function compactLine(parts: Array<string | null | undefined>): string {
  return compactParts(parts).join(' · ')
}

export function vpsPlaceParts(vps: VPSAssetRecord): string[] {
  const location = [vps.country, vps.region, vps.city].map((part) => part.trim()).filter(Boolean)
  const datacenter = vps.datacenter.trim()
  if (location.length === 0 && !datacenter) return ['位置缺失']
  if (location.length === 0) return [datacenter]
  if (!datacenter) return location
  return [...location, datacenter]
}

export function vpsSpecParts(vps: VPSAssetRecord): string[] {
  const parts = [vps.product_name, vps.os_name, vps.virtualization].map((part) => part.trim()).filter(Boolean)
  return parts.length > 0 ? parts : ['规格未填写']
}

export function vpsPrimaryAddress(vps: VPSAssetRecord): string {
  return vps.ipv4.trim() || vps.ssh_host.trim() || vps.ipv6.trim() || '—'
}

/**
 * 运行操作状态（已退役 / 待接入 / 维护中 / 暂停）沿用监控页同一函数的结论；其余按可信心跳判定：
 * 从未收到心跳是「未收到心跳」，心跳越过阈值是「心跳过期」（最后一次健康结论不再代表现在，
 * 健康是否可用都一样），心跳新鲜时才显示健康词或「未知」。
 */
export function currentMonitoringState(monitoring: VPSCurrentMonitoringSummary): { label: string; glyph: HealthState } {
  const health = monitoringInstanceEffectiveHealth(monitoring)
  if (health !== '未知' && !isKnownHealthStatus(health)) return { label: health, glyph: monitoringInstanceGlyphState(monitoring) }
  if (!monitoringInstanceHasHeartbeatEvidence(monitoring)) return { label: '未收到心跳', glyph: 'offline' }
  if (monitoring.heartbeat_stale) return { label: '心跳过期', glyph: 'offline' }
  return { label: health, glyph: monitoringInstanceGlyphState(monitoring) }
}

export function vpsDetailHref(vpsID: string, view: VPSQuickView): string {
  const pathname = `/vps/${encodeURIComponent(vpsID)}`
  return view === 'unlinked' ? `${pathname}?workbench=monitoring` : pathname
}
