import { useEffect, useMemo, useState } from 'react'

import { getAssetDecisionOverview, listMonitoringInstanceSparklines } from '../../../lib/api'
import type {
  AssetDecisionGroupListFilter,
  AssetDecisionOverview,
  MonitoringInstanceSparklinesResponse,
  VPSAssetRecord,
} from '../../../lib/types'
import { assetDecisionFilterKey, describeError } from '../utils'

const EMPTY_VPS: VPSAssetRecord[] = []

export type AssetDecisionPortfolioState = Readonly<{
  loading: boolean
  error: string | null
  overview: AssetDecisionOverview | null
}>

export type AssetDecisionPortfolioCommands = Readonly<{
  reload: () => void
}>

type UseAssetDecisionPortfolioInput = Readonly<{
  filter: AssetDecisionGroupListFilter
  revision: number
  vpsRows?: readonly VPSAssetRecord[]
}>

type SettledOverview = Readonly<{
  filter: AssetDecisionGroupListFilter
  revision: number
  retryRevision: number
  error: string | null
  overview: AssetDecisionOverview | null
}>

export function useAssetDecisionPortfolio({
  filter,
  revision,
  vpsRows = EMPTY_VPS,
}: UseAssetDecisionPortfolioInput): {
  state: AssetDecisionPortfolioState
  peakLoadByVPS: ReadonlyMap<string, number | null>
  commands: AssetDecisionPortfolioCommands & { reloadSparklines: () => void }
} {
  const [retryRevision, setRetryRevision] = useState(0)
  const [settled, setSettled] = useState<SettledOverview | null>(null)
  const [sparklineRetry, setSparklineRetry] = useState(0)
  const [sparklines, setSparklines] = useState<MonitoringInstanceSparklinesResponse | null>(null)
  const currentFilterKey = assetDecisionFilterKey(filter)
  const isCurrent = settled != null &&
    assetDecisionFilterKey(settled.filter) === currentFilterKey &&
    settled.revision === revision &&
    settled.retryRevision === retryRevision

  useEffect(() => {
    let cancelled = false

    getAssetDecisionOverview(filter)
      .then((overview) => {
        if (cancelled) return
        setSettled({
          filter,
          revision,
          retryRevision,
          error: null,
          overview,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setSettled({
          filter,
          revision,
          retryRevision,
          error: describeError(error, '加载资产组合概览失败'),
          overview: null,
        })
      })

    return () => { cancelled = true }
  }, [filter, retryRevision, revision])

  useEffect(() => {
    let cancelled = false
    listMonitoringInstanceSparklines(['cpu_usage_pct', 'mem_used_pct', 'disk_used_pct']).then(
      (data) => { if (!cancelled) setSparklines(data) },
      () => { if (!cancelled) setSparklines(null) },
    )
    return () => { cancelled = true }
  }, [revision, sparklineRetry])
  const peakLoadByVPS = useMemo(() => {
    const result = new Map<string, number | null>()
    for (const vps of vpsRows) {
      const id = vps.current_monitoring?.monitoring_instance_id
      const series = id ? sparklines?.monitoring_instances?.[id] : undefined
      let maximum: number | null = null
      for (const key of ['cpu_usage_pct', 'mem_used_pct', 'disk_used_pct'] as const) {
        for (const value of series?.[key] ?? []) {
          if (value != null && Number.isFinite(value) && (maximum === null || value > maximum)) maximum = value
        }
      }
      result.set(vps.vps_id, maximum)
    }
    return result
  }, [vpsRows, sparklines])

  return {
    state: isCurrent
      ? {
          loading: false,
          error: settled.error,
          overview: settled.overview,
        }
      : {
          loading: true,
          error: null,
          overview: settled?.overview ?? null,
        },
    peakLoadByVPS,
    commands: {
      reload: () => setRetryRevision((current) => current + 1),
      reloadSparklines: () => setSparklineRetry((current) => current + 1),
    },
  }
}
