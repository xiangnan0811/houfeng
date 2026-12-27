import { Fragment, type RefObject } from 'react'
import { Link } from 'react-router-dom'

import { visualAttrs } from '../../ui/visualAttrs'

import { Badge, ColumnResizeHandle, Hostname, Timestamp, isInteractiveRowTarget } from '../../components/atoms'
import type { AssetContextForTarget, TargetRecord } from '../../lib/types'
import { useColumnWidths } from '../../lib/useColumnWidths'
import {
  assetContextHasAttention,
  assetContextMessage,
  assetContextPrimarySummary,
  subscriptionStateLabel,
  vpsLifecycleLabel,
} from '../assetContextSummary'
import { HourBars } from './HourBars'
import { clock, hourRange, lastSampledHour, latencyTone, latestHour, type LatencyHours } from './latency'
import {
  isAbnormalTarget,
  targetAttentionBadges,
  targetCoverageNotices,
  targetHealthBadge,
  targetKnownHealthNote,
  targetTypePresentation,
} from './targetHelpers'

// 默认列宽之和须小于 1101px 视口的内容宽度，其余空间按比例分配。
const WIDTHS = [34, 180, 56, 200, 206, 80, 119]
const HOUR = 3_600_000

export type WallRow = { target: TargetRecord; hours: LatencyHours | null }

type TargetsWallProps = {
  rows: WallRow[]
  trendState: 'loading' | 'unavailable' | 'ready'
  /** When the hourly series was read: the right edge of the shared axis. */
  axisEnd: number
  hour: number | null
  onHour: (hour: number | null) => void
  pointedId: string | null
  onPoint: (id: string | null) => void
  assetContexts: Map<string, AssetContextForTarget>
  selectedIds: string[]
  allSelected: boolean
  someSelected: boolean
  selectAllRef: RefObject<HTMLInputElement | null>
  onToggle: (id: string) => void
  onToggleAll: (checked: boolean) => void
  locked: boolean
  linkState: unknown
  onOpen: (target: TargetRecord) => void
}

export function TargetsWall({
  rows, trendState, axisEnd, hour, onHour, pointedId, onPoint, assetContexts,
  selectedIds, allSelected, someSelected, selectAllRef, onToggle, onToggleAll, locked, linkState, onOpen,
}: TargetsWallProps) {
  const { widths, startResize } = useColumnWidths('targets-wall', WIDTHS)
  // A type every row shares is a fact about the list, not about the row.
  const types = new Set(rows.map(({ target }) => target.target_type))
  const mixed = types.size > 1
  const heads = ['入口', '分组', '状态', null, hour == null ? '最近 1h' : clock(axisEnd - (24 - hour) * HOUR), '关联 VPS']
  return (
    <div className="tg-wall" role="region" aria-label="入口清单" tabIndex={0}>
      <table className={`tg-table${selectedIds.length > 0 ? ' is-picking' : ''}`}>
        <colgroup>{widths.map((width, index) => <col key={index} width={width} />)}</colgroup>
        <thead>
          <tr>
            <th scope="col">
              <input
                type="checkbox"
                checked={allSelected}
                disabled={locked}
                ref={(node) => { selectAllRef.current = node; if (node) node.indeterminate = someSelected }}
                onChange={(event) => onToggleAll(event.target.checked)}
                aria-label="全选可见目标"
              />
            </th>
            {heads.map((label, index) => (
              <th key={index} scope="col" className={index === 4 ? `is-reading${hour == null ? '' : ' is-hour'}` : undefined}>
                {label ?? <HourAxis axisEnd={axisEnd} hour={hour} />}
                {index < heads.length - 1 ? <ColumnResizeHandle onDragStart={(clientX) => startResize(index + 1, clientX)} /> : null}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map(({ target, hours }) => {
            const retired = target.lifecycle_status === 'retired'
            const quiet = retired || target.run_status !== '启用'
            const abnormal = isAbnormalTarget(target)
            const reading = hour == null ? latestHour(hours) : hours?.[hour] ?? null
            const hasAnySample = hours != null && hours.some((value) => value != null)
            const isGap = reading == null && hasAnySample
            const lastSample = isGap && hour == null ? lastSampledHour(hours) : null
            const gapTitle = !isGap
              ? undefined
              : hour != null
                ? `${hourRange(axisEnd, hour)} 采样缺口`
                : lastSample
                  ? `最近一小时采样缺口；最后有样本 ${hourRange(axisEnd, lastSample.index)}（${lastSample.value.toFixed(1)} ms）`
                  : '最近一小时采样缺口'
            const type = targetTypePresentation(target.target_type)
            const selected = selectedIds.includes(target.target_id)
            return (
              <Fragment key={target.target_id}>
                {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                <tr
                  tabIndex={0}
                  className={[
                    abnormal && `is-abnormal is-${targetHealthBadge(target)?.tone}`,
                    retired && 'is-retired',
                    selected && 'is-selected',
                    pointedId === target.target_id && 'is-pointed',
                  ].filter(Boolean).join(' ')}
                  onMouseEnter={() => onPoint(target.target_id)}
                  onMouseLeave={() => onPoint(null)}
                  onClick={(event) => {
                    if (!locked && !isInteractiveRowTarget(event.target)) onOpen(target)
                  }}
                  onKeyDown={(event) => {
                    if (isInteractiveRowTarget(event.target) || (event.key !== 'Enter' && event.key !== ' ')) return
                    event.preventDefault()
                    if (!locked) onOpen(target)
                  }}
                >
                  <td className="tg-cell-pick">
                    <input type="checkbox" checked={selected} disabled={locked || retired} onChange={() => onToggle(target.target_id)} aria-label={`选择 ${target.name}`} />
                  </td>
                  <td className="tg-cell-name">
                    {locked
                      ? <span className="tg-name" aria-disabled="true">{target.name}</span>
                      : <Link className="tg-name" to={`/targets/${target.target_id}`} state={linkState}>{target.name}</Link>}
                    <Hostname>{target.base_port ? `${target.host}:${target.base_port}` : target.host}</Hostname>
                  </td>
                  <td>
                    <span>{target.group || '未分组'}</span>
                    {mixed ? <small title={type.raw ?? undefined}>{type.label}</small> : <span className="visually-hidden">{type.label}</span>}
                  </td>
                  <td><StatusCell target={target} /></td>
                  <td className="tg-cell-bars">
                    {trendState === 'ready'
                      ? <HourBars hours={hours} quiet={quiet} hour={hour} onHour={onHour} />
                      : <span className="tg-bars tg-bars--none">{trendState === 'loading' ? '正在加载趋势…' : '趋势不可用'}</span>}
                  </td>
                  <td
                    className={`tg-cell-reading${reading == null ? (isGap ? ' is-gap' : '') : quiet ? '' : ` is-${latencyTone(reading)}`}`}
                    title={gapTitle}
                  >
                    {reading == null ? (
                      <>
                        <span>—</span>
                        {isGap ? <small className="tg-reading-gap">采样缺口</small> : null}
                      </>
                    ) : <>{reading.toFixed(1)}<i>ms</i></>}
                  </td>
                  <td><AssetCell context={assetContexts.get(target.target_id)} linkState={linkState} /></td>
                </tr>
              </Fragment>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function HourAxis({ axisEnd, hour }: { axisEnd: number; hour: number | null }) {
  return (
    <span className="tg-axis" aria-label="近 24 小时延迟">
      {[0, 8, 16].map((at) => (
        <span key={at} className={hour == null ? '' : 'is-dim'} {...visualAttrs({ left: `${(at / 24) * 100}%` })}>{clock(axisEnd - (24 - at) * HOUR)}</span>
      ))}
      <span className={hour == null ? 'is-end' : 'is-end is-dim'} title="趋势请求时间">{clock(axisEnd)}</span>
      {hour == null ? null : <b {...visualAttrs({ left: `${Math.min(80, Math.max(20, ((hour + 0.5) / 24) * 100))}%` })}>{hourRange(axisEnd, hour)}</b>}
    </span>
  )
}

/** Two lines: what is wrong (or that nothing is), then the evidence behind it. */
function StatusCell({ target }: { target: TargetRecord }) {
  const retired = target.lifecycle_status === 'retired'
  const activeRun = !retired && target.run_status === '启用'
  const rawIssue = retired ? '' : target.current_primary_issue_summary.trim()
  const activeIssue = activeRun ? rawIssue : ''
  const preControlIssue = !retired && !activeRun && rawIssue
    ? `${target.run_status === '维护中' ? '维护前异常' : '暂停前异常'}：${rawIssue}`
    : ''
  const gaps = targetCoverageNotices(target).map((notice) => notice.title).join('，')
  const known = targetKnownHealthNote(target)
  const badges = targetAttentionBadges(target)
  // Fresh evidence is the normal case; beside an abnormal state it only repeats the timestamp below.
  const shown = badges.length > 1 ? badges.filter((badge) => badge.tone !== 'normal') : badges
  const coverage = `启用探测项 ${target.enabled_probe_count} · 可接收实例 ${target.matching_executor_count}`
  const second = gaps || (known && !activeIssue ? known : '')
  const calm = shown.length === 1 && shown[0]!.tone === 'normal' && !activeIssue && !second && !preControlIssue && !target.last_failure_at && target.last_success_at
  if (calm) {
    return (
      <div className="tg-status is-calm" title={coverage}>
        <span className="visually-hidden">{shown[0]!.label}</span>
        <span><Timestamp value={target.last_success_at!} mode="relative" />成功</span>
      </div>
    )
  }
  return (
    <div className="tg-status" title={[coverage, activeIssue || preControlIssue, known].filter(Boolean).join('\n')}>
      <span className="tg-status__line">
        {shown.map((badge) => <Badge key={badge.label} variant="state" tone={badge.tone}>{badge.label}</Badge>)}
        {activeIssue ? <strong>{activeIssue}</strong> : null}
        {activeRun && target.current_active_incident_count > 1 ? <b>共 {target.current_active_incident_count} 项</b> : null}
      </span>
      {second ? <em>{second}</em> : preControlIssue ? (
        <small className="tg-status__pre">{preControlIssue}</small>
      ) : (
        <small>
          {target.last_failure_at
            ? <>失败 <Timestamp value={target.last_failure_at} mode="relative" />{target.last_success_at ? <>，上次成功 <Timestamp value={target.last_success_at} mode="relative" /></> : null}</>
            : target.last_success_at ? <>成功 <Timestamp value={target.last_success_at} mode="relative" /> · {target.matching_executor_count} 台实例</> : '尚无观测'}
        </small>
      )}
    </div>
  )
}

function AssetCell({ context, linkState }: { context: AssetContextForTarget | undefined; linkState: unknown }) {
  const primary = assetContextPrimarySummary(context)
  if (!context || !primary) return <span className="tg-dim">未关联 VPS</span>
  const more = context.linked_vps_count - 1
  return (
    <>
      <Link className="tg-vps" to={`/vps/${primary.vps_id}`} state={linkState}>
        {primary.display_name}{more > 0 ? <i> +{more}</i> : null}
      </Link>
      {assetContextHasAttention(context)
        ? <small className="is-warn" title={assetContextMessage(context)}>{assetContextMessage(context)}</small>
        : primary.lifecycle_status === 'active' && primary.subscription_state === 'active'
          ? <span className="visually-hidden">订阅{subscriptionStateLabel(primary.subscription_state)}</span>
          : <small title={vpsLifecycleLabel(primary.lifecycle_status)}>{primary.lifecycle_status === 'active' ? '' : `${vpsLifecycleLabel(primary.lifecycle_status)}，`}订阅{subscriptionStateLabel(primary.subscription_state)}</small>}
    </>
  )
}
