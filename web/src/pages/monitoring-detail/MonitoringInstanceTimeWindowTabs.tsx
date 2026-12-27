import { SegmentedControl } from '../../components/atoms'
import { cx } from '../../ui'
import { TIME_WINDOW_ITEMS } from './monitoringDetailConstants'
import type { RuntimeStreamStatus, TimeWindow } from './types'

type MonitoringInstanceTimeWindowTabsProps = {
  value: TimeWindow
  onChange: (value: TimeWindow) => void
  streamStatus?: RuntimeStreamStatus
  streamError?: string | null
  /** The channel can be open while the host itself has gone silent. */
  silent?: boolean
}

const STREAM_STATUS_LABELS: Record<RuntimeStreamStatus, string> = {
  idle: '已断开',
  connecting: '连接中',
  connected: '实时流',
  reconnecting: '重连中',
  disconnected: '已断开',
}

export function MonitoringInstanceTimeWindowTabs({
  value,
  onChange,
  streamStatus = 'idle',
  streamError,
  silent = false,
}: MonitoringInstanceTimeWindowTabsProps) {
  const waiting = silent && streamStatus === 'connected'
  const label = waiting ? '等待新样本' : STREAM_STATUS_LABELS[streamStatus]
  return (
    <div className="md-win-tabs">
      {value === 'realtime' ? (
        <span
          className={cx('md-stream', waiting ? 'is-disconnected' : `is-${streamStatus}`)}
          title={streamError ? `${label}：${streamError}` : waiting ? '实时通道已连接，这台主机没有上报' : label}
        >
          <i aria-hidden="true" />
          <span>{label}</span>
        </span>
      ) : null}
      <SegmentedControl<TimeWindow>
        label="观测时间窗口"
        value={value}
        onChange={onChange}
        items={TIME_WINDOW_ITEMS}
      />
    </div>
  )
}
