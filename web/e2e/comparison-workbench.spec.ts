import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import type { ComparisonCandidateItem } from '../src/lib/types'

import { expect, test } from './fixtures'
import { apiRouteKey } from './fixtures/contracts'
import {
  comparisonWorkbenchHref,
  comparisonWorkbenchProfile,
  recordEvidenceRoutes,
} from './fixtures/profiles'
import {
  expectLocatorNotClipped,
  expectMinTouchTarget,
  expectNoDocumentOverflow,
} from './support/geometry'

const VIEWPORTS = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'tablet', width: 1024, height: 768 },
  { name: 'mobile', width: 390, height: 900 },
] as const

const HOST_HREF = comparisonWorkbenchHref({
  mode: 'fixed',
  items: [{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpright' }],
  baseline: 0,
  alignment: 'actual_coverage',
  tolerance_seconds: 60,
  kind: 'monitoring.host/v1',
  metric: 'cpu_usage_pct',
})

const CANDIDATE_HREF = comparisonWorkbenchHref({
  mode: 'candidate',
  subjects: [
    { kind: 'vps', id: 'vps_cmpleft' },
    { kind: 'vps', id: 'vps_cmpright' },
  ],
  kind: 'monitoring.host/v1',
  metric: 'cpu_usage_pct',
})

const METADATA_HREF = comparisonWorkbenchHref({
  mode: 'fixed',
  items: [{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpright' }],
  baseline: 0,
  alignment: 'actual_coverage',
  tolerance_seconds: 60,
  kind: 'command.audit/v1',
})

const SEED_HREF = comparisonWorkbenchHref({
  mode: 'fixed',
  items: [{ snapshot_id: 'evs_cmpleft' }],
  baseline: 0,
  alignment: 'actual_coverage',
  tolerance_seconds: 60,
  kind: 'monitoring.host/v1',
})

function controlledPromise(): { promise: Promise<void>; resolve: () => void } {
  let resolvePromise: (() => void) | undefined
  const promise = new Promise<void>((resolve) => {
    resolvePromise = resolve
  })
  return {
    promise,
    resolve: () => {
      if (!resolvePromise) throw new Error('controlled promise was not initialized')
      resolvePromise()
    },
  }
}

async function expectNoBlockingAxe(page: Page): Promise<void> {
  await page.evaluate(() => document.fonts.ready)
  const result = await new AxeBuilder({ page }).analyze()
  const blocking = result.violations
    .filter((violation) => violation.impact === 'serious' || violation.impact === 'critical')
    .map((violation) => ({
      id: violation.id,
      impact: violation.impact,
      description: violation.description,
      targets: violation.nodes.map((node) => node.target),
    }))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

for (const viewport of VIEWPORTS) {
  test(`横向比较工作台 host-partial stays operable at ${viewport.width}x${viewport.height}`, async ({
    api,
    page,
  }) => {
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    api.useProfile(comparisonWorkbenchProfile({ mode: 'host-partial' }))
    await page.goto(HOST_HREF)

    const review = page.getByRole('button', { name: '可比性检查摘要，点击展开完整审查' })
    await review.click()
    await expect(page.getByRole('region', { name: '完整可比性审查' }).getByRole('listitem').filter({ hasText: '覆盖不完整' })).toBeVisible()
    const trend = page.getByRole('img', { name: 'CPU 使用率 重叠趋势图' })
    await expect(trend).toBeVisible()
    expect(await review.evaluate((element, trendElement) => Boolean(trendElement && (element.compareDocumentPosition(trendElement) & Node.DOCUMENT_POSITION_FOLLOWING)), await trend.elementHandle())).toBe(true)
    // 两段单桶序列各画一个点，缺口之间不连线。
    await expect(trend.locator('polyline')).toHaveCount(2)

    const save = page.getByRole('button', { name: '另存为记录' })
    await save.scrollIntoViewIfNeeded()
    await expectLocatorNotClipped(save)
    await expectMinTouchTarget(save)
    await expectNoDocumentOverflow(page)
    await expectNoBlockingAxe(page)
  })
}

test('横向比较工作台 keeps candidate confirmation from calling compare', async ({ api, page }) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'candidates' }))
  await page.goto(CANDIDATE_HREF)

  const confirm = page.getByRole('button', { name: /^确认比较/ })
  await expect(confirm).toBeVisible()
  await expect(confirm).toBeDisabled()
  expect(api.requestCount('POST', '/api/evidence/comparison-candidates')).toBe(1)
  expect(api.requestCount('POST', '/api/evidence/comparisons')).toBe(0)

  const checks = page.getByRole('checkbox')
  await expect(checks).toHaveCount(2)
  await checks.nth(0).check()
  await checks.nth(1).check()
  await confirm.click()
  await expect(page.getByRole('button', { name: '另存为记录' })).toBeVisible()
  expect(api.requestCount('POST', '/api/evidence/comparisons')).toBe(1)
})

test('候选选择随时间窗变化重置，迟到响应不能提交旧证据', async ({ api, diagnostics, page }) => {
  const profile = comparisonWorkbenchProfile({ mode: 'candidates' })
  api.useProfile({ ...profile, ...recordEvidenceRoutes(['evs_cmpnew']) })
  diagnostics.allowRequestFailure('POST', '/api/evidence/comparison-candidates')
  const candidateResponse = profile[apiRouteKey('POST', '/api/evidence/comparison-candidates')]!.body as {
    subjects: Array<{ kind: string; id: string }>
    candidates: ComparisonCandidateItem[]
  }
  const [left, right] = candidateResponse.candidates
  if (!left || !right) throw new Error('expected two candidates')
  const middleGate = controlledPromise()
  const returnGate = controlledPromise()
  let thirdRequests = 0
  let evaluatedItems: unknown = null
  await page.route('**/api/evidence/comparison-candidates', async (route) => {
    const body = route.request().postDataJSON() as { requested_window: { start: string } }
    const hour = new Date(body.requested_window.start).getUTCHours()
    let candidates = candidateResponse.candidates
    if (hour === 1) {
      candidates = [{ ...left, snapshot_id: 'evs_middleleft' }, { ...right, snapshot_id: 'evs_middleright' }]
      await middleGate.promise
    } else if (hour === 2) {
      thirdRequests += 1
      candidates = [left, { ...right, snapshot_id: 'evs_cmpnew' }]
      if (thirdRequests > 1) await returnGate.promise
    }
    await route.fulfill({ status: 200, json: { ...candidateResponse, candidates } }).catch(() => {})
  })
  await page.route('**/api/evidence/comparisons', async (route) => {
    const body: { items: unknown } = route.request().postDataJSON()
    evaluatedItems = body.items
    await route.fulfill({ status: 200, json: profile[apiRouteKey('POST', '/api/evidence/comparisons')]!.body })
  })
  await page.goto(CANDIDATE_HREF)
  const confirm = page.getByRole('button', { name: /^确认比较/ })
  const checks = page.getByRole('checkbox')
  await expect(checks).toHaveCount(2)
  await checks.nth(0).check()
  await checks.nth(1).check()
  await expect(confirm).toBeEnabled()
  await page.getByTitle('修改时间窗口、桶宽与容差').click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('请求开始').fill('2026-07-01T09:00')
  await expect(page.getByText('正在加载候选证据…')).toBeVisible()
  await expect(confirm).toBeDisabled()
  await expect(confirm).toHaveText('确认比较 (0)')
  await dialog.getByLabel('请求开始').fill('2026-07-01T10:00')
  await expect(checks).toHaveCount(2)
  await dialog.getByRole('button', { name: '关闭' }).click()
  await expect(confirm).toHaveText('确认比较 (0)')
  await checks.nth(0).check()
  await checks.nth(1).check()
  middleGate.resolve()
  await expect(confirm).toHaveText('确认比较 (2)')
  await page.getByTitle('修改时间窗口、桶宽与容差').click()
  await dialog.getByLabel('请求开始').fill('2026-07-01T09:00')
  await dialog.getByLabel('请求开始').fill('2026-07-01T10:00')
  await expect(page.getByText('正在加载候选证据…')).toBeVisible()
  await expect(confirm).toBeDisabled()
  await expect(confirm).toHaveText('确认比较 (0)')
  returnGate.resolve()
  await expect(checks).toHaveCount(2)
  await dialog.getByRole('button', { name: '关闭' }).click()
  await checks.nth(0).check()
  await checks.nth(1).check()
  await confirm.click()
  await expect.poll(() => evaluatedItems).toEqual([{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpnew' }])
})

test('横向比较工作台 selection shell stays recoverable below two items', async ({ api, page }) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'host-partial' }))
  await page.goto(SEED_HREF)

  await expect(page.getByText('再选择一份证据即可生成对比矩阵')).toBeVisible()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '另存为记录' })).toHaveCount(0)
  expect(api.requestCount('POST', '/api/evidence/comparisons')).toBe(0)
})

test('横向比较工作台 metadata-only explains the gap and still allows save', async ({ api, page }) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'metadata-only' }))
  await page.goto(METADATA_HREF)

  await page.getByRole('button', { name: '可比性检查摘要，点击展开完整审查' }).click()
  await expect(page.getByRole('region', { name: '完整可比性审查' }).getByText('仅元数据，无数值比较')).toBeVisible()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '另存为记录' })).toBeVisible()
})

test('横向比较工作台 incompatible selection shows reasons and no invented series', async ({
  api,
  page,
}) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'incompatible' }))
  await page.goto(HOST_HREF)

  await page.getByRole('button', { name: '可比性检查摘要，点击展开完整审查' }).click()
  const review = page.getByRole('region', { name: '完整可比性审查' })
  const finding = review.getByRole('listitem')
  await expect(finding).toHaveCount(1)
  await expect(finding.locator('strong')).toBeVisible()
  await expect(finding.locator('strong')).not.toHaveText('schema_incompatible')
  await expect(finding.getByText('schema_incompatible')).toHaveCount(0)
  await expect(page.getByRole('group', { name: '证据类型' })).toHaveCount(0)
  await expect(page.getByRole('region', { name: '横向比较矩阵' }).getByRole('status')).toBeVisible()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
})

test('横向比较工作台 can cancel a long compare without keeping the late result', async ({
  api,
  diagnostics,
  page,
}) => {
  const gate = controlledPromise()
  api.useProfile(comparisonWorkbenchProfile({
    mode: 'host-partial',
    compareWaitFor: gate.promise,
  }))
  diagnostics.allowRequestFailure('POST', '/api/evidence/comparisons')
  await page.goto(HOST_HREF)

  await expect(page.getByText('正在对齐并计算差异…')).toBeVisible()
  const cancel = page.getByRole('button', { name: '取消比较' })
  await expectMinTouchTarget(cancel)
  await cancel.click()
  await expect(page.getByText(/已取消比较/)).toBeVisible()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '另存为记录' })).toHaveCount(0)
  gate.resolve()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
})

test('横向比较工作台 keyboard can select, switch kinds, save, then revoke', async ({
  api,
  page,
}) => {
  api.useProfile(comparisonWorkbenchProfile({ mode: 'candidates', includeSave: true }))
  await page.route('**/api/records/allocations', async (route) => {
    const body = route.request().postDataJSON() as { purpose: string; request_digest: string }
    await route.fulfill({ status: 201, json: {
      allocation_id: `rqa_${'1'.repeat(32)}`, reservation_id: `rba_${'2'.repeat(32)}`,
      record_id: 'rec2_00000000000000000000000000000001', purpose: body.purpose,
      request_digest: body.request_digest, generation: 0, idempotency_key: route.request().headers()['idempotency-key'],
    } })
  })
  await page.goto(CANDIDATE_HREF)

  const confirm = page.getByRole('button', { name: /^确认比较/ })
  await expect(confirm).toBeDisabled()
  const checks = page.getByRole('checkbox')
  await checks.nth(0).focus()
  await page.keyboard.press('Space')
  await checks.nth(1).focus()
  await page.keyboard.press('Space')
  await expect(confirm).toBeEnabled()
  await confirm.focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('button', { name: '另存为记录' })).toBeVisible()

  const kinds = page.getByRole('group', { name: '证据类型' })
  const probe = kinds.getByRole('button', { name: '入口探测' })
  const host = kinds.getByRole('button', { name: '主机监控' })
  await expect(host).toHaveAttribute('aria-pressed', 'true')
  await expect(kinds.getByRole('button', { name: 'monitoring.probe/v2' })).toHaveCount(0)
  await probe.focus()
  await page.keyboard.press('Enter')
  await expect(probe).toHaveAttribute('aria-pressed', 'true')
  await expect(host).toHaveAttribute('aria-pressed', 'false')

  await page.getByRole('button', { name: '另存为记录' }).click()
  await page.getByLabel('记录标题').fill('第三晚横向比较')
  await page.getByRole('textbox', { name: '人工结论' }).fill('人工结论只进修订')
  const save = page.getByRole('button', { name: '保存为记录' })
  await save.focus()
  await page.keyboard.press('Enter')
  const saved = page.getByRole('dialog', { name: '另存为记录' })
  await expect(saved.getByRole('status').filter({ hasText: '比较记录已保存' })).toBeVisible()
  await expect(saved.getByRole('link', { name: '查看比较记录' })).toHaveAttribute('href', '/records/rec2_00000000000000000000000000000001')
  await saved.getByRole('button', { name: '关闭' }).click()
  expect(api.requestCount('POST', '/api/records')).toBe(1)

  api.useProfile(comparisonWorkbenchProfile({ mode: 'revoked' }))
  await page.getByRole('button', { name: '共同重叠' }).click()
  await expect(page.getByText('比较不可用')).toBeVisible()
  await expect(page.getByText('evs_restricted')).toHaveCount(0)
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '另存为记录' })).toHaveCount(0)
})

test('横向比较工作台 390px folds conditions and scrolls only the named matrix', async ({
  api,
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 900 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  api.useProfile(comparisonWorkbenchProfile({ mode: 'host-partial' }))
  await page.goto(HOST_HREF)

  const conditions = page.getByRole('button', { name: /^条件/ })
  await conditions.click()
  await expect(page.getByLabel('请求开始')).toBeVisible()
  await page.getByRole('dialog', { name: '比较条件' }).getByRole('button', { name: '完成' }).click()
  await expect(page.getByLabel('请求开始')).toBeHidden()
  await conditions.click()
  await expect(page.getByLabel('请求开始')).toBeVisible()
  await page.getByRole('dialog', { name: '比较条件' }).getByRole('button', { name: '完成' }).click()

  const heading = page.getByRole('heading', { name: '横向比较' })
  const region = page.getByRole('region', { name: '横向比较矩阵滚动区' })
  await expect(heading).toBeVisible()
  await expect(page.getByRole('button', { name: '主机监控' })).toHaveAttribute('aria-pressed', 'true')
  await expect(region.getByRole('button', { name: 'CPU 使用率' })).toHaveAttribute('aria-expanded', 'true')
  await expect(region.getByText(/2 桶均值/)).toBeVisible()
  await expect(page.getByText(/部分覆盖/).first()).toBeVisible()
  await expect(region.getByRole('img', { name: 'CPU 使用率 重叠趋势图' })).toBeVisible()
  await expect(region).toHaveAttribute('tabindex', '0')
  await region.scrollIntoViewIfNeeded()
  const before = await region.evaluate((element) => ({
    clientWidth: element.clientWidth,
    scrollWidth: element.scrollWidth,
    scrollLeft: element.scrollLeft,
  }))
  expect(before.scrollWidth).toBeGreaterThan(before.clientWidth)
  expect(before.scrollLeft).toBe(0)
  const headingX = (await heading.boundingBox())?.x
  await region.focus()
  await page.keyboard.press('ArrowRight')
  await expect.poll(() => region.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0)
  expect((await heading.boundingBox())?.x).toBe(headingX)
  await expectNoDocumentOverflow(page)
})

const TREND_HREF = comparisonWorkbenchHref({
  mode: 'fixed',
  items: [{ snapshot_id: 'evs_cmpleft' }, { snapshot_id: 'evs_cmpright' }],
  baseline: 0,
  alignment: 'actual_coverage',
  tolerance_seconds: 60,
  kind: 'monitoring.host/v1',
  metric: 'cpu_usage_pct',
})

for (const viewport of VIEWPORTS) {
  test(`横向比较工作台 overlays every item in one bounded trend at ${viewport.width}x${viewport.height}`, async ({ api, page }) => {
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    api.useProfile(comparisonWorkbenchProfile({ mode: 'host-trend' }))
    await page.goto(TREND_HREF)

    const chart = page.getByRole('img', { name: 'CPU 使用率 重叠趋势图' })
    await expect(chart).toBeVisible()
    const matrix = page.getByRole('region', { name: '横向比较矩阵' })
    await expect(matrix.getByText('均值差 +2.00 个百分点')).toBeVisible()
    await expect(matrix.getByText('变化 1/2 桶 · 未匹配基准 0、本项 2')).toBeVisible()
    // 第 1 项一段连续序列，第 2 项被一个缺口分成两段。
    await expect(chart.locator('polyline')).toHaveCount(3)
    await expect(page.locator('.rc-trend-legend > span')).toHaveCount(2)
    const chartBox = await chart.boundingBox()
    expect(chartBox?.height ?? 0).toBeLessThanOrEqual(240)

    // 长哈希只在折叠的技术细节里。
    const hash = page.getByText('11'.repeat(32))
    await expect(hash).toBeHidden()
    await page.getByText('技术细节').click()
    await expect(hash).toBeVisible()

    const side = page.getByRole('button', { name: '添加比较对象' })
    const review = page.getByRole('button', { name: '可比性检查摘要，点击展开完整审查' })
    const sideBox = await side.boundingBox()
    const reviewBox = await review.boundingBox()
    if (!sideBox || !reviewBox) throw new Error('expected layout boxes')
    expect(reviewBox.y).toBeGreaterThan(sideBox.y)
    await expectNoDocumentOverflow(page)
  })
}

test('横向比较工作台 refused save closes the evaluation, keeps the basket, and replays the original request only after reevaluating', async ({
  api,
  diagnostics,
  page,
}) => {
  const profile = comparisonWorkbenchProfile({ mode: 'host-trend', includeSave: true })
  api.useProfile(profile)
  let allocations = 0
  await page.route('**/api/records/allocations', async (route) => {
    allocations += 1
    const body = route.request().postDataJSON() as { purpose: string; request_digest: string }
    await route.fulfill({ status: 201, json: {
      allocation_id: `rqa_${'1'.repeat(32)}`, reservation_id: `rba_${'2'.repeat(32)}`,
      record_id: 'rec2_00000000000000000000000000000001', purpose: body.purpose,
      request_digest: body.request_digest, generation: 0, idempotency_key: route.request().headers()['idempotency-key'],
    } })
  })
  // The first publication is refused as stale; any later one falls through to the profile's success.
  const publications: Array<{ idempotencyKey: string | undefined; body: string | null }> = []
  diagnostics.allowHttpError('POST', '/api/records', 422)
  await page.route('**/api/records', async (route) => {
    const request = route.request()
    if (request.method() === 'POST') {
      publications.push({ idempotencyKey: request.headers()['idempotency-key'], body: request.postData() })
    }
    if (request.method() !== 'POST' || publications.length > 1) {
      await route.fallback()
      return
    }
    await route.fulfill({ status: 422, json: { error: 'comparison intent is stale', code: 'comparison_intent_stale' } })
  })
  await page.goto(TREND_HREF)

  const chart = page.getByRole('img', { name: 'CPU 使用率 重叠趋势图' })
  const saveSection = page.getByRole('dialog', { name: '另存为记录' })
  const objectMenus = page.getByRole('button', { name: /^操作 /, includeHidden: true })
  await expect(chart).toBeVisible()
  const evaluatedHref = page.url()
  await page.getByRole('button', { name: '另存为记录' }).click()
  await saveSection.getByLabel('记录标题').fill('被拒绝后重试的比较')
  await saveSection.getByRole('button', { name: '保存为记录' }).click()
  await saveSection.getByRole('button', { name: '关闭' }).click()

  await expect(page.getByText('比较不可用')).toBeVisible()
  await expect(page.getByText(/另存未被服务端接受，比较结果已收起/)).toBeVisible()
  await expect(page.getByRole('img', { name: /重叠趋势图/ })).toHaveCount(0)
  await expect(chart).toHaveCount(0)
  await expect(saveSection).toHaveCount(0)
  await expect(page.getByRole('button', { name: '重试确认另存' })).toHaveCount(0)
  await expect(objectMenus).toHaveCount(2)
  expect(page.url()).toBe(evaluatedHref)
  expect(publications).toHaveLength(1)
  expect(publications[0]?.idempotencyKey).toBeTruthy()
  expect(publications[0]?.body).toBeTruthy()
  expect(api.requestCount('POST', '/api/evidence/comparisons')).toBe(1)

  // The reevaluation signs a different digest and intent; the retry must still send the original bytes.
  const evaluateKey = apiRouteKey('POST', '/api/evidence/comparisons')
  const evaluation = profile[evaluateKey]
  if (!evaluation) throw new Error('comparison profile has no evaluation route')
  api.useProfile({ ...profile, [evaluateKey]: { ...evaluation, body: {
    ...(evaluation.body as object),
    digest: 'ee'.repeat(32),
    comparison_intent: { token: 'cmp1.e2e.fresh.mac', key_id: 'cmp_e2e', issued_at: '2026-08-20T10:20:00Z', expires_at: '2026-08-20T10:35:00Z' },
  } } })
  await page.getByRole('button', { name: '重新比较' }).click()
  await expect(chart).toBeVisible()
  await page.getByRole('button', { name: '确认另存为记录' }).click()
  const retry = saveSection.getByRole('button', { name: '重试确认另存' })
  await expect(retry).toBeVisible()
  await expect(saveSection.getByText(/上次另存的结果尚未确认/)).toBeVisible()
  await expect(page.getByLabel('记录标题')).toHaveValue('被拒绝后重试的比较')
  await expect(page.getByLabel('记录标题')).toBeDisabled()
  await expect(objectMenus).toHaveCount(2)
  expect(api.requestCount('POST', '/api/evidence/comparisons')).toBe(2)
  // An authorized reevaluation reopens the retry but never replays the refused request by itself.
  expect(publications).toHaveLength(1)

  await retry.click()
  await expect(saveSection.getByRole('status').filter({ hasText: '比较记录已保存' })).toBeVisible()
  await expect(saveSection.getByRole('link', { name: '查看比较记录' })).toHaveAttribute('href', '/records/rec2_00000000000000000000000000000001')
  expect(publications).toHaveLength(2)
  expect(publications[1]).toEqual(publications[0])
  expect(JSON.parse(publications[1]?.body ?? '{}')).toMatchObject({ comparison_intent: 'cmp1.e2e.payload.mac' })
  expect(api.requestCount('POST', '/api/records')).toBe(1)
  expect(api.requestCount('POST', '/api/record-drafts')).toBe(1)
  expect(allocations).toBe(1)
})
