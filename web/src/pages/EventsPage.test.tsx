import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { EventsPage } from './EventsPage'

function mockJSONResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
    text: async () => JSON.stringify(body),
  } as Response
}

function mockEventsResponse(events: unknown[], status = 200) {
  return mockJSONResponse({ items: events }, status)
}

function mockMonitoringInstancesResponse(monitoring: unknown[] = []) {
  return mockJSONResponse(monitoring)
}

function mockTargetsResponse(targets: unknown[] = []) {
  return mockJSONResponse(targets)
}

function mockDashboardResponse(overrides = {}) {
  return mockJSONResponse({
    recent_new_incident_count: 3,
    recent_recovery_count: 1,
    new_incident_trend_24h: [0, 1, 0, 2, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
    recovery_trend_24h: [0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
    ...overrides,
  })
}

const SAMPLE_EVENTS = [
  {
    event_id: 'evt_001',
    incident_id: 'inc_001',
    incident_class: 'connectivity',
    object_type: 'monitoring_instance',
    object_id: 'mi_001',
    event_type: 'incident_started',
    severity: '告警',
    summary: '监控实例连接超时',
    created_at: '2026-05-28T10:00:00Z',
  },
  {
    event_id: 'evt_002',
    incident_id: 'inc_002',
    incident_class: 'certificate',
    object_type: 'target',
    object_id: 'tg_001',
    event_type: 'incident_escalated',
    severity: '严重',
    summary: '证书即将过期',
    created_at: '2026-05-28T09:30:00Z',
  },
]

const SAMPLE_MONITORING_INSTANCES = [{ monitoring_instance_id: 'mi_001', display_name: '生产监控实例-01' }]
const SAMPLE_TARGETS = [{ target_id: 'tg_001', name: 'api.example.com' }]

function setupFetchMock(options: {
  events?: unknown[]
  eventsStatus?: number
  monitoring?: unknown[]
  targets?: unknown[]
  dashboard?: object | null
}) {
  const {
    events = SAMPLE_EVENTS,
    eventsStatus = 200,
    monitoring = SAMPLE_MONITORING_INSTANCES,
    targets = SAMPLE_TARGETS,
    dashboard = {},
  } = options

  return vi.fn((url: string) => {
    if (url.startsWith('/api/events')) return Promise.resolve(mockEventsResponse(events, eventsStatus))
    if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse(monitoring))
    if (url === '/api/targets') return Promise.resolve(mockTargetsResponse(targets))
    if (url === '/api/dashboard') return Promise.resolve(mockDashboardResponse(dashboard ?? {}))
    return Promise.resolve(mockJSONResponse({}, 404))
  })
}

function EventsLocationProbe() {
  const location = useLocation()
  return <div data-testid="events-location">{`${location.pathname}${location.search}`}</div>
}

function renderEventsPage(initialEntry = '/events') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <EventsLocationProbe />
      <EventsPage />
    </MemoryRouter>,
  )
}

describe('EventsPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows loading state then renders day-grouped event rows', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument()
    expect(screen.getByText('正在加载事件…')).toBeInTheDocument()

    await waitFor(() =>
      expect(screen.getByText('监控实例连接超时')).toBeInTheDocument(),
    )
    expect(screen.getByText('证书即将过期')).toBeInTheDocument()
    expect(screen.getAllByText('告警').length).toBeGreaterThan(0)
    expect(screen.getAllByText('严重').length).toBeGreaterThan(0)
    expect(screen.queryByText('新增异常 (24h)')).not.toBeInTheDocument()
    expect(screen.getByText('全部时间')).toBeInTheDocument()
  })

  it('retains the anomaly view in its URL and restores it after remounting', async () => {
    const recovered = { ...SAMPLE_EVENTS[0], event_id: 'evt_recovered', event_type: 'incident_recovered', summary: '连接已恢复' }
    vi.stubGlobal('fetch', setupFetchMock({ events: [...SAMPLE_EVENTS, recovered] }))
    const view = renderEventsPage()
    expect(await screen.findByText('连接已恢复')).toBeInTheDocument()
    fireEvent.click(within(screen.getByRole('group', { name: '事件视图' })).getByRole('button', { name: /^异常/ }))
    await waitFor(() => expect(screen.getByTestId('events-location')).toHaveTextContent('view=anomaly'))
    expect(screen.queryByText('连接已恢复')).not.toBeInTheDocument()
    const url = screen.getByTestId('events-location').textContent!
    view.unmount()

    renderEventsPage(url)
    expect(await screen.findByText('监控实例连接超时')).toBeInTheDocument()
    expect(screen.queryByText('连接已恢复')).not.toBeInTheDocument()
    const views = screen.getByRole('group', { name: '事件视图' })
    expect(within(views).getByRole('button', { name: /^异常/ })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(views).getByRole('button', { name: /^全部/ }))
    await waitFor(() => expect(screen.getByText('连接已恢复')).toBeInTheDocument())
    expect(screen.getByTestId('events-location')).not.toHaveTextContent('view=anomaly')
  })

  it('preserves the anomaly view when applying drawer and object filters and reopening the URL', async () => {
    const recovered = { ...SAMPLE_EVENTS[0], event_id: 'evt_recovered', event_type: 'incident_recovered', summary: '连接已恢复' }
    vi.stubGlobal('fetch', setupFetchMock({ events: [...SAMPLE_EVENTS, recovered] }))
    const view = renderEventsPage('/events?view=anomaly')
    await screen.findByText('监控实例连接超时')
    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const filters = screen.getByRole('dialog', { name: '事件高级筛选' })
    fireEvent.change(within(filters).getByLabelText('严重度'), { target: { value: '告警' } })
    fireEvent.click(within(filters).getByRole('button', { name: '应用筛选' }))
    await waitFor(() => expect(screen.getByTestId('events-location')).toHaveTextContent('view=anomaly'))
    expect(screen.getByTestId('events-location')).toHaveTextContent('severity=')
    fireEvent.click(await screen.findByRole('button', { name: /监控实例连接超时/ }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '仅看此对象' }))
    await waitFor(() => expect(screen.getByTestId('events-location')).toHaveTextContent('object_id=mi_001'))
    expect(screen.getByTestId('events-location')).toHaveTextContent('view=anomaly')
    const url = screen.getByTestId('events-location').textContent!
    view.unmount()
    renderEventsPage(url)
    await screen.findByText('监控实例连接超时')
    expect(screen.queryByText('连接已恢复')).not.toBeInTheDocument()
    expect(within(screen.getByRole('group', { name: '事件视图' })).getByRole('button', { name: /^异常/ })).toHaveAttribute('aria-pressed', 'true')
  })

  it('switches all and anomaly locally without requesting the events again', async () => {
    const recovered = { ...SAMPLE_EVENTS[0], event_id: 'evt_recovered', event_type: 'incident_recovered', summary: '连接已恢复' }
    const baseFetch = setupFetchMock({ events: [...SAMPLE_EVENTS, recovered] })
    let eventCalls = 0
    const fetchMock = vi.fn((url: string) => {
      if (url.startsWith('/api/events') && ++eventCalls > 1) return Promise.resolve(mockEventsResponse([], 500))
      return baseFetch(url)
    })
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage()
    await screen.findByText('连接已恢复')
    const views = screen.getByRole('group', { name: '事件视图' })
    fireEvent.click(within(views).getByRole('button', { name: /^异常/ }))
    expect(screen.queryByText('连接已恢复')).not.toBeInTheDocument()
    expect(screen.getByTestId('events-location')).toHaveTextContent('view=anomaly')
    fireEvent.click(within(views).getByRole('button', { name: /^全部/ }))
    expect(screen.getByText('连接已恢复')).toBeInTheDocument()
    expect(screen.getByTestId('events-location')).not.toHaveTextContent('view=anomaly')
    expect(eventCalls).toBe(1)
  })

  it('applies the latest local view to a pending load-more response', async () => {
    const loaded = Array.from({ length: 200 }, (_, index) => ({
      ...SAMPLE_EVENTS[0], event_id: `recovered_${index}`, event_type: 'incident_recovered', summary: `恢复 ${index}`,
    }))
    const older = { ...loaded[0], event_id: 'older', summary: '更早的恢复' }
    let resolveMore!: (response: Response) => void
    const more = new Promise<Response>(resolve => { resolveMore = resolve })
    let eventCalls = 0
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url.startsWith('/api/events')) {
        eventCalls++
        return url.includes('limit=400') ? more : Promise.resolve(mockEventsResponse(loaded))
      }
      if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse())
      if (url === '/api/targets') return Promise.resolve(mockTargetsResponse())
      return Promise.resolve(mockJSONResponse({}, 404))
    }))
    renderEventsPage('/events?view=anomaly')
    await screen.findByText('当前已加载区间没有匹配事件，仍有更早事件未载入。')
    fireEvent.click(screen.getByRole('button', { name: '加载后续' }))
    expect(screen.getByRole('button', { name: '正在加载后续…' })).toBeDisabled()
    const views = screen.getByRole('group', { name: '事件视图' })
    fireEvent.click(within(views).getByRole('button', { name: /^全部/ }))
    await act(async () => resolveMore(mockEventsResponse([...loaded, older])))
    expect(await screen.findByText('更早的恢复')).toBeInTheDocument()
    expect(screen.getByTestId('events-location')).toHaveTextContent('page=11')
    expect(eventCalls).toBe(2)
  })

  it('forwards object_id from the URL into the events query', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage('/events?object_type=monitoring_instance&object_id=mi_001')

    await waitFor(() =>
      expect(fetchMock.mock.calls.some((call) =>
        String(call[0]).includes('/api/events?')
        && String(call[0]).includes('object_type=monitoring_instance')
        && String(call[0]).includes('object_id=mi_001'),
      )).toBe(true),
    )
  })

  it('shows object_id as a clearable chip and drops it when object type changes', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage('/events?object_type=monitoring_instance&object_id=mi_001')

    await waitFor(() =>
      expect(screen.getByRole('button', { name: /移除筛选 对象: / })).toBeInTheDocument(),
    )

    fireEvent.change(screen.getByLabelText('对象类型'), { target: { value: 'target' } })

    await waitFor(() =>
      expect(fetchMock.mock.calls.some((call) =>
        String(call[0]).includes('/api/events?')
        && String(call[0]).includes('object_type=target')
        && !String(call[0]).includes('object_id='),
      )).toBe(true),
    )
    expect(screen.queryByRole('button', { name: /移除筛选 对象: / })).not.toBeInTheDocument()
  })

  it('renders error state when API fails', async () => {
    vi.stubGlobal('fetch', setupFetchMock({ eventsStatus: 500 }))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText(/事件加载失败/)).toBeInTheDocument(),
    )
    expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })

  it('renders empty state when no events', async () => {
    vi.stubGlobal('fetch', setupFetchMock({ events: [] }))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText('还没有状态变更事件。')).toBeInTheDocument(),
    )
  })

  it('does not stack dashboard stats above the event stream', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText('监控实例连接超时')).toBeInTheDocument(),
    )
    expect(screen.queryByText('新增异常 (24h)')).not.toBeInTheDocument()
    expect(screen.queryByText('已恢复 (24h)')).not.toBeInTheDocument()
  })

  it('resolves object names from monitoring and targets', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText(/生产监控实例-01/)).toBeInTheDocument(),
    )
    expect(screen.getByText(/api\.example\.com/)).toBeInTheDocument()
  })

  it('renders Chinese incident classes instead of snake_case in event detail drawer', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText('监控实例连接超时')).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByRole('button', { name: /监控实例连接超时/ }))
    const detail = await screen.findByRole('dialog')
    expect(within(detail).getByText('连通性')).toBeInTheDocument()
    expect(within(detail).queryByText('connectivity')).not.toBeInTheDocument()
    fireEvent.click(within(detail).getByRole('button', { name: '关闭' }))

    fireEvent.click(screen.getByRole('button', { name: /证书即将过期/ }))
    const detail2 = await screen.findByRole('dialog')
    expect(within(detail2).getByText('证书')).toBeInTheDocument()
    expect(within(detail2).queryByText('certificate')).not.toBeInTheDocument()
  })

  it('filters locally by incident_class', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByText('监控实例连接超时')).toBeInTheDocument(),
    )
    expect(screen.getByText('证书即将过期')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('异常类别'), { target: { value: 'connectivity' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() =>
      expect(screen.queryByText('证书即将过期')).not.toBeInTheDocument(),
    )
    expect(screen.getByText('监控实例连接超时')).toBeInTheDocument()
  })

  it('has CSV export button', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByRole('button', { name: '导出 CSV' })).toBeInTheDocument(),
    )
  })

  it('opens advanced filter drawer', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument(),
    )

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))

    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    const timeRange = within(drawer).getByRole('group', { name: '事件时间范围' })
    expect(timeRange).toBeInTheDocument()
    expect(within(timeRange).getByRole('button', { name: '全部时间' })).toHaveAttribute('aria-pressed', 'true')
    expect(within(timeRange).queryByRole('tab')).not.toBeInTheDocument()
  })

  it('folds a dateless custom range back to all time and omits time_range from the URL', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)
    function SearchProbe() {
      const location = useLocation()
      return <output aria-label="当前查询参数">{location.search}</output>
    }
    render(
      <MemoryRouter initialEntries={['/events']}>
        <Routes>
          <Route
            path="/events"
            element={(
              <>
                <EventsPage />
                <SearchProbe />
              </>
            )}
          />
        </Routes>
      </MemoryRouter>,
    )

    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    fireEvent.click(within(drawer).getByRole('button', { name: '自定义' }))
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '事件高级筛选' })).not.toBeInTheDocument()
    })
    expect(screen.getByText('全部时间')).toBeInTheDocument()
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('')
    await waitFor(() => {
      const lastEventsCall = [...fetchMock.mock.calls].reverse().find((call) => String(call[0]).startsWith('/api/events'))
      expect(lastEventsCall).toBeTruthy()
      const url = String(lastEventsCall?.[0])
      expect(url).not.toContain('created_from')
      expect(url).not.toContain('created_to')
      expect(url).not.toContain('time_range')
    })
  })

  it('selects the maintenance view tab when opened from a maintenance-only dashboard link', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage('/events?maintenance_only=1')
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument(),
    )
    const views = screen.getByRole('group', { name: '事件视图' })
    expect(within(views).getByRole('button', { name: /^维护/ })).toHaveAttribute('aria-pressed', 'true')
  })

  it('switches the events time range via the density band and returns to all time', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument(),
    )
    const rangeControl = screen.getByRole('group', { name: '密度带时间范围' })
    fireEvent.click(within(rangeControl).getByRole('button', { name: '24h' }))
    expect(within(rangeControl).getByRole('button', { name: '24h' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(rangeControl).getByRole('button', { name: '全部' }))
    expect(within(rangeControl).getByRole('button', { name: '全部' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('preserves trailing spaces in keyword search input draft and resets when cleared', async () => {
    vi.stubGlobal('fetch', setupFetchMock({}))
    renderEventsPage()
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: '事件流' })).toBeInTheDocument(),
    )

    const input = screen.getByLabelText('搜索事件摘要') as HTMLInputElement
    fireEvent.change(input, { target: { value: '超时 ' } })
    expect(input.value).toBe('超时 ')
    await screen.findByText('监控实例连接超时')

    fireEvent.click(screen.getByRole('button', { name: '清除搜索' }))
    await waitFor(() => expect(input.value).toBe(''))
  })

  it('keeps load-more available when local filters reduce loaded page to zero while more events exist', async () => {
    const manyConnectivity = Array.from({ length: 200 }, (_, index) => ({
      event_id: `evt_${index}`,
      incident_id: `inc_${index}`,
      incident_class: 'connectivity',
      object_type: 'monitoring_instance',
      object_id: 'mi_001',
      event_type: 'incident_started',
      severity: '告警',
      summary: `连接超时 ${index}`,
      created_at: '2026-05-28T10:00:00Z',
    }))
    const certEvents = Array.from({ length: 25 }, (_, index) => ({
      event_id: `evt_cert_${index}`,
      incident_id: `inc_cert_${index}`,
      incident_class: 'certificate',
      object_type: 'target',
      object_id: 'tg_001',
      event_type: 'incident_escalated',
      severity: '严重',
      summary: `证书即将过期 ${index}`,
      created_at: '2026-05-27T10:00:00Z',
    }))
    const fetchMock = vi.fn((url: string) => {
      if (url.startsWith('/api/events')) {
        if (url.includes('limit=400')) {
          return Promise.resolve(mockEventsResponse([...manyConnectivity, ...certEvents]))
        }
        return Promise.resolve(mockEventsResponse(manyConnectivity))
      }
      if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse())
      if (url === '/api/targets') return Promise.resolve(mockTargetsResponse())
      return Promise.resolve(mockJSONResponse({}, 404))
    })
    vi.stubGlobal('fetch', fetchMock)

    renderEventsPage()
    await waitFor(() => expect(screen.getByText('连接超时 0')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    fireEvent.change(within(drawer).getByLabelText('异常类别'), { target: { value: 'certificate' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))
    await waitFor(() => expect(screen.getByText('当前已加载区间没有匹配事件，仍有更早事件未载入。')).toBeInTheDocument())
    const loadMoreBtn = screen.getByRole('button', { name: '加载后续' })
    fireEvent.click(loadMoreBtn)

    await waitFor(() => expect(screen.getByText('证书即将过期 0')).toBeInTheDocument())
    expect(screen.getByText('证书即将过期 19')).toBeInTheDocument()
    expect(screen.queryByText('证书即将过期 20')).not.toBeInTheDocument()
    expect(screen.getByTestId('events-location')).not.toHaveTextContent('page=2')
    expect(fetchMock.mock.calls.some(([url]) => url === '/api/events?limit=400')).toBe(true)
  })

  it.each(['boundary retained', 'boundary expired', 'boundary has no ID', 'older match'] as const)(
    'loads more using the older boundary when %s',
    async (scenario) => {
      const loaded = Array.from({ length: 200 }, (_, index) => ({
        ...SAMPLE_EVENTS[0]!,
        event_id: scenario === 'boundary has no ID' && index === 199 ? undefined : `evt_${index}`,
        incident_class: index < 20 ? 'certificate' : 'connectivity',
        summary: index < 20 ? `匹配事件 ${index}` : `其他事件 ${index}`,
      }))
      const newHead = { ...loaded[0]!, event_id: 'evt_new', summary: '新到匹配事件' }
      const older = { ...loaded[0]!, event_id: 'evt_older', summary: '更早匹配事件' }
      const wider = scenario === 'boundary retained'
        ? [newHead, ...loaded.slice(0, 198), loaded[199]!]
        : scenario === 'boundary expired'
          ? [newHead, ...loaded.slice(0, 198), older]
          : [newHead, ...loaded, older]
      const fetchMock = vi.fn((url: string) => {
        if (url.startsWith('/api/events')) return Promise.resolve(mockEventsResponse(url.includes('limit=400') ? wider : loaded))
        if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse())
        if (url === '/api/targets') return Promise.resolve(mockTargetsResponse())
        return Promise.resolve(mockJSONResponse({}, 404))
      })
      vi.stubGlobal('fetch', fetchMock)
      renderEventsPage('/events?incident_class=certificate')
      await screen.findByText('匹配事件 0')
      fireEvent.click(screen.getByRole('button', { name: '加载后续' }))

      if (scenario === 'older match') {
        await screen.findByText('更早匹配事件')
        await waitFor(() => expect(screen.getByTestId('events-location')).toHaveTextContent('page=2'))
      } else {
        await screen.findByText('新到匹配事件')
        expect(screen.getByTestId('events-location')).not.toHaveTextContent('page=2')
        expect(screen.queryByText('匹配事件 19')).not.toBeInTheDocument()
      }
      expect(fetchMock.mock.calls.some(([url]) => url.includes('limit=400'))).toBe(true)
    },
  )

  it('does not advance for tied known or ID-less matches reordered past the boundary', async () => {
    const loaded = Array.from({ length: 200 }, (_, index) => ({
      ...SAMPLE_EVENTS[0]!,
      event_id: `evt_${index}`,
      incident_class: index < 20 ? 'certificate' : 'connectivity',
      summary: index < 20 ? `匹配事件 ${index}` : `其他事件 ${index}`,
    }))
    const newHead = { ...loaded[0]!, event_id: 'evt_new', summary: '新到匹配事件' }
    const idless = { ...loaded[0]!, event_id: undefined, summary: '无 ID 匹配事件' }
    const wider = [newHead, ...loaded.slice(0, 19), ...loaded.slice(20), loaded[19]!, idless]
    const fetchMock = vi.fn((url: string) => {
      if (url.startsWith('/api/events')) return Promise.resolve(mockEventsResponse(url.includes('limit=400') ? wider : loaded))
      if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse())
      if (url === '/api/targets') return Promise.resolve(mockTargetsResponse())
      return Promise.resolve(mockJSONResponse({}, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage('/events?incident_class=certificate')
    await screen.findByText('匹配事件 0')
    fireEvent.click(screen.getByRole('button', { name: '加载后续' }))

    await screen.findByText('新到匹配事件')
    expect(screen.getByTestId('events-location')).not.toHaveTextContent('page=2')
    expect(screen.queryByText('匹配事件 19')).not.toBeInTheDocument()
    expect(fetchMock.mock.calls.some(([url]) => url.includes('limit=400'))).toBe(true)
  })

  it('includes reordered known matches when locating the first newly loaded match', async () => {
    const loaded = Array.from({ length: 200 }, (_, index) => ({
      ...SAMPLE_EVENTS[0]!,
      event_id: `evt_${index}`,
      incident_class: index < 40 ? 'certificate' : 'connectivity',
      summary: index < 40 ? `匹配事件 ${index}` : `其他事件 ${index}`,
    }))
    const newHead = { ...loaded[0]!, event_id: 'evt_new', summary: '新到匹配事件' }
    const older = { ...loaded[0]!, event_id: 'evt_older', summary: '更早匹配事件' }
    const wider = [newHead, ...loaded.slice(0, 20), ...loaded.slice(40), ...loaded.slice(20, 40), older]
    const fetchMock = vi.fn((url: string) => {
      if (url.startsWith('/api/events')) return Promise.resolve(mockEventsResponse(url.includes('limit=400') ? wider : loaded))
      if (url === '/api/monitoring-instances') return Promise.resolve(mockMonitoringInstancesResponse())
      if (url === '/api/targets') return Promise.resolve(mockTargetsResponse())
      return Promise.resolve(mockJSONResponse({}, 404))
    })
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage('/events?incident_class=certificate')
    await screen.findByText('匹配事件 0')
    fireEvent.click(screen.getByRole('button', { name: '下一页' }))
    await screen.findByText('匹配事件 39')
    fireEvent.click(screen.getByRole('button', { name: '加载后续' }))

    await screen.findByText('更早匹配事件')
    await waitFor(() => expect(screen.getByTestId('events-location')).toHaveTextContent('page=3'))
    expect(screen.getByText('匹配事件 39')).toBeInTheDocument()
    expect(screen.queryByText('匹配事件 20')).not.toBeInTheDocument()
  })

  it('preserves and selects the exact instant during a daylight overlap', async () => {
    // Model New York's 2026 fall-back independently of the test runner's own time zone.
    const local = (date: Date) => new Date(date.getTime() - (date.getTime() < Date.parse('2026-11-01T06:00:00Z') ? 4 : 5) * 3_600_000)
    vi.spyOn(Date.prototype, 'getFullYear').mockImplementation(function (this: Date) { return local(this).getUTCFullYear() })
    vi.spyOn(Date.prototype, 'getMonth').mockImplementation(function (this: Date) { return local(this).getUTCMonth() })
    vi.spyOn(Date.prototype, 'getDate').mockImplementation(function (this: Date) { return local(this).getUTCDate() })
    vi.spyOn(Date.prototype, 'getHours').mockImplementation(function (this: Date) { return local(this).getUTCHours() })
    vi.spyOn(Date.prototype, 'getMinutes').mockImplementation(function (this: Date) { return local(this).getUTCMinutes() })
    vi.spyOn(Date.prototype, 'getSeconds').mockImplementation(function (this: Date) { return local(this).getUTCSeconds() })
    vi.spyOn(Date.prototype, 'getMilliseconds').mockImplementation(function (this: Date) { return local(this).getUTCMilliseconds() })
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)
    renderEventsPage('/events?time_range=custom&created_from=2026-11-01T06%3A30%3A00Z')

    await waitFor(() => expect(fetchMock.mock.calls.some(([url]) => url.startsWith('/api/events?'))).toBe(true))
    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    let drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    const start = within(drawer).getByLabelText('开始时间')
    expect(start).toHaveValue('2026-11-01T01:30')
    expect(within(drawer).getByRole('button', { name: '较晚（UTC-05:00）' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.change(start, { target: { value: '2026-11-01T01:45' } })
    expect(within(drawer).getByRole('button', { name: '较晚（UTC-05:00）' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))
    await waitFor(() => {
      const calls = fetchMock.mock.calls.filter(([url]) => url.startsWith('/api/events?'))
      const params = new URL(calls.at(-1)![0], 'http://localhost').searchParams
      expect(params.get('created_from')).toBe('2026-11-01T01:45:00-05:00')
      expect(Date.parse(params.get('created_from')!)).toBe(Date.parse('2026-11-01T06:45:00Z'))
    })

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    expect(within(drawer).getByRole('button', { name: '较晚（UTC-05:00）' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(drawer).getByRole('button', { name: '较早（UTC-04:00）' }))
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))
    await waitFor(() => {
      const calls = fetchMock.mock.calls.filter(([url]) => url.startsWith('/api/events?'))
      const params = new URL(calls.at(-1)![0], 'http://localhost').searchParams
      expect(params.get('created_from')).toBe('2026-11-01T01:45:00-04:00')
      expect(Date.parse(params.get('created_from')!)).toBe(Date.parse('2026-11-01T05:45:00Z'))
    })
  })

  it('escapes commas, quotes, and newlines in all CSV export cells and uses datetime-local inputs', async () => {
    const csvSpy = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock')
    const revokeSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    let capturedBlob: Blob | undefined
    csvSpy.mockImplementation((obj: Blob | MediaSource) => {
      capturedBlob = obj as Blob
      return 'blob:mock'
    })

    vi.stubGlobal('fetch', setupFetchMock({
      events: [
        {
          event_id: 'evt_csv',
          incident_id: 'inc_csv',
          incident_class: 'connectivity',
          object_type: 'monitoring_instance',
          object_id: 'mi_csv',
          event_type: 'incident_started',
          severity: '告警',
          summary: '=1+1\n+SUM(A1), "quoted"',
          created_at: '2026-05-28T10:00:00Z',
        },
        {
          event_id: 'evt_csv_ws',
          incident_id: 'inc_csv_ws',
          incident_class: '@cmd',
          object_type: 'monitoring_instance',
          object_id: 'mi_csv_ws',
          event_type: 'incident_started',
          severity: '告警',
          summary: '  =leadingSpace',
          created_at: '2026-05-28T09:00:00Z',
        },
      ],
      monitoring: [
        { monitoring_instance_id: 'mi_csv', display_name: 'Edge, "Primary"' },
        { monitoring_instance_id: 'mi_csv_ws', display_name: '-dashNode' },
      ],
    }))

    renderEventsPage()
    await waitFor(() => expect(screen.getByText(/Edge, "Primary"/)).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: '导出 CSV' }))
    expect(clickSpy).toHaveBeenCalled()
    expect(revokeSpy).toHaveBeenCalledWith('blob:mock')
    const text = await new Promise<string>((resolve) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.readAsText(capturedBlob!)
    })
    expect(text).toContain('"\'=1+1\n+SUM(A1), ""quoted"""')
    expect(text).toContain('"Edge, ""Primary"""')
    expect(text).toContain('"\'  =leadingSpace"')
    expect(text).toContain('"\'-dashNode"')
    expect(text).toContain('"\'@cmd"')

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    fireEvent.click(within(drawer).getByRole('button', { name: '自定义' }))
    fireEvent.click(within(drawer).getByLabelText('开始时间'))
    fireEvent.click(within(drawer).getByLabelText('结束时间'))
    const startInput = within(drawer).getByLabelText('开始时间')
    const endInput = within(drawer).getByLabelText('结束时间')
    expect(startInput).toHaveAttribute('type', 'datetime-local')
    expect(endInput).toHaveAttribute('type', 'datetime-local')

    fireEvent.change(startInput, { target: { value: '2026-05-28T09:00' } })
    fireEvent.change(endInput, { target: { value: '2026-05-28T18:30' } })
    fireEvent.click(within(drawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() => {
      const url = screen.getByTestId('events-location').textContent ?? ''
      const params = new URLSearchParams(url.split('?')[1] ?? '')
      expect(params.get('time_range')).toBe('custom')
      expect(params.get('created_from')).toMatch(/^2026-05-28T09:00:00(?:[+-]\d{2}:\d{2}|Z)$/)
      expect(params.get('created_to')).toMatch(/^2026-05-28T18:30:00(?:[+-]\d{2}:\d{2}|Z)$/)
    })
  })

  it('preserves UTC midnight cutoff for legacy date-only created_from/created_to query params', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)

    renderEventsPage('/events?time_range=custom&created_from=2026-05-28')

    await waitFor(() => {
      const eventCall = fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/events'))
      expect(eventCall).toBeTruthy()
      expect(String(eventCall?.[0])).toContain('created_from=2026-05-28T00%3A00%3A00.000Z')
    })
    expect(screen.getByTestId('events-location')).toHaveTextContent('/events?time_range=custom&created_from=2026-05-28')
  })

  it('preserves fractional seconds when formatting naive timestamps and clears whitespace-only keyword draft on reset', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)

    renderEventsPage('/events?time_range=custom&created_from=2026-05-28T09%3A00%3A00.500')

    await waitFor(() => {
      const eventCall = fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/events'))
      expect(eventCall).toBeTruthy()
      const requestUrl = new URL(String(eventCall?.[0]), 'http://127.0.0.1')
      const createdFrom = requestUrl.searchParams.get('created_from')
      expect(createdFrom).toBeTruthy()
      expect(createdFrom).toContain('.500')
      expect(new Date(createdFrom!).getTime()).toBe(new Date('2026-05-28T09:00:00.500').getTime())
    })

    // Reopening the drawer preserves fractional seconds and step="0.001" allows fractional edits.
    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const initialDrawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    const startInput = within(initialDrawer).getByLabelText('开始时间') as HTMLInputElement
    fireEvent.click(within(initialDrawer).getByLabelText('结束时间'))
    const endInput = within(initialDrawer).getByLabelText('结束时间') as HTMLInputElement
    expect(startInput).toHaveAttribute('step', '0.001')
    expect(endInput).toHaveAttribute('step', '0.001')
    expect(startInput.value).toBe('2026-05-28T09:00:00.500')
    expect(startInput.checkValidity()).toBe(true)

    fireEvent.change(endInput, { target: { value: '2026-05-28T18:30:15.250' } })
    expect(endInput.value).toBe('2026-05-28T18:30:15.250')
    expect(endInput.checkValidity()).toBe(true)
    fireEvent.click(within(initialDrawer).getByRole('button', { name: '应用筛选' }))

    await waitFor(() => {
      const eventCalls = fetchMock.mock.calls.filter(([url]) => String(url).startsWith('/api/events'))
      const latestUrl = new URL(String(eventCalls.at(-1)?.[0]), 'http://127.0.0.1')
      const createdTo = latestUrl.searchParams.get('created_to')
      expect(createdTo).toBeTruthy()
      expect(createdTo).toContain('.250')
      expect(new Date(createdTo!).getTime()).toBe(new Date('2026-05-28T18:30:15.250').getTime())
    })

    // Reopen once more to confirm submitted fractional end cutoff round-trips in the input.
    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const reopenedDrawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    expect((within(reopenedDrawer).getByLabelText('结束时间') as HTMLInputElement).value).toBe('2026-05-28T18:30:15.250')
    fireEvent.click(within(reopenedDrawer).getAllByRole('button', { name: '关闭' }).at(-1)!)

    const keywordInput = screen.getByLabelText('搜索事件摘要') as HTMLInputElement
    fireEvent.change(keywordInput, { target: { value: '   ' } })
    expect(keywordInput.value).toBe('   ')

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer = await screen.findByRole('dialog', { name: '事件高级筛选' })
    fireEvent.click(within(drawer).getByRole('button', { name: '重置筛选' }))

    await waitFor(() => {
      expect(keywordInput.value).toBe('')
    })
  })

  it('preserves four-digit zero-padded years below 1000 and exact instants for historical sub-minute offsets', async () => {
    const fetchMock = setupFetchMock({})
    vi.stubGlobal('fetch', fetchMock)

    const { unmount } = renderEventsPage('/events?time_range=custom&created_from=0999-05-28T09%3A00%3A00.500&created_to=0999-05-28')
    await waitFor(() => {
      const eventCall = fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/events'))
      expect(eventCall).toBeTruthy()
      const requestUrl = new URL(String(eventCall?.[0]), 'http://127.0.0.1')
      expect(new Date(requestUrl.searchParams.get('created_from')!).getTime()).toBe(
        new Date('0999-05-28T09:00:00.500').getTime(),
      )
      expect(requestUrl.searchParams.get('created_to')).toBe('0999-05-28T00:00:00.000Z')
    })

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer0999 = await screen.findByRole('dialog', { name: '事件高级筛选' })
    const start0999 = within(drawer0999).getByLabelText('开始时间') as HTMLInputElement
    const end0999 = within(drawer0999).getByLabelText('结束时间') as HTMLInputElement
    expect(start0999.value).toBe('0999-05-28T09:00:00.500')
    expect(start0999.checkValidity()).toBe(true)
    expect(end0999.value).toMatch(/^0999-05-2\dT/)
    expect(end0999.checkValidity()).toBe(true)
    unmount()

    fetchMock.mockClear()
    renderEventsPage('/events?time_range=custom&created_from=1900-05-28T09%3A00%3A00.500')
    await waitFor(() => {
      const eventCall = fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/events'))
      expect(eventCall).toBeTruthy()
      const requestUrl = new URL(String(eventCall?.[0]), 'http://127.0.0.1')
      expect(new Date(requestUrl.searchParams.get('created_from')!).getTime()).toBe(
        new Date('1900-05-28T09:00:00.500').getTime(),
      )
    })

    fireEvent.click(screen.getByRole('button', { name: /^筛选(?:\s*\d+)?$/ }))
    const drawer1900 = await screen.findByRole('dialog', { name: '事件高级筛选' })
    const start1900 = within(drawer1900).getByLabelText('开始时间') as HTMLInputElement
    expect(start1900.value).toBe('1900-05-28T09:00:00.500')
    expect(start1900.checkValidity()).toBe(true)
  })
})
