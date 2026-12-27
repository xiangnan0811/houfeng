import { visualAttrs } from '../../ui/visualAttrs'
import { Fragment, type ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { cx, Icon } from '../../ui'

import { managementAccessForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import type { RecordStatusGroup } from '../../lib/types'
import { clockOf, fullTime, mark, shortDay, spanOf } from './recordSearchPresentation'
import { useDisplayClock } from './hooks/useDisplayClock'
import { recordTrashPagePath } from './trash/recordTrashRoutes'
import './RecordSearch.css'

/* ---- The four views of one notebook ---- */
export function RecordSectionNav() {
  const canManage = managementAccessForSession(useAuth())
  const { pathname } = useLocation()
  const items: [string, string][] = [['/records', '记录'], ['/records/drafts', '草稿'], ['/record-inbox', '协作通知']]
  if (canManage) items.push([recordTrashPagePath(), '回收站'])
  return (
    <nav className="tabs tabs--pill rs-nav" aria-label="运维记录视图">
      {items.map(([to, label]) => (
        <Link key={to} to={to} className={cx('tab', pathname === to && 'is-active')} aria-current={pathname === to ? 'page' : undefined}>{label}</Link>
      ))}
    </nav>
  )
}
export function SectionTitle({ name }: { name?: string }) {
  return <>运维记录{name ? <span className="visually-hidden"> · {name}</span> : null}</>
}

/* ---- Progress of a record: how far the ring is filled, not another pill ---- */
const PROGRESS: Record<RecordStatusGroup, number> = { pending: 0, waiting: .35, in_progress: .5, verification: .8, completed: 1, cancelled: 0 }
export function ProgressMark({ group, size = 16 }: { group?: RecordStatusGroup | undefined; size?: number }) {
  if (!group) return <span className="rs-mark is-plain" {...visualAttrs({ width: size, height: size })} aria-hidden="true"><i /></span>
  const reach = PROGRESS[group] * 25.13
  return (
    <svg className={cx('rs-mark', `is-${group}`)} viewBox="0 0 16 16" width={size} height={size} aria-hidden="true">
      <circle cx="8" cy="8" r="6.2" />
      {group === 'completed' ? <path d="m5.200 8.200 2 2 3.700-4.100" /> : group === 'cancelled' ? <path d="M5.500 5.500l5 5m0-5-5 5" />
        : reach ? <circle className="rs-mark__fill" cx="8" cy="8" r="2" pathLength="25.13" strokeDasharray={`${reach} 25.13`} transform="rotate(-90 8 8)" /> : null}
    </svg>
  )
}

/* ---- Time: a clock inside a day, a day inside a year; the full value stays in the title ---- */
export function Moment({ value, day = true }: { value: string; day?: boolean }) {
  return <time dateTime={value} title={fullTime(value)}>{day ? `${shortDay(value)} ` : ''}{clockOf(value)}</time>
}
export function Ago({ value }: { value: string }) {
  const now = useDisplayClock()
  const ms = now - Date.parse(value)
  return <time dateTime={value} title={fullTime(value)}>{Math.abs(ms) < 45_000 ? '刚刚' : `${spanOf(ms)}${ms < 0 ? '后' : '前'}`}</time>
}
export function DayHead({ label }: { label: [string, string] }) { return <h3 className="rs-day">{label[0]}<span>{label[1]}</span></h3> }

/* ---- Reading a body without opening it. Text only: links, images and raw markup never become live here ---- */
const inline = (text: string) => text.replace(/<!--[^]*?-->/g, '').replace(/!?\[([^\]\n]*)\]\([^\n)]*\)/g, '$1').replace(/(\*\*|__|~~|`)(.+?)\1/g, '$2').trim()
const BLOCK_LIMIT = 40
export function BodyPreview({ markdown, q }: { markdown: string; q?: string | undefined }) {
  const lines = markdown.replace(/<!--[^]*?-->/g, '').split('\n')
  const blocks: ReactNode[] = []
  const isRow = (line: string | undefined) => /^\s*\|.*\|\s*$/.test(line ?? '')
  for (let at = 0; at < lines.length; at++) {
    if (blocks.length >= BLOCK_LIMIT) { blocks.push(<p className="hf-dim">…</p>); break }
    const line = lines[at]!
    if (/^\s*```/.test(line)) {
      const code: string[] = []
      while (++at < lines.length && !/^\s*```/.test(lines[at]!)) code.push(lines[at]!)
      blocks.push(<pre>{code.join('\n')}</pre>)
      continue
    }
    if (isRow(line)) {
      const rows = [line]
      while (isRow(lines[at + 1])) rows.push(lines[++at]!)
      const cells = rows.filter((row) => !/^[\s|:-]+$/.test(row)).map((row) => row.trim().slice(1, -1).split('|'))
      blocks.push(<div className="rs-body__table"><table><tbody>{cells.map((row, r) => <tr key={r}>{row.map((cell, c) => r === 0 && cells.length > 1 ? <th key={c} scope="col">{inline(cell)}</th> : <td key={c}>{mark(inline(cell), q)}</td>)}</tr>)}</tbody></table></div>)
      continue
    }
    if (!line.trim()) continue
    const heading = /^\s*#{1,6}\s+(.+)/.exec(line), item = /^\s*(?:[-*+]|\d+\.)\s+(?:\[([ xX])\]\s*)?(.*)/.exec(line)
    const done = /x/i.test(item?.[1] ?? '')
    if (heading) blocks.push(<h4>{mark(inline(heading[1]!), q)}</h4>)
    else if (item) blocks.push(<p className={cx('is-item', item[1] !== undefined && 'is-task', done && 'is-done')}><i>{done ? <Icon name="check" size={10} /> : null}</i><span>{mark(inline(item[2]!), q)}</span></p>)
    else blocks.push(<p>{mark(inline(line.replace(/^\s*>\s?/, '')), q)}</p>)
  }
  return <div className="rs-body">{blocks.length ? blocks.map((block, i) => <Fragment key={i}>{block}</Fragment>) : <p className="hf-dim">尚无正文</p>}</div>
}

/** Rows keep their geometry while a request is open, so the page does not jump. */
export function RowSkeleton({ label, rows = 7 }: { label: string; rows?: number }) {
  return <div className="rs-skeleton" role="status"><span className="visually-hidden">{label}</span>{Array.from({ length: rows }, (_, i) => <div key={i} aria-hidden="true"><i /><b {...visualAttrs({ width: `${46 - i * 13 % 23}%` })} /><b {...visualAttrs({ width: `${24 - i * 7 % 11}%` })} /></div>)}</div>
}

