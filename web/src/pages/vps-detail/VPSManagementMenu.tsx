import { useEffect, useId, useRef, type RefObject } from 'react'

import type { VPSManagementController, VPSManagementPanel } from './hooks/useVPSManagementController'
import { Icon, type IconName } from '../../ui'

type Props = {
  lifecycleStatus: string
  renewalDecision?: string
  controller: VPSManagementController
  returnFocusRef?: RefObject<HTMLButtonElement | null> | undefined
  menuId?: string
}
type MenuPanel = Exclude<VPSManagementPanel, null | 'menu' | 'monitoring-instance-create'>
type MenuGroup = { label: string; items: Array<{ panel: MenuPanel; label: string; icon: IconName }> }

// 左右两列各六项，方向键左右在同一行之间移动。
const COLUMNS: MenuGroup[][] = [
  [
    { label: '业务 / 账单', items: [
      { panel: 'facts', label: '编辑事实', icon: 'edit' },
      { panel: 'decision', label: '续费决策', icon: 'scale' },
      { panel: 'subscription', label: '订阅', icon: 'card' },
      { panel: 'validity-extension', label: '延长有效期', icon: 'calendar' },
    ] },
    { label: '运行', items: [
      { panel: 'monitoring-instance-evidence', label: '监控实例', icon: 'activity' },
      { panel: 'maintenance', label: 'VPS 维护', icon: 'wrench' },
    ] },
  ],
  [
    { label: '关联', items: [
      { panel: 'services-detail', label: '服务', icon: 'server' },
      { panel: 'service', label: '新增服务', icon: 'plus' },
      { panel: 'domains-detail', label: '域名', icon: 'globe' },
      { panel: 'domain', label: '新增域名', icon: 'plus' },
    ] },
    { label: '生命周期', items: [
      { panel: 'followups', label: '跟进事项 / 迁移', icon: 'flag' },
      { panel: 'archive', label: '结束使用并归档', icon: 'archive' },
    ] },
  ],
]
const ROWS = 6

export function VPSManagementMenu({ lifecycleStatus, controller, returnFocusRef, menuId }: Props) {
  const generatedId = useId()
  const rootRef = useRef<HTMLDivElement>(null)
  const { closeMenu, menuOpen } = controller

  useEffect(() => {
    if (!menuOpen) return
    const items = () => Array.from(rootRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? [])
    items()[0]?.focus({ preventScroll: true })

    const closeAndRestoreFocus = () => {
      closeMenu()
      queueMicrotask(() => returnFocusRef?.current?.focus())
    }
    const onPointer = (event: MouseEvent) => {
      const target = event.target as Node
      if (!rootRef.current?.contains(target) && !returnFocusRef?.current?.contains(target)) closeAndRestoreFocus()
    }
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Tab') { closeMenu(); return }
      if (event.key === 'Escape') { event.preventDefault(); closeAndRestoreFocus(); return }
      const buttons = items()
      const count = buttons.length
      if (count === 0) return
      const index = Math.max(0, buttons.findIndex((button) => button === document.activeElement))
      const next = event.key === 'ArrowDown' ? index + 1
        : event.key === 'ArrowUp' ? index - 1 + count
        : event.key === 'ArrowRight' || event.key === 'ArrowLeft' ? index + ROWS
        : event.key === 'Home' ? 0
        : event.key === 'End' ? count - 1
        : null
      if (next === null) return
      event.preventDefault()
      buttons[next % count]?.focus()
    }
    document.addEventListener('mousedown', onPointer)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onPointer)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [closeMenu, menuOpen, returnFocusRef])

  if (!menuOpen) return null

  return (
    <div className="hf-menu as-menu" ref={rootRef} id={menuId ?? generatedId} role="menu" aria-label="管理">
      {lifecycleStatus === 'active' ? COLUMNS.map((groups) => (
        <div key={groups[0]!.label} role="none">
          {groups.map((group) => (
            <div key={group.label} role="group" aria-label={group.label}>
              <p aria-hidden="true">{group.label}</p>
              {group.items.map((item) => (
                <button
                  key={item.panel}
                  type="button"
                  role="menuitem"
                  tabIndex={-1}
                  className={item.panel === 'archive' ? 'is-danger' : undefined}
                  onClick={() => controller.openPanel(item.panel)}
                >
                  <Icon name={item.icon} size={15} />{item.label}
                </button>
              ))}
            </div>
          ))}
        </div>
      )) : <p>当前状态没有可执行的管理操作。</p>}
    </div>
  )
}
