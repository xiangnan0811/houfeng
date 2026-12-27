import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { Outlet } from 'react-router-dom'
import { Sidebar } from './Sidebar'
import { ChangePasswordModal } from './ChangePasswordModal'
import { TopBar } from './TopBar'
import { useAuth } from '../../lib/auth-context'
import { ApiError } from '../../lib/apiRequest'
import { useDashboardSummarySource } from '../../lib/dashboardSummary'
import { DashboardSummaryProvider } from '../../lib/dashboardSummary-context'
import type { User } from '../../lib/auth-client'
import { PRODUCT_FULL_NAME_ZH } from '../metadata'
import { buildShellSummaryModel, SHELL_SUMMARY_FRESHNESS_MS } from './shellSummaryModel'
import { Button } from '../../components/atoms/Button'
import { HeadSlot } from '../../ui/tone'

// 平板及以下宽度默认把侧栏收成图标栏，给内容让出宽度；跨过断点时回到该宽度的默认值，
// 折叠按钮仍可手动展开。≤760px 的窄栏由 CSS 固定，不受这里影响。
const COMPACT_SHELL_QUERY = '(max-width: 1100px)'

function compactShellQuery(): MediaQueryList | null {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return null
  return window.matchMedia(COMPACT_SHELL_QUERY)
}

const LazyVPSWriteRegistryProvider = lazy(async () => {
  const { VPSWriteRegistryProvider } = await import('../../lib/vpsWriteRegistry-context')
  return { default: VPSWriteRegistryProvider }
})

export function AppShell() {
  const { user, logout } = useAuth()

  useEffect(() => {
    document.title = PRODUCT_FULL_NAME_ZH
  }, [])

  if (!user) return null

  return <AuthenticatedAppShell key={user.user_id} user={user} logout={logout} />
}

type AuthenticatedAppShellProps = {
  user: User
  logout: () => Promise<void>
}

/** Shared by the sidebar and top-bar account menus; a rejected request keeps the session. */
type LogoutCommand =
  | { status: 'idle' }
  | { status: 'pending'; failures: number }
  | { status: 'error'; failures: number; message: string }

function AuthenticatedAppShell({ user, logout }: AuthenticatedAppShellProps) {
  const { status: authStatus, error: authError, retry: retrySession } = useAuth()
  const [collapsed, setCollapsed] = useState(() => compactShellQuery()?.matches ?? false)
  const [changePwOpen, setChangePwOpen] = useState(false)

  useEffect(() => {
    const query = compactShellQuery()
    if (!query) return undefined
    const onChange = (event: MediaQueryListEvent) => setCollapsed(event.matches)
    query.addEventListener('change', onChange)
    return () => query.removeEventListener('change', onChange)
  }, [])
  const { summary: dashboardSummary, loadedAt: summaryLoadedAt, retryOverview } =
    useDashboardSummarySource(user.user_id)
  const [freshnessNow, setFreshnessNow] = useState(() => Date.now())
  // 读取成功的时刻也推进 freshness 的“现在”；之后只由下方一次性到期 timeout 推进。
  const summaryNow = summaryLoadedAt ? Math.max(freshnessNow, Date.parse(summaryLoadedAt)) : freshnessNow

  const generatedAt = dashboardSummary.overview?.snapshot_generated_at
  useEffect(() => {
    if (!generatedAt || dashboardSummary.status !== 'success') return
    const generatedAtMs = Date.parse(generatedAt)
    if (!Number.isFinite(generatedAtMs)) return
    const remaining = generatedAtMs + SHELL_SUMMARY_FRESHNESS_MS - Date.now()
    if (remaining <= 0) return

    const timer = window.setTimeout(() => {
      setFreshnessNow(Date.now())
    }, remaining + 1)
    return () => window.clearTimeout(timer)
  }, [dashboardSummary.status, generatedAt])

  const [logoutCommand, setLogoutCommand] = useState<LogoutCommand>({ status: 'idle' })
  const logoutInFlightRef = useRef(false)
  const runLogout = useCallback(() => {
    if (logoutInFlightRef.current) return
    logoutInFlightRef.current = true
    // 菜单命令先把焦点交回触发按钮；失败时若焦点丢到 body，再还给发起处。
    const returnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setLogoutCommand((current) => ({ status: 'pending', failures: current.status === 'idle' ? 0 : current.failures }))
    logout().then(
      () => {
        logoutInFlightRef.current = false
        setLogoutCommand({ status: 'idle' })
      },
      (error: unknown) => {
        logoutInFlightRef.current = false
        setLogoutCommand((current) => ({
          status: 'error',
          failures: (current.status === 'idle' ? 0 : current.failures) + 1,
          message: error instanceof ApiError ? error.message : '无法连接服务',
        }))
        const active = document.activeElement
        if (returnFocus?.isConnected && (active === null || active === document.body)) returnFocus.focus()
      },
    )
  }, [logout])
  const logoutPending = logoutCommand.status === 'pending'

  const sync = buildShellSummaryModel(dashboardSummary, summaryNow)
  const anomalyCounts = sync.showAnomalyCounts && dashboardSummary.overview
    ? {
        monitoring: dashboardSummary.overview.abnormal_monitoring_instance_count,
        targets: dashboardSummary.overview.abnormal_target_count,
        unobservedTargets: dashboardSummary.overview.unobserved_target_count,
        staleTargets: dashboardSummary.overview.stale_target_count,
      }
    : { monitoring: 0, targets: 0, unobservedTargets: 0, staleTargets: 0 }

  const [slot, setSlot] = useState<HTMLElement | null>(null)

  return (
    <>
      <a className="skip-link" href="#main-content">跳到主内容</a>
      <div className={`hf-shell${collapsed ? ' is-narrow' : ''}`}>
        <Sidebar
          user={user}
          anomalyCounts={anomalyCounts}
          overview={sync.showAnomalyCounts ? dashboardSummary.overview : null}
          sync={sync}
          collapsed={collapsed}
          onToggle={() => setCollapsed((v) => !v)}
          onLogout={runLogout}
          onChangePassword={() => setChangePwOpen(true)}
        />
        <div className="hf-main">
          <TopBar user={user} slotRef={setSlot} />
          {logoutCommand.status !== 'idle' && (
            <div className="shell-cleanup-notice">
              {logoutCommand.status === 'error' ? (
                <span key={logoutCommand.failures} role="alert">
                  退出登录失败：{logoutCommand.message}。页面仍保持登录，可以重试。
                </span>
              ) : (
                <span role="status">正在退出登录…</span>
              )}
              {logoutCommand.failures > 0 && (
                <Button type="button" size="sm" aria-disabled={logoutPending} onClick={runLogout}>
                  {logoutPending ? '正在退出…' : '重试退出'}
                </Button>
              )}
            </div>
          )}
          <main className="hf-scroll" id="main-content" tabIndex={-1}>
            {authStatus === 'ready' && authError && (
              <div className="shell-cleanup-notice" role="status" aria-live="polite">
                <span>{authError}</span>
                <Button type="button" size="sm" onClick={() => { void retrySession() }}>重试同步</Button>
              </div>
            )}
            <Suspense fallback={<p role="status">正在加载页面…</p>}>
              <LazyVPSWriteRegistryProvider>
                <DashboardSummaryProvider
                  summary={dashboardSummary}
                  loadedAt={summaryLoadedAt}
                  retryOverview={retryOverview}
                >
                  <HeadSlot.Provider value={slot}>
                    <Outlet />
                  </HeadSlot.Provider>
                </DashboardSummaryProvider>
              </LazyVPSWriteRegistryProvider>
            </Suspense>
          </main>
        </div>
        {changePwOpen && <ChangePasswordModal onClose={() => setChangePwOpen(false)} />}
      </div>
    </>
  )
}
