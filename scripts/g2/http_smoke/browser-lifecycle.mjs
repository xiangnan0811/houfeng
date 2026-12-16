// Client lifecycle cases for the isolated C88 browser acceptance (browser.mjs), M1 client clause:
//   auth  an ended server session yields genuine Center 401s; the unsynced draft and the user's
//         generation survive the sign-in gate and come back after the same user signs in again.
//   ttl   startup expiry: the app's own draft writes are stamped through Playwright's browser
//         Date clock (old at T-25h, fresh at T-2h); a startup at T keeps the fresh buffer and
//         deletes only the expired one. No IndexedDB value is written by this module.
//   enum  for a second user, an inaccessible record and a nonexistent record are identical
//         through record reads, authenticated reconcile with the page's own browser identity,
//         and the record UI.
// Every context comes from browser.mjs newContext() (logged out, asset observers attached).
// Only autosave draft mutations are failed at the page transport so IndexedDB stays the only
// copy. Passwords, cookies, browser IDs and draft bodies never leave process memory.
import { createHash, randomBytes } from 'node:crypto'

const DB_NAME = 'houfeng-record-drafts' // draftBuffer.ts
const CLEANUP_PATH = '/api/records/client-cleanup'
const RECONCILE_PATH = '/api/records/client-cleanup/reconcile'
const DRAFTS_PATH = '/api/record-drafts'
const AUTOSAVE_MS = 2000 // useRecordDraft.ts
const STEP_MS = 30_000
const HOUR_MS = 3600_000
const RECORD_ID = /^(?:rec_[a-z0-9]{1,64}|rec2_[0-9a-f]{32})$/
const USER_ID = /^usr_[a-z0-9]{1,64}$/

const sha256 = (value) => createHash('sha256').update(value, 'utf8').digest('hex')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const diag = (step) => { process.stderr.write(`lifecycle: ${step}\n`) }
function canonical(value) {
  if (Array.isArray(value)) return `[${value.map(canonical).join(',')}]`
  if (value && typeof value === 'object') return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${canonical(value[key])}`).join(',')}}`
  return JSON.stringify(value ?? null)
}

async function api(page, method, path, body, headers = {}) {
  return page.evaluate(async ({ method, path, body, headers }) => {
    const init = { method, credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json', ...headers } }
    if (body !== null) {
      init.headers['Content-Type'] = 'application/json'
      init.body = JSON.stringify(body)
    }
    const response = await fetch(path, init)
    const text = await response.text()
    let json = null
    try { json = text ? JSON.parse(text) : null } catch { json = null }
    return { status: response.status, json, text }
  }, { method, path, body: body === undefined ? null : body, headers })
}

// Read-only IndexedDB facts; never creates or upgrades the database.
async function readBuffers(page, userId) {
  return page.evaluate(async ({ dbName, userId }) => {
    const hex = async (text) => [...new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)))]
      .map((byte) => byte.toString(16).padStart(2, '0')).join('')
    if (!(await indexedDB.databases()).some((db) => db.name === dbName)) return { exists: false, generation: null, entries: {} }
    const db = await new Promise((resolve, reject) => {
      const request = indexedDB.open(dbName)
      request.onupgradeneeded = () => request.transaction?.abort()
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
    try {
      const stores = [...db.objectStoreNames]
      if (!stores.includes('unsynced') || !stores.includes('cleanup')) return { exists: true, generation: null, entries: {} }
      const tx = db.transaction(['unsynced', 'cleanup'], 'readonly')
      const done = (request) => new Promise((resolve, reject) => { request.onsuccess = () => resolve(request.result); request.onerror = () => reject(request.error) })
      const [values, generation] = await Promise.all([
        done(tx.objectStore('unsynced').getAll()),
        done(tx.objectStore('cleanup').get(JSON.stringify(['generation', userId]))),
      ])
      const entries = {}
      for (const value of values) {
        if (value.userId !== userId) continue
        entries[value.key] = {
          updatedAt: value.updatedAt, recordId: value.recordId ?? null,
          bodySha256: typeof value.payload?.body_markdown === 'string' ? await hex(value.payload.body_markdown) : null,
          contentSha256: await hex(JSON.stringify({ key: value.key, userId: value.userId, payload: value.payload })),
          publication: Boolean(value.publication), evidenceReservation: Boolean(value.evidenceReservation),
        }
      }
      return { exists: true, generation: typeof generation?.generation === 'string' ? generation.generation : null, entries }
    } finally {
      db.close()
    }
  }, { dbName: DB_NAME, userId })
}

export async function verifyBrowserLifecycle({ base, username, password, actorId, check, newContext }) {
  const origin = new URL(base).origin
  const token = randomBytes(5).toString('hex')
  const ok = (condition, label) => check(Boolean(condition), `lifecycle-${label}`)
  async function waitFor(label, predicate, timeoutMs = STEP_MS, intervalMs = 250) {
    const deadline = Date.now() + timeoutMs
    for (;;) {
      let value
      try { value = await predicate() } catch { value = undefined }
      if (value) {
        ok(true, label)
        return value
      }
      if (Date.now() > deadline) ok(false, label)
      await sleep(intervalMs)
    }
  }
  // Playwright waits that fail report an actionable lifecycle label instead of a bare timeout.
  async function expectVisible(locator, label, timeout = STEP_MS) {
    ok(await locator.waitFor({ state: 'visible', timeout }).then(() => true, () => false), label)
  }
  async function expectPath(page, predicate, label, timeout = STEP_MS) {
    ok(await page.waitForURL((url) => predicate(url.pathname), { timeout }).then(() => true, () => false), label)
  }
  const sourceEditor = (page) => page.getByLabel('Markdown 源文', { exact: true })
  const loginForm = (page) => page.locator('form.login-page__card')

  function instrument(page) {
    const doc = { pageErrors: 0, unauthorized: 0, draftAborts: 0, browserIds: [] }
    page.on('pageerror', () => { doc.pageErrors += 1 })
    page.on('dialog', (dialog) => { void (dialog.type() === 'beforeunload' ? dialog.accept() : dialog.dismiss()).catch(() => undefined) })
    page.on('response', (response) => {
      let url
      try { url = new URL(response.url()) } catch { return }
      if (url.origin === origin && url.pathname.startsWith('/api/') && response.status() === 401) {
        doc.unauthorized += 1
      }
    })
    page.on('websocket', (ws) => {
      const url = new URL(ws.url())
      if (url.pathname === CLEANUP_PATH) doc.browserIds.push(url.searchParams.get('browser_id') ?? '')
    })
    return doc
  }
  // Only autosave draft mutations fail locally; reads and every other request stay real.
  async function failDraftMutations(page, doc) {
    await page.route(`${origin}${DRAFTS_PATH}**`, async (route) => {
      if (route.request().method() === 'GET') {
        await route.continue()
        return
      }
      doc.draftAborts += 1
      await route.abort('failed')
    })
  }
  async function closePage(page) {
    await page.waitForLoadState('networkidle', { timeout: STEP_MS }).catch(() => undefined)
    await page.close()
  }
  async function submitLogin(page, user, secret, expectedUserId, label) {
    await page.locator('#login-username').fill(user)
    await page.locator('#login-password').fill(secret)
    const response = page.waitForResponse((item) => item.request().method() === 'POST' && new URL(item.url()).pathname === '/api/auth/login')
    await loginForm(page).locator('button[type="submit"]').click()
    ok((await response).status() === 200, `${label}-login-200`)
    await expectPath(page, (path) => path !== '/login', `${label}-left-login-page`)
    await expectVisible(page.locator('#main-content'), `${label}-app-shell-visible`)
    const me = await api(page, 'GET', '/api/auth/me')
    ok(me.status === 200 && me.json?.user_id === expectedUserId && me.json?.runtime_capabilities?.records === true, `${label}-exact-user`)
  }
  async function login(page, user, secret, next, expectedUserId, label) {
    await page.goto(`${origin}/login?next=${encodeURIComponent(next)}`)
    await submitLogin(page, user, secret, expectedUserId, label)
  }
  // A buffer is settled once the failed autosave has rewritten it and two reads agree.
  async function settledBuffer(page, doc, label, key, body) {
    const bodySha = sha256(body)
    await waitFor(`${label}-autosave-failed-locally`, () => doc.draftAborts > 0, AUTOSAVE_MS + STEP_MS)
    let previous = null
    return waitFor(`${label}-buffer-settled`, async () => {
      const state = await readBuffers(page, actorId)
      const entry = state.entries[key]
      const settled = entry?.bodySha256 === bodySha && previous !== null && previous.updatedAt === entry.updatedAt
        && previous.contentSha256 === entry.contentSha256
      previous = entry ?? null
      return settled ? { state, entry } : null
    }, STEP_MS, 1000)
  }
  const draftPayload = (title, body, visibility, vpsId) => ({
    title, body_markdown: body, markdown_dialect_version: 1, record_type: 'note', business_status: '', impact_level: 'low', visibility,
    subjects: [{ registry_version: 1, kind: 'vps', role: 'affected', source_id: vpsId, primary: true }],
    tags: [], owner_id: actorId, participant_ids: [], attachment_ids: [], save_reason: '',
  })
  async function createRecord(page, label, payload) {
    const draft = await api(page, 'POST', DRAFTS_PATH, { payload })
    ok(draft.status === 201 && typeof draft.json?.draft_id === 'string' && typeof draft.json?.etag === 'string', `${label}-draft-created`)
    const created = await api(page, 'POST', '/api/records', { draft_id: draft.json.draft_id, draft_etag: draft.json.etag },
      { 'Idempotency-Key': `p64-life-${label}-${randomBytes(12).toString('hex')}` })
    ok(created.status === 201 && RECORD_ID.test(created.json?.record_id ?? ''), `${label}-record-created`)
    return created.json.record_id
  }

  // ---- setup as the actor: subject, plain record P, restricted record R, second user V ----
  diag('setup')
  const ttl = await newContext()
  const setup = await ttl.newPage()
  const setupDoc = instrument(setup)
  await login(setup, username, password, '/records', actorId, 'setup')
  const vps = await api(setup, 'POST', '/api/vps', { display_name: `P64 lifecycle ${token}`, lifecycle_status: 'active' })
  const vpsId = typeof vps.json?.vps_id === 'string' ? vps.json.vps_id : ''
  ok(vps.status === 201 && /^[A-Za-z0-9_-]{1,128}$/.test(vpsId), 'synthetic-vps-created')
  const project = { kind: 'project', allowed_roles: [], allowed_group_ids: [] }
  const recordP = await createRecord(setup, 'plain', draftPayload(`P64 lifecycle P ${token}`, `# P64 lifecycle P ${token}\n`, project, vpsId))
  const group = await api(setup, 'POST', '/api/admin/record-access-groups', { display_name: `P64 owner only ${token}` })
  ok(group.status === 201 && group.json?.group_id, 'owner-group-created')
  const member = await api(setup, 'PUT', `/api/admin/record-access-groups/${encodeURIComponent(group.json.group_id)}/members/${encodeURIComponent(actorId)}`, {})
  ok(member.status === 204, 'owner-group-membership-established')
  const restrictedTitle = `P64 lifecycle hidden ${token}`
  const recordR = await createRecord(setup, 'restricted', draftPayload(restrictedTitle, `# ${restrictedTitle}\n`,
    { kind: 'restricted', allowed_roles: [], allowed_group_ids: [group.json.group_id] }, vpsId))
  const ownerRead = await api(setup, 'GET', `/api/records/${recordR}`)
  ok(ownerRead.status === 200 && ownerRead.json?.record_id === recordR && ownerRead.json?.current?.visibility?.kind === 'restricted',
    'restricted-record-readable-by-owner')
  const otherName = `p64-life-${token}`
  const otherSecret = randomBytes(18).toString('base64url')
  const other = await api(setup, 'POST', '/api/admin/users', { username: otherName, password: otherSecret, display_name: 'P64 lifecycle user' })
  ok(other.status === 201 && USER_ID.test(other.json?.user_id ?? '') && other.json.user_id !== actorId, 'second-user-created')
  const otherId = other.json.user_id
  ok(setupDoc.pageErrors === 0, 'setup-no-page-errors')
  await closePage(setup)

  // ---- ttl: original app writes under a controlled browser Date clock ----
  diag('ttl')
  const realNow = Math.floor(Date.now() / 1000) * 1000
  const oldAt = realNow - 25 * HOUR_MS
  const freshAt = realNow - 2 * HOUR_MS
  const startupAt = realNow
  const newKey = `${actorId}:new`
  const freshKey = `${actorId}:${recordP}`
  const oldBody = `# P64 lifecycle old ${token}\n\nwritten 25 hours before startup`
  const freshBody = `# P64 lifecycle fresh ${token}\n\nwritten 2 hours before startup`

  await ttl.clock.setFixedTime(oldAt)
  const oldPage = await ttl.newPage()
  const oldDoc = instrument(oldPage)
  await failDraftMutations(oldPage, oldDoc)
  await oldPage.goto(`${origin}/records/new`)
  await expectVisible(sourceEditor(oldPage), 'ttl-old-editor-visible')
  ok(await oldPage.evaluate(() => Date.now()) === oldAt, 'ttl-browser-clock-old')
  await sourceEditor(oldPage).fill(oldBody)
  const oldWrite = await settledBuffer(oldPage, oldDoc, 'ttl-old', newKey, oldBody)
  ok(oldWrite.entry.updatedAt === oldAt && !oldWrite.entry.publication && !oldWrite.entry.evidenceReservation, 'ttl-old-app-write-stamped-old')
  ok(oldDoc.pageErrors === 0, 'ttl-old-no-page-errors')
  await closePage(oldPage)

  await ttl.clock.setFixedTime(freshAt)
  const freshPage = await ttl.newPage()
  const freshDoc = instrument(freshPage)
  await failDraftMutations(freshPage, freshDoc)
  await freshPage.goto(`${origin}/records/${recordP}/edit`)
  await expectVisible(sourceEditor(freshPage), 'ttl-fresh-editor-visible')
  await waitFor('ttl-fresh-editor-loaded', async () => (await sourceEditor(freshPage).inputValue()).includes(`P64 lifecycle P ${token}`))
  ok(await freshPage.evaluate(() => Date.now()) === freshAt, 'ttl-browser-clock-fresh')
  await sourceEditor(freshPage).fill(freshBody)
  const freshWrite = await settledBuffer(freshPage, freshDoc, 'ttl-fresh', freshKey, freshBody)
  ok(freshWrite.entry.updatedAt === freshAt && freshWrite.entry.recordId === recordP && !freshWrite.entry.publication
    && !freshWrite.entry.evidenceReservation, 'ttl-fresh-app-write-stamped-fresh')
  // This editor's own mount ran initialize at 23 hours: the old buffer is not yet expired.
  const beforeStartup = freshWrite.state.entries[newKey]
  ok(beforeStartup?.updatedAt === oldAt && beforeStartup.bodySha256 === sha256(oldBody), 'ttl-old-kept-under-24h')
  const generationBefore = freshWrite.state.generation ?? '0'
  ok(freshDoc.pageErrors === 0, 'ttl-fresh-no-page-errors')
  await closePage(freshPage)

  await ttl.clock.setFixedTime(startupAt)
  const startPage = await ttl.newPage()
  const startDoc = instrument(startPage)
  await failDraftMutations(startPage, startDoc)
  await startPage.goto(`${origin}/records`)
  await expectVisible(startPage.locator('#main-content'), 'ttl-startup-app-shell-visible')
  ok(await startPage.evaluate(() => Date.now()) === startupAt, 'ttl-browser-clock-startup')
  const afterStartup = await waitFor('ttl-startup-expired-old-buffer', async () => {
    const state = await readBuffers(startPage, actorId)
    return state.entries[newKey] === undefined ? state : null
  })
  const kept = afterStartup.entries[freshKey]
  ok(kept?.updatedAt === freshAt && kept.contentSha256 === freshWrite.entry.contentSha256 && Object.keys(afterStartup.entries).length === 1
    && (afterStartup.generation ?? '0') === generationBefore, 'ttl-startup-kept-fresh-buffer-same-generation')
  await startPage.goto(`${origin}/records/${recordP}/edit`)
  await waitFor('ttl-fresh-recovered-in-editor', async () => await sourceEditor(startPage).inputValue() === freshBody)
  await startPage.goto(`${origin}/records/new`)
  await expectVisible(sourceEditor(startPage), 'ttl-startup-new-editor-visible')
  await sleep(AUTOSAVE_MS)
  ok(!(await sourceEditor(startPage).inputValue()).includes(`P64 lifecycle old ${token}`), 'ttl-expired-draft-not-restored')
  ok(startDoc.pageErrors === 0, 'ttl-startup-no-page-errors')
  await closePage(startPage)
  await ttl.close()

  // ---- auth: ended server session -> genuine 401; draft kept; same user signs in again ----
  diag('auth')
  const authContext = await newContext()
  const authPage = await authContext.newPage()
  const authDoc = instrument(authPage)
  await failDraftMutations(authPage, authDoc)
  await login(authPage, username, password, '/records/new', actorId, 'auth')
  const unauthorizedAtLogin = authDoc.unauthorized
  const authBody = `# P64 lifecycle auth ${token}\n\nunsynced across an ended session`
  await expectVisible(sourceEditor(authPage), 'auth-editor-visible')
  await sourceEditor(authPage).fill(authBody)
  const authBefore = await settledBuffer(authPage, authDoc, 'auth', newKey, authBody)
  const authGeneration = authBefore.state.generation ?? '0'
  // The dashboard may receive a 401 before the logout response reaches this driver.
  const unauthorizedBeforeLogout = authDoc.unauthorized
  ok(unauthorizedBeforeLogout === unauthorizedAtLogin, 'auth-signed-in-without-401')
  const ended = await authContext.request.post(`${origin}/api/auth/logout`, { headers: { Origin: origin } })
  ok(ended.status() === 204, 'auth-server-session-ended')
  const signedOut = await authContext.request.get(`${origin}/api/auth/me`)
  ok(signedOut.status() === 401, 'auth-ended-session-refused')
  const recordsLink = authPage.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '运维记录', exact: true })
  await recordsLink.click({ timeout: 5000 }).catch(() => undefined) // a background 401 may unmount the shell first
  await expectPath(authPage, (path) => path === '/login', 'auth-401-reached-login-route')
  await expectVisible(loginForm(authPage), 'auth-401-login-form-visible')
  ok(authDoc.unauthorized > unauthorizedBeforeLogout && await authPage.locator('#main-content').count() === 0
    && await authPage.locator('#login-error').count() === 0, 'auth-genuine-401-sign-in-gate')
  await sleep(AUTOSAVE_MS) // an editor unmount may rewrite the same payload
  const after401 = await readBuffers(authPage, actorId)
  ok(after401.entries[newKey]?.contentSha256 === authBefore.entry.contentSha256 && (after401.generation ?? '0') === authGeneration,
    'auth-401-kept-draft-and-generation')
  await submitLogin(authPage, username, password, actorId, 'auth-relogin')
  await authPage.goto(`${origin}/records/new`)
  await waitFor('auth-draft-recovered-in-editor', async () => await sourceEditor(authPage).inputValue() === authBody)
  const recovered = await readBuffers(authPage, actorId)
  ok(recovered.entries[newKey]?.bodySha256 === sha256(authBody) && (recovered.generation ?? '0') === authGeneration, 'auth-relogin-same-buffer-generation')
  ok(authDoc.pageErrors === 0, 'auth-no-page-errors')
  await closePage(authPage)
  await authContext.close()

  // ---- enum: inaccessible R vs nonexistent N for the second user ----
  diag('enum')
  const enumContext = await newContext()
  const enumPage = await enumContext.newPage()
  const enumDoc = instrument(enumPage)
  await login(enumPage, otherName, otherSecret, '/records', otherId, 'enum')
  const browserId = await waitFor('enum-own-browser-identity', () => enumDoc.browserIds.find((id) => id !== ''))
  let recordN = ''
  do recordN = `rec2_0${randomBytes(16).toString('hex').slice(1)}`
  while (recordN === recordR || recordN === recordP)
  const normalize = (text, id) => text.split(id).join('<record>')
  const readR = await api(enumPage, 'GET', `/api/records/${recordR}`)
  const readN = await api(enumPage, 'GET', `/api/records/${recordN}`)
  ok(readR.status === 404 && readN.status === 404, `enum-not-found-${readR.status}-${readN.status}`)
  ok(normalize(readR.text, recordR) === normalize(readN.text, recordN) && !readR.text.includes(restrictedTitle),
    'enum-read-inaccessible-equals-nonexistent')
  const reconcile = (ids) => api(enumPage, 'POST', RECONCILE_PATH, { browser_id: browserId, record_ids: ids })
  const reconcileR = await reconcile([recordR])
  const reconcileN = await reconcile([recordN])
  const shape = (result, id) => canonical({ status: result.status, json: JSON.parse(normalize(JSON.stringify(result.json), id)) })
  // Go encodes an empty result list as null or []; both mean no entries.
  const lists = (json) => ({ allowed: json?.allowed ?? [], pending: json?.pending ?? [], invalidate: json?.invalidate ?? [] })
  ok(reconcileR.status === 200 && canonical(lists(reconcileR.json)) === canonical({ allowed: [], pending: [], invalidate: [recordR] })
    && shape(reconcileR, recordR) === shape(reconcileN, recordN), 'enum-reconcile-inaccessible-equals-nonexistent')
  const both = await reconcile([recordR, recordN].sort())
  const bothLists = lists(both.json)
  ok(both.status === 200 && bothLists.allowed.length === 0 && bothLists.pending.length === 0
    && canonical([...bothLists.invalidate].sort()) === canonical([recordR, recordN].sort()), 'enum-reconcile-batch-invalidates-both')
  const uiState = async (id, label) => {
    await enumPage.goto(`${origin}/records/${id}`)
    await expectVisible(enumPage.getByRole('heading', { name: /^(记录访问已撤销|记录不存在)$/ }), `enum-ui-${label}-closed`)
    await enumPage.waitForLoadState('networkidle', { timeout: STEP_MS })
    const panel = enumPage.locator('#main-content .page-state--empty')
    const title = await panel.getByRole('heading').innerText()
    const description = await panel.locator('.page-state__description').innerText()
    return { title, description, text: normalize(await enumPage.locator('#main-content').innerText(), id) }
  }
  const uiN = await uiState(recordN, 'nonexistent')
  const uiR = await uiState(recordR, 'inaccessible')
  ok(uiR.title === uiN.title, 'enum-ui-same-heading')
  ok(uiR.description === uiN.description, 'enum-ui-same-description')
  ok(uiR.text === uiN.text && !uiR.text.includes(restrictedTitle), 'enum-ui-inaccessible-equals-nonexistent')
  ok(enumDoc.pageErrors === 0, 'enum-no-page-errors')
  await closePage(enumPage)
  await enumContext.close()

  // The owner's record is untouched by the second user's probes.
  const ownerContext = await newContext()
  const ownerPage = await ownerContext.newPage()
  await login(ownerPage, username, password, '/records', actorId, 'owner')
  const ownerAfter = await api(ownerPage, 'GET', `/api/records/${recordR}`)
  ok(ownerAfter.status === 200 && ownerAfter.json?.current_revision_id === ownerRead.json.current_revision_id
    && ownerAfter.json?.lock_version === ownerRead.json.lock_version, 'enum-owner-record-unchanged')
  await closePage(ownerPage)
  await ownerContext.close()
  diag('done')
}
