import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { BeforeAfterCostRuler } from './DecisionSheetParts'

describe('decision cost comparison', () => {
  it('marks a partial known subtotal and does not imply all costs were checked', () => {
    render(<BeforeAfterCostRuler currentMonthly={0} afterMonthly={0} currentCount={2} afterCount={2} missingRateCount={1} />)
    expect(screen.getByText('已知月费不变')).toBeInTheDocument()
    expect(screen.getByText(/1 台金额待核对，金额仅计已知部分/)).toBeInTheDocument()
    expect(screen.queryByText('费用待核对')).not.toBeInTheDocument()
  })

  it('does not present wholly unknown costs as zero', () => {
    render(<BeforeAfterCostRuler currentMonthly={null} afterMonthly={null} currentCount={1} afterCount={0} missingRateCount={1} />)
    expect(screen.getByText('费用待核对')).toBeInTheDocument()
    expect(screen.queryByText(/0\.00/)).not.toBeInTheDocument()
  })
})
