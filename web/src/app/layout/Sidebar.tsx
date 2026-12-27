import { Link, matchPath, useLocation } from 'react-router-dom'
import type { User } from '../../lib/auth-client'
import type { DashboardOverview } from '../../lib/types'
import { Icon, type IconName } from '../../ui/icon'
import { cx, toneOf, type Tone } from '../../ui/tone'
import { GlobalSearch } from './GlobalSearch'
import { NotificationBell, ThemeSwitcher } from './RailTools'
import { SyncStatus, type SyncStatusProps } from './SyncStatus'
import { UserChip } from './UserChip'

export interface SidebarProps {
  user: User
  anomalyCounts: { monitoring: number; targets: number; unobservedTargets: number; staleTargets: number }
  overview: DashboardOverview | null
  sync: SyncStatusProps
  collapsed: boolean
  onToggle: () => void
  onLogout: () => void
  onChangePassword: () => void
}
type Entry = { to: string; label: string; icon: IconName; also?: string[]; not?: string; badge?: { count: number; tone: Tone; word: string }[] }

const badgeCount = (count: number) => count > 99 ? '99+' : String(count)

/** 观测在前：每天最先看的放在最上面；资产与运维随后。底部只放全局工具。 */
export function Sidebar({ user, anomalyCounts, overview, sync, collapsed, onToggle, onLogout, onChangePassword }: SidebarProps) {
  const { pathname } = useLocation()
  const on = (path: string, end = false) => matchPath({ path, end }, pathname) != null
  const groups: Array<{ label?: string; items: Array<Entry | false> }> = [
    { items: [{ to: '/', label: '工作台', icon: 'home' }] },
    { label: '观测', items: [
      { to: '/monitoring', label: '监控', icon: 'server', not: '/monitoring/upgrades', badge: [{ count: anomalyCounts.monitoring, tone: 'alert', word: '个异常' }] },
      { to: '/targets', label: '入口探测', icon: 'target', badge: [{ count: anomalyCounts.targets, tone: 'alert', word: '个异常' }, { count: anomalyCounts.unobservedTargets, tone: 'idle', word: '个尚无观测' }, { count: anomalyCounts.staleTargets, tone: 'stale', word: '个观测过期' }] },
      { to: '/events', label: '事件', icon: 'activity' },
    ] },
    { label: '资产', items: [
      { to: '/vps', label: 'VPS', icon: 'cpu' },
      { to: '/subscriptions', label: '订阅', icon: 'card' },
      { to: '/asset-decisions', label: '资产决策', icon: 'scale' },
      { to: '/providers', label: '服务商', icon: 'cloud' },
      { to: '/archive', label: '归档', icon: 'archive' },
    ] },
    { label: '运维', items: [
      user.runtime_capabilities.records && { to: '/records', label: '运维记录', icon: 'book', also: ['/evidence', '/record-inbox'] },
      { to: '/command-audit', label: '命令审计', icon: 'terminal' },
      { to: '/monitoring/upgrades', label: 'Agent 升级', icon: 'arrowUp' },
      { to: '/settings', label: '设置', icon: 'settings' },
    ] },
  ]
  // 正在异常的对象常驻左侧，任何页面都能一步到达。
  const live = overview ? [
    ...overview.abnormal_monitoring_instances.map(m => ({ to: `/monitoring/${m.monitoring_instance_id}`, label: m.display_name, tone: toneOf(m.current_health_status) })),
    ...overview.abnormal_targets.map(t => ({ to: `/targets/${t.target_id}`, label: t.name, tone: toneOf(t.current_health_status) })),
  ].slice(0, 4) : []
  return (
    <aside className="hf-rail">
      <div className="hf-brand">
        <Link to="/" aria-label="候风 · 返回工作台"><svg width="30" height="30" viewBox="0 0 36 36" fill="none" stroke="currentColor" strokeWidth="3.1" strokeLinecap="round" aria-hidden="true"><path d="M4 13h16a5 5 0 1 0-5-5M2 19h26a5 5 0 1 0-4-8M6 25h12a4 4 0 1 1-4 4" /></svg><span>候风</span></Link>
        <button type="button" onClick={onToggle} aria-label={collapsed ? '展开侧边栏' : '折叠侧边栏'} aria-expanded={!collapsed}><Icon name={collapsed ? 'right' : 'panel'} size={15} /></button>
      </div>
      <GlobalSearch recordsEnabled={user.runtime_capabilities.records} />
      <nav className="hf-nav" aria-label="主导航">
        {groups.map((group, i) => <div key={i} role={group.label ? 'group' : undefined} aria-label={group.label}>
          {group.label ? <p aria-hidden="true">{group.label}</p> : null}
          {group.items.map(item => {
            if (!item) return null
            const active = [item.to, ...(item.also ?? [])].some(path => on(path, path === '/')) && !(item.not && on(item.not))
            const badges = item.badge?.filter(b => b.count > 0) ?? []
            const gaps = badges.filter(b => b.tone !== 'alert')
            const anomaly = badges.find(b => b.tone === 'alert')
            const gapKind = anomaly ? '' : gaps.some(b => b.tone === 'stale') ? 'stale' : gaps.length ? 'unobserved' : ''
            return <div key={item.to} className="hf-nav-row">
              <Link to={item.to} data-gap={gapKind || undefined} title={collapsed ? item.label : undefined} aria-label={[item.label, ...badges.map(b => b.count + ' ' + b.word)].join('，')} aria-current={active ? 'page' : undefined}>
                <Icon name={item.icon} size={16} /><span>{item.label}</span>
                {anomaly && <b data-tone={anomaly.tone}>{badgeCount(anomaly.count)}</b>}
              </Link>
              {gaps.map(({word, count, tone})=>{
                const label = word.slice(1)
                const view = tone === 'stale' ? 'stale' : 'unobserved'
                return <Link key={view} to={'/targets?view=' + view} className="hf-gap-link" data-tone={tone} title={label} aria-label={label+'，'+count+' '+word}>{badgeCount(count)}</Link>
              })}
            </div>
          })}
        </div>)}
        {live.length ? <div role="group" aria-label="正在异常"><p aria-hidden="true">正在异常</p>{live.map(item => <Link key={item.to} className={cx('is-live')} to={item.to} title={item.label} aria-label={item.label} aria-current={on(item.to) ? 'location' : undefined}><i data-tone={item.tone} /><span>{item.label}</span></Link>)}</div> : null}
      </nav>
      <div className="hf-foot">
        <SyncStatus {...sync} />
        <div className="hf-tools">
          <UserChip user={user} onLogout={onLogout} onChangePassword={onChangePassword} />
          {user.runtime_capabilities.records ? <NotificationBell /> : null}
          <ThemeSwitcher />
        </div>
      </div>
    </aside>
  )
}
