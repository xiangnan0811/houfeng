import {
  MonoDigits,
  Sparkline,
} from '../../components/atoms'
import type { TargetRecord, TargetSparklinesResponse } from '../../lib/types'

type TargetsTrendCellProps = {
  target: TargetRecord
  sparklines: TargetSparklinesResponse | null
}

export function TargetsTrendCell({ target, sparklines }: TargetsTrendCellProps) {
  const series = sparklines?.targets?.[target.target_id]
  if (!series || !series.latency) {
    return <span className="targets-table__trends-empty">—</span>
  }

  const rawLatency = series.latency
  const presence = sparklines?.bucket_presence?.[target.target_id]?.latency
  const alignedPresence = presence?.length === rawLatency.length ? presence : undefined
  const normalized = rawLatency.map((value, index) => (
    value != null && Number.isFinite(value) && (alignedPresence ? alignedPresence[index] === true : value !== 0)
      ? value
      : null
  ))
  const vals = normalized.filter((value): value is number => value !== null)
  const latest = vals.length > 0 ? vals[vals.length - 1] : null
  const gapCount = normalized.length - vals.length
  const tone = latest == null
    ? 'default'
    : latest > 1000
      ? 'critical'
      : latest > 400
        ? 'alert'
        : latest > 150
          ? 'notice'
          : 'accent'
  const ariaLabel = gapCount > 0
    ? `近 24h 延迟趋势，共 ${rawLatency.length} 个桶，其中 ${gapCount} 个采样缺口`
    : `近 24h 延迟趋势，共 ${rawLatency.length} 个采样`

  return (
    <span className="targets-table__trend-strip">
      <span className="targets-table__trend-item">
        <span className="targets-table__trend-value">
          {latest != null ? <MonoDigits>{latest.toFixed(1)} ms</MonoDigits> : '—'}
        </span>
        {vals.length > 0 ? (
          <Sparkline values={normalized} tone={tone} width={64} height={14} ariaLabel={ariaLabel} />
        ) : (
          <span className="targets-table__trends-empty">—</span>
        )}
      </span>
    </span>
  )
}
