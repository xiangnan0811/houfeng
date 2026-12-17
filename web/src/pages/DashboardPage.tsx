import { useCallback, useEffect, useState } from 'react'

import { PageState } from '../components/PageState'
import { getSubscriptionOverview, listVPSAssets } from '../lib/api'
import { ApiError } from '../lib/apiRequest'
import type { DashboardSummaryState } from '../lib/dashboardSummary'
import { useDashboardSummaryOptional } from '../lib/dashboardSummary-context'
import { getDashboard } from '../lib/observabilityApi'
import { useVisibleRefresh } from '../lib/useVisibleRefresh'
import type { DashboardOverview, SubscriptionOverview, VPSAssetRecord } from '../lib/types'
import { DashboardCommandSurface } from './dashboard/DashboardCommandSurface'
import { buildDashboardModel } from './dashboard/dashboardModel'
import { RecordTrashDashboardWarning } from './dashboard/RecordTrashDashboardWarning'
import { buildRecentActivity, buildRenewalPanel, incidentTrend, notificationChannelGap } from './dashboard/dashboardPanels'
import {
  remoteError,
  remoteLoading,
  remoteSuccess,
  type RemoteState,
} from './dashboard/dashboardRemoteState'

type DashboardResources = {
  overview: RemoteState<DashboardOverview>
  vps: RemoteState<VPSAssetRecord[]>
  subscription: RemoteState<SubscriptionOverview>
  overviewRefreshFailed: boolean
}

const INITIAL_RESOURCES: DashboardResources = {
  overview: remoteLoading(),
  vps: remoteLoading(),
  subscription: remoteLoading(),
  overviewRefreshFailed: false,
}

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof ApiError ? error.message : fallback
}

function clearsDashboardOverview(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 401 || error.status === 403 || error.status === 404)
}

function overviewFailureMessage(error: unknown, fallback: string): string {
  if (error instanceof ApiError && (error.status === 401 || error.status === 403)) return '授权失败'
  if (error instanceof ApiError && error.status === 404) return '工作台不存在'
  return errorMessage(error, fallback)
}

function mapSharedOverview(
  summary: DashboardSummaryState,
  loadedAt: string | null,
): { overview: RemoteState<DashboardOverview>; overviewRefreshFailed: boolean } {
  if (summary.status === 'loading') {
    return { overview: remoteLoading(), overviewRefreshFailed: false }
  }
  if (summary.status === 'success') {
    return {
      overview: remoteSuccess(summary.overview, loadedAt ?? summary.overview.snapshot_generated_at),
      overviewRefreshFailed: false,
    }
  }
  if (summary.overview !== null) {
    return {
      overview: remoteSuccess(summary.overview, loadedAt ?? summary.overview.snapshot_generated_at),
      overviewRefreshFailed: true,
    }
  }
  return { overview: remoteError(summary.error), overviewRefreshFailed: false }
}

export function DashboardPage() {
  const sharedSummary = useDashboardSummaryOptional()
  const hasSharedSummary = sharedSummary !== null
  const [resources, setResources] = useState<DashboardResources>(INITIAL_RESOURCES)
  const [supportingReloadKey, setSupportingReloadKey] = useState(0)
  const loadOverview = useCallback(async ({ isCurrent }: { isCurrent: () => boolean }) => {
    try {
      const overview = await getDashboard()
      if (!isCurrent()) return
      setResources((current) => ({
        ...current,
        overview: remoteSuccess(overview, new Date().toISOString()),
        overviewRefreshFailed: false,
      }))
    } catch (error: unknown) {
      if (!isCurrent()) return
      if (clearsDashboardOverview(error)) {
        setResources((current) => ({
          ...current,
          overview: remoteError(overviewFailureMessage(error, '加载工作台失败')),
          overviewRefreshFailed: false,
        }))
        return
      }
      const message = overviewFailureMessage(error, '加载工作台失败')
      setResources((current) => {
        if (current.overview.status === 'success') {
          return { ...current, overviewRefreshFailed: true }
        }
        return {
          ...current,
          overview: remoteError(message),
          overviewRefreshFailed: false,
        }
      })
    }
  }, [])
  const { refresh: refreshOverview, invalidate: invalidateOverview } = useVisibleRefresh(loadOverview, {
    enabled: !hasSharedSummary,
  })

  useEffect(() => {
    if (!hasSharedSummary) void refreshOverview()
  }, [hasSharedSummary, refreshOverview])

  useEffect(() => {
    let cancelled = false
    listVPSAssets()
      .then((vps) => {
        if (cancelled) return
        setResources((current) => ({
          ...current,
          vps: remoteSuccess(vps, new Date().toISOString()),
        }))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setResources((current) => ({
          ...current,
          vps: remoteError(errorMessage(error, '加载 VPS 清单失败')),
        }))
      })

    getSubscriptionOverview()
      .then((subscription) => {
        if (cancelled) return
        setResources((current) => ({
          ...current,
          subscription: remoteSuccess(subscription, new Date().toISOString()),
        }))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setResources((current) => ({
          ...current,
          subscription: remoteError(errorMessage(error, '加载订阅摘要失败')),
        }))
      })
    return () => { cancelled = true }
  }, [supportingReloadKey])

  function retryOverview() {
    invalidateOverview()
    setResources((current) => ({
      ...current,
      overview: remoteLoading(),
      overviewRefreshFailed: false,
    }))
    void refreshOverview()
  }

  function retrySupportingResources() {
    setResources((current) => ({
      ...current,
      vps: remoteLoading(),
      subscription: remoteLoading(),
    }))
    setSupportingReloadKey((current) => current + 1)
  }

  const sharedOverview = sharedSummary
    ? mapSharedOverview(sharedSummary.summary, sharedSummary.loadedAt)
    : null
  const effectiveOverview = sharedOverview ? sharedOverview.overview : resources.overview
  const effectiveRefreshFailed = sharedOverview
    ? sharedOverview.overviewRefreshFailed
    : resources.overviewRefreshFailed
  const effectiveRetryOverview = sharedSummary ? sharedSummary.retryOverview : retryOverview

  const model = buildDashboardModel({
    overview: effectiveOverview,
    vps: resources.vps,
    subscription: resources.subscription,
  })

  if (model.status === 'loading') {
    return <PageState kind="loading" title="正在加载工作台…" />
  }

  if (model.status === 'error') {
    return (
      <PageState
        kind="error"
        eyebrow="工作台"
        title="工作台不可用"
        description={model.error}
        technicalSummary={model.error}
        action={
          <button type="button" className="btn primary" onClick={effectiveRetryOverview}>
            重试
          </button>
        }
      />
    )
  }

  const supportingLoading =
    resources.vps.status === 'loading' || resources.subscription.status === 'loading'
  const overview = effectiveOverview.status === 'success' ? effectiveOverview.value : null

  return (
    <div className="page dashboard-page">
      <RecordTrashDashboardWarning />
      <DashboardCommandSurface
        model={model}
        incidentTrend={overview ? incidentTrend(overview) : null}
        activity={overview ? buildRecentActivity(overview) : []}
        renewals={buildRenewalPanel(resources.subscription)}
        supportingLoading={supportingLoading}
        overviewRefreshFailed={effectiveRefreshFailed}
        notificationGap={overview ? notificationChannelGap(overview) : false}
        {...(model.degradations.length > 0
          ? { onRetrySupporting: retrySupportingResources }
          : {})}
      />
    </div>
  )
}
