import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useThemeOptional, type Mode, type Preset } from '../../lib/theme-context'
import { getRecordNotificationUnreadCount, RECORD_INBOX_UNREAD_INVALIDATED_EVENT } from '../../lib/recordInboxUnreadApi'
import { Icon } from '../../ui/icon'
import { Menu } from '../../ui/controls'

// preset 为 null 的“跟随系统”只切换明暗，保留当前风格。
const THEME_OPTIONS = [
  { preset: 'houfeng', mode: 'dark', label: '候风 深色' },
  { preset: 'houfeng', mode: 'light', label: '候风 浅色' },
  { preset: 'precision', mode: 'dark', label: '精密 深色' },
  { preset: 'precision', mode: 'light', label: '精密 浅色' },
  { preset: 'observatory', mode: 'dark', label: '观测台' },
  { preset: null, mode: 'system', label: '跟随系统' },
] as const satisfies ReadonlyArray<{ preset: Preset | null; mode: Mode; label: string }>

export function ThemeSwitcher() {
  const theme = useThemeOptional()
  if (!theme) return null
  const { preset, mode, setPreset, setMode } = theme
  const item = (o: (typeof THEME_OPTIONS)[number]) => ({
    label: o.label, checked: o.mode === mode && (o.preset === null || o.preset === preset),
    onSelect: () => { if (o.preset) setPreset(o.preset); setMode(o.mode) },
  })
  return <Menu ariaLabel="切换主题" icon={mode === 'light' ? 'sun' : 'moon'} variant="ghost" align="start" groups={[{ label: '外观', items: THEME_OPTIONS.slice(0, 5).map(item) }, { items: [item(THEME_OPTIONS[5])] }]} />
}

export function NotificationBell() {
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
      className="hf-tool"
      to="/record-inbox"
      aria-label={label}
      title={label}
    >
      <Icon name="bell" size={16} />
      {typeof unreadCount === 'number' && unreadCount > 0 ? (
        <b aria-hidden="true">
          {unreadCount > 99 ? '99+' : unreadCount}
        </b>
      ) : null}
    </Link>
  )
}

