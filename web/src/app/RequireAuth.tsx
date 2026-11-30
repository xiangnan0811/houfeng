import { Navigate, Outlet, useLocation } from 'react-router-dom'
import { PageState } from '../components/PageState'
import { useAuth } from '../lib/auth-context'
import { CapabilityReadError } from './RuntimeCapabilityGate'

export function RequireAuth() {
  const { user, loading, status, error, retry } = useAuth()
  const location = useLocation()
  // 会话读取期间不挂 shell 与页面模块，但必须可见，不能留白屏。
  if (loading || status === 'loading') {
    return <PageState kind="loading" eyebrow="会话" title="正在确认登录状态…" />
  }
  if (status === 'error') return <CapabilityReadError message={error} onRetry={retry} />
  if (!user) {
    const next = encodeURIComponent(location.pathname + location.search)
    return <Navigate to={`/login?next=${next}`} replace />
  }
  return <Outlet />
}
