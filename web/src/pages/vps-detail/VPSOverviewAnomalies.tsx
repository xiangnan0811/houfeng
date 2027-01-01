import { Link, useLocation } from 'react-router-dom'
import { Icon, type IconName, type Tone } from '../../ui'

import { Button, Timestamp } from '../../components/atoms'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type { VPSOverviewAnomaly, VPSOverviewAnomalyAction } from '../../lib/types'
import {
  overviewAnomalyDetailPresentation,
  overviewAnomalySourcePresentation,
  overviewUnlinkedAnomalyCopy,
  type DiagnosticNote,
} from '../../lib/vpsOverviewPresentation'
import { VPSDiagnostics } from './VPSObservationRows'
import { isVPSOverviewWriteCommand, resolveVPSOverviewAnomalyDestination, type VPSOverviewCommand } from './vpsOverviewDestination'

type Props = {
  vpsId: string
  anomalies: VPSOverviewAnomaly[]
  /** 监控分区因心跳超时陈旧时的最后在线时间；存在时健康异常按“心跳过期”陈述。 */
  heartbeatLostSince?: string | null
  onCommand: (command: VPSOverviewCommand) => void
}

const SEVERITY: Record<string, { tone: Tone; icon: IconName }> = {
  critical: { tone: 'critical', icon: 'critical' },
  warning: { tone: 'alert', icon: 'alert' },
  notice: { tone: 'notice', icon: 'info' },
  info: { tone: 'idle', icon: 'info' },
}

const HEALTH_RULE = 'monitoring.health.abnormal.v1'
const INCIDENTS_RULE = 'monitoring.incidents.open.v1'

export function VPSOverviewAnomalies({ vpsId, anomalies: source, heartbeatLostSince = null, onCommand }: Props) {
  if (source.length === 0) return null
  // 健康异常与它引发的未关闭事件是同一件事：合成一条，两个入口都留下。
  const hasHealth = source.some((anomaly) => anomaly.rule_id === HEALTH_RULE)
  const incidents = hasHealth && heartbeatLostSince ? source.find((anomaly) => anomaly.rule_id === INCIDENTS_RULE) ?? null : null
  const anomalies = incidents ? source.filter((anomaly) => anomaly !== incidents) : source

  return (
    <section className="hf-panel is-flush as-alerts" aria-labelledby="vps-overview-anomalies-title">
      <h2 id="vps-overview-anomalies-title" className="visually-hidden">需要关注</h2>
      <ul>
        {anomalies.map((anomaly) => {
          const isHealth = anomaly.rule_id === HEALTH_RULE
          const lost = isHealth && heartbeatLostSince !== null
          const folded = isHealth ? incidents : null
          const unlinked = anomaly.rule_id === 'monitoring.unlinked.v1' ? overviewUnlinkedAnomalyCopy(anomaly) : null
          const from = overviewAnomalySourcePresentation(anomaly.source)
          const detail = !unlinked && anomaly.detail ? overviewAnomalyDetailPresentation(anomaly.rule_id, anomaly.detail) : null
          const diagnostics: DiagnosticNote[] = [
            ...(unlinked?.diagnostics ?? detail?.diagnostics ?? []),
            ...(lost && detail?.summary ? [{ label: '监控判断', detail: detail.summary }] : []),
            ...from.diagnostics,
          ]
          const { tone, icon } = SEVERITY[anomaly.severity] ?? SEVERITY.info!
          const note = unlinked ? unlinked.impact ?? unlinked.reason : lost ? null : folded ? folded.title : detail?.summary
          const showSource = !unlinked && !folded && from.summary && !anomaly.title.includes(from.summary)
          const actions = (
            <div className="as-alert__actions">
              {anomaly.primary_action ? <AnomalyAction vpsId={vpsId} ruleId={anomaly.rule_id} action={anomaly.primary_action} onCommand={onCommand} /> : null}
              {anomaly.secondary_actions.map((action) => (
                <AnomalyAction key={action.id} vpsId={vpsId} ruleId={anomaly.rule_id} action={action} onCommand={onCommand} />
              ))}
              {folded?.primary_action ? <AnomalyAction vpsId={vpsId} ruleId={folded.rule_id} action={folded.primary_action} onCommand={onCommand} /> : null}
            </div>
          )
          return (
            <li key={anomaly.rule_id} className="as-alert" data-tone={lost ? 'stale' : tone}>
              <Icon name={lost ? 'clock' : icon} size={18} />
              <div className="as-alert__body">
                <h3>{lost ? '心跳过期' : anomaly.title}</h3>
                {lost && heartbeatLostSince
                  ? <p>最后心跳 <Timestamp value={heartbeatLostSince} mode="relative" />，此后未收到新的可信实时心跳。{folded ? folded.title : ''}</p>
                  : note || showSource ? <p>{[note, showSource ? from.summary : null].filter(Boolean).join(' · ')}</p> : null}
                <VPSDiagnostics items={diagnostics} />
                {folded ? actions : null}
              </div>
              {folded ? null : actions}
            </li>
          )
        })}
      </ul>
    </section>
  )
}

function AnomalyAction({ vpsId, ruleId, action, onCommand }: {
  vpsId: string
  ruleId: string
  action: VPSOverviewAnomalyAction
  onCommand: (command: VPSOverviewCommand) => void
}) {
  const location = useLocation()
  const destination = resolveVPSOverviewAnomalyDestination(vpsId, ruleId, action)

  if (destination?.kind === 'route') {
    return <Link className="btn sm secondary" to={destination.to} {...(destination.to.startsWith('/vps/') ? { state: location.state } : {})}>{action.label}</Link>
  }
  if (destination?.kind === 'command') {
    const blocked = READ_ONLY_PREVIEW && isVPSOverviewWriteCommand(destination.command)
    return (
      <Button
        size="sm"
        variant="secondary"
        {...(blocked ? { disabled: true, title: ruleId === 'monitoring.unlinked.v1' ? '只读预览不能接入监控实例。' : '只读预览不可写入。' } : {})}
        onClick={() => onCommand(destination.command)}
      >
        {action.label}
      </Button>
    )
  }
  return <span className="btn sm secondary" aria-disabled="true">{action.label}</span>
}
