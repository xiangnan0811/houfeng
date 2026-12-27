import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { ComparisonEvaluateResponse } from '../../../lib/types'
import { CompareMatrixInstrument } from './CompareMatrixInstrument'

const slots = [
  { index: 0, title: '基准', color: '#000', isBase: true },
  { index: 1, title: '本项', color: '#fff', isBase: false },
]

type PairDelta = {
  baseline_start: string
  baseline_end: string
  item_start: string
  item_end: string
  baseline_value: number
  item_value: number
  delta: number
}

function paired(baseline: number, item: number): PairDelta {
  return {
    baseline_start: '2026-07-01T00:00:00Z', baseline_end: '2026-07-01T00:05:00Z',
    item_start: '2026-07-01T00:00:00Z', item_end: '2026-07-01T00:05:00Z',
    baseline_value: baseline, item_value: item, delta: item - baseline,
  }
}

function renderMatrix(values: Record<string, unknown>) {
  const comparison: ComparisonEvaluateResponse = {
    digest: 'aa'.repeat(32),
    items: [0, 1].map((index) => ({
      snapshot_id: `evs_${index}`, source_record_id: `rec_${index}`,
      canonical_hash: '11'.repeat(32), kind: 'monitoring.host', schema_version: 1,
      revision_context: 'not_applicable' as const,
    })),
    review: [],
    available_kinds: [{ kind: 'monitoring.host', schema_version: 1 }],
    pairwise: [{ item_index: 1, kind: 'monitoring.host', schema_version: 1, compatible: true, reason: '', values }],
    series: [{
      item_index: 0, metric_id: 'cpu_usage_pct', unit: '%',
      segments: [[{ start: '2026-07-01T00:00:00Z', end: '2026-07-01T00:05:00Z', value: 60 }]],
    }],
    save_eligibility: { eligible: true, blockers: [] },
  }
  render(<CompareMatrixInstrument comparison={comparison} activeKind="monitoring.host/v1" activeMetric="cpu_usage_pct" baseline={0} slots={slots} onSelectMetric={() => {}} />)
  const row = screen.getByRole('button', { name: /CPU 使用率/ }).closest('tr')!
  return within(row)
}

const pairValues = (deltas: PairDelta[], extra: Record<string, unknown> = {}) => ({
  version: 'monitoring_series_comparison/v1', item_index: 1, matched: deltas.length, unmatched_baseline: 0, unmatched_item: 0,
  equal: false, deltas, ...extra,
})

describe('CompareMatrixInstrument pairwise results', () => {
  it('shows offsetting changes even when the mean difference is zero', () => {
    const row = renderMatrix(pairValues([paired(60, 90), paired(60, 30)]))
    expect(row.queryByText('相同')).not.toBeInTheDocument()
    expect(row.getByText('均值差 0.00 个百分点')).toBeInTheDocument()
    expect(row.getByText('变化 2/2 桶')).toBeInTheDocument()
    expect(row.getByText('均值差 0.00 个百分点').closest('td')!.querySelector('.rc-dev-fill')).toBeNull()
  })

  it('does not round a small nonzero difference to equality or zero', () => {
    const row = renderMatrix(pairValues([paired(0, 0.0001)]))
    expect(row.queryByText('相同')).not.toBeInTheDocument()
    expect(row.getByText('均值差 +0.00010 个百分点')).toBeInTheDocument()
    expect(row.getByText('变化 1/1 桶')).toBeInTheDocument()
  })

  it('distinguishes partial coverage even when matched values agree', () => {
    const row = renderMatrix(pairValues([paired(60, 60)], { unmatched_baseline: 1, unmatched_item: 2 }))
    expect(row.queryByText('相同')).not.toBeInTheDocument()
    expect(row.getByText('均值差 0.00 个百分点')).toBeInTheDocument()
    expect(row.getByText('变化 0/1 桶 · 未匹配基准 1、本项 2')).toBeInTheDocument()
  })

  it('uses server equality for fully matched unchanged buckets', () => {
    const row = renderMatrix(pairValues([paired(60, 60)], { equal: true }))
    expect(row.getByText('相同')).toBeInTheDocument()
  })

  it('distinguishes zero matches from incomplete paired data', () => {
    const row = renderMatrix(pairValues([]))
    expect(row.getByText('零匹配')).toBeInTheDocument()
  })

  it('does not call missing paired data zero matches', () => {
    const row = renderMatrix(pairValues([], { matched: 2 }))
    expect(row.getByText('配对数据不完整')).toBeInTheDocument()
    expect(row.queryByText('零匹配')).not.toBeInTheDocument()
  })
})
