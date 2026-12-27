import { type FormEvent, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'

import { Icon, Notice, PageHead, Views } from '../ui'
import { Modal, TabPanel, Tabs, tabPanelId } from '../components/atoms'
import { PageState as PageStateView } from '../components/PageState'
import { FilterBar, FilterChip, FilterSearchSelect, FilterSelect } from '../components/filters'
import {
  ApiError,
  createSubscription,
  getSubscriptionOverview,
  getSubscriptionStatistics,
  listProviders,
  listSubscriptions,
  listVPSAssets,
  updateSubscription,
} from '../lib/api'
import type {
  CreateSubscriptionInput,
  ProviderRecord,
  SubscriptionListFilter,
  SubscriptionOverview,
  SubscriptionRecord,
  SubscriptionStatistics,
  VPSAssetRecord,
} from '../lib/types'
import { renewalReferenceTime } from './assetPageUtils'
import { Amount } from './subscriptions/Amount'
import { CostSummary } from './subscriptions/CostSummary'
import { ExchangeRateNoticeBody } from './subscriptions/ExchangeRateNoticeBody'
import { knownMonthlyAmount } from './subscriptions/exchangeRatePresentation'
import type { DetailsFilter, SubscriptionBreakdownKind } from './subscriptions/SpendBreakdown'
import { SubscriptionForm, SubscriptionFormFooter } from './subscriptions/SubscriptionForm'
import { buildCreateInput, type FormState, INITIAL_FORM, subToForm } from './subscriptions/subscriptionFormModel'
import { SubscriptionInsights } from './subscriptions/SubscriptionInsights'
import { SubscriptionTable } from './subscriptions/SubscriptionTable'
import { useExchangeRateRefresh } from './subscriptions/useExchangeRateRefresh'
import './subscriptions/subscriptions.css'

type PageState = {
  subscriptionsLoading: boolean
  subscriptionsError: string | null
  subscriptions: SubscriptionRecord[]
  subscriptionsFilterKey: string | null
  vpsLoading: boolean
  vpsError: string | null
  vps: VPSAssetRecord[]
  overviewLoading: boolean
  overviewError: string | null
  overview: SubscriptionOverview | null
  /** 最近一次完成的摘要读取是否失败；只在请求结束时改变，重试进行中保持原值。 */
  overviewLastReadFailed: boolean
  statisticsLoading: boolean
  statisticsError: string | null
  statistics: SubscriptionStatistics | null
}
type FilterState = {
  vps_id: string | null
  provider_id: string | null
  renew_window: string | null
  currency: string | null
  label: string | null
}
const INITIAL_PAGE: PageState = {
  subscriptionsLoading: true,
  subscriptionsError: null,
  subscriptions: [],
  subscriptionsFilterKey: null,
  vpsLoading: true,
  vpsError: null,
  vps: [],
  overviewLoading: true,
  overviewError: null,
  overview: null,
  overviewLastReadFailed: false,
  statisticsLoading: true,
  statisticsError: null,
  statistics: null,
}
function describeError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    if (err.status === 409 && err.code === 'idempotency_key_reused') {
      return '同一幂等键已用于不同的订阅内容，请重新填写后再创建'
    }
    return err.message
  }
  if (err instanceof Error) return err.message
  return fallback
}

function parseFilters(sp: URLSearchParams): FilterState {
  const rw = sp.get('renew_within_days')
  return {
    vps_id: sp.get('vps_id') || null,
    provider_id: sp.get('provider_id') || null,
    renew_window: rw && ['30', '60', '90'].includes(rw) ? rw : null,
    currency: sp.get('currency') || null,
    label: sp.get('label') || null,
  }
}

type PageView = 'details' | 'insights'

const VIEW_TABS = [
  { value: 'insights' as const, label: '成本洞察' },
  { value: 'details' as const, label: '明细' },
]

const RENEW_WINDOW_OPTIONS = [
  { value: 'all', label: '全部' },
  { value: '30', label: '30 天' },
  { value: '60', label: '60 天' },
  { value: '90', label: '90 天' },
]

const FILTER_QUERY_KEYS = ['vps_id', 'provider_id', 'renew_within_days', 'currency', 'label'] as const
const NO_FILTERS = Object.fromEntries(FILTER_QUERY_KEYS.map((key) => [key, null]))

function parseView(sp: URLSearchParams): PageView {
  return sp.get('view') === 'details' ? 'details' : 'insights'
}


function patchSearchParams(current: URLSearchParams, patch: Record<string, string | null | undefined>): URLSearchParams {
  const next = new URLSearchParams(current)
  for (const [key, value] of Object.entries(patch)) {
    if (value == null || value === '') next.delete(key)
    else next.set(key, value)
  }
  return next
}

function filtersToAPI(f: FilterState): SubscriptionListFilter {
  return {
    vps_id: f.vps_id,
    provider_id: f.provider_id,
    renew_within_days: f.renew_window ? Number.parseInt(f.renew_window, 10) : null,
    currency: f.currency,
    budget_status: null,
    label: f.label,
    sort: f.renew_window ? 'renew_at' : '', order: f.renew_window ? 'asc' : '',
  }
}

export function SubscriptionsPage() {
  const location = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const view = parseView(searchParams)
  const filters = useMemo(() => parseFilters(searchParams), [searchParams])
  const createRequested = searchParams.get('create') === '1'
  const [state, setState] = useState<PageState>(INITIAL_PAGE)
  const [subscriptionsReloadKey, setSubscriptionsReloadKey] = useState(0)
  const [vpsReloadKey, setVpsReloadKey] = useState(0)
  const [overviewReloadKey, setOverviewReloadKey] = useState(0)
  const [statisticsReloadKey, setStatisticsReloadKey] = useState(0)
  const [statsLatched, setStatsLatched] = useState(() => view === 'insights')
  const [detailsLatched, setDetailsLatched] = useState(() => view === 'details')
  if (view === 'details' && !detailsLatched) setDetailsLatched(true)
  const [providers, setProviders] = useState<ProviderRecord[] | null>(null)
  const providerRequestRef = useRef<Promise<ProviderRecord[]> | null>(null)
  if (view === 'insights' && !statsLatched) setStatsLatched(true)
  const rateRefresh = useExchangeRateRefresh(() => {
    setState((current) => ({
      ...current,
      overviewLoading: true,
      overviewError: null,
      subscriptionsLoading: true,
      subscriptionsError: null,
      ...(statsLatched ? { statisticsLoading: true, statisticsError: null } : {}),
    }))
    setOverviewReloadKey((key) => key + 1)
    setSubscriptionsReloadKey((key) => key + 1)
    if (statsLatched) setStatisticsReloadKey((key) => key + 1)
  })
  const readStatusRef = useRef(rateRefresh.readStatus)
  useLayoutEffect(() => {
    readStatusRef.current = rateRefresh.readStatus
  })
  const [createOpen, setCreateOpen] = useState(false)
  const [createForm, setCreateForm] = useState<FormState>(INITIAL_FORM)
  const [createSubmitting, setCreateSubmitting] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editForm, setEditForm] = useState<FormState>(INITIAL_FORM)
  const [editSubmitting, setEditSubmitting] = useState(false)
  const [editError, setEditError] = useState<string | null>(null)
  const [breakdownKind, setBreakdownKind] = useState<SubscriptionBreakdownKind>('subscription')
  const [labelDraft, setLabelDraft] = useState<string | null>(null)
  const [lastLocationKey, setLastLocationKey] = useState(location.key)
  if (lastLocationKey !== location.key) {
    setLastLocationKey(location.key)
    if (labelDraft !== null) setLabelDraft(null)
  }
  const [knownCurrencies, setKnownCurrencies] = useState<string[]>([])
  const settledLabel = filters.label ?? ''
  const labelInput = labelDraft ?? settledLabel
  const [now] = useState(Date.now)
  const createIdempotencyKeyRef = useRef(crypto.randomUUID())
  const viewRef = useRef(view)
  const skipDetailsScrollRestore = useRef(false)
  const pendingDetailsFocus = useRef(false)
  const scrollMemory = useRef({ details: { main: 0, list: 0 }, insights: { main: 0 } })
  const panelOpen = createOpen || createRequested
  const effectiveForm = createRequested && filters.vps_id && createForm.vpsID === ''
    ? { ...createForm, vpsID: filters.vps_id } : createForm
  const currentFilterKey = useMemo(
    () => JSON.stringify(filtersToAPI(filters)),
    [filters],
  )

  useEffect(() => {
    let cancelled = false
    const requestKey = currentFilterKey
    const requestFilters = JSON.parse(currentFilterKey) as SubscriptionListFilter
    const isUnfiltered = !requestFilters.vps_id && !requestFilters.provider_id && !requestFilters.renew_within_days && !requestFilters.currency && !requestFilters.label
    listSubscriptions(requestFilters)
      .then((subs) => {
        if (cancelled) return
        const fetchedCurrencies = subs.map((sub) => sub.currency).filter(Boolean)
        setKnownCurrencies((prev) => Array.from(new Set(
          isUnfiltered ? fetchedCurrencies : [...prev, ...fetchedCurrencies],
        )))
        setState((current) => ({
          ...current,
          subscriptionsLoading: false,
          subscriptionsError: null,
          subscriptions: subs,
          subscriptionsFilterKey: requestKey,
        }))
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          subscriptionsLoading: false,
          subscriptionsError: describeError(err, '加载订阅列表失败'),
          subscriptions: current.subscriptionsFilterKey === requestKey ? current.subscriptions : [],
          subscriptionsFilterKey: requestKey,
        }))
      })
    return () => { cancelled = true }
  }, [currentFilterKey, subscriptionsReloadKey])

  useEffect(() => {
    if (!detailsLatched) return
    let cancelled = false
    providerRequestRef.current ??= listProviders()
    providerRequestRef.current
      .then((items) => { if (!cancelled) setProviders(items) })
      .catch(() => { /* Compatibility names remain available from VPS records. */ })
    return () => { cancelled = true }
  }, [detailsLatched])

  useEffect(() => {
    let cancelled = false
    listVPSAssets()
      .then((vps) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          vpsLoading: false,
          vpsError: null,
          vps,
        }))
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          vpsLoading: false,
          vpsError: describeError(err, '加载 VPS 列表失败'),
        }))
      })
    return () => { cancelled = true }
  }, [vpsReloadKey])

  useEffect(() => {
    let cancelled = false
    getSubscriptionOverview()
      .then((overview) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          overviewLoading: false,
          overviewError: null,
          overview,
          overviewLastReadFailed: false,
        }))
        readStatusRef.current()
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          overviewLoading: false,
          overviewError: describeError(err, '加载成本概览失败'),
          overviewLastReadFailed: true,
        }))
      })
    return () => { cancelled = true }
  }, [overviewReloadKey])
  useEffect(() => {
    if (!statsLatched) return
    let cancelled = false
    getSubscriptionStatistics('year')
      .then((statistics) => {
        if (cancelled) return
        setState((current) => ({ ...current, statistics, statisticsLoading: false, statisticsError: null }))
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((current) => ({
          ...current,
          statisticsLoading: false,
          statisticsError: describeError(err, '加载年度统计失败'),
        }))
      })
    return () => { cancelled = true }
  }, [statsLatched, statisticsReloadKey])

  useEffect(() => {
    function onScroll(event: Event) {
      const target = event.target
      if (!(target instanceof HTMLElement)) return
      if (target.id === 'main-content') {
        const detailsHidden = document.getElementById(tabPanelId('subscription-view', 'details'))?.closest('[hidden]')
        const insightsHidden = document.getElementById(tabPanelId('subscription-view', 'insights'))?.closest('[hidden]')
        if (!detailsHidden) scrollMemory.current.details.main = target.scrollTop
        else if (!insightsHidden) scrollMemory.current.insights.main = target.scrollTop
        return
      }
      if (target.classList.contains('sub-table-scroll')) {
        if (target.closest('[hidden]')) return
        scrollMemory.current.details.list = target.scrollLeft
      }
    }
    document.addEventListener('scroll', onScroll, { capture: true, passive: true })
    return () => document.removeEventListener('scroll', onScroll, { capture: true })
  }, [])
  useLayoutEffect(() => {
    const previous = viewRef.current
    if (previous === view) return
    viewRef.current = view
    const main = document.getElementById('main-content')
    const list = document.querySelector('.sub-table-scroll')
    if (skipDetailsScrollRestore.current && view === 'details') {
      skipDetailsScrollRestore.current = false
      scrollMemory.current.details = { main: 0, list: 0 }
      if (main) main.scrollTop = 0
      if (list instanceof HTMLElement) list.scrollLeft = 0
      if (pendingDetailsFocus.current) {
        pendingDetailsFocus.current = false
        document.getElementById(tabPanelId('subscription-view', 'details'))?.focus()
      }
      return
    }
    const memory = view === 'details' ? scrollMemory.current.details : scrollMemory.current.insights
    if (main) main.scrollTop = memory.main
    if (view === 'details' && list instanceof HTMLElement) list.scrollLeft = scrollMemory.current.details.list
    if (pendingDetailsFocus.current && view === 'details') {
      pendingDetailsFocus.current = false
      document.getElementById(tabPanelId('subscription-view', 'details'))?.focus()
    }
  }, [view])

  useEffect(() => {
    createIdempotencyKeyRef.current = crypto.randomUUID()
  }, [createForm])

  useEffect(() => {
    if (labelDraft === null || labelDraft === settledLabel) {
      return
    }
    const targetValue = labelDraft
    const timer = window.setTimeout(() => {
      setLabelDraft(null)
      setSearchParams(
        patchSearchParams(searchParams, { label: targetValue || null }),
        { replace: true, state: location.state },
      )
    }, 200)
    return () => window.clearTimeout(timer)
  }, [labelDraft, location.state, searchParams, setSearchParams, settledLabel])

  function navigateQuery(next: URLSearchParams, replace: boolean) {
    setSearchParams(next, { replace, state: location.state })
  }
  function setFilter<K extends keyof FilterState>(key: K, val: FilterState[K]) {
    const queryKey = key === 'renew_window' ? 'renew_within_days' : key
    const patch: Record<string, string | null> = { [queryKey]: val }
    if (key !== 'label' && labelDraft !== null && labelDraft !== settledLabel) {
      patch.label = labelDraft || null
    }
    setLabelDraft(null)
    navigateQuery(patchSearchParams(searchParams, patch), true)
  }
  function handleLabelInputChange(nextValue: string) {
    setLabelDraft(nextValue)
  }
  function clearFilters() {
    setLabelDraft(null)
    const next = new URLSearchParams(searchParams)
    for (const key of FILTER_QUERY_KEYS) next.delete(key)
    navigateQuery(next, true)
  }
  function setView(nextView: PageView) {
    if (nextView === view) return
    if (nextView === 'insights') setStatsLatched(true)
    navigateQuery(patchSearchParams(searchParams, { view: nextView === 'details' ? 'details' : null }), false)
  }
  /** 从图表或队列下钻：换成对应筛选进入明细，并把焦点交给明细面板。 */
  function openDetails(filter: DetailsFilter) {
    skipDetailsScrollRestore.current = true
    pendingDetailsFocus.current = true
    scrollMemory.current.details = { main: 0, list: 0 }
    navigateQuery(patchSearchParams(searchParams, { ...NO_FILTERS, ...filter, view: 'details' }), false)
  }

  function retrySubscriptions() {
    setState((current) => ({ ...current, subscriptionsLoading: true, subscriptionsError: null }))
    setSubscriptionsReloadKey((key) => key + 1)
  }
  function retryVPS() {
    setState((current) => ({ ...current, vpsLoading: true, vpsError: null }))
    setVpsReloadKey((key) => key + 1)
  }
  function retryOverview() {
    setState((current) => ({ ...current, overviewLoading: true, overviewError: null }))
    setOverviewReloadKey((key) => key + 1)
  }
  function retryStatistics() {
    setState((current) => ({ ...current, statisticsLoading: true, statisticsError: null }))
    setStatisticsReloadKey((key) => key + 1)
  }
  function reloadWorkbench() {
    retrySubscriptions()
    retryOverview()
    retryStatistics()
  }

  function openCreate() {
    setCreateOpen(true); setCreateForm({ ...INITIAL_FORM, vpsID: filters.vps_id ?? '' })
    setCreateError(null); setEditingId(null); setEditError(null)
  }
  const resetCreate = useCallback(() => {
    setCreateOpen(false)
    setCreateForm(INITIAL_FORM)
    setCreateError(null)
    if (createRequested) {
      setSearchParams(patchSearchParams(searchParams, { create: null }), { replace: true, state: location.state })
    }
  }, [createRequested, location.state, searchParams, setSearchParams])
  const closeCreate = useCallback(() => {
    if (!createSubmitting) resetCreate()
  }, [createSubmitting, resetCreate])

  function handleCreate(e: FormEvent<HTMLFormElement>) {
    e.preventDefault(); setCreateError(null)
    let input: CreateSubscriptionInput
    try { input = buildCreateInput(effectiveForm) } catch (err: unknown) { setCreateError(describeError(err, '输入无效')); return }
    setCreateSubmitting(true)
    createSubscription(input, createIdempotencyKeyRef.current)
      .then(() => { resetCreate(); reloadWorkbench(); rateRefresh.readStatus() })
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 409 && err.code === 'idempotency_key_reused') {
          createIdempotencyKeyRef.current = crypto.randomUUID()
        }
        setCreateError(describeError(err, '创建失败'))
      })
      .finally(() => setCreateSubmitting(false))
  }

  const startEdit = useCallback((s: SubscriptionRecord) => {
    closeCreate()
    setEditingId(s.subscription_id)
    setEditForm(subToForm(s))
    setEditError(null)
  }, [closeCreate])
  function resetEdit() {
    setEditingId(null); setEditForm(INITIAL_FORM); setEditError(null)
  }
  function cancelEdit() {
    if (editSubmitting) return
    resetEdit()
  }

  function handleEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault(); if (!editingId) return; setEditError(null)
    let input: CreateSubscriptionInput
    try { input = buildCreateInput(editForm) } catch (err: unknown) { setEditError(describeError(err, '输入无效')); return }
    setEditSubmitting(true)
    updateSubscription(editingId, input)
      .then(() => { resetEdit(); reloadWorkbench(); rateRefresh.readStatus() })
      .catch((err: unknown) => setEditError(describeError(err, '更新失败')))
      .finally(() => setEditSubmitting(false))
  }

  function vpsName(id: string | null): string {
    if (!id) return ''; return state.vps.find((v) => v.vps_id === id)?.display_name ?? id
  }
  function providerName(id: string | null): string {
    if (!id) return ''
    return providers?.find((provider) => provider.provider_id === id)?.name?.trim()
      || state.vps.find((v) => v.provider_id === id)?.provider_name?.trim()
      || id
  }

  const listCurrent = state.subscriptionsFilterKey === currentFilterKey
  const visibleSubscriptions = listCurrent ? state.subscriptions : []
  const listError = listCurrent ? state.subscriptionsError : null
  const overviewReady = !state.overviewLoading && state.overviewError == null && state.overview != null
  const vpsCatalogEmpty = !state.vpsLoading && state.vpsError == null && state.vps.length === 0

  const vpsOpts = state.vps.map((v) => ({ value: v.vps_id, label: v.display_name }))
  const vpsFilterOptions = state.vps.map((asset) => ({
    value: asset.vps_id,
    label: asset.display_name,
    hint: [asset.provider_name, asset.city].filter(Boolean).join(' · '),
    keywords: [asset.vps_id, asset.provider_name, asset.city, asset.ipv4, asset.ipv6].filter(Boolean).join(' '),
  }))
  const providerFilterOptions = useMemo(() => {
    const byID = new Map<string, string>()
    for (const asset of state.vps) {
      if (!asset.provider_id) continue
      if (!byID.has(asset.provider_id)) {
        byID.set(asset.provider_id, asset.provider_name?.trim() || asset.provider_id)
      }
    }
    for (const provider of providers ?? []) {
      byID.set(provider.provider_id, provider.name.trim() || byID.get(provider.provider_id) || provider.provider_id)
    }
    if (filters.provider_id && !byID.has(filters.provider_id)) {
      byID.set(filters.provider_id, filters.provider_id)
    }
    return Array.from(byID.entries())
      .map(([value, label]) => ({ value, label }))
      .sort((a, b) => a.label.localeCompare(b.label))
  }, [state.vps, providers, filters.provider_id])
  const selectedVpsID = panelOpen ? effectiveForm.vpsID : editForm.vpsID
  if (selectedVpsID && !vpsOpts.some((option) => option.value === selectedVpsID)) {
    vpsOpts.unshift({
      value: selectedVpsID,
      label: state.vps.find((v) => v.vps_id === selectedVpsID)?.display_name ?? selectedVpsID,
    })
  }

  const hasFilters = Boolean(filters.vps_id || filters.provider_id || filters.renew_window || filters.currency || filters.label)
  const baseCurrency = state.overview?.base_currency ?? state.statistics?.base_currency ?? 'CNY'
  const availableCurrencies = Array.from(new Set([
    ...knownCurrencies,
    ...(filters.currency ? [filters.currency] : []),
  ].filter(Boolean))).sort()
  const filterChips = [
    filters.provider_id ? { key: 'provider', label: `服务商: ${providerName(filters.provider_id)}`, clear: () => setFilter('provider_id', null) } : null,
    filters.vps_id ? { key: 'vps', label: `VPS: ${vpsName(filters.vps_id)}`, clear: () => setFilter('vps_id', null) } : null,
    filters.renew_window ? { key: 'renew', label: `续费: 未来 ${filters.renew_window} 天`, clear: () => setFilter('renew_window', null) } : null,
    filters.currency ? { key: 'currency', label: `币种: ${filters.currency}`, clear: () => setFilter('currency', null) } : null,
    filters.label ? { key: 'label', label: `标签: ${filters.label}`, clear: () => setFilter('label', null) } : null,
  ].filter((chip): chip is { key: string; label: string; clear: () => void } => chip != null)

  const overview = state.overview
  // 剩余天数与 30 天计数、续费队列取同一个“今天”：优先用订阅摘要生成时刻；重新加载期间沿用上一份摘要，
  // 尚无摘要或最近一次读取失败（直到重试成功）才退回页面打开时刻。
  const referenceNow = renewalReferenceTime(overview?.snapshot_generated_at, overview != null && !state.overviewLastReadFailed, now)
  const readyOverview = overviewReady ? overview : null
  const knownAmount = knownMonthlyAmount({
    activeSubscriptionCount: readyOverview?.active_subscription_count ?? 0,
    totalMonthlyCost: readyOverview?.total_monthly_cost ?? 0,
    unknownCount: readyOverview?.current_unknown_amount_count ?? 0,
    rows: readyOverview?.vps_costs,
  })
  const currentMonthBucket = readyOverview?.snapshot_generated_at?.slice(0, 7) ?? null
  const currentMonth = state.statistics && state.statistics.base_currency === baseCurrency
    ? ((currentMonthBucket && state.statistics.cost_month_buckets.find((bucket) => bucket.bucket === currentMonthBucket))
      ?? state.statistics.cost_month_buckets.at(-1))
    : undefined
  const costRows = overview?.vps_costs ?? []
  // Typing a pending filter should not rebuild every row before the query changes.
  const table = useMemo(() => {
    if (view !== 'details' || !listCurrent || !state.subscriptions.length) return null
    const vps = new Map(state.vps.map(asset => [asset.vps_id, asset]))
    const decisions = new Map(overview?.vps_costs?.map(row => [row.vps_id, row.renewal_decision]))
    return <SubscriptionTable subscriptions={state.subscriptions} vps={vps} decisions={decisions} referenceNow={referenceNow} baseCurrency={baseCurrency} onEdit={startEdit} />
  }, [view, listCurrent, state.subscriptions, state.vps, overview?.vps_costs, referenceNow, baseCurrency, startEdit])
  const categories = Array.from(new Set(costRows.map((row) => row.cost_category).filter(Boolean))).sort()
  const rateFor = (currency: string) => costRows.find((row) => row.currency === currency && row.exchange_rate != null)?.exchange_rate ?? null
  const activeRows = visibleSubscriptions.filter((record) => record.status === 'active')
  const pricedRows = activeRows.filter((record) => record.monthly_price_base != null)
  const summary = (layout: 'stack' | 'strip') => (
    <CostSummary
      layout={layout}
      overview={readyOverview}
      knownAmount={knownAmount}
      baseCurrency={baseCurrency}
      month={state.statisticsError == null && currentMonth ? currentMonth : null}
      onSelectCost={() => {
        if (hasFilters) clearFilters()
        else setView('insights')
      }}
      onSelectRenewals={() => {
        if (view === 'details') setFilter('renew_window', '30')
        else openDetails({ renew_within_days: '30' })
      }}
    />
  )
  // 进行中、已更新、缺少或过期只在顶栏给一句状态，不推动页面；失败才占一行。
  const rateFailure = rateRefresh.notice?.tone === 'error' ? rateRefresh.notice : null
  const overviewUnavailable = state.overviewError != null && !state.overviewLoading
  const vpsUnavailable = state.vpsError && !state.vpsLoading ? (
    <Notice action={<button type="button" className="btn sm secondary" onClick={retryVPS}>重试 VPS</button>}>VPS 列表不可用：{state.vpsError}</Notice>
  ) : null

  return (
    <div className="hf-page sub-page" data-view={view}>
      <PageHead
        title="订阅"
        actions={(
          <>
            {rateRefresh.notice && !rateFailure ? <span className="sub-rate-note" role="status" title={rateRefresh.notice.text}>{rateRefresh.notice.text}</span> : null}
            <button type="button" className="btn ghost" onClick={rateRefresh.refresh} disabled={rateRefresh.refreshing}><Icon name="refresh" size={14} />{rateRefresh.buttonLabel}</button>
            <Link className="btn ghost" to="/settings?tab=subscriptions"><Icon name="settings" size={14} />订阅配置</Link>
            <button type="button" className="btn primary" onClick={openCreate}><Icon name="plus" size={14} />新建订阅</button>
          </>
        )}
      >
        <Tabs label="订阅视图" idBase="subscription-view" variant="pill" activation="manual" value={view} onChange={setView} items={VIEW_TABS} />
      </PageHead>

      {/* 三类来源各自可重试；同时出现时并成一条，不堆叠。 */}
      {rateFailure || vpsUnavailable || overviewUnavailable ? (
        <div className="sub-issues">
          {overviewUnavailable ? (
            <Notice tone="critical" action={<button type="button" className="btn sm secondary" onClick={retryOverview}>重试概览</button>}>成本概览不可用：{state.overviewError}</Notice>
          ) : null}
          {vpsUnavailable}
          {rateFailure ? (
            <ExchangeRateNoticeBody notice={rateFailure} className="hf-notice sub-rates">
              {rateRefresh.statusUnavailable ? <button type="button" className="btn sm secondary" onClick={rateRefresh.readStatus}>重试读取</button> : null}
            </ExchangeRateNoticeBody>
          ) : null}
        </div>
      ) : null}

      <div hidden={view !== 'insights'}>
        <TabPanel idBase="subscription-view" value="insights" className="sub-view">
          {statsLatched ? (
            <SubscriptionInsights
              summary={summary('stack')}
              overview={readyOverview}
              overviewLoading={state.overviewLoading}
              overviewError={state.overviewError}
              statistics={state.statistics}
              statisticsLoading={state.statisticsLoading}
              statisticsError={state.statisticsError}
              onRetryStatistics={retryStatistics}
              knownAmount={knownAmount}
              baseCurrency={baseCurrency}
              breakdownKind={breakdownKind}
              onBreakdownKindChange={setBreakdownKind}
              onOpenDetails={openDetails}
            />
          ) : null}
        </TabPanel>
      </div>

      <div hidden={view !== 'details'}>
        <TabPanel idBase="subscription-view" value="details" className="sub-view">
          {summary('strip')}
          <section className="hf-panel is-flush sub-list" aria-labelledby="subscription-table-title">
            <FilterBar className="sub-filters" hasActiveFilters={hasFilters} onClearAll={clearFilters}>
              <Views
                label="续费窗口"
                items={RENEW_WINDOW_OPTIONS}
                value={filters.renew_window ?? 'all'}
                onChange={(value) => setFilter('renew_window', value === 'all' ? null : value)}
              />
              <FilterSelect label="服务商" value={filters.provider_id} options={providerFilterOptions} onChange={(value) => setFilter('provider_id', value)} />
              <FilterSearchSelect label="VPS" value={filters.vps_id} options={vpsFilterOptions} onChange={(value) => setFilter('vps_id', value)} emptyLabel="暂无 VPS" noMatchLabel="没有匹配的 VPS" />
              <FilterSelect label="币种" value={filters.currency} options={availableCurrencies.map((currency) => ({ value: currency, label: currency }))} onChange={(value) => setFilter('currency', value)} />
              <label className={`filter-select${filters.label ? ' is-filtered' : ''}`}>
                <span className="filter-select__label">标签</span>
                <input className="sub-filters__label" aria-label="标签" placeholder="输入标签" value={labelInput} onChange={(event) => handleLabelInputChange(event.target.value)} />
              </label>
            </FilterBar>
            <div className="sub-list__bar">
              <h2 id="subscription-table-title">订阅明细</h2>
              <span className="sub-list__count">{!listCurrent ? '加载中' : listError && visibleSubscriptions.length === 0 ? '不可用' : `${visibleSubscriptions.length} 条`}</span>
              {filterChips.map((chip) => <FilterChip key={chip.key} label={chip.label} onRemove={chip.clear} />)}
              {activeRows.length > 0 ? (
                <span className="sub-list__total">
                  {pricedRows.length === 0 ? (
                    <>月成本小计 <Amount value={null} currency={baseCurrency} /></>
                  ) : (
                    <>
                      {pricedRows.length < activeRows.length ? `另有 ${activeRows.length - pricedRows.length} 项待核对 · 已知小计 ` : '月成本小计 '}
                      <Amount value={pricedRows.reduce((sum, record) => sum + (record.monthly_price_base ?? 0), 0)} currency={baseCurrency} />
                    </>
                  )}
                </span>
              ) : null}
            </div>
            {!listCurrent || (state.subscriptionsLoading && visibleSubscriptions.length === 0) ? (
              <PageStateView kind="loading" title="正在加载订阅列表…" surface="empty" compact />
            ) : listError && visibleSubscriptions.length === 0 ? (
              <PageStateView
                kind="error"
                title="订阅列表不可用"
                description={listError}
                action={<button type="button" className="btn sm secondary" onClick={retrySubscriptions}>重试</button>}
                surface="empty"
                compact
              />
            ) : visibleSubscriptions.length === 0 ? (
              <PageStateView
                kind="empty"
                title={filters.vps_id ? '当前 VPS 尚无订阅' : hasFilters ? '没有符合筛选的订阅' : '尚未记录订阅'}
                description={filters.vps_id ? '可为当前 VPS 创建订阅记录' : hasFilters ? '调整或清空筛选后再看' : '创建订阅记录以跟踪续费周期'}
                action={hasFilters && !filters.vps_id
                  ? <button type="button" className="btn sm secondary" onClick={clearFilters}>清空筛选</button>
                  : vpsCatalogEmpty
                    ? <Link className="btn sm secondary" to="/vps">先创建 VPS</Link>
                    : state.vpsError
                      ? <button type="button" className="btn sm secondary" onClick={retryVPS}>重试 VPS</button>
                      : state.vpsLoading
                        ? undefined
                        : <button type="button" className="btn sm secondary" onClick={openCreate}>创建订阅</button>}
                surface="empty"
                compact
              />
            ) : (
              <>
                {listError ? (
                  <Notice tone="critical" action={<button type="button" className="btn sm secondary" onClick={retrySubscriptions}>重试</button>}>{listError}</Notice>
                ) : null}
                {table}
              </>
            )}
          </section>
        </TabPanel>
      </div>

      <Modal
        open={panelOpen}
        onClose={closeCreate}
        title="新建订阅"
        ariaLabel="新建订阅表单"
        contentClassName="hf-sheet"
        persistent={createSubmitting}
        footer={vpsCatalogEmpty ? undefined : (
          <SubscriptionFormFooter formId="subscription-create-form" submitting={createSubmitting} submitLabel="创建订阅" submittingLabel="创建中…" error={createError} onCancel={closeCreate} />
        )}
      >
        {vpsCatalogEmpty ? (
          <PageStateView
            kind="empty"
            title="还没有可关联的 VPS"
            description="订阅账单必须归属一台 VPS。"
            action={<Link className="btn primary" to="/vps">先去创建 VPS</Link>}
            surface="empty"
            compact
          />
        ) : (
          <>
            {state.vpsLoading ? <p className="sub-form__loading" role="status">正在加载 VPS…</p> : null}
            {vpsUnavailable}
            <SubscriptionForm
              id="subscription-create-form"
              form={effectiveForm}
              vpsOptions={vpsOpts}
              vpsDisabled={state.vpsLoading || vpsOpts.length === 0}
              submitting={createSubmitting}
              baseCurrency={baseCurrency}
              rateFor={rateFor}
              categories={categories}
              onChange={setCreateForm}
              onSubmit={handleCreate}
            />
          </>
        )}
      </Modal>

      <Modal
        open={editingId != null}
        onClose={cancelEdit}
        title="编辑订阅"
        ariaLabel="编辑订阅表单"
        contentClassName="hf-sheet"
        persistent={editSubmitting}
        footer={<SubscriptionFormFooter formId="subscription-edit-form" submitting={editSubmitting} submitLabel="保存订阅" submittingLabel="保存中…" error={editError} onCancel={cancelEdit} />}
      >
        <SubscriptionForm
          id="subscription-edit-form"
          form={editForm}
          vpsOptions={vpsOpts}
          vpsLink={editForm.vpsID ? `/vps/${encodeURIComponent(editForm.vpsID)}` : null}
          submitting={editSubmitting}
          baseCurrency={baseCurrency}
          rateFor={rateFor}
          categories={categories}
          onChange={setEditForm}
          onSubmit={handleEdit}
        />
      </Modal>
    </div>
  )
}
