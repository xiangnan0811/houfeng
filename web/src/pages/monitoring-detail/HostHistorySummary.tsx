import { useMemo } from 'react'

import type { HostMetricSeriesPoint } from '../../components/monitoring-detail/metricSeries'
import { formatBytes, formatBytesPerSecond, formatNumber, formatPercent, formatUptime } from '../../lib/format'
import type { MonitoringRuntimeWindow } from '../../lib/types'
import { type ArchiveSummary, displayBucketSeconds, durationLabel } from './metricHistory'
import { spell } from './trendModel'

const metrics: Record<string, [string, (value: number) => string]> = {
  cpu_usage_pct: ['CPU 使用率', formatPercent], mem_used_pct: ['内存使用率', formatPercent],
  disk_used_pct: ['磁盘使用率', formatPercent], inode_used_pct: ['Inode 使用率', formatPercent],
  load_1: ['1 分钟负载', formatNumber], load_5: ['5 分钟负载', formatNumber], load_15: ['15 分钟负载', formatNumber],
  swap_used_pct: ['交换', formatPercent], cpu_iowait_pct: ['I/O 等待', formatPercent], cpu_steal_pct: ['CPU 被窃取', formatPercent],
  disk_busy_pct: ['磁盘繁忙', formatPercent], net_in_bytes_per_sec: ['网络下行', formatBytesPerSecond],
  disk_await_ms: ['磁盘延迟', value => spell(value, 'ms')],
  disk_queue_depth: ['队列深度', value => spell(value, '个')],
  io_psi_some_pct: ['I/O 压力 some · avg10', value => spell(value, 'psi')],
  io_psi_full_pct: ['I/O 压力 full · avg10', value => spell(value, 'psi')],
  net_out_bytes_per_sec: ['网络上行', formatBytesPerSecond], disk_read_bytes_per_sec: ['磁盘读', formatBytesPerSecond],
  disk_write_bytes_per_sec: ['磁盘写', formatBytesPerSecond], mem_available_bytes: ['可用内存', formatBytes],
  mem_total_bytes: ['内存总量', formatBytes], disk_total_bytes: ['磁盘总量', formatBytes], uptime_seconds: ['运行时长', formatUptime],
}

const timeFormat = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'medium', hour12: false })

export function HostHistorySummary({ points, summary, window, hoveredAt, onSelect }: {
  points: readonly HostMetricSeriesPoint[]
  summary: ArchiveSummary
  window: MonitoringRuntimeWindow | undefined
  hoveredAt: string | HostMetricSeriesPoint | null
  onSelect: (at: string | null) => void
}) {
  const { hasRaw, empty, spans } = useMemo(() => {
    const precision = new Set(summary.spans)
    let hasRaw = false
    let empty = 0
    for (const point of points) {
      if (!point.sample_count) empty++
      else if (point.precision_seconds) precision.add(point.precision_seconds)
      else hasRaw = true
    }
    return { hasRaw, empty, spans: [...precision].sort((a, b) => a - b) }
  }, [points, summary.spans])
  const width = displayBucketSeconds(window)
  const point = typeof hoveredAt === 'string' ? points.find(p => p.observed_at === hoveredAt) : hoveredAt
  const selected = point?.precision_seconds ? summary.snapshots.get(point.observed_at) : undefined
  if (!points.length && !summary.spans.length) return null
  return (
    <div className="monitoring-history">
      <p className="monitoring-history__facts">
        {hasRaw && width > 0 ? <span>原始数据按 {durationLabel(width)} 取均值</span> : null}
        {spans.length ? <span>归档精度 {spans.map(durationLabel).join(' / ')} · 实采点</span> : null}
        {empty > 0 ? <span>缺测点 {empty}</span> : null}
        {summary.approximate ? <span>归档分桶时间近似，实采时间不变</span> : null}
        {summary.partial ? <strong>归档覆盖不完整</strong> : null}
        {point ? <span>{!point.sample_count ? '缺测' : point.precision_seconds ? `实采 · ${durationLabel(point.precision_seconds)}归档` : '桶均值'}
          {selected && summary.eventTimes.has(selected.At) ? ' · 事件' : ''}{selected?.Backfilled ? ' · 回填' : ''}{selected?.Maintenance ? ' · 维护' : ''}</span> : null}
      </p>
      {summary.metrics.size > 0 ? (
        <details>
          <summary>归档统计 · {summary.count} 个样本 · 回填 {summary.backfilled} · 维护 {summary.maintenance}</summary>
          <p className="monitoring-history__facts">均值按各指标有效样本数加权。选择峰值时间可查看同一时刻的实采值。{summary.mixedNetwork ? '网络统计口径不一致，已略去网络汇总。' : ''}</p>
          <div className="monitoring-history__facts">
            {Object.entries(metrics).map(([key, [label]]) => {
              const stat = summary.metrics.get(key)
              if (!stat?.CoveredSeconds || stat.CoveredSeconds <= 0 || stat.EstimatedBytes == null) return null
              return <span key={key}>{label}估算 {formatBytes(stat.EstimatedBytes)} · 覆盖 {durationLabel(stat.CoveredSeconds)}</span>
            })}
          </div>
          <div className="monitoring-history__table" role="region" aria-label="归档统计明细" tabIndex={0}>
            <table>
              <thead><tr><th>指标</th><th>样本</th><th>均值</th><th>最小</th><th>峰值</th><th>峰值时间</th><th>选中实采值</th></tr></thead>
              <tbody>
                {Object.entries(metrics).map(([key, [label, format]]) => {
                  const stat = summary.metrics.get(key)
                  if (!stat) return null
                  const value = selected?.Values?.[key]
                  const when = timeFormat.format(new Date(stat.MaxAt))
                  return (
                    <tr key={key}>
                      <th scope="row">{label}</th><td>{stat.N}</td><td>{format(stat.Sum / stat.N)}</td><td>{format(stat.Min)}</td><td>{format(stat.Max)}</td>
                      <td>{summary.snapshots.has(stat.MaxAt) ? (
                        <button type="button" className="text-link" aria-label={`${label}峰值 ${when}`} aria-pressed={selected?.At === stat.MaxAt}
                          onClick={() => onSelect(selected?.At === stat.MaxAt ? null : stat.MaxAt)}>{when}</button>
                      ) : when}</td>
                      <td>{value == null ? '—' : format(value)}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </details>
      ) : null}
    </div>
  )
}
