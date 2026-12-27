import { memo, useId, useMemo } from 'react'

import {
  PLOT_BAND as BAND,
  PLOT_FOOT as FOOT,
  PLOT_TOP as TOP,
  axisTicks,
  buildBand,
  gapAfter,
  momentText,
  plotY,
  type Lane,
  type LaneTone,
  type Point,
  type TimeAxis,
} from './probeSeries'

type LanePlotProps = {
  lane: Lane
  axis: TimeAxis
  possibleCoverageStart: number | null
  width: number
  height: number
  /** Tone of failed samples: the target's own severity, so one page never shows two colours for one incident. */
  failTone: LaneTone
  quiet: boolean
  since: number | null
  points: Point[]
  top: number
}

export const LanePlot = memo(function LanePlot({ lane, axis, possibleCoverageStart, width, height, failTone, quiet, since, points, top }: LanePlotProps) {
  const id = useId()
  const span = axis.end - axis.start
  const x = (at: number) => ((at - axis.start) / span) * width
  const y = (ms: number) => plotY(ms, top, height)
  const floor = height - FOOT

  const drawn = useMemo(() => {
    const limit = gapAfter(lane.item, axis, width)
    const runs: Point[][] = []
    const failing: Point[][] = []
    const gaps: Array<[number, number]> = []
    let previous: Point | undefined
    for (const point of points) {
      const broken = previous && point.at - previous.at > limit
      if (broken) gaps.push([previous!.at, point.at])
      if (point.mean != null) {
        if (!previous || broken || previous.mean == null) runs.push([])
        runs.at(-1)!.push(point)
        if (point.failed > 0) {
          if (!previous || broken || previous.mean == null || previous.failed === 0) failing.push([])
          failing.at(-1)!.push(point)
        }
      }
      previous = point
    }
    if (previous && axis.end - previous.at > limit) gaps.push([previous.at, axis.end])
    return { runs, failing, gaps, cells: buildBand(lane.item, lane.samples, axis) }
  }, [lane, points, axis, width])

  const line = (run: Point[]) => 'M' + run.map((point) => `${x(point.at).toFixed(1)} ${y(point.mean!).toFixed(1)}`).join('L')
  const sparse = points.length < 40
  const last = points.findLast((point) => point.mean != null)
  const summary = `返回 ${lane.samples.length} 条观测，${lane.failed} 次失败${lane.mean == null ? '' : `，样本平均 ${Math.round(lane.mean)} ms，最高 ${lane.high} ms`}`

  return (
    <svg className={`td-plot${quiet ? ' is-quiet' : ''}`} width={width} height={height} role="img" aria-label={`${lane.item.probe_kind.toUpperCase()} 延迟趋势，${summary}`} data-tone={failTone}>
      <defs>
        <pattern id={`${id}h`} width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><path d="M0 0v6" className="td-hatch" /></pattern>
        <linearGradient id={`${id}a`} x1="0" x2="0" y1="0" y2="1"><stop className="td-fade" /><stop offset="1" className="td-fade is-out" /></linearGradient>
      </defs>
      {axisTicks(axis).map((tick) => <path key={tick.at} className="td-grid" d={`M${x(tick.at).toFixed(1)} 0V${height}`} />)}
      <path className="td-grid" d={`M0 ${y(top)}H${width}M0 ${y(top / 2)}H${width}M0 ${floor}H${width}`} />
      {possibleCoverageStart != null && possibleCoverageStart > axis.start ? (
        <rect x={0} width={Math.min(width, x(possibleCoverageStart))} y={TOP} height={floor - TOP} fill={`url(#${id}h)`}>
          <title>返回样本达到上限，此时段可能未覆盖</title>
        </rect>
      ) : null}
      {since != null && since > axis.start ? <rect className="td-since" x={x(since)} width={Math.max(0, width - x(since))} height={height} /> : null}
      {drawn.gaps.map(([from, to]) => <rect key={from} x={x(from) + 3} width={Math.max(0, x(to) - x(from) - 6)} y={TOP} height={floor - TOP} fill={`url(#${id}h)`} />)}
      {drawn.runs.map((run) => (
        <g key={run[0]!.at}>
          {run.length > 1 ? <path d={`${line(run)}V${floor}H${x(run[0]!.at).toFixed(1)}Z`} fill={`url(#${id}a)`} /> : null}
          {run.some((point) => point.total > 1) ? (
            <path className="td-range" d={`M${run.map((point) => `${x(point.at).toFixed(1)} ${y(point.high).toFixed(1)}`).join('L')}L${[...run].reverse().map((point) => `${x(point.at).toFixed(1)} ${y(point.low).toFixed(1)}`).join('L')}Z`} />
          ) : null}
          <path className="td-line" d={line(run)} />
        </g>
      ))}
      {sparse ? points.map((point) => (point.mean == null ? null : <circle key={point.at} className="td-dot" cx={x(point.at)} cy={y(point.mean)} r="3" />)) : null}
      {drawn.failing.map((run) => <path key={run[0]!.at} className="td-fail" d={run.length > 1 ? line(run) : `${line(run)}h.01`} />)}
      {last ? <circle className={`td-last${last.failed > 0 ? ' is-fail' : ''}`} cx={x(last.at)} cy={y(last.mean!)} r="4" /> : null}
      {drawn.cells.map((cell) => {
        const uncertain = possibleCoverageStart != null && cell.from < possibleCoverageStart
        const classes = ['td-cell', cell.total === 0 && (uncertain ? 'is-uncovered' : 'is-empty'), cell.failed > 0 && 'is-fail', cell.maintenance > 0 && 'is-maintenance'].filter(Boolean).join(' ')
        const coverage = uncertain ? '该时段可能未完整覆盖' : ''
        const summary = cell.total === 0 ? (uncertain ? '可能未覆盖' : '无返回观测') : `${cell.total} 条返回观测，${cell.failed} 次失败`
        const context = [cell.maintenance > 0 && `${cell.maintenance} 条维护上下文`, cell.backfilled > 0 && `${cell.backfilled} 条回填`, coverage].filter(Boolean).join('，')
        return (
          <rect
            key={cell.from}
            className={classes}
            x={x(cell.from) + 0.5}
            width={Math.max(1, x(cell.to) - x(cell.from) - 2)}
            y={height - BAND - 6 + (cell.total === 0 ? BAND / 2 - 1 : 0)}
            height={cell.total === 0 ? 2 : BAND}
            rx="1.5"
            opacity={cell.failed > 0 ? 0.45 + 0.55 * (cell.failed / cell.total) : undefined}
          >
            <title>{`${momentText(cell.from)} – ${momentText(cell.to)}\n${summary}${context ? `，${context}` : ''}`}</title>
          </rect>
        )
      })}
    </svg>
  )
})
