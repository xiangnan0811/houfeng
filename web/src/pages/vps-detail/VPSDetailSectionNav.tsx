import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Icon } from '../../ui'

const SECTIONS = [
  { id: 'vps-section-life', label: '生命线' },
  { id: 'vps-section-monitoring', label: '运行观测' },
  { id: 'vps-section-relations', label: '服务与域名' },
  { id: 'vps-section-activity', label: '最近活动' },
  { id: 'vps-section-ops', label: '订阅与续费' },
  { id: 'vps-section-identity', label: '资产信息' },
] as const

export function VPSDetailSectionNav() {
  const location = useLocation()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)

  useLayoutEffect(() => {
    const section = SECTIONS.find((item) => `#${item.id}` === location.hash)
    if (section) document.getElementById(section.id)?.scrollIntoView?.({ block: 'start', inline: 'nearest' })
  }, [location.hash, location.key])

  useEffect(() => {
    if (!open) return
    const closeAndRestoreFocus = () => {
      setOpen(false)
      queueMicrotask(() => triggerRef.current?.focus())
    }
    const onPointer = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) closeAndRestoreFocus()
    }
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.preventDefault()
      closeAndRestoreFocus()
    }
    document.addEventListener('mousedown', onPointer)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onPointer)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])

  return (
    <nav ref={rootRef} className="as-toc" aria-label="当前页分区">
      <button ref={triggerRef} type="button" className="btn sm ghost" aria-expanded={open} aria-controls="vps-detail-section-directory" onClick={() => setOpen((value) => !value)}>
        <Icon name="list" size={14} />页面目录
      </button>
      {open ? (
        <div id="vps-detail-section-directory" className="hf-menu as-toc__panel">
          {SECTIONS.map((section) => (
            <Link key={section.id} to={{ pathname: location.pathname, search: location.search, hash: `#${section.id}` }} state={location.state} onClick={() => setOpen(false)}>
              {section.label}
            </Link>
          ))}
        </div>
      ) : null}
    </nav>
  )
}
