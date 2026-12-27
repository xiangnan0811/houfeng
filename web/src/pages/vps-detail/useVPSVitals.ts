import { useEffect, useState } from 'react'

import { getMonitoringInstanceRuntimeFacts, getSettings, getVPSAsset, getVPSTimeline } from '../../lib/api'
import type { MonitoringInstanceRuntimeFacts, SettingsRecord, VPSAssetDetail, VPSMonitoringInstanceSummary, VPSOverview, VPSTimeline } from '../../lib/types'

/** 选择当前未退役的监控实例；与后端 primaryMonitoringLink 一致，不把历史已退役实例当当前实例。 */
export function primaryCurrentMonitoringLink(
  links: readonly VPSMonitoringInstanceSummary[] | undefined,
): VPSMonitoringInstanceSummary | null {
  if (!links?.length) return null
  const current = links.filter((link) => link.lifecycle_status !== '已退役' && link.is_current !== false)
  if (current.length === 0) return null
  return current.find((link) => link.lifecycle_status === '已接入') ?? current[0] ?? null
}

export type VPSVitals = {
  /** 读取中为 undefined，读取失败为 null。 */
  detail: VPSAssetDetail | null | undefined
  timeline: VPSTimeline | null | undefined
  runtime: MonitoringInstanceRuntimeFacts | null | undefined
  limits: SettingsRecord['incident_defaults'] | null
}
const PENDING: VPSVitals = { detail: undefined, timeline: undefined, runtime: undefined, limits: null }

/** 概览之外的只读事实：历史、近 24 小时采样和告警阈值。各自失败互不影响。 */
export function useVPSVitals(overview: VPSOverview): VPSVitals & { retry: () => void } {
  const vpsId = overview.identity.vps_id
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<VPSVitals & { overview: VPSOverview; revision: number }>({ ...PENDING, overview, revision })
  useEffect(() => {
    let live = true
    const put = (patch: Partial<VPSVitals>) => {
      if (live) setState((current) => ({ ...(current.overview === overview && current.revision === revision ? current : PENDING), overview, revision, ...patch }))
    }
    getVPSTimeline(vpsId).then((timeline) => put({ timeline }), () => put({ timeline: null }))
    getSettings().then((settings) => put({ limits: settings.incident_defaults }), () => {})
    getVPSAsset(vpsId).then((detail) => {
      put({ detail })
      const current = primaryCurrentMonitoringLink(detail.monitoring_instance_links)
      return current
        ? getMonitoringInstanceRuntimeFacts(current.monitoring_instance_id).then((runtime) => put({ runtime }), () => put({ runtime: null }))
        : undefined
    }).catch(() => put({ detail: null }))
    return () => { live = false }
  }, [overview, revision, vpsId])
  return { ...(state.overview === overview && state.revision === revision ? state : PENDING), retry: () => setRevision((value) => value + 1) }
}
