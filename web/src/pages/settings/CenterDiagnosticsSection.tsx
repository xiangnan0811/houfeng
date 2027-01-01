import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { ApiError, getCenterDiagnostics } from '../../lib/api'
import type { CenterDiagnostics, SlotStage, SlotStages } from '../../lib/centerDiagnostics'
import { formatBytes, formatBytesPerSecond, formatDateTime, formatPercent } from '../../lib/format'
import { useVisibleRefresh } from '../../lib/useVisibleRefresh'
import { Meter, Panel, Spark } from '../../ui'
import { Forbidden } from './Forbidden'
import './diagnostics.css'

const health = { healthy: '接收正常', unhealthy: '接收异常', stale: '接收检查已过期', unknown: '等待接收检查' }
const faults: Record<string, string> = {
  center_restart: 'Center 重启', service_not_ready: '服务尚未就绪', sync_rate_limited: '同步请求受限',
  sync_capacity_exhausted: '共享槽位用尽', sync_internal_error: '同步处理出错', sync_persistence_failure: '同步写入失败',
  health_observation_failed: '接收健康检查失败', database_clock_jump: '数据库时钟跳变', clock_jump: '系统时钟跳变',
  reception_fault: '接收端故障', settings_load: '读取保留设置失败', settings_invalid: '保留设置无效', apply: '执行保留任务失败',
}
const passStatus = { idle: '等待首次执行', running: '执行中', success: '已完成', failed: '执行失败', skipped: '锁被占用，本轮跳过', canceled: '已取消' }
const slotStages: [SlotStage, string][] = [
  ['receiving', '读取请求'], ['commit_wait', '等待提交'], ['committing', '保存数据'], ['responding', '发送响应'],
  ['predecessor_wait', '等待前序任务'], ['permit_wait', '等待执行许可'], ['evaluating', '评估告警'], ['notifying', '发送通知'], ['recording', '记录通知结果'],
]
const clock = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' })
function stamp(at: string | null) { return at && Number.isFinite(Date.parse(at)) ? clock.format(new Date(at)) : '尚无' }
function duration(seconds: number) {
  if (seconds < 60) return `${seconds} 秒`
  const mins = Math.floor(seconds / 60)
  if (mins < 60) return `${mins} 分钟`
  const hours = Math.floor(mins / 60)
  return hours < 24 ? `${hours} 小时 ${mins % 60} 分` : `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`
}
function elapsed(ms: number) {
  if (ms < 1000) return `${ms} ms`
  return ms < 60_000 ? `${(ms / 1000).toFixed(1)} 秒` : duration(Math.floor(ms / 1000))
}
function Figures({ items }: { items: [string, ReactNode][] }) {
  return <dl className="st-diag-values">{items.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value ?? '—'}</dd></div>)}</dl>
}
function StageCell({ stage }: { stage: SlotStages[SlotStage] }) {
  return <td>{stage.count > 0 ? <>{stage.count} <small>{elapsed(stage.oldest_ms)}</small></> : 0}</td>
}
function Capacity({ data, stale }: { data: CenterDiagnostics; stale: boolean }) {
  const { sync: s, alerts: a, pool: p } = data
  const now = stale ? '上次读取' : '当前'
  const { slot_stages: stages, slot_ownership: owners, last_capacity_exhaustion: exhaustion } = s
  const conflicts = a.projection_conflicts
  const window = s.window_seconds ? `近 ${s.window_seconds} 秒` : '刚启动'
  const agents = s.active_agents
  const requests = s.requests > 0
  return <>
    <Panel title="同步接收" meta={window}>
      <Figures items={[
        ['活跃 Agent', `${s.active_truncated ? '至少 ' : ''}${agents}`], ['请求 / 含补传', `${s.requests} / ${s.backfill}`],
        ['响应成功率', requests ? formatPercent(100 * s.success / s.requests) : '暂无请求'],
        ['平均 / P95 上界', requests ? `${s.avg_ms.toFixed(1)} / ${s.p95_ms} ms` : null],
      ]} />
      <div className="st-diag-grid">
        <div><span>全局已放行 · {s.budget_seconds} 秒</span><b>{s.admitted} / {s.global_limit}</b><Meter value={s.admitted} max={s.global_limit} tone={s.admitted >= s.global_limit ? 'alert' : undefined} /></div>
        <div><span>共享槽位 · 峰值 {s.peak_inflight}</span><b>{s.inflight} / {s.slot_limit}</b><Meter value={s.inflight} max={s.slot_limit} tone={s.inflight === s.slot_limit ? 'alert' : s.peak_inflight === s.slot_limit ? 'notice' : undefined} /></div>
      </div>
      {owners && <Figures items={[
        [`仅处理请求 · ${now}`, owners.http_only], [`请求与告警重叠 · ${now}`, owners.overlap], [`仅后台告警 · ${now}`, owners.task_only],
        ['槽位耗尽 · 启动以来', s.capacity_exhausted_total == null ? null : `${s.capacity_exhausted_total} 次`],
      ]} />}
      {exhaustion === null && <p>本次启动以来没有发生槽位耗尽。</p>}
      {exhaustion && <p className={s.capacity_exhausted ? 'st-diag-warning' : undefined}>
        最近一次槽位耗尽 {stamp(exhaustion.at)} · 当时占用 {exhaustion.inflight} / {exhaustion.slot_limit}，其中仅处理请求 {exhaustion.slot_ownership.http_only}，请求与告警重叠 {exhaustion.slot_ownership.overlap}，仅后台告警 {exhaustion.slot_ownership.task_only}。{stale ? '截至上次读取，窗口内' : '当前窗口内'}{s.capacity_exhausted ? `共 ${s.capacity_exhausted} 次。` : '未再发生，这是历史现场。'}
      </p>}
      {stages && <details><summary>槽位阶段 · {now}{exhaustion && '与最近一次耗尽'}</summary>
        <div className="st-diag-scroll" role="region" aria-label="槽位阶段" tabIndex={0}><table className="st-diag-compact"><thead><tr><th scope="col">阶段</th><th scope="col">{now}</th>{exhaustion && <th scope="col">耗尽时</th>}</tr></thead>
          <tbody>{slotStages.map(([key, label]) => <tr key={key}><th scope="row">{label}</th><StageCell stage={stages[key]} />{exhaustion && <StageCell stage={exhaustion.slot_stages[key]} />}</tr>)}</tbody></table></div>
        <p>数字为槽位数，时间为其中在该阶段停留最久的一个。每个槽位只计入一个阶段，请求与告警重叠时按告警阶段统计。等待提交和等待前序任务都在等同一实例的上一批。{exhaustion && '耗尽现场保留到下次耗尽或 Center 重启。'}</p>
      </details>}
      <details><summary>请求结果与拒绝原因</summary><Figures items={[
        ['写入', s.recorded], ['重复', s.exact_duplicate], ['抑制', s.suppressed], ['延期', s.deferred],
        ['限流 429', s.rate_limited], ['槽位耗尽 503', s.capacity_exhausted], ['备份冻结 503', s.frozen], ['服务停止', s.stopping],
        ['数据库错误', s.database_errors], ['其他内部错误', s.internal_errors], ['协议或请求无效', s.invalid], ['认证失败', s.unauthorized],
        ['状态冲突或未找到', s.conflicts], ['响应写入错误', s.write_errors], ['最长耗时', requests ? `${s.max_ms.toFixed(1)} ms` : null],
      ]} /><p>成功按服务端 HTTP 200 统计，含重复、抑制和延期。写入错误另计，无法证明客户端收妥。请求按结束时间统计，放行按进入限流器的时间统计，包含后续认证失败和槽位不足的请求。</p></details>
      <details><summary>扩容参考 · 从当前活跃数估算</summary>
        <p>活跃数按窗口内带实时信号的成功同步实例去重。{s.active_truncated || !agents ? '当前样本不足，暂不估算。' : `按新版每 3 秒一轮，${agents} 台常态约 ${agents * 20} 次/分钟，持续每轮补传两批时约 ${agents * 60} 次/分钟。`}</p>
        <p>40 台集中补传时理论可达 2400 次/分钟。每 IP 和全局预算分别为 {s.ip_limit}、{s.global_limit} 次 / {s.budget_seconds} 秒。突发重连、数据库变慢或通知延迟都可能先占满共享槽位。扩容前请结合峰值与排队时间判断。</p>
      </details>
    </Panel>
    <Panel title="后台告警" meta="本次启动以来">
      <Figures items={[
        ['排队 / 执行中', `${a.queued} / ${a.running}`], ['已结束 / 其中失败', `${a.completed} / ${a.failed}`],
        ['超时 / 其中排队超时', `${a.timed_out} / ${a.queue_timeouts}`], ['投影重试耗尽', a.exhausted],
      ]} />
      <p>同步响应发出后，告警任务仍会占用共享槽位。排队、评估和发送共用前 13 秒，结果写入最多再用 2 秒。</p>
      <details><summary>处理耗时与失败明细</summary><Figures items={[
        ['累计入队', a.enqueued], ['取消', a.canceled], ['排队均值 / 最长', a.completed + a.running ? `${a.avg_queue_ms} / ${a.max_queue_ms} ms` : null],
        ['执行均值 / 最长', a.run_measurements ? `${a.avg_run_ms} / ${a.max_run_ms} ms` : null],
        ['对象评估失败', a.evaluation_errors], ['投影冲突 / 重试', `${a.conflicts} / ${a.retries}`], ['通知发送失败', a.notification_failures], ['通知记录失败', a.record_failures],
      ]} /><p>超时、取消计入任务失败。对象、投影和通知按各自操作计数，投影统计还包含周期巡检。</p></details>
      {conflicts && <details><summary>投影冲突 · 按来源与对象</summary>
        <div className="st-diag-scroll" role="region" aria-label="投影冲突来源" tabIndex={0}><table className="st-diag-compact st-diag-conflicts"><thead><tr><th scope="col">来源与对象</th><th scope="col">冲突</th><th scope="col">重试</th><th scope="col">耗尽</th><th scope="col">最近耗尽</th></tr></thead>
          <tbody>{([
            ['同步后 · 监控实例', conflicts.post_sync.monitoring_instance], ['同步后 · 探测目标', conflicts.post_sync.target],
            ['周期巡检 · 监控实例', conflicts.periodic.monitoring_instance], ['周期巡检 · 探测目标', conflicts.periodic.target],
          ] as const).map(([label, group]) => <tr key={label}><th scope="row">{label}</th><td>{group.conflicts}</td><td>{group.retries}</td><td>{group.exhausted}</td><td>{stamp(group.last_exhausted_at)}</td></tr>)}</tbody></table></div>
        <p>次数从本次启动累计，最近耗尽是历史时间。来源指遇到冲突的评估，不代表与它竞争的写入方。首次冲突会重试，再次冲突计为耗尽。</p>
      </details>}
    </Panel>
    <Panel title="主库连接池" meta="本次启动以来">
      <Figures items={[
        ['使用 / 上限', `${p.acquired} / ${p.max}`], ['空闲 / 已建及创建中', `${p.idle} / ${p.total}`], ['等待次数 / 取消', `${p.waits} / ${p.canceled}`], ['累计等待', `${p.wait_ms} ms`],
      ]} /><p>等待包含连接池为空时成功等到新连接的耗时。持续接近上限时，结合请求延迟和补传量排查。</p>
    </Panel>
  </>
}

function Storage({ data }: { data: CenterDiagnostics }) {
  const { storage: db, retention: r, cache, filesystem } = data
  const first = db.history[0], last = db.history.at(-1)
  const span = first && last ? Math.round((Date.parse(last.at) - Date.parse(first.at)) / 1000) : 0
  const delta = first && last && span > 0 ? last.database_bytes - first.database_bytes : null
  const stale = db.sampled_at && Date.parse(data.observed_at) - Date.parse(db.sampled_at) > 600_000
  const rows = [...db.tables].sort((a, b) => (b.table_bytes + b.index_bytes) - (a.table_bytes + a.index_bytes))
  const points = db.history.flatMap((point, i) => {
    const previous = db.history[i - 1]
    return previous && Date.parse(point.at) - Date.parse(previous.at) > 450_000 ? [null, point.database_bytes] : [point.database_bytes]
  })
  return <>
    <Panel title="数据库与磁盘" meta={db.sampled_at ? `采样于 ${stamp(db.sampled_at)}` : '每 5 分钟采样'}>
      {db.status === 'pending' ? <p>正在等待首次存储采样。</p> : db.status === 'unavailable' || stale ? <p className="st-diag-warning">{db.sampled_at ? '采样已中断，以下数据库数据来自上次成功采样。' : '暂时无法采集数据库用量。'}</p> : db.status === 'partial' ? <p className="st-diag-warning">主要表和索引统计暂不可用。</p> : null}
      <Figures items={[
        ['数据库总量', formatBytes(db.database_bytes)], [span > 0 ? `${duration(span)}内变化` : '用量变化', delta === null ? '等待下一次采样' : `${delta > 0 ? '+' : ''}${formatBytes(delta)}`],
        ['升级制品缓存', cache.bytes == null ? ({ pending: '未初始化', busy: '正在使用', unavailable: '不可用', ok: '—' })[cache.status] : formatBytes(cache.bytes)],
        ['缓存卷可用 / 总量', filesystem ? `${formatBytes(filesystem.available_bytes)} / ${formatBytes(filesystem.total_bytes)}` : null],
      ]} />
      {delta !== null && <div className="st-diag-chart"><Spark values={points} height={54} /><p>数据库总量 · {stamp(first?.at ?? null)} 至 {stamp(last?.at ?? null)}，按采样点排列</p></div>}
      {!!rows.length && <details><summary>主要表、索引与自动清理</summary>
        <div className="st-diag-scroll" role="region" aria-label="主要表占用" tabIndex={0}><table><thead><tr><th>关系</th><th>表</th><th>索引</th><th>估算死行</th><th>最近自动清理</th></tr></thead>
          <tbody>{rows.map(row => <tr key={row.name}><th scope="row">{row.name}</th><td>{formatBytes(row.table_bytes)}</td><td>{formatBytes(row.index_bytes)}</td><td>{row.dead_rows ?? '—'}</td><td>{formatDateTime(row.last_autovacuum)}</td></tr>)}</tbody></table></div>
        <p>分区按父表汇总。清理后空间可由 PostgreSQL 复用，文件不一定立即缩小。</p>
      </details>}
      <details><summary>区分磁盘占用来源</summary>
        {cache.status === 'busy' && <p>缓存忙，部分用量和命中统计暂缺。</p>}
        {cache.last_error && <p className="st-diag-warning">最近制品错误 · {({ storage_unavailable: '缓存存储不可用', upstream_unavailable: '上游不可用', timeout: '获取超时', verification_failed: '制品校验失败' } as Record<string, string>)[cache.last_error] ?? '暂不可用'}</p>}
        <p>升级缓存上限 {formatBytes(cache.limit_bytes)}，命中 {cache.hits ?? '—'} 次，未命中 {cache.misses ?? '—'} 次。缓存卷可能与数据库不在同一磁盘。</p>
        <p>{db.wal_generated_bytes != null ? `集群累计生成 WAL ${formatBytes(db.wal_generated_bytes)}，统计重置于 ${formatDateTime(db.wal_stats_reset_at)}。生成量不等于当前保留量。` : '集群 WAL 生成统计不可用。'}</p>
        <p>WAL 目录、日志、附件和备份的实际占用需在对应存储上核对。这里不扫描宿主机目录，也不将这些未知量计为零。</p>
      </details>
    </Panel>
    <Panel title="数据保留" meta={passStatus[r.status]}>
      {r.status === 'failed' && <p className="st-diag-warning">{faults[r.failure] ?? '最近一轮执行失败'}。{r.last_success_at && '下方保留上次已提交的结果。'}</p>}
      {r.cleanup_status === 'failed' && <p className="st-diag-warning">上次保留任务已提交，命令输出清理失败。</p>}
      {r.cleanup_status === 'canceled' && <p className="st-diag-warning">上次保留任务已提交，命令输出清理已取消。</p>}
      <Figures items={[
        ['最近开始', stamp(r.last_started_at)], ['本轮耗时', r.last_started_at ? `${r.duration_ms} ms` : null], ['最近成功', stamp(r.last_success_at)],
        ['上次压缩进度', r.more == null ? null : r.mode === 'legacy' ? '旧版策略' : r.more ? '还有批次待处理' : '该轮处理完成'],
      ]} />
      {r.last_success_at ? <>
        <p>{r.mode === 'telemetry' ? '分层保留 · 主机与心跳保留 72 小时明细，历史按窗口压缩。' : `旧版保留 · 主机明细 ${r.raw_days} 天，实时心跳 ${r.live_days} 天。`}探测 {r.raw_days} 天，日基线 {r.aggregate_days} 天。</p>
        <details><summary>上次提交 · {r.compact_only ? '续跑压缩' : '完整轮次'}</summary><Figures items={[
          ['清理心跳', r.deleted_heartbeats], ['清理主机样本', r.deleted_hosts], ['清理探测', r.deleted_probes], ['清理聚合桶', r.deleted_buckets],
          ['主机聚合行', r.aggregated_hosts], ['探测聚合行', r.aggregated_probes], ['清理命令输出', r.cleared_outputs],
        ]} /><p>待处理标记来自分批任务，不代表精确积压行数。</p></details>
      </> : <p>尚无成功提交，暂不判断生效策略和清理量。</p>}
    </Panel>
  </>
}

function Traffic({ data }: { data: CenterDiagnostics }) {
  const { sync: s, network: n } = data
  return <Panel title="应用流量" meta={s.window_seconds ? `近 ${s.window_seconds} 秒` : '刚启动'}>
    <Figures items={[
      ['同步上传', formatBytes(s.upload_bytes)], ['其中含补传的请求', formatBytes(s.backfill_bytes)], ['同步响应', formatBytes(s.response_bytes)], ['制品分发', formatBytes(s.release_bytes)],
    ]} />
    <p>仅统计应用实际读写的正文，不含请求头和传输开销。混合批次按整次请求计入含补传流量。制品请求 {s.release_requests} 次，响应写入错误 {s.release_write_errors} 次。</p>
    <details><summary>Center 网卡与计费口径</summary>
      {n.interfaces.length && n.interval_seconds > 0 ? <><p>{stamp(n.sampled_at)} · 过去 {n.interval_seconds.toFixed(1)} 秒平均速率{n.partial && '，仅部分接口可用'}</p>
        <Figures items={n.interfaces.map(i => [i.name, `收 ${formatBytesPerSecond(i.rx_bytes / n.interval_seconds)} · 发 ${formatBytesPerSecond(i.tx_bytes / n.interval_seconds)}`])} /></> : <p>{n.status === 'pending' ? '等待连续两次网卡采样。' : '本轮没有可比较的网卡样本。'}</p>}
      <p>这里是 Center 网络命名空间内的全部业务。监控页使用 Agent 选定的主机网卡，历史值仅按有效覆盖估算。两者与应用流量存在重叠，不能相加。计费以服务商为准。</p>
    </details>
  </Panel>
}

export default function CenterDiagnosticsSection() {
  const [data, setData] = useState<CenterDiagnostics | null>(null)
  const [failure, setFailure] = useState<'expired' | 'denied' | 'offline' | null>(null)
  const [busy, setBusy] = useState(false)
  const [restarted, setRestarted] = useState(false)
  const request = useRef<AbortController | null>(null)
  const { refresh } = useVisibleRefresh(async ({ isCurrent }) => {
    const controller = new AbortController()
    request.current = controller
    setBusy(true)
    try {
      const next = await getCenterDiagnostics(controller.signal)
      if (!isCurrent()) return
      setRestarted(!!data && data.started_at !== next.started_at)
      setData(next)
      setFailure(null)
    } catch (error) {
      if (!isCurrent()) return
      if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
        setData(null)
        setFailure(error.status === 401 ? 'expired' : 'denied')
      } else setFailure('offline')
    } finally {
      if (isCurrent()) setBusy(false)
    }
  }, { enabled: !failure || failure === 'offline' })
  useEffect(() => { void refresh(); return () => request.current?.abort() }, [refresh])
  if (failure === 'denied') return <div role="alert"><Forbidden kind="diagnostics" /></div>
  if (failure === 'expired') return <PageState kind="error" title="会话已过期，请重新登录" surface="empty" />
  const action = <Button className="st-diag-refresh" size="sm" aria-busy={busy} aria-disabled={busy} onClick={() => void refresh()}>{busy ? '刷新中…' : '刷新诊断'}</Button>
  if (!data) return failure ? <PageState kind="error" title="运行诊断暂不可用" description="无法读取 Center 状态。页面可见时会每 30 秒重试。" action={action} surface="empty" /> : <PageState kind="loading" title="正在读取运行诊断…" surface="empty" />
  const { receiver, alerts, sync } = data
  const warnings = [
    ['限流', sync.rate_limited], ['槽位不足', sync.capacity_exhausted], ['数据库错误', sync.database_errors],
    ['备份冻结', sync.frozen], ['内部错误', sync.internal_errors], ['停止接收', sync.stopping], ['响应写入错误', sync.write_errors],
  ].filter(([, count]) => count).map(([label, count]) => `${label} ${count} 次`)
  return <div className="st-stack st-diag">
    <Panel title={`Center ${data.version}`} action={action}>
      <div className="st-diag-line"><b className={receiver.status === 'healthy' ? 'st-ok' : 'st-diag-warning'}>{health[receiver.status]}</b>已运行 {duration(data.uptime_seconds)}<span>更新于 {stamp(data.observed_at)} · 可见时每 30 秒刷新</span></div>
      {failure && <p className="st-diag-warning" role="alert">刷新失败，当前显示上次成功读取的快照。</p>}
      {restarted && <p role="status">Center 已重启，进程统计和增长趋势已重新累计。</p>}
      {warnings.length > 0 && <p className="st-diag-warning">当前窗口 · {warnings.join('，')}。</p>}
      {alerts.queued > 0 && <p className="st-diag-warning">仍有 {alerts.queued} 个后台告警任务排队。请结合共享槽位、执行耗时和通知失败数检查处理压力。</p>}
      {alerts.queued === 0 && alerts.failed > 0 && <p>本次启动以来有 {alerts.failed} 个后台任务未成功，详见后台告警。</p>}
      <p>最近检查 {stamp(receiver.checked_at)}{receiver.healthy_since && ` · 连续健康始于 ${stamp(receiver.healthy_since)}`}{receiver.last_fault && ` · 最近异常 ${faults[receiver.last_fault] ?? '接收异常'}（${stamp(receiver.last_fault_at)}）`}</p>
    </Panel>
    <Capacity data={data} stale={!!failure} />
    <Storage data={data} />
    <Traffic data={data} />
  </div>
}
