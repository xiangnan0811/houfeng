import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { RecordTrashSettingsSection } from './RecordTrashSettingsSection'

const BASE = {
  version: 3,
  retention_days: 30,
  capacity_bytes: 1_000_000_000,
  status: 'disabled',
  first_enabled_at: null,
  managed_bytes: 250_000_000,
  protected_bytes: 40_000_000,
  total_bytes: 290_000_000,
  protected_count: 2,
  pending_count: 0,
  physical_released_bytes: null,
  next_expiry_at: null,
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

type Call = { url: string; method: string; body: unknown }

function stubFetch(handler: (call: Call, index: number) => Response) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const call = { url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined }
    calls.push(call)
    return handler(call, calls.length - 1)
  }))
  return calls
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('RecordTrashSettingsSection', () => {
  it('shows disabled status honestly without promising an expiry date', async () => {
    stubFetch(() => jsonResponse(BASE))
    render(<RecordTrashSettingsSection />)

    expect(await screen.findByText('自动清理未启用')).toBeInTheDocument()
    const facts = screen.getByLabelText('回收站规则与占用')
    expect(within(facts).queryByText('最早到期')).not.toBeInTheDocument()
    expect(within(facts).getByText('已物理释放').nextElementSibling).toHaveTextContent('未知')
    expect(screen.getByLabelText('保留天数')).toHaveValue('30')
    expect(screen.getByLabelText('容量上限')).toHaveValue('1000')
  })

  it('saves decimal MB with the read version and adopts the response', async () => {
    const calls = stubFetch((call) => call.method === 'PUT'
      ? jsonResponse({ ...BASE, version: 4, retention_days: 7, capacity_bytes: 2_500_000_000 })
      : jsonResponse(BASE))
    render(<RecordTrashSettingsSection />)

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.change(screen.getByLabelText('容量上限'), { target: { value: '2500' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByRole('status')).toHaveTextContent('回收站规则已保存')
    expect(calls.filter((call) => call.method === 'PUT').map((call) => call.body)).toEqual([
      { version: 3, retention_days: 7, capacity_bytes: 2_500_000_000 },
    ])
    expect(screen.getByLabelText('容量上限')).toHaveValue('2500')
    expect(calls.filter((call) => call.method === 'GET')).toHaveLength(1)
  })

  it('re-reads the latest rule after a version conflict instead of overwriting it', async () => {
    let reads = 0
    stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'conflict' }, 409)
      reads += 1
      return jsonResponse(reads === 1 ? BASE : { ...BASE, version: 5, retention_days: 90 })
    })
    render(<RecordTrashSettingsSection />)

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('规则已被其他会话修改')
    await waitFor(() => expect(screen.getByLabelText('保留天数')).toHaveValue('90'))
    expect(screen.getByRole('alert')).toHaveTextContent('已载入最新规则')
    expect(screen.getByRole('button', { name: '保存规则' })).toBeEnabled()
    expect(reads).toBe(2)
  })

  it('keeps saving locked when the re-read after a conflict fails', async () => {
    let reads = 0
    const calls = stubFetch((call) => {
      if (call.method === 'PUT') return jsonResponse({ error: 'conflict' }, 409)
      reads += 1
      if (reads === 2) return jsonResponse({ error: 'unavailable' }, 503)
      return jsonResponse(reads === 1 ? BASE : { ...BASE, version: 5, retention_days: 90 })
    })
    render(<RecordTrashSettingsSection />)

    fireEvent.change(await screen.findByLabelText('保留天数'), { target: { value: '7' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(await screen.findByText('规则已被其他会话修改，最新规则读取失败。重新读取成功前不能保存。')).toBeInTheDocument()
    expect(screen.queryByText(/已载入最新规则/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存规则' })).toBeDisabled()
    expect(screen.getByLabelText('保留天数')).toHaveAttribute('readonly')
    fireEvent.submit(screen.getByLabelText('保留天数').closest('form')!)
    expect(calls.filter((call) => call.method === 'PUT')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    expect(await screen.findByText('规则已被其他会话修改，已载入最新规则，请确认后再保存。')).toBeInTheDocument()
    expect(screen.getByLabelText('保留天数')).toHaveValue('90')
    expect(screen.getByRole('button', { name: '保存规则' })).toBeEnabled()
    expect(reads).toBe(3)
  })

  it('rejects out-of-range input locally and focuses the field', async () => {
    const calls = stubFetch(() => jsonResponse(BASE))
    render(<RecordTrashSettingsSection />)

    const capacity = await screen.findByLabelText('容量上限')
    fireEvent.change(capacity, { target: { value: '0.5' } })
    fireEvent.click(screen.getByRole('button', { name: '保存规则' }))

    expect(capacity).toHaveAttribute('aria-invalid', 'true')
    expect(capacity).toHaveAccessibleDescription(/整数 MB/)
    expect(capacity).toHaveFocus()
    expect(calls.some((call) => call.method === 'PUT')).toBe(false)
  })

  it('keeps rules read-only and metrics unknown while the policy is unavailable', async () => {
    stubFetch(() => jsonResponse({
      ...BASE,
      version: 0,
      status: 'unavailable',
      managed_bytes: null,
      protected_bytes: null,
      total_bytes: null,
      protected_count: null,
      pending_count: null,
    }))
    render(<RecordTrashSettingsSection />)

    expect(await screen.findByText('策略不可用')).toBeInTheDocument()
    expect(screen.getByLabelText('保留天数')).toBeDisabled()
    expect(screen.getByRole('button', { name: '保存规则' })).toBeDisabled()
    expect(screen.getByText('可管理占用').nextElementSibling).toHaveTextContent('未知')
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
  })

  it('closes for a session the server no longer treats as supervisor', async () => {
    stubFetch(() => jsonResponse({ error: 'forbidden' }, 403))
    render(<RecordTrashSettingsSection />)

    expect(await screen.findByRole('heading', { name: '无权管理回收站策略' })).toBeInTheDocument()
    expect(screen.queryByLabelText('保留天数')).not.toBeInTheDocument()
  })
})
