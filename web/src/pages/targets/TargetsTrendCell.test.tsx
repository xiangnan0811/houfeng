import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { TargetRecord, TargetSparklinesResponse } from '../../lib/types'
import { TargetsTrendCell } from './TargetsTrendCell'

const target = { target_id: 'tg_001' } as TargetRecord

function renderTrend(latency: (number | null)[], presence?: boolean[]) {
  const sparklines: TargetSparklinesResponse = {
    targets: { tg_001: { latency } },
    ...(presence ? { bucket_presence: { tg_001: { latency: presence } } } : {}),
  }
  return render(<TargetsTrendCell target={target} sparklines={sparklines} />)
}

describe('TargetsTrendCell', () => {
  it('renders measured zero and preserves missing bucket positions', () => {
    const { container } = renderTrend([20, 0, 0, 0], [true, false, true, false])
    expect(screen.getByText('0.0 ms')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: '近 24h 延迟趋势，共 4 个桶，其中 2 个采样缺口' })).toBeInTheDocument()
    const lines = [...container.querySelectorAll('polyline')]
    expect(lines).toHaveLength(2)
    expect(lines.map((line) => Number(line.getAttribute('points')!.split(',')[0]))).toEqual([0, 42.67])
  })

  it('treats legacy zero and non-finite values as gaps while retaining nonzero samples', () => {
    renderTrend([20, 0, Number.NaN, Number.POSITIVE_INFINITY])
    expect(screen.getByText('20.0 ms')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: '近 24h 延迟趋势，共 4 个桶，其中 3 个采样缺口' })).toBeInTheDocument()
  })

  it('ignores mismatched presence metadata instead of treating zero as measured', () => {
    renderTrend([20, 0, 0, 0], [true, true, true])
    expect(screen.getByText('20.0 ms')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: '近 24h 延迟趋势，共 4 个桶，其中 3 个采样缺口' })).toBeInTheDocument()
  })

  it('uses aligned false markers even for nonzero values and shows all gaps as empty', () => {
    const { container } = renderTrend([20, 0], [false, false])
    expect(container.querySelector('svg')).toBeNull()
    expect(screen.getAllByText('—')).toHaveLength(2)
  })
})
