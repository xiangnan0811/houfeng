import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo } from 'react'

import type { TargetRecord } from '../../lib/types'
import { LATENCY_BANDS, latencyTone, median, useWidth } from './latency'
import { isAbnormalTarget } from './targetHelpers'

export type ScaleEntry = { target: TargetRecord; value: number | null }

const TICKS = [5, 10, 20, 50, 100, 150, 250, 400, 600, 1000, 2000, 5000, 10000]
const LANES = 4
const LANE_HEIGHT = 21

function textWidth(text: string): number {
  let width = 0
  for (const char of text) width += char.charCodeAt(0) > 0x2e80 ? 12.5 : 7
  return width
}

/** Every entry on one logarithmic ruler: who is slow is a position, not a number to read. */
export function LatencyScale({ entries, moment, keepMounted = false, pointedId, onPoint, onOpen, locked }: {
  entries: ScaleEntry[]
  moment: string
  keepMounted?: boolean
  pointedId: string | null
  onPoint: (id: string | null) => void
  onOpen: (target: TargetRecord) => void
  locked: boolean
}) {
  const { ref, width } = useWidth<HTMLDivElement>()
  const scale = useMemo(() => {
    const plotted = entries.flatMap(({ target, value }) => (value == null ? [] : [{ target, value }]))
      .sort((a, b) => a.value - b.value)
    if (plotted.length === 0) return { at: () => 0, marks: [], mid: null }
    const values = plotted.map((entry) => entry.value)
    const low = Math.log(Math.max(1, Math.min(...values) * 0.86))
    const high = Math.log(Math.max(600, ...values) * 1.15)
    const at = (ms: number) => Math.max(0, Math.min(1, (Math.log(Math.max(1, ms)) - low) / (high - low)))
    // Labels climb until they clear their neighbours; one that never clears leaves only its dot.
    const ends: number[] = Array(LANES).fill(-Infinity)
    const marks = plotted.map(({ target, value }) => {
      const x = at(value) * width
      const label = textWidth(target.name)
      const flip = x + label + 12 > width
      const start = flip ? x - label - 10 : x
      const lane = ends.findIndex((end) => start > end + 10)
      if (lane >= 0) ends[lane] = start + label + 8
      return { target, value, x, lane, flip }
    })
    return { at, marks, mid: median(values) }
  }, [entries, width])

  const abnormal = entries.filter(({ target }) => isAbnormalTarget(target)).length
  const hasMarks = scale.marks.length > 0 && scale.mid != null
  if (!hasMarks && !keepMounted) return null
  const lanes = hasMarks ? Math.max(1, ...scale.marks.map((mark) => mark.lane + 1)) : 1
  const height = lanes * LANE_HEIGHT + 14

  return (
    <section className="tg-scale" aria-label={`${moment}延迟标尺`}>
      <div className="tg-scale__read">
        <span className="tg-scale__when">{moment} · 中位延迟</span>
        <strong className="tg-scale__value">
          {scale.mid == null ? '—' : <>{Math.round(scale.mid)}<i>ms</i></>}
        </strong>
        <span className="tg-scale__note">
          {abnormal > 0 ? <b>{abnormal} 个入口异常</b> : '没有入口异常'}
          {scale.marks.length < entries.length ? ` · ${entries.length - scale.marks.length} 个无样本` : null}
        </span>
      </div>
      <div className="tg-scale__plot" ref={ref} {...visualAttrs({ height: height + 30 })} onMouseLeave={() => onPoint(null)}>
        {hasMarks ? (
          <>
            {/* Stems first: a label always sits on top of the stems that pass behind it. */}
            {width > 0 ? scale.marks.map(({ target, value, x, lane }) => {
              const quiet = target.lifecycle_status === 'retired' || target.run_status !== '启用'
              return (
                <span
                  key={target.target_id}
                  className={`tg-stem ${quiet ? 'is-quiet' : `is-${latencyTone(value)}`}`}
                  {...visualAttrs({ transform: `translateX(${x}px)`, height: lane < 0 ? 12 : (lane + 1) * LANE_HEIGHT })}
                />
              )
            }) : null}
            {width > 0 ? scale.marks.map(({ target, value, x, lane, flip }) => {
              const quiet = target.lifecycle_status === 'retired' || target.run_status !== '启用'
              return (
                <button
                  key={target.target_id}
                  type="button"
                  className={['tg-mark', quiet ? 'is-quiet' : `is-${latencyTone(value)}`, lane < 0 && 'is-bare', flip && 'is-flip', pointedId === target.target_id && 'is-pointed'].filter(Boolean).join(' ')}
                  {...visualAttrs({ transform: `translateX(${x}px)`, height: lane < 0 ? 12 : (lane + 1) * LANE_HEIGHT })}
                  aria-label={`${target.name} ${Math.round(value)} ms${quiet ? `（${target.run_status}）` : ''}`}
                  disabled={locked}
                  onMouseEnter={() => onPoint(target.target_id)}
                  onFocus={() => onPoint(target.target_id)}
                  onBlur={() => onPoint(null)}
                  onClick={() => onOpen(target)}
                >
                  <span className="tg-mark__name">{target.name}<i>{Math.round(value)}</i></span>
                </button>
              )
            }) : null}
            <div className="tg-scale__axis" aria-hidden="true">
              {LATENCY_BANDS.map((band, index) => {
                const from = index === 0 ? 0 : scale.at(band.from)
                const next = LATENCY_BANDS[index + 1]
                const to = next ? scale.at(next.from) : 1
                return to > from ? <span key={band.tone} className={`tg-band is-${band.tone}`} {...visualAttrs({ left: `${from * 100}%`, width: `${(to - from) * 100}%` })} /> : null
              })}
              {TICKS.filter((tick) => scale.at(tick) > 0 && scale.at(tick) < 1).map((tick) => (
                <span key={tick} className="tg-tick" {...visualAttrs({ left: `${scale.at(tick) * 100}%` })}>{tick}</span>
              ))}
              <span className="tg-median" {...visualAttrs({ left: `${scale.at(scale.mid!) * 100}%` })} />
            </div>
          </>
        ) : (
          <p className="tg-scale__empty">该时段无采样数据</p>
        )}
      </div>
    </section>
  )
}
