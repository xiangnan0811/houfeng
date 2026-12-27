import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as authContext from '../../lib/auth-context'
import type { RecordDetail } from '../../lib/types'
import { RecordSearchPage } from './RecordSearchPage'
import { broadcastRecordInvalidation, createRecordSecurityController } from '../../lib/recordSecurity'
import type * as DraftBuffers from './draftBuffer'

vi.mock('../../lib/recordClientCleanupConsumer', () => ({
  reconcileRecordList: async (_userId: string, ids: string[]) => new Set(ids),
}))

vi.mock('./draftBuffer', async (importOriginal) => {
  const actual = await importOriginal<typeof DraftBuffers>()
  return { ...actual, openIndexedDBDraftBuffer: () => actual.memoryDraftBufferStore() }
})

function mockJSONResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
  } as Response
}

function searchResult(overrides: Partial<RecordDetail> = {}): RecordDetail {
  return {
    record_id: 'rec_001',
    lifecycle: 'active',
    current_revision_id: 'rev_001',
    lock_version: 3,
    authorization_epoch: 1,
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-09T08:30:00Z',
    capabilities: {
      read: true, update: true, archive: true, restore: false, draft: true, permanent_delete: false,
    },
    current: {
      record_id: 'rec_001',
      revision_id: 'rev_001',
      revision_no: 3,
      title: '东京节点磁盘 IO 抖动',
      body_markdown: '磁盘队列在高峰时段堆积。',
      markdown_dialect_version: 1,
      record_type: 'troubleshooting',
      business_status: 'investigating',
      status_group: 'in_progress',
      impact_level: 'medium',
      occurred_at: '2026-08-08T22:10:00Z',
      visibility: { kind: 'project', allowed_roles: [], allowed_group_ids: [] },
      subjects: [{
        registry_version: 1,
        kind: 'vps',
        source_id: 'vps_alpha',
        role: 'affected',
        primary: true,
        identity: { display_name: 'Tokyo Edge' },
      }],
      tags: ['disk', 'io'],
      attachment_ids: [],
      participants: [],
      author_id: 'usr_000000000000000000000001',
      save_reason: '初始记录',
      created_at: '2026-08-09T08:30:00Z',
    },
    ...overrides,
  }
}

function LocationProbe() {
  const location = useLocation()
  return <output aria-label="当前查询参数">{location.search}</output>
}

function renderPage(initialEntry = '/records') {
  render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <Routes>
        <Route
          path="/records"
          element={(
            <>
              <RecordSearchPage />
              <LocationProbe />
            </>
          )}
        />
        <Route path="/records/:recordId" element={<output aria-label="详情路由">detail</output>} />
      </Routes>
    </MemoryRouter>,
  )
}

describe('RecordSearchPage', () => {
  beforeEach(() => {
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: false }))
    vi.spyOn(authContext, 'useAuth').mockReturnValue({
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '',
        runtime_capabilities: { records: true, comparison: true, portability: true },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
      error: null,
      login: vi.fn(),
      logout: vi.fn(),
      refresh: vi.fn(),
      retry: vi.fn(),
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('defaults discovery lifecycle on first load without adding URL filters or chips', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      mockJSONResponse({ items: [searchResult()], generation: 7 }),
    )
    vi.stubGlobal('fetch', fetchMock)

    renderPage()

    expect(screen.getByRole('heading', { name: '运维记录' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '横向比较' })).toHaveAttribute('href', '/records/compare')
    expect(screen.getByRole('link', { name: '协作通知' })).toHaveAttribute('href', '/record-inbox')
    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
    const preview = screen.getByRole('article', { name: '预览 东京节点磁盘 IO 抖动' })
    expect(within(preview).getByRole('button', { name: '导出' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledWith('/api/records/search?lifecycle=active&lifecycle=archived', expect.objectContaining({
      credentials: 'include',
    }))
    expect(within(preview).getByText('排障')).toBeInTheDocument()
    expect(within(preview).getByText('排查中')).toBeInTheDocument()
    expect(within(preview).getByRole('link', { name: 'Tokyo Edge' })).toHaveAttribute('title', 'VPS · 主对象')
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('')
    expect(screen.queryByRole('button', { name: /移除筛选 生命周期/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '高级筛选' }))
    expect(screen.getByText('未选时默认在用和已归档')).toBeInTheDocument()
  })

  it('removes a deleted record and rejects its late page after a cross-tab cleanup', async () => {
    const removed = searchResult({ record_id: 'rec_searchcleanup', current: { ...searchResult().current, record_id: 'rec_searchcleanup', title: '清理前的私密正文', body_markdown: '不得再次显示' } })
    const kept = searchResult({ record_id: 'rec_searchkeep', current: { ...searchResult().current, record_id: 'rec_searchkeep', title: '保留记录', body_markdown: '可继续阅读' } })
    let release!: (response: Response) => void
    const fetchMock = vi.fn().mockResolvedValueOnce(mockJSONResponse({ items: [removed, kept], next_cursor: 'next' }))
      .mockImplementationOnce(() => new Promise<Response>((resolve) => { release = resolve }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    expect(await screen.findByRole('link', { name: '清理前的私密正文' })).toBeInTheDocument()
    expect(screen.getByText('不得再次显示')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))
    const remote = new BroadcastChannel('houfeng-record-security')
    remote.postMessage({ type: 'cleanup', userId: 'u1', event: {
      version: 1, cursor: '1', operation_id: 'rpo_searchcleanup', record_id: 'rec_searchcleanup',
      cleanup_epoch: '1', scopes: ['markdown_workspace'],
    } })
    await waitFor(() => expect(screen.queryByText('不得再次显示')).not.toBeInTheDocument())
    release(mockJSONResponse({ items: [removed, kept] }))
    await waitFor(() => expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument())
    expect(screen.queryByRole('link', { name: '清理前的私密正文' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: '保留记录' })).toBeInTheDocument()
    expect(screen.getByText('可继续阅读')).toBeInTheDocument()
    remote.close()
  })

  it('does not expose a first-page response that arrived after cross-tab deletion', async () => {
    const removed = searchResult({ record_id: 'rec_searchlate', current: { ...searchResult().current, record_id: 'rec_searchlate', title: '迟到的私密记录' } })
    let release!: (response: Response) => void
    vi.stubGlobal('fetch', vi.fn().mockImplementationOnce(() => new Promise<Response>((resolve) => { release = resolve })))
    renderPage()
    const received = vi.fn()
    const witness = createRecordSecurityController('rec_searchlate', 'u1', 0, received)
    const remote = new BroadcastChannel('houfeng-record-security')
    remote.postMessage({ type: 'cleanup', userId: 'u1', event: {
      version: 1, cursor: '1', operation_id: 'rpo_searchlate', record_id: 'rec_searchlate',
      cleanup_epoch: '1', scopes: ['markdown_workspace'],
    } })
    await waitFor(() => expect(received).toHaveBeenCalled())
    release(mockJSONResponse({ items: [removed, searchResult()] }))
    expect(await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })).toBeInTheDocument()
    expect(screen.queryByText('迟到的私密记录')).not.toBeInTheDocument()
    witness.dispose()
    remote.close()
  })

  it('drops an in-flight row invalidated before its identity was returned', async () => {
    const removed = searchResult({ record_id: 'rec_searchinvalid', current: { ...searchResult().current, record_id: 'rec_searchinvalid', title: '失效的迟到记录' } })
    let release!: (response: Response) => void
    const fetchMock = vi.fn().mockImplementationOnce(() => new Promise<Response>((resolve) => { release = resolve }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    broadcastRecordInvalidation('u1', 'rec_searchinvalid')
    release(mockJSONResponse({ items: [removed, searchResult()] }))
    expect(await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })).toBeInTheDocument()
    expect(screen.queryByText('失效的迟到记录')).not.toBeInTheDocument()
  })

  it.each([390, 1024])('keeps keyboard focus on the selected result at %ipx', async (width) => {
    vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: width <= 1080 }))
    const scroll = vi.fn()
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockJSONResponse({ items: [searchResult()] })))
    const previous = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollIntoView')
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', { configurable: true, value: scroll })
    try {
      renderPage()
      const link = await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
      link.focus()
      expect(link).toHaveFocus()
      expect(scroll).not.toHaveBeenCalled()
    } finally {
      if (previous) Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', previous)
      else Reflect.deleteProperty(HTMLElement.prototype, 'scrollIntoView')
    }
  })

  it('opens candidate compare when visible results cover two subjects', async () => {
    const second = searchResult({
      record_id: 'rec_002',
      current_revision_id: 'rev_002',
      current: {
        ...searchResult().current,
        record_id: 'rec_002',
        revision_id: 'rev_002',
        title: '大阪节点网络抖动',
        subjects: [{
          registry_version: 1,
          kind: 'vps',
          source_id: 'vps_beta',
          role: 'affected',
          primary: true,
          identity: { display_name: 'Osaka Edge' },
        }],
      },
    })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      mockJSONResponse({ items: [searchResult(), second], generation: 7 }),
    ))
    renderPage()
    await screen.findByRole('link', { name: '大阪节点网络抖动' })
    const href = screen.getByRole('link', { name: '横向比较' }).getAttribute('href') ?? ''
    expect(href.startsWith('/records/compare?state=')).toBe(true)
  })

  it('exports the selected search row instead of always the first result', async () => {
    const second = searchResult({
      record_id: 'rec_002',
      current_revision_id: 'rev_002',
      current: {
        ...searchResult().current,
        record_id: 'rec_002',
        revision_id: 'rev_002',
        title: '大阪节点网络抖动',
        subjects: [{
          registry_version: 1,
          kind: 'vps',
          source_id: 'vps_beta',
          role: 'affected',
          primary: true,
          identity: { display_name: 'Osaka Edge' },
        }],
      },
    })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      mockJSONResponse({ items: [searchResult(), second], generation: 7 }),
    ))
    renderPage()
    await screen.findByRole('link', { name: '大阪节点网络抖动' })
    fireEvent.click(within(screen.getByRole('article', { name: '预览 东京节点磁盘 IO 抖动' })).getByRole('button', { name: '导出' }))
    expect(await screen.findByRole('region', { name: '记录导出' })).toHaveTextContent('东京节点磁盘 IO 抖动')
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    fireEvent.focus(screen.getByRole('link', { name: '大阪节点网络抖动' }))
    fireEvent.click(within(screen.getByRole('article', { name: '预览 大阪节点网络抖动' })).getByRole('button', { name: '导出' }))
    expect(await screen.findByRole('region', { name: '记录导出' })).toHaveTextContent('大阪节点网络抖动')
  })

  it.each(['cleanup', 'invalidate'])('closes the pinned export when its record receives %s without exporting the remaining row', async (eventType) => {
    const firstId = eventType === 'cleanup' ? 'rec_exportcleanup' : 'rec_exportinvalidate'
    const first = searchResult({ record_id: firstId, current: { ...searchResult().current, record_id: firstId, title: '导出记录 A' } })
    const second = searchResult({ record_id: 'rec_exportb', current: { ...searchResult().current, record_id: 'rec_exportb', title: '保留记录 B' } })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockJSONResponse({ items: [first, second], generation: 7 })))
    renderPage()
    const secondLink = await screen.findByRole('link', { name: '保留记录 B' })
    fireEvent.click(within(screen.getByRole('article', { name: '预览 导出记录 A' })).getByRole('button', { name: '导出' }))
    expect(await screen.findByRole('region', { name: '记录导出' })).toHaveTextContent('导出记录 A')
    fireEvent.focus(secondLink)
    expect(screen.getByRole('region', { name: '记录导出' })).toHaveTextContent('导出记录 A')
    const remote = new BroadcastChannel('houfeng-record-security')
    remote.postMessage(eventType === 'invalidate'
      ? { type: 'invalidate', userId: 'u1', recordId: firstId }
      : { type: 'cleanup', userId: 'u1', event: { version: 1, cursor: '1', operation_id: 'rpo_exporta', record_id: firstId, cleanup_epoch: '1', scopes: ['markdown_workspace'] } })
    await waitFor(() => expect(screen.queryByRole('region', { name: '记录导出' })).not.toBeInTheDocument())
    expect(screen.getByRole('link', { name: '保留记录 B' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '导出记录 A' })).not.toBeInTheDocument()
    fireEvent.click(within(screen.getByRole('article', { name: '预览 保留记录 B' })).getByRole('button', { name: '导出' }))
    expect(await screen.findByRole('region', { name: '记录导出' })).toHaveTextContent('保留记录 B')
    remote.close()
  })

  it('sends the filters carried by the URL', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?q=disk&type=troubleshooting&type=migration&tag=io&lifecycle=archived')

    await screen.findByText('没有匹配的记录')
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/records/search?q=disk&type=troubleshooting&type=migration&lifecycle=archived&tag=io',
      expect.any(Object),
    )
  })

  it('rewrites an unusable URL filter instead of asking the server to reject it', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?type=troubleshooting&type=not_a_type&limit=9000&unknown=1')

    await screen.findByText('没有匹配的记录')
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(
      '?type=troubleshooting',
    ))
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/records/search?type=troubleshooting&lifecycle=active&lifecycle=archived',
      expect.any(Object),
    )
  })

  it('applies the text query through canonical URL state', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [], generation: 7 }))
      .mockResolvedValue(mockJSONResponse({ items: [searchResult()], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)
    renderPage()
    await screen.findByText('没有在用或已归档的记录')
    expect(screen.getByText(/高级筛选中查看回收站/)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '类型 全部' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '排障' }))
    fireEvent.change(screen.getByLabelText('关键词'), { target: { value: '  磁盘 IO  ' } })
    expect(screen.getByRole('button', { name: '类型 已选 1' })).toBeInTheDocument()
    fireEvent.keyDown(screen.getByLabelText('关键词'), { key: 'Enter' })

    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
    await waitFor(() => expect(screen.getByLabelText('当前查询参数')).toHaveTextContent(
      '?q=%E7%A3%81%E7%9B%98+IO&type=troubleshooting',
    ))
  })

  it('repeats the filters with the cursor, because a cursor is bound to its query', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({
        items: [searchResult()], next_cursor: 'cursor-2', generation: 7,
      }))
      .mockResolvedValueOnce(mockJSONResponse({
        items: [searchResult({
          record_id: 'rec_002',
          current: { ...searchResult().current, record_id: 'rec_002', title: '第二页记录' },
        })],
        generation: 7,
      }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?q=disk')
    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    expect(fetchMock).toHaveBeenNthCalledWith(
      1, '/api/records/search?q=disk&lifecycle=active&lifecycle=archived', expect.any(Object),
    )
    await screen.findByText('第二页记录')
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/records/search?q=disk&lifecycle=active&lifecycle=archived&cursor=cursor-2',
      expect.any(Object),
    )
    expect(screen.getByRole('link', { name: '东京节点磁盘 IO 抖动' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument()
  })

  it('keeps an explicit trashed lifecycle on the first and subsequent pages', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [searchResult({ lifecycle: 'trashed' })], next_cursor: 'cursor-2', generation: 7 }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?lifecycle=trashed')
    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
    expect(screen.getByRole('button', { name: '移除筛选 生命周期: 回收站' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    await waitFor(() => expect(screen.queryByRole('button', { name: '加载更多' })).not.toBeInTheDocument())
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/records/search?lifecycle=trashed', expect.any(Object))
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/records/search?lifecycle=trashed&cursor=cursor-2', expect.any(Object))
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?lifecycle=trashed')
  })

  it('restarts from the first page when the index was republished under a cursor', async () => {
    // The cursor is bound to one index generation. A republished index makes it
    // unusable, and the only honest recovery is to re-read from the top rather
    // than stitch pages from two different generations together.
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({
        items: [searchResult()], next_cursor: 'cursor-2', generation: 7,
      }))
      .mockResolvedValueOnce(mockJSONResponse({
        code: 'search_generation_superseded', message: 'search index was republished',
      }, 409))
      .mockResolvedValueOnce(mockJSONResponse({
        items: [searchResult({
          current: { ...searchResult().current, title: '重建后的首页记录' },
        })],
        generation: 8,
      }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?q=disk')
    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }))

    await screen.findByRole('link', { name: '重建后的首页记录' })
    expect(screen.getByText(/搜索索引已重建/)).toBeInTheDocument()
    expect(fetchMock).toHaveBeenLastCalledWith('/api/records/search?q=disk&lifecycle=active&lifecycle=archived', expect.any(Object))
    expect(screen.queryByText('东京节点磁盘 IO 抖动')).not.toBeInTheDocument()
  })

  it('offers a retry when the index is unavailable', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({
        code: 'search_unavailable', message: 'record search is unavailable',
      }, 503))
      .mockResolvedValueOnce(mockJSONResponse({ items: [searchResult()], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage()

    await screen.findByText('记录搜索暂不可用')
    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
  })

  it('drops results from a superseded filter while the next search is in flight', async () => {
    let releaseFirst: ((value: Response) => void) | undefined
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => new Promise<Response>((resolve) => { releaseFirst = resolve }))
      .mockResolvedValueOnce(mockJSONResponse({
        items: [searchResult({
          current: { ...searchResult().current, title: '第二次搜索的记录' },
        })],
        generation: 7,
      }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage()
    fireEvent.change(screen.getByLabelText('关键词'), { target: { value: '磁盘' } })
    fireEvent.keyDown(screen.getByLabelText('关键词'), { key: 'Enter' })

    await screen.findByRole('link', { name: '第二次搜索的记录' })
    releaseFirst?.(mockJSONResponse({ items: [searchResult()], generation: 7 }))

    await waitFor(() => expect(screen.queryByText('东京节点磁盘 IO 抖动')).not.toBeInTheDocument())
    expect(screen.getByRole('link', { name: '第二次搜索的记录' })).toBeInTheDocument()
  })

  it('immediately applies and re-searches when removing a filter chip', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [], generation: 7 }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [searchResult()], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?type=troubleshooting&tag=io')
    await screen.findByText('没有匹配的记录')

    fireEvent.click(screen.getByRole('button', { name: '移除筛选 类型: 排障' }))

    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?tag=io')
    expect(fetchMock).toHaveBeenLastCalledWith('/api/records/search?lifecycle=active&lifecycle=archived&tag=io', expect.any(Object))
  })

  it('removes an applied chip from the committed query while keeping other pending edits unsubmitted', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(mockJSONResponse({ items: [], generation: 7 }))
      .mockResolvedValueOnce(mockJSONResponse({ items: [searchResult()], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?type=troubleshooting&tag=io')
    await screen.findByText('没有匹配的记录')

    fireEvent.change(screen.getByLabelText('关键词'), { target: { value: '未提交关键词' } })
    fireEvent.click(screen.getByRole('button', { name: '移除筛选 类型: 排障' }))

    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock).toHaveBeenLastCalledWith('/api/records/search?lifecycle=active&lifecycle=archived&tag=io', expect.any(Object))
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?tag=io')
    expect(screen.getByLabelText('当前查询参数')).not.toHaveTextContent('q=')
    expect(screen.getByLabelText('关键词')).toHaveValue('未提交关键词')
    expect(screen.queryByRole('button', { name: '移除筛选 类型: 排障' })).not.toBeInTheDocument()
  })

  it('removes a pending-only chip locally without searching', async () => {
    const fetchMock = vi.fn().mockResolvedValue(mockJSONResponse({ items: [], generation: 7 }))
    vi.stubGlobal('fetch', fetchMock)

    renderPage('/records?tag=io')
    await screen.findByText('没有匹配的记录')

    fireEvent.click(screen.getByRole('button', { name: '高级筛选' }))
    fireEvent.click(screen.getByRole('checkbox', { name: '维护' }))
    fireEvent.click(screen.getByRole('button', { name: '取消' }))

    expect(screen.queryByRole('button', { name: '移除筛选 类型: 维护' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '移除筛选 标签: io' })).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(screen.getByLabelText('当前查询参数')).toHaveTextContent('?tag=io')
  })

  it('does not enable row selection for export when portability capability is off', async () => {
    vi.spyOn(authContext, 'useAuth').mockReturnValue({
      user: {
        user_id: 'u1',
        username: 'admin',
        role: 'admin',
        display_name: '',
        runtime_capabilities: { records: true, comparison: true, portability: false },
        management_capabilities: { access: false },
      },
      loading: false,
      status: 'ready',
      error: null,
      login: vi.fn(),
      logout: vi.fn(),
      refresh: vi.fn(),
      retry: vi.fn(),
    })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(
      mockJSONResponse({ items: [searchResult()], generation: 7 }),
    ))

    renderPage()
    await screen.findByRole('link', { name: '东京节点磁盘 IO 抖动' })

    const row = screen.getByRole('link', { name: '东京节点磁盘 IO 抖动' })
    expect(row).toHaveAttribute('href', '/records/rec_001')
    expect(screen.queryByRole('button', { name: '导出' })).not.toBeInTheDocument()
    fireEvent.focus(row)
    expect(screen.getByRole('article', { name: '预览 东京节点磁盘 IO 抖动' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '记录导出' })).not.toBeInTheDocument()
  })
})
