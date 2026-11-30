import type { ReactNode } from 'react'

import { ObservabilityNotice, type ObservabilityTone } from '../../components/observability'
import { Button } from '../../components/atoms/Button'
import { MonoDigits } from '../../components/atoms/Mono'
import { Timestamp } from '../../components/atoms'
import { historicalNormalEvidenceNotice, targetFreshnessLabel } from '../../components/target-detail/observationFreshness'
import { formatElapsedSince } from '../../lib/format'
import type { ActiveIncidentRecord, TargetRecord } from '../../lib/types'
import { targetCoverageNotices } from '../targets/targetHelpers'

type NoticeTone = ObservabilityTone

function NoticeRow({
  tone,
  mark,
  title,
  detail,
  action,
  role = 'status',
}: {
  tone: NoticeTone
  mark: string
  title: string
  detail?: ReactNode
  action?: ReactNode
  role?: 'status' | 'alert'
}) {
  return (
    <ObservabilityNotice
      tone={tone}
      mark={mark}
      title={title}
      detail={detail}
      action={action}
      role={role}
    />
  )
}

type Props = {
  target: TargetRecord
  incidents: ActiveIncidentRecord[]
  incidentsError?: string | null
  incidentsRetrying?: boolean
  onRetryIncidents?: () => void
  runtimeError: string | null
  projectionRefreshFailedAt: string | null
  onRetryProjection?: () => void
  windowError?: string | null
  onRetryWindow?: () => void
  onOpenEvents: () => void
}

export function TargetDetailNotices({
  target,
  incidents,
  incidentsError = null,
  incidentsRetrying = false,
  onRetryIncidents,
  runtimeError,
  projectionRefreshFailedAt,
  onRetryProjection,
  windowError,
  onRetryWindow,
  onOpenEvents,
}: Props) {
  const retryProjection = onRetryProjection
  const resolvedWindowError = windowError ?? null
  const retryWindow = onRetryWindow
  const rows: Array<{ key: string; node: ReactNode }> = []
  const firstIncident = [...incidents].sort(
    (a, b) => new Date(a.started_at).getTime() - new Date(b.started_at).getTime(),
  )[0]
  const health = target.current_health_status
  if (target.lifecycle_status !== 'retired' && target.current_active_incident_count > 0) {
    const tone: NoticeTone = health === '严重' ? 'critical' : health === '关注' ? 'notice' : 'alert'
    const mark = health === '严重' || health === '关注' || health === '告警' ? health : '告警'
    rows.push({
      key: 'incidents',
      node: (
        <NoticeRow
          tone={tone}
          mark={mark}
          title={target.current_primary_issue_summary || '存在活跃异常'}
          detail={
            <>
              活跃 <MonoDigits>{target.current_active_incident_count}</MonoDigits>
              {firstIncident ? (
                <>
                  {' · 已持续 '}
                  <MonoDigits>{formatElapsedSince(firstIncident.started_at)}</MonoDigits>
                </>
              ) : null}
            </>
          }
          action={<Button variant="ghost" size="sm" onClick={onOpenEvents}>查看事件</Button>}
          role="alert"
        />
      ),
    })
  }
  if (target.lifecycle_status === 'retired') {
    rows.push({ key: 'retired', node: <NoticeRow tone="offline" mark="已退役" title="目标已退出当前工作集" detail="历史观测保留；恢复到暂停后才可显式启用探测" /> })
  } else if (target.run_status === '维护中') {
    rows.push({
      key: 'maintenance',
      node: (
        <NoticeRow
          tone="maintenance"
          mark="维护中"
          title="探测空窗应按维护上下文解读"
          detail="观测可以继续，异常通知已抑制"
        />
      ),
    })
  } else if (target.run_status === '暂停') {
    rows.push({
      key: 'pause',
      node: (
        <NoticeRow
          tone="offline"
          mark="暂停"
          title="入口探测已暂停"
          detail="不会产生新的探测观测或通知"
        />
      ),
    })
  }
  for (const notice of targetCoverageNotices(target)) {
    rows.push({
      key: notice.key,
      node: (
        <NoticeRow
          tone="notice"
          mark="执行者"
          title={notice.title}
          detail={notice.detail}
        />
      ),
    })
  }
  if (incidentsError) {
    rows.push({
      key: 'incidents-error',
      node: (
        <NoticeRow
          tone="alert"
          mark="加载失败"
          title="活跃异常暂不可用"
          detail={incidentsError}
          action={
            onRetryIncidents ? (
              <Button
                variant="ghost"
                size="sm"
                disabled={incidentsRetrying}
                onClick={onRetryIncidents}
                aria-label="重试加载活跃异常"
              >
                {incidentsRetrying ? '重试中…' : '重试'}
              </Button>
            ) : null
          }
          role="alert"
        />
      ),
    })
  }
  if (runtimeError) {
    rows.push({
      key: 'runtime',
      node: (
        <NoticeRow
          tone="alert"
          mark="运行控制"
          title={runtimeError}
          role="alert"
        />
      ),
    })
  }
  const evidenceNotice = historicalNormalEvidenceNotice(target)
  if (evidenceNotice) {
    rows.push({
      key: 'historical-normal',
      node: (
        <NoticeRow
          tone="notice"
          mark="最近已知"
          title={evidenceNotice}
          detail="健康状态保留最近一次已知结果，当前观测证据不足。"
        />
      ),
    })
  }
  const freshnessLabel = targetFreshnessLabel(target.observation_freshness)
  if (freshnessLabel && target.observation_freshness.stale_probe_count > 0 && target.current_active_incident_count > 0) {
    rows.push({
      key: 'freshness-overlap',
      node: (
        <NoticeRow
          tone="alert"
          mark="观测"
          title={freshnessLabel}
          detail="活跃异常仍以最近已知健康为准。"
        />
      ),
    })
  }
  if (resolvedWindowError) {
    rows.push({
      key: 'window-error',
      node: (
        <NoticeRow
          tone="alert"
          mark="时间窗口"
          title={resolvedWindowError}
          detail="仍显示最近一次成功加载的观测数据。"
          action={
            retryWindow ? (
              <Button variant="ghost" size="sm" onClick={retryWindow} aria-label="重试切换时间窗口">
                重试
              </Button>
            ) : null
          }
          role="alert"
        />
      ),
    })
  }
  if (projectionRefreshFailedAt) {
    rows.push({
      key: 'projection-refresh',
      node: (
        <NoticeRow
          tone="notice"
          mark="更新失败"
          title="更新失败，显示上次结果"
          detail={
            <>
              <Timestamp value={projectionRefreshFailedAt} mode="absolute" />
            </>
          }
          action={
            retryProjection ? (
              <Button variant="ghost" size="sm" onClick={retryProjection} aria-label="重试刷新目标">
                重试
              </Button>
            ) : null
          }
        />
      ),
    })
  }
  if (rows.length === 0) return null
  return (
    <div className="observability-notices">
      {rows.map((row) => (
        <div key={row.key}>{row.node}</div>
      ))}
    </div>
  )
}
