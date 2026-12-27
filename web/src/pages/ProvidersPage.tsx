import { visualAttrs } from '../ui/visualAttrs'
import { type CSSProperties, type FormEvent, useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { cx, Icon, Menu, Notice, PageHead, SearchField, Views } from '../ui'

import { Button, Input, Modal } from '../components/atoms'
import { PageState as PageStateView } from '../components/PageState'
import { ApiError, createProvider, listProviders, listSubscriptions, listVPSAssets, updateProvider } from '../lib/api'
import type { CreateProviderInput, ProviderRecord, SubscriptionRecord, VPSAssetRecord } from '../lib/types'
import { buildProviderInput, type ProviderFormState as FormState } from './ProvidersPageModel'
import './ProvidersPage.css'

type PageState = {
  loading: boolean
  error: string | null
  contextLoading: boolean
  contextError: string | null
  providers: ProviderRecord[]
  vps: VPSAssetRecord[]
  subscriptions: SubscriptionRecord[]
}

type ProviderQuickView = 'all' | 'with-assets' | 'multi-account' | 'missing-metadata' | 'unrated' | 'low-rating'
type MetadataIssue = 'missing_panel' | 'missing_account' | 'missing_country' | 'unrated'
type ExternalReputationKind = 'community' | 'rating' | 'benchmark'

type ProviderDirectoryRow = {
  provider: ProviderRecord
  vpsCount: number
  vps: VPSAssetRecord[]
  subscriptionCount: number
  /** 折算后的月费合计；有生效订阅但全部缺汇率时为 null。 */
  monthly: number | null
  /** 缺汇率、未计入合计的生效订阅数。 */
  unpriced: number
  priced: number
  metadataIssues: MetadataIssue[]
  hasAssets: boolean
  accounts: string[]
  accountCount: number
  externalLinks: ExternalReputationLink[]
}

type ExternalReputationLink = {
  key: string
  label: string
  ariaLabel: string
  kind: ExternalReputationKind
  description: string
  href: string
}

const INITIAL_PAGE_STATE: PageState = {
  loading: true,
  error: null,
  contextLoading: true,
  contextError: null,
  providers: [],
  vps: [],
  subscriptions: [],
}

const INITIAL_FORM: FormState = {
  name: '',
  website: '',
  panelURL: '',
  accountHint: '',
  country: '',
  rating: '',
  labels: '',
  note: '',
}

const QUICK_VIEW_OPTIONS: Array<{ value: ProviderQuickView; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'with-assets', label: '有资产' },
  { value: 'multi-account', label: '多账号' },
  { value: 'missing-metadata', label: '待补资料' },
  { value: 'unrated', label: '未评分' },
  { value: 'low-rating', label: '低评分' },
]

const EXTERNAL_REPUTATION_SOURCES: Array<{
  key: string
  label: string
  ariaLabel?: string
  kind: ExternalReputationKind
  description: string
  buildHref: (name: string) => string
}> = [
  {
    key: 'lowendtalk',
    label: 'LowEndTalk',
    ariaLabel: 'LET',
    kind: 'community',
    description: '社区讨论',
    buildHref: (name) => `https://lowendtalk.com/search?Search=${encodeURIComponent(name)}`,
  },
  {
    key: 'trustpilot',
    label: 'Trustpilot',
    ariaLabel: 'Trustpilot',
    kind: 'rating',
    description: '三方评价',
    buildHref: (name) => `https://www.trustpilot.com/search?query=${encodeURIComponent(name)}`,
  },
  {
    key: 'hostadvice',
    label: 'HostAdvice',
    ariaLabel: 'HostAdvice',
    kind: 'rating',
    description: '主机评价',
    buildHref: (name) => `https://www.hostadvice.com/search/?q=${encodeURIComponent(name)}`,
  },
  {
    key: 'vpsbenchmarks',
    label: 'VPSBenchmarks',
    ariaLabel: 'VPSBenchmarks',
    kind: 'benchmark',
    description: '性能基准',
    buildHref: (name) => `https://www.vpsbenchmarks.com/search?search=${encodeURIComponent(name)}`,
  },
]

function describeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

function providerToForm(p: ProviderRecord): FormState {
  return {
    name: p.name,
    website: p.website,
    panelURL: p.panel_url,
    accountHint: p.account_hint,
    country: p.country,
    rating: p.rating == null ? '' : String(p.rating),
    labels: p.labels.join(', '),
    note: p.note,
  }
}

function metadataIssues(provider: ProviderRecord): MetadataIssue[] {
  const issues: MetadataIssue[] = []
  if (!provider.panel_url.trim()) issues.push('missing_panel')
  if (!provider.account_hint.trim()) issues.push('missing_account')
  if (!provider.country.trim()) issues.push('missing_country')
  if (provider.rating == null) issues.push('unrated')
  return issues
}

function parseAccountHints(accountHint: string): string[] {
  return accountHint
    .split(/[\n,，;；]+/)
    .map((account) => account.trim())
    .filter(Boolean)
}

function buildExternalReputationLinks(provider: ProviderRecord): ExternalReputationLink[] {
  const providerName = provider.name.trim()
  if (!providerName) return []
  return EXTERNAL_REPUTATION_SOURCES.map((source) => ({
    key: source.key,
    label: source.label,
    ariaLabel: source.ariaLabel ?? source.label,
    kind: source.kind,
    description: source.description,
    href: source.buildHref(providerName),
  }))
}

function isLowRating(provider: ProviderRecord): boolean {
  return provider.rating != null && provider.rating <= 2
}

function buildProviderRows(
  providers: ProviderRecord[],
  vpsAssets: VPSAssetRecord[],
  subscriptions: SubscriptionRecord[],
): ProviderDirectoryRow[] {
  const vpsByID = new Map(vpsAssets.map((asset) => [asset.vps_id, asset]))
  const vpsByProvider = new Map<string, VPSAssetRecord[]>()
  const subscriptionsByProvider = new Map<string, SubscriptionRecord[]>()

  for (const asset of vpsAssets) {
    if (!asset.provider_id) continue
    const current = vpsByProvider.get(asset.provider_id) ?? []
    current.push(asset)
    vpsByProvider.set(asset.provider_id, current)
  }

  for (const subscription of subscriptions) {
    const asset = vpsByID.get(subscription.vps_id)
    if (!asset?.provider_id) continue
    const current = subscriptionsByProvider.get(asset.provider_id) ?? []
    current.push(subscription)
    subscriptionsByProvider.set(asset.provider_id, current)
  }

  return providers.map((provider) => {
    const linkedVPS = vpsByProvider.get(provider.provider_id) ?? []
    const linkedSubscriptions = subscriptionsByProvider.get(provider.provider_id) ?? []
    const accounts = parseAccountHints(provider.account_hint)
    const active = linkedSubscriptions.filter((subscription) => subscription.status === 'active')
    const priced = active.flatMap((subscription) => subscription.monthly_price_base == null ? [] : [subscription.monthly_price_base])
    return {
      provider,
      vpsCount: linkedVPS.length,
      vps: linkedVPS,
      subscriptionCount: linkedSubscriptions.length,
      monthly: active.length > 0 && priced.length === 0 ? null : priced.reduce((sum, value) => sum + value, 0),
      unpriced: active.length - priced.length,
      priced: priced.length,
      metadataIssues: metadataIssues(provider),
      hasAssets: linkedVPS.length > 0 || linkedSubscriptions.length > 0,
      accounts,
      accountCount: accounts.length,
      externalLinks: buildExternalReputationLinks(provider),
    }
  })
}

function rowMatchesSearch(row: ProviderDirectoryRow, query: string): boolean {
  if (!query) return true
  const provider = row.provider
  const haystack = [
    provider.name,
    provider.country,
    provider.account_hint,
    ...row.accounts,
    ...provider.labels,
  ]
    .join(' ')
    .toLowerCase()
  return haystack.includes(query)
}

function rowMatchesQuickView(row: ProviderDirectoryRow, quickView: ProviderQuickView): boolean {
  if (quickView === 'with-assets') return row.hasAssets
  if (quickView === 'multi-account') return row.accountCount > 1
  if (quickView === 'missing-metadata') return row.metadataIssues.length > 0
  if (quickView === 'unrated') return row.provider.rating == null
  if (quickView === 'low-rating') return isLowRating(row.provider)
  return true
}

function contextErrorMessage(vpsError: string | null, subscriptionsError: string | null): string | null {
  const parts = [
    vpsError ? `VPS 上下文不可用：${vpsError}` : null,
    subscriptionsError ? `订阅上下文不可用：${subscriptionsError}` : null,
  ].filter((part): part is string => part != null)
  return parts.length > 0 ? parts.join('；') : null
}

const ISSUE_LABELS: Record<MetadataIssue, string> = { missing_panel: '面板', missing_account: '账号', missing_country: '国家', unrated: '评分' }
const RATINGS = [1, 2, 3, 4, 5]
const swatch = (index: number) => ({ '--ink': index < 6 ? `var(--chart-${index + 1})` : 'var(--dim)' }) as CSSProperties
const money = (value: number) => value.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const share = (part: number, whole: number) => whole > 0 ? part / whole * 100 : 0

function updatedDay(value: string): string {
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return '—'
  const day = `${String(at.getMonth() + 1).padStart(2, '0')}-${String(at.getDate()).padStart(2, '0')}`
  return at.getFullYear() === new Date().getFullYear() ? day : `${at.getFullYear()}-${day}`
}

/** 两把等长的尺：上面是钱，下面是机器。连接带往下收窄，说明这家的钱花得比机器多。 */
function Balance({ rows, currency, active, onActive, onPick }: { rows: ProviderDirectoryRow[]; currency: string; active: string | null; onActive: (id: string | null) => void; onPick: (id: string) => void }) {
  const cost = rows.reduce((sum, row) => sum + (row.monthly ?? 0), 0)
  const machines = rows.reduce((sum, row) => sum + row.vpsCount, 0)
  const unpriced = rows.reduce((sum, row) => sum + row.unpriced, 0)
  const shown = rows.filter((row) => row.vpsCount > 0 || (row.monthly ?? 0) > 0)
  if (shown.length === 0 || (cost === 0 && machines === 0)) return null
  const bands: Array<{ row: ProviderDirectoryRow; index: number; top: number; bottom: number; topAt: number; bottomAt: number }> = []
  let costAt = 0, machineAt = 0
  for (const row of shown) {
    const top = share(row.monthly ?? 0, cost), bottom = share(row.vpsCount, machines)
    bands.push({ row, index: rows.indexOf(row), top, bottom, topAt: costAt, bottomAt: machineAt })
    costAt += top; machineAt += bottom
  }
  return (
    <section className="hf-panel pv-balance" aria-label="月费与机器在各服务商的分布">
      <div className="pv-balance__read">
        <span>月费</span><b>{unpriced > 0 && rows.every((row) => row.priced === 0) ? '金额待核对' : money(cost)}</b><small>{currency}{unpriced > 0 ? `，${unpriced} 笔缺汇率未计入` : ''}</small>
      </div>
      <div className="pv-balance__read is-machines"><span>机器</span><b>{machines}</b><small>台</small></div>
      <div className="pv-balance__plot" onPointerLeave={() => onActive(null)}>
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          {bands.map(({ row, index, top, bottom, topAt, bottomAt }) => (
            <path key={row.provider.provider_id} {...visualAttrs(swatch(index))} className={cx(active === row.provider.provider_id && 'is-active', active && active !== row.provider.provider_id && 'is-faint')}
              d={`M${topAt} 0H${topAt + top}C${topAt + top} 55 ${bottomAt + bottom} 45 ${bottomAt + bottom} 100H${bottomAt}C${bottomAt} 45 ${topAt} 55 ${topAt} 0Z`} />
          ))}
        </svg>
        {(['top', 'bottom'] as const).map((side) => (
          <div key={side} className={`pv-balance__bar is-${side}`}>
            {bands.map((band) => {
              const { provider, monthly, vpsCount } = band.row
              const width = band[side]
              const value = side === 'top' ? monthly == null ? '待核对' : money(monthly) : `${vpsCount} 台`
              return width > 0 ? (
                <button key={provider.provider_id} type="button" tabIndex={side === 'top' ? 0 : -1} {...visualAttrs({ ...swatch(band.index), width: `${width}%` })}
                  className={cx(width < 9 && 'is-slim', active === provider.provider_id && 'is-active', active && active !== provider.provider_id && 'is-faint')}
                  aria-label={`${provider.name}，${side === 'top' ? `月费占 ${Math.round(width)}%` : `机器占 ${Math.round(width)}%`}，${value}`}
                  title={`${provider.name}：月费 ${Math.round(band.top)}%，机器 ${Math.round(band.bottom)}%`}
                  onPointerEnter={() => onActive(provider.provider_id)} onFocus={() => onActive(provider.provider_id)} onBlur={() => onActive(null)} onClick={() => onPick(provider.provider_id)}>
                  {side === 'top' ? <span>{provider.name}</span> : null}{width > (side === 'top' ? 5 : 3) ? <em>{value}</em> : null}
                </button>
              ) : null
            })}
          </div>
        ))}
      </div>
      <ul className="pv-balance__key" aria-hidden="true">
        {bands.map(({ row, index, top }) => (
          <li key={row.provider.provider_id} className={cx(top >= 9 && 'is-roomy')} {...visualAttrs(swatch(index))}><i />{row.provider.name}</li>
        ))}
      </ul>
    </section>
  )
}

function Rating({ value }: { value: number | null }) {
  if (value == null) return <span className="pv-quiet">未评分</span>
  return <span className={cx('pv-rating', value <= 2 && 'is-low')} role="img" aria-label={`我的评分 ${value}/5`} title={`${value}/5`}>{RATINGS.map((step) => <i key={step} className={step <= value ? 'is-on' : undefined} />)}</span>
}

function ProviderForm({ id, form, onChange, onSubmit }: { id: string; form: FormState; onChange: (form: FormState) => void; onSubmit: (event: FormEvent<HTMLFormElement>) => void }) {
  const noteID = `${id}-note`
  function update<K extends keyof FormState>(key: K, value: FormState[K]) {
    onChange({ ...form, [key]: value })
  }
  const rated = form.rating.trim()
  return (
    <form id={id} className="pv-form" onSubmit={onSubmit} noValidate>
      <fieldset>
        <legend>身份</legend>
        <div className="pv-form__pair">
          <Input label="服务商名称" value={form.name} onChange={(event) => update('name', event.target.value)} required />
          <Input label="国家 / 地区" value={form.country} onChange={(event) => update('country', event.target.value)} />
        </div>
      </fieldset>
      <fieldset>
        <legend>入口</legend>
        <Input label="网站" type="url" placeholder="https://" value={form.website} onChange={(event) => update('website', event.target.value)} />
        <Input label="面板地址" type="url" placeholder="https://" value={form.panelURL} onChange={(event) => update('panelURL', event.target.value)} />
        <Input label="账号提示" hint="多个账号用逗号分隔，不要填写密码" value={form.accountHint} onChange={(event) => update('accountHint', event.target.value)} />
      </fieldset>
      <fieldset>
        <legend>复盘</legend>
        <div className="pv-form__rating" role="radiogroup" aria-label="评分 (1-5)">
          <span className="input-field__label">评分</span>
          <div>
            {RATINGS.map((step) => (
              <label key={step} className={cx(Number(rated) >= step && 'is-on', rated !== '' && Number(rated) <= 2 && 'is-low')} title={`${step} 分`}>
                <input type="radio" name={`${id}-rating`} value={step} checked={rated === String(step)} onChange={() => update('rating', String(step))} aria-label={`${step} 分`} />
              </label>
            ))}
            <output>{rated === '' ? '未评分' : `${rated} / 5`}</output>
            {rated === '' ? null : <button type="button" className="btn-text" onClick={() => update('rating', '')}>清除</button>}
          </div>
        </div>
        <Input label="标签" hint="逗号分隔" value={form.labels} onChange={(event) => update('labels', event.target.value)} />
        <div className="input-field">
          <label className="input-field__label" htmlFor={noteID}>备注</label>
          <textarea id={noteID} className="input" value={form.note} onChange={(event) => update('note', event.target.value)} rows={4} />
        </div>
      </fieldset>
    </form>
  )
}

export function ProvidersPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const [state, setState] = useState<PageState>(INITIAL_PAGE_STATE)
  const [reloadKey, setReloadKey] = useState(0)
  const [contextReloadKey, setContextReloadKey] = useState(0)
  const rawView = searchParams.get('view')
  const quickView: ProviderQuickView = QUICK_VIEW_OPTIONS.some((option) => option.value === rawView)
    ? (rawView as ProviderQuickView)
    : 'all'
  const searchQuery = searchParams.get('q') ?? ''
  const [createOpen, setCreateOpen] = useState(false)
  const [createForm, setCreateForm] = useState<FormState>(INITIAL_FORM)
  const [createSubmitting, setCreateSubmitting] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [editForm, setEditForm] = useState<FormState>(INITIAL_FORM)
  const [editSubmitting, setEditSubmitting] = useState(false)
  const [editError, setEditError] = useState<string | null>(null)
  const pendingProviderWrites = useRef<Map<string, ProviderRecord> | null>(null)

  useEffect(() => {
    let cancelled = false
    const writes = new Map<string, ProviderRecord>()
    pendingProviderWrites.current = writes

    listProviders().then((providers) => {
      if (cancelled) return
      pendingProviderWrites.current = null
      const merged = providers.map((provider) => writes.get(provider.provider_id) ?? provider)
      const existing = new Set(providers.map((provider) => provider.provider_id))
      setState((current) => ({
        ...current,
        loading: false,
        error: null,
        providers: [...Array.from(writes.values()).filter((provider) => !existing.has(provider.provider_id)), ...merged],
      }))
    }).catch((error: unknown) => {
      if (cancelled) return
      pendingProviderWrites.current = null
      setState((current) => ({ ...current, loading: false, error: describeError(error, '加载服务商失败') }))
    })
    return () => { cancelled = true }
  }, [reloadKey])

  useEffect(() => {
    let cancelled = false
    Promise.allSettled([listVPSAssets(), listSubscriptions()]).then(([vpsResult, subscriptionsResult]) => {
      if (cancelled) return
      const vpsError = vpsResult.status === 'rejected'
        ? describeError(vpsResult.reason, '加载 VPS 上下文失败')
        : null
      const subscriptionsError = subscriptionsResult.status === 'rejected'
        ? describeError(subscriptionsResult.reason, '加载订阅上下文失败')
        : null
      setState((current) => ({
        ...current,
        contextLoading: false,
        contextError: contextErrorMessage(vpsError, subscriptionsError),
        vps: vpsResult.status === 'fulfilled' ? vpsResult.value : [],
        subscriptions: subscriptionsResult.status === 'fulfilled' ? subscriptionsResult.value : [],
      }))
    })
    return () => { cancelled = true }
  }, [contextReloadKey])

  function openCreate() {
    setCreateOpen(true)
    setCreateForm(INITIAL_FORM)
    setCreateError(null)
    cancelEdit()
  }

  function closeCreate() {
    setCreateOpen(false)
    setCreateForm(INITIAL_FORM)
    setCreateError(null)
  }

  function handleCreate(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setCreateError(null)
    let input: CreateProviderInput
    try {
      input = buildProviderInput(createForm)
    } catch (err: unknown) {
      setCreateError(describeError(err, '输入无效'))
      return
    }
    setCreateSubmitting(true)
    createProvider(input)
      .then((provider) => {
        pendingProviderWrites.current?.set(provider.provider_id, provider)
        setState((current) => ({
          ...current,
          providers: [provider, ...current.providers.filter((item) => item.provider_id !== provider.provider_id)],
        }))
        closeCreate()
      })
      .catch((err: unknown) => setCreateError(describeError(err, '创建失败')))
      .finally(() => setCreateSubmitting(false))
  }

  function startEdit(provider: ProviderRecord) {
    closeCreate()
    setEditingId(provider.provider_id)
    setEditForm(providerToForm(provider))
    setEditError(null)
  }

  function cancelEdit() {
    setEditingId(null)
    setEditForm(INITIAL_FORM)
    setEditError(null)
  }

  function handleEdit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!editingId) return
    setEditError(null)
    let input: CreateProviderInput
    try {
      input = buildProviderInput(editForm)
    } catch (err: unknown) {
      setEditError(describeError(err, '输入无效'))
      return
    }
    setEditSubmitting(true)
    updateProvider(editingId, input)
      .then((provider) => {
        pendingProviderWrites.current?.set(provider.provider_id, provider)
        setState((current) => ({
          ...current,
          providers: current.providers.map((item) => item.provider_id === provider.provider_id ? provider : item),
        }))
        cancelEdit()
      })
      .catch((err: unknown) => setEditError(describeError(err, '更新失败')))
      .finally(() => setEditSubmitting(false))
  }

  function setQuickView(next: ProviderQuickView) {
    const params = new URLSearchParams(searchParams)
    if (next === 'all') params.delete('view')
    else params.set('view', next)
    setSearchParams(params, { replace: true })
  }

  function setSearchQuery(value: string) {
    const params = new URLSearchParams(searchParams)
    if (value) params.set('q', value)
    else params.delete('q')
    // Controlled search text commits synchronously so continuous typing cannot be rolled back by a router transition.
    setSearchParams(params, { replace: true, flushSync: true })
  }

  const rows = buildProviderRows(state.providers, state.vps, state.subscriptions)
  const effectiveQuickView = (state.contextLoading || state.contextError) && quickView === 'with-assets' ? 'all' : quickView
  const normalizedQuery = searchQuery.trim().toLowerCase()
  const filteredRows = rows.filter((row) =>
    rowMatchesQuickView(row, effectiveQuickView) && rowMatchesSearch(row, normalizedQuery),
  )
  const hasAssetsCount = state.contextLoading || state.contextError ? null : rows.filter((row) => row.hasAssets).length
  const multiAccountCount = rows.filter((row) => row.accountCount > 1).length
  const missingMetadataCount = rows.filter((row) => row.metadataIssues.length > 0).length
  const unratedCount = rows.filter((row) => row.provider.rating == null).length
  const lowRatingCount = rows.filter((row) => isLowRating(row.provider)).length
  const quickViewCounts: Record<ProviderQuickView, number | null> = {
    all: rows.length,
    'with-assets': hasAssetsCount,
    'multi-account': multiAccountCount,
    'missing-metadata': missingMetadataCount,
    unrated: unratedCount,
    'low-rating': lowRatingCount,
  }

  const contextReady = !state.contextLoading && state.contextError == null
  const ranked = contextReady ? [...rows].sort((a, b) => (b.monthly ?? 0) - (a.monthly ?? 0) || b.vpsCount - a.vpsCount) : rows
  const order = new Map(ranked.map((row, index) => [row.provider.provider_id, index]))
  const listed = [...filteredRows].sort((a, b) => order.get(a.provider.provider_id)! - order.get(b.provider.provider_id)!)
  const totalCost = rows.reduce((sum, row) => sum + (row.monthly ?? 0), 0)
  const currency = state.subscriptions.find((item) => item.base_currency)?.base_currency ?? ''
  const [active, setActive] = useState<string | null>(null)
  const list = useRef<HTMLUListElement>(null)
  const listable = !state.loading && !state.error && state.providers.length > 0

  function reveal(id: string) {
    const row = list.current?.querySelector<HTMLElement>(`[data-provider="${CSS.escape(id)}"] .pv-name`)
    row?.scrollIntoView({ block: 'nearest' })
    row?.focus()
  }

  return (
    <div className="hf-page pv">
      <PageHead title="服务商" actions={<Button onClick={openCreate}><Icon name="plus" size={14} />新建服务商</Button>} />

      {state.loading ? (
        <PageStateView kind="loading" title="正在加载服务商目录…" surface="empty" compact />
      ) : state.error ? (
        <PageStateView
          kind="error"
          title="加载失败"
          description={state.error}
          action={<Button size="sm" variant="secondary" onClick={() => { setState(INITIAL_PAGE_STATE); setReloadKey((key) => key + 1); setContextReloadKey((key) => key + 1) }}>重试</Button>}
          surface="empty"
          compact
        />
      ) : !listable ? (
        <PageStateView
          kind="empty"
          title="尚未记录服务商"
          description="先记录名称和面板入口，创建 VPS 时可以直接选用。"
          action={<Button size="sm" variant="secondary" onClick={openCreate}>创建第一个服务商</Button>}
          surface="empty"
          compact
        />
      ) : (
        <>
          {state.contextLoading ? (
            <div role="status">正在加载 VPS 和订阅上下文…</div>
          ) : state.contextError ? (
            <Notice tone="alert" action={<Button size="sm" variant="ghost" onClick={() => { setState((current) => ({ ...current, contextLoading: true, contextError: null })); setContextReloadKey((key) => key + 1) }}>重试</Button>}>{state.contextError}</Notice>
          ) : <Balance rows={ranked} currency={currency} active={active} onActive={setActive} onPick={reveal} />}

          <section className="hf-panel is-flush" aria-label="服务商目录">
            <div className="hf-toolbar">
              <Views
                label="服务商视图"
                value={effectiveQuickView}
                onChange={(view) => { if (contextReady || view !== 'with-assets') setQuickView(view) }}
                items={QUICK_VIEW_OPTIONS.filter((option) => contextReady || option.value !== 'with-assets').map((option) => ({ value: option.value, label: option.label, count: quickViewCounts[option.value] || (option.value === 'all' ? 0 : undefined), ...(option.value === 'low-rating' ? { tone: 'alert' as const } : {}) }))}
              />
              <span className="hf-spring" />
              <SearchField label="搜索服务商" placeholder="名称、国家、账号、标签" value={searchQuery} onChange={setSearchQuery} />
            </div>
            {listed.length === 0 ? (
              <p className="pv-empty">没有匹配的服务商<button type="button" className="btn-text" onClick={() => setSearchParams(new URLSearchParams(), { replace: true })}>清除条件</button></p>
            ) : (
              <>
                <div className="pv-row pv-row--head" aria-hidden="true"><span>服务商</span><span>机器</span><span>月费{currency ? ` ${currency}` : ''}</span><span>我的评分</span><span>备注</span><span>更新</span><span /></div>
                <ul ref={list} onPointerLeave={() => setActive(null)}>
                  {listed.map((row) => {
                    const { provider } = row
                    const id = provider.provider_id
                    const encoded = encodeURIComponent(id)
                    const website = provider.website.trim(), panelURL = provider.panel_url.trim(), note = provider.note.trim()
                    const gaps = row.metadataIssues.map((issue) => ISSUE_LABELS[issue])
                    return (
                      <li key={id} data-provider={id} {...visualAttrs(swatch(order.get(id)!))} className={cx('pv-row', active === id && 'is-active')} onPointerEnter={() => setActive(id)}>
                        <div className="pv-who">
                          <i />
                          <div>
                            <button type="button" className="pv-name" onClick={() => startEdit(provider)} aria-label={`编辑服务商 ${provider.name}`}><span>{provider.name}</span><Icon name="edit" size={13} /></button>
                            <small title={row.accounts.join('、')} aria-label={`${provider.name} 账号提示`}>{[provider.country.trim(), row.accountCount > 1 ? `${row.accountCount} 个账号` : row.accounts[0]].filter(Boolean).join('，') || '国家与账号未填'}</small>
                          </div>
                        </div>
                        <div>
                          {!contextReady ? <span className="pv-quiet">—</span> : row.vpsCount > 0 ? (
                            <Link className="pv-machines" to={`/vps?provider_id=${encoded}`} aria-label={`查看 ${provider.name} VPS`} title={row.vps.map((vps) => vps.display_name).join('、')}>
                              <span>{row.vps.slice(0, 12).map((vps) => <i key={vps.vps_id} />)}</span>{row.vpsCount} 台
                            </Link>
                          ) : <span className="pv-quiet">没有机器</span>}
                        </div>
                        <div>
                          {!contextReady ? <span className="pv-quiet">—</span> : row.subscriptionCount > 0 ? (
                            <Link className="pv-cost" to={`/subscriptions?provider_id=${encoded}&view=details`} aria-label={`查看 ${provider.name} 订阅`}>
                              <b>{row.monthly == null ? '金额待核对' : money(row.monthly)}</b>
                              <small>{row.monthly != null && totalCost > 0 ? `${Math.round(share(row.monthly, totalCost))}%，` : ''}{row.subscriptionCount} 笔订阅{row.unpriced > 0 && row.monthly != null ? `，${row.unpriced} 笔缺汇率` : ''}</small>
                            </Link>
                          ) : <span className="pv-quiet">没有订阅</span>}
                        </div>
                        <div><Rating value={provider.rating ?? null} /></div>
                        <div className="pv-note">
                          {note ? <p title={note}>{note}</p> : null}
                          {provider.labels.length > 0 ? <small>{provider.labels.join('、')}</small> : null}
                          {!note && gaps.length > 0 ? <small className="is-gap">待补{gaps.join('、')}</small> : null}
                        </div>
                        <time dateTime={provider.updated_at} title={new Date(provider.updated_at).toLocaleString('zh-CN', { hour12: false })}>{updatedDay(provider.updated_at)}</time>
                        <div className="pv-doors">
                          {website ? <a href={website} target="_blank" rel="noreferrer" aria-label={`打开官网 ${provider.name}`}>官网</a> : null}
                          {panelURL ? <a href={panelURL} target="_blank" rel="noreferrer" aria-label={`打开面板 ${provider.name}`}>面板</a> : null}
                          <Menu ariaLabel={`${provider.name} 更多`} icon="more" variant="ghost" size="sm" groups={[
                            { items: [contextReady && row.vpsCount > 0 && { label: '组合决策', icon: 'scale', to: `/asset-decisions?view=provider&renew_within_days=30&provider_id=${encoded}`, ariaLabel: `查看 ${provider.name} 服务商组合决策` }] },
                            { label: '外部口碑', items: row.externalLinks.map((link) => ({ label: link.label, icon: 'external' as const, href: link.href, hint: link.description, ariaLabel: `在 ${link.ariaLabel} 搜索 ${provider.name} 外部口碑` })) },
                          ]} />
                        </div>
                      </li>
                    )
                  })}
                </ul>
              </>
            )}
          </section>
        </>
      )}

      <Modal open={createOpen} onClose={closeCreate} title="新建服务商" ariaLabel="新建服务商表单" contentClassName="hf-sheet" footer={(
        <>{createError ? <p className="pv-form__error" role="alert">{createError}</p> : null}<Button variant="ghost" onClick={closeCreate} disabled={createSubmitting}>取消</Button><button type="submit" form="provider-create-form" className="btn md primary" disabled={createSubmitting}>{createSubmitting ? '保存中…' : '创建'}</button></>
      )}>
        <ProviderForm id="provider-create-form" form={createForm} onChange={setCreateForm} onSubmit={handleCreate} />
      </Modal>
      <Modal open={editingId != null} onClose={cancelEdit} title="编辑服务商" ariaLabel="编辑服务商表单" contentClassName="hf-sheet" footer={(
        <>{editError ? <p className="pv-form__error" role="alert">{editError}</p> : null}<Button variant="ghost" onClick={cancelEdit} disabled={editSubmitting}>取消</Button><button type="submit" form="provider-edit-form" className="btn md primary" disabled={editSubmitting}>{editSubmitting ? '保存中…' : '保存'}</button></>
      )}>
        <ProviderForm id="provider-edit-form" form={editForm} onChange={setEditForm} onSubmit={handleEdit} />
      </Modal>
    </div>
  )
}
