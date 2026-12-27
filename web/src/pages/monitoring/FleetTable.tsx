import { visualAttrs } from '../../ui/visualAttrs'
import { Fragment, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { isInteractiveRowTarget, Timestamp } from '../../components/atoms'
import type { HostReadings, Reading } from '../../lib/hostReadings'
import type { MonitoringInstanceRuntimeSummariesResponse, MonitoringInstanceRuntimeSummary } from '../../lib/types'
import { cx, Facts, Icon, Meter, Spark, State, toneVar, type Tone } from '../../ui'
import { HEARTBEAT_RECONNECT_LABEL, heartbeatFreshnessLabel } from './heartbeatFreshness'
import {
  formatNetworkRate,
  formatSampledUptime,
  monitoringInstanceAttentionBadges,
  monitoringInstanceEffectiveHealth,
  monitoringIssueSummary,
  type MonitoringListRow,
} from './monitoringHelpers'
import type { HeartbeatFreshness, MonitoringInstanceSortState } from './types'

type Props = {
  rows: MonitoringListRow[]
  readings: Map<string, HostReadings | null>
  runtime: MonitoringInstanceRuntimeSummariesResponse | null
  freshness: Map<string, HeartbeatFreshness>
  readAt: Date | null
  selected: Set<string>
  allSelected: boolean
  someSelected: boolean
  locked: boolean
  busy: boolean
  sort: MonitoringInstanceSortState | null
  onSort: (key: string) => void
  onToggle: (id: string) => void
  onToggleAll: (checked: boolean) => void
  detailState: object
  approximate: boolean
}

const badgeTone: Record<string, Tone> = {
  normal: 'ok',
  notice: 'notice',
  alert: 'alert',
  critical: 'critical',
  maintenance: 'maintenance',
  offline: 'idle',
  neutral: 'stale',
}

function parseValidDate(value: string | undefined): Date | null {
  if (!value) return null
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? null : parsed
}

export function FleetTable({
  rows,
  readings,
  runtime,
  freshness,
  readAt,
  selected,
  allSelected,
  someSelected,
  locked,
  busy,
  sort,
  onSort,
  onToggle,
  onToggleAll,
  detailState,
  approximate,
}: Props) {
  const navigate = useNavigate()
  const [open, setOpen] = useState<string | null>(null)
  const summaryReadAt = parseValidDate(runtime?.read_at)

  const head = (key: string, label: string, className?: string, title?: string) => {
    const active = sort?.key === key
    return (
      <th
        scope="col"
        className={className}
        title={title}
        aria-sort={active ? (sort.direction === 'asc' ? 'ascending' : 'descending') : undefined}
      >
        <button type="button" onClick={() => onSort(key)} disabled={locked}>
          {label}
          <Icon name={active && sort.direction === 'asc' ? 'arrowUp' : 'arrowDown'} size={11} />
        </button>
      </th>
    )
  }

  return (
    <div className="fl-table-wrap">
      <table className="fl-table" aria-label="监控实例表" aria-busy={busy || undefined}>
        <colgroup>
          <col className="c-pick" />
          <col className="c-host" />
          <col className="c-state" />
          <col className="c-beat" />
          <col className="c-meter" />
          <col className="c-meter" />
          <col className="c-meter" />
          <col className="c-net" />
          <col className="c-trend" />
          <col className="c-open" />
        </colgroup>
        <thead>
          <tr>
            <th scope="col" className="fl-pick">
              <input
                type="checkbox"
                checked={allSelected}
                disabled={locked}
                ref={(node) => {
                  if (node) node.indeterminate = someSelected
                }}
                onChange={(event) => onToggleAll(event.target.checked)}
                aria-label="全选可见监控实例"
              />
            </th>
            {head('identity', '主机')}
            {head('health', '状态')}
            {head('heartbeat', '心跳', undefined, '按最近可信心跳时间排序，最久未上报在前')}
            {head('cpu', 'CPU')}
            {head('mem', '内存')}
            {head('disk', '磁盘')}
            <th scope="col">网络</th>
            <th
              scope="col"
              title={approximate ? '历史趋势中的归档时间桶可能与图表刻度近似对齐' : '默认展示 CPU 趋势；出现超限时自动切换为最需关注指标'}
            >
              近 24 小时
            </th>
            <th scope="col">
              <span className="visually-hidden">快览</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const id = row.monitoring_instance_id
            const fresh = freshness.get(id) ?? { kind: 'missing' as const }
            const r = readings.get(id) ?? null
            const run = runtime?.monitoring_instances?.[id] ?? null
            const stale = fresh.kind === 'stale' && !row.waitingForHeartbeat
            const hostLocated = r != null && (r.mem.latest != null || r.disk.latest != null)
            const lead = r?.worst && r.worst.tone !== 'ok' ? r.worst : r?.cpu
            const expanded = open === id
            const fullLocation = [row.group, row.region, row.city, row.provider].filter(Boolean).join(' · ')
            const compactLocation = [row.city || row.region, row.provider].filter(Boolean).join(' · ') || row.group || ''
            const go = () => {
              if (!locked) navigate(`/monitoring/${id}`, { state: detailState })
            }

            return (
              <Fragment key={id}>
                {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                <tr
                  className={cx('fl-row', selected.has(id) && 'is-picked', expanded && 'is-open', stale && 'is-stale-row')}
                  tabIndex={0}
                  onClick={(event) => {
                    if (!locked && !isInteractiveRowTarget(event.target)) go()
                  }}
                  onKeyDown={(event) => {
                    if (locked || isInteractiveRowTarget(event.target)) return
                    if (event.key === 'Enter') {
                      event.preventDefault()
                      go()
                    } else if (event.key === ' ') {
                      event.preventDefault()
                      setOpen(expanded ? null : id)
                    }
                  }}
                >
                  <td className="fl-pick">
                    {!row.archived_at ? (
                      <input
                        type="checkbox"
                        checked={selected.has(id)}
                        disabled={locked}
                        onChange={() => onToggle(id)}
                        aria-label={`选择 ${row.display_name}`}
                      />
                    ) : null}
                  </td>
                  <td>
                    <Link
                      className="fl-name"
                      to={`/monitoring/${id}`}
                      state={detailState}
                      title={row.display_name}
                      aria-disabled={locked || undefined}
                      onClick={(event) => {
                        if (locked) event.preventDefault()
                      }}
                    >
                      {row.display_name}
                    </Link>
                    {compactLocation ? (
                      <small className="hf-clip" title={fullLocation || compactLocation}>
                        {compactLocation}
                      </small>
                    ) : null}
                  </td>
                  <td>
                    <HealthCell row={row} fresh={fresh} />
                  </td>
                  <td>
                    <HeartbeatCell row={row} fresh={fresh} readAt={readAt} stale={stale} />
                  </td>
                  {(['cpu', 'mem', 'disk'] as const).map((key) => (
                    <td key={key}>
                      <Gauge reading={r?.[key]} stale={stale} hostLocated={hostLocated} />
                    </td>
                  ))}
                  <td>
                    <Net run={run} stale={stale} />
                  </td>
                  <td>
                    <TrendCell lead={lead} stale={stale} />
                  </td>
                  <td className="fl-open-cell">
                    <button
                      type="button"
                      className="fl-open"
                      disabled={locked}
                      aria-expanded={expanded}
                      aria-label={`${expanded ? '收起' : '快览'} ${row.display_name}`}
                      onClick={() => setOpen(expanded ? null : id)}
                    >
                      <Icon name="down" size={14} />
                    </button>
                  </td>
                </tr>
                {expanded ? (
                  <tr className="fl-peek">
                    <td colSpan={10}>
                      <Peek
                        row={row}
                        readings={r}
                        run={run}
                        fresh={fresh}
                        stale={stale}
                        readAt={readAt}
                        summaryReadAt={summaryReadAt}
                        detailState={detailState}
                      />
                    </td>
                  </tr>
                ) : null}
              </Fragment>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function HealthCell({ row, fresh }: { row: MonitoringListRow; fresh: HeartbeatFreshness }) {
  const heard = fresh.kind !== 'missing' && fresh.kind !== 'invalid'
  const effective = monitoringInstanceEffectiveHealth(row, heard)
  const badges = monitoringInstanceAttentionBadges(row, heard)
  const count = row.current_active_incident_count
  const rawIssue = row.waitingForHeartbeat && !count ? '' : monitoringIssueSummary(row)
  const issue = rawIssue && !badges.some((badge) => badge.label === rawIssue) ? rawIssue : ''

  return (
    <div className="fl-health">
      <span className="fl-states">
        {badges.length > 0 ? (
          badges.map((badge) => {
            const tone: Tone = badge.label === HEARTBEAT_RECONNECT_LABEL || badge.label === '未知'
              ? 'stale'
              : badgeTone[badge.tone] ?? 'idle'
            const showCount = count > 1 && ['critical', 'alert', 'notice'].includes(badge.tone)
            const mark = badge.label === '未绑定' ? 'dot' : 'icon'
            return (
              <State key={badge.label} tone={tone} mark={mark}>
                {badge.label}
                {showCount ? (
                  <span className="fl-inc-count" title={`${count} 个活跃异常`}>
                    {count}
                  </span>
                ) : null}
              </State>
            )
          })
        ) : effective === '待接入' ? (
          <State tone="notice" mark="icon">待接入</State>
        ) : effective === '正常' ? (
          <State tone="ok" mark="icon">正常</State>
        ) : (
          <State tone="idle" mark="icon">{effective}</State>
        )}
      </span>
      {issue ? (
        <small className="hf-clip fl-issue-line" title={issue}>
          {issue}
        </small>
      ) : null}
    </div>
  )
}

function HeartbeatCell({
  row,
  fresh,
  readAt,
  stale,
}: {
  row: MonitoringListRow
  fresh: HeartbeatFreshness
  readAt: Date | null
  stale: boolean
}) {
  if (row.waitingForHeartbeat && (fresh.kind === 'missing' || fresh.kind === 'invalid')) {
    return (
      <div className="fl-beat">
        <span className="fl-beat__text is-dim">尚无可信心跳</span>
      </div>
    )
  }

  if (fresh.kind === 'missing') {
    return (
      <div className="fl-beat">
        <span className="fl-beat__text is-dim">{heartbeatFreshnessLabel(fresh)}</span>
      </div>
    )
  }

  if (fresh.kind === 'invalid') {
    return (
      <div className="fl-beat">
        <span className="fl-beat__text is-alert">{heartbeatFreshnessLabel(fresh)}</span>
        <small className="fl-beat__raw hf-clip" title={fresh.raw}>{fresh.raw}</small>
      </div>
    )
  }

  const showPolicyUnavailable = !row.waitingForHeartbeat && fresh.kind === 'policy-unavailable'
  return (
    <div className="fl-beat">
      <span className={cx('fl-beat__time', stale && 'is-stale')}>
        <Timestamp value={fresh.at} mode="relative" {...(readAt ? { now: readAt } : {})} />
      </span>
      {stale ? (
        <span className="fl-beat__flag is-stale">
          <i aria-hidden="true" />
          {heartbeatFreshnessLabel(fresh)}
        </span>
      ) : showPolicyUnavailable ? (
        <span className="fl-beat__flag is-notice hf-clip" title="新鲜度策略不可用，心跳时间仍保留">
          {heartbeatFreshnessLabel(fresh)}
        </span>
      ) : null}
    </div>
  )
}

function Gauge({
  reading,
  stale,
  hostLocated,
}: {
  reading: Reading | undefined
  stale: boolean
  hostLocated: boolean
}) {
  if (reading?.latest == null) {
    const emptyTitle = reading?.key === 'cpu' && hostLocated ? 'CPU 采样不可用' : '暂无观测数据'
    return (
      <span className="fl-gauge is-void" title={emptyTitle}>
        —
        <Meter value={null} />
      </span>
    )
  }
  const hot = reading.tone !== 'ok' && !stale
  return (
    <span
      className={cx('fl-gauge', stale && 'is-old')}
      title={stale ? `最近 1 小时桶均值：${reading.latest.toFixed(1)}%（心跳过期）` : `${reading.label} 最近 1 小时桶均值 ${reading.latest.toFixed(1)}%`}
      {...visualAttrs(hot ? { color: toneVar(reading.tone) } : undefined)}
    >
      <b>
        {reading.latest.toFixed(1)}
        <small>%</small>
      </b>
      <Meter value={reading.latest} tone={hot ? reading.tone : undefined} />
    </span>
  )
}

function Net({ run, stale }: { run: MonitoringInstanceRuntimeSummary | null; stale: boolean }) {
  const down = formatNetworkRate(run?.net_in_bytes_per_sec)
  const up = formatNetworkRate(run?.net_out_bytes_per_sec)
  const sampleTitle = run?.observed_at
    ? `${stale ? '最后一次采样' : '采样'}于 ${new Date(run.observed_at).toLocaleString('zh-CN')}`
    : undefined
  return (
    <span className={cx('fl-net', stale && 'is-old')} title={sampleTitle}>
      <span aria-label="下行" title={`入站速率 (下行)：${down}`}>
        <Icon name="arrowDown" size={11} />
        {down}
      </span>
      <span aria-label="上行" title={`出站速率 (上行)：${up}`}>
        <Icon name="arrowUp" size={11} />
        {up}
      </span>
    </span>
  )
}

function TrendCell({ lead, stale }: { lead: Reading | undefined; stale: boolean }) {
  if (!lead) return <span className="hf-dim">—</span>
  const calm = lead.tone === 'ok' && !stale
  const showTag = lead.key !== 'cpu'
  const summary = lead.latest != null ? `${lead.label} ${lead.latest.toFixed(1)}%` : lead.label
  return (
    <div
      className={cx('fl-spark-wrap', calm && 'is-calm', stale && 'is-old')}
      title={`近 24 小时桶均值 · ${summary}${stale ? '（心跳过期）' : ''}`}
    >
      <Spark
        values={lead.values}
        height={28}
        area={false}
        tone={stale ? 'stale' : calm ? 'idle' : lead.tone}
        limit={lead.tone === 'ok' ? null : lead.limit}
      />
      {showTag ? (
        <span className="fl-spark__tag" {...visualAttrs(stale ? undefined : { color: toneVar(lead.tone) })}>
          {lead.label}
        </span>
      ) : null}
    </div>
  )
}

function Peek({
  row,
  readings,
  run,
  fresh,
  stale,
  readAt,
  summaryReadAt,
  detailState,
}: {
  row: MonitoringListRow
  readings: HostReadings | null
  run: MonitoringInstanceRuntimeSummary | null
  fresh: HeartbeatFreshness
  stale: boolean
  readAt: Date | null
  summaryReadAt: Date | null
  detailState: object
}) {
  const issue = row.waitingForHeartbeat && !row.current_active_incident_count ? '' : monitoringIssueSummary(row)
  const id = row.monitoring_instance_id
  const uptimeText = formatSampledUptime(run?.uptime_seconds)
  const locationText = [row.region, row.city, row.provider].filter(Boolean).join(' · ') || '—'
  const freshSuffix = !row.waitingForHeartbeat && (fresh.kind === 'stale' || fresh.kind === 'policy-unavailable')
    ? heartbeatFreshnessLabel(fresh)
    : ''
  const heartbeatDetail = fresh.kind === 'missing'
    ? (row.waitingForHeartbeat ? '尚无可信心跳' : '未收到心跳')
    : fresh.kind === 'invalid'
      ? (row.waitingForHeartbeat ? '尚无可信心跳' : `无效（${fresh.raw}）`)
      : (
        <span className="fl-peek-beat">
          <Timestamp
            value={fresh.at}
            mode="both"
            {...(readAt ? { now: readAt } : {})}
          />
          {freshSuffix ? (
            <span className={cx('fl-beat__flag', fresh.kind === 'stale' ? 'is-stale' : 'is-notice')}>
              {freshSuffix}
            </span>
          ) : null}
        </span>
      )

  return (
    <div className="fl-card">
      <div className={cx('fl-charts', stale && 'is-stale-charts')}>
        {readings ? (
          [readings.cpu, readings.mem, readings.disk].map((reading) => {
            const chartTone: Tone = stale ? 'stale' : reading.tone
            return (
              <figure key={reading.key}>
                <figcaption>
                  <span>
                    {reading.label}
                    {stale ? <em className="fl-charts__note"> · 历史桶均值</em> : null}
                  </span>
                  <b {...visualAttrs(chartTone === 'ok' ? undefined : { color: toneVar(chartTone) })}>
                    {reading.latest == null ? '—' : `${reading.latest.toFixed(1)}%`}
                  </b>
                </figcaption>
                <Spark
                  values={reading.values}
                  tone={chartTone}
                  limit={reading.tone === 'ok' ? null : reading.limit}
                  limitLabel={reading.limit ? `${reading.limit}%` : undefined}
                  height={56}
                />
              </figure>
            )
          })
        ) : (
          <p className="hf-note">近 24 小时没有可用采样</p>
        )}
      </div>
      <div className="fl-side">
        {issue ? <p className="fl-issue">{issue}</p> : null}
        <Facts
          columns={3}
          items={[
            {
              label: '已运行',
              value: run && uptimeText !== '—'
                ? <span title={run.observed_at ? `采样时间：${run.observed_at}` : undefined}>{uptimeText}</span>
                : '—',
            },
            {
              label: '采样',
              value: run?.observed_at && summaryReadAt
                ? <Timestamp value={run.observed_at} mode="relative" now={summaryReadAt} />
                : '—',
            },
            { label: '分组', value: row.group || '—' },
            { label: '心跳', value: heartbeatDetail, wide: true },
            { label: '位置', value: locationText, wide: true },
            { label: '标签', value: row.labels.join('、') || '—', wide: true },
            row.note ? { label: '备注', value: row.note, wide: true } : null,
          ]}
        />
        <div className="hf-row">
          <Link className="btn sm secondary" to={`/monitoring/${id}`} state={detailState}>
            打开详情
          </Link>
          {row.vps_id ? (
            <Link className="btn sm ghost" to={`/vps/${row.vps_id}`}>
              VPS 资产
            </Link>
          ) : null}
          <Link className="btn sm ghost" to={`/events?object_type=monitoring_instance&object_id=${id}`}>
            事件
          </Link>
        </div>
      </div>
    </div>
  )
}
