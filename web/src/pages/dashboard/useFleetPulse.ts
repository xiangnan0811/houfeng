import { useEffect, useState } from 'react'
import { resolveThresholds, type MetricThresholds } from '../../config/thresholds'
import { capabilityFlagsForSession, managementAccessForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { getSettings, listMonitoringInstances, listMonitoringInstanceSparklines, listTargetSparklines } from '../../lib/api'
import { getRecordTrashPolicy } from '../../lib/recordTrashPolicyApi'
import type { MonitoringInstanceRecord, MonitoringInstanceSparklinesResponse, TargetSparklinesResponse } from '../../lib/types'
import { readHeartbeatFreshnessPolicy } from '../monitoring/heartbeatFreshness'
import type { HeartbeatFreshnessPolicy } from '../monitoring/types'
import { recordTrashDashboardAttention, type RecordTrashDashboardAttention } from '../records/trash/recordTrashPresentation'

export type FleetPulse = {
  hosts: MonitoringInstanceRecord[] | null
  hostsReadAt: number | null
  hostTrendsReadAt: number | null
  targetTrendsReadAt: number | null
  hostsError: boolean
  hostTrends: MonitoringInstanceSparklinesResponse | null
  hostTrendsError: boolean
  targetTrends: TargetSparklinesResponse | null
  targetTrendsError: boolean
  thresholds: MetricThresholds | null
  heartbeatPolicy: HeartbeatFreshnessPolicy | null
  settingsResolved: boolean
}

const INITIAL_PULSE: FleetPulse = {
  hosts: null,
  hostsReadAt: null,
  hostTrendsReadAt: null,
  targetTrendsReadAt: null,
  hostsError: false,
  hostTrends: null,
  hostTrendsError: false,
  targetTrends: null,
  targetTrendsError: false,
  thresholds: null,
  heartbeatPolicy: null,
  settingsResolved: false,
}

/**
 * Auxiliary dashboard readings behind the dial and the queue.
 * Loaded once when enabled and on explicit user refresh/retry — never re-fetched in full on every 30s overview poll.
 */
export function useFleetPulse(enabled: boolean, reloadKey = 0): FleetPulse {
  const [pulse, setPulse] = useState<FleetPulse>(INITIAL_PULSE)
  const [previous, setPrevious] = useState({ enabled, reloadKey })
  if (previous.enabled !== enabled || previous.reloadKey !== reloadKey) {
    setPrevious({ enabled, reloadKey })
    setPulse(INITIAL_PULSE)
  }
  useEffect(() => {
    if (!enabled) return
    let live = true
    const put = (patch: Partial<FleetPulse>) => { if (live) setPulse(now => ({ ...now, ...patch })) }
    listMonitoringInstances()
      .then(rows => put({
        hostsReadAt: Date.now(),
        hosts: rows.filter(m => !m.archived_at && m.lifecycle_status !== '已退役' && m.is_current !== false && m.vps_lifecycle_status !== 'archived'),
        hostsError: false,
      }))
      .catch(() => put({ hostsError: true }))
    listMonitoringInstanceSparklines(['cpu_usage_pct', 'mem_used_pct', 'disk_used_pct'])
      .then(hostTrends => put({ hostTrends, hostTrendsReadAt: Date.now(), hostTrendsError: false }))
      .catch(() => put({ hostTrendsError: true }))
    listTargetSparklines()
      .then(targetTrends => put({ targetTrends, targetTrendsReadAt: Date.now(), targetTrendsError: false }))
      .catch(() => put({ targetTrendsError: true }))
    getSettings()
      .then(settings => put({
        thresholds: resolveThresholds(settings.incident_defaults),
        heartbeatPolicy: readHeartbeatFreshnessPolicy(settings.incident_defaults),
        settingsResolved: true,
      }))
      .catch(() => put({ heartbeatPolicy: null, settingsResolved: true }))
    return () => { live = false }
  }, [enabled, reloadKey])
  return enabled ? pulse : INITIAL_PULSE
}

/** 回收站提醒：只有可管理回收站、自动清理已启用、宽限期内仍有到期或超容量记录时返回；读取失败时静默。不随 30 秒摘要轮询重复拉取。 */
export function useTrashAttention(reloadKey = 0): RecordTrashDashboardAttention | null {
  const auth = useAuth()
  const eligible = managementAccessForSession(auth) && capabilityFlagsForSession(auth).records
  const [attention, setAttention] = useState<RecordTrashDashboardAttention | null>(null)
  useEffect(() => {
    if (!eligible) return
    const controller = new AbortController()
    getRecordTrashPolicy({ signal: controller.signal })
      .then(status => setAttention(recordTrashDashboardAttention(status, Date.now())))
      .catch(() => {})
    return () => controller.abort()
  }, [eligible, reloadKey])
  return eligible ? attention : null
}
