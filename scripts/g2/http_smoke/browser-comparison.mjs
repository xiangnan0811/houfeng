// Comparison lineage scenario for the isolated C90 browser acceptance (browser.mjs).
//
// prepareComparison runs in an authenticated Playwright BrowserContext of the real
// Center. Using only the product UI and its same-origin APIs it builds:
//   A  ordinary active record (UI birth, no attachments). rev2 is published through a
//      real draft + revision POST carrying the signed intent of "A rev1 vs C rev1", so A
//      owns one authenticated comparison.result. A forged intent is refused first.
//   C  unrelated plain record (UI birth), preserved by the purge.
//   N  ordinary successful comparison save of C rev1 vs D rev1 (independent of A).
//   B  comparison save of A rev1 vs A rev2 through the workbench: one new result plus one
//      authenticated copy of A's result (distinct snapshot, copy lineage). The first
//      committed reply is dropped at the browser transport after its body proves the
//      commit; the UI's manual retry replays the same bytes and key (replayed=true).
// Before returning it leaves two workbench pages open in the same context:
//   workbench  the saved B view (A is a source)            -> must close on cleanup
//   stale      an uncommitted A-dependent save held at CDP request stage -> must never publish
// afterPurge(result) verifies closure, stale refusal after purge and the preserved B.
//
// No credential, cookie, intent token, idempotency key or request body is printed or
// returned; stderr carries step names only.
import { createHash, randomBytes } from 'node:crypto'

const RECORD_ID = /^rec2_[0-9a-f]{32}$/
const REVISION_ID = /^rrv_[a-z0-9]{1,64}$/
const SNAPSHOT_ID = /^evs_[a-z0-9]{1,64}$/
const ALLOCATION_ID = /^rqa_[0-9a-f]{32}$/
const HEX64 = /^[0-9a-f]{64}$/
const ENVELOPE_PREFIX = 'houfeng.comparison-save/'
const STEP_MS = 30_000
const SAVE_MS = 60_000
const CLOSURE_MS = 120_000
const REFUSAL_STATUSES = new Set([403, 404, 409, 410, 422])

const sha256 = (value) => createHash('sha256').update(value).digest('hex')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const diag = (step) => { process.stderr.write(`comparison: ${step}\n`) }
const pick = (object, keys) => Object.fromEntries(keys.map((key) => [key, object?.[key] ?? null]))
function canonical(value) {
  if (Array.isArray(value)) return value.map(canonical)
  if (value && typeof value === 'object') return Object.fromEntries(Object.keys(value).sort().map((key) => [key, canonical(value[key])]))
  return value
}
const same = (left, right) => JSON.stringify(canonical(left)) === JSON.stringify(canonical(right))
const created = (response) => response.status === 200 || response.status === 201

function headerValue(headers, name) {
  const found = Object.entries(headers ?? {}).find(([key]) => key.toLowerCase() === name.toLowerCase())
  return found ? String(found[1]) : ''
}
function postDataOf(request) {
  if (typeof request.postData === 'string') return request.postData
  return Buffer.concat((request.postDataEntries ?? []).map((entry) => Buffer.from(entry.bytes ?? '', 'base64'))).toString('utf8')
}
function saveRequestFacts(request, recordsURL) {
  const body = postDataOf(request)
  let parsed = null
  try { parsed = JSON.parse(body) } catch { parsed = null }
  const key = headerValue(request.headers, 'Idempotency-Key')
  return {
    urlExact: request.url === recordsURL, keySha256: key ? sha256(key) : null, bodySha256: sha256(body),
    recordId: parsed?.record_id ?? null, allocationId: parsed?.allocation?.allocation_id ?? null,
    draftId: parsed?.draft_id ?? null, draftEtagSha256: typeof parsed?.draft_etag === 'string' ? sha256(parsed.draft_etag) : null,
    intentSha256: typeof parsed?.comparison_intent === 'string' && parsed.comparison_intent ? sha256(parsed.comparison_intent) : null,
    hasEvidenceItems: Object.prototype.hasOwnProperty.call(parsed ?? {}, 'evidence_items'),
  }
}

// Mirrors web/src/pages/records/recordPayload.ts payloadFromRevision.
function payloadFromRevision(revision, overrides) {
  return {
    title: revision.title,
    body_markdown: revision.body_markdown,
    markdown_dialect_version: 1,
    record_type: revision.record_type,
    business_status: revision.business_status ?? '',
    impact_level: revision.impact_level,
    occurred_at: revision.occurred_at ?? null,
    completed_at: revision.completed_at ?? null,
    visibility: pick(revision.visibility, ['kind', 'allowed_roles', 'allowed_group_ids']),
    subjects: revision.subjects.map((subject) => pick(subject, ['registry_version', 'kind', 'role', 'source_id', 'primary'])),
    tags: [...revision.tags],
    attachment_ids: [...revision.attachment_ids],
    owner_id: revision.owner_id ?? '',
    participant_ids: (revision.participants ?? []).map((participant) => participant.participant_id),
    follow_up_at: revision.follow_up_at ?? null,
    template: revision.template ?? null,
    save_reason: '',
    ...overrides,
  }
}

function defaultWindow() {
  const date = new Date()
  const aligned = Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate(), date.getUTCHours(), date.getUTCMinutes())
  const at = (ms) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z')
  return { from: at(aligned - 24 * 3600 * 1000), to: at(aligned) }
}
// comparison-url/v1 in canonical key order (comparisonQueryState.ts canonicalComparisonURLState).
function compareHref(items, window) {
  const value = { version: 'comparison-url/v1', mode: 'fixed', items, baseline: 0, alignment: 'actual_coverage', requested_from: window.from, requested_to: window.to }
  return `/records/compare?state=${Buffer.from(JSON.stringify(value), 'utf8').toString('base64url')}`
}
// Flip the first MAC character: still well-formed base64url, never the issued signature.
function forgeIntent(token) {
  const parts = token.split('.')
  const mac = parts[3] ?? ''
  parts[3] = `${mac[0] === 'A' ? 'B' : 'A'}${mac.slice(1)}`
  return parts.join('.')
}

// Ordinary authenticated same-origin call from one of this module's pages.
async function api(page, method, path, body, headers = {}) {
  return page.evaluate(async ({ method, path, body, headers }) => {
    const init = { method, credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json', ...headers } }
    if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json'
      init.body = typeof body === 'string' ? body : JSON.stringify(body)
    }
    const response = await fetch(path, init)
    const text = await response.text()
    let json = null
    try { json = JSON.parse(text) } catch { json = null }
    return { status: response.status, json }
  }, { method, path, body, headers })
}
const idempotencyKey = (purpose) => `p64-cmp-${purpose}-${randomBytes(12).toString('hex')}`
const errorCode = (response) => (typeof response.json?.code === 'string' && /^[a-z0-9_]{1,64}$/.test(response.json.code) ? response.json.code : null)

function instrument(page, origin, recordsURL) {
  // Chromium can abort a response after its headers arrive. Both requestfailed
  // and the body reader then finish the same request. Count it only once.
  const doc = { posts: [], evaluations: [], evalPending: new Set(), recordOutcomes: [], pageErrors: 0 }
  page.on('dialog', (dialog) => {
    void (dialog.type() === 'beforeunload' ? dialog.accept() : dialog.dismiss()).catch(() => undefined)
  })
  page.on('pageerror', () => { doc.pageErrors += 1 })
  page.on('request', (request) => {
    const url = new URL(request.url())
    if (url.origin !== origin || request.method() !== 'POST') return
    doc.posts.push({ t: Date.now(), path: url.pathname })
    if (url.pathname === '/api/evidence/comparisons') doc.evalPending.add(request)
  })
  page.on('requestfailed', (request) => {
    const url = new URL(request.url())
    if (url.origin !== origin || request.method() !== 'POST') return
    if (url.pathname === '/api/evidence/comparisons') doc.evalPending.delete(request)
    if (request.url() === recordsURL) doc.recordOutcomes.push({ t: Date.now(), status: null, failed: true })
  })
  page.on('response', (response) => {
    const url = new URL(response.url())
    if (url.origin !== origin || response.request().method() !== 'POST') return
    if (response.url() === recordsURL) doc.recordOutcomes.push({ t: Date.now(), status: response.status(), failed: false })
    if (url.pathname === '/api/evidence/comparisons') {
      const entry = { t: Date.now(), status: response.status(), json: null }
      doc.evaluations.push(entry)
      void response.json().then((json) => { entry.json = json }, () => { entry.json = {} }).finally(() => { doc.evalPending.delete(response.request()) })
    }
  })
  return doc
}
const postCount = (doc, path, since) => doc.posts.filter((entry) => entry.path === path && entry.t >= since).length
function evaluationFacts(entry) {
  const json = entry?.json ?? {}
  return {
    status: entry?.status ?? null, digest: typeof json.digest === 'string' ? json.digest : null,
    eligible: json.save_eligibility?.eligible ?? null, blockers: json.save_eligibility?.blockers ?? null,
    intentSha256: typeof json.comparison_intent?.token === 'string' ? sha256(json.comparison_intent.token) : null,
    intentExpiresAt: typeof json.comparison_intent?.expires_at === 'string' ? Date.parse(json.comparison_intent.expires_at) : NaN,
    items: (json.items ?? []).map((item) => pick(item, ['record_id', 'revision_id', 'snapshot_id', 'kind', 'revision_context', 'source_record_id', 'canonical_hash'])),
  }
}

async function readEnvelopes(page) {
  const raw = await page.evaluate((prefix) => {
    const out = []
    for (let index = 0; index < sessionStorage.length; index += 1) {
      const key = sessionStorage.key(index)
      if (!key?.startsWith(prefix)) continue
      let value = null
      try { value = JSON.parse(sessionStorage.getItem(key) ?? 'null') } catch { value = null }
      out.push({
        version: value?.version ?? null, digest: value?.digest ?? null, sourceRecordIds: value?.sourceRecordIds ?? [],
        requestRecordId: value?.request?.record_id ?? null, requestAllocationId: value?.request?.allocation?.allocation_id ?? null,
        requestIntent: value?.request?.comparison_intent ?? null, idempotencyKey: value?.idempotencyKey ?? null,
        requestDigest: value?.requestDigest ?? null, savedRecordId: value?.savedRecordId ?? null,
      })
    }
    return out
  }, ENVELOPE_PREFIX)
  return raw.map(({ idempotencyKey: key, requestIntent, ...rest }) => ({
    ...rest, idempotencyKeySha256: key ? sha256(key) : null, requestIntentSha256: requestIntent ? sha256(requestIntent) : null,
  }))
}
const envelopesFor = async (page, recordId) => (await readEnvelopes(page)).filter((entry) => entry.sourceRecordIds.includes(recordId))

// Request stage records every POST /api/records; the response stage drops the first
// committed 2xx reply only after its upstream body proves the commit.
async function dropFirstCommittedReply(page, recordsURL) {
  const cdp = await page.context().newCDPSession(page)
  const control = { requests: [], responses: [], dropArmed: true, errors: 0 }
  cdp.on('Fetch.requestPaused', (event) => {
    void (async () => {
      const responseStage = event.responseStatusCode !== undefined || event.responseErrorReason !== undefined
      if (event.request.method !== 'POST') {
        await cdp.send(responseStage ? 'Fetch.continueResponse' : 'Fetch.continueRequest', { requestId: event.requestId })
        return
      }
      if (!responseStage) {
        control.requests.push({ t: Date.now(), ...saveRequestFacts(event.request, recordsURL) })
        await cdp.send('Fetch.continueRequest', { requestId: event.requestId })
        return
      }
      const entry = { index: control.responses.length, status: event.responseStatusCode ?? null, response: null, dropped: false, settled: false }
      control.responses.push(entry)
      try {
        const { body, base64Encoded } = await cdp.send('Fetch.getResponseBody', { requestId: event.requestId })
        const parsed = JSON.parse(base64Encoded ? Buffer.from(body, 'base64').toString('utf8') : body)
        entry.response = pick(parsed, ['record_id', 'revision_id', 'revision_no', 'created', 'replayed', 'code'])
      } catch { entry.response = null }
      const committed = entry.status >= 200 && entry.status < 300 && entry.response?.created === true && RECORD_ID.test(entry.response?.record_id ?? '')
      if (control.dropArmed && committed) {
        control.dropArmed = false
        entry.dropped = true
        await cdp.send('Fetch.failRequest', { requestId: event.requestId, errorReason: 'ConnectionReset' })
      } else {
        await cdp.send('Fetch.continueResponse', { requestId: event.requestId })
      }
      entry.settled = true
    })().catch(() => { control.errors += 1 })
  })
  await cdp.send('Fetch.enable', { patterns: [{ urlPattern: recordsURL, requestStage: 'Request' }, { urlPattern: recordsURL, requestStage: 'Response' }] })
  return { cdp, control }
}

// Holds the first POST /api/records before Center admission; any later POST is a
// forbidden automatic retry and is failed locally (never forwarded) and counted.
async function holdFirstSave(page, recordsURL) {
  const cdp = await page.context().newCDPSession(page)
  const hold = { held: null, raw: null, extra: 0, errors: 0 }
  cdp.on('Fetch.requestPaused', (event) => {
    void (async () => {
      if (event.request.method === 'POST' && !hold.held) {
        hold.raw = { body: postDataOf(event.request), key: headerValue(event.request.headers, 'Idempotency-Key') }
        hold.held = { requestId: event.requestId, t: Date.now(), facts: saveRequestFacts(event.request, recordsURL) }
        return
      }
      if (event.request.method === 'POST') {
        hold.extra += 1
        await cdp.send('Fetch.failRequest', { requestId: event.requestId, errorReason: 'Aborted' })
        return
      }
      await cdp.send('Fetch.continueRequest', { requestId: event.requestId })
    })().catch(() => { hold.errors += 1 })
  })
  await cdp.send('Fetch.enable', { patterns: [{ urlPattern: recordsURL, requestStage: 'Request' }] })
  return { cdp, hold }
}

export async function prepareComparison({ context, base, actorId, check }) {
  const origin = new URL(base).origin
  const recordsURL = `${origin}/api/records`
  const token = randomBytes(5).toString('hex')
  const window = defaultWindow()
  const ok = (condition, label) => check(Boolean(condition), `comparison-${label}`)
  async function waitFor(label, predicate, timeoutMs = STEP_MS) {
    const deadline = Date.now() + timeoutMs
    for (;;) {
      let value
      try { value = await predicate() } catch { value = undefined }
      if (value) {
        ok(true, label)
        return value
      }
      if (Date.now() > deadline) ok(false, label)
      await sleep(150)
    }
  }
  const docs = []
  async function openPage() {
    const page = await context.newPage()
    const doc = instrument(page, origin, recordsURL)
    docs.push(doc)
    return { page, doc }
  }
  const getRecord = (page, recordId) => api(page, 'GET', `/api/records/${encodeURIComponent(recordId)}`)
  const getRevisions = (page, recordId) => api(page, 'GET', `/api/records/${encodeURIComponent(recordId)}/revisions`)
  const getEvidence = (page, snapshotId) => api(page, 'GET', `/api/evidence/${encodeURIComponent(snapshotId)}`)
  const evaluate = (page, items) => api(page, 'POST', '/api/evidence/comparisons', {
    items, baseline_index: 0, alignment: 'actual_coverage', requested_window: { start: window.from, end: window.to }, tolerance_seconds: 60,
  })

  // ---- session and synthetic subject ----
  diag('setup')
  const { page: setup } = await openPage()
  await setup.goto(`${origin}/records`)
  const me = await api(setup, 'GET', '/api/auth/me')
  ok(me.status === 200 && me.json?.user_id === actorId && me.json?.runtime_capabilities?.records === true
    && me.json?.runtime_capabilities?.comparison === true, 'actor-session-comparison-enabled')
  const vps = await api(setup, 'POST', '/api/vps', { display_name: `P6-4 comparison subject ${token}`, lifecycle_status: 'active' })
  ok(vps.status === 201 && typeof vps.json?.vps_id === 'string' && vps.json.vps_id !== '', 'synthetic-vps-created')
  const vpsId = vps.json.vps_id

  // Real UI birth through the subject's "新建记录" entry and the editor's publish action.
  async function bornViaUI(label, title) {
    await setup.goto(`${origin}/vps/${encodeURIComponent(vpsId)}/activity`)
    const main = setup.locator('#main-content')
    const link = main.getByRole('link', { name: '新建记录', exact: true }).first()
    await link.waitFor({ state: 'visible', timeout: STEP_MS })
    await link.click()
    await setup.waitForURL((url) => url.pathname === '/records/new', { timeout: STEP_MS })
    await main.getByPlaceholder('一句话说明这条记录', { exact: true }).fill(title)
    await setup.getByLabel('Markdown 源文', { exact: true }).fill(`# ${title}\n\nsynthetic comparison source rev1`)
    const publish = main.getByRole('button', { name: '发布修订', exact: true })
    await waitFor(`${label}-publish-enabled`, async () => (await publish.getAttribute('aria-disabled')) !== 'true' && await publish.isEnabled())
    await publish.click()
    await setup.waitForURL((url) => {
      const parts = url.pathname.split('/')
      return parts.length === 3 && parts[1] === 'records' && RECORD_ID.test(parts[2] ?? '')
    }, { timeout: SAVE_MS })
    const recordId = new URL(setup.url()).pathname.split('/')[2]
    const head = await getRecord(setup, recordId)
    const current = head.json?.current
    ok(head.status === 200 && head.json?.record_id === recordId && head.json?.lifecycle === 'active' && current?.revision_no === 1
      && current?.title === title && REVISION_ID.test(head.json?.current_revision_id ?? '') && current?.visibility?.kind === 'project'
      && (current?.evidence_snapshot_ids ?? []).length === 0 && (current?.attachment_ids ?? []).length === 0
      && (current?.subjects ?? []).some((subject) => subject.kind === 'vps' && subject.source_id === vpsId), `${label}-r1-born-via-ui`)
    return { recordId, revisionId: head.json.current_revision_id, head: head.json }
  }
  diag('births')
  const a1 = await bornViaUI('a', `P6-4 comparison A ${token}`)
  const c1 = await bornViaUI('c', `P6-4 comparison C ${token}`)
  const d1 = await bornViaUI('d', `P6-4 comparison D ${token}`)
  const recordA = a1.recordId
  const recordC = c1.recordId
  ok(new Set([recordA, recordC, d1.recordId]).size === 3, 'births-distinct')

  // ---- A rev2 owning one signed comparison.result of A rev1 vs C rev1 ----
  diag('a-rev2')
  const ac = await evaluate(setup, [{ record_id: recordA, revision_id: a1.revisionId }, { record_id: recordC, revision_id: c1.revisionId }])
  const acItems = ac.json?.items ?? []
  const acToken = ac.json?.comparison_intent?.token
  ok(ac.status === 200 && ac.json?.save_eligibility?.eligible === true && typeof acToken === 'string' && acToken.startsWith('cmp1.')
    && acToken.split('.').length === 4 && HEX64.test(ac.json?.digest ?? '') && acItems.length === 2
    && acItems[0].record_id === recordA && acItems[0].revision_id === a1.revisionId && acItems[1].record_id === recordC
    && acItems[1].revision_id === c1.revisionId && acItems.every((item) => item.revision_context === 'bound' && !item.snapshot_id),
  'a1-c1-evaluation-eligible-signed')
  const draftA2 = await api(setup, 'POST', '/api/record-drafts', {
    record_id: recordA, base_revision_id: a1.revisionId,
    payload: payloadFromRevision(a1.head.current, { body_markdown: `# P6-4 comparison A ${token}\n\nrev2 carries the signed result`, save_reason: 'P6-4 comparison A rev2' }),
  })
  ok(created(draftA2) && typeof draftA2.json?.draft_id === 'string' && typeof draftA2.json?.etag === 'string', 'a-r2-draft-created')
  const revisionBody = (intent) => ({
    draft_id: draftA2.json.draft_id, draft_etag: draftA2.json.etag, base_revision_id: a1.revisionId,
    lock_version: a1.head.lock_version, authorization_epoch: a1.head.authorization_epoch, comparison_intent: intent,
  })
  const revisionsPath = `/api/records/${encodeURIComponent(recordA)}/revisions`
  const forged = await api(setup, 'POST', revisionsPath, revisionBody(forgeIntent(acToken)), { 'Idempotency-Key': idempotencyKey('forged') })
  ok(forged.status === 422 && errorCode(forged) === 'comparison_intent_invalid', 'invalid-intent-refused-422')
  const afterForged = await getRecord(setup, recordA)
  const revisionsAfterForged = await getRevisions(setup, recordA)
  ok(afterForged.status === 200 && afterForged.json?.current_revision_id === a1.revisionId && afterForged.json?.lock_version === a1.head.lock_version
    && (afterForged.json?.current?.evidence_snapshot_ids ?? []).length === 0 && revisionsAfterForged.status === 200
    && (revisionsAfterForged.json?.items ?? []).length === 1, 'invalid-intent-no-revision-no-result')
  const published = await api(setup, 'POST', revisionsPath, revisionBody(acToken), { 'Idempotency-Key': idempotencyKey('a-r2') })
  ok(published.status === 201 && published.json?.record_id === recordA && published.json?.revision_no === 2
    && REVISION_ID.test(published.json?.revision_id ?? ''), 'a-r2-published-with-signed-intent')
  const a2 = published.json.revision_id
  const headA2 = await getRecord(setup, recordA)
  const ownIds = headA2.json?.current?.evidence_snapshot_ids ?? []
  ok(headA2.status === 200 && headA2.json?.current_revision_id === a2 && headA2.json?.lifecycle === 'active' && ownIds.length === 1
    && SNAPSHOT_ID.test(ownIds[0]) && (headA2.json?.current?.attachment_ids ?? []).length === 0, 'a-r2-owns-one-result-no-attachments')
  const ownResult = ownIds[0]
  const own = await getEvidence(setup, ownResult)
  const ownItems = own.json?.read_model?.items ?? []
  ok(own.status === 200 && own.json?.record_id === recordA && own.json?.kind === 'comparison.result' && own.json?.schema_version === 1
    && own.json?.read_model?.digest === ac.json.digest && (own.json?.read_model?.copied_snapshot_ids ?? []).length === 0 && ownItems.length === 2
    && ownItems[0].record_id === recordA && ownItems[0].revision_id === a1.revisionId && ownItems[1].record_id === recordC
    && ownItems[1].revision_id === c1.revisionId, 'a-own-result-authentic-a1-c1')

  // ---- ordinary successful save, independent of A ----
  diag('normal-save')
  // The latest settled evaluation of this view is the one whose intent a save sends.
  const settledEvaluation = (doc, since) => {
    const last = doc.evaluations.filter((item) => item.t >= since).at(-1)
    return doc.evalPending.size === 0 && last?.json && last.status === 200 && last.json.save_eligibility?.eligible === true
      && typeof last.json.comparison_intent?.token === 'string' && last
  }
  async function openWorkbench(page, doc, label, items) {
    const opened = Date.now()
    await page.goto(`${origin}${compareHref(items, window)}`)
    try {
      await waitFor(`${label}-evaluation-eligible`, () => settledEvaluation(doc, opened), SAVE_MS)
    } catch (error) {
      const last = doc.evaluations.at(-1)
      ok(false, `${label}-eval-n${doc.evaluations.length}-p${doc.evalPending.size}-s${last?.status ?? 0}-e${doc.pageErrors}`)
      throw error
    }
    const section = page.getByRole('region', { name: '结论与另存' })
    await section.waitFor({ state: 'visible', timeout: STEP_MS })
    return { section, opened }
  }
  async function fillAndSave(page, doc, view, label, title, conclusion) {
    await page.getByLabel('记录标题').fill(title)
    await page.getByLabel('人工结论').fill(conclusion)
    const button = view.section.getByRole('button', { name: '另存为记录', exact: true })
    await waitFor(`${label}-save-enabled`, () => button.isEnabled())
    const entry = await waitFor(`${label}-evaluation-settled-before-save`, () => settledEvaluation(doc, view.opened))
    const since = Date.now()
    await button.click()
    return { since, facts: evaluationFacts(entry) }
  }
  const { page: normalPage, doc: normalDoc } = await openPage()
  const normal = await openWorkbench(normalPage, normalDoc, 'normal', [
    { record_id: recordC, revision_id: c1.revisionId }, { record_id: d1.recordId, revision_id: d1.revisionId },
  ])
  const normalTitle = `P6-4 comparison N ${token}`
  const normalReply = normalPage.waitForResponse((response) => response.request().method() === 'POST' && response.url() === recordsURL, { timeout: SAVE_MS })
  const { since: normalSince, facts: normalFacts } = await fillAndSave(normalPage, normalDoc, normal, 'normal', normalTitle, `# ${normalTitle}\n\nordinary save`)
  const normalResponse = await normalReply
  const normalJSON = await normalResponse.json().catch(() => null)
  await normal.section.getByRole('status').filter({ hasText: '比较记录已保存' }).waitFor({ state: 'visible', timeout: STEP_MS })
  const recordN = normalJSON?.record_id
  ok(normalResponse.status() === 201 && normalJSON?.created === true && normalJSON?.replayed !== true && RECORD_ID.test(recordN ?? '')
    && normalJSON?.revision_no === 1 && postCount(normalDoc, '/api/records/allocations', normalSince) === 1
    && postCount(normalDoc, '/api/record-drafts', normalSince) === 1 && postCount(normalDoc, '/api/records', normalSince) === 1
    && await normal.section.getByRole('link', { name: '查看比较记录' }).getAttribute('href') === `/records/${encodeURIComponent(recordN)}`,
  'normal-save-one-publication-ui-saved')
  const viewN = await getRecord(setup, recordN)
  const nIds = viewN.json?.current?.evidence_snapshot_ids ?? []
  const nResult = nIds.length === 1 ? await getEvidence(setup, nIds[0]) : { status: 0, json: null }
  const nItems = nResult.json?.read_model?.items ?? []
  ok(viewN.status === 200 && viewN.json?.current?.title === normalTitle && viewN.json?.current_revision_id === normalJSON.revision_id
    && nResult.status === 200 && nResult.json?.record_id === recordN && nResult.json?.kind === 'comparison.result'
    && nResult.json?.read_model?.digest === normalFacts.digest && (nResult.json?.read_model?.copied_snapshot_ids ?? []).length === 0
    && nItems.length === 2 && nItems.every((item) => item.record_id !== recordA), 'normal-save-result-independent-of-a')
  ok(normalDoc.pageErrors === 0, 'normal-save-no-page-errors')
  await normalPage.close()

  // ---- B: A rev1 vs A rev2, committed reply lost, manual idempotent retry ----
  diag('b-save')
  const { page: workbench, doc: workbenchDoc } = await openPage()
  const { cdp: workbenchCdp, control } = await dropFirstCommittedReply(workbench, recordsURL)
  const bWorkbench = await openWorkbench(workbench, workbenchDoc, 'b', [
    { record_id: recordA, revision_id: a1.revisionId }, { record_id: recordA, revision_id: a2 },
  ])
  ok((await envelopesFor(workbench, recordA)).length === 0, 'b-no-prior-envelope')
  const titleB = `P6-4 comparison B ${token}`
  const conclusionB = `# ${titleB}\n\nretained across the purge of A`
  const { since: bSince, facts: bEval } = await fillAndSave(workbench, workbenchDoc, bWorkbench, 'b', titleB, conclusionB)
  ok(bEval.items.length === 2 && bEval.items[0].record_id === recordA && bEval.items[0].revision_id === a1.revisionId && !bEval.items[0].snapshot_id
    && bEval.items[1].record_id === recordA && bEval.items[1].revision_id === a2 && bEval.items[1].snapshot_id === ownResult
    && bEval.items[1].kind === 'comparison.result' && bEval.items.every((item) => item.revision_context === 'bound')
    && HEX64.test(bEval.digest ?? ''), 'b-evaluation-a1-metadata-a2-own-result')
  const lost = await waitFor('b-first-reply-settled', () => control.responses[0]?.settled && control.responses[0], SAVE_MS)
  const first = control.requests[0]
  const recordB = first?.recordId
  ok(first?.urlExact && RECORD_ID.test(recordB ?? '') && ![recordA, recordC, d1.recordId, recordN].includes(recordB)
    && ALLOCATION_ID.test(first.allocationId ?? '') && first.keySha256 && first.draftId && first.intentSha256 === bEval.intentSha256
    && !first.hasEvidenceItems, 'b-first-request-bound-to-evaluation')
  ok(lost.dropped && (lost.status === 201 || lost.status === 200) && lost.response?.created === true && lost.response?.record_id === recordB
    && lost.response?.revision_no === 1 && REVISION_ID.test(lost.response?.revision_id ?? ''), 'b-committed-reply-dropped-at-transport')
  const revisionB = lost.response.revision_id
  const retry = bWorkbench.section.getByRole('button', { name: '重试确认另存', exact: true })
  await retry.waitFor({ state: 'visible', timeout: STEP_MS })
  ok(await bWorkbench.section.getByText('上次另存的结果尚未确认', { exact: false }).count() === 1
    && await bWorkbench.section.getByRole('alert').count() === 1
    && await bWorkbench.section.getByText('比较记录已保存').count() === 0
    && await workbench.getByLabel('记录标题').isDisabled() && control.requests.length === 1, 'b-ui-unresolved-no-auto-retry')
  const lostEnvelope = await envelopesFor(workbench, recordA)
  ok(lostEnvelope.length === 1 && lostEnvelope[0].version === 2 && lostEnvelope[0].requestRecordId === recordB
    && lostEnvelope[0].requestAllocationId === first.allocationId && lostEnvelope[0].idempotencyKeySha256 === first.keySha256
    && lostEnvelope[0].requestIntentSha256 === first.intentSha256 && lostEnvelope[0].savedRecordId === null, 'b-envelope-holds-sent-request')
  const committedB = await getRecord(setup, recordB)
  ok(committedB.status === 200 && committedB.json?.current_revision_id === revisionB && committedB.json?.current?.revision_no === 1,
    'b-committed-before-retry')
  await retry.click()
  const replay = await waitFor('b-retry-reply-settled', () => control.responses[1]?.settled && control.responses[1], SAVE_MS)
  const second = control.requests[1]
  ok(second && second.bodySha256 === first.bodySha256 && second.keySha256 === first.keySha256 && second.recordId === recordB
    && second.allocationId === first.allocationId && second.draftId === first.draftId && second.draftEtagSha256 === first.draftEtagSha256
    && second.intentSha256 === first.intentSha256, 'b-retry-identical-bytes-key-allocation-draft-intent')
  ok(!replay.dropped && replay.status >= 200 && replay.status < 300 && replay.response?.record_id === recordB
    && replay.response?.revision_id === revisionB && replay.response?.replayed === true, 'b-retry-replayed-same-record-revision')
  await bWorkbench.section.getByRole('status').filter({ hasText: '比较记录已保存' }).waitFor({ state: 'visible', timeout: STEP_MS })
  ok(await bWorkbench.section.getByRole('link', { name: '查看比较记录' }).getAttribute('href') === `/records/${encodeURIComponent(recordB)}`
    && postCount(workbenchDoc, '/api/records/allocations', bSince) === 1 && postCount(workbenchDoc, '/api/record-drafts', bSince) === 1
    && postCount(workbenchDoc, '/api/records', bSince) === 2 && control.requests.length === 2 && control.responses.length === 2
    && control.errors === 0, 'b-ui-saved-one-allocation-one-draft-two-sends')
  const savedEnvelope = await envelopesFor(workbench, recordA)
  ok(savedEnvelope.length === 1 && savedEnvelope[0].savedRecordId === recordB && savedEnvelope[0].idempotencyKeySha256 === first.keySha256,
    'b-envelope-completed')
  await workbenchCdp.send('Fetch.disable')

  // ---- B lineage: one new result + one authenticated copy of A's result ----
  diag('b-lineage')
  const viewB = await getRecord(setup, recordB)
  const revisionsB = await getRevisions(setup, recordB)
  const bIds = viewB.json?.current?.evidence_snapshot_ids ?? []
  ok(viewB.status === 200 && viewB.json?.lifecycle === 'active' && viewB.json?.current_revision_id === revisionB
    && viewB.json?.current?.title === titleB && viewB.json?.current?.body_markdown === conclusionB && revisionsB.status === 200
    && (revisionsB.json?.items ?? []).length === 1 && bIds.length === 2 && bIds.every((id) => SNAPSHOT_ID.test(id)) && !bIds.includes(ownResult)
    && new Set(bIds).size === 2, 'b-exactly-one-revision-two-snapshots')
  const bEvidence = await Promise.all(bIds.map((id) => getEvidence(setup, id)))
  ok(bEvidence.every((item) => item.status === 200 && item.json?.record_id === recordB && item.json?.kind === 'comparison.result'
    && item.json?.schema_version === 1), 'b-snapshots-authentic-comparison-results')
  const newResult = bEvidence.find((item) => (item.json.read_model?.copied_snapshot_ids ?? []).length > 0)
  const copy = bEvidence.find((item) => item !== newResult)
  const copyId = copy?.json?.snapshot_id
  const newItems = newResult?.json?.read_model?.items ?? []
  ok(newResult && copy && SNAPSHOT_ID.test(copyId ?? '') && copyId !== ownResult
    && same(newResult.json.read_model.copied_snapshot_ids, [copyId]) && newResult.json.read_model.digest === bEval.digest && newItems.length === 2
    && newItems[0].record_id === recordA && newItems[0].revision_id === a1.revisionId && !newItems[0].copied_snapshot_id
    && newItems[1].record_id === recordA && newItems[1].revision_id === a2 && newItems[1].original_snapshot_id === ownResult
    && newItems[1].copied_snapshot_id === copyId, 'b-new-result-copy-lineage-from-a-result')
  ok(same(copy.json.read_model, own.json.read_model) && (copy.json.read_model?.items ?? []).some((item) => item.record_id === recordA),
    'b-copy-canonical-content-depends-on-a')
  ok(bEvidence.filter((item) => (item.json.read_model?.items ?? []).some((entry) => entry.record_id === recordA)).length === 2,
    'b-exactly-two-snapshots-depend-on-a')
  const hashes3 = await evaluate(setup, [{ snapshot_id: ownResult }, { snapshot_id: copyId }, { snapshot_id: newResult.json.snapshot_id }])
  const h3 = (hashes3.json?.items ?? []).map((item) => item.canonical_hash)
  ok(hashes3.status === 200 && h3.length === 3 && h3.every((hash) => HEX64.test(hash ?? '')) && h3[0] === h3[1] && h3[2] !== h3[0]
    && hashes3.json.items[1].snapshot_id === copyId, 'b-copy-canonical-hash-equals-a-result')

  async function bState() {
    const view = await getRecord(setup, recordB)
    const revisions = await getRevisions(setup, recordB)
    const evidence = await Promise.all([copyId, newResult.json.snapshot_id].map((id) => getEvidence(setup, id)))
    const hashes = await evaluate(setup, [{ snapshot_id: copyId }, { snapshot_id: newResult.json.snapshot_id }])
    return {
      status: [view.status, revisions.status, ...evidence.map((item) => item.status), hashes.status],
      record: pick(view.json, ['record_id', 'lifecycle', 'current_revision_id', 'created_at']),
      current: pick(view.json?.current, ['revision_id', 'revision_no', 'title', 'body_markdown', 'evidence_snapshot_ids', 'attachment_ids', 'subjects', 'visibility']),
      revisions: (revisions.json?.items ?? []).map((item) => pick(item, ['revision_id', 'revision_no', 'evidence_snapshot_ids'])),
      evidence: evidence.map((item) => pick(item.json, ['snapshot_id', 'record_id', 'kind', 'schema_version', 'captured_at', 'calculation_version', 'renderer_version', 'read_model'])),
      hashes: (hashes.json?.items ?? []).map((item) => pick(item, ['snapshot_id', 'canonical_hash'])),
    }
  }
  const bBefore = await bState()
  ok(bBefore.status.every((status) => status === 200) && bBefore.hashes.length === 2, 'b-state-captured-before-purge')
  const nBefore = pick((await getRecord(setup, recordN)).json, ['record_id', 'current_revision_id', 'lifecycle'])

  // ---- stale A-dependent save held before Center admission ----
  diag('stale-hold')
  const { page: stale, doc: staleDoc } = await openPage()
  const { cdp: staleCdp, hold } = await holdFirstSave(stale, recordsURL)
  const staleWorkbench = await openWorkbench(stale, staleDoc, 'stale', [
    { record_id: recordA, revision_id: a2 }, { record_id: recordC, revision_id: c1.revisionId },
  ])
  const { since: staleSince, facts: staleEval } = await fillAndSave(stale, staleDoc, staleWorkbench, 'stale', `P6-4 comparison stale ${token}`, 'never published')
  ok(staleEval.items.length === 2 && staleEval.items[0].snapshot_id === ownResult && staleEval.items[1].record_id === recordC
    && Number.isFinite(staleEval.intentExpiresAt), 'stale-evaluation-depends-on-a')
  const held = await waitFor('stale-save-held-before-center', () => hold.held, SAVE_MS)
  const staleTarget = held.facts.recordId
  ok(held.facts.urlExact && RECORD_ID.test(staleTarget ?? '') && ![recordA, recordB, recordC, d1.recordId, recordN].includes(staleTarget)
    && ALLOCATION_ID.test(held.facts.allocationId ?? '') && held.facts.keySha256 && held.facts.intentSha256 === staleEval.intentSha256
    && hold.raw?.body && hold.raw.key && postCount(staleDoc, '/api/records/allocations', staleSince) === 1
    && postCount(staleDoc, '/api/record-drafts', staleSince) === 1, 'stale-save-allocated-drafted-unsent')
  const staleEnvelope = await envelopesFor(stale, recordA)
  ok(staleEnvelope.length === 1 && staleEnvelope[0].requestRecordId === staleTarget && staleEnvelope[0].savedRecordId === null,
    'stale-envelope-holds-request')
  const unborn = await getRecord(setup, staleTarget)
  ok(unborn.status === 404, 'stale-target-unborn-before-purge')
  diag('ready')

  let afterPurgeCalled = false
  async function afterPurge(result) {
    ok(!afterPurgeCalled, 'after-purge-single-call')
    afterPurgeCalled = true
    ok(result?.status === 'PASS' && result?.phase === 'browser' && typeof result?.operation_id === 'string' && result.operation_id !== '',
      'purge-result-pass')
    diag('closure')
    // The saved workbench closes through its own A source guard.
    await waitFor('workbench-closed-after-cleanup', async () => await workbench.getByText('比较来源访问已撤销', { exact: false }).count() > 0, CLOSURE_MS)
    ok(await workbench.getByRole('heading', { name: '比较不可用' }).count() === 1
      && await workbench.getByRole('region', { name: '结论与另存' }).count() === 0
      && await workbench.getByRole('heading', { name: '比较结果' }).count() === 0
      && await workbench.getByRole('button', { name: '重试确认另存' }).count() === 0
      && await workbench.getByRole('link', { name: '查看比较记录' }).count() === 0, 'workbench-content-and-actions-gone')
    ok((await envelopesFor(workbench, recordA)).length === 0, 'workbench-retry-metadata-cleared')

    // The stale attempt: the browser abandons it, and its exact bytes cannot publish.
    await waitFor('stale-workbench-closed-after-cleanup', async () => await stale.getByText('比较来源访问已撤销', { exact: false }).count() > 0, CLOSURE_MS)
    ok(await stale.getByRole('region', { name: '结论与另存' }).count() === 0 && (await envelopesFor(stale, recordA)).length === 0,
      'stale-workbench-save-state-cleared')
    const releasedAt = Date.now()
    let released = false
    try {
      await staleCdp.send('Fetch.continueRequest', { requestId: held.requestId })
      released = true
    } catch { released = false }
    if (released) {
      const outcome = await waitFor('stale-released-request-settled', () => staleDoc.recordOutcomes.find((entry) => entry.t >= releasedAt))
      ok(outcome.failed || REFUSAL_STATUSES.has(outcome.status), 'stale-released-request-not-published')
    } else {
      ok(true, 'stale-request-abandoned-by-browser')
    }
    ok(Date.now() < staleEval.intentExpiresAt, 'stale-replay-within-intent-ttl')
    // Same body bytes and key as the held request (api() sends string bodies verbatim as JSON).
    const staleReplay = await api(setup, 'POST', '/api/records', hold.raw.body, { 'Idempotency-Key': hold.raw.key })
    ok(REFUSAL_STATUSES.has(staleReplay.status) && errorCode(staleReplay) !== 'comparison_intent_expired', 'stale-exact-replay-refused-after-purge')
    hold.raw = null
    const staleRoot = await getRecord(setup, staleTarget)
    ok(staleRoot.status === 404, 'stale-target-never-born')
    await staleCdp.send('Fetch.disable').catch(() => undefined)

    // A and its own result are gone; B and N are unchanged.
    diag('retained')
    const goneA = await getRecord(setup, recordA)
    const goneOwn = await getEvidence(setup, ownResult)
    ok(goneA.status === 404 && goneOwn.status === 404, 'a-and-own-result-unreadable')
    const bAfter = await bState()
    ok(bAfter.status.every((status) => status === 200) && same(bAfter, bBefore), 'b-retained-identical-with-canonical-hashes')
    const nAfter = pick((await getRecord(setup, recordN)).json, ['record_id', 'current_revision_id', 'lifecycle'])
    ok(nBefore.record_id === recordN && same(nAfter, nBefore), 'normal-save-record-retained')
    ok(hold.extra === 0 && hold.errors === 0 && postCount(staleDoc, '/api/records', releasedAt) === 0
      && postCount(workbenchDoc, '/api/records', releasedAt) === 0, 'no-automatic-comparison-retry')
    ok(docs.every((doc) => doc.pageErrors === 0), 'no-page-errors')
    diag('done')
  }

  return { recordId: recordA, retainedId: recordB, unrelatedId: recordC, afterPurge }
}
