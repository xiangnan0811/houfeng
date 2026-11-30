import { useCallback, useEffect, useState } from 'react'

import { ApiError } from './apiRequest'
import { getDashboard } from './observabilityApi'
import type { DashboardOverview } from './types'
import { useVisibleRefresh } from './useVisibleRefresh'

export type DashboardSummaryState =
  | { status: 'loading'; overview: null; error: null }
  | { status: 'success'; overview: DashboardOverview; error: null }
  | { status: 'error'; overview: DashboardOverview | null; error: string }

export const INITIAL_DASHBOARD_SUMMARY: DashboardSummaryState = {
  status: 'loading',
  overview: null,
  error: null,
}

/** One shared `GET /api/dashboard` stream: shell status, sidebar counts and `/` read the same value. */
export type DashboardSummarySource = {
  summary: DashboardSummaryState
  /** Client time of the last successful read; never a substitute for `snapshot_generated_at`. */
  loadedAt: string | null
  retryOverview: () => void
}

function dashboardSummaryErrorMessage(error: unknown): string {
  if (error instanceof ApiError && (error.status === 401 || error.status === 403)) return '授权失败'
  if (error instanceof ApiError && error.status === 404) return '系统摘要不存在'
  return error instanceof ApiError ? error.message : '读取系统摘要失败'
}

/**
 * Owns the summary read for one signed-in identity. A new `refreshKey` (user) or
 * retry makes in-flight callbacks stale, so a late response never lands.
 */
export function useDashboardSummarySource(refreshKey: string): DashboardSummarySource {
  const [summary, setSummary] = useState<DashboardSummaryState>(INITIAL_DASHBOARD_SUMMARY)
  const [loadedAt, setLoadedAt] = useState<string | null>(null)
  const load = useCallback(async ({ isCurrent }: { isCurrent: () => boolean }) => {
    try {
      const overview = await getDashboard()
      if (!isCurrent()) return
      setLoadedAt(new Date().toISOString())
      setSummary({ status: 'success', error: null, overview })
    } catch (error: unknown) {
      if (!isCurrent()) return
      if (error instanceof ApiError && (error.status === 401 || error.status === 403 || error.status === 404)) {
        setLoadedAt(null)
        setSummary({ status: 'error', error: dashboardSummaryErrorMessage(error), overview: null })
        return
      }
      setSummary((current) => ({
        status: 'error',
        error: dashboardSummaryErrorMessage(error),
        overview: current.overview,
      }))
    }
  }, [])
  const { refresh, invalidate } = useVisibleRefresh(load, { refreshKey })

  const retryOverview = useCallback(() => {
    invalidate()
    setLoadedAt(null)
    setSummary(INITIAL_DASHBOARD_SUMMARY)
    void refresh()
  }, [invalidate, refresh])

  useEffect(() => {
    void refresh()
  }, [refresh])

  return { summary, loadedAt, retryOverview }
}
