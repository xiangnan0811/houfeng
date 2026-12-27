import { useEffect } from 'react'
import { Link, matchPath, useLocation } from 'react-router-dom'
import type { User } from '../../lib/auth-client'
import { resolveMonitoringListHref } from '../../pages/monitoring/monitoringListUrl'
import { Icon } from '../../ui/icon'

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
  '/monitoring/upgrades',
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
  if (recordsEnabled && (matchesRoute(RECORDS_CHILD_ROUTES, pathname) || pathname.startsWith('/evidence/'))) {
    return {
      navLabel: '运维记录',
      linkTo: '/records',
      linkLabel: '运维记录',
      ariaLabel: '返回运维记录列表',
    }
  }
  return null
}

/** The single bar above the page: parent link, then whatever the page puts in with <PageHead>. */
export function TopBar({ user, slotRef }: { user: User | null; slotRef: (node: HTMLElement | null) => void }) {
  const location = useLocation()
  const title = derivePageTitle(location.pathname)
  const breadcrumb = resolveBreadcrumb(location.pathname, location.state, user?.runtime_capabilities.records === true)
  useEffect(() => { document.title = `${title} · 候风` }, [title])
  return (
    <header className="hf-head">
      {breadcrumb ? (
        <nav className="hf-crumb" aria-label={breadcrumb.navLabel}>
          <Link to={breadcrumb.linkTo} {...(breadcrumb.carryState ? { state: location.state } : {})} aria-label={breadcrumb.ariaLabel}>{breadcrumb.linkLabel}</Link>
          <Icon name="right" size={12} />
        </nav>
      ) : null}
      <div className="hf-head__slot" ref={slotRef} />
      <span className="hf-head__fallback">{title}</span>
    </header>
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
