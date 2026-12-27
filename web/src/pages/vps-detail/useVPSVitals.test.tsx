import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import * as api from '../../lib/api'
import type { MonitoringInstanceRuntimeFacts, VPSAssetDetail, VPSOverview, VPSTimeline } from '../../lib/types'
import { useVPSVitals } from './useVPSVitals'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((finish) => { resolve = finish })
  return { promise, resolve }
}

describe('useVPSVitals', () => {
  afterEach(() => vi.restoreAllMocks())

  it('clears old runtime when the current instance changes on the same VPS and ignores its late response', async () => {
    const first = deferred<MonitoringInstanceRuntimeFacts>()
    const second = deferred<MonitoringInstanceRuntimeFacts>()
    const firstOverview = { identity: { vps_id: 'vps_1' } } as VPSOverview
    const nextOverview = { identity: { vps_id: 'vps_1' } } as VPSOverview
    vi.spyOn(api, 'getVPSTimeline').mockResolvedValue({} as VPSTimeline)
    vi.spyOn(api, 'getSettings').mockRejectedValue(new Error('offline'))
    vi.spyOn(api, 'getVPSAsset')
      .mockResolvedValueOnce({ monitoring_instance_links: [{ monitoring_instance_id: 'mi_1', lifecycle_status: '已接入' }] } as VPSAssetDetail)
      .mockResolvedValueOnce({ monitoring_instance_links: [{ monitoring_instance_id: 'mi_2', lifecycle_status: '已接入' }] } as VPSAssetDetail)
    vi.spyOn(api, 'getMonitoringInstanceRuntimeFacts').mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const { result, rerender } = renderHook(({ overview }) => useVPSVitals(overview), { initialProps: { overview: firstOverview } })
    await waitFor(() => expect(api.getMonitoringInstanceRuntimeFacts).toHaveBeenCalledWith('mi_1'))
    rerender({ overview: nextOverview })
    expect(result.current.runtime).toBeUndefined()
    await waitFor(() => expect(api.getMonitoringInstanceRuntimeFacts).toHaveBeenCalledWith('mi_2'))
    await act(async () => { first.resolve({} as MonitoringInstanceRuntimeFacts); await first.promise })
    expect(result.current.runtime).toBeUndefined()
    const nextRuntime = { observed_at: 'new' } as unknown as MonitoringInstanceRuntimeFacts
    await act(async () => { second.resolve(nextRuntime); await second.promise })
    expect(result.current.runtime).toBe(nextRuntime)
  })
})
