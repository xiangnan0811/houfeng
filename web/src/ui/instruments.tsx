import { visualAttrs } from './visualAttrs'
import { useId, type CSSProperties, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { cx } from './tone'
import { toneStyle, type Tone } from './tone'

/* Instruments: the shared visual signature. Threshold = dashed line, gap in data = hatching, now = a ringed dot. */

const finite = (v: number | null | undefined): v is number => v != null && Number.isFinite(v)

/** Trend with threshold. Neutral below the limit, state colour above it. `values` are evenly spaced, null = no data. */
export function Spark({ values, tone = 'ok', limit, domain, height = 44, area = true, dot = true, gap, limitLabel, className }: { values: ReadonlyArray<number | null>; tone?: Tone | undefined; limit?: number | null | undefined; domain?: readonly [number, number] | undefined; height?: number; area?: boolean; dot?: boolean; /** Words for a trailing gap, e.g. 无数据 */ gap?: string | undefined; limitLabel?: ReactNode; className?: string }) {
  const id = useId()
  const known = values.filter(finite)
  if (known.length < 2) return <span className={cx('hf-spark is-empty', className)} {...visualAttrs({ height })}>无数据</span>
  const lo = domain?.[0] ?? Math.min(...known, ...(finite(limit) ? [limit] : [])), hi = domain?.[1] ?? Math.max(...known, ...(finite(limit) ? [limit] : []))
  const pad = domain ? 0 : (hi - lo || Math.abs(hi) || 1) * .14, min = lo - pad, span = hi + pad - min || 1
  const y = (v: number) => 100 - (v - min) / span * 100, last = values.length - 1 || 1, x = (i: number) => i / last * 100
  const runs: Array<Array<[number, number]>> = []
  values.forEach((v, i) => { if (!finite(v)) return; if (!i || !finite(values[i - 1])) runs.push([]); runs.at(-1)!.push([x(i), y(v)]) })
  const line = (run: Array<[number, number]>) => 'M' + run.map(p => p[0].toFixed(2) + ' ' + p[1].toFixed(2)).join('L')
  const [endX, endY] = runs.at(-1)!.at(-1)!, edge = finite(limit) ? Math.max(0, Math.min(100, y(limit))) : null
  return <span className={cx('hf-spark', className)} {...visualAttrs(toneStyle(tone, { height }))} aria-hidden="true">
    <svg viewBox="0 0 100 100" preserveAspectRatio="none">
      {edge != null ? <defs>
        <linearGradient id={id + 'l'} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="100"><stop offset={edge + '%'} stopColor="var(--tone)" /><stop offset={edge + '%'} stopColor="var(--dim)" /></linearGradient>
        <linearGradient id={id + 'f'} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="100"><stop offset={edge + '%'} stopColor="var(--tone)" stopOpacity=".28" /><stop offset={edge + '%'} stopColor="var(--tone)" stopOpacity="0" /></linearGradient>
      </defs> : area ? <defs><linearGradient id={id + 'f'} x1="0" y1="0" x2="0" y2="1"><stop stopColor="var(--tone)" stopOpacity=".2" /><stop offset="1" stopColor="var(--tone)" stopOpacity="0" /></linearGradient></defs> : null}
      {area ? runs.map((run, i) => <path key={i} d={`${line(run)}V${edge ?? 100}H${run[0]![0]}Z`} fill={`url(#${id}f)`} />) : null}
      {edge != null ? <path d={`M0 ${edge}H100`} stroke="var(--tone)" strokeDasharray="3 4" opacity=".6" vectorEffect="non-scaling-stroke" /> : null}
      {runs.map((run, i) => <path key={i} d={line(run)} fill="none" stroke={edge != null ? `url(#${id}l)` : 'var(--tone)'} strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />)}
    </svg>
    {edge != null && limitLabel ? <em {...visualAttrs({ bottom: `${100 - edge}%` })}>{limitLabel}</em> : null}
    {endX < 99.5 && gap ? <u {...visualAttrs({ left: endX + '%' })}>{gap}</u> : null}
    {dot ? <i {...visualAttrs({ left: endX + '%', top: endY + '%' })} /> : null}
  </span>
}

export type StripCell = { tone: Tone; title?: string; /** 0–1, bar height; omit for a full cell */ level?: number; empty?: boolean }
/** Evenly divided time strip: availability, density, daily cost. */
export function Strip({ cells, height = 24, className, label }: { cells: readonly StripCell[]; height?: number; className?: string; label?: string }) {
  return <span className={cx('hf-strip', className)} role={label ? 'img' : undefined} aria-label={label} {...visualAttrs({ height })}>{cells.map((cell, i) => <i key={i} title={cell.title} className={cell.empty ? 'is-empty' : undefined} {...visualAttrs(toneStyle(cell.tone, cell.level === undefined ? undefined : { height: `${Math.min(100, Math.max(6, cell.level * 100))}%` }))} />)}</span>
}

export type RulerMark = { at: number; tone?: Tone; label?: string }
/** The next N days as a ruler with ticks; marks sit on their day. */
export function Ruler({ days, marks, from = '今天', to, className }: { days: number; marks: readonly RulerMark[]; from?: ReactNode; to?: ReactNode; className?: string }) {
  const span = Math.max(days, 1)
  return <div className={cx('hf-ruler', className)} {...visualAttrs({ '--days': span } as CSSProperties)} aria-hidden="true">{marks.map((mark, i) => <i key={i} title={mark.label} {...visualAttrs(toneStyle(mark.tone ?? 'maintenance', { left: `${Math.max(0, Math.min(100, (mark.at / span) * 100))}%` }))} />)}<span>{from}</span><span>{to ?? `${days} 天`}</span></div>
}

export type DialSlot = { key: string; to: string; label: string; tone: Tone; /** 0–1; null = unknown, drawn as hatching */ reach: number | null; state?: unknown }
/** 风位盘. One sector per object, clockwise from the top; radius is its peak load. */
export function Dial({ slots, active, onActive, children, className }: { slots: readonly DialSlot[]; active?: string | null; onActive?: (key: string | null) => void; children?: ReactNode; className?: string }) {
  const id = useId(), step = 360 / Math.max(slots.length, 1), gap = Math.min(1.5, step * .06)
  const at = (deg: number, r: number) => { const a = (deg - 90) * Math.PI / 180; return `${(120 + r * Math.cos(a)).toFixed(2)} ${(120 + r * Math.sin(a)).toFixed(2)}` }
  const sector = (from: number, to: number, inner: number, outer: number) => `M${at(from, inner)}L${at(from, outer)}A${outer} ${outer} 0 ${to - from > 180 ? 1 : 0} 1 ${at(to, outer)}L${at(to, inner)}A${inner} ${inner} 0 ${to - from > 180 ? 1 : 0} 0 ${at(from, inner)}Z`
  return <div className={cx('hf-dial', className)} onPointerLeave={() => onActive?.(null)}>
    <svg viewBox="0 0 240 240" role="group" aria-label="按对象查看，方向键切换" onKeyDown={event => {
      const links = [...event.currentTarget.querySelectorAll<SVGElement>('a')], now = links.indexOf(event.target as SVGElement)
      const next = { ArrowRight: now + 1, ArrowDown: now + 1, ArrowLeft: now - 1, ArrowUp: now - 1, Home: 0, End: links.length - 1 }[event.key]
      if (next === undefined || now < 0) return
      event.preventDefault(); links[(next + links.length) % links.length]!.focus()
    }}>
      <defs><pattern id={id} width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><path d="M0 0v5" stroke="var(--t-stale)" strokeWidth="2" opacity=".6" /></pattern></defs>
      {Array.from({ length: 72 }, (_, i) => <path key={i} className="hf-dial__tick" d={`M${at(i * 5, 116)}L${at(i * 5, i % 6 ? 118 : 119.5)}`} />)}
      {slots.map((slot, i) => {
        const from = i * step + gap, to = slots.length === 1 ? 359.9 : (i + 1) * step - gap
        return <Link key={slot.key} to={slot.to} state={slot.state} tabIndex={(active ? slot.key === active : i === 0) ? 0 : -1} aria-label={slot.label} className={cx(slot.tone === 'ok' && 'is-calm', active === slot.key && 'is-active')} data-tone={slot.tone} onPointerEnter={() => onActive?.(slot.key)} onFocus={() => onActive?.(slot.key)} onBlur={() => onActive?.(null)}>
          <path className="hf-dial__slot" d={sector(from, to, 58, 112)} />
          <path className="hf-dial__reach" {...visualAttrs({ order: i })} fill={slot.reach == null ? `url(#${id})` : undefined} d={sector(from, to, 58, slot.reach == null ? 112 : 58 + 54 * Math.max(.03, Math.min(1, slot.reach)))} />
          <path fill="var(--tone)" d={sector(from, to, 52, 54.5)} />
        </Link>
      })}
      <circle cx="120" cy="120" r="85" strokeDasharray="1 4" />
    </svg>
    <div className="hf-dial__hub">{children}</div>
  </div>
}
