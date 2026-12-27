import { useState, type ReactNode } from 'react'

import { Notice, toneOf, type Tone } from '../../ui'
import { Button } from '../../components/atoms/Button'
import { historicalNormalEvidenceNotice, targetFreshnessLabel } from '../../components/target-detail/observationFreshness'
import { formatElapsedSince } from '../../lib/format'
import type { ActiveIncidentRecord, TargetRecord } from '../../lib/types'
import { targetCoverageNotices } from '../targets/targetHelpers'

type Props = {
  target: TargetRecord
  firstIncident: ActiveIncidentRecord | undefined
  runtimeError: string | null
  onOpenIncidents: () => void
}

/** The verdict on this entry. The most pressing line shows; anything else waits behind a count. */
export function TargetDetailNotices({ target, firstIncident, runtimeError, onOpenIncidents }: Props) {
  const [expanded, setExpanded] = useState(false)
  const retired = target.lifecycle_status === 'retired'
  const lines: Array<{ key: string; tone: Tone; title: string; detail?: ReactNode; action?: ReactNode }> = []

  if (runtimeError) lines.push({ key: 'runtime', tone: 'critical', title: runtimeError })
  const enabled = !retired && target.run_status === '启用'
  const more = target.current_active_incident_count - 1
  if (enabled && target.current_active_incident_count > 0) {
    const tone = toneOf(target.current_health_status)
    lines.push({
      key: 'incidents',
      tone: tone === 'critical' || tone === 'notice' ? tone : 'alert',
      title: target.current_primary_issue_summary || '存在活跃异常',
      detail: [firstIncident && `已持续 ${formatElapsedSince(firstIncident.started_at)}`, more > 0 && `另有 ${more} 项活跃异常`].filter(Boolean).join('，'),
      action: <Button variant="ghost" size="sm" onClick={onOpenIncidents}>查看异常</Button>,
    })
  }
  if (retired) {
    lines.push({ key: 'retired', tone: 'idle', title: '目标已退出当前工作集', detail: '历史观测保留；恢复到暂停后才可显式启用探测' })
  } else if (target.run_status === '维护中') {
    lines.push({ key: 'maintenance', tone: 'maintenance', title: '维护中，异常通知已抑制', detail: '观测仍可继续，探测空窗按维护解读' })
    if (target.current_active_incident_count > 0) {
      lines.push({
        key: 'pre-maintenance-incidents',
        tone: 'maintenance',
        title: `维护前异常：${target.current_primary_issue_summary || '存在未收敛异常'}`,
        detail: [more > 0 && `共 ${target.current_active_incident_count} 项`, '维护期间不作当前异常判定，通知已抑制'].filter(Boolean).join('，'),
        action: <Button variant="ghost" size="sm" onClick={onOpenIncidents}>查看异常</Button>,
      })
    }
  } else if (target.run_status === '暂停') {
    lines.push({ key: 'pause', tone: 'idle', title: '入口探测已暂停', detail: '不会产生新的探测观测或通知' })
    if (target.current_active_incident_count > 0) {
      lines.push({
        key: 'pre-pause-incidents',
        tone: 'idle',
        title: `暂停前异常：${target.current_primary_issue_summary || '存在未收敛异常'}`,
        detail: [more > 0 && `共 ${target.current_active_incident_count} 项`, '暂停期间不作当前异常判定'].filter(Boolean).join('，'),
        action: <Button variant="ghost" size="sm" onClick={onOpenIncidents}>查看异常</Button>,
      })
    }
  }
  for (const notice of targetCoverageNotices(target)) lines.push({ key: notice.key, tone: 'notice', title: notice.title, detail: notice.detail })
  const evidence = historicalNormalEvidenceNotice(target)
  if (evidence) lines.push({ key: 'historical-normal', tone: 'stale', title: evidence })
  const freshness = targetFreshnessLabel(target.observation_freshness)
  if (enabled && freshness && target.observation_freshness.stale_probe_count > 0 && target.current_active_incident_count > 0) {
    lines.push({ key: 'freshness', tone: 'stale', title: freshness, detail: '活跃异常仍以最近已知健康为准' })
  }

  const [first, ...rest] = lines
  if (!first) return null
  const shown = expanded ? lines : [first]
  return (
    <div className="td-notices">
      {shown.map((line) => (
        <Notice
          key={line.key}
          tone={line.tone}
          action={(
            <>
              {line.action}
              {line === first && rest.length > 0 ? (
                <Button variant="ghost" size="sm" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>{expanded ? '收起' : `另有 ${rest.length} 条`}</Button>
              ) : null}
            </>
          )}
        >
          <b>{line.title}</b>{line.detail ? <span>{line.detail}</span> : null}
        </Notice>
      ))}
    </div>
  )
}
