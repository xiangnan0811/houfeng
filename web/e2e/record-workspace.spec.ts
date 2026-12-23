import { EventEmitter, once } from 'node:events'

import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'

import { expect, test } from './fixtures'
import { apiRouteKey, type ApiFixtureProfile, type ApiFixtureResponse } from './fixtures/contracts'
import { authenticatedProfile, RECORD_ATTACHMENT_METADATA, recordDetailProfile, recordEvidenceRoutes, recordSearchProfile } from './fixtures/profiles'
import { expectLocatorNotClipped, expectNoDocumentOverflow } from './support/geometry'

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'tablet', width: 1024, height: 768 },
  { name: 'mobile', width: 390, height: 900 },
] as const

for (const viewport of VIEWPORTS) {
  test(`record editor empty/new state stays operable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(authenticatedProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/new')

    await expect(page.getByRole('heading', { name: '新建运维记录' })).toBeVisible()
    const title = page.getByLabel('标题')
    await title.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(title)
    await title.fill('第三晚观测')
    await expect(page.getByLabel('Markdown 源文')).toBeVisible()
    await expect(page.getByRole('button', { name: '发布修订' })).toBeVisible()
    await expectNoDocumentOverflow(page)
  })
}

test('record editor new state has no serious or critical accessibility violations', async ({ api, page }) => {
  api.useProfile(authenticatedProfile())
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records/new')
  await expect(page.getByRole('heading', { name: '新建运维记录' })).toBeVisible()

  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.filter((violation) => (
    violation.impact === 'serious' || violation.impact === 'critical'
  )).map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    targets: violation.nodes.map((node) => node.target),
  }))).toEqual([])
})

for (const viewport of VIEWPORTS) {
  test(`record material drawer stays operable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(authenticatedProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/new')
    await expect(page.getByRole('heading', { name: '新建运维记录' })).toBeVisible()

    const openMaterials = page.getByRole('button', { name: '管理材料' })
    await openMaterials.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(openMaterials)
    await openMaterials.click()

    const drawer = page.getByRole('dialog', { name: '材料与引用' })
    await expect(drawer).toBeVisible()
    await expect(page.getByText('当前修订没有可引用材料')).toBeVisible()
    await expect(page.getByRole('button', { name: '关闭' })).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(drawer).toHaveCount(0)
    await expect(openMaterials).toBeFocused()
    await expectNoDocumentOverflow(page)
  })
}

for (const viewport of VIEWPORTS) {
  test(`published record reading surface stays operable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001')

    await expect(page.locator('.page__head').getByRole('heading', {
      name: '第三晚 TCP 观测',
      level: 1,
    })).toBeVisible()
    const preview = page.locator('[data-render-contract="houfeng_markdown/v1"]')
    await expect(preview).toBeVisible()
    await expect(preview.locator('pre code')).toContainText('mtr -rw 203.0.113.7')
    await expect(preview.locator('table td').first()).toHaveText('alpha')
    await expect(preview.locator('[data-ref-id="evs_e2ethirdnight"]')).toHaveClass(/card/u)
    await expect(page.getByText('引用已失效')).toHaveCount(0)
    await expectNoDocumentOverflow(page)
  })
}

for (const viewport of VIEWPORTS) {
  test(`record editor layout modes stay operable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001/edit')

    const source = page.getByLabel('Markdown 源文')
    await expect(source).toBeVisible()

    const layout = page.getByRole('toolbar', { name: '编辑布局' })
    await layout.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(layout)
    await layout.getByRole('button', { name: '预览' }).click()
    await expect(source).toHaveCount(0)
    await expect(page.locator('[data-render-contract]')).toBeVisible()

    await layout.getByRole('button', { name: '编辑' }).click()
    await expect(source).toBeVisible()
    await expect(page.locator('[data-render-contract]')).toHaveCount(0)

    await layout.getByRole('button', { name: '分栏' }).click()
    await expect(source).toBeVisible()
    await expect(page.locator('[data-render-contract]')).toBeVisible()
    await expectNoDocumentOverflow(page)
  })
}

for (const viewport of VIEWPORTS) {
  test(`record material drawer inserts a real reference at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile())
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001/edit')
    await expect(page.getByLabel('Markdown 源文')).toBeVisible()

    const openMaterials = page.getByRole('button', { name: '管理材料' })
    await openMaterials.scrollIntoViewIfNeeded()
    await openMaterials.click()

    const drawer = page.getByRole('dialog', { name: '材料与引用' })
    await expect(drawer).toBeVisible()
    // 证据按快照显示“类型 · 标题”，同样不露出快照 ID。
    await expect(drawer.getByText(/^主机监控 · /u)).toBeVisible()
    await expect(drawer.getByText('evs_e2ethirdnight', { exact: true })).toHaveCount(0)
    // 附件按元数据显示文件名与类型大小，不再露出原始 ID。
    await expect(drawer.getByText('mtr-第三晚-alpha.txt', { exact: true })).toBeVisible()
    await expect(drawer.getByText('att_e2emtrreport', { exact: true })).toHaveCount(0)

    const insertAttachment = drawer.getByRole('button', { name: '插入mtr-第三晚-alpha.txt' })
    await expectLocatorNotClipped(insertAttachment)
    await insertAttachment.click()
    await expect(page.getByLabel('Markdown 源文')).toHaveValue(/houfeng-attachment:att_e2emtrreport/u)

    await page.keyboard.press('Escape')
    await expect(drawer).toHaveCount(0)
    await expectNoDocumentOverflow(page)
  })
}

test('a record the server could not model stays readable from source', async ({ api, page }) => {
  api.useProfile(recordDetailProfile({ renderModel: 'unsupported' }))
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records/rec_e2e001')

  const preview = page.locator('[data-render-contract="houfeng_markdown/v1-live"]')
  await expect(preview).toBeVisible()
  await expect(preview.getByRole('status')).toContainText('按源码渲染')
  // The nesting the server refused to model is exactly what the fallback must show.
  await expect(preview.locator('li ul li').first()).toHaveText('磁盘')
  await expectNoDocumentOverflow(page)
})

test('published record reading surface has no serious or critical accessibility violations', async ({ api, page }) => {
  api.useProfile(recordDetailProfile())
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records/rec_e2e001')
  await expect(page.locator('.page__head').getByRole('heading', {
    name: '第三晚 TCP 观测',
    level: 1,
  })).toBeVisible()

  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.filter((violation) => (
    violation.impact === 'serious' || violation.impact === 'critical'
  )).map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    targets: violation.nodes.map((node) => node.target),
  }))).toEqual([])
})

test('record material drawer has no serious or critical accessibility violations', async ({ api, page }) => {
  api.useProfile(authenticatedProfile())
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records/new')
  await page.getByRole('button', { name: '管理材料' }).click()
  await expect(page.getByRole('dialog', { name: '材料与引用' })).toBeVisible()

  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.filter((violation) => (
    violation.impact === 'serious' || violation.impact === 'critical'
  )).map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    targets: violation.nodes.map((node) => node.target),
  }))).toEqual([])
})

for (const viewport of VIEWPORTS) {
  test(`populated record reading layout keeps document, aside and collaboration ordered at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile({ populated: true }))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001')

    const document = page.getByRole('article', { name: '记录正文' })
    const aside = page.getByRole('complementary', { name: '记录信息' })
    const actionsHeading = page.getByRole('heading', { name: /^行动项/ })
    await expect(actionsHeading).toBeVisible()
    await expect(page.getByRole('navigation', { name: '正文大纲' })).toBeVisible()
    const table = page.getByRole('region', { name: '正文表格' })
    await expect(table).toHaveAttribute('tabindex', '0')
    if (viewport.width < 500) {
      // 七列宽表在窄屏只在自己的具名区域里横向滚动，键盘可以滚动它。
      await table.scrollIntoViewIfNeeded()
      expect(await table.evaluate((element) => element.scrollWidth > element.clientWidth)).toBe(true)
      await table.focus()
      await page.keyboard.press('ArrowRight')
      await expect.poll(() => table.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0)
    }
    await expect(page.getByRole('checkbox', { name: '已完成' })).toBeChecked()
    // 阅读态不展示草稿同步状态，也不出现指向自身的"阅读"入口。
    await expect(page.getByText('尚未创建草稿')).toHaveCount(0)
    await expect(page.getByRole('link', { name: '阅读' })).toHaveCount(0)

    const documentBox = await document.boundingBox()
    const asideBox = await aside.boundingBox()
    const actionsBox = await actionsHeading.boundingBox()
    if (!documentBox || !asideBox || !actionsBox) throw new Error('expected layout boxes')
    if (viewport.width >= 1200) {
      expect(asideBox.x).toBeGreaterThan(documentBox.x + documentBox.width)
      expect(documentBox.width).toBeGreaterThan(viewport.width * 0.45)
    } else {
      expect(asideBox.y).toBeGreaterThan(documentBox.y + documentBox.height)
      expect(actionsBox.y).toBeGreaterThan(asideBox.y + asideBox.height)
    }

    // 计数是紧凑徽标，不会被拉成整行。
    const count = actionsHeading.locator('.record-count')
    await expect(count).toHaveText('2')
    expect((await count.boundingBox())?.width ?? 999).toBeLessThan(40)

    await expect(page.getByLabel('行动标题')).toHaveCount(0)
    const addAction = page.getByRole('button', { name: '新增行动' })
    await addAction.scrollIntoViewIfNeeded()
    await addAction.click()
    const actionTitle = page.getByLabel('行动标题')
    await expect(actionTitle).toBeVisible()
    const submitAction = page.getByRole('button', { name: '添加行动' })
    await submitAction.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(submitAction)
    await page.getByRole('button', { name: '取消', exact: true }).click()
    await expect(actionTitle).toHaveCount(0)
    await expectNoDocumentOverflow(page)
  })
}

test('record export and import open as dialogs from the header', async ({ api, page }) => {
  api.useProfile(recordDetailProfile({ populated: true }))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/records/rec_e2e001')

  await expect(page.getByRole('region', { name: '记录导出' })).toHaveCount(0)
  const exportButton = page.getByRole('button', { name: '导出', exact: true })
  await exportButton.click()
  const dialog = page.getByRole('dialog', { name: '导出记录' })
  await expect(dialog.getByRole('region', { name: '记录导出' })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '预览导出' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(exportButton).toBeFocused()

  await page.getByRole('button', { name: '导入', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '导入记录' }).getByRole('region', { name: '记录导入' })).toBeVisible()
})

for (const viewport of VIEWPORTS) {
  test(`historical revision keeps restore and folded body diff reachable at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile({ populated: true }))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001/revisions/rrv_e2e001')

    await expect(page.getByText('历史修订 #2')).toBeVisible()
    await expect(page.getByRole('link', { name: '当前版本' })).toHaveAttribute('href', '/records/rec_e2e001')
    const diff = page.getByRole('region', { name: '与当前版本的差异' })
    await expect(diff).toBeVisible()
    const hunks = diff.getByRole('region', { name: '正文差异' })
    await expect(hunks).toBeHidden()
    await diff.locator('summary').click()
    await expect(hunks).toBeVisible()

    const restore = page.getByRole('button', { name: '恢复为新修订' })
    await restore.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(restore)
    await expect(page.getByLabel('恢复原因')).toHaveValue('恢复历史修订')
    await expectNoDocumentOverflow(page)
  })
}

for (const viewport of VIEWPORTS) {
  test(`record editor keeps attributes beside or below the editor at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    api.useProfile(recordDetailProfile({ populated: true }))
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/records/rec_e2e001/edit')

    const editor = page.getByRole('region', { name: '正文编辑' })
    const aside = page.getByRole('complementary', { name: '记录属性' })
    await expect(page.getByLabel('Markdown 源文')).toBeVisible()
    await expect(aside.getByLabel('记录类型')).toHaveValue('troubleshooting')
    await expect(aside.getByRole('checkbox', { name: '周衡' })).toBeChecked()
    // 源文代码块里的 "# 复现丢包" 不进入大纲。
    await expect(aside.getByRole('navigation', { name: '正文大纲' }).getByText('复现丢包')).toHaveCount(0)
    const editorBox = await editor.boundingBox()
    const asideBox = await aside.boundingBox()
    if (!editorBox || !asideBox) throw new Error('expected layout boxes')
    if (viewport.width >= 1200) expect(asideBox.x).toBeGreaterThan(editorBox.x + editorBox.width)
    else expect(asideBox.y).toBeGreaterThan(editorBox.y + editorBox.height)
    await expectLocatorNotClipped(page.getByRole('button', { name: '发布修订' }))
    await expectNoDocumentOverflow(page)
  })
}

test('publishing an edited record keeps every existing evidence snapshot in order', async ({ api, page }) => {
  // 修订的证据是请求里的有序全集；漏传会让新修订丢掉全部证据。
  const evidenceSnapshotIds = ['evs_e2ethirdnight', 'evs_e2efirstnight'] as const
  api.useProfile(recordDetailProfile({ revisionSave: { evidenceSnapshotIds } }))
  await page.goto('/records/rec_e2e001/edit')
  await page.getByLabel('保存原因').fill('补充第三晚复现结论')

  const revisionRequest = page.waitForRequest((request) =>
    request.method() === 'POST' && new URL(request.url()).pathname === '/api/records/rec_e2e001/revisions')
  await page.getByRole('button', { name: '发布修订' }).click()
  const body = (await revisionRequest).postDataJSON() as { evidence_items: unknown }
  expect(body.evidence_items).toEqual(evidenceSnapshotIds.map((id) => ({ existing_snapshot_id: id })))
  await expect.poll(() => api.requestCount('POST', '/api/records/rec_e2e001/revisions')).toBe(1)
})

test('re-publishing after resolving a revision conflict rebases the same draft onto the new head', async ({ api, page }) => {
  const base = {
    ...recordDetailProfile({ revisionSave: { evidenceSnapshotIds: ['evs_e2ethirdnight'] } }),
    ...recordEvidenceRoutes(['evs_e2eserver']),
  }
  const recordKey = apiRouteKey('GET', '/api/records/rec_e2e001')
  const loaded = base[recordKey]!.body as { current: Record<string, unknown> }
  // 别人已在服务端发布了新修订：冲突后读取到的新头。
  const advanced = {
    ...loaded,
    current_revision_id: 'rrv_e2eserver',
    lock_version: 5,
    current: { ...loaded.current, revision_id: 'rrv_e2eserver', revision_no: 3, title: '服务端已更新', evidence_snapshot_ids: ['evs_e2eserver'] },
  }
  const staleDraft = base[apiRouteKey('POST', '/api/record-drafts')]!.body as Record<string, unknown>
  const draftPath = `/api/record-drafts/${String(staleDraft.draft_id)}`
  api.useProfile(base)
  await page.goto('/records/rec_e2e001/edit')
  await page.getByLabel('保存原因').fill('补充第三晚复现结论')

  api.useProfile({
    ...base,
    [recordKey]: { status: 200, body: advanced },
    [apiRouteKey('POST', '/api/records/rec_e2e001/revisions')]: {
      status: 409,
      body: {
        code: 'record_revision_conflict',
        message: 'record revision changed',
        field_errors: [],
        recovery: { server_revision_id: 'rrv_e2eserver', server_lock_version: 5, server_authorization_epoch: 2, draft: staleDraft },
      },
      expectedBodyKeys: ['draft_id', 'draft_etag', 'base_revision_id', 'lock_version', 'authorization_epoch', 'evidence_items'],
    },
  })
  await page.getByRole('button', { name: '发布修订' }).click()
  const resolver = page.getByRole('alertdialog', { name: '修订冲突' })
  await expect(resolver).toBeVisible()

  api.useProfile({
    ...base,
    [recordKey]: { status: 200, body: advanced },
    [apiRouteKey('PATCH', draftPath)]: {
      status: 200,
      body: { ...staleDraft, base_revision_id: 'rrv_e2eserver', etag: 'rdt2_e2e_rebased', version: 2 },
      expectedBodyKeys: ['payload', 'base_revision_id'],
    },
  })
  // 解决冲突后自动保存也会触发改基准，监听必须在解决之前注册。
  const rebaseRequest = page.waitForRequest((request) =>
    request.method() === 'PATCH' && new URL(request.url()).pathname === draftPath)
  const revisionRequest = page.waitForRequest((request) =>
    request.method() === 'POST' && new URL(request.url()).pathname === '/api/records/rec_e2e001/revisions')
  await resolver.getByRole('button', { name: '全部保留本地' }).click()
  await expect(resolver).toHaveCount(0)
  await page.getByRole('button', { name: '发布修订' }).click()

  // 同一份草稿（附件归属不变）带 If-Match 原子改到新头，再按新头的锁版本与证据发布。
  const rebase = await rebaseRequest
  expect(rebase.headers()['if-match']).toBe(String(staleDraft.etag))
  expect(rebase.postDataJSON()).toMatchObject({ base_revision_id: 'rrv_e2eserver' })
  expect((await revisionRequest).postDataJSON()).toMatchObject({
    draft_id: staleDraft.draft_id,
    draft_etag: 'rdt2_e2e_rebased',
    base_revision_id: 'rrv_e2eserver',
    lock_version: 5,
    evidence_items: [{ existing_snapshot_id: 'evs_e2eserver' }],
  })
  await expect.poll(() => api.requestCount('POST', '/api/records/rec_e2e001/revisions')).toBe(2)
  // 只有冲突前的那次创建：改基准不再丢弃重建草稿。
  expect(api.requestCount('POST', '/api/record-drafts')).toBe(1)
})

test('adding a tag while editing keeps an existing tag that contains a comma intact', async ({ api, page }) => {
  // 服务端允许标签内含逗号；编辑器逐个保留标签值，追加新标签不会把它拆成两个。
  const base = recordDetailProfile({ revisionSave: { evidenceSnapshotIds: ['evs_e2ethirdnight'] } })
  const recordKey = apiRouteKey('GET', '/api/records/rec_e2e001')
  const record = base[recordKey]!.body as { current: { tags: string[] } }
  api.useProfile({
    ...base,
    [recordKey]: { ...base[recordKey]!, body: { ...record, current: { ...record.current, tags: ['network, edge'] } } },
  })
  const draftPayloads: Array<{ tags?: unknown }> = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if ((request.method() === 'POST' && path === '/api/record-drafts') || (request.method() === 'PATCH' && path.startsWith('/api/record-drafts/'))) {
      draftPayloads.push((request.postDataJSON() as { payload: { tags?: unknown } }).payload)
    }
  })
  await page.goto('/records/rec_e2e001/edit')
  const aside = page.getByRole('complementary', { name: '记录属性' })
  await aside.getByRole('textbox', { name: '新标签', exact: true }).fill('latency')
  await aside.getByRole('button', { name: '添加标签', exact: true }).click()
  await page.getByLabel('保存原因').fill('补充延迟标签')

  const revisionRequest = page.waitForRequest((request) =>
    request.method() === 'POST' && new URL(request.url()).pathname === '/api/records/rec_e2e001/revisions')
  await page.getByRole('button', { name: '发布修订' }).click()
  await revisionRequest
  await expect.poll(() => api.requestCount('POST', '/api/records/rec_e2e001/revisions')).toBe(1)
  expect(draftPayloads.length).toBeGreaterThan(0)
  expect(draftPayloads.at(-1)?.tags).toEqual(['network, edge', 'latency'])
})

test('an opaque revision failure hides the editor until the same editable record is confirmed', async ({ api, page }) => {
  const base = recordDetailProfile({ revisionSave: { evidenceSnapshotIds: ['evs_e2ethirdnight'] } })
  const recordPath = '/api/records/rec_e2e001'
  const revisionPath = `${recordPath}/revisions`
  const recordKey = apiRouteKey('GET', recordPath)
  const revisionKey = apiRouteKey('POST', revisionPath)
  api.useProfile(base)
  await page.goto('/records/rec_e2e001/edit')
  await page.getByLabel('保存原因').fill('保留待修订的记录')

  const readback = new EventEmitter()
  const readbackReady = once(readback, 'release').then(() => undefined)
  api.useProfile({
    ...base,
    [recordKey]: { ...base[recordKey]!, waitFor: readbackReady },
    [revisionKey]: {
      ...base[revisionKey]!, status: 404,
      body: { code: 'resource_not_found', message: 'resource not found', field_errors: [] },
    },
  })
  try {
    await page.getByRole('button', { name: '发布修订' }).click()
    await expect.poll(() => api.requestCount('GET', recordPath)).toBe(2)
    await expect(page.getByLabel('Markdown 源文')).toHaveCount(0)
  } finally {
    readback.emit('release')
  }
  await expect(page.getByLabel('保存原因')).toHaveValue('保留待修订的记录')
  expect(api.requestCount('POST', revisionPath)).toBe(1)
})

const RECORD_PAGE = '/records/rec_e2e001'
const RECORD_PATH = '/api/records/rec_e2e001'
const ARCHIVE_PATH = `${RECORD_PATH}/archive`
const RESTORE_PATH = `${RECORD_PATH}/restore`
const RECORD_KEY = apiRouteKey('GET', RECORD_PATH)
const ARCHIVE_KEY = apiRouteKey('POST', ARCHIVE_PATH)
const RESTORE_KEY = apiRouteKey('POST', RESTORE_PATH)
const ARCHIVED_AT = '2026-08-20T10:00:00Z'
const RESTORED_AT = '2026-08-20T10:05:00Z'
const OPAQUE_NOT_FOUND = { code: 'resource_not_found', message: 'resource not found', field_errors: [] }

type RecordLifecycleFixture = {
  lifecycle: 'active' | 'archived'
  lockVersion: number
  authorizationEpoch?: number
  canUpdate?: boolean
  changedAt?: string
}

// 服务端 recordFromStored 的真实组合：编辑、草稿和归档只给在用记录，取消归档只给已归档记录，且都要求更新权。
function lifecycleDetail(base: ApiFixtureProfile, {
  lifecycle,
  lockVersion,
  authorizationEpoch = 2,
  canUpdate = true,
  changedAt,
}: RecordLifecycleFixture): ApiFixtureResponse {
  const loaded = base[RECORD_KEY]!.body as Record<string, unknown>
  const active = lifecycle === 'active'
  return {
    status: 200,
    body: {
      ...loaded,
      lifecycle,
      lock_version: lockVersion,
      authorization_epoch: authorizationEpoch,
      capabilities: {
        read: true,
        update: canUpdate && active,
        draft: canUpdate && active,
        archive: canUpdate && active,
        restore: canUpdate && !active,
        permanent_delete: false,
      },
      ...(changedAt ? { updated_at: changedAt } : {}),
      ...(!active && changedAt ? { archived_at: changedAt } : {}),
    },
  }
}

// 生命周期写入没有请求体，只带 Idempotency-Key；响应不含能力，页面必须回读详情。
function lifecycleWrite(
  base: ApiFixtureProfile,
  lifecycle: 'active' | 'archived',
  lockVersion: number,
  changedAt: string,
  extra: Partial<ApiFixtureResponse> = {},
): ApiFixtureResponse {
  const loaded = base[RECORD_KEY]!.body as { record_id: string, current_revision_id: string }
  return {
    status: 200,
    expectNoBody: true,
    body: {
      record_id: loaded.record_id,
      current_revision_id: loaded.current_revision_id,
      lock_version: lockVersion,
      authorization_epoch: 2,
      lifecycle,
      replayed: false,
      changed_at: changedAt,
    },
    ...extra,
  }
}

function fixtureGate() {
  const emitter = new EventEmitter()
  return {
    released: once(emitter, 'release').then(() => undefined),
    release: () => { emitter.emit('release') },
  }
}

function captureLifecycleWrites(page: Page): Array<{ path: string, key: string | undefined }> {
  const writes: Array<{ path: string, key: string | undefined }> = []
  page.on('request', (request) => {
    if (request.method() !== 'POST') return
    const path = new URL(request.url()).pathname
    if (path === ARCHIVE_PATH || path === RESTORE_PATH) writes.push({ path, key: request.headers()['idempotency-key'] })
  })
  return writes
}

test('record archive lifecycle archives and restores through authoritative detail reads on the same URL', async ({ api, page }) => {
  const base = recordDetailProfile({ populated: true })
  const archiveWrite = fixtureGate()
  const archivedRead = fixtureGate()
  const restoreWrite = fixtureGate()
  const restoredRead = fixtureGate()
  const writes = captureLifecycleWrites(page)
  api.useProfile({
    ...base,
    [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }),
    [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 5, ARCHIVED_AT, { waitFor: archiveWrite.released }),
  })
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(RECORD_PAGE)

  const header = page.locator('.page__head')
  const archiveTrigger = header.getByRole('button', { name: '归档', exact: true })
  const restoreTrigger = header.getByRole('button', { name: '取消归档', exact: true })
  const editLink = header.getByRole('link', { name: '编辑', exact: true })
  const archivedBadge = header.getByText('已归档', { exact: true })
  const collaboration = page.getByRole('heading', { name: /^行动项/ })
  await expect(collaboration).toBeVisible()
  await expect(editLink).toBeVisible()
  await expect(archiveTrigger).toBeVisible()
  await expect(restoreTrigger).toHaveCount(0)
  await expect(archivedBadge).toHaveCount(0)
  const readingURL = page.url()

  try {
    await archiveTrigger.click()
    await page.getByRole('alertdialog', { name: '归档记录' }).getByRole('button', { name: '确认归档', exact: true }).click()
    await expect.poll(() => api.requestCount('POST', ARCHIVE_PATH)).toBe(1)

    // 写入已到达服务端；此后只有同一记录的详情回读决定页面状态。
    const readsBeforeArchive = api.requestCount('GET', RECORD_PATH)
    api.useProfile({
      ...base,
      [RECORD_KEY]: { ...lifecycleDetail(base, { lifecycle: 'archived', lockVersion: 5, changedAt: ARCHIVED_AT }), waitFor: archivedRead.released },
      [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 5, ARCHIVED_AT),
      [RESTORE_KEY]: lifecycleWrite(base, 'active', 6, RESTORED_AT, { waitFor: restoreWrite.released }),
    })
    archiveWrite.release()
    await expect.poll(() => api.requestCount('GET', RECORD_PATH)).toBeGreaterThan(readsBeforeArchive)
    await expect(archivedBadge).toHaveCount(0)
    archivedRead.release()

    await expect(archivedBadge).toBeVisible()
    await expect(restoreTrigger).toBeVisible()
    await expect(editLink).toHaveCount(0)
    await expect(archiveTrigger).toHaveCount(0)
    await expect(collaboration).toHaveCount(0)
    await expect(page.getByRole('alertdialog')).toHaveCount(0)
    // 成功后焦点留在仍可用的页头控件上。
    await expect.poll(() => header.evaluate((element) => element.contains(document.activeElement))).toBe(true)
    expect(page.url()).toBe(readingURL)

    await restoreTrigger.click()
    await page.getByRole('alertdialog', { name: '取消归档' }).getByRole('button', { name: '确认取消归档', exact: true }).click()
    await expect.poll(() => api.requestCount('POST', RESTORE_PATH)).toBe(1)

    const readsBeforeRestore = api.requestCount('GET', RECORD_PATH)
    api.useProfile({
      ...base,
      [RECORD_KEY]: { ...lifecycleDetail(base, { lifecycle: 'active', lockVersion: 6, changedAt: RESTORED_AT }), waitFor: restoredRead.released },
      [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 7, RESTORED_AT),
      [RESTORE_KEY]: lifecycleWrite(base, 'active', 6, RESTORED_AT),
    })
    restoreWrite.release()
    await expect.poll(() => api.requestCount('GET', RECORD_PATH)).toBeGreaterThan(readsBeforeRestore)
    await expect(editLink).toHaveCount(0)
    restoredRead.release()

    await expect(archivedBadge).toHaveCount(0)
    await expect(editLink).toBeVisible()
    await expect(archiveTrigger).toBeVisible()
    await expect(restoreTrigger).toHaveCount(0)
    await expect(collaboration).toBeVisible()
    await expect(page.getByRole('alertdialog')).toHaveCount(0)
    await expect.poll(() => header.evaluate((element) => element.contains(document.activeElement))).toBe(true)
    expect(page.url()).toBe(readingURL)
  } finally {
    for (const gate of [archiveWrite, archivedRead, restoreWrite, restoredRead]) gate.release()
  }

  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
  expect(api.requestCount('POST', RESTORE_PATH)).toBe(1)
  expect(writes.map((write) => write.path)).toEqual([ARCHIVE_PATH, RESTORE_PATH])
  const [archiveKey, restoreKey] = writes.map((write) => write.key)
  expect(archiveKey).toMatch(/\S/u)
  expect(restoreKey).toMatch(/\S/u)
  expect(restoreKey).not.toBe(archiveKey)
})

test('record archive lifecycle confirmation closes on Escape and cancel without writing at 390x900', async ({ api, page }) => {
  const base = recordDetailProfile({ populated: true })
  api.useProfile({ ...base, [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }) })
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(RECORD_PAGE)

  const header = page.locator('.page__head')
  const trigger = header.getByRole('button', { name: '归档', exact: true })
  await trigger.scrollIntoViewIfNeeded()
  await expectLocatorNotClipped(trigger)
  await trigger.click()

  const dialog = page.getByRole('alertdialog', { name: '归档记录' })
  await expect(dialog).toBeVisible()
  const confirm = dialog.getByRole('button', { name: '确认归档', exact: true })
  const cancel = dialog.getByRole('button', { name: '取消', exact: true })
  for (const control of [cancel, confirm]) {
    await control.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(control)
  }
  // Tab 只在确认框内循环，不会落回背后的页面。
  for (let step = 0; step < 4; step += 1) {
    await page.keyboard.press('Tab')
    await expect.poll(() => dialog.evaluate((element) => element.contains(document.activeElement))).toBe(true)
  }
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()

  await page.keyboard.press('Enter')
  await expect(dialog).toBeVisible()
  await cancel.click()
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()

  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(0)
  await expect(header.getByText('已归档', { exact: true })).toHaveCount(0)
  await expect(header.getByRole('link', { name: '编辑', exact: true })).toBeVisible()
  await expectNoDocumentOverflow(page)
})

test('record archive lifecycle sends one archive write for repeated confirmation while the response is delayed', async ({ api, page }) => {
  const base = recordDetailProfile({ populated: true })
  const archiveWrite = fixtureGate()
  const writes = captureLifecycleWrites(page)
  api.useProfile({
    ...base,
    [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }),
    [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 5, ARCHIVED_AT, { waitFor: archiveWrite.released }),
  })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(RECORD_PAGE)

  const header = page.locator('.page__head')
  await header.getByRole('button', { name: '归档', exact: true }).click()
  const dialog = page.getByRole('alertdialog', { name: '归档记录' })
  const confirm = dialog.getByRole('button', { name: '确认归档', exact: true })
  let readsBeforeArchive = 0
  try {
    await confirm.dblclick()
    await expect.poll(() => api.requestCount('POST', ARCHIVE_PATH)).toBe(1)

    readsBeforeArchive = api.requestCount('GET', RECORD_PATH)
    api.useProfile({
      ...base,
      [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'archived', lockVersion: 5, changedAt: ARCHIVED_AT }),
      [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 5, ARCHIVED_AT),
    })
  } finally {
    archiveWrite.release()
  }

  await expect(header.getByText('已归档', { exact: true })).toBeVisible()
  await expect(header.getByRole('button', { name: '取消归档', exact: true })).toBeVisible()
  expect(api.requestCount('GET', RECORD_PATH)).toBeGreaterThan(readsBeforeArchive)
  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
  expect(writes).toHaveLength(1)
  expect(writes[0]?.key).toMatch(/\S/u)
})

test('record archive lifecycle keeps keyboard focus in the pending confirmation without repeating the write', async ({ api, page }) => {
  const base = recordDetailProfile()
  const archiveWrite = fixtureGate()
  api.useProfile({
    ...base,
    [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }),
    [ARCHIVE_KEY]: lifecycleWrite(base, 'archived', 5, ARCHIVED_AT, { waitFor: archiveWrite.released }),
  })
  await page.goto(RECORD_PAGE)

  const header = page.locator('.page__head')
  await header.getByRole('button', { name: '归档', exact: true }).press('Enter')
  const dialog = page.getByRole('alertdialog', { name: '归档记录' })
  const confirm = dialog.getByRole('button', { name: '确认归档', exact: true })
  try {
    await confirm.press('Enter')
    const pending = dialog.getByRole('status').filter({ hasText: '正在提交并核对记录状态' })
    await expect(pending).toBeFocused()
    await expect(confirm).toBeDisabled()
    await expect(dialog.getByRole('button', { name: '关闭', exact: true })).toBeDisabled()
    await page.keyboard.press('Escape')
    await expect(pending).toBeFocused()
    await page.keyboard.press('Enter')
    await expect.poll(() => api.requestCount('POST', ARCHIVE_PATH)).toBe(1)

    api.useProfile({
      ...base,
      [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'archived', lockVersion: 5, changedAt: ARCHIVED_AT }),
    })
  } finally {
    archiveWrite.release()
  }

  await expect(header.getByRole('button', { name: '取消归档', exact: true })).toBeFocused()
  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
})

for (const recovery of ['retry', 'recheck', 'revoked'] as const) {
  test(`record archive keeps keyboard focus during ${recovery} recovery`, async ({ api, page }) => {
    const base = recordDetailProfile({ populated: true })
    const active = lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 })
    const unavailable = { status: 503, body: { code: 'unavailable', message: 'unavailable' } }
    const denied = { status: 404, body: OPAQUE_NOT_FOUND }
    api.useProfile({ ...base, [RECORD_KEY]: active })
    await page.goto(RECORD_PAGE)
    const archive = page.locator('.page__head').getByRole('button', { name: '归档', exact: true })
    await archive.press('Enter')
    const reads = api.requestCount('GET', RECORD_PATH)
    api.useProfile({
      ...base,
      [ARCHIVE_KEY]: { ...(recovery === 'revoked' ? denied : unavailable), expectNoBody: true },
      [RECORD_KEY]: recovery === 'retry' ? active : unavailable,
    })
    await page.getByRole('alertdialog').getByRole('button', { name: '确认归档' }).press('Enter')
    const target = recovery === 'retry'
      ? page.getByText(/沿用同一请求重试/)
      : page.getByRole('button', { name: '重查状态' })
    await expect(target).toBeFocused()
    await expect(page.getByRole('article', { name: '记录正文' })).toHaveCount(recovery === 'revoked' ? 0 : 1)
    // 焦点交接后的下一次绘制也不能被弹窗清理抢回。
    expect(await target.evaluate(element => new Promise<boolean>(resolve => {
      requestAnimationFrame(() => requestAnimationFrame(() => resolve(element === document.activeElement)))
    }))).toBe(true)
    if (recovery === 'retry') {
      await page.keyboard.press('Escape')
      await expect(archive).toBeFocused()
    } else {
      api.useProfile({
        ...base,
        [RECORD_KEY]: recovery === 'revoked' ? denied : lifecycleDetail(base, { lifecycle: 'archived', lockVersion: 5, changedAt: ARCHIVED_AT }),
      })
      await page.evaluate(() => window.dispatchEvent(new Event('online')))
      const finalTarget = recovery === 'revoked'
        ? page.getByRole('heading', { name: '记录访问已撤销' })
        : page.locator('.page__head').getByRole('button', { name: '取消归档', exact: true })
      await expect(finalTarget).toBeFocused()
    }
    expect(api.requestCount('GET', RECORD_PATH)).toBe(reads + (recovery === 'retry' ? 1 : 2))
    expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
  })
}

test('record archive lifecycle hides the record after a denied archive and re-reads it without the revoked action', async ({ api, page }) => {
  const base = recordDetailProfile({ populated: true })
  const deniedRead = fixtureGate()
  api.useProfile({ ...base, [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }) })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(RECORD_PAGE)

  const header = page.locator('.page__head')
  const archiveTrigger = header.getByRole('button', { name: '归档', exact: true })
  const preview = page.getByRole('article', { name: '记录正文' }).locator('[data-render-contract="houfeng_markdown/v1"]')
  await expect(preview).toBeVisible()
  await expect(archiveTrigger).toBeVisible()
  const readingURL = page.url()
  const readsBeforeArchive = api.requestCount('GET', RECORD_PATH)
  // 页面打开后更新权被收回：写入只得到不透明的 404，同一记录仍可读但不再可更新。
  api.useProfile({
    ...base,
    [RECORD_KEY]: {
      ...lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4, authorizationEpoch: 3, canUpdate: false }),
      waitFor: deniedRead.released,
    },
    [ARCHIVE_KEY]: { status: 404, body: OPAQUE_NOT_FOUND, expectNoBody: true },
  })

  try {
    await archiveTrigger.click()
    await page.getByRole('alertdialog', { name: '归档记录' }).getByRole('button', { name: '确认归档', exact: true }).click()
    await expect.poll(() => api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
    await expect.poll(() => api.requestCount('GET', RECORD_PATH)).toBeGreaterThan(readsBeforeArchive)
    // 授权回读完成前，正文与协作先收起。
    await expect(preview).toHaveCount(0)
    await expect(page.getByRole('heading', { name: /^行动项/ })).toHaveCount(0)
  } finally {
    deniedRead.release()
  }

  await expect(preview).toBeVisible()
  await expect(header.getByRole('heading', { name: '第三晚 TCP 观测', level: 1 })).toBeVisible()
  await expect(archiveTrigger).toHaveCount(0)
  await expect(header.getByRole('link', { name: '编辑', exact: true })).toHaveCount(0)
  await expect(header.getByText('已归档', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  expect(page.url()).toBe(readingURL)
  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
})

test('record archive lifecycle closes protected content when both the archive and its re-read are denied', async ({ api, page }) => {
  const base = recordDetailProfile({ populated: true })
  api.useProfile({ ...base, [RECORD_KEY]: lifecycleDetail(base, { lifecycle: 'active', lockVersion: 4 }) })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto(RECORD_PAGE)

  const archiveTrigger = page.locator('.page__head').getByRole('button', { name: '归档', exact: true })
  await expect(page.getByRole('article', { name: '记录正文' }).locator('[data-render-contract="houfeng_markdown/v1"]')).toBeVisible()
  const readingURL = page.url()
  const readsBeforeArchive = api.requestCount('GET', RECORD_PATH)
  api.useProfile({
    ...base,
    [RECORD_KEY]: { status: 404, body: OPAQUE_NOT_FOUND },
    [ARCHIVE_KEY]: { status: 404, body: OPAQUE_NOT_FOUND, expectNoBody: true },
  })

  await archiveTrigger.click()
  await page.getByRole('alertdialog', { name: '归档记录' }).getByRole('button', { name: '确认归档', exact: true }).click()

  const revoked = page.getByRole('heading', { name: '记录访问已撤销' })
  await expect(revoked).toBeVisible()
  await expect(revoked).toBeFocused()
  expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(1)
  expect(api.requestCount('GET', RECORD_PATH)).toBeGreaterThan(readsBeforeArchive)
  await expect(page.locator('[data-render-contract]')).toHaveCount(0)
  await expect(page.getByRole('heading', { name: '第三晚 TCP 观测' })).toHaveCount(0)
  await expect(page.getByText('丢包集中在服务商第二跳', { exact: false })).toHaveCount(0)
  await expect(page.getByText('收到，割接后再跑一轮 mtr 对比。')).toHaveCount(0)
  await expect(page.getByRole('button', { name: '归档', exact: true })).toHaveCount(0)
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  expect(page.url()).toBe(readingURL)
})

const TRASH_PATH = `${RECORD_PATH}/trash`
const TRASH_RESTORE_PATH = `${RECORD_PATH}/restore-from-trash`
const TRASH_KEY = apiRouteKey('POST', TRASH_PATH)
const TRASH_RESTORE_KEY = apiRouteKey('POST', TRASH_RESTORE_PATH)
const DEFAULT_SEARCH_KEY = apiRouteKey('GET', '/api/records/search?lifecycle=active&lifecycle=archived')
const TRASH_SEARCH_KEY = apiRouteKey('GET', '/api/records/search?lifecycle=trashed')
const LIFECYCLE_BODY_KEYS = ['current_revision_id', 'lock_version', 'authorization_epoch'] as const

function trashDetail(base: ApiFixtureProfile, lifecycle: 'active' | 'trashed', lockVersion: number, authorizationEpoch = 2): ApiFixtureResponse {
  const detail = lifecycleDetail(base, { lifecycle: 'active', lockVersion, authorizationEpoch })
  const body = detail.body as Record<string, unknown>
  return {
    ...detail,
    body: {
      ...body,
      lifecycle,
      capabilities: {
        read: true, update: lifecycle === 'active', draft: lifecycle === 'active',
        archive: lifecycle === 'active', restore: false, permanent_delete: false,
        trash: lifecycle === 'active', restore_from_trash: lifecycle === 'trashed',
      },
    },
  }
}

function trashWrite(base: ApiFixtureProfile, lifecycle: 'active' | 'trashed', lockVersion: number, authorizationEpoch: number, extra: Partial<ApiFixtureResponse> = {}): ApiFixtureResponse {
  const loaded = base[RECORD_KEY]!.body as { record_id: string; current_revision_id: string }
  return {
    status: 200,
    expectedBodyKeys: LIFECYCLE_BODY_KEYS,
    body: { record_id: loaded.record_id, current_revision_id: loaded.current_revision_id, lock_version: lockVersion, authorization_epoch: authorizationEpoch, lifecycle, replayed: false, changed_at: RESTORED_AT },
    ...extra,
  }
}

test('trash and restore preserve readable content and discoverability through lifecycle search', async ({ api, page, browserName }) => {
  test.skip(browserName !== 'chromium', 'Chromium lifecycle fixture regression')
  const base = { ...recordSearchProfile(), ...recordDetailProfile({ populated: true }) }
  const trashed = trashDetail(base, 'trashed', 5, 3)
  const restoredDetail = trashDetail(base, 'active', 6, 4)
  const moveGate = fixtureGate()
  const restoreGate = fixtureGate()
  const previewPath = `/api/attachments/${RECORD_ATTACHMENT_METADATA.attachment_id}/content?variant=preview`
  const profile = {
    ...base,
    [DEFAULT_SEARCH_KEY]: { status: 200, body: { items: [], generation: 1 } },
    [TRASH_SEARCH_KEY]: { status: 200, body: { items: [trashed.body], generation: 1 } },
    [apiRouteKey('GET', previewPath)]: { status: 200, body: null, headers: { 'Content-Type': 'text/plain; charset=utf-8' }, rawBody: 'trash attachment remains readable' },
    [apiRouteKey('GET', `/api/attachments/${RECORD_ATTACHMENT_METADATA.attachment_id}/content`)]: { status: 200, body: null, headers: { 'Content-Type': 'text/plain; charset=utf-8', 'Content-Disposition': 'attachment' }, rawBody: 'trash attachment remains readable' },
    [TRASH_KEY]: trashWrite(base, 'trashed', 5, 3, { waitFor: moveGate.released }),
    [TRASH_RESTORE_KEY]: trashWrite(base, 'active', 6, 4, { waitFor: restoreGate.released }),
  }
  api.useProfile({ ...profile, [RECORD_KEY]: trashDetail(base, 'active', 4) })
  await page.goto(RECORD_PAGE)
  await expect(page.getByRole('button', { name: '归档', exact: true })).toBeVisible()
  await page.getByRole('button', { name: '移入回收站', exact: true }).click()
  const movedRequest = page.waitForRequest((request) => request.method() === 'POST' && new URL(request.url()).pathname === TRASH_PATH)
  await page.getByRole('alertdialog', { name: '移入回收站' }).getByRole('button', { name: '确认移入回收站' }).click()
  const moved = await movedRequest
  const initialDetail = base[RECORD_KEY]!.body as { current_revision_id: string } // The local profile defines this fixture.
  expect(moved.postDataJSON()).toEqual({ current_revision_id: initialDetail.current_revision_id, lock_version: 4, authorization_epoch: 2 })
  expect(moved.headers()['idempotency-key']).toMatch(/\S/u)
  try {
    api.useProfile({ ...profile, [RECORD_KEY]: trashed })
    moveGate.release()
    await expect(page.getByRole('button', { name: '从回收站恢复', exact: true })).toBeVisible()
    await expect.poll(() => page.locator('.page__head').evaluate((element) => element.contains(document.activeElement))).toBe(true)
    await expect(page.getByRole('link', { name: '编辑', exact: true })).toHaveCount(0)
    await expect(page.getByRole('heading', { name: /^行动项/ })).toHaveCount(0)
    const aside = page.getByRole('complementary', { name: '记录信息' })
    await aside.getByRole('button', { name: `预览${RECORD_ATTACHMENT_METADATA.display_name}` }).click()
    await expect(page.getByRole('dialog', { name: RECORD_ATTACHMENT_METADATA.display_name }).getByText('trash attachment remains readable')).toBeVisible()
    await page.keyboard.press('Escape')
    const download = page.waitForEvent('download')
    await aside.getByRole('button', { name: `下载${RECORD_ATTACHMENT_METADATA.display_name}` }).click()
    expect((await download).suggestedFilename()).toBe(RECORD_ATTACHMENT_METADATA.display_name)

    await page.goto('/records/rec_e2e001/revisions/rrv_e2e001')
    await expect(page.getByText('历史修订 #2')).toBeVisible()
    await expect(page.getByRole('button', { name: '恢复为新修订' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: `预览${RECORD_ATTACHMENT_METADATA.display_name}` })).toBeVisible()

    await page.goto('/records')
    await expect(page.getByText('没有在用或已归档的记录')).toBeVisible()
    await expect(page.getByText('生命周期 → 回收站', { exact: false })).toBeVisible()
    expect(api.requestCount('GET', '/api/records/search?lifecycle=active&lifecycle=archived')).toBeGreaterThan(0)
    await page.getByRole('combobox', { name: '生命周期', exact: true }).selectOption('trashed')
    await page.getByRole('form', { name: '记录搜索筛选' }).getByRole('button', { name: '搜索' }).click()
    await expect(page.getByRole('table', { name: '记录搜索结果' }).getByRole('link', { name: /TCP/ })).toBeVisible()
    expect(api.requestCount('GET', '/api/records/search?lifecycle=trashed')).toBeGreaterThan(0)
    await page.getByRole('table', { name: '记录搜索结果' }).getByRole('link', { name: /TCP/ }).click()
    await page.getByRole('button', { name: '从回收站恢复', exact: true }).click()
    const restoredRequest = page.waitForRequest((request) => request.method() === 'POST' && new URL(request.url()).pathname === TRASH_RESTORE_PATH)
    await page.getByRole('alertdialog', { name: '从回收站恢复' }).getByRole('button', { name: '确认从回收站恢复' }).click()
    const restored = await restoredRequest
    expect(restored.postDataJSON()).toEqual({ current_revision_id: initialDetail.current_revision_id, lock_version: 5, authorization_epoch: 3 })
    expect(restored.headers()['idempotency-key']).toMatch(/\S/u)
    expect(restored.headers()['idempotency-key']).not.toBe(moved.headers()['idempotency-key'])
    api.useProfile({ ...profile, [RECORD_KEY]: restoredDetail, [DEFAULT_SEARCH_KEY]: { status: 200, body: { items: [restoredDetail.body], generation: 2 } } })
    restoreGate.release()
    await expect(page.getByRole('link', { name: '编辑', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '移入回收站', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '移入回收站', exact: true })).toBeFocused()
    await page.goto('/records')
    await expect(page.getByRole('table', { name: '记录搜索结果' }).getByRole('link', { name: /TCP/ })).toBeVisible()
  } finally {
    moveGate.release()
    restoreGate.release()
  }
})

test('uncertain trash retry keeps its key and body after cancelling archive confirmation', async ({ api, page, browserName }) => {
  test.skip(browserName !== 'chromium', 'Chromium lifecycle fixture regression')
  const base = recordDetailProfile({ populated: true })
  const retryGate = fixtureGate()
  api.useProfile({
    ...base,
    [RECORD_KEY]: trashDetail(base, 'active', 4),
    [TRASH_KEY]: { status: 503, body: { code: 'unavailable', message: 'unavailable' }, expectedBodyKeys: LIFECYCLE_BODY_KEYS },
  })
  await page.goto(RECORD_PAGE)
  await page.getByRole('button', { name: '移入回收站', exact: true }).click()
  const firstRequest = page.waitForRequest((request) => request.method() === 'POST' && new URL(request.url()).pathname === TRASH_PATH)
  await page.getByRole('alertdialog', { name: '移入回收站' }).getByRole('button', { name: '确认移入回收站' }).click()
  const first = await firstRequest
  await expect(page.getByText(/沿用同一请求重试/)).toBeVisible()
  await page.getByRole('alertdialog').getByRole('button', { name: '取消', exact: true }).click()
  await page.getByRole('button', { name: '归档', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: '取消', exact: true }).click()
  await page.getByRole('button', { name: '移入回收站', exact: true }).click()
  await expect(page.getByText(/沿用同一请求重试/)).toBeVisible()
  api.useProfile({ ...base, [RECORD_KEY]: trashDetail(base, 'active', 4), [TRASH_KEY]: trashWrite(base, 'trashed', 5, 3, { waitFor: retryGate.released }) })
  const retryRequest = page.waitForRequest((request) => request.method() === 'POST' && new URL(request.url()).pathname === TRASH_PATH)
  try {
    await page.getByRole('alertdialog').getByRole('button', { name: '确认移入回收站' }).click()
    const retry = await retryRequest
    expect(retry.headers()['idempotency-key']).toBe(first.headers()['idempotency-key'])
    expect(retry.postData()).toBe(first.postData())
    api.useProfile({ ...base, [RECORD_KEY]: trashDetail(base, 'trashed', 5, 3) })
    retryGate.release()
    await expect(page.getByRole('button', { name: '从回收站恢复' })).toBeVisible()
    expect(api.requestCount('POST', ARCHIVE_PATH)).toBe(0)
  } finally {
    retryGate.release()
  }
})

const RECORD_EDIT_PAGE = `${RECORD_PAGE}/edit`
const ACTIONS_PATH = `${RECORD_PATH}/actions`
const ACTIONS_LIST_PATH = `${ACTIONS_PATH}?limit=50`
const ACTIONS_LIST_KEY = apiRouteKey('GET', ACTIONS_LIST_PATH)
const ACTION_CREATE_KEY = apiRouteKey('POST', ACTIONS_PATH)
const ACTION_CREATE_BODY_KEYS = ['title', 'details', 'assignee_id', 'due_at', 'subject_revision_id'] as const
const PROMOTED_ACTION_ID = 'ract_e2e003'
const PROMOTED_AT = '2026-08-20T11:00:00Z'
const PROMOTION_VIEWPORTS = [
  { width: 1440, height: 1000 },
  { width: 390, height: 900 },
] as const

async function expectNoSeriousDialogViolations(page: Page): Promise<void> {
  const result = await new AxeBuilder({ page }).include('[role="alertdialog"]').analyze()
  expect(result.violations.filter((violation) => (
    violation.impact === 'serious' || violation.impact === 'critical'
  )).map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    targets: violation.nodes.map((node) => node.target),
  }))).toEqual([])
}

for (const viewport of PROMOTION_VIEWPORTS) {
  test(`checklist promotion waits for collaboration, sends one create and recovers the list read at ${viewport.width}x${viewport.height}`, async ({ api, page, browserName }) => {
    test.skip(browserName !== 'chromium', 'Chromium checklist promotion regression')
    const base = recordDetailProfile({ populated: true })
    const detail = base[RECORD_KEY]!.body as { current_revision_id: string; current: { body_markdown: string } }
    // authenticatedProfile 与 recordDetailProfile 定义了这两份夹具体。
    const session = base[apiRouteKey('GET', '/api/auth/me')]!.body as { user_id: string }
    const listed = base[ACTIONS_LIST_KEY]!.body as { items: Array<Record<string, unknown>> }
    const sessionUserId = session.user_id
    const existingActions = listed.items
    const sourceMarkdown = detail.current.body_markdown
    const promotedTitle = '联系服务商核对上游线路'
    const promotedRow = {
      action_id: PROMOTED_ACTION_ID, record_id: 'rec_e2e001', version: 1, status: 'open',
      title: promotedTitle, details: promotedTitle, assignee_id: sessionUserId, due_at: null, completed_at: null,
      subject_revision_id: detail.current_revision_id, created_at: PROMOTED_AT, updated_at: PROMOTED_AT,
    }
    const initialRead = fixtureGate()
    const createWrite = fixtureGate()
    const refreshRead = fixtureGate()
    const creates: Array<{ key: string | undefined, body: unknown }> = []
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname === ACTIONS_PATH) {
        creates.push({ key: request.headers()['idempotency-key'], body: request.postDataJSON() })
      }
    })
    // 协作首读被挂起；创建写入只接受这五个字段，回执里没有行。
    api.useProfile({
      ...base,
      [ACTIONS_LIST_KEY]: { ...base[ACTIONS_LIST_KEY]!, waitFor: initialRead.released },
      [ACTION_CREATE_KEY]: {
        status: 201,
        expectedBodyKeys: ACTION_CREATE_BODY_KEYS,
        body: {
          action_id: PROMOTED_ACTION_ID, record_id: 'rec_e2e001', version: 1, status: 'open',
          event_kind: 'created', replayed: false, changed_at: PROMOTED_AT,
        },
        waitFor: createWrite.released,
      },
    })
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto(RECORD_EDIT_PAGE)

    const source = page.getByLabel('Markdown 源文')
    await expect(source).toHaveValue(sourceMarkdown)
    const trigger = page.getByRole('region', { name: '正文编辑' }).getByRole('button', { name: '提升勾选为行动', exact: true })
    const dialog = page.getByRole('alertdialog', { name: '提升为行动项' })
    const firstItem = dialog.getByRole('radio', { name: '确认监控告警时间线' })
    const secondItem = dialog.getByRole('radio', { name: promotedTitle })
    const previewButton = dialog.getByRole('button', { name: '预览行动项', exact: true })
    const confirm = dialog.getByRole('button', { name: '确认创建行动项', exact: true })
    const previewNotice = dialog.getByText(`将创建标题为“${promotedTitle}”的行动项`)

    try {
      await trigger.scrollIntoViewIfNeeded()
      await expectLocatorNotClipped(trigger)
      await trigger.focus()
      await page.keyboard.press('Enter')
      await expect(dialog).toBeVisible()

      // 协作仍在读取：可以选择并预览，但确认保持禁用且没有写入。
      await expect(dialog.getByText('正在读取协作数据')).toBeVisible()
      await firstItem.focus()
      await page.keyboard.press('ArrowDown')
      await expect(secondItem).toBeChecked()
      await previewButton.press('Enter')
      await expect(previewNotice).toBeVisible()
      await expect(confirm).toBeDisabled()
      for (const control of [secondItem, confirm]) {
        await control.scrollIntoViewIfNeeded()
        await expectLocatorNotClipped(control)
      }
      await expectNoDocumentOverflow(page)
      await expectNoSeriousDialogViolations(page)
      expect(creates).toHaveLength(0)

      // 首读完成后同一弹窗原地变为可确认，所选条目与预览都保留。
      initialRead.release()
      await expect(confirm).toBeEnabled()
      await expect(dialog.getByText('正在读取协作数据')).toHaveCount(0)
      await expect(secondItem).toBeChecked()
      await expect(previewNotice).toBeVisible()
      expect(api.requestCount('GET', ACTIONS_LIST_PATH)).toBe(1)

      // 键盘重复激活与 Esc 都不能产生第二次写入或关闭进行中的弹窗。
      await confirm.focus()
      await page.keyboard.press('Enter')
      await page.keyboard.press('Enter')
      await page.keyboard.press('Space')
      await expect(dialog.getByText('正在创建行动项')).toBeVisible()
      await expect(confirm).toBeDisabled()
      await expect(secondItem).toBeDisabled()
      await expect(dialog.getByRole('button', { name: '关闭', exact: true })).toBeDisabled()
      await expect.poll(() => dialog.evaluate((element) => element.contains(document.activeElement))).toBe(true)
      for (const key of ['Tab', 'Shift+Tab']) {
        await page.keyboard.press(key)
        await expect.poll(() => dialog.evaluate((element) => element.contains(document.activeElement))).toBe(true)
      }
      await page.keyboard.press('Escape')
      await expect(dialog).toBeVisible()
      await expect.poll(() => api.requestCount('POST', ACTIONS_PATH)).toBe(1)

      // 回执到达后列表读取失败：创建结果保留在弹窗里，只提供读取重试；不再接受任何创建写入。
      api.useProfile({
        ...base,
        [ACTIONS_LIST_KEY]: { status: 503, body: { code: 'unavailable', message: 'unavailable' } },
      })
      createWrite.release()
      await expect(dialog.getByText('行动项已创建，列表暂未刷新')).toBeVisible()
      const retryRead = dialog.getByRole('button', { name: '重试读取行动项', exact: true })
      await expect(retryRead).toBeEnabled()
      await expect(dialog.getByRole('button', { name: '重试确认' })).toHaveCount(0)
      await expect(dialog.getByText('未能创建行动项')).toHaveCount(0)
      await expect.poll(() => dialog.evaluate((element) => element.contains(document.activeElement))).toBe(true)
      expect(api.requestCount('GET', ACTIONS_LIST_PATH)).toBe(2)
      await retryRead.scrollIntoViewIfNeeded()
      await expectLocatorNotClipped(retryRead)
      await expectNoDocumentOverflow(page)
      await expectNoSeriousDialogViolations(page)

      // 重试只发 GET：读取挂起时显示刷新进行中，写入计数不变。
      api.useProfile({
        ...base,
        [ACTIONS_LIST_KEY]: {
          status: 200,
          body: { items: [existingActions[0], promotedRow, ...existingActions.slice(1)] },
          waitFor: refreshRead.released,
        },
      })
      await retryRead.focus()
      await page.keyboard.press('Enter')
      await expect(dialog.getByText('行动项已创建，正在刷新列表')).toBeVisible()
      for (const key of ['Tab', 'Shift+Tab']) {
        await page.keyboard.press(key)
        await expect.poll(() => dialog.evaluate((element) => element.contains(document.activeElement))).toBe(true)
      }
      await expect.poll(() => api.requestCount('GET', ACTIONS_LIST_PATH)).toBe(3)
      expect(api.requestCount('POST', ACTIONS_PATH)).toBe(1)
      refreshRead.release()

      await expect(dialog).toHaveCount(0)
      await expect(trigger).toBeFocused()
    } finally {
      for (const gate of [initialRead, createWrite, refreshRead]) gate.release()
    }

    const created = page.getByRole('status').filter({ hasText: '行动项已创建' })
    await expect(created).toHaveCount(1)
    await expect(created).toBeVisible()
    await expect(created).not.toContainText('列表暂未刷新')
    const actionsPanel = page.getByRole('region', { name: /^行动项/ })
    await expect(actionsPanel.locator('.record-count')).toHaveText('3')
    const newRow = actionsPanel.getByRole('listitem').filter({ hasText: promotedTitle }).filter({ hasText: '无截止时间' })
    await expect(newRow).toHaveCount(1)
    await newRow.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(newRow)

    // 提升不改写正文：源文逐字不变，预览中的勾选状态仍是原样。
    await expect(source).toHaveValue(sourceMarkdown)
    const preview = page.getByRole('region', { name: '正文编辑' }).locator('[data-render-contract]')
    await expect(preview.getByRole('checkbox', { name: '已完成' })).toBeChecked()
    await expect(preview.getByRole('checkbox', { name: '未完成' })).not.toBeChecked()
    await expectNoDocumentOverflow(page)

    expect(api.requestCount('POST', ACTIONS_PATH)).toBe(1)
    expect(api.requestCount('GET', ACTIONS_LIST_PATH)).toBe(3)
    expect(creates).toHaveLength(1)
    expect(creates[0]?.key).toMatch(/\S/u)
    expect(creates[0]?.body).toEqual({
      title: promotedTitle,
      details: promotedTitle,
      assignee_id: sessionUserId,
      due_at: null,
      subject_revision_id: detail.current_revision_id,
    })
  })
}
