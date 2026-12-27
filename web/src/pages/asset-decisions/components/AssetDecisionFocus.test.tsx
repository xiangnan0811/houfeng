import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import { AssetDecisionsPage } from '../../AssetDecisionsPage'
import { mockInitialWorkbench, scenarioTemplate } from '../testFixtures'

afterEach(() => vi.restoreAllMocks())

it('restores the template trigger after closing nested archive confirmation and detail', async () => {
  const template = scenarioTemplate({ template_id: 'custom', builtin: false, title: '自定义模板', status: 'active' })
  const fetchMock = vi.fn()
  mockInitialWorkbench(fetchMock, { templatesBody: [template], routes: [{ url: '/api/asset-decisions/scenario-templates/custom', body: template }] })
  vi.stubGlobal('fetch', fetchMock)
  render(<MemoryRouter><AssetDecisionsPage /></MemoryRouter>)

  fireEvent.click(await screen.findByRole('button', { name: '更多资产决策工具' }))
  fireEvent.click(screen.getByRole('menuitem', { name: /场景模板/ }))
  const drawer = await screen.findByRole('dialog', { name: '自定义组合与场景模板' })
  const useTemplate = await within(drawer).findByRole('button', { name: '使用模板' })
  useTemplate.focus()
  fireEvent.click(useTemplate)
  const detail = await screen.findByRole('dialog', { name: '资产决策场景模板详情' })
  fireEvent.click(await within(detail).findByRole('tab', { name: '状态' }))
  const archive = within(within(detail).getByRole('tabpanel')).getByRole('button', { name: '归档模板' })
  archive.focus()
  fireEvent.click(archive)
  expect(await screen.findByRole('alertdialog', { name: '确认归档模板' })).toBeInTheDocument()
  fireEvent.keyDown(document, { key: 'Escape' })
  await waitFor(() => expect(archive).toHaveFocus())
  fireEvent.keyDown(document, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog', { name: '资产决策场景模板详情' })).not.toBeInTheDocument())
  await waitFor(() => expect(useTemplate).toHaveFocus())
})
