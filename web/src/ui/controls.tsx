import { visualAttrs } from './visualAttrs'
import { useContext, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import { cx, toneStyle, toneVar, HeadSlot, type Tone } from './tone'
import { Icon, type IconName } from './icon'

/* ---- Tone: the only bridge from product state to colour ---- */
const toneIcon: Record<Tone, IconName> = { ok: 'ok', notice: 'info', alert: 'alert', critical: 'critical', stale: 'clock', maintenance: 'wrench', idle: 'pause' }

/** State in words. `mark` = icon for places where the state is the message, dot elsewhere. */
export function State({ tone, children, mark = 'dot', className }: { tone: Tone; children: ReactNode; mark?: 'dot' | 'icon' | 'none'; className?: string }) {
  return <span className={cx('hf-state', tone === 'ok' && 'is-ok', className)} data-tone={tone}>{mark === 'icon' ? <Icon name={toneIcon[tone]} size={14} /> : mark === 'dot' ? <i /> : null}{children}</span>
}

/* ---- Page header: portalled into the single sticky bar of the shell ---- */
export function PageHead({ title, meta, actions, children }: { title: ReactNode; meta?: ReactNode; actions?: ReactNode; children?: ReactNode }) {
  const slot = useContext(HeadSlot)
  const heading = <><div className="hf-head__title"><h1>{title}</h1>{meta ? <div className="hf-head__meta">{meta}</div> : null}</div>{children}{actions ? <div className="hf-head__actions">{actions}</div> : null}</>
  return slot ? createPortal(heading, slot) : <header className="hf-head">{heading}</header>
}

/* ---- Panel ---- */
export function Panel({ title, count, meta, action, children, className, flush, ...rest }: { title?: ReactNode; count?: ReactNode; meta?: ReactNode; action?: ReactNode; children?: ReactNode; className?: string; /** Body reaches the panel edge; rows bring their own padding. */ flush?: boolean; id?: string; 'aria-label'?: string }) {
  const id = useId()
  return <section className={cx('hf-panel', flush && 'is-flush', className)} {...(title ? { 'aria-labelledby': id } : {})} {...rest}>
    {title ? <header className="hf-panel__head"><h2 id={id}>{title}{count != null ? <span className="hf-count">{count}</span> : null}</h2>{meta ? <div className="hf-panel__meta">{meta}</div> : null}{action ? <div className="hf-panel__action">{action}</div> : null}</header> : null}
    {children}
  </section>
}
export function MoreLink({ to, children, state }: { to: string; children: ReactNode; state?: unknown }) { return <Link className="hf-more" to={to} state={state}>{children}<Icon name="arrowRight" size={13} /></Link> }

/* ---- Figures ---- */
export function Readout({ value, unit, tone, size = 'm', className }: { value: ReactNode; unit?: ReactNode; tone?: Tone | undefined; size?: 's' | 'm' | 'l'; className?: string }) {
  return <span className={cx('hf-readout', `is-${size}`, className)} {...visualAttrs(tone ? { color: toneVar(tone) } : undefined)}>{value}{unit ? <small>{unit}</small> : null}</span>
}
/** Segmented gauge. Neutral until a tone is given, so the breached reading carries the row. */
export function Meter({ value, max = 100, tone, limit }: { value: number | null | undefined; max?: number; tone?: Tone | undefined; limit?: number | undefined }) {
  const known = value != null && Number.isFinite(value)
  return <span className={cx('hf-meter', !known && 'is-unknown')} {...visualAttrs(tone ? toneStyle(tone) : undefined)} aria-hidden="true"><i {...visualAttrs({ width: known ? `${Math.max(1, Math.min(100, value / max * 100))}%` : 0 })} />{limit != null ? <b {...visualAttrs({ left: `${limit / max * 100}%` })} /> : null}</span>
}
export type Fact = { label: ReactNode; value: ReactNode; wide?: boolean } | null | false | undefined | '' | 0 | 0n
export function Facts({ items, columns, className }: { items: Fact[]; columns?: number; className?: string }) {
  return <dl className={cx('hf-facts', className)} {...visualAttrs(columns ? { '--cols': columns } as CSSProperties : undefined)}>{items.map((item, i) => item ? <div key={i} className={item.wide ? 'is-wide' : undefined}><dt>{item.label}</dt><dd>{item.value}</dd></div> : null)}</dl>
}

/* ---- Timeline spine ---- */
export function Spine({ children, className }: { children: ReactNode; className?: string }) { return <ol className={cx('hf-spine', className)}>{children}</ol> }
export function SpineItem({ time, tone = 'idle', solid, children, to, state, trail }: { time: ReactNode; tone?: Tone; solid?: boolean; children: ReactNode; to?: string | undefined; state?: unknown; trail?: ReactNode }) {
  const body = <><time>{time}</time><i className={solid ? 'is-solid' : undefined} /><span className="hf-spine__body">{children}</span>{trail ? <span className="hf-spine__trail">{trail}</span> : null}{to ? <Icon name="right" size={14} /> : null}</>
  return <li data-tone={tone}>{to ? <Link to={to} state={state}>{body}</Link> : <div>{body}</div>}</li>
}

/* ---- Menu: grouped commands in a popover, arrow keys included ---- */
export type MenuItem = { label: ReactNode; ariaLabel?: string; onSelect?: () => void; to?: string; /** Leaves the product, opens in a new tab */ href?: string; state?: unknown; icon?: IconName; danger?: boolean; disabled?: boolean; hint?: ReactNode; checked?: boolean }
export type MenuGroup = { label?: string; items: Array<MenuItem | null | false | undefined> }
export function Menu({ label, icon, groups, variant = 'secondary', size = 'md', align = 'end', ariaLabel, caret = true, disabled }: { label?: ReactNode; icon?: IconName; groups: MenuGroup[]; variant?: 'primary' | 'secondary' | 'ghost'; size?: 'sm' | 'md'; align?: 'start' | 'end'; ariaLabel?: string; caret?: boolean; disabled?: boolean }) {
  const [open, setOpen] = useState(false)
  const [place, setPlace] = useState<CSSProperties>({})
  const id = useId(), trigger = useRef<HTMLButtonElement>(null), panel = useRef<HTMLDivElement>(null), edge = useRef<'first' | 'last'>('first')
  const visibleGroups = groups
    .map(group => ({ ...group, items: group.items.filter((item): item is MenuItem => Boolean(item)) }))
    .filter(group => group.items.length > 0)
  useLayoutEffect(() => {
    if (!open || !trigger.current || !panel.current) return
    const box = trigger.current.getBoundingClientRect(), menu = panel.current.getBoundingClientRect()
    const maxH = Math.max(120, innerHeight - 16)
    const height = Math.min(menu.height, maxH)
    const spaceBelow = innerHeight - box.bottom - 14
    const spaceAbove = box.top - 14
    const below = spaceBelow >= height || spaceBelow >= spaceAbove
    const top = below ? Math.min(box.bottom + 6, innerHeight - height - 8) : Math.max(8, box.top - 6 - height)
    const availH = below ? Math.max(120, innerHeight - top - 8) : Math.max(120, box.top - 14)
    setPlace({ top: Math.max(8, top), left: Math.max(8, Math.min(innerWidth - menu.width - 8, align === 'end' ? box.right - menu.width : box.left)), maxHeight: Math.min(maxH, availH) })
    const items = [...panel.current.querySelectorAll<HTMLElement>('[role^=menuitem]:not([aria-disabled=true])')]
    ;(edge.current === 'last' ? items.at(-1) : items[0])?.focus({ preventScroll: true })
  }, [open, align])
  useEffect(() => {
    if (!open) return
    const outside = (event: Event) => { if (!panel.current?.contains(event.target as Node) && !trigger.current?.contains(event.target as Node)) setOpen(false) }
    const gone = () => setOpen(false)
    document.addEventListener('mousedown', outside); addEventListener('resize', gone); document.addEventListener('scroll', outside, true)
    return () => { document.removeEventListener('mousedown', outside); removeEventListener('resize', gone); document.removeEventListener('scroll', outside, true) }
  }, [open])
  const close = () => { trigger.current?.focus({ preventScroll: true }); setOpen(false) }
  function keys(event: KeyboardEvent) {
    const items = [...panel.current!.querySelectorAll<HTMLElement>('[role^=menuitem]:not([aria-disabled=true])')], at = items.indexOf(document.activeElement as HTMLElement)
    if (event.key === 'Tab') return setOpen(false)
    if ((event.key === 'Enter' || event.key === ' ') && event.target instanceof HTMLButtonElement) {
      event.preventDefault()
      event.target.click()
      return
    }
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); return close() }
    const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: items.length - 1 }[event.key]
    if (next === undefined || items.length === 0) return
    event.preventDefault(); items[(next + items.length) % items.length]?.focus()
  }
  return <>
    <button ref={trigger} type="button" className={cx('btn', size, variant, !label && 'is-icon')} aria-haspopup="menu" aria-expanded={open} aria-controls={open ? id : undefined} aria-label={ariaLabel} disabled={disabled} onClick={() => { edge.current = 'first'; setOpen(value => !value) }} onKeyDown={event => { if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); edge.current = event.key === 'ArrowUp' ? 'last' : 'first'; setOpen(true) } }}>
      {icon ? <Icon name={icon} size={15} /> : null}{label}{caret && label ? <Icon name="down" size={12} /> : null}
    </button>
    {open ? createPortal(<div ref={panel} id={id} className="hf-menu" role="menu" aria-label={ariaLabel ?? (typeof label === 'string' ? label : undefined)} {...visualAttrs(place)} onKeyDown={keys}>
      {visibleGroups.map((group, g) => <div key={g} role="group" aria-label={group.label}>{group.label ? <p>{group.label}</p> : null}{group.items.map((item, i) => {
        const inner = <>{item.icon ? <Icon name={item.icon} size={15} /> : item.checked !== undefined ? <Icon name="check" size={14} className={item.checked ? undefined : 'is-off'} /> : null}<span>{item.label}</span>{item.hint ? <small>{item.hint}</small> : null}</>
        const props = { className: item.danger ? 'is-danger' : undefined, tabIndex: -1, 'aria-label': item.ariaLabel }
        if (item.href && !item.disabled) return <a key={i} role="menuitem" href={item.href} target="_blank" rel="noreferrer" {...props} onClick={() => setOpen(false)}>{inner}</a>
        return item.to && !item.disabled ? <Link key={i} role="menuitem" to={item.to} state={item.state} {...props} onClick={() => setOpen(false)}>{inner}</Link>
          : <button key={i} type="button" role={item.checked === undefined ? 'menuitem' : 'menuitemradio'} aria-checked={item.checked} aria-disabled={item.disabled || undefined} {...props} onClick={() => { if (item.disabled) return; close(); item.onSelect?.() }}>{inner}</button>
      })}</div>)}
    </div>, document.body) : null}
  </>
}

/** Search field that sits in a toolbar. */
export function SearchField({ value, onChange, placeholder, label, className, onSubmit }: { value: string; onChange: (value: string) => void; placeholder?: string; label: string; className?: string; onSubmit?: () => void }) {
  return <label className={cx('hf-search', className)}><Icon name="search" size={15} /><input type="search" value={value} placeholder={placeholder} aria-label={label} onChange={event => onChange(event.target.value)} onKeyDown={event => { if (event.key === 'Enter' && !event.nativeEvent.isComposing) onSubmit?.() }} />{value ? <button type="button" aria-label="清除搜索" onClick={() => onChange('')}><Icon name="x" size={12} /></button> : null}</label>
}
/** One-of-many view switch with counts. The first thing in a list toolbar. */
export function Views<V extends string>({ label, value, items, onChange }: { label: string; value: V; items: ReadonlyArray<{ value: V; label: string; count?: number | undefined; tone?: Tone | undefined }>; onChange: (next: V) => void }) {
  return <div className="hf-views" role="group" aria-label={label}>{items.map(item => <button key={item.value} type="button" aria-pressed={item.value === value} onClick={() => onChange(item.value)}>{item.tone && item.count ? <i {...visualAttrs({ background: toneVar(item.tone) })} /> : null}{item.label}{item.count != null ? <span>{item.count}</span> : null}</button>)}</div>
}
/** A single line that needs attention. Replaces coloured boxes stacked above the content. */
export function Notice({ tone = 'alert', children, action }: { tone?: Tone; children: ReactNode; action?: ReactNode }) {
  return <div className="hf-notice" role={tone === 'critical' ? 'alert' : 'status'} data-tone={tone}><Icon name={toneIcon[tone]} size={15} /><div>{children}</div>{action}</div>
}
