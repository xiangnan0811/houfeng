import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router-dom'

import { Icon, Menu, Notice, PageHead, Panel, Readout, SearchField, Views, type Tone } from '../ui'
import { Button, SegmentedControl } from '../components/atoms'
import { FilterChip } from '../components/filters'
import { PageState as PageStateView } from '../components/PageState'
import { VPSCreateModal } from '../components/VPSCreateModal'
import { listProviders, listSubscriptions, listVPSAssets } from '../lib/api'
import type { ProviderRecord, SubscriptionRecord, VPSAssetRecord } from '../lib/types'
import { groupSubscriptionsByVPS, hasMissingVPSFacts, lifecycleLabel, renewalLabel, usageLabel } from './assetPageUtils'
import { FilterPopover } from './vps-inventory/FilterPopover'
import { InventoryDirectory } from './vps-inventory/InventoryDirectory'
import { InventoryTable } from './vps-inventory/InventoryTable'
import {
  applyInventoryFilters,
  assetDecisionHrefForFilters,
  buildInventoryRows,
  describeError,
  groupInventoryRows,
  hasActiveFilters,
  hasCancellationAttention,
  INITIAL_FILTER_STATE,
  lacksActiveSubscription,
  matchesSearch,
  parseFilters,
  parseGroupBy,
  parseWorkspace,
  providerFilterOptions,
  providerName,
  quickViewLabel,
  readStoredWorkspace,
  writeFilters,
  writeStoredWorkspace,
  type FilterState,
  type SubscriptionEvidenceStatus,
  type VPSGroupBy,
  type VPSQuickView,
  type VPSWorkspace,
} from './vps-inventory/inventoryModel'
import { RenewalHorizon } from './vps-inventory/RenewalHorizon'
import { buildHorizon, RENEWAL_WINDOW_DAYS } from './vps-inventory/inventoryHorizonModel'
import './vps-inventory/inventory.css'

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

const WORKSPACE_ITEMS = [
  { value: 'workbench' as const, label: '表格视图' },
  { value: 'ledger' as const, label: '目录视图' },
]
const GROUP_BY_ITEMS = [
  { value: 'flat' as const, label: '平铺' },
  { value: 'provider' as const, label: '按厂商' },
  { value: 'region' as const, label: '按地区' },
]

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
  const quickViews: Array<{ value: VPSQuickView; label: string; count?: number | undefined; tone?: Tone }> = [
    { value: 'all', label: '全部', count: inventoryRows.length },
    { value: 'renewal', label: '30天续费', count: renewalDueCount || undefined, tone: 'alert' },
    { value: 'unreviewed', label: '未评估', count: unreviewedCount || undefined },
    { value: 'unlinked', label: '未关联', count: unlinkedCount || undefined },
    { value: 'cancellation_attention', label: '自动续费待核对', count: cancellationAttentionCount || undefined, tone: 'alert' },
    { value: 'missing_subscription', label: '缺订阅', count: missingSubscriptionCount || undefined },
    { value: 'missing_facts', label: '缺信息', count: missingFactsCount || undefined },
  ]

  // Commit at once: a second change right after the first must build on it, not on the previous URL.
  function patchSearchParams(patch: (params: URLSearchParams) => void) {
    const next = new URLSearchParams(searchParams)
    patch(next)
    setSearchParams(next, { replace: true, flushSync: true })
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
    })
  }

  function clearFilters() {
    patchSearchParams((params) => writeFilters(params, INITIAL_FILTER_STATE))
  }

  function applyFilters(next: FilterState) {
    patchSearchParams((params) => writeFilters(params, next))
  }

  // 库存为空时整个画布换成首次使用空状态；这里只处理筛选后为空。
  const listEmptyMessage = { title: '当前筛选没有匹配 VPS', detail: searchQuery.trim() ? '改搜索或清空筛选。' : '清空筛选或新建 VPS。' }
  const inspectorNoticeText = selectedID ? '选中项不在当前筛选结果中' : null
  const stocked = !state.inventoryLoading && !state.inventoryError && state.vps.length > 0
  const horizon = useMemo(() => buildHorizon(visibleRows), [visibleRows])
  const showHorizon = stocked && !subscriptionViewBlocked && (subscriptionEvidence === 'loading' || visibleRows.length > 0)

  const failures = [
    state.providersError && !state.providersLoading ? { text: `服务商列表加载失败。${state.providersError}`, retry: retryProviders } : null,
    subscriptionEvidence === 'error' && !subscriptionViewBlocked ? { text: `订阅加载失败，续费日未知。${state.subscriptionsError}`, retry: retrySubscriptions } : null,
  ].filter((failure) => failure !== null)

  function selectFromHorizon(vpsID: string) {
    setSelected(vpsID)
    setAccordionOpen(true)
  }

  const blocked = state.inventoryLoading ? (
    <PageStateView kind="loading" title="正在加载 VPS…" surface="empty" compact />
  ) : state.inventoryError ? (
    <PageStateView
      kind="error"
      title="VPS 库存不可用"
      description={state.inventoryError}
      technicalSummary={state.inventoryError}
      action={<Button size="sm" variant="secondary" onClick={retryInventory}>重试</Button>}
      surface="empty"
      compact
    />
  ) : subscriptionViewBlocked && subscriptionEvidence === 'loading' ? (
    <PageStateView kind="loading" title="正在加载订阅证据…" surface="empty" compact />
  ) : subscriptionViewBlocked && subscriptionEvidence === 'error' ? (
    <PageStateView
      kind="error"
      title="订阅证据不可用"
      description={state.subscriptionsError ?? '加载订阅证据失败'}
      technicalSummary={state.subscriptionsError}
      action={<Button size="sm" variant="secondary" onClick={retrySubscriptions}>重试</Button>}
      surface="empty"
      compact
    />
  ) : state.vps.length === 0 ? (
    <PageStateView kind="empty" surface="empty" title="还没有录入 VPS" description="点击“创建第一台 VPS”录入后，这里会显示清单、续费排期与分布。" />
  ) : null

  return (
    <div className="hf-page inv">
      <PageHead
        title="VPS 资产"
        actions={(
          <>
            <Link className="btn md ghost inv-head__link" to="/archive">查看归档</Link>
            <Link className="btn md secondary inv-head__link" to={assetDecisionHrefForFilters(filters)}>进入组合决策</Link>
            <span className="inv-head__menu"><Menu icon="more" ariaLabel="更多操作" variant="ghost" groups={[{ items: [{ label: '进入组合决策', icon: 'scale', to: assetDecisionHrefForFilters(filters) }, { label: '查看归档', icon: 'archive', to: '/archive' }] }]} /></span>
            <Button onClick={() => setCreateOpen(true)}><Icon name="plus" size={14} /><span className="inv-head__add">{state.vps.length === 0 ? '创建第一台 VPS' : '添加 VPS'}</span></Button>
          </>
        )}
      >
        <SegmentedControl label="VPS 工作视图" items={WORKSPACE_ITEMS} value={workspace} onChange={setWorkspace} />
      </PageHead>

      {showHorizon ? (
        <section className="hf-panel inv-band" aria-label="续费时间轴">
          <div className="inv-band__read">
            {subscriptionEvidence === 'ready' ? (
              <>
                <Readout value={horizon.due} unit="台" {...(horizon.overdue > 0 ? { tone: 'critical' as Tone } : horizon.due > 0 ? { tone: 'alert' as Tone } : {})} />
                <span>{RENEWAL_WINDOW_DAYS} 天内续费</span>
                {horizon.overdue > 0 ? <em>{horizon.overdue} 台已逾期</em> : null}
              </>
            ) : <span>续费时间轴</span>}
          </div>
          <RenewalHorizon rows={visibleRows} evidence={subscriptionEvidence} selectedID={selectedID} onSelect={selectFromHorizon} />
        </section>
      ) : null}

      {failures.length > 0 ? (
        <Notice action={<Button size="sm" variant="secondary" onClick={() => failures.forEach((failure) => failure.retry())}>重试</Button>}>
          {failures.map((failure) => failure.text).join('；')}
        </Notice>
      ) : null}

      <Panel flush className="inv-panel">
        <div className="inv-bar">
          <div className="hf-toolbar">
            <Views label="VPS 快速视图" items={quickViews} value={filters.view} onChange={(view) => setFilter('view', view)} />
            <span className="hf-spring" />
            <SearchField label="搜索 VPS" placeholder="名称、IP、服务商、位置" value={searchQuery} onChange={setSearchQuery} />
            <FilterPopover filters={filters} providers={providerSelectOptions} usages={usageOptions} onApply={applyFilters} />
          </div>
          <div className="inv-status">
            <SegmentedControl label="分组方式" items={GROUP_BY_ITEMS} value={groupBy} onChange={setGroupBy} />
            {active ? (
              <div className="inv-chips">
                {filters.view !== 'all' && <FilterChip label={`视图: ${quickViewLabel(filters.view)}`} onRemove={() => setFilter('view', 'all')} />}
                {filters.provider_id && <FilterChip label={`服务商: ${providerName(filters.provider_id, state.providers)}`} onRemove={() => setFilter('provider_id', null)} />}
                {filters.lifecycle_status && <FilterChip label={`生命周期: ${lifecycleLabel(filters.lifecycle_status)}`} onRemove={() => setFilter('lifecycle_status', null)} />}
                {filters.usage_tag && <FilterChip label={`用途: ${usageLabel(filters.usage_tag)}`} onRemove={() => setFilter('usage_tag', null)} />}
                {filters.renewal_decision && <FilterChip label={`续费: ${renewalLabel(filters.renewal_decision)}`} onRemove={() => setFilter('renewal_decision', null)} />}
                <button type="button" className="filter-bar__clear" onClick={clearFilters}>清除全部</button>
              </div>
            ) : null}
            {!subscriptionViewBlocked && visibleRows.length !== inventoryRows.length ? <p className="inv-stats"><b>{visibleRows.length}</b> / {inventoryRows.length} 台</p> : null}
          </div>
        </div>
        {blocked ?? (workspace === 'workbench' ? (
          visibleRows.length === 0 ? <p className="inv-empty"><strong>{listEmptyMessage.title}</strong>{listEmptyMessage.detail}</p> : (
            <InventoryTable groups={groupedRows} groupBy={groupBy} selectedID={selectedID} open={accordionOpen} onToggle={selectOrToggle} view={filters.view} currentInventoryHref={currentInventoryHref} subscriptionsError={state.subscriptionsError} />
          )
        ) : (
          <InventoryDirectory
            groups={groupedRows}
            groupBy={groupBy}
            rows={visibleRows}
            selectedRow={selectedRow}
            notice={inspectorNoticeText}
            evidence={subscriptionEvidence}
            emptyMessage={listEmptyMessage}
            view={filters.view}
            currentInventoryHref={currentInventoryHref}
            subscriptionsError={state.subscriptionsError}
            onSelect={setSelected}
          />
        ))}
      </Panel>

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
    </div>
  )
}
