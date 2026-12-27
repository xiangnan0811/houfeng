import {
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
} from 'react'
import { createPortal } from 'react-dom'
import { Link, useNavigate } from 'react-router-dom'
import { Icon, type IconName } from '../../ui/icon'

import type { AssetSearchOutcome, SearchResult } from './globalAssetSearch'

type ResultGroup = {
  kind: SearchResult['kind']
  label: string
  results: SearchResult[]
}

type SearchSession = {
  generation: number
  submittedQuery: string | null
  resultQuery: string | null
  assetMatches: SearchResult[]
  recordMatches: SearchResult[]
  assetError: string | null
  recordError: string | null
  assetPending: boolean
  recordPending: boolean
  focusIndex: number
}

/**
 * Records get their own quota rather than sharing the asset cap: they are ranked
 * by the server, and a query matching many assets should not push every record
 * out of the palette.
 */
const RECORD_RESULTS = 4

/** Fixed copy. Raw source errors stay off the palette. */
const ASSET_SEARCH_UNAVAILABLE = '资产搜索暂不可用'
const RECORD_SEARCH_UNAVAILABLE = '运维记录搜索暂不可用'

const SEARCH_GROUP_LABELS: Record<SearchResult['kind'], string> = {
  vps: 'VPS',
  monitoring_instance: '监控实例',
  target: '入口探测',
  provider: '服务商',
  subscription: '订阅',
  record: '运维记录',
}

const SEARCH_GROUP_ORDER: SearchResult['kind'][] = ['vps', 'monitoring_instance', 'target', 'provider', 'subscription', 'record']

const QUICK_NAV_ITEMS: ReadonlyArray<{ to: string; label: string; icon: IconName; requiresRecords?: boolean }> = [
  { to: '/', label: '工作台', icon: 'home' },
  { to: '/monitoring', label: '监控', icon: 'server' },
  { to: '/targets', label: '入口探测', icon: 'target' },
  { to: '/events', label: '事件', icon: 'activity' },
  { to: '/vps', label: 'VPS', icon: 'cpu' },
  { to: '/subscriptions', label: '订阅', icon: 'card' },
  { to: '/asset-decisions', label: '资产决策', icon: 'scale' },
  { to: '/providers', label: '服务商', icon: 'cloud' },
  { to: '/records', label: '运维记录', icon: 'book', requiresRecords: true },
  { to: '/settings', label: '设置', icon: 'settings' },
]
const KIND_ICON: Record<SearchResult['kind'], IconName> = { vps: 'cpu', monitoring_instance: 'server', target: 'target', provider: 'cloud', subscription: 'card', record: 'book' }

// 快捷键提示按平台显示；两种组合键都由下方 keydown 处理。
const SEARCH_SHORTCUT_LABEL =
  typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent) ? '⌘K' : 'Ctrl K'

function emptySession(
  generation: number,
  submittedQuery: string | null,
  pending: { asset: boolean; record: boolean } = { asset: false, record: false },
): SearchSession {
  return {
    generation,
    submittedQuery,
    resultQuery: null,
    assetMatches: [],
    recordMatches: [],
    assetError: null,
    recordError: null,
    assetPending: pending.asset,
    recordPending: pending.record,
    focusIndex: -1,
  }
}

/** Results are visible only for the query that was submitted and is still in the field. */
function resultsFor(session: SearchSession, rawQuery: string, recordsEnabled: boolean): SearchResult[] {
  const trimmed = rawQuery.trim()
  if (session.submittedQuery !== trimmed || session.resultQuery !== trimmed) return []
  const combined = [...session.assetMatches, ...(recordsEnabled ? session.recordMatches : [])]
  return recordsEnabled ? combined : combined.filter((result) => result.kind !== 'record')
}

/** Global command search with ⌘K / Ctrl+K shortcut. */
export function GlobalSearch({ recordsEnabled = true }: { recordsEnabled?: boolean }) {
  const navigate = useNavigate()
  const baseId = useId()
  const listboxId = `${baseId}-listbox`
  const helpId = `${baseId}-help`
  const statusId = `${baseId}-status`
  const loadingId = `${baseId}-loading`
  const assetErrorId = `${baseId}-asset-error`
  const recordErrorId = `${baseId}-record-error`

  const generationRef = useRef(0)
  const submittedRef = useRef<string | null>(null)
  const queryRef = useRef('')
  const mountedRef = useRef(true)
  const recordsEnabledRef = useRef(recordsEnabled)
  const [query, setQuery] = useState('')
  const [search, setSearch] = useState<SearchSession>(() => emptySession(0, null))
  const [open, setOpen] = useState(false)
  const openRef = useRef(false)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const previousFocusRef = useRef<HTMLElement | null>(null)
  const typingTimer = useRef(0)

  function cancelPendingSearch() {
    if (typingTimer.current) {
      window.clearTimeout(typingTimer.current)
      typingTimer.current = 0
    }
  }

  // 卸载只作废世代并取消防抖计时器。结果属于已卸下的实例，不能再落地。
  useLayoutEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      cancelPendingSearch()
      generationRef.current += 1
    }
  }, [])

  // 能力切换在绘制前清掉上一轮结果与待执行搜索。在途响应的世代已经对不上。
  useLayoutEffect(() => {
    if (recordsEnabledRef.current === recordsEnabled) return
    recordsEnabledRef.current = recordsEnabled
    cancelPendingSearch()
    generationRef.current += 1
    submittedRef.current = null
    setSearch(emptySession(generationRef.current, null))
  }, [recordsEnabled])

  function closePalette(restoreFocus = false) {
    cancelPendingSearch()
    const wasOpen = openRef.current
    openRef.current = false
    setOpen(false)
    if (!wasOpen) return
    const returnTarget = previousFocusRef.current
    previousFocusRef.current = null
    if (!restoreFocus) return
    const target = returnTarget?.isConnected ? returnTarget : triggerRef.current
    target?.focus({ preventScroll: true })
  }

  const dismiss = useEffectEvent(() => closePalette(false))
  useEffect(() => {
    if (!open) return
    inputRef.current?.focus({ preventScroll: true })
    const close = (e: MouseEvent) => {
      if (!containerRef.current?.contains(e.target as Node)) dismiss()
    }
    document.addEventListener('pointerdown', close)
    return () => document.removeEventListener('pointerdown', close)
  }, [open])

  const session = search

  function discardInFlight() {
    cancelPendingSearch()
    generationRef.current += 1
    submittedRef.current = null
    setSearch(emptySession(generationRef.current, null))
  }

  function commitSource(
    source: 'asset' | 'record',
    generation: number,
    searched: string,
    matches: SearchResult[],
    error: string | null,
  ) {
    if (!mountedRef.current || generationRef.current !== generation) return
    if (submittedRef.current !== searched || queryRef.current.trim() !== searched) return
    setSearch((prev) => {
      if (!mountedRef.current || generationRef.current !== generation || prev.generation !== generation) return prev
      if (submittedRef.current !== searched || queryRef.current.trim() !== searched) return prev
      const next: SearchSession = {
        ...prev,
        resultQuery: searched,
        ...(source === 'asset'
          ? { assetMatches: matches, assetError: error, assetPending: false }
          : { recordMatches: matches, recordError: error, recordPending: false }),
      }
      const count = resultsFor(next, searched, recordsEnabledRef.current).length
      const focusStillValid = prev.focusIndex >= 0 && prev.focusIndex < count
      next.focusIndex = count === 0 ? -1 : focusStillValid ? prev.focusIndex : 0
      return next
    })
  }

  // 动态 import 可以在换代、改词、卸载或关掉记录能力之后才返回。
  // 对不上就不要再发源请求；已经发出的请求仍由 commitSource 丢掉晚到结果。
  function sourceRequestReady(generation: number, searched: string, records: boolean) {
    if (!mountedRef.current || generationRef.current !== generation) return false
    if (submittedRef.current !== searched || queryRef.current.trim() !== searched) return false
    return !records || recordsEnabledRef.current
  }

  async function runAssetSearch(generation: number, searched: string) {
    let matches: SearchResult[] = []
    let error: string | null = null
    try {
      const module = await import('./globalAssetSearch')
      if (!sourceRequestReady(generation, searched, false)) return
      const outcome: AssetSearchOutcome = await module.searchAssets(searched.toLowerCase())
      matches = outcome.matches
      error = outcome.error ? ASSET_SEARCH_UNAVAILABLE : null
    } catch {
      matches = []
      error = ASSET_SEARCH_UNAVAILABLE
    }
    commitSource('asset', generation, searched, matches, error)
  }

  async function runRecordSearch(generation: number, searched: string) {
    let matches: SearchResult[] = []
    let error: string | null = null
    try {
      // The records transport is reached only through this dynamic import, which
      // keeps it out of the eager shell bundle. Closed records capability must
      // not import or fetch that module.
      const module = await import('../../pages/records/globalRecordSearch')
      if (!sourceRequestReady(generation, searched, true)) return
      const outcome = await module.searchRecordsForGlobalSearch(searched, RECORD_RESULTS)
      matches = outcome.matches.map((hit) => ({ kind: 'record' as const, ...hit }))
      error = outcome.error ? RECORD_SEARCH_UNAVAILABLE : null
    } catch {
      matches = []
      error = RECORD_SEARCH_UNAVAILABLE
    }
    commitSource('record', generation, searched, matches, error)
  }

  function openPalette() {
    if (openRef.current) return
    cancelPendingSearch()
    const active = document.activeElement
    previousFocusRef.current = active instanceof HTMLElement && active !== document.body ? active : null
    openRef.current = true
    const searched = queryRef.current.trim()
    if (searched && submittedRef.current !== searched) {
      submitSearch()
      return
    }
    if (recordsEnabledRef.current && searched && submittedRef.current === searched) {
      // Reopening can follow a trash operation elsewhere in the same shell.
      // Retire old requests and hide record rows before showing the palette.
      const generation = ++generationRef.current
      const restartAsset = search.assetPending
      setSearch((prev) => ({
        ...prev,
        generation,
        recordMatches: [],
        recordError: null,
        recordPending: true,
        focusIndex: prev.assetMatches.length > 0 ? 0 : -1,
      }))
      if (restartAsset) void runAssetSearch(generation, searched)
      void runRecordSearch(generation, searched)
    }
    setOpen(true)
  }

  const onKeyDown = useEffectEvent((e: globalThis.KeyboardEvent) => {
    // 已被处理的按键（输入框自身的 Escape、弹窗）和模态弹窗内的快捷键不归搜索。
    if (e.defaultPrevented) return
    const inDialog = e.target instanceof Element && e.target.closest('[aria-modal="true"]')
    if (inDialog && !containerRef.current?.contains(inDialog)) return
    const mod = e.metaKey || e.ctrlKey
    if (mod && !e.altKey && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      if (openRef.current) {
        closePalette(true)
      } else {
        openPalette()
      }
      return
    }
    if (e.key === 'Escape' && openRef.current) {
      e.preventDefault()
      closePalette(true)
    }
  })

  useEffect(() => {
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [])

  function handleSearch(e: FormEvent) {
    e.preventDefault()
    submitSearch()
  }

  function submitSearch() {
    cancelPendingSearch()
    const typed = queryRef.current.trim()
    const generation = ++generationRef.current
    submittedRef.current = typed
    const records = recordsEnabledRef.current
    setSearch(emptySession(generation, typed, {
      asset: typed.length > 0,
      record: typed.length > 0 && records,
    }))
    openRef.current = true
    setOpen(true)
    if (!typed) return
    void runAssetSearch(generation, typed)
    if (records) void runRecordSearch(generation, typed)
  }

  function clearSearch() {
    queryRef.current = ''
    setQuery('')
    discardInFlight()
    closePalette(false)
  }

  function resetInput() {
    queryRef.current = ''
    setQuery('')
    discardInFlight()
    inputRef.current?.focus({ preventScroll: true })
  }

  // 面板的 mousedown 阻止了指针移走焦点；导航后把焦点交给主内容，窄屏展开的搜索框才会收回、不再盖住目标页顶栏。
  function handOffFocusToDestination() {
    const main = document.getElementById('main-content')
    if (main) {
      main.focus({ preventScroll: true })
      return
    }
    const active = document.activeElement
    if (active instanceof HTMLElement && containerRef.current?.contains(active)) active.blur()
  }

  function activate(result: SearchResult) {
    clearSearch()
    navigate(result.to)
    handOffFocusToDestination()
  }

  function handleDestinationClick(event: ReactMouseEvent<HTMLAnchorElement>) {
    // 修饰键点击保留浏览器的新标签页/新窗口语义：不清空搜索，也不搬动焦点。
    if (event.button !== 0 || event.metaKey || event.altKey || event.ctrlKey || event.shiftKey) return
    clearSearch()
    handOffFocusToDestination()
  }

  const trimmed = query.trim()
  const aligned = session.submittedQuery === trimmed
  const loading = aligned && (session.assetPending || (recordsEnabled && session.recordPending))
  const assetError = aligned ? session.assetError : null
  const recordError = aligned && recordsEnabled ? session.recordError : null
  const displayedResults = resultsFor(session, query, recordsEnabled)
  const showNoMatches = aligned
    && session.resultQuery === trimmed
    && trimmed !== ''
    && !loading
    && !assetError
    && !recordError
    && displayedResults.length === 0
  const showCapabilities = trimmed === ''
  const showEmptySubmitted = showCapabilities && session.submittedQuery === ''

  function handleKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'Escape') {
      if (openRef.current) {
        e.preventDefault()
        closePalette(true)
      }
      return
    }

    if (!openRef.current) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        openPalette()
      }
      return
    }

    if (displayedResults.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setSearch((prev) => {
          const count = resultsFor(prev, queryRef.current, recordsEnabledRef.current).length
          if (count === 0 || prev.focusIndex < 0) return prev
          return { ...prev, focusIndex: (prev.focusIndex + 1) % count }
        })
      } else if (e.key === 'ArrowUp') {
        e.preventDefault()
        setSearch((prev) => {
          const count = resultsFor(prev, queryRef.current, recordsEnabledRef.current).length
          if (count === 0 || prev.focusIndex < 0) return prev
          return { ...prev, focusIndex: (prev.focusIndex - 1 + count) % count }
        })
      } else if (e.key === 'Enter' && !e.nativeEvent.isComposing && session.focusIndex >= 0) {
        const focusedResult = displayedResults[session.focusIndex]
        if (focusedResult) {
          e.preventDefault()
          activate(focusedResult)
        }
      }
    }
  }

  function handleDialogKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== 'Tab') return
    const container = containerRef.current
    if (!container) return
    const focusables = [...container.querySelectorAll<HTMLElement>(
      'input:not([disabled]), button:not([disabled]), a[href]:not([tabindex="-1"])',
    )]
    if (focusables.length === 0) return
    const first = focusables[0]!
    const last = focusables[focusables.length - 1]!
    const active = document.activeElement
    if (e.shiftKey) {
      if (active === first || !container.contains(active)) {
        e.preventDefault()
        last.focus()
      }
      return
    }
    if (active === last || !container.contains(active)) {
      e.preventDefault()
      first.focus()
    }
  }

  function handleQueryChange(value: string) {
    if (value === queryRef.current) return
    queryRef.current = value
    setQuery(value)
    discardInFlight()
    if (value.trim()) {
      typingTimer.current = window.setTimeout(() => {
        typingTimer.current = 0
        if (!mountedRef.current || !openRef.current) return
        submitSearch()
      }, 160)
    }
  }

  const groups = groupResults(displayedResults)
  const hasOptions = open && displayedResults.length > 0
  const activeOptionId = hasOptions && session.focusIndex >= 0 && displayedResults[session.focusIndex]
    ? `${baseId}-option-${session.focusIndex}`
    : undefined

  useEffect(() => {
    if (!activeOptionId) return
    document.getElementById(activeOptionId)?.scrollIntoView?.({ block: 'nearest' })
  }, [activeOptionId])

  let describedBy: string | undefined
  if (open) {
    const describedIds: string[] = []
    if (showCapabilities) describedIds.push(helpId)
    if (loading) describedIds.push(loadingId)
    if (assetError) describedIds.push(assetErrorId)
    if (recordError) describedIds.push(recordErrorId)
    if (showEmptySubmitted || showNoMatches) describedIds.push(statusId)
    if (describedIds.length > 0) describedBy = describedIds.join(' ')
  }

  const quick = QUICK_NAV_ITEMS.filter((item) => !item.requiresRecords || recordsEnabled)
  return (
    <>
      <button ref={triggerRef} type="button" className="hf-find" aria-label="全局搜索" aria-keyshortcuts="Control+K Meta+K" onClick={() => openPalette()} onKeyDown={event=>{if(event.key==='ArrowDown'||event.key==='ArrowUp'){event.preventDefault();openPalette()}}}>
        <Icon name="search" size={15} /><span>搜索</span><kbd aria-hidden="true">{SEARCH_SHORTCUT_LABEL}</kbd>
      </button>
      {open && createPortal(
        <div className="hf-palette" onMouseDown={(e) => { if (e.target === e.currentTarget) { e.preventDefault(); closePalette(false) } }}>
          <div className="hf-palette__box" ref={containerRef} role="dialog" aria-modal="true" aria-label="搜索面板" onBlur={event=>{if(event.relatedTarget instanceof Node && !event.currentTarget.contains(event.relatedTarget)) closePalette()}} onKeyDown={handleDialogKeyDown}>
            <form className="hf-palette__field" onSubmit={handleSearch} role="search">
              <Icon name="search" size={18} />
              <input
                ref={inputRef} id={`${baseId}-input`} type="search" autoComplete="off"
                placeholder={recordsEnabled ? '主机、IP、服务商、订阅或记录' : '主机、IP、服务商或订阅'}
                value={query} onChange={(e) => handleQueryChange(e.target.value)} onKeyDown={handleKeyDown}
                aria-label="全局搜索" role="combobox" aria-expanded={hasOptions} aria-haspopup="listbox" aria-autocomplete="list"
                aria-controls={hasOptions ? listboxId : undefined} aria-activedescendant={activeOptionId} aria-describedby={describedBy}
              />
              {query ? (
                <button type="button" className="hf-palette__clear" aria-label="清除搜索" onClick={resetInput}>
                  <Icon name="x" size={14} />
                </button>
              ) : null}
              <kbd>Esc</kbd>
            </form>
            <div className="hf-palette__list">
              {loading ? <p id={loadingId} role="status" aria-live="polite">正在搜索…</p> : null}
              {assetError ? <p id={assetErrorId} role="alert">{assetError}</p> : null}
              {recordError ? <p id={recordErrorId} role="alert">{recordError}</p> : null}
              {trimmed && !aligned ? <p role="status">按 Enter 搜索</p> : null}
              {showNoMatches ? <p id={statusId} role="status">没有匹配“{trimmed}”的对象或记录</p> : null}
              {showCapabilities ? (
                <nav aria-label="快捷导航">
                  <p id={helpId} className="hf-palette__head">
                    <span>前往</span>
                    <small>{recordsEnabled ? '支持 VPS · 监控 · 探测 · 服务商 · 订阅 · 记录' : '支持 VPS · 监控 · 探测 · 服务商 · 订阅'}</small>
                  </p>
                  {showEmptySubmitted ? <p id={statusId} role="status">请输入搜索关键词</p> : null}
                  <div className="hf-palette__grid">
                    {quick.map((item) => <Link key={item.to} to={item.to} onClick={handleDestinationClick}><Icon name={item.icon} size={16} />{item.label}</Link>)}
                  </div>
                </nav>
              ) : null}
              {hasOptions ? (
                <>
                  <span className="visually-hidden" role="status" aria-live="polite">找到 {displayedResults.length} 个结果</span>
                  <div id={listboxId} role="listbox" aria-label="搜索结果">
                    {groups.map((group) => {
                      const groupId = `${baseId}-group-${group.kind}`
                      return (
                        <div key={group.kind} role="group" aria-labelledby={groupId}>
                          <p id={groupId}>{group.label}</p>
                          {group.results.map((result) => {
                            const index = displayedResults.indexOf(result)
                            const isFocused = index === session.focusIndex
                            return (
                              <Link key={`${result.kind}-${result.id}`} id={`${baseId}-option-${index}`} to={result.to} role="option" aria-selected={isFocused} tabIndex={-1}
                                className={isFocused ? 'is-focused' : undefined} onClick={handleDestinationClick}
                                onMouseEnter={() => setSearch((prev) => prev.focusIndex === index ? prev : { ...prev, focusIndex: index })}>
                                <Icon name={KIND_ICON[result.kind]} size={16} />{result.label}{result.hint ? <small>{result.hint}</small> : null}
                              </Link>
                            )
                          })}
                        </div>
                      )
                    })}
                  </div>
                </>
              ) : null}
            </div>
          </div>
        </div>, document.body)}
    </>
  )
}

function groupResults(results: SearchResult[]): ResultGroup[] {
  return SEARCH_GROUP_ORDER.map((kind) => ({
    kind,
    label: SEARCH_GROUP_LABELS[kind],
    results: results.filter((result) => result.kind === kind),
  })).filter((group) => group.results.length > 0)
}
