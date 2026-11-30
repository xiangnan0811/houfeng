import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { AssetDecisionsPage } from './AssetDecisionsPage'
import { RecordDraftMemberRows } from './asset-decisions/components/RecordDraftMemberRows'
import {
  LocationProbe,
  HistoryControls,
  groupSummary,
  overview,
  groupDetail,
  recordReadback,
  recordExecutionPlan,
  decisionRecord,
  manualGroupDetail,
  manualGroupSummary,
  scenarioTemplate,
  type MockFetchRoute,
  mockInitialWorkbench,
  expectFetchCalledWith,
  fetchRequestInventory,
  getSecondaryWorkbenchButton,
  expectTabPanelRelationship,
  findSecondaryWorkbenchButton,
  expectAutomaticGroupDefaultCover,
  openAutomaticGroupMembers,
  normalizedText,
  expectNoAssetDecisionPageEnglishNoise,
} from './asset-decisions/testFixtures'

describe('Asset Decisions route and composition workflows', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders the portfolio-first workbench without flattening secondary areas', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: '资产组合决策' })).toBeInTheDocument())
    const commandSummary = screen.getByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: '回读缺证据 · 德国主备取舍记录' })).toBeInTheDocument()
    expect(within(commandSummary).queryByText('全局资产组合 · 需要决策 · 30 天续费窗口')).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText('30 天窗口 · 续费组 1 · 待决策 1')).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText('证据源正常')).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText(/VPS 跟进阻塞|当前记录仍有证据缺口|先补齐资料/)).not.toBeInTheDocument()
    expect(within(commandSummary).getByRole('button', { name: '补证据' })).toBeInTheDocument()
    expect(within(commandSummary).getByRole('link', { name: '资料缺口' })).toHaveAttribute('href', '/asset-decisions?view=evidence&renew_within_days=30&scenario=evidence_cleanup')
    expect(screen.queryByRole('heading', { name: '决策路径' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('资产组合决策推进路径')).not.toBeInTheDocument()
    expectNoAssetDecisionPageEnglishNoise()
    expect(screen.queryByText('PORTFOLIO')).not.toBeInTheDocument()
    const supportStrip = screen.getByRole('navigation', { name: '资产决策辅助入口' })
    expect(supportStrip).toHaveClass('asset-decision-support-strip')
    const secondaryButtons = within(supportStrip).getAllByRole('button')
    expect(secondaryButtons).toHaveLength(4)
    for (const label of ['已保存的决定', '自定义分组', '续费窗口', '逐台处理'] as const) {
      const button = getSecondaryWorkbenchButton(supportStrip, label)
      expect(button).toBeInTheDocument()
      expect(button).toHaveAttribute('aria-pressed', 'false')
    }
    expect(normalizedText(supportStrip).length).toBeLessThanOrEqual(160)
    expect(within(supportStrip).queryByText(/回看判断与执行回读|管理比较篮子和启动模板|只读订阅窗口事实|保留单台续费处理/)).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '待决定的分组' })).toBeInTheDocument()
    expectTabPanelRelationship(document.body, '资产决策组合视图')
    const groupQueue = screen.getByLabelText('待决定的分组列表')
    expect(groupQueue).toBeInTheDocument()
    expect(screen.queryByText(/当前视图：/)).not.toBeInTheDocument()
    expect(screen.queryByText(/自动组只读派生/)).not.toBeInTheDocument()
    expect(screen.queryByText(/不会创建持久化决策记录/)).not.toBeInTheDocument()
    expect(screen.queryByText(/快照/)).not.toBeInTheDocument()
    expect(within(groupQueue).queryByLabelText('德国主力组合 关键证据')).not.toBeInTheDocument()
    expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0)
    expect(screen.queryByText('主力承载明确，备用仍需补齐订阅和监控证据')).not.toBeInTheDocument()
    expect(within(groupQueue).queryByText('NEXT STEP')).not.toBeInTheDocument()
    expect(within(groupQueue).queryByText('COMPARISON')).not.toBeInTheDocument()
    expect(within(groupQueue).queryByLabelText('证据评估刻度')).not.toBeInTheDocument()
    expect(within(groupQueue).queryByText('证据强')).not.toBeInTheDocument()
    expect(within(groupQueue).queryByText(/服务 2 · 域名 1 · Target 1\/1/)).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '自定义组合' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '已保存的决定' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '场景模板' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '续费窗口' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '单台待处理队列' })).not.toBeInTheDocument()

    expectFetchCalledWith(fetchMock, '/api/asset-decisions/overview?view=needs_decision&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups?view=needs_decision&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/records?view=needs_decision&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/manual-groups?view=needs_decision&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/scenario-templates')
    expectFetchCalledWith(fetchMock, '/api/subscriptions?renew_within_days=30&sort=renew_at&order=asc')
  })
  it('issues the exact initial inventory without the removed migration renewal slice', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(10))
    expect(fetchRequestInventory(fetchMock)).toEqual([
      'GET /api/asset-decisions/groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/manual-groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/overview?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/records?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/scenario-templates',
      'GET /api/subscriptions?renew_within_days=30&sort=renew_at&order=asc',
      'GET /api/subscriptions?sort=renew_at&order=asc',
      'GET /api/vps',
      'GET /api/vps?renewal_decision=cancel',
      'GET /api/vps?renewal_decision=unreviewed',
    ])
  })
  it('shows a quiet scoped-empty state without promoting templates or manual groups', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      overviewBody: overview({
        group_count: 0,
        member_vps_count: 0,
        needs_decision_count: 0,
        renewal_group_count: 0,
        region_group_count: 0,
        provider_group_count: 0,
        cost_group_count: 0,
        evidence_group_count: 0,
        top_groups: [],
        type_counts: {},
        view_counts: {},
      }),
      groupsBody: [],
      recordsBody: [],
      manualGroupsBody: [manualGroupSummary({ title: '欧洲主备手工组合', status: 'active' })],
      templatesBody: [scenarioTemplate({ title: '主备取舍模板', status: 'active' })],
      renewalEvidenceBody: [],
      subscriptionsBody: [],
      unreviewedBody: [],
      migrateBody: [],
      cancelBody: [],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: '当前视图暂无组合决策' })).toBeInTheDocument()
    expect(within(commandSummary).getByText('全局资产组合 · 需要决策 · 30 天续费窗口')).toBeInTheDocument()
    expect(within(commandSummary).queryByRole('button', { name: /处理|使用模板|继续组合|打开决策组/ })).not.toBeInTheDocument()
    // 合同：空态时不渲染统计卡与警示色，遵守 scoped-empty 中立契约。
    expect(within(commandSummary).queryByLabelText('资产组合决策当前事实')).not.toBeInTheDocument()
    expect(commandSummary).toHaveClass('asset-decision-command-summary--quiet')
    expect(commandSummary).toHaveClass('asset-decision-command-summary--neutral')
    expect(commandSummary.querySelector('[class*="asset-decision-focus__item--"]')).toBeNull()
    expect(within(commandSummary).queryByText(/主备取舍模板|欧洲主备手工组合/)).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '当前视图暂无决策组' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '自定义分组' })).not.toBeInTheDocument()

    const supportStrip = screen.getByRole('navigation', { name: '资产决策辅助入口' })
    const queueBtn = getSecondaryWorkbenchButton(supportStrip, '逐台处理')
    expect(queueBtn).not.toHaveAttribute('aria-expanded')
    expect(queueBtn).toHaveAttribute('title', '查看（暂无待处理）')
    expect(within(queueBtn).getByText('查看')).toBeInTheDocument()

    // 辅助导航各按钮均可见呈现 actionLabel 交互词
    expect(within(supportStrip).getAllByText('查看')).toHaveLength(3)
    expect(within(supportStrip).getByText('查看续费')).toBeInTheDocument()

    expectNoAssetDecisionPageEnglishNoise()
  })

  it('renders scoped-empty contract with active filter chips and neutral styling', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      overviewBody: overview({
        group_count: 0,
        member_vps_count: 0,
        needs_decision_count: 0,
        renewal_group_count: 0,
        top_groups: [],
      }),
      groupsBody: [],
      recordsBody: [],
      manualGroupsBody: [],
      templatesBody: [],
      renewalEvidenceBody: [],
      subscriptionsBody: [],
      unreviewedBody: [],
      migrateBody: [],
      cancelBody: [],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?view=needs_decision&renew_within_days=30&provider_id=pv_001']}>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: '当前视图暂无组合决策' })).toBeInTheDocument()
    expect(within(commandSummary).getByText('服务商 pv_001')).toBeInTheDocument()
    expect(within(commandSummary).queryByRole('button', { name: /处理|使用模板|继续组合|打开决策组/ })).not.toBeInTheDocument()
    expect(commandSummary).toHaveClass('asset-decision-command-summary--quiet')
    expect(commandSummary).toHaveClass('asset-decision-command-summary--neutral')
    expect(screen.getByRole('heading', { name: '当前视图暂无决策组' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '查看需要决策' })).not.toBeInTheDocument()
  })

  it('preserves the empty group CTA when under partial error rather than scoped-empty', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      overviewBody: overview({
        group_count: 0,
        member_vps_count: 0,
        needs_decision_count: 0,
        renewal_group_count: 0,
        cost_group_count: 0,
        evidence_group_count: 0,
      }),
      groupsBody: [],
      recordsBody: [],
      manualGroupsBody: [],
      templatesBody: [],
      renewalEvidenceBody: [],
      subscriptionsBody: [],
      unreviewedBody: [],
      migrateBody: [],
      cancelBody: [],
      routes: [
        {
          url: '/api/asset-decisions/records?view=needs_decision&renew_within_days=30',
          body: { error: 'records unavailable' },
          status: 500,
        },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: '部分资产决策证据不可用' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '当前视图暂无决策组' })).toBeInTheDocument()
    // 局部错误空组保留恢复 CTA
    expect(screen.getByRole('button', { name: '查看需要决策' })).toBeInTheDocument()
  })

  it('proves no empty verdict until all contributing sources have settled', async () => {
    let resolveGroups!: () => void
    const groupsPending = new Promise<void>((resolve) => {
      resolveGroups = resolve
    })

    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      overviewBody: overview({
        group_count: 0,
        member_vps_count: 0,
        needs_decision_count: 0,
        renewal_group_count: 0,
        top_groups: [],
      }),
      groupsBody: [],
      recordsBody: [],
      manualGroupsBody: [],
      templatesBody: [],
      renewalEvidenceBody: [],
      subscriptionsBody: [],
      unreviewedBody: [],
      migrateBody: [],
      cancelBody: [],
    })

    const baseImpl = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation((url: string, init?: RequestInit) => {
      if (url.includes('/api/asset-decisions/groups?view=needs_decision')) {
        return groupsPending.then(() => baseImpl(url, init))
      }
      return baseImpl(url, init)
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    // While groups are still loading, lead shows neutral waiting, never false empty
    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: '正在评估组合决策…' })).toBeInTheDocument()
    expect(within(commandSummary).queryByRole('heading', { name: '当前视图暂无组合决策' })).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText('无待处理决策')).not.toBeInTheDocument()

    // Settle the delayed groups source
    resolveGroups()

    // After all contributing sources settle, the true scoped-empty verdict appears
    await waitFor(() => {
      expect(within(commandSummary).getByRole('heading', { name: '当前视图暂无组合决策' })).toBeInTheDocument()
    })
    expect(within(commandSummary).queryByRole('heading', { name: '正在评估组合决策…' })).not.toBeInTheDocument()
  })
  it('keeps legacy single_queue URLs on the portfolio workbench and points to the support queue', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?view=single_queue&renew_within_days=30']}>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: '待决定的分组' })).toBeInTheDocument())
    expect(screen.queryByRole('tab', { name: /逐台处理/ })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: '逐台处理' })).toBeInTheDocument()
    const singleQueueButton = await findSecondaryWorkbenchButton('逐台处理')
    expect(singleQueueButton).toHaveAttribute('aria-pressed', 'true')
    const singleQueue = screen.getByRole('heading', { name: '逐台处理' }).closest('section') as HTMLElement
    const firstQueueAction = within(singleQueue).getAllByRole('button', { name: '处理' })[0]
    if (!firstQueueAction) throw new Error('single queue must expose a primary action')
    fireEvent.click(firstQueueAction)
    expect(await screen.findByRole('dialog', { name: '续费决策处理' })).toBeInTheDocument()
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/overview?view=needs_decision&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups?view=needs_decision&renew_within_days=30')
  })
  it('auto-expands the matching secondary workbench for supported deep links', async () => {
    const cases: Array<{
      entry: string
      activeButton: '已保存的决定' | '自定义分组' | '续费窗口'
      visibleHeading: string
      expectedDialog?: string
      route?: MockFetchRoute
    }> = [
      {
        entry: '/asset-decisions?record_id=adr_001',
        activeButton: '已保存的决定',
        visibleHeading: '已保存的决定',
        expectedDialog: '德国主备取舍记录',
        route: { url: '/api/asset-decisions/records/adr_001', body: decisionRecord() },
      },
      {
        entry: '/asset-decisions?view=renewal&renew_within_days=30&record_id=adr_001',
        activeButton: '已保存的决定',
        visibleHeading: '已保存的决定',
        expectedDialog: '德国主备取舍记录',
        route: { url: '/api/asset-decisions/records/adr_001', body: decisionRecord() },
      },
      {
        entry: '/asset-decisions?manual_group_id=admg_001',
        activeButton: '自定义分组',
        visibleHeading: '自定义分组',
        expectedDialog: '自定义资产组合详情',
        route: { url: '/api/asset-decisions/manual-groups/admg_001', body: manualGroupDetail() },
      },
      {
        entry: '/asset-decisions?template_id=adt_builtin_primary_standby',
        activeButton: '自定义分组',
        visibleHeading: '自定义分组',
        expectedDialog: '资产决策场景模板详情',
        route: { url: '/api/asset-decisions/scenario-templates/adt_builtin_primary_standby', body: scenarioTemplate() },
      },
      {
        entry: '/asset-decisions?view=renewal&renew_within_days=30',
        activeButton: '续费窗口',
        visibleHeading: '续费窗口',
      },
    ] as const

    for (const deepLink of cases) {
      const fetchMock = vi.fn()
      mockInitialWorkbench(fetchMock, deepLink.route ? { routes: [deepLink.route] } : undefined)
      vi.stubGlobal('fetch', fetchMock)

      const { unmount } = render(
        <MemoryRouter initialEntries={[deepLink.entry]}>
          <AssetDecisionsPage />
        </MemoryRouter>,
      )

      const supportStrip = await screen.findByRole('navigation', { name: '资产决策辅助入口' })
      await waitFor(() => expect(screen.getByRole('heading', { name: deepLink.visibleHeading })).toBeInTheDocument())
      const activeButton = getSecondaryWorkbenchButton(supportStrip, deepLink.activeButton)
      expect(activeButton).toHaveClass('asset-decision-support-strip__item--active')
      expect(activeButton).toHaveAttribute('aria-pressed', 'true')
      if (deepLink.expectedDialog) {
        expect(await screen.findByRole('dialog', { name: deepLink.expectedDialog })).toBeInTheDocument()
      }

      unmount()
      vi.unstubAllGlobals()
    }
  })
  it('lets support entries override renewal URL deep links after the first auto-open', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?view=renewal&renew_within_days=30']}>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getByRole('heading', { name: '续费窗口' })).toBeInTheDocument())
    fireEvent.click(await findSecondaryWorkbenchButton('已保存的决定'))
    await waitFor(() => expect(screen.getByRole('heading', { name: '已保存的决定' })).toBeInTheDocument())
    expect(await findSecondaryWorkbenchButton('已保存的决定')).toHaveAttribute('aria-pressed', 'true')

    fireEvent.click(await findSecondaryWorkbenchButton('自定义分组'))
    await waitFor(() => expect(screen.getByRole('heading', { name: '自定义分组' })).toBeInTheDocument())
    expect(await findSecondaryWorkbenchButton('自定义分组')).toHaveAttribute('aria-pressed', 'true')
  })
  it('carries cross-page context filters into visible chips and asset-decision queries', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock)
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup']}>
        <AssetDecisionsPage />
        <LocationProbe />
      </MemoryRouter>,
    )

    const chips = await screen.findByLabelText('资产决策上下文筛选')
    expect(within(chips).getByText('服务商: pv_001')).toBeInTheDocument()
    expect(within(chips).getByText('VPS: vps_review')).toBeInTheDocument()
    expect(within(chips).getByText('场景: 资料清理')).toBeInTheDocument()
    expect(screen.getByLabelText('current-url')).toHaveTextContent('/asset-decisions?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/overview?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/records?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/manual-groups?view=evidence&renew_within_days=30&provider_id=pv_001&vps_id=vps_review&scenario=evidence_cleanup')

    fireEvent.click(within(chips).getByRole('button', { name: '清除上下文' }))

    await waitFor(() => expect(screen.getByLabelText('current-url')).toHaveTextContent('/asset-decisions?view=evidence&renew_within_days=30'))
    expect(screen.queryByLabelText('资产决策上下文筛选')).not.toBeInTheDocument()
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/overview?view=evidence&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups?view=evidence&renew_within_days=30')
  })
  it('switches workbench tabs through asset-decision group queries', async () => {
    const regionGroup = groupSummary({
      group_id: 'adg_auto_region',
      group_type: 'region_portfolio',
      view: 'region',
      title: '日本同区取舍',
      scope_label: 'JP / Kanto / Tokyo',
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/overview?view=region&renew_within_days=30', body: overview({ region_group_count: 1 }) },
        { url: '/api/asset-decisions/groups?view=region&renew_within_days=30', body: [regionGroup] },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(screen.getByRole('tab', { name: /同区比较/ }))

    await waitFor(() => expect(screen.getAllByText('日本同区取舍').length).toBeGreaterThan(0))
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/overview?view=region&renew_within_days=30')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups?view=region&renew_within_days=30')
  })
  it('opens a readback next-work record and preserves URL context filters', async () => {
    const driftRecord = decisionRecord({
      execution_readback: recordReadback({
        status: 'drift',
        summary: '1 台 VPS 跟进完成但当前事实仍未闭环',
        drift_count: 1,
        needs_evidence_count: 0,
        aligned_count: 0,
      }),
      execution_plan: recordExecutionPlan({
        summary: '1 台 VPS 事实漂移，优先复核闭环',
        lane_counts: [{ lane: 'cancel_retire', count: 1 }],
        actionable_count: 1,
      }),
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      recordsBody: [driftRecord],
      routes: [
        { url: '/api/asset-decisions/records/adr_001', body: driftRecord },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?provider_id=pv_001']}>
        <AssetDecisionsPage />
        <LocationProbe />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('heading', { name: /事实漂移/ })).toBeInTheDocument()
    // 执行偏差存在时，风险标签必须随异常数字一起显示，说明具体异常类型
    const anomalyItem = within(commandSummary).getByText('执行偏差').closest('.asset-decision-focus__item')
    expect(anomalyItem).not.toBeNull()
    expect(within(anomalyItem as HTMLElement).getByText(/与决定不符/)).toBeInTheDocument()
    // 有异常时才标红；组合组数本身不带状态色。
    expect(anomalyItem).toHaveClass('asset-decision-focus__item--critical')
    expect(within(commandSummary).getByText('组合组数').closest('.asset-decision-focus__item')?.className).toBe('asset-decision-focus__item')
    fireEvent.click(within(commandSummary).getByRole('button', { name: '复核记录' }))

    expect(await screen.findByRole('dialog', { name: '德国主备取舍记录' })).toBeInTheDocument()
    expect(screen.getByLabelText('current-url')).toHaveTextContent('/asset-decisions?provider_id=pv_001&record_id=adr_001')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/records/adr_001')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/records?view=needs_decision&renew_within_days=30&provider_id=pv_001')
  })
  it('opens an automatic group from next-work without writing business assets', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      recordsBody: [],
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions']}>
        <AssetDecisionsPage />
        <LocationProbe />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    await waitFor(() => expect(within(commandSummary).getByText('自动组合')).toBeInTheDocument())
    fireEvent.click(within(commandSummary).getByRole('button', { name: '打开决策组' }))

    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    expectAutomaticGroupDefaultCover(dialog)
    expect(screen.getByLabelText('current-url')).toHaveTextContent('/asset-decisions?group_id=adg_auto_001')
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30')
    expect(fetchMock.mock.calls.some((call) => String(call[0]).startsWith('/api/vps/') && call[1]?.method === 'PATCH')).toBe(false)
    expect(fetchMock.mock.calls.some((call) => String(call[0]).startsWith('/api/subscriptions/') && call[1]?.method)).toBe(false)
    expect(fetchMock.mock.calls.some((call) => String(call[0]).startsWith('/api/monitoring-instances/') && call[1]?.method)).toBe(false)
    expect(fetchMock.mock.calls.some((call) => String(call[0]).startsWith('/api/targets/') && call[1]?.method)).toBe(false)
  })
  it('closes a nested renewal draft when browser history leaves its group', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter
        initialEntries={['/asset-decisions', '/asset-decisions?group_id=adg_auto_001']}
        initialIndex={1}
      >
        <AssetDecisionsPage />
        <LocationProbe />
        <HistoryControls />
      </MemoryRouter>,
    )

    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    const members = openAutomaticGroupMembers(dialog)
    const firstMemberAction = within(members).getAllByRole('button', { name: '处理' })[0]
    if (!firstMemberAction) throw new Error('automatic group must expose a member action')
    fireEvent.click(firstMemberAction)
    expect(within(dialog).getByLabelText('续费决策')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '返回上一条历史' }))

    await waitFor(() => expect(screen.getByLabelText('current-url')).toHaveTextContent('/asset-decisions'))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '资产决策组详情' })).not.toBeInTheDocument())
    expect(screen.queryByRole('dialog', { name: '续费决策处理' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '前往下一条历史' }))
    const reopenedDialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    expect(within(reopenedDialog).getByRole('tab', { name: '概览' })).toHaveAttribute('aria-selected', 'true')
    expect(within(reopenedDialog).queryByLabelText('续费决策')).not.toBeInTheDocument()
  })
  it('keeps loaded auto groups available when overview fails', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      recordsBody: [],
      manualGroupsBody: [],
      templatesBody: [],
      routes: [
        {
          url: '/api/asset-decisions/overview?view=needs_decision&renew_within_days=30',
          body: { error: 'overview unavailable' },
          status: 500,
        },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    const commandSummary = screen.getByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).getByRole('button', { name: '打开决策组' })).toBeInTheDocument()
    expect(screen.getByText('组合概览暂不可用，当前只展示已成功加载的事实。')).toBeInTheDocument()
    expect(screen.getByText('组合概览不可用')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '决策组不可用' })).not.toBeInTheDocument()
  })
  it('keeps the loaded overview available when decision groups fail', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        {
          url: '/api/asset-decisions/groups?view=needs_decision&renew_within_days=30',
          body: { error: 'groups unavailable' },
          status: 500,
        },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    expect(await screen.findByRole('heading', { name: '决策组不可用' })).toBeInTheDocument()
    const currentFacts = screen.getByLabelText('资产组合决策当前事实')
    expect(within(currentFacts).getByText('组合组数')).toBeInTheDocument()
    expect(within(currentFacts).getByText('3')).toBeInTheDocument()
    // 色条随实际数值：续费组 1 → 提示色；该夹具执行偏差大于 0 → 危险色（优先于局部错误）；证据源均可用 → 正常色。
    const factClass = (label: string) => within(currentFacts).getByText(label).closest('.asset-decision-focus__item')?.className
    expect(factClass('组合组数')).toBe('asset-decision-focus__item')
    expect(factClass('续费组')).toContain('asset-decision-focus__item--notice')
    expect(factClass('执行偏差')).toContain('asset-decision-focus__item--critical')
    expect(factClass('数据来源')).toContain('asset-decision-focus__item--normal')
    expect(screen.getByText('自动组暂不可用，当前只展示已成功加载的事实。')).toBeInTheDocument()
  })
  it('does not invent readback next-work items when saved records fail to load', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      overviewBody: overview({
        group_count: 0,
        needs_decision_count: 0,
        renewal_group_count: 0,
        evidence_group_count: 0,
        cost_group_count: 0,
      }),
      groupsBody: [],
      manualGroupsBody: [],
      templatesBody: [],
      routes: [
        {
          url: '/api/asset-decisions/records?view=needs_decision&renew_within_days=30',
          body: { error: 'records unavailable' },
          status: 500,
        },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    const commandSummary = await screen.findByLabelText('资产组合决策当前判断')
    expect(within(commandSummary).queryByText('事实漂移')).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText('跟进阻塞')).not.toBeInTheDocument()
    expect(within(commandSummary).queryByText('回读缺证据')).not.toBeInTheDocument()
    expect(screen.getByText('决策记录暂不可用，当前只展示已成功加载的事实。')).toBeInTheDocument()
    expect(within(commandSummary).getByRole('heading', { name: '部分资产决策证据不可用' })).toBeInTheDocument()
    expect(within(commandSummary).getByText('部分数据未读到')).toBeInTheDocument()
    expect(within(commandSummary).queryByText('无待处理决策')).not.toBeInTheDocument()
  })

  it('scopes the review instruction to its record dialog across history transitions', async () => {
    const baseRecord = decisionRecord()
    const firstMember = baseRecord.members[0]!
    const reviewRecord = decisionRecord({
      members: [
        {
          ...firstMember,
          followup_status: 'todo',
          execution_readback: {
            vps_id: firstMember.vps_id,
            status: 'drift',
            summary: '需复核',
            current_lifecycle_status: 'active',
            current_renewal_decision: 'keep',
            current_auto_renew_check: 'unchecked',
            active_subscription_count: 1,
            active_monitoring_count: 1,
            pending_followup_count: 0,
            issues: [],
          },
          execution_plan: {
            vps_id: firstMember.vps_id,
            lane: 'review',
            tone: 'notice',
            step_kind: 'review_record',
            step_label: '复核记录成员',
            summary: '需要复核当前记录',
            actionable: true,
            blocked: false,
            issue_count: 0,
          },
        },
        ...baseRecord.members.slice(1),
      ],
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      recordsBody: [reviewRecord],
      routes: [
        { url: '/api/asset-decisions/records/adr_001', body: reviewRecord },
        { url: '/api/asset-decisions/records/adr_002', status: 500, body: { error: 'unavailable' } },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter initialEntries={['/asset-decisions?record_id=adr_002', '/asset-decisions?record_id=adr_001']} initialIndex={1}>
        <AssetDecisionsPage />
        <HistoryControls />
      </MemoryRouter>,
    )

    const dialog = await screen.findByRole('dialog', { name: '德国主备取舍记录' })
    fireEvent.click(within(dialog).getByRole('tab', { name: /执行/ }))
    fireEvent.click(within(dialog).getByRole('button', { name: '复核记录成员' }))

    const notice = await within(dialog).findByRole('status')
    expect(notice).toHaveTextContent(`请在当前记录中复核：${firstMember.display_name || firstMember.vps_id}`)
    const reviewText = `请在当前记录中复核：${firstMember.display_name || firstMember.vps_id}`
    expect(screen.getAllByText(reviewText)).toHaveLength(1)

    // Browser Back bypasses the explicit close callback; the other record must not inherit the instruction.
    fireEvent.click(screen.getByRole('button', { name: '返回上一条历史' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '德国主备取舍记录' })).not.toBeInTheDocument())
    const otherDialog = await screen.findByRole('dialog')
    expect(await within(otherDialog).findByText('决策记录不可用')).toBeInTheDocument()
    expect(screen.queryByText(reviewText)).not.toBeInTheDocument()
  })

  it('expands and collapses truncated draft members in RecordDraftMemberRows for pre-save editing', () => {
    const members = Array.from({ length: 6 }, (_, index) => ({
      vpsID: `vps_${index + 1}`,
      displayName: `Node ${index + 1}`,
      fallbackRole: 'standby_candidate' as const,
      fallbackAction: 'keep' as const,
    }))
    const onEditMember = vi.fn()
    const onUpdateMember = vi.fn()

    render(
      <RecordDraftMemberRows
        members={members}
        draft={{
          sourceType: 'auto_group',
          sourceGroupID: 'g1',
          renewWithinDays: 30,
          title: 'Draft',
          goal: '',
          status: 'draft',
          memberOrder: members.map((item) => item.vpsID),
          members: {},
        }}
        editingMemberID={null}
        onEditMember={onEditMember}
        onUpdateMember={onUpdateMember}
      />,
    )

    expect(screen.queryByText('Node 6')).not.toBeInTheDocument()
    const expandBtn = screen.getByRole('button', { name: '展开全部（共 6 台）' })
    expect(expandBtn).toHaveAttribute('aria-expanded', 'false')

    fireEvent.click(expandBtn)
    expect(screen.getByText('Node 6')).toBeInTheDocument()
    const collapseBtn = screen.getByRole('button', { name: '收起' })
    expect(collapseBtn).toHaveAttribute('aria-expanded', 'true')
    fireEvent.click(screen.getByRole('button', { name: '编辑 Node 6 成员理由' }))
    expect(onEditMember).toHaveBeenCalledWith('vps_6')

    fireEvent.click(collapseBtn)
    expect(screen.queryByText('Node 6')).not.toBeInTheDocument()
  })
})
