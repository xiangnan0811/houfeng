import { render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { TargetRecord } from '../../lib/types'
import { HourBars } from './HourBars'
import { LatencyScale } from './LatencyScale'

afterEach(() => vi.restoreAllMocks())

describe('zero latency display', () => {
  it('renders measured zero at a finite minimum height while preserving gaps', () => {
    const { container } = render(<HourBars hours={[0, null, 0]} quiet={false} hour={null} onHour={() => undefined} />)
    expect(screen.getByRole('img', { name: '近 24 小时延迟，0 至 0 ms，1 个采样缺口' })).toBeInTheDocument()
    const bars = container.querySelectorAll('.tg-bars > i')
    expect(bars[0]).toHaveAttribute('data-height', '8%')
    expect(bars[1]).toHaveClass('is-gap')
    expect(bars[1]).not.toHaveAttribute('data-height')
    expect(bars[2]).toHaveAttribute('data-height', '8%')
  })

  it('places a zero-valued target and zero median on a finite scale', () => {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(500)
    const target = { target_id: 'tg_zero', name: 'Zero', lifecycle_status: 'active', run_status: '启用', current_health_status: '正常' } as TargetRecord
    const { container } = render(<LatencyScale entries={[{ target, value: 0 }]} moment="最近一小时" pointedId={null} onPoint={() => undefined} onOpen={() => undefined} locked={false} />)
    const scale = screen.getByRole('region', { name: '最近一小时延迟标尺' })
    expect(within(scale).getByRole('button', { name: 'Zero 0 ms' })).toBeInTheDocument()
    expect(scale.querySelector('.tg-scale__value')).toHaveTextContent('0ms')
    expect(container.querySelector('.tg-median')).toHaveAttribute('data-left', '0%')
    expect(container.querySelector('.tg-mark')).toHaveAttribute('data-transform', 'translateX(0px)')
  })
})
