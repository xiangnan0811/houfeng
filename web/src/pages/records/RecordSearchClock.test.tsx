import { act, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { Ago } from './RecordSearchParts'

afterEach(() => vi.useRealTimers())

it('updates a relative time while the page remains open', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-08-20T10:00:00Z'))
  const view = render(<Ago value="2026-08-20T10:00:00Z" />)
  expect(screen.getByText('刚刚')).toBeInTheDocument()
  act(() => vi.advanceTimersByTime(120_000))
  expect(screen.getByText('2 分钟前')).toBeInTheDocument()
  view.unmount()
})
