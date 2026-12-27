import { visualAttrs } from '../../ui/visualAttrs'
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { Button, Timestamp } from '../../components/atoms'
import { formatElapsedSince, formatLatency, formatMoney } from '../../lib/format'
import { hostReadings } from '../../lib/hostReadings'
import { STATE_CHANGE_EVENT_TYPE_LABELS, type DashboardOverview, type StateChangeEventRecord } from '../../lib/types'
import { classifyHeartbeatFreshness, heartbeatReconnectDeadline } from '../monitoring/heartbeatFreshness'
import { isPendingOnboardingMonitoringInstance, monitoringInstanceEffectiveHealth } from '../monitoring/monitoringHelpers'
import type { RecordTrashDashboardAttention } from '../records/trash/recordTrashPresentation'
import { recordTrashPagePath } from '../records/trash/recordTrashRoutes'
import { Dial, Icon, MoreLink, Notice, PageHead, Panel, Readout, Ruler, Spark, Spine, SpineItem, State, toneOf, toneVar, type Tone } from '../../ui'
import { latestHour, targetSparklineHours } from '../targets/latency'
import { DASHBOARD_LINKS } from './dashboardLinks'
import { ZERO_ANOMALY_SPOKEN, type DashboardAttentionItem, type DashboardReadyModel } from './dashboardModel'
import { RENEWAL_QUEUE_WINDOW_DAYS, trendTotal, type DashboardRenewalItem, type DashboardRenewalPanel } from './dashboardPanels'
import { useFleetPulse, useTrashAttention, type FleetPulse } from './useFleetPulse'
import './workbench.css'

type Props = {
  model: DashboardReadyModel
  overview: DashboardOverview | null
  renewals: DashboardRenewalPanel
  supportingLoading: boolean
  overviewRefreshFailed: boolean
  notificationGap: boolean
  auxReloadKey?: number
  onRefresh: () => void
  onRetrySupporting?: (() => void) | undefined
}

const calendar = new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric', weekday: 'short', timeZone: 'Asia/Shanghai' })
const day = {
  format(at: number) {
    const part = Object.fromEntries(calendar.formatToParts(at).map(p => [p.type, p.value]))
    return `${part.month} 月 ${part.day} 日，${part.weekday}`
  },
  monthDay(at: number) {
    const part = Object.fromEntries(calendar.formatToParts(at).map(p => [p.type, p.value]))
    return `${part.month}-${part.day}`
  },
}
const clock = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'Asia/Shanghai' })
const shortDate = (date: string) => `${Number(date.slice(5, 7))} 月 ${Number(date.slice(8, 10))} 日`

function referenceTimeMs(snapshotGeneratedAt?: string): number {
  const parsed = snapshotGeneratedAt ? Date.parse(snapshotGeneratedAt) : Number.NaN
  return Number.isFinite(parsed) ? parsed : Date.now()
}

export function Workbench({ model, overview, renewals, supportingLoading, overviewRefreshFailed, notificationGap, auxReloadKey = 0, onRefresh, onRetrySupporting }: Props) {
  const pulse = useFleetPulse(model.mode !== 'onboarding', auxReloadKey)
  const snapshotMs = Date.parse(model.snapshotGeneratedAt)
  const [mountNowMs] = useState(() => Date.now())
  const trash = useTrashAttention(auxReloadKey)
  const chores = trash ? [buildTrashNotice(trash, mountNowMs)] : []
  // 有主机或入口出故障时，清理期限让到故障之后；没有故障时它就是最要紧的一条。
  const quiet = model.mode === 'onboarding' || model.observability.abnormalTotal === 0
  return (
    <div className="hf-page wb">
      <PageHead
        title="工作台"
        meta={Number.isFinite(snapshotMs) ? <time dateTime={model.snapshotGeneratedAt}>{day.format(snapshotMs)}</time> : undefined}
        actions={<>
          <Button variant="ghost" size="sm" onClick={onRefresh} aria-label="刷新工作台" title="刷新摘要、主机与趋势"><Icon name="refresh" size={15} />刷新</Button>
          <Link className="btn md primary" to={model.primaryAction.to}>
            {model.primaryAction.label}
            <Icon name="arrowRight" size={14} />
          </Link>
        </>}
      />
      <Reminders {...{ model, overviewRefreshFailed, notificationGap, onRefresh, onRetrySupporting, supportingLoading }} chores={quiet ? chores : []} />
      {model.mode === 'onboarding' ? (
        <Onboarding />
      ) : (
        <div className="wb-grid">
          <Queue model={model} overview={overview} pulse={pulse} />
          <Fleet pulse={pulse} overview={overview} />
          <Activity overview={overview} />
          <Money model={model} panel={renewals} />
        </div>
      )}
      {quiet ? null : chores.map(item => (
        <div key={item.key} className="wb-chore" data-testid={item.testId}>
          <Icon name="trash" size={15} />
          <p>{item.text}</p>
          {item.action}
        </div>
      ))}
      <Sources model={model} pulse={pulse} />
    </div>
  )
}

type Reminder = { key: string; tone: Tone; testId?: string; text: ReactNode; action: ReactNode }

/** 最多占一行：最要紧的一条直接可读，其余收在后面。 */
function Reminders({ model, overviewRefreshFailed, notificationGap, onRefresh, onRetrySupporting, supportingLoading, chores }: Omit<Props, 'overview' | 'renewals'> & { chores: Reminder[] }) {
  const [all, setAll] = useState(false)
  const items: Reminder[] = []

  if (overviewRefreshFailed) {
    items.push({
      key: 'refresh',
      tone: 'alert',
      text: <>更新失败，显示 <Timestamp value={model.snapshotGeneratedAt} mode="absolute" /> 的结果</>,
      action: <Button size="sm" variant="ghost" onClick={onRefresh}>重试</Button>,
    })
  }
  if (onRetrySupporting) {
    items.push({
      key: 'partial',
      tone: 'alert',
      text: `${model.degradations.map(d => d.resource === 'vps' ? 'VPS 清单' : '订阅摘要').join('、')}读取失败，相关数字待确认`,
      action: <Button size="sm" variant="ghost" disabled={supportingLoading} onClick={onRetrySupporting}>{supportingLoading ? '重试中…' : '重试局部数据'}</Button>,
    })
  }
  items.push(...chores)
  if (notificationGap) {
    items.push({
      key: 'notify',
      tone: 'alert',
      text: '未配置通知渠道，主机失联和告警只会显示在页面里，不会推送给你',
      action: <Link className="btn sm ghost" to={DASHBOARD_LINKS.notificationSettings}>配置通知</Link>,
    })
  }

  if (!items.length) return null
  return (
    <div className="wb-reminders">
      {(all ? items : items.slice(0, 1)).map((item, i) => (
        <div key={item.key} className="wb-notice-slot" data-testid={item.testId}>
          <Notice
            tone={item.tone}
            action={
              <span className="wb-notice-actions">
                {item.action}
                {i === 0 && items.length > 1 ? (
                  <Button size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll(!all)}>
                    {all ? '收起' : `另有 ${items.length - 1} 条`}
                  </Button>
                ) : null}
              </span>
            }
          >
            {item.text}
          </Notice>
        </div>
      ))}
    </div>
  )
}

function buildTrashNotice(trash: RecordTrashDashboardAttention, now: number): Reminder {
  const at = trash.active && trash.cleanup_at ? Date.parse(trash.cleanup_at) : Number.NaN
  const hours = Math.max(0, Math.round((at - now) / 3_600_000))
  const text = (
    <>
      回收站 <b>{trash.attention_count}</b> 条记录在宽限期内
      {Number.isFinite(at) ? (
        <>，最早 <time dateTime={trash.cleanup_at!} title={new Date(at).toLocaleString('zh-CN')}>{day.monthDay(at)} {clock.format(at)}</time>（{hours < 1 ? '不到 1 小时后' : hours < 48 ? `${hours} 小时后` : `${Math.round(hours / 24)} 天后`}）起会被永久删除</>
      ) : !trash.active ? '；自动清理已暂停，暂不删除' : '，最早清理时间暂无法确定'}
    </>
  )
  return {
    key: 'trash',
    testId: 'record-trash-dashboard-warning',
    tone: (trash.active && trash.urgency === 'imminent' ? 'critical' : 'alert') as Tone,
    text,
    action: <Link className="btn sm ghost" to={recordTrashPagePath({ filter: 'grace' })}>查看回收站</Link>,
  }
}

/* ---- 需要关注 ---- */
function attentionTone(item: DashboardAttentionItem): Tone {
  if (item.severity === '严重') return 'critical'
  if (item.severity === '告警') return 'alert'
  if (item.severity === '关注') return 'notice'
  if (item.severity === ('绑定待确认' as string)) return 'notice'
  if (item.severity === ('数据不可用' as string) || item.severity === ('未知' as string)) return 'stale'
  return item.tone === 'normal' ? 'notice' : item.tone
}

function Queue({ model, overview, pulse }: { model: DashboardReadyModel; overview: DashboardOverview | null; pulse: FleetPulse }) {
  const seen = model.observability
  const rest = Math.max(0, seen.abnormalTotal - seen.attentionItems.length)
  const hasObservationGaps = seen.staleTargetCount > 0 || seen.unobservedTargetCount > 0 || seen.staleGroups.length > 0

  const meta = seen.abnormalTotal > 0 ? (
    <span title={seen.severeTotal > 0 ? `严重 ${seen.severeTotal} 已包含在异常总数内` : undefined}>
      {rest > 0
        ? `当前未恢复 · 展示前 ${seen.attentionItems.length} 项`
        : seen.severeTotal > 0
          ? `当前未恢复 · 含严重 ${seen.severeTotal}`
          : '当前未恢复'}
    </span>
  ) : seen.maintenanceTotal > 0 ? (
    <span>维护中 {seen.maintenanceTotal}</span>
  ) : (
    <span className="wb-zero">
      <span aria-hidden="true">运行异常 0</span>
      <span className="visually-hidden">{ZERO_ANOMALY_SPOKEN}</span>
    </span>
  )

  const action = (
    <div className="wb-queue-actions">
      {seen.abnormalMonitoringCount > 0 ? (
        <Link className="wb-drill" to={DASHBOARD_LINKS.monitoringAbnormal}>
          异常主机 <em>{seen.abnormalMonitoringCount}</em>
        </Link>
      ) : null}
      {seen.abnormalTargetCount > 0 ? (
        <Link className="wb-drill" to={DASHBOARD_LINKS.targetsAbnormal}>
          异常入口 <em>{seen.abnormalTargetCount}</em>
        </Link>
      ) : null}
      <MoreLink to={DASHBOARD_LINKS.events24h}>近 24 小时事件</MoreLink>
    </div>
  )

  return (
    <Panel flush className="wb-queue" title="需要关注" count={seen.abnormalTotal} meta={meta} action={action}>
      {seen.attentionItems.length ? (
        <>
          <ul className="wb-issues" aria-label="最高优先级异常对象">
            {seen.attentionItems.map(item => (
              <Issue key={item.kind + item.id} item={item} overview={overview} pulse={pulse} />
            ))}
          </ul>
          {rest > 0 ? (
            <div className="wb-more-bar">
              <span>另有 {rest} 项未展开</span>
              <span className="wb-more-links">
                {seen.abnormalMonitoringCount > 0 ? (
                  <Link to={DASHBOARD_LINKS.monitoringAbnormal}>
                    查看全部异常主机 <em>{seen.abnormalMonitoringCount}</em>
                  </Link>
                ) : null}
                {seen.abnormalTargetCount > 0 ? (
                  <Link to={DASHBOARD_LINKS.targetsAbnormal}>
                    查看全部异常入口 <em>{seen.abnormalTargetCount}</em>
                  </Link>
                ) : null}
              </span>
            </div>
          ) : null}
        </>
      ) : (
        <div className="wb-quiet">
          <Icon name={seen.maintenanceTotal > 0 ? 'wrench' : 'ok'} size={28} />
          <strong>{model.title}</strong>
          <span>
            {seen.maintenanceTotal > 0
              ? `${seen.maintenanceTotal} 个对象正在维护`
              : hasObservationGaps
                ? '已知异常预览为空，请核对下方观测缺口'
                : '当前没有未恢复的异常对象'}
          </span>
          {seen.maintenanceTotal > 0 ? (
            <Link className="wb-quiet-link" to={DASHBOARD_LINKS.eventsMaintenance}>查看维护事件</Link>
          ) : null}
        </div>
      )}
      {hasObservationGaps ? (
        <footer className="wb-gaps" aria-label="观测缺口">
          {seen.staleTargetCount > 0 ? (
            <Link to={DASHBOARD_LINKS.targetsStale} aria-label={`观测过期 ${seen.staleTargetCount}`}>
              观测过期 <em>{seen.staleTargetCount}</em>
            </Link>
          ) : null}
          {seen.unobservedTargetCount > 0 ? (
            <Link to={DASHBOARD_LINKS.targetsUnobserved} aria-label={`尚无观测 ${seen.unobservedTargetCount}`}>
              尚无观测 <em>{seen.unobservedTargetCount}</em>
            </Link>
          ) : null}
          {seen.staleGroups.length > 0 ? (
            <ul className="wb-stale-groups" aria-label="分组观测过期">
              {seen.staleGroups.map(group => (
                <li key={group.group}>
                  <Link
                    to={group.to}
                    aria-label={`${group.group} 观测过期 ${group.staleTargetCount}`}
                  >
                    {group.group} 观测过期 <em>{group.staleTargetCount}</em>
                  </Link>
                </li>
              ))}
            </ul>
          ) : null}
        </footer>
      ) : null}
    </Panel>
  )
}

function Issue({ item, overview, pulse }: { item: DashboardAttentionItem; overview: DashboardOverview | null; pulse: FleetPulse }) {
  const isHost = item.kind === 'monitoring_instance'
  const host = isHost ? overview?.abnormal_monitoring_instances.find(m => m.monitoring_instance_id === item.id) : undefined
  const hostRecord = isHost ? pulse.hosts?.find(m => m.monitoring_instance_id === item.id) : undefined
  const readings = isHost ? hostReadings(pulse.hostTrends, item.id, pulse.thresholds) : null
  const latency = isHost ? null : targetSparklineHours(pulse.targetTrends, item.id)
  const breached = readings?.worst && readings.worst.tone !== 'ok' ? readings.worst : null

  const refMs = referenceTimeMs(overview?.snapshot_generated_at)
  const waitingReconnect = hostRecord ? heartbeatReconnectDeadline(hostRecord) > refMs : false
  const freshness = isHost
    ? classifyHeartbeatFreshness(host?.last_heartbeat_at ?? hostRecord?.last_trusted_online_at ?? undefined, pulse.heartbeatPolicy, new Date(refMs), pulse.settingsResolved)
    : null
  const heartbeatStale = isHost && !waitingReconnect && freshness?.kind === 'stale'
  const heartbeatMissing = isHost && !waitingReconnect && freshness?.kind === 'missing'

  // 始终保留摘要中的异常级别与语义色，绝不因趋势未加载或非三项指标告警而改写成「心跳过期」。
  const tone = attentionTone(item)
  const sampleReadings = readings ? [readings.cpu, readings.mem, readings.disk].filter(r => r !== breached && r.latest != null) : []
  const sampleSummary = sampleReadings.map(r => `${r.label} ${r.latest!.toFixed(0)}%`).join('，')
  const lastLatency = latestHour(latency)

  let subDetail: string
  if (!isHost) {
    subDetail = '入口探测'
  } else if (waitingReconnect) {
    subDetail = sampleSummary ? `等待重新连接 · ${sampleSummary}` : '等待重新连接'
  } else if (heartbeatStale) {
    subDetail = breached
      ? (sampleSummary ? `心跳过期 · 最近桶均值，${sampleSummary}` : '心跳过期 · 最近桶均值')
      : (readings ? '心跳过期 · 占用为最近桶均值' : '心跳过期')
  } else if (heartbeatMissing) {
    subDetail = sampleSummary ? `未收到心跳 · ${sampleSummary}` : '未收到心跳'
  } else if (sampleSummary) {
    subDetail = sampleSummary
  } else {
    subDetail = '监控实例'
  }

  const trendsLoaded = isHost ? pulse.hostTrends !== null : pulse.targetTrends !== null
  const trendsError = isHost ? pulse.hostTrendsError : pulse.targetTrendsError
  let spark: ReactNode
  if (breached) {
    spark = (
      <Spark
        values={breached.values}
        tone={tone}
        limit={breached.limit}
        limitLabel={`${breached.label} ${breached.limit}%`}
        gap={heartbeatStale ? '无数据' : undefined}
        height={50}
      />
    )
  } else if (isHost && heartbeatStale && readings) {
    spark = <Spark values={readings.cpu.values} tone="stale" gap="无数据" height={50} />
  } else if (isHost && readings?.peak) {
    spark = (
      <span className="wb-spark-annotated" aria-hidden="true">
        <Spark values={readings.peak.values} tone="idle" height={50} />
        <span className="wb-spark-tag">{readings.peak.label} {readings.peak.latest!.toFixed(0)}%</span>
      </span>
    )
  } else if (!isHost && latency) {
    spark = <Spark values={latency} tone={tone} height={50} />
  } else if (!trendsLoaded) {
    spark = <span className="wb-spark-wait" aria-hidden="true">{trendsError ? '趋势暂不可用' : '读取趋势…'}</span>
  } else {
    spark = <Spark values={[]} tone={isHost && heartbeatStale ? 'stale' : isHost ? 'idle' : tone} height={50} />
  }

  let readout: ReactNode
  if (breached) {
    readout = <Readout value={breached.latest!.toFixed(1)} unit="%" tone={tone} />
  } else if (!isHost) {
    readout = lastLatency != null
      ? <Readout value={formatLatency(Math.round(lastLatency)).replace(' ms', '')} unit="ms" tone={tone} />
      : <span className="wb-ago" data-tone={tone}><b>{item.incidentCount > 0 ? `${item.incidentCount} 项` : '—'}</b>{item.incidentCount > 0 ? '活跃异常' : '暂无延迟'}</span>
  } else if (heartbeatStale && (host?.last_heartbeat_at ?? hostRecord?.last_trusted_online_at)) {
    const hbAt = host?.last_heartbeat_at ?? hostRecord?.last_trusted_online_at
    readout = <span className="wb-ago" data-tone={'stale'}><b>{formatElapsedSince(hbAt, refMs)}</b>心跳过期</span>
  } else if (waitingReconnect) {
    readout = <span className="wb-ago" data-tone={'stale'}><b>重连中</b>等待心跳</span>
  } else if (heartbeatMissing) {
    readout = <span className="wb-ago" data-tone={'idle'}><b>—</b>未收到心跳</span>
  } else {
    readout = (
      <span className="wb-ago" data-tone={tone}>
        <b>{item.incidentCount > 0 ? `${item.incidentCount} 项` : item.severity}</b>
        {item.incidentCount > 0 ? '活跃异常' : '待核对'}
      </span>
    )
  }

  return (
    <li>
      <Link className="wb-issue" to={item.to} aria-label={`${item.name}：${item.detail}`} data-tone={tone}>
        <span className="wb-who">
          <State tone={tone} mark="icon">{item.severity}</State>
          <strong>{item.name}</strong>
          <small className="hf-clip" title={item.meta}>
            {host ? [host.city, host.provider].filter(Boolean).join(' · ') || item.meta : item.meta}
          </small>
        </span>
        <span className="wb-why">
          {item.detail}
          <small>{subDetail}</small>
        </span>
        {spark}
        {readout}
        <Icon name="right" size={16} />
      </Link>
    </li>
  )
}

/* ---- 主机状态：风位盘 ---- */
const buckets: Array<{ key: string; label: string; tone: Tone; to: string; has: (health: string) => boolean }> = [
  { key: 'ok', label: '正常', tone: 'ok', to: '/monitoring?health=正常', has: h => h === '正常' },
  { key: 'bad', label: '异常', tone: 'critical', to: DASHBOARD_LINKS.monitoringAbnormal, has: h => ['严重', '告警', '关注'].includes(h) },
  { key: 'stale', label: '状态未知', tone: 'stale', to: '/monitoring?health=未知', has: h => h === '未知' || h === '等待重新连接' },
  { key: 'quiet', label: '维护或暂停', tone: 'maintenance', to: '/monitoring?view=runtime-attention', has: h => h === '维护中' || h === '暂停' },
]

function Fleet({ pulse, overview }: { pulse: FleetPulse; overview: DashboardOverview | null }) {
  const [active, setActive] = useState<string | null>(null)
  const hosts = pulse.hosts ?? []
  const summaryAt = referenceTimeMs(overview?.snapshot_generated_at)
  const [clockMs, setClockMs] = useState(() => Date.now())
  useEffect(() => {
    const tick = () => setClockMs(Date.now())
    const timer = window.setInterval(tick, 30_000)
    document.addEventListener('visibilitychange', tick)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
    }
  }, [])
  const refMs = Math.max(summaryAt, pulse.hostsReadAt ?? 0, clockMs)
  const refDate = new Date(refMs)
  const alerts = new Map(overview?.abnormal_monitoring_instances.map(item => [item.monitoring_instance_id, item]))
  const slots = hosts.map(m => {
    const current = monitoringInstanceEffectiveHealth({ ...m, waitingForHeartbeat: heartbeatReconnectDeadline(m) > refMs })
    const alert = alerts.get(m.monitoring_instance_id)
    const newerAlert = alert && summaryAt > (pulse.hostsReadAt ?? 0) && ['严重', '告警', '关注'].includes(alert.current_health_status) ? alert : undefined
    const effective = newerAlert?.current_health_status ?? current
    const quiet = ['待接入', '维护中', '暂停', '等待重新连接'].includes(effective)
    const freshness = classifyHeartbeatFreshness(newerAlert?.last_heartbeat_at ?? m.last_trusted_online_at ?? undefined, pulse.heartbeatPolicy, refDate, pulse.settingsResolved)
    const stale = !quiet && freshness.kind === 'stale'
    const state = effective === '正常' && freshness.kind !== 'fresh' ? '未知' : effective
    const readings = !stale && !quiet && state !== '未知' ? hostReadings(pulse.hostTrends, m.monitoring_instance_id, pulse.thresholds) : null
    const peak = readings?.trailingGap ? null : readings?.peak ?? null
    const subLabel = peak ? peak.label : stale ? '心跳过期' : state === '未知' ? '状态未知' : state
    return {
      key: m.monitoring_instance_id,
      state,
      stale,
      to: `/monitoring/${m.monitoring_instance_id}`,
      tone: toneOf(state),
      reach: peak ? peak.latest! / 100 : null,
      label: `${m.display_name}，${state}${stale ? '（心跳过期）' : ''}，${peak ? `${peak.label} 最近桶均值 ${peak.latest!.toFixed(1)}%` : '当前占用未知'}`,
      name: m.display_name,
      subLabel,
      peak,
    }
  })
  const shown = slots.find(slot => slot.key === active)
  const pending = hosts.filter(isPendingOnboardingMonitoringInstance).length

  return (
    <Panel flush className="wb-fleet" title="主机状态" meta={pulse.hostsReadAt == null ? null : <time dateTime={new Date(pulse.hostsReadAt).toISOString()} title="主机清单读取时间，半径为最高桶均值">{clock.format(pulse.hostsReadAt)} 读取 · 最高桶均值</time>}>
      <div className="wb-dial">
        {slots.length ? (
          <Dial slots={slots} active={active} onActive={setActive}>
            {shown ? (
              <>
                <b className="is-reading">{shown.peak ? `${shown.peak.latest!.toFixed(0)}%` : '—'}</b>
                <span>{shown.name}</span>
                <span className="hf-dim">{shown.subLabel}</span>
              </>
            ) : (
              <Link to="/monitoring" aria-label={`全部 ${slots.length} 台主机`}>
                <b>{slots.length}</b>
                <span>台主机</span>
              </Link>
            )}
          </Dial>
        ) : pulse.hostsError ? (
          <div className="wb-dial-empty">
            <span className="hf-note">主机清单暂不可用</span>
            <Link className="wb-quiet-link" to="/monitoring">前往监控列表</Link>
          </div>
        ) : (
          <span className="hf-note">{pulse.hosts ? '还没有关联主机' : '正在读取主机…'}</span>
        )}
      </div>
      {pulse.settingsResolved && !pulse.heartbeatPolicy && slots.length ? <p className="hf-note wb-money-note">心跳策略不可用，无法确认新鲜度</p> : null}
      {pulse.hostTrendsError ? <p className="hf-note wb-money-note">主机趋势暂不可用</p> : null}
      <div className="wb-legend">
        {buckets.map(b => {
          const matched = pulse.hosts ? slots.filter(slot => b.has(slot.state)) : null
          const to = b.key === 'stale' && matched && matched.length > 0 && matched.every(slot => slot.state === '等待重新连接')
            ? '/monitoring?health=等待重新连接'
            : b.to
          const lost = b.key === 'stale' && matched && matched.length > 0 && matched.every(slot => slot.stale)
          return (
            <Link key={b.key} to={to}>
              <b>{matched ? matched.length : '—'}</b>
              <span><i {...visualAttrs({ background: toneVar(b.tone) })} />{lost ? '心跳过期' : b.label}</span>
            </Link>
          )
        })}
      </div>
      {pending > 0 ? (
        <Link className="wb-pending" to="/monitoring?view=onboarding">
          {pending} 台待接入或待确认
          <Icon name="right" size={13} />
        </Link>
      ) : null}
    </Panel>
  )
}

/* ---- 最近动态：24 小时密度 + 脊线 ---- */
function eventTone(event: StateChangeEventRecord): Tone {
  return event.event_type === 'incident_recovered'
    ? 'ok'
    : event.event_type.includes('maintenance')
      ? 'maintenance'
      : event.severity
        ? toneOf(event.severity)
        : 'idle'
}
const eventRoute = { monitoring_instance: '/monitoring/', target: '/targets/', vps: '/vps/' } as Record<string, string>

function Activity({ overview }: { overview: DashboardOverview | null }) {
  const started = overview?.new_incident_trend_24h
  const recovered = overview?.recovery_trend_24h
  const hasTrend = Array.isArray(started) && started.length === 24
  const hasRecovered = Array.isArray(recovered) && recovered.length === 24
  const events = [...overview?.recent_events ?? []].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)).slice(0, 5)
  const now = Date.parse(overview?.snapshot_generated_at ?? '')
  const today = Number.isFinite(now) ? day.format(now) : ''

  return (
    <Panel
      flush
      className="wb-activity"
      title="最近动态"
      meta={hasTrend ? (
        <span className="hf-row wb-activity-meta">
          <span className="wb-tide-window">近 24 小时</span>
          <State tone="alert">新增 {trendTotal(started)}</State>
          {hasRecovered ? <State tone="ok">恢复 {trendTotal(recovered)}</State> : null}
        </span>
      ) : undefined}
      action={<MoreLink to={DASHBOARD_LINKS.events}>事件流</MoreLink>}
    >
      {hasTrend && Number.isFinite(now) ? <Tide started={started} recovered={hasRecovered ? recovered : []} now={now} /> : null}
      {events.length ? (
        <Spine>
          {events.map((event, i) => {
            const [subject, ...rest] = event.summary.split(' · ')
            const base = eventRoute[event.object_type]
            const at = Date.parse(event.created_at)
            const timeLabel = Number.isFinite(at) ? (day.format(at) === today ? clock.format(at) : day.monthDay(at)) : '—'
            return (
              <SpineItem
                key={event.event_id ?? i}
                tone={eventTone(event)}
                solid={i === 0}
                time={<span title={Number.isFinite(at) ? new Date(at).toLocaleString('zh-CN') : undefined}>{timeLabel}</span>}
                to={base ? base + event.object_id : undefined}
                trail={rest.length ? subject : null}
              >
                {rest.length ? rest.join(' · ') : subject}
                <span className="visually-hidden">（{STATE_CHANGE_EVENT_TYPE_LABELS[event.event_type] ?? event.event_type}）</span>
              </SpineItem>
            )
          })}
        </Spine>
      ) : (
        <p className="hf-note wb-empty">摘要中没有最近的状态变化。</p>
      )}
    </Panel>
  )
}

/** 潮位：上为新增异常，下为恢复，一格一小时。 */
function Tide({ started, recovered, now }: { started: number[]; recovered: number[]; now: number }) {
  const top = Math.max(2, ...started, ...recovered)
  const hour = (i: number) => clock.format(now - (23 - i) * 3600_000).slice(0, 2)
  return (
    <div className="wb-tide" role="img" aria-label={`近 24 小时新增异常 ${trendTotal(started)} 次，恢复 ${trendTotal(recovered)} 次`}>
      {started.map((n, i) => (
        <span key={i} title={`${hour(i)} 时 · 新增 ${n}，恢复 ${recovered[i] ?? 0}`}>
          <i {...visualAttrs({ height: `${n / top * 100}%` })} />
          <i {...visualAttrs({ height: `${(recovered[i] ?? 0) / top * 100}%` })} />
          {i % 6 === 5 || i === 0 ? <em>{i === 23 ? '现在' : `${hour(i)}:00`}</em> : null}
        </span>
      ))}
    </div>
  )
}

/* ---- 续费与资产 ---- */
function Money({ model, panel }: { model: DashboardReadyModel; panel: DashboardRenewalPanel }) {
  const bill = model.judgements.find(j => j.id === 'billing')
  const asset = model.judgements.find(j => j.id === 'assets')
  const coverage = model.monitoringCoverage
  const [expanded, setExpanded] = useState(false)
  const preview = panel.status === 'ready' ? [...panel.overdue, ...panel.items] : []
  const rows = expanded ? preview : preview.slice(0, 3)
  const soon = panel.status === 'ready' ? panel.items.filter(i => i.daysLeft >= 0 && i.daysLeft <= 30) : []
  const billingDegraded = model.billingEvidence.status === 'unavailable'

  const billMeta = bill && model.billingEvidence.status !== 'loading' ? (
    <span className={billingDegraded ? 'wb-degraded-meta' : undefined} title={`${model.billingEvidence.detail}；${model.billingEvidence.completeness}`}>
      {billingDegraded ? `${model.billingEvidence.title}（降级）` : bill.value}
    </span>
  ) : undefined

  return (
    <Panel
      flush
      className="wb-money"
      title="即将续费"
      meta={billMeta}
      action={
        <MoreLink to={`${DASHBOARD_LINKS.subscriptions}?view=details`}>
          {panel.status === 'ready' ? <span title="按 UTC 日计算">未来 {RENEWAL_QUEUE_WINDOW_DAYS} 天 · {panel.capped ? '至少 ' : ''}{panel.count} 笔</span> : '订阅明细'}
        </MoreLink>
      }
    >
      {panel.status === 'loading' ? (
        <p className="hf-note wb-empty" role="status">正在读取订阅摘要…</p>
      ) : panel.status === 'unavailable' ? (
        <p className="hf-note wb-empty">续费队列暂不可用：{panel.error}</p>
      ) : (
        <>
          <Ruler
            days={30}
            className="wb-ruler"
            marks={soon.map(i => ({ at: i.daysLeft, tone: i.daysLeft <= 7 ? 'alert' : 'maintenance', label: `${i.name} ${shortDate(i.renewDate)}` }))}
          />
          {panel.estimated ? <p className="hf-note wb-money-note">天数按接收时间估算</p> : null}
          {panel.overdueCount > 0 ? (
            <Link className="wb-overdue" to={DASHBOARD_LINKS.subscriptions}>
              <State tone="critical" mark="icon">已逾期 {panel.overdueCount} 笔</State>
            </Link>
          ) : null}
          {rows.length ? (
            <ul aria-label="即将续费的订阅">
              {rows.map(item => (
                <li key={item.key}>
                  <Link className="wb-bill" to={item.to}>
                    <span className="hf-clip">
                      <strong title={item.name}>{item.name}</strong>
                      <small>{shortDate(item.renewDate)}，{price(item)}</small>
                    </span>
                    <span {...visualAttrs({ color: item.daysLeft < 0 ? toneVar('critical') : item.daysLeft <= 7 ? toneVar('alert') : undefined })}>
                      {item.daysLeft < 0 ? `逾期 ${-item.daysLeft} 天` : item.daysLeft === 0 ? '今天' : `${item.daysLeft} 天后`}
                    </span>
                    <Icon name="right" size={14} />
                  </Link>
                </li>
              ))}
            </ul>
          ) : (
            <p className="hf-note wb-empty">未来 {RENEWAL_QUEUE_WINDOW_DAYS} 天内没有待续费的订阅。</p>
          )}
          {preview.length > 3 ? (
            <button type="button" className="btn ghost" aria-expanded={expanded} onClick={() => setExpanded(value => !value)}>
              {expanded ? '收起续费预览' : `再看 ${preview.length - 3} 笔`}
              <Icon name={expanded ? 'up' : 'down'} size={14} />
            </button>
          ) : null}
          {panel.overdueCount > 0 && panel.items.length === 0 ? (
            <p className="hf-note wb-money-note">未来 {RENEWAL_QUEUE_WINDOW_DAYS} 天内没有待续费的订阅。</p>
          ) : null}
        </>
      )}
      <footer>
        {asset ? (
          <Link to={asset.to} title={asset.detail}>
            <b {...visualAttrs(asset.tone === 'alert' ? { color: toneVar('alert') } : undefined)}>{asset.value}</b>
            {asset.label}
          </Link>
        ) : null}
        {coverage?.status === 'available' ? (
          <Link
            to={coverage.linked < coverage.total ? DASHBOARD_LINKS.vpsUnlinked : DASHBOARD_LINKS.vps}
            title={`在用 VPS 中 ${coverage.linked}/${coverage.total} 台已关联监控实例（只表达关联，不代表实例已接入或在线；来源：VPS 清单）`}
            aria-label={`在用 VPS 中 ${coverage.linked}/${coverage.total} 台已关联监控实例`}
          >
            <b>{coverage.linked}/{coverage.total}</b>
            已关联监控
          </Link>
        ) : coverage?.status === 'unavailable' ? (
          <span className="wb-foot-muted" title="监控覆盖暂不可用：VPS 清单读取失败">
            <b>—</b>
            关联覆盖不可用
          </span>
        ) : coverage?.status === 'loading' ? (
          <span className="wb-foot-muted">
            <b>…</b>
            已关联监控
          </span>
        ) : null}
      </footer>
    </Panel>
  )
}

const price = (item: DashboardRenewalItem) =>
  item.monthlyPrice == null || item.rateStatus === 'missing'
    ? '金额待核对'
    : `${formatMoney(item.monthlyPrice, item.currency)}/月${item.rateStatus === 'stale' ? '（汇率过期）' : ''}`

/* ---- 首次使用 ---- */
function Onboarding() {
  const steps = [
    ['登记第一台 VPS', '填写名称、服务商和地址', DASHBOARD_LINKS.vpsCreate, 'cpu'],
    ['补上账单', '记录价格与续费日，到期前会提醒', DASHBOARD_LINKS.subscriptions, 'card'],
    ['接入 agent', '在主机上执行一条命令，开始采集', DASHBOARD_LINKS.vpsUnlinked, 'activity'],
  ] as const
  return (
    <Panel className="wb-start">
      <h2>从第一台机器开始</h2>
      <ol>
        {steps.map(([title, text, to, icon], i) => (
          <li key={to}>
            <Link to={to}>
              <span><Icon name={icon} size={22} /></span>
              <strong>{title}</strong>
              <small>{text}</small>
              {i === 0 ? <b>开始<Icon name="arrowRight" size={13} /></b> : null}
            </Link>
          </li>
        ))}
      </ol>
    </Panel>
  )
}

function Sources({ model, pulse }: { model: DashboardReadyModel; pulse: FleetPulse }) {
  const { assetEvidence: asset, billingEvidence: bill, monitoringCoverage: coverage } = model
  return (
    <details className="wb-sources">
      <summary>数据来源与核对口径</summary>
      <div>
        {pulse.hostsReadAt != null ? <p>主机清单读取于 <Timestamp value={new Date(pulse.hostsReadAt)} mode="absolute" />。</p> : null}
        {pulse.hostTrendsReadAt != null ? <p>主机趋势读取于 <Timestamp value={new Date(pulse.hostTrendsReadAt)} mode="absolute" />。</p> : null}
        {pulse.targetTrendsReadAt != null ? <p>入口趋势读取于 <Timestamp value={new Date(pulse.targetTrendsReadAt)} mode="absolute" />。</p> : null}
        <p>工作台摘要生成于 <Timestamp value={model.snapshotGeneratedAt} mode="absolute" />。严重已包含在异常总数内，历史观测不代表当前健康。</p>
        <p>
          {asset.title}：{asset.detail}
          {asset.loadedAt ? <>，读取于 <Timestamp value={asset.loadedAt} mode="absolute" /></> : null}。
          <Link className="text-link" to={DASHBOARD_LINKS.assetDecisionsNeedsDecision}>进入资产决策</Link>
        </p>
        <p>
          {bill.source === 'subscription-overview' ? '订阅摘要' : 'Dashboard 聚合摘要'}：{bill.completeness}，生成于 <Timestamp value={bill.generatedAt} mode="absolute" />。续费天数按 UTC 日计算。
        </p>
        {coverage?.status === 'available' ? (
          <p>
            监控覆盖：在用 VPS 中 {coverage.linked}/{coverage.total} 台已关联监控实例（只表达关联，不代表实例已接入或在线），来源：VPS 清单，读取于 <Timestamp value={coverage.loadedAt} mode="absolute" />。
            {coverage.linked < coverage.total ? <> <Link className="text-link" to={DASHBOARD_LINKS.vpsUnlinked}>查看未关联</Link></> : null}
          </p>
        ) : coverage?.status === 'unavailable' ? (
          <p>监控覆盖暂不可用：VPS 清单读取失败。</p>
        ) : null}
      </div>
    </details>
  )
}
