import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import * as authCtx from '../lib/auth-context'
import { RuntimeCapabilityGate } from './RuntimeCapabilityGate'

const baseAuth = {
  login: vi.fn(),
  logout: vi.fn(),
  refresh: vi.fn(),
  retry: vi.fn(),
  error: null,
}

describe('RuntimeCapabilityGate', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders a loading page state while capabilities are loading', () => {
    vi.spyOn(authCtx, 'useAuth').mockReturnValue({
      ...baseAuth,
      user: null,
      loading: true,
      status: 'loading',
    })

    render(
      <MemoryRouter>
        <RuntimeCapabilityGate kind="records">
          <div>records-child</div>
        </RuntimeCapabilityGate>
      </MemoryRouter>,
    )

    expect(screen.getByRole('status')).toHaveTextContent('正在确认记录平台能力…')
    expect(screen.queryByText('records-child')).not.toBeInTheDocument()
  })

  it('provides a return link to the workspace when records capability is disabled', () => {
    vi.spyOn(authCtx, 'useAuth').mockReturnValue({
      ...baseAuth,
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '管理员',
        runtime_capabilities: { records: false, comparison: false, portability: false },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
    })

    render(
      <MemoryRouter>
        <RuntimeCapabilityGate kind="records">
          <div>records-child</div>
        </RuntimeCapabilityGate>
      </MemoryRouter>,
    )

    expect(screen.getByRole('heading', { name: '记录平台未启用' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '返回工作台' })).toHaveAttribute('href', '/')
    expect(screen.queryByText('records-child')).not.toBeInTheDocument()
  })

  it('provides a return link to the workspace when comparison capability is disabled', () => {
    vi.spyOn(authCtx, 'useAuth').mockReturnValue({
      ...baseAuth,
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '管理员',
        runtime_capabilities: { records: true, comparison: false, portability: false },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
    })

    render(
      <MemoryRouter>
        <RuntimeCapabilityGate kind="comparison">
          <div>comparison-child</div>
        </RuntimeCapabilityGate>
      </MemoryRouter>,
    )

    expect(screen.getByRole('heading', { name: '比较功能关闭' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '返回工作台' })).toHaveAttribute('href', '/')
    expect(screen.queryByText('comparison-child')).not.toBeInTheDocument()
  })

  it('renders children when required capabilities are enabled', () => {
    vi.spyOn(authCtx, 'useAuth').mockReturnValue({
      ...baseAuth,
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '管理员',
        runtime_capabilities: { records: true, comparison: true, portability: true },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
    })

    render(
      <MemoryRouter>
        <RuntimeCapabilityGate kind="comparison">
          <div>comparison-child</div>
        </RuntimeCapabilityGate>
      </MemoryRouter>,
    )

    expect(screen.getByText('comparison-child')).toBeInTheDocument()
  })
})
