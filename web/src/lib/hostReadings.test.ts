import { describe, expect, it } from 'vitest'

import { DEFAULT_THRESHOLDS } from '../config/thresholds'
import { hostReadings, toneForReading } from './hostReadings'
import type { MonitoringInstanceSparklinesResponse } from './types'

describe('hostReadings', () => {
  it('returns null when sparklines or instance series is absent', () => {
    expect(hostReadings(null, 'mi_1', DEFAULT_THRESHOLDS)).toBeNull()
    expect(hostReadings({ monitoring_instances: {} }, 'mi_1', DEFAULT_THRESHOLDS)).toBeNull()
  })

  it('preserves gaps as null without zero-filling and never walks backward on missing current CPU', () => {
    const sparklines: MonitoringInstanceSparklinesResponse = {
      monitoring_instances: {
        mi_1: {
          cpu_usage_pct: [45, null, null],
          mem_used_pct: [30, null, 62],
          disk_used_pct: [20, 21, 22],
        },
      },
    }

    const result = hostReadings(sparklines, 'mi_1', DEFAULT_THRESHOLDS)
    expect(result).not.toBeNull()
    expect(result!.cpu.values).toEqual([45, null, null])
    expect(result!.cpu.latest).toBeNull()
    expect(result!.mem.values).toEqual([30, null, 62])
    expect(result!.mem.latest).toBe(62)
    expect(result!.disk.latest).toBe(22)
    expect(result!.peak?.key).toBe('mem')
    expect(result!.trailingGap).toBe(false)
  })

  it('preserves real zero readings and detects trailing bucket gaps', () => {
    const sparklines: MonitoringInstanceSparklinesResponse = {
      monitoring_instances: {
        mi_1: {
          cpu_usage_pct: [0, null],
          mem_used_pct: [10, null],
          disk_used_pct: [5, null],
        },
      },
    }

    const result = hostReadings(sparklines, 'mi_1', DEFAULT_THRESHOLDS)
    expect(result).not.toBeNull()
    expect(result!.cpu.latest).toBe(0)
    expect(result!.cpu.values).toEqual([0, null])
    expect(result!.trailingGap).toBe(true)
  })

  it('computes worst metric relative to its threshold', () => {
    const sparklines: MonitoringInstanceSparklinesResponse = {
      monitoring_instances: {
        mi_1: {
          cpu_usage_pct: [82],
          mem_used_pct: [92],
          disk_used_pct: [50],
        },
      },
    }

    const result = hostReadings(sparklines, 'mi_1', DEFAULT_THRESHOLDS)
    expect(result!.mem.tone).toBe(toneForReading(92, DEFAULT_THRESHOLDS.mem))
    expect(result!.worst?.key).toBe('mem')
    expect(result!.peak?.key).toBe('mem')
  })
})
