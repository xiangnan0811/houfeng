import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { AssetDecisionsPage } from '../AssetDecisionsPage'
import {
  comparisonInsight,
  groupSummary,
  groupDetail,
  decisionRecord,
  manualGroupDetail,
  groupDetailWithManyMembers,
  mockInitialWorkbench,
  expectFetchCalledWith,
  findFetchCall,
  fetchRequestInventory,
  expectTabPanelRelationship,
  expectAutomaticGroupDefaultCover,
  openAutomaticGroupMembers,
  expectAutomaticGroupMembersPanelIsCompact,
  expectAutomaticSavePanelIsBrief,
  openManualGroupMembers,
  expectNoDetailCoverWhileInTaskPanel,
} from './testFixtures'

async function waitForManualGroupDetail() {
  return waitFor(() => {
    const detail = screen.getByRole('dialog', { name: '自定义资产组合详情' })
    expect(screen.queryByRole('dialog', { name: '资产决策组详情' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('dialog')).toHaveLength(1)
    expect(screen.getByLabelText('自定义组合与场景模板', { selector: '[role="dialog"]' })).toHaveAttribute('inert')
    expect(detail.contains(document.activeElement)).toBe(true)
    return detail
  })
}

describe('Asset Decisions automatic group workflows', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('restores focus to the opened group trigger after Escape closes the detail', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    const trigger = within(await screen.findByLabelText('待决定的分组列表')).getAllByRole('button')[0]!
    trigger.focus()
    fireEvent.click(trigger)

    expect(await screen.findByRole('dialog', { name: '资产决策组详情' })).toBeInTheDocument()
    fireEvent.keyDown(document, { key: 'Escape' })

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '资产决策组详情' })).not.toBeInTheDocument()
      expect(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!).toHaveFocus()
    })
  })

  it('opens group detail with member comparison, evidence, and single VPS entry', async () => {
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)

    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    expect(within(dialog).queryByRole('heading', { name: '场景推进建议' })).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('heading', { name: '证据矩阵 / 取舍对比' })).not.toBeInTheDocument()
    expect(within(dialog).queryByText('GROUP DECISION')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('MEMBERS')).not.toBeInTheDocument()
    expect(within(dialog).queryByLabelText('证据评估刻度')).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/支撑 \d+ · 风险 \d+ · 缺口 \d+/)).not.toBeInTheDocument()
    expect(within(dialog).queryByText('判断与关键成员')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('取舍卡片')).not.toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '转为自定义组合' })).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('决策组成员对比')).not.toBeInTheDocument()
    expect(within(dialog).queryByLabelText('续费决策')).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/原始明细|继续查看原始明细/)).not.toBeInTheDocument()
    expectAutomaticGroupDefaultCover(dialog)

    // Tab navigation replaces detail directory
    fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
    expect(within(dialog).getByLabelText('决定标题')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '取消' }))

    // Tab navigation replaces detail directory
    const memberDecisions = openAutomaticGroupMembers(dialog)
    expect(within(dialog).getByRole('tab', { name: /^成员(?:\s|$)/ })).toHaveAttribute('aria-selected', 'true')
    expect(within(memberDecisions).getByText('主力候选：承载服务且监控证据可用')).toBeInTheDocument()
    expect(within(memberDecisions).getByText(/补证据候选：缺订阅和监控关联后再判断/)).toBeInTheDocument()
    expectAutomaticGroupMembersPanelIsCompact(dialog, memberDecisions)
    expectNoDetailCoverWhileInTaskPanel(dialog)
    expectFetchCalledWith(fetchMock, '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30')

    const firstMemberAction = within(dialog).getAllByRole('button', { name: '处理' })[0]
    if (!firstMemberAction) throw new Error('group detail must expose a member action')
    fireEvent.click(firstMemberAction)
    expect(within(dialog).getAllByText('Germany Primary').length).toBeGreaterThan(0)
    expect(within(dialog).getByLabelText('续费决策')).toHaveValue('keep')
  })
  it('applies the same decision-cover default to cost pressure groups', async () => {
    const costSummary = groupSummary({
      group_id: 'adg_cost_001',
      group_type: 'cost_pressure',
      view: 'cost',
      title: '预算压力与弱承载',
      scope_label: '月度成本异常',
      primary_issue_summary: '成本偏高且成员承载薄弱，默认层不应展开成员报告。',
      evidence_chips: [
        { kind: 'budget_risk', label: '预算压力', tone: 'alert' },
        { kind: 'no_service_context', label: '弱承载', tone: 'notice' },
      ],
      comparison_insight: comparisonInsight({
        summary: '预算压力集中在弱承载成员，先创建自定义组合再确认削减路径',
        primary_axis: 'cost',
      }),
    })
    const costDetail = {
      ...groupDetail(),
      ...costSummary,
      members: groupDetail().members,
    }
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      groupsBody: [costSummary],
      routes: [
        { url: '/api/asset-decisions/groups/adg_cost_001?renew_within_days=30', body: costDetail },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('预算压力与弱承载').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)

    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    expectAutomaticGroupDefaultCover(dialog)

    // Tab navigation replaces detail directory
    const memberDecisions = openAutomaticGroupMembers(dialog)
    expectAutomaticGroupMembersPanelIsCompact(dialog, memberDecisions)
    expectNoDetailCoverWhileInTaskPanel(dialog)
    expect(within(dialog).getAllByRole('button', { name: '处理' }).length).toBeGreaterThan(0)
  })
  it('caps automatic group member and save panels to preview rows for large groups', async () => {
    const largeDetail = groupDetailWithManyMembers(8)
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      groupsBody: [groupSummary({ member_count: largeDetail.members.length })],
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: largeDetail },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)

    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    const memberDecisions = openAutomaticGroupMembers(dialog)
    expect(memberDecisions.querySelectorAll('.ad-member-row')).toHaveLength(8)
    expect(within(memberDecisions).getByText('Bulk Member 1')).toBeInTheDocument()
    expect(within(memberDecisions).getByText('Bulk Member 2')).toBeInTheDocument()
    expect(within(memberDecisions).getByText('Bulk Member 3')).toBeInTheDocument()
    expect(within(memberDecisions).getByText('Bulk Member 8')).toBeInTheDocument()
    fireEvent.click(within(memberDecisions).getByRole('button', { name: '查看完整明细表' }))
    expect(within(dialog).getByLabelText('决策组成员对比')).toBeInTheDocument()
    expect(within(dialog).getByText('Bulk Member 8')).toBeInTheDocument()

    fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
    const saveMembers = within(dialog).getByLabelText('保存决定前的成员取舍')
    expect(saveMembers.querySelectorAll('.ad-tradeoff-item')).toHaveLength(8)
    expect(within(saveMembers).getByRole('button', { name: '编辑 Bulk Member 1 理由与细项' })).toBeInTheDocument()
    expect(within(saveMembers).getByRole('button', { name: '编辑 Bulk Member 8 理由与细项' })).toBeInTheDocument()
  })
  it('keeps an automatic record draft aligned with group member changes before saving', async () => {
    const initialDetail = groupDetail()
    const changedMember = initialDetail.members[1]
    const primaryMember = initialDetail.members[0]
    if (!changedMember || !primaryMember) {
      throw new Error('group detail fixture must include primary and changed members')
    }
    const changedDetail = {
      ...initialDetail,
      member_count: 1,
      members: [changedMember],
    }
    const updatedPrimary = {
      ...primaryMember.vps,
      renewal_decision: 'unreviewed',
    }
    const created = decisionRecord({
      record_id: 'adr_auto_changed',
      title: '德国主力组合',
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        {
          url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30',
          responses: [
            { body: groupDetail() },
            { body: changedDetail },
          ],
        },
        { url: '/api/vps/vps_primary', method: 'PATCH', body: updatedPrimary },
        { url: '/api/asset-decisions/records', method: 'POST', body: created, status: 201 },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)
    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
    fireEvent.change(within(dialog).getByLabelText('组合结论 / 目标'), { target: { value: '保留备用观察' } })
    fireEvent.click(within(dialog).getByRole('tab', { name: /成员/ }))
    const firstChangedMemberAction = within(dialog).getAllByRole('button', { name: '处理' })[0]
    if (!firstChangedMemberAction) throw new Error('changed group must expose a member action')
    fireEvent.click(firstChangedMemberAction)
    fireEvent.change(within(dialog).getByLabelText('续费决策'), { target: { value: 'unreviewed' } })
    const renewalMutationStart = fetchMock.mock.calls.length
    fireEvent.click(within(dialog).getByRole('button', { name: '保存续费决策' }))

    await waitFor(() => expect(screen.getByText(/续费决策已保存：Germany Primary ->/)).toBeInTheDocument())
    await waitFor(() => expect(within(dialog).queryByText('Germany Primary')).not.toBeInTheDocument())
    await waitFor(() => expect(fetchMock.mock.calls.length).toBe(renewalMutationStart + 13))
    expect(fetchRequestInventory(fetchMock, renewalMutationStart)).toEqual([
      'GET /api/asset-decisions/groups/adg_auto_001?renew_within_days=30',
      'GET /api/asset-decisions/groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/manual-groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/overview?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/records?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/scenario-templates',
      'GET /api/monitoring-instances/sparklines?metrics=cpu_usage_pct%2Cmem_used_pct%2Cdisk_used_pct&window=24h&downsample=24',
      'GET /api/subscriptions?renew_within_days=30&sort=renew_at&order=asc',
      'GET /api/subscriptions?sort=renew_at&order=asc',
      'GET /api/vps',
      'GET /api/vps?renewal_decision=cancel',
      'GET /api/vps?renewal_decision=unreviewed',
      'PATCH /api/vps/vps_primary',
    ])
    fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
    expect(within(dialog).queryByRole('button', { name: '编辑 Germany Primary 理由与细项' })).not.toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '编辑 Germany Standby 理由与细项' })).toBeInTheDocument()
    expect(within(dialog).getByDisplayValue('保留备用观察')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '保存决定' }))

    await waitFor(() => expect(screen.getByText('已保存组合决策记录：德国主力组合')).toBeInTheDocument())
    const recordCall = findFetchCall(fetchMock, '/api/asset-decisions/records', 'POST')
    expect(recordCall?.[1]?.body).toBe(JSON.stringify({
      source_type: 'auto_group',
      source_group_id: 'adg_auto_001',
      renew_within_days: 30,
      title: '德国主力组合',
      goal: '保留备用观察',
      status: 'draft',
      members: [
        {
          vps_id: 'vps_standby',
          decided_role: 'evidence_needed',
          decided_action: 'complete_evidence',
          reason: '',
        },
      ],
    }))
  })
  it('saves a decision group as a persistent decision record', async () => {
    const created = decisionRecord({
      record_id: 'adr_created',
      title: '德国主备取舍',
      status: 'decided',
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
        { url: '/api/asset-decisions/records', method: 'POST', body: created, status: 201 },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)
    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    // Tab navigation replaces detail directory
    fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
    expectAutomaticSavePanelIsBrief(dialog)
    fireEvent.change(within(dialog).getByLabelText('决定标题'), { target: { value: '德国主备取舍' } })
    fireEvent.change(within(dialog).getByLabelText('状态'), { target: { value: 'decided' } })
    fireEvent.change(within(dialog).getByLabelText('组合结论 / 目标'), { target: { value: '保留主力，补齐备用证据' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '保存决定' }))

    await waitFor(() => expect(screen.getByText('已保存组合决策记录：德国主备取舍')).toBeInTheDocument())
    expect(await screen.findByRole('dialog', { name: '德国主备取舍' })).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '资产决策组详情' })).not.toBeInTheDocument()
      expect(screen.getAllByRole('dialog')).toHaveLength(1)
    })
    expect(findFetchCall(fetchMock, '/api/asset-decisions/records', 'POST')).toEqual([
      '/api/asset-decisions/records',
      {
        method: 'POST',
        headers: {
          Accept: 'application/json',
          'Content-Type': 'application/json',
        },
        cache: 'no-store',
        credentials: 'include',
        body: JSON.stringify({
          source_type: 'auto_group',
          source_group_id: 'adg_auto_001',
          renew_within_days: 30,
          title: '德国主备取舍',
          goal: '保留主力，补齐备用证据',
          status: 'decided',
          members: [
            {
              vps_id: 'vps_primary',
              decided_role: 'primary_candidate',
              decided_action: 'keep',
              reason: '',
            },
            {
              vps_id: 'vps_standby',
              decided_role: 'evidence_needed',
              decided_action: 'complete_evidence',
              reason: '',
            },
          ],
        }),
      },
    ])
  })
  it('creates a manual scenario group from an automatic group and opens it', async () => {
    const createdManual = manualGroupDetail({
      manual_group_id: 'admg_created',
      title: '德国主力组合',
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
        { url: '/api/asset-decisions/manual-groups', method: 'POST', body: createdManual, status: 201 },
        { url: '/api/asset-decisions/manual-groups/admg_created', body: createdManual },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)
    const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(16))
    const mutationStart = fetchMock.mock.calls.length
    fireEvent.click(within(dialog).getByRole('button', { name: '转为自定义组合' }))

    await waitFor(() => expect(screen.getByText('已创建自定义组合：德国主力组合')).toBeInTheDocument())
    const manualDialog = await screen.findByRole('dialog', { name: '自定义资产组合详情' })
    await waitFor(() => expect(fetchMock.mock.calls.length).toBe(mutationStart + 6))
    expect(fetchRequestInventory(fetchMock, mutationStart)).toEqual([
      'GET /api/asset-decisions/groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/manual-groups/admg_created',
      'GET /api/asset-decisions/manual-groups?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/overview?view=needs_decision&renew_within_days=30',
      'GET /api/asset-decisions/records?view=needs_decision&renew_within_days=30',
      'POST /api/asset-decisions/manual-groups',
    ])
    expectTabPanelRelationship(manualDialog, '自定义组合详情分区')
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '资产决策组详情' })).not.toBeInTheDocument()
      expect(screen.getAllByRole('dialog')).toHaveLength(1)
    })
    expect(within(manualDialog).queryByRole('heading', { name: '组合推进状态' })).not.toBeInTheDocument()
    expect(within(manualDialog).queryByRole('heading', { name: '自定义组合证据矩阵' })).not.toBeInTheDocument()
    expect(within(manualDialog).queryByText('SCENARIO DECISION')).not.toBeInTheDocument()
    expect(within(manualDialog).queryByLabelText('证据评估刻度')).not.toBeInTheDocument()
    expect(within(manualDialog).queryByText('判断与意图')).not.toBeInTheDocument()
    expect(within(manualDialog).getByText('自定义组合中主力证据清晰，可保存决定')).toBeInTheDocument()
    expect(within(manualDialog).getByText(/准备度/)).toBeInTheDocument()
    expect(within(manualDialog).getByText('Germany Primary')).toBeInTheDocument()
    expect(within(manualDialog).getByRole('tab', { name: '概览' })).toBeInTheDocument()
    const manualMembers = openManualGroupMembers(manualDialog)
    expect(within(manualDialog).queryByText('人工意图和当前证据并排呈现。')).not.toBeInTheDocument()
    expect(within(manualMembers).getByText('Germany Primary')).toBeInTheDocument()
    expect(within(manualMembers).getByText('意图匹配')).toBeInTheDocument()
    expect(within(manualMembers).getByText('主力候选：承载服务且监控证据可用')).toBeInTheDocument()
    fireEvent.click(within(manualDialog).getByRole('tab', { name: /编辑/ }))
    expect(within(manualDialog).getByLabelText('场景')).toBeInTheDocument()
    expect(within(manualDialog).getByDisplayValue('德国主力组合')).toBeInTheDocument()
    expect(within(manualDialog).getByDisplayValue('保留主力，观察备用')).toBeInTheDocument()
    expect(within(manualDialog).getByDisplayValue('从自动组创建')).toBeInTheDocument()
    expect(findFetchCall(fetchMock, '/api/asset-decisions/manual-groups', 'POST')).toEqual([
      '/api/asset-decisions/manual-groups',
      {
        method: 'POST',
        headers: {
          Accept: 'application/json',
          'Content-Type': 'application/json',
        },
        cache: 'no-store',
        credentials: 'include',
        body: JSON.stringify({
          source_type: 'auto_group',
          source_group_id: 'adg_auto_001',
          renew_within_days: 30,
          scenario: 'general',
          title: '德国主力组合',
          goal: '',
          note: '由自动组 adg_auto_001 创建',
        }),
      },
    ])
  })
  it('keeps the scenarios workbench visible after closing a manual group created from an automatic group', async () => {
    const createdManual = manualGroupDetail({
      manual_group_id: 'admg_created',
      title: '德国主力组合',
    })
    const fetchMock = vi.fn()
    mockInitialWorkbench(fetchMock, {
      routes: [
        { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
        { url: '/api/asset-decisions/manual-groups', method: 'POST', body: createdManual, status: 201 },
        { url: '/api/asset-decisions/manual-groups/admg_created', body: createdManual },
      ],
    })
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <AssetDecisionsPage />
      </MemoryRouter>,
    )

    await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
    fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)
    const groupDialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
    fireEvent.click(within(groupDialog).getByRole('button', { name: '转为自定义组合' }))

    await waitFor(() => expect(screen.getByText('已创建自定义组合：德国主力组合')).toBeInTheDocument())
    const manualDialog = await waitForManualGroupDetail()
    expect(screen.queryByRole('heading', { name: '自定义分组' })).not.toBeInTheDocument()
    fireEvent.click(within(manualDialog).getByRole('button', { name: '关闭' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '自定义资产组合详情' })).not.toBeInTheDocument())
    const workspace = await screen.findByRole('dialog', { name: '自定义组合与场景模板' })
    expect(workspace).not.toHaveAttribute('inert')
    await waitFor(() => expect(workspace.contains(document.activeElement)).toBe(true))
    expect(screen.getByRole('heading', { name: '自定义分组' })).toBeInTheDocument()
    const manualSection = screen.getByRole('heading', { name: '自定义组合' }).closest('section')
    expect(within(manualSection!).getByText('德国主力组合')).toBeInTheDocument()
  })
  it('keeps create-combo action usable from automatic group task panels', async () => {
    const cases: Array<{
      name: string
      openPanel: (dialog: HTMLElement) => void
      assertPanel: (dialog: HTMLElement) => void
    }> = [
      {
        name: 'members',
        openPanel: (dialog) => {
          fireEvent.click(within(dialog).getByRole('tab', { name: /成员/ }))
        },
        assertPanel: (dialog) => {
          expect(within(dialog).getByRole('tab', { name: /^成员(?:\s|$)/ })).toHaveAttribute('aria-selected', 'true')
        },
      },
      {
        name: 'save',
        openPanel: (dialog) => {
          fireEvent.click(within(dialog).getByRole('tab', { name: '取舍与保存' }))
        },
        assertPanel: (dialog) => {
          expect(within(dialog).getByLabelText('决定标题')).toBeInTheDocument()
        },
      },
      {
        name: 'vps',
        openPanel: (dialog) => {
          fireEvent.click(within(dialog).getByRole('tab', { name: /成员/ }))
          const firstMemberAction = within(dialog).getAllByRole('button', { name: '处理' })[0]
          if (!firstMemberAction) throw new Error('group detail must expose a member action')
          fireEvent.click(firstMemberAction)
        },
        assertPanel: (dialog) => {
          expect(within(dialog).getByLabelText('续费决策')).toBeInTheDocument()
        },
      },
    ]

    for (const taskPanel of cases) {
      const createdManual = manualGroupDetail({
        manual_group_id: `admg_created_${taskPanel.name}`,
        title: `德国主力组合 ${taskPanel.name}`,
      })
      const fetchMock = vi.fn()
      mockInitialWorkbench(fetchMock, {
        routes: [
          { url: '/api/asset-decisions/groups/adg_auto_001?renew_within_days=30', body: groupDetail() },
          { url: '/api/asset-decisions/manual-groups', method: 'POST', body: createdManual, status: 201 },
          { url: `/api/asset-decisions/manual-groups/admg_created_${taskPanel.name}`, body: createdManual },
        ],
      })
      vi.stubGlobal('fetch', fetchMock)

      const { unmount } = render(
        <MemoryRouter>
          <AssetDecisionsPage />
        </MemoryRouter>,
      )

      await waitFor(() => expect(screen.getAllByText('德国主力组合').length).toBeGreaterThan(0))
      fireEvent.click(within(screen.getByLabelText('待决定的分组列表')).getAllByRole('button')[0]!)
      const dialog = await screen.findByRole('dialog', { name: '资产决策组详情' })
      taskPanel.openPanel(dialog)

      taskPanel.assertPanel(dialog)
      fireEvent.click(within(dialog).getByRole('tab', { name: '概览' }))
      fireEvent.click(within(dialog).getByRole('button', { name: '转为自定义组合' }))

      await waitFor(() => expect(screen.getByText(`已创建自定义组合：德国主力组合 ${taskPanel.name}`)).toBeInTheDocument())
      expect(findFetchCall(fetchMock, '/api/asset-decisions/manual-groups', 'POST')).toBeDefined()
      const detail = await waitForManualGroupDetail()
      fireEvent.click(within(detail).getByRole('button', { name: '关闭' }))
      const workspace = await screen.findByRole('dialog', { name: '自定义组合与场景模板' })
      expect(workspace).not.toHaveAttribute('inert')
      await waitFor(() => expect(workspace.contains(document.activeElement)).toBe(true))

      unmount()
      vi.unstubAllGlobals()
    }
  })
})
