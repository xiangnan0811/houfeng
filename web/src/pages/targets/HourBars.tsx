import { visualAttrs } from '../../ui/visualAttrs'
import { memo, type MouseEvent } from 'react'

import { latencyTone, median, type LatencyHours } from './latency'

/** 24 hourly means on the axis every row shares. Pointing at an hour reads that hour in every row. */
export const HourBars = memo(function HourBars({ hours, quiet, hour, onHour }: {
  hours: LatencyHours | null
  /** Maintenance, pause and retirement: the shape stays, the judgement does not. */
  quiet: boolean
  hour: number | null
  onHour: (hour: number | null) => void
}) {
  const present = hours?.filter((value): value is number => value != null) ?? []
  if (!hours || present.length === 0) return <span className="tg-bars tg-bars--none">近 24 小时无样本</span>
  // Bars start below the quietest hour, so an ordinary day still shows its shape; exact values are read in the next column.
  const base = Math.min(...present) * 0.7
  const top = Math.max(...present, (median(present) ?? 0) * 1.5)
  const span = top - base || 1
  const gaps = hours.length - present.length

  function move(event: MouseEvent<HTMLSpanElement>) {
    const box = event.currentTarget.getBoundingClientRect()
    const next = Math.floor(((event.clientX - box.left) / box.width) * hours!.length)
    onHour(Math.max(0, Math.min(hours!.length - 1, next)))
  }

  return (
    <span
      className={`tg-bars${quiet ? ' is-quiet' : ''}`}
      role="img"
      aria-label={`近 24 小时延迟，${Math.round(Math.min(...present))} 至 ${Math.round(Math.max(...present))} ms${gaps > 0 ? `，${gaps} 个采样缺口` : ''}`}
      onMouseMove={move}
      onMouseLeave={() => onHour(null)}
    >
      {hours.map((value, index) => (
        <i
          key={index}
          className={[value == null ? 'is-gap' : `is-${latencyTone(value)}`, hour === index && 'is-hour'].filter(Boolean).join(' ')}
          {...visualAttrs(value == null ? undefined : { height: `${Math.max(8, ((value - base) / span) * 100)}%` })}
        />
      ))}
    </span>
  )
})
