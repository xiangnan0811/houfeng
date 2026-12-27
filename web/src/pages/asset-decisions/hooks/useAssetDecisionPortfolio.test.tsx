import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as api from '../../../lib/api'
import type {
  AssetDecisionGroupListFilter,
  AssetDecisionOverview,
  MonitoringInstanceSparklinesResponse,
  VPSAssetRecord,
} from '../../../lib/types'
import { useAssetDecisionPortfolio } from './useAssetDecisionPortfolio'
import { vps } from '../testFixtures'

const OVERVIEW: AssetDecisionOverview = {
  snapshot_generated_at: '2026-07-11T06:00:00Z',
  renew_within_days: 30,
  group_count: 3,
  member_vps_count: 4,
  needs_decision_count: 1,
  renewal_group_count: 1,
  region_group_count: 1,
  provider_group_count: 1,
  cost_group_count: 1,
  evidence_group_count: 1,
  top_groups: [],
  type_counts: { renewal_attention: 1 },
  view_counts: { renewal: 1 },
  source_availability: {
    subscriptions: true,
    services: true,
    domains: true,
    monitoring: true,
    targets: true,
  },
}

function deferred<T>() {
  let resolvePromise: (value: T) => void = () => undefined
  let rejectPromise: (reason?: unknown) => void = () => undefined
  const promise = new Promise<T>((resolve, reject) => {
    resolvePromise = resolve
    rejectPromise = reject
  })
  return { promise, resolve: resolvePromise, reject: rejectPromise }
}

describe('useAssetDecisionPortfolio', () => {
  beforeEach(() => {
    vi.spyOn(api, 'listMonitoringInstanceSparklines').mockResolvedValue({ monitoring_instances: {} })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('loads the catalog and takes the maximum of available bucket averages, including zero', async () => {
    const rows = [
      { ...vps, current_monitoring: { monitoring_instance_id: 'mi_1' } },
      { ...vps, vps_id: 'vps_empty', current_monitoring: null },
    ] as VPSAssetRecord[]
    vi.mocked(api.listMonitoringInstanceSparklines).mockResolvedValue({ monitoring_instances: {
      mi_1: { cpu_usage_pct: [0, 22, null], mem_used_pct: [48, 40], disk_used_pct: [15] },
    } })
    vi.spyOn(api, 'getAssetDecisionOverview').mockResolvedValue(OVERVIEW)
    const filter: AssetDecisionGroupListFilter = { view: 'needs_decision', renew_within_days: 30 }
    const { result } = renderHook(() => useAssetDecisionPortfolio({ filter, revision: 0, vpsRows: rows }))
    await waitFor(() => expect(result.current.peakLoadByVPS.get(vps.vps_id)).toBe(48))
    expect(result.current.peakLoadByVPS.get('vps_empty')).toBeNull()
    expect(api.listMonitoringInstanceSparklines).toHaveBeenCalledWith(['cpu_usage_pct', 'mem_used_pct', 'disk_used_pct'])
  })

  it('keeps the latest sparkline data when older refreshes settle out of order', async () => {
    const oldFailure = deferred<MonitoringInstanceSparklinesResponse>()
    const oldSuccess = deferred<MonitoringInstanceSparklinesResponse>()
    const current = deferred<MonitoringInstanceSparklinesResponse>()
    vi.mocked(api.listMonitoringInstanceSparklines)
      .mockReturnValueOnce(oldFailure.promise)
      .mockReturnValueOnce(oldSuccess.promise)
      .mockReturnValueOnce(current.promise)
    vi.spyOn(api, 'getAssetDecisionOverview').mockResolvedValue(OVERVIEW)
    const filter: AssetDecisionGroupListFilter = { view: 'needs_decision', renew_within_days: 30 }
    const rows = [{ ...vps, current_monitoring: { monitoring_instance_id: 'mi_1' } }] as VPSAssetRecord[]
    const { result } = renderHook(() => useAssetDecisionPortfolio({ filter, revision: 0, vpsRows: rows }))

    act(() => result.current.commands.reloadSparklines())
    act(() => result.current.commands.reloadSparklines())
    expect(api.listMonitoringInstanceSparklines).toHaveBeenCalledTimes(3)
    await act(async () => {
      current.resolve({ monitoring_instances: { mi_1: { cpu_usage_pct: [76], mem_used_pct: [], disk_used_pct: [] } } })
      await current.promise
    })
    expect(result.current.peakLoadByVPS.get(vps.vps_id)).toBe(76)

    await act(async () => {
      oldFailure.reject(new Error('obsolete request failed'))
      oldSuccess.resolve({ monitoring_instances: { mi_1: { cpu_usage_pct: [5], mem_used_pct: [], disk_used_pct: [] } } })
      await Promise.allSettled([oldFailure.promise, oldSuccess.promise])
    })
    expect(result.current.peakLoadByVPS.get(vps.vps_id)).toBe(76)
  })

  it('loads the overview for the complete asset-decision filter', async () => {
    const request = deferred<AssetDecisionOverview>()
    const getOverview = vi.spyOn(api, 'getAssetDecisionOverview').mockReturnValue(request.promise)
    const filter: AssetDecisionGroupListFilter = {
      view: 'provider',
      renew_within_days: 60,
      provider_id: 'provider_001',
      country: 'DE',
    }

    const { result } = renderHook(() => useAssetDecisionPortfolio({ filter, revision: 0 }))

    expect(result.current.state).toEqual({
      loading: true,
      error: null,
      overview: null,
    })
    expect(getOverview).toHaveBeenCalledOnce()
    expect(getOverview).toHaveBeenCalledWith(filter)

    act(() => request.resolve(OVERVIEW))

    await waitFor(() => expect(result.current.state).toEqual({
      loading: false,
      error: null,
      overview: OVERVIEW,
    }))
  })

  it('keeps the settled overview visible while an equivalent filter identity revalidates', async () => {
    const revalidation = deferred<AssetDecisionOverview>()
    const getOverview = vi.spyOn(api, 'getAssetDecisionOverview')
      .mockResolvedValueOnce(OVERVIEW)
      .mockReturnValueOnce(revalidation.promise)
    const filter: AssetDecisionGroupListFilter = {
      view: 'needs_decision',
      renew_within_days: 30,
      provider_id: 'provider_001',
    }

    const { result, rerender } = renderHook(
      ({ activeFilter }) => useAssetDecisionPortfolio({ filter: activeFilter, revision: 0 }),
      { initialProps: { activeFilter: filter } },
    )
    await waitFor(() => expect(result.current.state.overview).toBe(OVERVIEW))

    const equivalentFilter = { ...filter }
    rerender({ activeFilter: equivalentFilter })

    expect(getOverview).toHaveBeenNthCalledWith(2, equivalentFilter)
    expect(result.current.state).toEqual({
      loading: false,
      error: null,
      overview: OVERVIEW,
    })
  })

  it('keeps an overview failure local and uses the existing fallback message', async () => {
    vi.spyOn(api, 'getAssetDecisionOverview').mockRejectedValue('offline')
    const filter: AssetDecisionGroupListFilter = {
      view: 'needs_decision',
      renew_within_days: 30,
    }

    const { result } = renderHook(() => useAssetDecisionPortfolio({
      filter,
      revision: 0,
    }))

    await waitFor(() => expect(result.current.state).toEqual({
      loading: false,
      error: '加载资产组合概览失败',
      overview: null,
    }))
  })

  it('ignores a stale response after the filter changes', async () => {
    const firstRequest = deferred<AssetDecisionOverview>()
    const secondRequest = deferred<AssetDecisionOverview>()
    const nextOverview = { ...OVERVIEW, renew_within_days: 90, group_count: 5 }
    const getOverview = vi.spyOn(api, 'getAssetDecisionOverview')
      .mockReturnValueOnce(firstRequest.promise)
      .mockReturnValueOnce(secondRequest.promise)
    const firstFilter: AssetDecisionGroupListFilter = {
      view: 'needs_decision',
      renew_within_days: 30,
    }
    const secondFilter: AssetDecisionGroupListFilter = {
      view: 'cost',
      renew_within_days: 90,
    }

    const { result, rerender } = renderHook(
      ({ filter }) => useAssetDecisionPortfolio({ filter, revision: 0 }),
      { initialProps: { filter: firstFilter } },
    )

    rerender({ filter: secondFilter })
    expect(result.current.state.loading).toBe(true)
    expect(getOverview).toHaveBeenNthCalledWith(2, secondFilter)

    act(() => secondRequest.resolve(nextOverview))
    await waitFor(() => expect(result.current.state.overview).toBe(nextOverview))

    await act(async () => {
      firstRequest.resolve(OVERVIEW)
      await firstRequest.promise
    })

    expect(result.current.state).toEqual({
      loading: false,
      error: null,
      overview: nextOverview,
    })
  })

  it('ignores a stale overview failure after the filter changes', async () => {
    const previous = deferred<AssetDecisionOverview>()
    const nextOverview = { ...OVERVIEW, group_count: 5 }
    vi.spyOn(api, 'getAssetDecisionOverview')
      .mockReturnValueOnce(previous.promise)
      .mockResolvedValueOnce(nextOverview)
    const first: AssetDecisionGroupListFilter = { view: 'needs_decision', renew_within_days: 30 }
    const second: AssetDecisionGroupListFilter = { view: 'cost', renew_within_days: 30 }
    const { result, rerender } = renderHook(
      ({ filter }) => useAssetDecisionPortfolio({ filter, revision: 0 }),
      { initialProps: { filter: first } },
    )

    rerender({ filter: second })
    await waitFor(() => expect(result.current.state.overview).toBe(nextOverview))
    await act(async () => {
      previous.reject(new Error('obsolete request failed'))
      await Promise.allSettled([previous.promise])
    })
    expect(result.current.state).toEqual({ loading: false, error: null, overview: nextOverview })
  })

  it('reloads only its own overview when requested locally', async () => {
    const nextOverview = { ...OVERVIEW, group_count: 7 }
    const getOverview = vi.spyOn(api, 'getAssetDecisionOverview')
      .mockResolvedValueOnce(OVERVIEW)
      .mockResolvedValueOnce(nextOverview)
    const filter: AssetDecisionGroupListFilter = {
      view: 'needs_decision',
      renew_within_days: 30,
    }

    const { result } = renderHook(() => useAssetDecisionPortfolio({ filter, revision: 0 }))
    await waitFor(() => expect(result.current.state.overview).toBe(OVERVIEW))

    act(() => result.current.commands.reload())

    expect(result.current.state.loading).toBe(true)
    await waitFor(() => expect(result.current.state.overview).toBe(nextOverview))
    expect(getOverview).toHaveBeenCalledTimes(2)
  })

  it('reloads when the external revision changes', async () => {
    const nextOverview = { ...OVERVIEW, group_count: 9 }
    const getOverview = vi.spyOn(api, 'getAssetDecisionOverview')
      .mockResolvedValueOnce(OVERVIEW)
      .mockResolvedValueOnce(nextOverview)
    const filter: AssetDecisionGroupListFilter = {
      view: 'needs_decision',
      renew_within_days: 30,
    }

    const { result, rerender } = renderHook(
      ({ revision }) => useAssetDecisionPortfolio({ filter, revision }),
      { initialProps: { revision: 0 } },
    )
    await waitFor(() => expect(result.current.state.overview).toBe(OVERVIEW))

    rerender({ revision: 1 })

    expect(result.current.state.loading).toBe(true)
    await waitFor(() => expect(result.current.state.overview).toBe(nextOverview))
    expect(getOverview).toHaveBeenCalledTimes(2)
  })
})
