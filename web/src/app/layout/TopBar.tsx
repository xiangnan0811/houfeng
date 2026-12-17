import { type KeyboardEvent, useEffect, useId, useRef, useState } from 'react'
import { Link, matchPath, useLocation } from 'react-router-dom'
import { GlobalSearch } from './GlobalSearch'
import { useThemeOptional, type Mode, type Preset } from '../../lib/theme-context'
import { SyncStatus, type SyncStatusProps } from './SyncStatus'
import type { User } from '../../lib/auth-client'
import {
  getRecordNotificationUnreadCount,
  RECORD_INBOX_UNREAD_INVALIDATED_EVENT,
} from '../../lib/recordInboxUnreadApi'
import { resolveMonitoringListHref } from '../../pages/monitoring/monitoringListUrl'

const PAGE_TITLES: Record<string, string> = {
  '/': '工作台',
  '/monitoring': '监控',
  '/targets': '入口探测',
  '/events': '事件流',
  '/vps': 'VPS 资产',
  '/providers': '服务商',
  '/subscriptions': '订阅',
  '/asset-decisions': '资产决策',
  '/records': '运维记录',
  '/records/compare': '横向比较',
  '/records/drafts': '记录草稿',
  '/records/trash': '回收站',
  '/records/new': '新建记录',
  '/record-inbox': '记录通知',
  '/settings': '设置',
  '/archive': '归档',
  '/command-audit': '命令审计',
}

interface TopBarProps {
  sync: SyncStatusProps
  user: User | null
  onLogout?: () => void
  onChangePassword?: () => void
}

interface TopBarBreadcrumb {
  navLabel: string
  linkTo: string
  linkLabel: string
  ariaLabel: string
  carryState?: boolean
}

// 与 router.tsx 同口径（matchPath 大小写不敏感、允许尾斜杠），只有详情类路由出面包屑；`/targets/` 等列表不出。
const VPS_CHILD_ROUTES = ['/vps/:vpsId', '/vps/:vpsId/ip-quality', '/vps/:vpsId/activity', '/vps/:vpsId/records', '/vps/:vpsId/evidence']
const MONITORING_CHILD_ROUTES = [
  '/monitoring/compare',
  '/monitoring/upgrades/:batchId',
  '/monitoring/:monitoringInstanceId',
  '/monitoring/:monitoringInstanceId/activity',
  '/monitoring/:monitoringInstanceId/records',
  '/monitoring/:monitoringInstanceId/evidence',
]
const TARGET_CHILD_ROUTES = ['/targets/:targetId', '/targets/:targetId/activity', '/targets/:targetId/records', '/targets/:targetId/evidence']
const ARCHIVE_CHILD_ROUTES = ['/archive/:vpsId']
const RECORDS_CHILD_ROUTES = [
  '/record-inbox',
  '/records/drafts',
  '/records/trash',
  '/records/new',
  '/records/compare',
  '/records/:recordId',
  '/records/:recordId/edit',
  '/records/:recordId/revisions/:revisionId',
]

function matchesRoute(patterns: readonly string[], pathname: string): boolean {
  return patterns.some((path) => matchPath({ path, end: true }, pathname) !== null)
}

function resolveBreadcrumb(pathname: string, state: unknown, recordsEnabled: boolean): TopBarBreadcrumb | null {
  if (matchesRoute(VPS_CHILD_ROUTES, pathname)) {
    return {
      navLabel: 'VPS',
      linkTo: resolveVpsInventoryHref(state),
      linkLabel: 'VPS 资产',
      ariaLabel: '返回 VPS 列表',
      carryState: true,
    }
  }
  if (matchesRoute(MONITORING_CHILD_ROUTES, pathname)) {
    return {
      navLabel: '监控',
      linkTo: resolveMonitoringListHref(state),
      linkLabel: '监控',
      ariaLabel: '返回监控实例列表',
      carryState: true,
    }
  }
  if (matchesRoute(TARGET_CHILD_ROUTES, pathname)) {
    return {
      navLabel: '入口探测',
      linkTo: resolveTargetListHref(state),
      linkLabel: '入口探测',
      ariaLabel: '返回入口探测列表',
    }
  }
  if (matchesRoute(ARCHIVE_CHILD_ROUTES, pathname)) {
    return {
      navLabel: '归档',
      linkTo: '/archive',
      linkLabel: '归档',
      ariaLabel: '返回归档列表',
    }
  }
  // 记录平台关闭时能力门已给出“返回工作台”，不再指向同样关闭的列表。
  if (recordsEnabled && matchesRoute(RECORDS_CHILD_ROUTES, pathname)) {
    return {
      navLabel: '运维记录',
      linkTo: '/records',
      linkLabel: '运维记录',
      ariaLabel: '返回运维记录列表',
    }
  }
  return null
}

export function TopBar({ sync, user, onLogout, onChangePassword }: TopBarProps) {
  const location = useLocation()
  const recordsEnabled = user?.runtime_capabilities.records === true
  const pageTitle = derivePageTitle(location.pathname)
  const breadcrumb = resolveBreadcrumb(location.pathname, location.state, recordsEnabled)
  return (
    <header className="topbar">
      {breadcrumb ? (
        <nav className="tp-vps-crumb" aria-label={breadcrumb.navLabel}>
          <Link
            className="tp-vps-crumb__link"
            to={breadcrumb.linkTo}
            {...(breadcrumb.carryState ? { state: location.state } : {})}
            aria-label={breadcrumb.ariaLabel}
          >
            {breadcrumb.linkLabel}
          </Link>
          <span className="tp-vps-crumb__sep" aria-hidden="true">/</span>
          <span className="tp-page">{pageTitle}</span>
        </nav>
      ) : (
        <span className="tp-page">{pageTitle}</span>
      )}
      <div className="tp-spacer" />
      <GlobalSearch recordsEnabled={recordsEnabled} />
      <div className="tp-divider" />
      <ThemeSwitcher />
      {recordsEnabled ? <NotificationBell /> : null}
      <SyncStatus {...sync} />
      {user && (
        <UserAvatar
          user={user}
          {...(onLogout ? { onLogout } : {})}
          {...(onChangePassword ? { onChangePassword } : {})}
        />
      )}
    </header>
  )
}

/* --- Theme Switcher --- */

// preset 为 null 的“跟随系统”只切换明暗，保留当前风格。
const THEME_OPTIONS = [
  { preset: 'houfeng', mode: 'dark', icon: '☾', label: '候风 深色' },
  { preset: 'houfeng', mode: 'light', icon: '☀', label: '候风 浅色' },
  { preset: 'precision', mode: 'dark', icon: '◆', label: '精密 深色' },
  { preset: 'precision', mode: 'light', icon: '◇', label: '精密 浅色' },
  { preset: 'observatory', mode: 'dark', icon: '▦', label: '观测台' },
  { preset: null, mode: 'system', icon: '⚙', label: '跟随系统' },
] as const satisfies ReadonlyArray<{ preset: Preset | null; mode: Mode; icon: string; label: string }>

function ThemeSwitcher() {
  const theme = useThemeOptional()
  const [open, setOpen] = useState(false)
  const menuId = `${useId()}-menu`
  const ref = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([])
  const pendingFocusIndex = useRef(0)

  useEffect(() => {
    if (!open) return
    itemRefs.current[pendingFocusIndex.current]?.focus()
  }, [open])

  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => {
      if (!(e.target instanceof Node) || !ref.current?.contains(e.target)) setOpen(false)
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])

  if (!theme) return null

  const { preset, mode, setPreset, setMode } = theme
  // 只认精确匹配：观测台 + 浅色没有对应项，此时不勾选任何项，避免误标并在激活时覆盖已保存的预设。
  const current = THEME_OPTIONS.find(
    (o) => o.mode === mode && (o.preset === null || o.preset === preset)
  )
  const triggerIcon = current?.icon ?? (mode === 'light' ? '☀' : '☾')

  function openMenu(index: number) {
    pendingFocusIndex.current = index
    setOpen(true)
  }

  function closeAndRestoreFocus() {
    setOpen(false)
    triggerRef.current?.focus()
  }

  function selectTheme(option: (typeof THEME_OPTIONS)[number]) {
    if (option.preset) setPreset(option.preset)
    setMode(option.mode)
    closeAndRestoreFocus()
  }

  function handleTriggerKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    event.preventDefault()
    openMenu(event.key === 'ArrowDown' ? 0 : THEME_OPTIONS.length - 1)
  }

  function handleItemKeyDown(
    event: KeyboardEvent<HTMLButtonElement>,
    index: number,
    option: (typeof THEME_OPTIONS)[number],
  ) {
    let nextIndex: number
    switch (event.key) {
      case 'ArrowDown':
        nextIndex = (index + 1) % THEME_OPTIONS.length
        break
      case 'ArrowUp':
        nextIndex = (index - 1 + THEME_OPTIONS.length) % THEME_OPTIONS.length
        break
      case 'Home':
        nextIndex = 0
        break
      case 'End':
        nextIndex = THEME_OPTIONS.length - 1
        break
      case 'Enter':
      case ' ':
        event.preventDefault()
        selectTheme(option)
        return
      case 'Escape':
        event.preventDefault()
        closeAndRestoreFocus()
        return
      case 'Tab':
        setOpen(false)
        return
      default:
        return
    }

    event.preventDefault()
    itemRefs.current[nextIndex]?.focus()
  }

  return (
    <div className="tp-theme" ref={ref}>
      <button
        ref={triggerRef}
        type="button"
        className="tp-icon-btn"
        aria-label="切换主题"
        aria-haspopup="menu"
        aria-controls={menuId}
        aria-expanded={open}
        onClick={() => {
          if (open) setOpen(false)
          else openMenu(0)
        }}
        onKeyDown={handleTriggerKeyDown}
      >
        {triggerIcon}
      </button>
      {open && (
        <div id={menuId} className="theme-menu open" role="menu" aria-label="主题选项">
          {THEME_OPTIONS.map((o, index) => (
            <button
              key={`${o.preset}-${o.mode}`}
              ref={(node) => {
                itemRefs.current[index] = node
              }}
              type="button"
              role="menuitemradio"
              aria-label={o.label}
              aria-checked={o === current}
              className={`tm-item${o === current ? ' active' : ''}`}
              onClick={() => selectTheme(o)}
              onKeyDown={(event) => handleItemKeyDown(event, index, o)}
            >
              <span className="tm-icon">{o.icon}</span>
              {o.label}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function NotificationBell() {
  const pathname = useLocation().pathname
  const [unreadCount, setUnreadCount] = useState<number | null | undefined>(undefined)
  const requestGeneration = useRef(0)

  useEffect(() => {
    let active = true
    const refresh = () => {
      const generation = requestGeneration.current + 1
      requestGeneration.current = generation
      getRecordNotificationUnreadCount()
        .then(({ unread_count }) => {
          if (active && requestGeneration.current === generation) setUnreadCount(unread_count)
        })
        .catch(() => {
          if (active && requestGeneration.current === generation) setUnreadCount(null)
        })
    }
    refresh()
    window.addEventListener('focus', refresh)
    window.addEventListener(RECORD_INBOX_UNREAD_INVALIDATED_EVENT, refresh)
    return () => {
      active = false
      requestGeneration.current += 1
      window.removeEventListener('focus', refresh)
      window.removeEventListener(RECORD_INBOX_UNREAD_INVALIDATED_EVENT, refresh)
    }
  }, [pathname])

  const label = unreadCount === null ? '记录通知，未读数暂不可用'
    : unreadCount === undefined ? '记录通知，正在更新未读数'
      : unreadCount > 0 ? `记录通知，${unreadCount} 条未读` : '记录通知，无未读'
  return (
    <Link
      className="tp-icon-btn tp-record-inbox"
      to="/record-inbox"
      aria-label={label}
      title={label}
    >
      <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4">
        <path d="M4 6a4 4 0 018 0c0 4 2 5 2 5H2s2-1 2-5" />
        <path d="M6.5 13a1.5 1.5 0 003 0" />
      </svg>
      {typeof unreadCount === 'number' && unreadCount > 0 ? (
        <span className="badge badge--count tp-record-inbox__badge" aria-hidden="true">
          {unreadCount > 99 ? '99+' : unreadCount}
        </span>
      ) : null}
    </Link>
  )
}

const USER_MENU_ITEM_COUNT = 2

function UserAvatar({
  user,
  onLogout,
  onChangePassword,
}: {
  user: User
  onLogout?: () => void
  onChangePassword?: () => void
}) {
  const [open, setOpen] = useState(false)
  const baseId = useId()
  const menuId = `${baseId}-menu`
  const triggerId = `${baseId}-trigger`
  const containerRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([])
  const pendingFocusIndex = useRef(0)

  useEffect(() => {
    if (!open) return
    itemRefs.current[pendingFocusIndex.current]?.focus()
  }, [open])

  useEffect(() => {
    if (!open) return
    const close = (event: MouseEvent) => {
      if (!(event.target instanceof Node) || !containerRef.current?.contains(event.target)) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])

  const display = user.display_name || user.username || ''
  const initial = display.slice(0, 1).toUpperCase() || '·'

  function openMenu(index: number) {
    pendingFocusIndex.current = index
    setOpen(true)
  }

  function closeAndRestoreFocus() {
    setOpen(false)
    triggerRef.current?.focus()
  }

  function handleTriggerKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    event.preventDefault()
    openMenu(event.key === 'ArrowDown' ? 0 : USER_MENU_ITEM_COUNT - 1)
  }

  function handleItemKeyDown(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    let nextIndex: number
    switch (event.key) {
      case 'ArrowDown':
        nextIndex = (index + 1) % USER_MENU_ITEM_COUNT
        break
      case 'ArrowUp':
        nextIndex = (index - 1 + USER_MENU_ITEM_COUNT) % USER_MENU_ITEM_COUNT
        break
      case 'Home':
        nextIndex = 0
        break
      case 'End':
        nextIndex = USER_MENU_ITEM_COUNT - 1
        break
      case 'Escape':
        event.preventDefault()
        closeAndRestoreFocus()
        return
      case 'Tab':
        setOpen(false)
        return
      default:
        return
    }

    event.preventDefault()
    itemRefs.current[nextIndex]?.focus()
  }

  function runCommand(command?: () => void, restoreTriggerFocus = false) {
    if (restoreTriggerFocus) {
      triggerRef.current?.focus()
    }
    setOpen(false)
    command?.()
  }

  return (
    <div className="tp-user" ref={containerRef}>
      <button
        ref={triggerRef}
        id={triggerId}
        type="button"
        className="tp-avatar"
        title={user.username}
        aria-label={`${user.username} 账户菜单`}
        aria-haspopup="menu"
        aria-controls={menuId}
        aria-expanded={open}
        onClick={() => {
          if (open) setOpen(false)
          else openMenu(0)
        }}
        onKeyDown={handleTriggerKeyDown}
      >
        {initial}
      </button>
      {open && (
        <div id={menuId} className="tp-user__menu" role="menu" aria-labelledby={triggerId}>
          <button
            ref={(node) => {
              itemRefs.current[0] = node
            }}
            type="button"
            className="tp-user__item"
            role="menuitem"
            onClick={() => runCommand(onChangePassword, true)}
            onKeyDown={(event) => handleItemKeyDown(event, 0)}
          >
            修改密码
          </button>
          <button
            ref={(node) => {
              itemRefs.current[1] = node
            }}
            type="button"
            className="tp-user__item tp-user__item--danger"
            role="menuitem"
            onClick={() => runCommand(onLogout, true)}
            onKeyDown={(event) => handleItemKeyDown(event, 1)}
          >
            退出登录
          </button>
        </div>
      )}
    </div>
  )
}

const VPS_INVENTORY_HREF = /^\/vps(?:\?[^#]*)?$/

function resolveVpsInventoryHref(state: unknown): string {
  if (typeof state !== 'object' || state === null || !('vpsInventoryHref' in state)) return '/vps'
  const candidate = state.vpsInventoryHref
  return typeof candidate === 'string' && VPS_INVENTORY_HREF.test(candidate) ? candidate : '/vps'
}

// TargetsPage 以 `${pathname}${search}` 写入 targetListHref；列表路由同样大小写不敏感、可带尾斜杠，统一回到规范路径。
const TARGET_LIST_HREF = /^\/targets\/?(\?[^#]*)?$/i

function resolveTargetListHref(state: unknown): string {
  if (typeof state !== 'object' || state === null || !('targetListHref' in state)) return '/targets'
  const candidate = state.targetListHref
  const match = typeof candidate === 'string' ? TARGET_LIST_HREF.exec(candidate) : null
  return match ? `/targets${match[1] ?? ''}` : '/targets'
}

function derivePageTitle(rawPathname: string): string {
  // 路由大小写不敏感且允许尾斜杠，标题按同一规范化路径判断，`/targets/` 仍是列表。
  const pathname = rawPathname.toLowerCase().replace(/\/+$/, '') || '/'
  if (PAGE_TITLES[pathname]) return PAGE_TITLES[pathname]
  if (pathname.includes('/ip-quality')) return 'IP 质量'
  if (pathname.endsWith('/activity') || pathname.includes('/activity/')) return '活动'
  if (pathname.startsWith('/monitoring/compare')) return '监控实例对比'
  if (pathname === '/monitoring/upgrades') return 'Agent 升级记录'
  if (pathname.startsWith('/monitoring/upgrades/')) return 'Agent 升级批次'
  if (/^\/(?:monitoring|vps|targets)\/[^/]+\/records(?:\/|$)/.test(pathname)) return '记录'
  if (/^\/(?:monitoring|vps|targets)\/[^/]+\/evidence(?:\/|$)/.test(pathname)) return '证据'
  if (pathname.startsWith('/evidence/')) return '证据'
  if (pathname.startsWith('/monitoring/')) return '监控实例详情'
  if (pathname.startsWith('/targets/')) return '目标详情'
  if (pathname.startsWith('/vps/')) return 'VPS 详情'
  if (pathname.startsWith('/archive/')) return '归档详情'
  if (pathname.startsWith('/command-audit')) return '命令审计'
  if (pathname.startsWith('/records/compare')) return '横向比较'
  if (pathname.startsWith('/records/')) {
    if (pathname.endsWith('/edit')) return '编辑记录'
    if (pathname.includes('/revisions/')) return '历史修订'
    return '运维记录详情'
  }
  return '候风'
}
