import { useMemo, useState } from 'react'

import { MetricChart } from '../../components/atoms/MetricChart'
import { Timestamp } from '../../components/atoms/Mono'
import type { MonitoringRuntimeWindow, TelemetryWindow } from '../../lib/types'
import { displayBucketSeconds, durationLabel, heartbeatStats, historyAxis } from './metricHistory'
import type { TimeWindow } from './types'

export function HeartbeatHistory({ windows, window, timeWindow }: {
  windows: readonly TelemetryWindow[]
  window: MonitoringRuntimeWindow | undefined
  timeWindow: TimeWindow
}) {
  const [at, setAt] = useState<string | null>(null)
  const stats = useMemo(() => heartbeatStats(windows, window), [windows, window])
  const axis = useMemo(() => historyAxis(timeWindow, window, stats.samples), [timeWindow, window, stats])
  const selected = at ? windows.find((item) => item.bucket_at === at) : windows.at(-1)
  const width = displayBucketSeconds(window)
  return (
    <section className="monitoring-history monitoring-history--heartbeat" aria-label="心跳历史">
      <header className="monitoring-detail-section__head">
        <h3 className="monitoring-detail-chart__title">心跳历史</h3>
        {windows.length ? (
          <p className="monitoring-history__facts">
            <span>实时 {stats.live} 次</span><span>回填 {stats.backfilled} 次</span>
            <span>缺口 {stats.gaps} 次</span><span>最长间隔 {stats.live > 1 ? durationLabel(stats.maxGap / 1000) : '—'}</span>
            {stats.partial ? <strong>覆盖不完整</strong> : null}
          </p>
        ) : null}
      </header>
      {windows.length ? (
        <>
          <p className="monitoring-history__facts">
            <span>实时心跳次数 · 来源精度 {stats.spans.map(durationLabel).join(' / ')}</span>
            {width > 0 && width > stats.spans[0]! ? <span>显示桶宽 {durationLabel(width)}</span> : null}
            {windows.some((item) => item.approximate) ? <span>心跳分桶时间近似</span> : null}
            <span>间隔超过 10.01 秒计为缺口，失联另按告警策略判定。</span>
          </p>
          <MetricChart samples={stats.samples} {...axis} height={120} allowSinglePoint yMin={0} {...(stats.live === 0 ? { yMax: 1 } : {})} paddingLeft={46}
            ariaLabel="各时间桶实时心跳次数" hoveredAt={at} onHoverAtChange={setAt} formatValue={(n) => `${n} 次`} />
          <p className="monitoring-history__facts">
            <span>{at ? '选中' : '最近'}显示桶 <Timestamp value={at ?? selected?.bucket_at} /></span>
            {selected?.payload.N ? (
              <>
                <span>实时 {selected.payload.N - selected.payload.Backfilled} 次</span>
                <span>回填 {selected.payload.Backfilled} 次</span>
                <span>桶内缺口 {selected.payload.Gaps} 次</span>
                <span>桶内最长间隔 {selected.payload.N - selected.payload.Backfilled > 1 ? durationLabel(selected.payload.MaxGapMS / 1000) : '—'}</span>
              </>
            ) : '缺测'}
            {selected?.payload.Partial ? <strong>覆盖不完整</strong> : null}
          </p>
        </>
      ) : <p className="monitoring-detail-observations__empty">该窗口没有心跳记录</p>}
    </section>
  )
}
