import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'

import { Button } from '../components/atoms'
import { ApiError, listSubscriptions, listVPSAssets, listVPSFollowups } from '../lib/api'
import type { SubscriptionRecord, VPSAssetRecord, VPSFollowupRecord } from '../lib/types'
import { PageHead, Panel } from '../ui'
import { ArchiveVPSWorkspace } from './archive/ArchiveVPSWorkspace'
import { classifyArchiveCloseout, LOADING_FOLLOWUPS, type FollowupLoadState } from './archive/archiveCloseoutModel'
import './archive/archive.css'

type AsyncState<T> = {
  loading: boolean
  error: string | null
  data: T
}

function describeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return fallback
}

export function ArchivePage() {
  const [vpsState, setVpsState] = useState<AsyncState<VPSAssetRecord[]>>({
    loading: true,
    error: null,
    data: [],
  })
  const [subscriptionsState, setSubscriptionsState] = useState<AsyncState<SubscriptionRecord[]>>({
    loading: true,
    error: null,
    data: [],
  })
  const [followupsByVps, setFollowupsByVps] = useState<ReadonlyMap<string, FollowupLoadState>>(new Map())

  const vpsGenRef = useRef(0)
  const subsGenRef = useRef(0)
  const followupGenByIdRef = useRef<Map<string, number>>(new Map())

  const fetchVPS = useCallback((gen: number) => {
    listVPSAssets({ asset_scope: 'historical' })
      .then((data) => {
        if (gen !== vpsGenRef.current) return
        setFollowupsByVps(new Map())
        setVpsState({ loading: false, error: null, data })
      })
      .catch((error: unknown) => {
        if (gen === vpsGenRef.current) {
          setVpsState((prev) => ({
            loading: false,
            error: describeError(error, '加载归档资产失败'),
            data: prev.data,
          }))
        }
      })
  }, [])

  const fetchSubscriptions = useCallback((gen: number) => {
    listSubscriptions({ asset_scope: 'historical', sort: 'renew_at', order: 'asc' })
      .then((data) => {
        if (gen === subsGenRef.current) setSubscriptionsState({ loading: false, error: null, data })
      })
      .catch((error: unknown) => {
        if (gen === subsGenRef.current) {
          setSubscriptionsState((prev) => ({
            loading: false,
            error: describeError(error, '加载历史订阅失败'),
            data: prev.data,
          }))
        }
      })
  }, [])

  const loadFollowup = useCallback((vpsId: string) => {
    const nextGen = (followupGenByIdRef.current.get(vpsId) ?? 0) + 1
    followupGenByIdRef.current.set(vpsId, nextGen)
    listVPSFollowups(vpsId)
      .then((items: VPSFollowupRecord[]) => {
        if (followupGenByIdRef.current.get(vpsId) !== nextGen) return
        setFollowupsByVps((prev) => {
          const next = new Map(prev)
          next.set(vpsId, { status: 'ready', items })
          return next
        })
      })
      .catch((error: unknown) => {
        if (followupGenByIdRef.current.get(vpsId) !== nextGen) return
        setFollowupsByVps((prev) => {
          const next = new Map(prev)
          next.set(vpsId, { status: 'error', error: describeError(error, '加载待办失败') })
          return next
        })
      })
  }, [])

  const fetchOneFollowup = useCallback((vpsId: string) => {
    setFollowupsByVps((prev) => {
      const next = new Map(prev)
      next.set(vpsId, LOADING_FOLLOWUPS)
      return next
    })
    loadFollowup(vpsId)
  }, [loadFollowup])

  useEffect(() => {
    vpsGenRef.current += 1
    subsGenRef.current += 1
    fetchVPS(vpsGenRef.current)
    fetchSubscriptions(subsGenRef.current)
    const generations = followupGenByIdRef.current
    return () => {
      ++vpsGenRef.current
      ++subsGenRef.current
      for (const [id, gen] of generations) generations.set(id, gen + 1)
    }
  }, [fetchVPS, fetchSubscriptions])

  useEffect(() => {
    if (vpsState.loading || vpsState.error) return
    for (const v of vpsState.data) loadFollowup(v.vps_id)
    const generations = followupGenByIdRef.current
    return () => {
      for (const v of vpsState.data) generations.set(v.vps_id, (generations.get(v.vps_id) ?? 0) + 1)
    }
  }, [vpsState.loading, vpsState.error, vpsState.data, loadFollowup])

  const handleRetryVPS = useCallback(() => {
    const nextGen = ++vpsGenRef.current
    setVpsState((prev) => ({ ...prev, loading: true, error: null }))
    fetchVPS(nextGen)
  }, [fetchVPS])

  const handleRetrySubscriptions = useCallback(() => {
    const nextGen = ++subsGenRef.current
    setSubscriptionsState((prev) => ({ ...prev, loading: true, error: null }))
    fetchSubscriptions(nextGen)
  }, [fetchSubscriptions])

  const headerCounts = useMemo(() => {
    let pending = 0
    let failed = 0
    let checking = 0
    let billingUnknown = 0
    for (const v of vpsState.data) {
      const fState = followupsByVps.get(v.vps_id) ?? LOADING_FOLLOWUPS
      const info = classifyArchiveCloseout(v, subscriptionsState.data, fState, !subscriptionsState.loading && !subscriptionsState.error)
      if (info.bucket === 'pending') pending++
      else if (info.bucket === 'unknown') {
        if (info.canRetryFollowups) failed++
        else if (info.label === '账单待核对') billingUnknown++
        else checking++
      }
    }
    return { pending, failed, checking, billingUnknown }
  }, [vpsState.data, subscriptionsState.data, subscriptionsState.loading, subscriptionsState.error, followupsByVps])

  return (
    <div className="hf-page ar-page">
      <PageHead
        title="归档资产"
        actions={<Link className="btn md secondary" to="/vps">返回 VPS</Link>}
        meta={
          !vpsState.loading && !vpsState.error ? (
            <>
              <span>{vpsState.data.length} 台已归档</span>
              {headerCounts.pending > 0 ? <span className="ar-head-warn">{headerCounts.pending} 台待收尾</span> : null}
              {headerCounts.failed > 0 ? <span className="ar-head-warn">{headerCounts.failed} 台待办加载失败</span> : null}
              {headerCounts.checking > 0 ? <span className="hf-dim">{headerCounts.checking} 台待办核对中</span> : null}
              {headerCounts.billingUnknown > 0 ? <span className="hf-dim">{headerCounts.billingUnknown} 台账单待核对</span> : null}
            </>
          ) : null
        }
      />

      {vpsState.loading ? (
        <Panel>
          <div className="ar-state-row" role="status">正在加载归档资产…</div>
        </Panel>
      ) : vpsState.error ? (
        <Panel>
          <div className="ar-state-row" role="alert">
            <span>归档资产加载失败：{vpsState.error}</span>
            <Button variant="secondary" size="sm" onClick={handleRetryVPS}>重试</Button>
          </div>
        </Panel>
      ) : vpsState.data.length === 0 ? (
        <Panel>
          <div className="ar-state-row" role="status">
            <span>还没有归档资产，已退役或取消的 VPS 会保留在这里。</span>
            <Link className="btn sm secondary" to="/vps">查看在役 VPS</Link>
          </div>
        </Panel>
      ) : (
        <ArchiveVPSWorkspace
          vpsRows={vpsState.data}
          subscriptionsState={subscriptionsState}
          followupsByVps={followupsByVps}
          onRetryFollowup={fetchOneFollowup}
          onRetrySubscriptions={handleRetrySubscriptions}
        />
      )}
    </div>
  )
}
