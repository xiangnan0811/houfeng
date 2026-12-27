import { Link, useLocation } from 'react-router-dom'

import { Facts, Icon, Panel, State, type Tone } from '../../ui'
import { Hostname, Timestamp } from '../../components/atoms'
import { Button } from '../../components/atoms/Button'
import { targetFreshnessLabel } from '../../components/target-detail/observationFreshness'
import type { AssetContextForTarget, ProbeItemRecord, ProbeObservation, TargetObservationFreshness, TargetRecord } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { assetContextHasAttention, assetContextMessage, assetContextPrimarySummary, subscriptionStateLabel, vpsLifecycleLabel } from '../assetContextSummary'
import { targetTypePresentation } from '../targets/targetHelpers'

const FRESHNESS_TONES: Record<TargetObservationFreshness['state'], Tone> = {
  fresh: 'ok', pending: 'notice', partial: 'notice', uncovered: 'notice', stale: 'stale', unobserved: 'idle', inactive: 'idle',
}

type Props = {
  target: TargetRecord
  probeItems: ProbeItemRecord[]
  latestObservation: ProbeObservation | null
  assetContext: AssetContextForTarget | null
  assetContextError: string | null
  readOnly: boolean
  onEdit: () => void
}

/** What stands behind the entry: which machine serves it, who probes it, how it is filed. */
export function TargetProfile({ target, probeItems, latestObservation, assetContext, assetContextError, readOnly, onEdit }: Props) {
  const { copy, copied } = useCopyToClipboard()
  const type = targetTypePresentation(target.target_type)
  const freshness = target.observation_freshness
  const freshnessLabel = targetFreshnessLabel(freshness)
  const enabledProbeCount = probeItems.filter((item) => item.enabled).length
  const observationContext = latestObservation
    ? [latestObservation.maintenance_context && '维护上下文', latestObservation.is_backfilled && '回填记录'].filter(Boolean).join(' · ')
    : ''
  const labels = (values: string[]) => (values.length > 0 ? values.join('，') : '—')
  return (
    <Panel title="入口资料" action={readOnly ? null : <Button variant="ghost" size="sm" onClick={onEdit}><Icon name="edit" size={14} />编辑标签与备注</Button>}>
      <LinkedVps context={assetContext} error={assetContextError} />
      <Facts
        items={[
          { label: '执行标签', value: <>{labels(target.execution_monitoring_instance_labels)}<small className="hf-dim"> {target.matching_executor_count} 台实例可接收</small></> },
          { label: '运行状态', value: target.lifecycle_status === 'retired' ? '已退役' : target.run_status },
          { label: '探测项', value: probeItems.length === 0 ? '尚未配置' : <>{enabledProbeCount} 启用 <small className="hf-dim">/ {probeItems.length} 配置</small></> },
          { label: '观测新鲜度', value: freshnessLabel ? (
            <span title={`评估于 ${new Date(freshness.evaluated_at).toLocaleString('zh-CN')}`}>
              <State tone={freshness.state === 'partial' && freshness.stale_probe_count > 0 ? 'stale' : FRESHNESS_TONES[freshness.state]}>{freshnessLabel}</State>
              <small className="hf-dim"> {freshness.fresh_probe_count}/{freshness.enabled_probe_count} 项</small>
            </span>
          ) : '—' },
          { label: '最近观测', value: latestObservation ? (
            <>
              <Timestamp value={latestObservation.observed_at} mode="relative" />
              {observationContext ? <small className="hf-dim"> {observationContext}</small> : null}
            </>
          ) : '暂无' },
          { label: '最近成功', value: <Timestamp value={target.last_success_at} mode="relative" /> },
          { label: '最近失败', value: <Timestamp value={target.last_failure_at} mode="relative" /> },
          { label: '类型', value: <span title={type.raw ?? undefined}>{type.label}{type.raw ? <small className="hf-dim"> {type.raw}</small> : null}</span> },
          { label: '分组', value: target.group || '—' },
          { label: '标签', value: labels(target.labels) },
          { label: 'ID', value: (
            <button type="button" className="td-copy" onClick={() => void copy(target.target_id)} aria-label={`复制目标 ID ${target.target_id}`}>
              <Hostname truncate maxChars={16}>{target.target_id}</Hostname><Icon name={copied ? 'check' : 'copy'} size={13} />
            </button>
          ) },
          { label: '备注', wide: true, value: <span className="td-note">{target.note.trim() || '—'}</span> },
        ]}
      />
    </Panel>
  )
}

function LinkedVps({ context, error }: { context: AssetContextForTarget | null; error: string | null }) {
  const { state } = useLocation()
  const primary = assetContextPrimarySummary(context)
  if (!context || !primary) {
    return <p className="td-vps is-none" title={error ?? undefined}><Icon name={error ? 'alert' : 'unlink'} />{error ? '关联 VPS 暂不可用' : '未关联 VPS'}</p>
  }
  const attention = assetContextHasAttention(context)
  return (
    <div className="td-vps">
      <Icon name="server" />
      <span>
        <Link to={`/vps/${primary.vps_id}`} state={state}>{primary.display_name}</Link>
        <small className={attention ? 'is-warn' : undefined}>{attention ? assetContextMessage(context) : `${vpsLifecycleLabel(primary.lifecycle_status)}，订阅${subscriptionStateLabel(primary.subscription_state)}`}</small>
      </span>
      {context.linked_vps_count > 1 ? <small>共 {context.linked_vps_count} 台</small> : null}
      {attention ? <Link className="btn sm secondary" to={`/vps/${primary.vps_id}?workbench=cancellation`} state={state}>打开工作台</Link> : null}
    </div>
  )
}
