import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, useState, type RefObject } from 'react'

import { Facts, Icon, Menu, Panel, State, cx, type Tone } from '../../ui'
import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import { PageState } from '../../components/PageState'
import { SegmentedControl, Timestamp } from '../../components/atoms'
import { Button } from '../../components/atoms/Button'
import type { PendingProbeConfirmation } from '../../components/target-detail'
import { probeDeadlinePrefix, probeFreshnessStateLabel } from '../../components/target-detail/observationFreshness'
import { probeItemObservationEmptyCopy } from '../../components/target-detail/probeObservationGap'
import { formatConfigSummary } from '../../lib/format'
import type { ProbeItemRecord, ProbeObservation, ProbeObservationFreshness, TargetRecord } from '../../lib/types'
import { useWidth } from '../targets/latency'
import { LanePlot } from './LanePlot'
import {
  CADENCE_TEXT, RECENT_SAMPLE_LIMIT, WINDOW_MS, WINDOW_TEXT, axisTicks, buildLanes, clockText, computePlot, isFailure, momentText, plotY, probeAddress, probeExpectation, resultText,
  type Lane, type LaneTone, type TimeAxis,
} from './probeSeries'
import { TIME_WINDOW_ITEMS } from './targetDetailConstants'
import type { TimeWindow } from './types'

type ProbeLanesProps = {
  target: TargetRecord
  probeItems: ProbeItemRecord[]
  recentObservations: ProbeObservation[]
  observationsByProbe: Map<string, ProbeObservation[]>
  freshnessByProbe: Map<string, ProbeObservationFreshness>
  timeWindow: TimeWindow
  onTimeWindowChange: (value: TimeWindow) => void
  windowError: string | null
  onRetryWindow: (() => void) | undefined
  since: number | null
  readOnly: boolean
  actionsDisabled: boolean
  addDisabled: boolean
  mutationError: string | null
  pendingConfirmation: PendingProbeConfirmation | null
  confirmationDisabled: boolean
  addProbeButtonRef: RefObject<HTMLButtonElement | null>
  registerDeleteButtonRef: (probeItemId: string, element: HTMLButtonElement | null) => void
  onAdd: () => void
  onEdit: (item: ProbeItemRecord) => void
  onToggle: (item: ProbeItemRecord) => void
  onDelete: (item: ProbeItemRecord) => void
  onConfirmDelete: (item: ProbeItemRecord) => void
  onCancelDelete: (item: ProbeItemRecord) => void
}

/** Every probe on one shared clock: its latency, its availability and its controls live in the same row. */
export function ProbeLanes({
  target,
  probeItems,
  recentObservations,
  observationsByProbe,
  freshnessByProbe,
  timeWindow,
  onTimeWindowChange,
  windowError,
  onRetryWindow,
  since,
  readOnly,
  actionsDisabled,
  addDisabled,
  mutationError,
  pendingConfirmation,
  confirmationDisabled,
  addProbeButtonRef,
  registerDeleteButtonRef,
  onAdd,
  onEdit,
  onToggle,
  onDelete,
  onConfirmDelete,
  onCancelDelete,
}: ProbeLanesProps) {
  const { ref, width } = useWidth<HTMLDivElement>()
  const [hover, setHover] = useState<number | null>(null)
  const [openId, setOpenId] = useState<string | null>(null)
  const [mountNowMs] = useState(() => Date.now())
  const { oldest, newest } = useMemo(() => {
    let first: ProbeObservation | undefined
    let last: ProbeObservation | undefined
    let firstMs = Infinity
    let lastMs = -Infinity
    for (const observation of recentObservations) {
      const at = Date.parse(observation.observed_at)
      if (at < firstMs) { first = observation; firstMs = at }
      if (at > lastMs) { last = observation; lastMs = at }
    }
    return { oldest: first, newest: last }
  }, [recentObservations])
  // Anchor the axis to the snapshot's evaluation / newest observation time so historical snapshots stay inside the axis.
  const axis = useMemo<TimeAxis>(() => {
    const evaluatedMs = Date.parse(target.observation_freshness.evaluated_at)
    const newestMs = newest ? Date.parse(newest.observed_at) : Number.NaN
    const candidates = [evaluatedMs, newestMs].filter(Number.isFinite)
    const end = candidates.length > 0 ? Math.max(...candidates) : mountNowMs
    return { start: end - WINDOW_MS[timeWindow], end, window: timeWindow }
  }, [target.observation_freshness.evaluated_at, newest, timeWindow, mountNowMs])
  const lanes = useMemo(
    () => buildLanes(probeItems, recentObservations, observationsByProbe).sort((a, b) => Number(b.item.enabled) - Number(a.item.enabled)),
    [probeItems, recentObservations, observationsByProbe],
  )
  const live = lanes.filter((lane) => lane.samples.length > 0).length
  const height = live <= 1 ? 252 : live === 2 ? 176 : 148
  const pending = pendingConfirmation ? probeItems.find((item) => item.probe_item_id === pendingConfirmation.probeItemId) : undefined
  const backfilled = recentObservations.reduce((sum, observation) => sum + Number(observation.is_backfilled), 0)
  const limit = RECENT_SAMPLE_LIMIT[timeWindow]
  const mayBeTruncated = recentObservations.length >= limit
  const possibleCoverageStart = mayBeTruncated && oldest ? Date.parse(oldest.observed_at) : null

  return (
    <Panel
      title="探测"
      flush
      className="td-lanes"
      meta={(
        <div className="td-coverage">
          {newest && oldest ? (
            <span title={`${momentText(Date.parse(oldest.observed_at))} – ${momentText(Date.parse(newest.observed_at))}`}>
              最近返回 {recentObservations.length} 条观测{backfilled > 0 ? `，${backfilled} 条为回填` : ''}
            </span>
          ) : null}
          <span>
            {WINDOW_TEXT[timeWindow]}所有探测项共用最多 {limit} 条最近观测。
            {mayBeTruncated ? ` 已达上限${oldest ? `，${momentText(Date.parse(oldest.observed_at))} 之前可能未覆盖` : '，历史可能未完整覆盖'}。` : ''}
          </span>
        </div>
      )}
      action={(
        <>
          <SegmentedControl<TimeWindow>
            label="目标观测时间窗口"
            value={timeWindow}
            onChange={onTimeWindowChange}
            items={TIME_WINDOW_ITEMS}
          />
          {readOnly || probeItems.length === 0 ? null : (
            <Button ref={addProbeButtonRef} variant="secondary" size="sm" disabled={addDisabled} onClick={onAdd}>
              <Icon name="plus" size={14} />添加探测项
            </Button>
          )}
        </>
      )}
    >
      {windowError ? (
        <p className="td-line-error" role="alert">
          <span>{windowError}，仍显示{WINDOW_TEXT[timeWindow]}的数据。</span>
          {onRetryWindow ? <button type="button" className="btn sm ghost" aria-label="重试切换时间窗口" onClick={onRetryWindow}>重试</button> : null}
        </p>
      ) : null}
      {mutationError ? <p className="td-line-error" role="alert">{mutationError}</p> : null}
      {probeItems.length === 0 ? (
        <PageState
          kind="empty"
          surface="empty"
          title="目标尚未配置探测项"
          description="请为该入口添加至少一种观测方式。"
          action={readOnly ? null : <Button ref={addProbeButtonRef} disabled={addDisabled} onClick={onAdd}>添加探测项</Button>}
        />
      ) : (
        <div onMouseLeave={() => setHover(null)}>
          <div className="td-axis" aria-hidden="true">
            <span />
            <div ref={ref}>
              {axisTicks(axis).filter((tick) => {
                const x = ((tick.at - axis.start) / (axis.end - axis.start)) * width
                return width === 0 || (x >= 20 && x <= width - 64)
              }).map((tick) => <span key={tick.at} className={hover == null ? undefined : 'is-dim'} {...visualAttrs({ left: `${((tick.at - axis.start) / (axis.end - axis.start)) * 100}%` })}>{tick.label}</span>)}
              {hover == null ? <span className="is-now">{clockText(axis.end)}</span> : <b {...visualAttrs({ left: `clamp(40px, ${hover * 100}%, calc(100% - 40px))` })}>{momentText(axis.start + hover * (axis.end - axis.start))}</b>}
            </div>
          </div>
          {lanes.map((lane) => (
            <ProbeLane
              key={lane.item.probe_item_id}
              target={target}
              since={since}
              readOnly={readOnly}
              actionsDisabled={actionsDisabled}
              timeWindow={timeWindow}
              registerDeleteButtonRef={registerDeleteButtonRef}
              onEdit={onEdit}
              onToggle={onToggle}
              onDelete={onDelete}
              lane={lane}
              freshness={freshnessByProbe.get(lane.item.probe_item_id)}
              axis={axis}
              possibleCoverageStart={possibleCoverageStart}
              mayBeTruncated={mayBeTruncated}
              width={width}
              height={lane.samples.length > 0 ? height : 76}
              quiet={!lane.item.enabled || target.run_status !== '启用' || target.lifecycle_status === 'retired'}
              hover={hover}
              onHover={setHover}
              open={openId === lane.item.probe_item_id}
              onOpen={(open) => setOpenId(open ? lane.item.probe_item_id : null)}
            />
          ))}
        </div>
      )}
      {pending ? (
        <ActionConfirmationModal
          open
          title="确认删除探测项"
          current="当前：这条探测项仍属于当前目标。"
          result="操作后：这条观测方式会被移除。"
          impact="仅用于误建场景。删除后将停止观测，并删除该探测项的原始观测记录和每日聚合数据。"
          unchanged="不会删除目标，也不会删除既有事件。"
          confirmLabel="确认删除探测项"
          disabled={confirmationDisabled}
          onConfirm={() => onConfirmDelete(pending)}
          onCancel={() => onCancelDelete(pending)}
        >
          <p>{pending.probe_kind.toUpperCase()} · {formatConfigSummary(pending.config)}</p>
          {mutationError ? <p className="td-line-error" role="alert">{mutationError}</p> : null}
        </ActionConfirmationModal>
      ) : null}
    </Panel>
  )
}

type ProbeLaneProps = {
  target: TargetRecord
  since: number | null
  readOnly: boolean
  actionsDisabled: boolean
  timeWindow: TimeWindow
  registerDeleteButtonRef: (probeItemId: string, element: HTMLButtonElement | null) => void
  onEdit: (item: ProbeItemRecord) => void
  onToggle: (item: ProbeItemRecord) => void
  onDelete: (item: ProbeItemRecord) => void
  lane: Lane
  freshness: ProbeObservationFreshness | undefined
  axis: TimeAxis
  possibleCoverageStart: number | null
  mayBeTruncated: boolean
  width: number
  height: number
  quiet: boolean
  hover: number | null
  onHover: (fraction: number | null) => void
  open: boolean
  onOpen: (open: boolean) => void
}

const HEALTH_TONES: Record<string, LaneTone> = { 关注: 'notice', 告警: 'alert', 严重: 'critical' }
const FRESHNESS_TONES: Record<ProbeObservationFreshness['state'], Tone> = { fresh: 'ok', pending: 'notice', stale: 'stale' }

function ProbeLane({ lane, freshness, axis, possibleCoverageStart, mayBeTruncated, width, height, quiet, hover, onHover, open, onOpen, target, since, readOnly, actionsDisabled, timeWindow, registerDeleteButtonRef, onEdit, onToggle, onDelete }: ProbeLaneProps) {
  const { item, latest, samples } = lane
  const plot = useMemo(() => computePlot(lane, axis, width), [lane, axis, width])
  const failTone = HEALTH_TONES[target.current_health_status] ?? 'alert'
  const failed = latest != null && isFailure(latest)
  const reason = failed ? latest.error_summary?.trim() || latest.error_code?.trim() || resultText(latest.result_kind) : ''
  const kind = item.probe_kind.toUpperCase()
  const name = `探测项 ${item.probe_item_id} ${kind} ${formatConfigSummary(item.config)}`
  const observing = item.enabled && freshness

  const pointed = useMemo(() => {
    if (hover == null || plot.points.length === 0) return null
    const at = axis.start + hover * (axis.end - axis.start)
    if (possibleCoverageStart != null && at < possibleCoverageStart) return null
    return plot.points.reduce((best, point) => (Math.abs(point.at - at) < Math.abs(best.at - at) ? point : best))
  }, [hover, plot, axis, possibleCoverageStart])
  const pointedLeft = pointed ? ((pointed.at - axis.start) / (axis.end - axis.start)) * 100 : 0

  return (
    <section className={cx('td-lane', !item.enabled && 'is-off', samples.length === 0 && 'is-bare')} aria-label={name} data-tone={failTone}>
      <div className="td-lane__side">
        <div className="td-lane__name">
          <b>{kind}</b>
          <span title={probeExpectation(item)}>{probeAddress(item)}</span>
          {readOnly ? null : (
            <span ref={(node) => registerDeleteButtonRef(item.probe_item_id, node?.querySelector('button') ?? null)}>
              <Menu
                icon="more"
                size="sm"
                variant="ghost"
                ariaLabel={`操作 ${name}`}
                disabled={actionsDisabled}
                groups={[
                  { items: [
                    { label: '编辑', icon: 'edit', onSelect: () => onEdit(item) },
                    { label: item.enabled ? '停用' : '启用', icon: item.enabled ? 'pause' : 'play', onSelect: () => onToggle(item) },
                  ] },
                  { items: [{ label: '删除', icon: 'trash', danger: true, onSelect: () => onDelete(item) }] },
                ]}
              />
            </span>
          )}
        </div>
        {latest ? (
          <div className={cx('td-lane__read', failed && !quiet && 'is-fail')}>
            {latest.latency_ms == null ? resultText(latest.result_kind) : <>{latest.latency_ms}<small>ms</small></>}
            {latest.http_status != null ? <em>HTTP {latest.http_status}</em> : latest.tls_expiry_days != null ? <em>证书剩 {latest.tls_expiry_days} 天</em> : null}
          </div>
        ) : null}
        {reason && height > 140 ? <p className="td-lane__why" title={reason}>{reason}</p> : null}
        {!reason && lane.mean != null ? (
          <dl className="td-lane__stats" aria-label="返回样本统计">
            <div><dt>平均</dt><dd>{Math.round(lane.mean)}</dd></div>
            <div><dt>最高</dt><dd>{lane.high}</dd></div>
            <div><dt>失败</dt><dd>{lane.failed}</dd></div>
          </dl>
        ) : null}
        <div className="td-lane__state">
          {!item.enabled ? <State tone="idle">已停用</State>
            : observing ? <State tone={FRESHNESS_TONES[freshness.state]}>{probeFreshnessStateLabel(freshness.state)}</State>
              : latest ? null : <State tone="idle">{mayBeTruncated ? '本次未返回观测' : probeItemObservationEmptyCopy(true).body}</State>}
          {latest?.maintenance_context || latest?.is_backfilled ? (
            <small className="hf-dim">{[latest.maintenance_context && '维护上下文', latest.is_backfilled && '回填记录'].filter(Boolean).join(' · ')}</small>
          ) : null}
          <button type="button" className="td-lane__more" aria-expanded={open} aria-label={`${open ? '收起' : '查看'}明细 ${name}`} onClick={() => onOpen(!open)}>
            明细<Icon name={open ? 'up' : 'down'} size={12} />
          </button>
        </div>
      </div>
      <div
        className="td-lane__plot"
        {...visualAttrs({ height })}
        onMouseMove={(event) => {
          const box = event.currentTarget.getBoundingClientRect()
          onHover(Math.max(0, Math.min(1, (event.clientX - box.left) / box.width)))
        }}
      >
        {samples.length === 0 ? (
          <p className="td-lane__none">
            {!item.enabled ? probeItemObservationEmptyCopy(false).body
              : mayBeTruncated ? `本次返回样本未包含此探测项${latest ? '；已有最近观测' : ''}，可能受返回上限影响`
                : latest ? '所选窗口未返回此探测项的观测；最近观测见明细' : `${WINDOW_TEXT[timeWindow]}没有返回此探测项的观测`}
          </p>
        ) : width > 0 ? (
          <>
            <LanePlot lane={lane} axis={axis} possibleCoverageStart={possibleCoverageStart} width={width} height={height} failTone={failTone} quiet={quiet} since={since} points={plot.points} top={plot.top} />
            {lane.mean == null ? <p className="td-lane__none">有观测，但没有带延迟的成功样本</p> : <span className="td-lane__top">{plot.top} ms</span>}
          </>
        ) : null}
        {hover == null ? null : <i className="td-cross" {...visualAttrs({ left: `${hover * 100}%` })} />}
        {pointed ? (
          <>
            {pointed.mean == null ? null : <i className={cx('td-point', pointed.failed > 0 && 'is-fail')} {...visualAttrs({ left: `${pointedLeft}%`, top: plotY(pointed.mean, plot.top, height) })} />}
            <span className={cx('td-tip', pointedLeft > 78 && 'is-left')} {...visualAttrs({ left: `${pointedLeft}%`, top: pointed.mean == null ? 20 : Math.max(4, Math.min(height - 58, plotY(pointed.mean, plot.top, height) - 34)) })}>
              <b>{pointed.mean == null ? '无延迟' : `${Math.round(pointed.mean)} ms`}</b>
              {pointed.failed > 0 ? <em>{pointed.total > 1 ? `${pointed.failed}/${pointed.total} 失败` : '失败'}</em> : pointed.total > 1 ? `${pointed.total} 次平均` : clockText(pointed.at)}
            </span>
          </>
        ) : null}
      </div>
      {open ? (
        <Facts
          className="td-lane__facts"
          columns={5}
          items={[
            { label: '判定条件', value: probeExpectation(item) },
            { label: '频率', value: <>{CADENCE_TEXT[item.frequency_tier]}{observing && freshness.effective_frequency_tier !== item.frequency_tier ? `，实际${CADENCE_TEXT[freshness.effective_frequency_tier]}` : ''}</> },
            { label: '超时', value: `${item.timeout_seconds} 秒` },
            { label: '返回样本延迟', value: lane.mean == null ? '—' : `平均 ${Math.round(lane.mean)}，最高 ${lane.high} ms` },
            { label: '返回样本数量', value: samples.length === 0 ? '—' : `${samples.length} 次，来自 ${lane.instances} 台实例` },
            { label: '最近观测', value: <Timestamp value={latest?.observed_at} mode="relative" /> },
            { label: '最近有效观测', value: observing && freshness.last_observed_at ? <Timestamp value={freshness.last_observed_at} mode="relative" /> : '—' },
            { label: '期限', value: observing ? <span title={freshness.deadline_at}>{probeDeadlinePrefix(freshness.state)} {momentText(Date.parse(freshness.deadline_at))}</span> : '—' },
            { label: '最近结果', value: latest ? [resultText(latest.result_kind), latest.maintenance_context && '维护上下文', latest.is_backfilled && '回填记录'].filter(Boolean).join('，') : '—' },
            latest && (reason || !['success', 'failure', 'timeout'].includes(latest.result_kind))
              ? { label: '诊断信息', wide: true, value: [['success', 'failure', 'timeout'].includes(latest.result_kind) ? '' : latest.result_kind, reason].filter(Boolean).join(' · ') }
              : null,
          ]}
        />
      ) : null}
    </section>
  )
}
