import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, useState, type PointerEvent } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { Icon, MoreLink, Readout, Spark, State, toneOf, type Tone } from '../../ui'

import { Button, Timestamp } from '../../components/atoms'
import { formatBytes, formatBytesPerSecond, formatUptime } from '../../lib/format'
import type { HostMetricPoint } from '../../lib/types'
import { hostCPURate, hostNetworkRate } from '../monitoring-detail/runtimeObservation'
import { primaryCurrentMonitoringLink, type VPSVitals } from './useVPSVitals'
import { When } from './VPSWhen'
import { monitoringInstanceDetailHref, monitoringInstanceName } from './vpsDetailResourcePresentation'

type Metric = 'cpu_usage_pct' | 'mem_used_pct' | 'disk_used_pct'
type Limits = VPSVitals['limits']

function laneTone(value: number | null | undefined, limits: Limits, name: 'cpu' | 'mem' | 'disk'): Tone | undefined {
  if (value == null || !limits) return undefined
  return value >= limits[`${name}_critical_pct`] ? 'critical' : value >= limits[`${name}_alert_pct`] ? 'alert' : value >= limits[`${name}_warning_pct`] ? 'notice' : undefined
}

export function VPSHostPulse({ vpsId, vitals, stale, onRetry, onConnect }: {
  vpsId: string
  vitals: VPSVitals
  stale: boolean
  onRetry: () => void
  onConnect?: (() => void) | undefined
}) {
  const location = useLocation()
  const [cursor, setCursor] = useState<number | null>(null)
  const { detail, runtime, limits } = vitals
  const sample = runtime?.latest_host_sample ?? null
  const points = useMemo(() => runtime?.host_metric_points ?? [], [runtime])
  const at = cursor === null ? null : points[cursor] ?? null
  const instance = primaryCurrentMonitoringLink(detail?.monitoring_instance_links)

  const lanes: Array<{ key: Metric; name: 'cpu' | 'mem' | 'disk'; label: string; now: number | null; note: string }> = [
    { key: 'cpu_usage_pct', name: 'cpu', label: 'CPU', now: hostCPURate(sample, 'cpu_usage_pct'), note: sample ? `负载 ${sample.load_5.toFixed(2)}` : '' },
    { key: 'mem_used_pct', name: 'mem', label: '内存', now: sample?.mem_used_pct ?? null, note: sample ? `共 ${formatBytes(sample.mem_total_bytes)}` : '' },
    { key: 'disk_used_pct', name: 'disk', label: '磁盘', now: sample?.disk_used_pct ?? null, note: sample ? `共 ${formatBytes(sample.disk_total_bytes)}` : '' },
  ]

  return (
    <>
      <header className="hf-panel__head">
        <h2 id="vps-section-monitoring-title">运行观测</h2>
        {instance && instance.lifecycle_status !== '已接入' ? (
          <State tone={toneOf(instance.lifecycle_status)} mark="icon">{instance.lifecycle_status || '待接入'}</State>
        ) : instance && instance.binding_status !== '已绑定' ? (
          <State tone={toneOf(instance.binding_status)} mark="icon">{instance.binding_status || '待确认'}</State>
        ) : null}
        {instance && instance.monitoring_status !== '启用' ? <State tone={instance.monitoring_status === '维护中' ? 'maintenance' : 'idle'} mark="icon">{instance.monitoring_status}</State> : null}
        {sample ? (
          <p className="hf-panel__meta">
            {at ? <When value={at.observed_at} /> : <>{stale ? '最后采样' : '采样'} <Timestamp value={sample.observed_at} mode="relative" /></>}
          </p>
        ) : null}
        {instance ? (
          <div className="hf-panel__action" title={monitoringInstanceName(instance)}>
            <MoreLink to={monitoringInstanceDetailHref(vpsId, instance.monitoring_instance_id)} state={location.state}>监控详情</MoreLink>
          </div>
        ) : null}
      </header>
      {detail === undefined || (instance && runtime === undefined) ? <div className="as-pulse as-pulse--wait" role="status" aria-label="正在读取运行指标"><i /><i /><i /></div>
        : detail === null || runtime === null ? <p className="as-empty">运行指标暂不可用。<Button size="sm" variant="ghost" onClick={onRetry}>重试</Button></p>
        : !instance ? (
          <div className="as-connect">
            <Icon name="activity" size={26} />
            <p><strong>还没有运行数据</strong>接入 agent 后，这里会显示 CPU、内存、磁盘与心跳。</p>
            {onConnect ? <Button variant="secondary" onClick={onConnect}>接入 agent</Button> : null}
          </div>
        ) : !sample ? (
          instance.lifecycle_status === '待接入' ? (
            <div className="as-connect">
              <Icon name="activity" size={26} />
              <p>
                <strong>{instance.ever_connected ? '监控实例待重新接入' : '监控实例待接入'}</strong>
                {instance.ever_connected
                  ? `已关联「${monitoringInstanceName(instance)}」（${instance.binding_status || '未绑定'}），旧绑定已失效，请重新完成 agent 接入。`
                  : `已关联「${monitoringInstanceName(instance)}」（${instance.binding_status || '未绑定'}），尚未完成 agent 接入与首次心跳。`}
              </p>
              {onConnect ? (
                <Link
                  className="btn secondary"
                  to={`/monitoring/${encodeURIComponent(instance.monitoring_instance_id)}?onboarding=1&return_vps=${encodeURIComponent(vpsId)}`}
                  state={location.state}
                >
                  继续接入 agent
                </Link>
              ) : null}
            </div>
          ) : instance.binding_status !== '已绑定' ? (
            <div className="as-connect">
              <Icon name="activity" size={26} />
              <p>
                <strong>绑定状态：{instance.binding_status || '待确认'}</strong>
                完成身份确认并收到可信心跳后，这里会显示主机运行指标。
              </p>
              <Link className="btn secondary" to={monitoringInstanceDetailHref(vpsId, instance.monitoring_instance_id)} state={location.state}>
                查看监控详情
              </Link>
            </div>
          ) : (
            <p className="as-empty">{instance.monitoring_status === '暂停' ? '监控已暂停，暂无主机采样。' : '实例已接入，尚未收到主机采样。'}</p>
          )
        )
        : (
          <>
            <div className={stale ? 'as-pulse is-stale' : 'as-pulse'} onPointerLeave={() => setCursor(null)}>
              {lanes.map((lane) => {
                const shown = at ? at[lane.key] : lane.now
                const tone = stale ? 'stale' : laneTone(shown, limits, lane.name)
                return (
                  <div key={lane.key} className="as-lane">
                    <div className="as-lane__read">
                      <span>{lane.label}</span>
                      <Readout value={shown == null ? '—' : shown.toFixed(1)} unit="%" {...(tone ? { tone } : {})} />
                      <em>{lane.note}</em>
                    </div>
                    <Trace points={points} metric={lane.key} label={lane.label} tone={stale ? 'stale' : laneTone(lane.now, limits, lane.name)} limit={limits?.[`${lane.name}_alert_pct`]} cursor={cursor} onCursor={setCursor} />
                  </div>
                )
              })}
            </div>
            <dl className="as-vitals">
              <div><dt>已运行</dt><dd>{formatUptime(sample.uptime_seconds)}</dd></div>
              <div><dt>下行</dt><dd>{formatBytesPerSecond(hostNetworkRate(sample, 'in'))}</dd></div>
              <div><dt>上行</dt><dd>{formatBytesPerSecond(hostNetworkRate(sample, 'out'))}</dd></div>
              <div><dt>I/O 等待</dt><dd>{hostCPURate(sample, 'cpu_iowait_pct')?.toFixed(1) ?? '—'}%</dd></div>
              <span>近 24 小时</span>
            </dl>
          </>
        )}
    </>
  )
}

/** 三条趋势共用一个游标：在任一条上移动，三个读数一起回到那一刻。 */
function Trace({ points, metric, label, tone, limit, cursor, onCursor }: {
  points: HostMetricPoint[]
  metric: Metric
  label: string
  tone: Tone | undefined
  limit: number | undefined
  cursor: number | null
  onCursor: (index: number) => void
}) {
  const { values, summary } = useMemo(() => {
    const values = points.map((point) => point[metric])
    const known = values.filter((value) => value != null)
    return { values, summary: known.length === 0 ? `${label}暂无趋势` : `${label}近 24 小时 ${Math.min(...known).toFixed(1)}% 至 ${Math.max(...known).toFixed(1)}%` }
  }, [label, metric, points])
  const end = Math.max(1, points.length - 1)
  const move = (event: PointerEvent<HTMLDivElement>) => {
    const box = event.currentTarget.getBoundingClientRect()
    onCursor(Math.max(0, Math.min(end, Math.round((event.clientX - box.left) / box.width * end))))
  }
  const value = cursor === null ? null : values[cursor]
  return (
    <div className="as-trace" role="img" aria-label={summary} onPointerMove={move}>
      <Spark values={values} domain={DOMAIN} height={64} tone={tone ?? 'ok'} limit={tone && tone !== 'stale' ? limit : null} {...(limit ? { limitLabel: `${limit}%` } : {})} dot={cursor === null} gap="无数据" />
      {cursor !== null ? <b {...visualAttrs({ left: `${cursor / end * 100}%` })}>{value != null ? <i {...visualAttrs({ top: `${100 - value}%` })} /> : null}</b> : null}
    </div>
  )
}
const DOMAIN = [0, 100] as const
