// Real Chromium acceptance for ordinary C89 client cleanup (integration-recovery.md, client clause).
//
// Run only by browser_host.py: `node browser.mjs` with cwd = the private run directory and a
// minimal environment. Private JSONL over stdin/stdout, nothing else on stdout:
//   in  (first line) {base, username, password, actor_id, dist}
//   out {action:'purge', record_id, retained_id}   in  Go browser-phase result {status:'PASS', phase:'browser', operation_id, ...}
//   out {action:'observe', record_id}              in  {targets:[{browser_id,user_id,registered_at,operation_id,cursor,epoch,acknowledged}]}
//   out {action:'complete', status:'PASS', checks:[unique labels]}, then exit 0.
// Failures write only `BROWSER_FAILURE <step[.check]> <ErrorClass>` to stderr and exit 1.
//
// Everything is the stock application served from the measured dist through the real Center:
// real login, records, WebSocket cleanup stream, BroadcastChannel and IndexedDB. Faults are
// narrow and page-scoped: CDP Fetch holds/failures of exact draft or create requests, a
// one-shot drop of one outgoing ACK (then a client close) and a temporary hold of one inbound
// cleanup frame on the real WebSocket, a one-shot native abort of the real cleanup IndexedDB
// transaction, and a deferred success callback of one real IndexedDB open. No WebSocket,
// IndexedDB, repository or consumer is replaced and no app state is written by this driver.
// Diagnostics contain step labels only. The private screenshot shows synthetic record B.
import { createHash, randomBytes } from 'node:crypto'
import { lstatSync, mkdirSync, readFileSync, statSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, isAbsolute, join } from 'node:path'
import { createInterface } from 'node:readline'

import { prepareComparison } from './browser-comparison.mjs'
import { verifyBrowserLifecycle } from './browser-lifecycle.mjs'

for (const name of ['DEBUG', 'DEBUG_FILE', 'DEBUG_COLORS', 'PWDEBUG', 'PW_DEBUG', 'PLAYWRIGHT_DEBUG', 'NODE_OPTIONS']) delete process.env[name]
process.umask(0o077)

const DB_NAME = 'houfeng-record-drafts'
const CLEANUP_PATH = '/api/records/client-cleanup'
const RECONCILE_PATH = '/api/records/client-cleanup/reconcile'
const DRAFTS_PATH = '/api/record-drafts'
const AUTOSAVE_MS = 2000 // useRecordDraft.ts AUTOSAVE_MS
const STEP_MS = 30_000
const EVENT_MS = 180_000
const RUN_DEADLINE_MS = 24 * 60_000
const ACK_FIELDS = ['cleanup_epoch', 'cursor', 'operation_id', 'record_id']
const LABEL = /^[A-Za-z0-9][A-Za-z0-9_.:/ -]{0,159}$/
const RECORD_ID = /^(?:rec_[a-z0-9]{1,64}|rec2_[0-9a-f]{32})$/
const USER_ID = /^usr_[a-z0-9]{1,64}$/
const OPERATION_ID = /^rpo_[a-z0-9]{1,64}$/
const DECIMAL = /^[1-9][0-9]{0,18}$/
const DISABLED_BODY = '{"code":"deletion_safety_unavailable","field_errors":[],"message":"deletion safety unavailable"}'

class CheckError extends Error {
  constructor(label) {
    super('check failed')
    this.name = 'CheckError'
    this.label = label
  }
}
class ProtocolError extends Error {
  constructor(label) {
    super('protocol failure')
    this.name = 'ProtocolError'
    this.label = label
  }
}

const started = Date.now()
const now = () => Date.now() - started
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const sha256 = (value) => createHash('sha256').update(value).digest('hex')
let step = 'start'
const checks = []
const seen = new Set()

/** Shared with browser-comparison.mjs: throws when false; records each label once. */
function check(condition, label) {
  if (typeof label !== 'string' || !LABEL.test(label)) throw new CheckError('invalid-check-label')
  if (!condition) throw new CheckError(label)
  if (!seen.has(label)) {
    seen.add(label)
    checks.push(label)
  }
}

async function waitFor(label, predicate, timeoutMs = STEP_MS, intervalMs = 200) {
  const deadline = Date.now() + timeoutMs
  for (;;) {
    const value = await predicate()
    if (value) return value
    if (Date.now() > deadline) throw new CheckError(`timeout-${label}`)
    await sleep(intervalMs)
  }
}

function canonical(value) {
  if (Array.isArray(value)) return `[${value.map(canonical).join(',')}]`
  if (value && typeof value === 'object') return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${canonical(value[key])}`).join(',')}}`
  return JSON.stringify(value ?? null)
}
const eventIdentity = (event) => event ? {
  version: event.version, cursor: event.cursor, operation_id: event.operation_id, record_id: event.record_id,
  cleanup_epoch: event.cleanup_epoch, scopes: Array.isArray(event.scopes) ? [...event.scopes].sort() : null,
} : null
const sameEvent = (left, right) => Boolean(left && right) && canonical(eventIdentity(left)) === canonical(eventIdentity(right))
const sameOperation = (left, right) => Boolean(left && right) && left.operation_id === right.operation_id
  && left.record_id === right.record_id && left.cleanup_epoch === right.cleanup_epoch
const ackMatches = (frame, event) => Boolean(frame?.ack && event) && frame.ackExact === true && frame.ack.cursor === event.cursor
  && frame.ack.operation_id === event.operation_id && frame.ack.record_id === event.record_id && frame.ack.cleanup_epoch === event.cleanup_epoch
const validEvent = (event, recordId) => event?.version === 1 && event.record_id === recordId && DECIMAL.test(event.cursor ?? '')
  && DECIMAL.test(event.cleanup_epoch ?? '') && OPERATION_ID.test(event.operation_id ?? '') && Array.isArray(event.scopes)
  && event.scopes.includes('markdown_draft_buffer') && event.scopes.includes('markdown_workspace')

// ---- private parent protocol --------------------------------------------------------------
const input = createInterface({ input: process.stdin, crlfDelay: Infinity })
const queuedLines = []
const lineWaiters = []
let inputClosed = false
input.on('line', (line) => {
  const waiter = lineWaiters.shift()
  if (waiter) waiter.resolve(line)
  else queuedLines.push(line)
})
input.on('close', () => {
  inputClosed = true
  for (const waiter of lineWaiters.splice(0)) waiter.reject(new ProtocolError('stdin-closed'))
})
function nextLine() {
  if (queuedLines.length) return Promise.resolve(queuedLines.shift())
  if (inputClosed) return Promise.reject(new ProtocolError('stdin-closed'))
  return new Promise((resolve, reject) => lineWaiters.push({ resolve, reject }))
}
function parseLine(line, label) {
  try {
    const value = JSON.parse(line)
    if (value && typeof value === 'object' && !Array.isArray(value)) return value
  } catch { /* classified below */ }
  throw new ProtocolError(label)
}
let exchangeChain = Promise.resolve()
function exchange(message) {
  const run = exchangeChain.then(async () => {
    process.stdout.write(`${JSON.stringify(message)}\n`)
    return parseLine(await nextLine(), `invalid-${message.action}-reply`)
  })
  exchangeChain = run.catch(() => undefined)
  return run
}
async function purge(recordId, retainedId) {
  const result = await exchange({ action: 'purge', record_id: recordId, retained_id: retainedId })
  check(result.status === 'PASS' && result.phase === 'browser' && OPERATION_ID.test(result.operation_id ?? ''),
    retainedId ? 'comparison-owner-purge-go-pass' : 'plain-record-purge-go-pass')
  return result
}
async function observe(recordId) {
  const result = await exchange({ action: 'observe', record_id: recordId })
  if (!Array.isArray(result.targets)) throw new ProtocolError('invalid-observe-reply')
  return result.targets
}

// ---- configuration ------------------------------------------------------------------------
let base = ''
let origin = ''
let username = ''
let password = ''
let actorId = ''
let distDigests = null
const token = randomBytes(6).toString('hex')

function readInitial(value) {
  const keys = Object.keys(value).sort().join(',')
  if (keys !== 'actor_id,base,dist,password,username') throw new ProtocolError('invalid-initial-keys')
  const url = new URL(value.base)
  if (url.protocol !== 'https:' || url.pathname !== '/' || url.search || url.hash || url.username || url.password) throw new ProtocolError('invalid-initial-base')
  if (typeof value.username !== 'string' || !value.username || typeof value.password !== 'string' || !value.password) throw new ProtocolError('invalid-initial-credentials')
  if (!USER_ID.test(value.actor_id ?? '')) throw new ProtocolError('invalid-initial-actor')
  if (typeof value.dist !== 'string' || !isAbsolute(value.dist)) throw new ProtocolError('invalid-initial-dist')
  base = url.origin
  origin = url.origin
  username = value.username
  password = value.password
  actorId = value.actor_id
  // run.sh records the measured build next to it: <run>/web-dist and <run>/source-manifest.json.
  const manifestPath = join(dirname(value.dist), 'source-manifest.json')
  const stat = lstatSync(manifestPath, { throwIfNoEntry: false })
  if (!stat?.isFile() || stat.isSymbolicLink()) throw new ProtocolError('invalid-source-manifest')
  let digests = null
  try { digests = JSON.parse(readFileSync(manifestPath, 'utf8'))?.browser?.dist_sha256 } catch { digests = null }
  if (!digests || typeof digests !== 'object' || Array.isArray(digests) || !/^[0-9a-f]{64}$/.test(digests['index.html'] ?? '')
    || Object.entries(digests).some(([key, digest]) => typeof key !== 'string' || !/^[0-9a-f]{64}$/.test(digest ?? ''))) {
    throw new ProtocolError('invalid-source-manifest')
  }
  distDigests = new Map(Object.entries(digests))
}

// ---- measured bundle: every served document and script equals the recorded manifest ----------
// Scripts and stylesheets are keyed by exact URL; every document is the one recorded index.html.
// A body Chromium no longer holds (a navigation or close superseded it) is accepted only when the
// same key is verified by another observed response.
const assets = { observed: new Map(), pending: [], entryScript: null }
function manifestKey(type, url) {
  if (type === 'document') return 'index.html'
  let decoded
  try { decoded = decodeURIComponent(url.pathname) } catch { return null }
  if (decoded.includes('\0') || decoded.split('/').includes('..') || !decoded.startsWith('/') || url.search) return null
  return decoded.slice(1)
}
function watchAssets(context) {
  context.on('response', (response) => {
    const request = response.request()
    let url
    try { url = new URL(response.url()) } catch { return }
    if (url.origin !== origin || request.method() !== 'GET' || url.pathname.startsWith('/api/')) return
    const type = request.resourceType()
    if (type !== 'document' && type !== 'script' && type !== 'stylesheet') return
    const id = type === 'document' ? 'document index.html' : `${type} ${url.href}`
    if (!assets.observed.has(id)) assets.observed.set(id, { type, key: manifestKey(type, url), verified: false, mismatch: false, unavailable: 0 })
    const entry = assets.observed.get(id)
    const expected = entry.key === null ? undefined : distDigests.get(entry.key)
    if (response.status() !== 200 || !expected) {
      entry.mismatch = true
      return
    }
    assets.pending.push(response.body().then((body) => {
      if (sha256(body) !== expected) {
        entry.mismatch = true
        return
      }
      entry.verified = true
      if (type === 'document' && assets.entryScript === null) {
        const match = /<script\b[^>]*\btype="module"[^>]*\bsrc="(\/assets\/[^"]+\.js)"/.exec(body.toString('utf8'))
        assets.entryScript = match ? match[1].slice(1) : ''
      }
    }, () => { entry.unavailable += 1 }))
  })
}
/** Finish every outstanding body observation; call before closing pages or contexts. */
async function settleAssets() {
  while (assets.pending.length) await Promise.all(assets.pending.splice(0))
}
function verifyAssets() {
  const entries = [...assets.observed.values()]
  const verifiedKeys = new Set(entries.filter((entry) => entry.verified && entry.type === 'script').map((entry) => entry.key))
  check(entries.every((entry) => !entry.mismatch), 'served-assets-no-digest-mismatch')
  check(entries.some((entry) => entry.type === 'document' && entry.verified) && entries.filter((entry) => entry.type === 'document').every((entry) => entry.verified),
    'served-html-equals-recorded-manifest')
  check(entries.filter((entry) => entry.type === 'script').length > 0 && entries.filter((entry) => entry.type !== 'document').every((entry) => entry.verified),
    'every-executed-script-url-equals-recorded-manifest')
  const required = (pattern) => {
    const keys = [...distDigests.keys()].filter((key) => pattern.test(key))
    return keys.length === 1 && verifiedKeys.has(keys[0])
  }
  check(typeof assets.entryScript === 'string' && distDigests.has(assets.entryScript) && verifiedKeys.has(assets.entryScript)
    && required(/^assets\/RecordComparisonPage-[A-Za-z0-9_-]+\.js$/) && required(/^assets\/RecordWorkspace-[A-Za-z0-9_-]+\.js$/)
    && required(/^assets\/recordClientCleanupConsumer-[A-Za-z0-9_-]+\.js$/), 'entry-comparison-workspace-cleanup-bundles-verified')
}

// ---- page instrumentation (raw identities stay in memory only) ---------------------------
const docs = []
async function instrument(context, page, label) {
  const doc = { label, page, sockets: [], frames: [], reconciles: [], mutations: [], handshakes: new Map(), pageErrors: 0, dialogs: 0, cdp: null }
  docs.push(doc)
  page.on('pageerror', () => { doc.pageErrors += 1 })
  page.on('dialog', (dialog) => {
    doc.dialogs += 1
    void dialog.dismiss().catch(() => undefined)
  })
  page.on('websocket', (ws) => {
    const url = new URL(ws.url())
    if (url.pathname !== CLEANUP_PATH) return
    const socket = {
      index: doc.sockets.length, t: now(), protocol: url.protocol, host: url.host,
      browserId: url.searchParams.get('browser_id') ?? '', cursor: url.searchParams.get('cursor'), closedAt: null,
    }
    doc.sockets.push(socket)
    const record = (dir, payload) => {
      let frame = null
      try { frame = JSON.parse(typeof payload === 'string' ? payload : payload.toString('utf8')) } catch { frame = null }
      const entry = { t: now(), socket: socket.index, dir, type: typeof frame?.type === 'string' ? frame.type : '<invalid>' }
      if (frame?.event) entry.event = eventIdentity(frame.event)
      if (frame?.ack && typeof frame.ack === 'object') {
        entry.ack = Object.fromEntries(ACK_FIELDS.map((key) => [key, typeof frame.ack[key] === 'string' ? frame.ack[key] : null]))
        entry.ackExact = Object.keys(frame.ack).sort().join(',') === ACK_FIELDS.join(',')
      }
      doc.frames.push(entry)
    }
    ws.on('framereceived', ({ payload }) => record('in', payload))
    ws.on('framesent', ({ payload }) => record('out', payload))
    ws.on('close', () => { socket.closedAt ??= now() })
  })
  page.on('request', (request) => {
    let url
    try { url = new URL(request.url()) } catch { return }
    if (url.origin !== origin) return
    const method = request.method()
    if (method === 'POST' && url.pathname === RECONCILE_PATH) {
      let body = null
      try { body = request.postDataJSON() } catch { body = null }
      const entry = {
        t: now(), browserId: typeof body?.browser_id === 'string' ? body.browser_id : '',
        recordIds: Array.isArray(body?.record_ids) ? body.record_ids : [],
        references: Array.isArray(body?.allocation_references) ? body.allocation_references : [],
        status: null, result: null,
      }
      doc.reconciles.push(entry)
      void request.response().then(async (response) => {
        if (!response) {
          entry.status = 0
          return
        }
        entry.result = response.ok() ? await response.json().catch(() => null) : null
        entry.status = response.status()
      }).catch(() => { entry.status = 0 })
      return
    }
    if (method !== 'GET' && url.pathname.startsWith('/api/')) doc.mutations.push({ t: now(), method, path: url.pathname })
  })
  const cdp = await context.newCDPSession(page)
  doc.cdp = cdp
  cdp.on('Network.webSocketCreated', (event) => {
    try {
      const url = new URL(event.url)
      if (url.pathname === CLEANUP_PATH) doc.handshakes.set(event.requestId, { browserId: url.searchParams.get('browser_id') ?? '', status: null })
    } catch { /* not ours */ }
  })
  cdp.on('Network.webSocketHandshakeResponseReceived', (event) => {
    const entry = doc.handshakes.get(event.requestId)
    if (entry) entry.status = event.response?.status ?? null
  })
  await cdp.send('Network.enable')
  return doc
}
const currentSocket = (doc) => doc.sockets.at(-1)
function handshakeStatus(doc, socket) {
  const previous = doc.sockets.slice(0, socket.index).filter((item) => item.browserId === socket.browserId).length
  return [...doc.handshakes.values()].filter((entry) => entry.browserId === socket.browserId)[previous]?.status ?? null
}

async function openSocket(doc, label, minimum = 1) {
  const socket = await waitFor(`${label}-socket-open`, () => doc.sockets.length >= minimum ? doc.sockets[minimum - 1] : null)
  await waitFor(`${label}-socket-handshake`, () => handshakeStatus(doc, socket) !== null)
  check(socket.protocol === 'wss:' && socket.host === new URL(origin).host && /^browser_[0-9a-f-]{36}$/.test(socket.browserId)
    && handshakeStatus(doc, socket) === 101 && socket.closedAt === null, `${label}-same-origin-wss-101`)
  return socket
}
const reconcileIncludes = (entry, recordId) => entry.recordIds.includes(recordId) || entry.references.some((reference) => reference?.record_id === recordId)
async function allowedReconcile(doc, label, recordId, socket, after = -1) {
  const entry = await waitFor(`${label}-reconcile`, () => doc.reconciles.find((item) => item.t > after && item.status !== null && reconcileIncludes(item, recordId)))
  check(entry.status === 200 && entry.browserId === socket.browserId && Array.isArray(entry.result?.allowed) && entry.result.allowed.includes(recordId)
    && !entry.result.invalidate?.includes(recordId) && !entry.result.pending?.includes(recordId), `${label}-target-reconciled-allowed-same-browser`)
  return entry
}
async function receiveCleanup(doc, label, socket, recordId, after = -1) {
  const inbound = await waitFor(`${label}-cleanup-frame`, () => doc.frames.find((frame) => frame.dir === 'in' && frame.type === 'cleanup'
    && frame.socket === socket.index && frame.event?.record_id === recordId && frame.t > after), EVENT_MS)
  check(validEvent(inbound.event, recordId), `${label}-cleanup-event-shape`)
  return inbound
}
async function sentAck(doc, label, socket, event, after = -1) {
  const ack = await waitFor(`${label}-ack-frame`, () => doc.frames.find((frame) => frame.dir === 'out' && frame.type === 'ack'
    && frame.socket === socket.index && frame.t >= after))
  check(ackMatches(ack, event), `${label}-ack-exact-four-fields`)
  return ack
}

// ---- in-page read-only IndexedDB dump (never creates, upgrades or writes) -----------------
async function dumpDrafts(page) {
  return page.evaluate(async (dbName) => {
    const hold = window.__hfLateWrite
    const open = (name) => hold?.nativeOpen ? hold.nativeOpen.call(indexedDB, name) : indexedDB.open(name)
    const names = (await indexedDB.databases()).map((db) => db.name)
    if (!names.includes(dbName)) return { exists: false, version: 0, stores: [], buffers: [], metadata: [] }
    const db = await new Promise((resolve, reject) => {
      const request = open(dbName)
      request.onupgradeneeded = () => request.transaction?.abort()
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
    try {
      const stores = [...db.objectStoreNames].sort()
      if (!stores.includes('unsynced') || !stores.includes('cleanup')) return { exists: true, version: db.version, stores, buffers: [], metadata: [] }
      const tx = db.transaction(['unsynced', 'cleanup'], 'readonly')
      const all = (store) => new Promise((resolve, reject) => {
        const request = tx.objectStore(store).getAll()
        request.onsuccess = () => resolve(request.result)
        request.onerror = () => reject(request.error)
      })
      const [buffers, metadata] = await Promise.all([all('unsynced'), all('cleanup')])
      return {
        exists: true, version: db.version, stores,
        buffers: buffers.map((value) => ({
          key: value.key, userId: value.userId, recordId: value.recordId ?? null, draftId: value.draftId ?? null,
          body: value.payload?.body_markdown ?? null, payload: JSON.stringify(value.payload ?? null), updatedAt: value.updatedAt ?? null,
          publication: value.publication ? JSON.stringify(value.publication) : null,
        })),
        metadata: metadata.map((value) => ({ key: value.key, generation: value.generation ?? null, cursor: value.cursor ?? null, event: value.event ?? null })),
      }
    } finally {
      db.close()
    }
  }, DB_NAME)
}
function durable(dump) {
  const parse = (key) => { try { return JSON.parse(key) } catch { return [] } }
  const meta = dump.metadata.map((value) => ({ key: parse(value.key), value }))
  return {
    exists: dump.exists && dump.version === 2 && dump.stores.join(',') === 'cleanup,unsynced',
    buffers: dump.buffers,
    buffer: (key) => dump.buffers.find((value) => value.key === key) ?? null,
    userBuffers: (userId) => dump.buffers.filter((value) => value.userId === userId),
    recordBuffers: (userId, recordId) => dump.buffers.filter((value) => {
      if (value.userId !== userId) return false
      if (value.recordId === recordId) return true
      try { return JSON.parse(value.publication ?? 'null')?.request?.record_id === recordId } catch { return false }
    }),
    tombstone: (userId, recordId) => meta.find((entry) => entry.key[0] === 'record' && entry.key[1] === userId && entry.key[2] === recordId)?.value ?? null,
    events: (userId, recordId) => meta.filter((entry) => entry.key[0] === 'event' && entry.key[1] === userId && entry.value.event?.record_id === recordId).map((entry) => entry.value.event),
    cursor: (userId, browserId) => meta.find((entry) => entry.key[0] === 'cursor' && entry.key[1] === userId && entry.key[2] === browserId)?.value.cursor ?? null,
    generation: (userId) => meta.find((entry) => entry.key[0] === 'generation' && entry.key[1] === userId)?.value.generation ?? '0',
  }
}
const readDurable = async (page) => durable(await dumpDrafts(page))
function committedCleanup(state, recordId, browserId, event) {
  const events = state.events(actorId, recordId)
  return state.exists && sameEvent(state.tombstone(actorId, recordId)?.event, event) && events.length === 1 && sameEvent(events[0], event)
    && state.cursor(actorId, browserId) === event.cursor && state.recordBuffers(actorId, recordId).length === 0
}

// ---- page-scoped fault probes (init scripts, inert until armed) ---------------------------
// Real WebSocket only: drops one outgoing ACK for an armed record and closes that socket, or
// holds inbound cleanup frames for an armed record until released, then hands each frame to
// the app's own handler unchanged.
function installTransportProbe() {
  const cleanupPath = '/api/records/client-cleanup'
  const probe = { dropAckFor: null, holdFor: null, dropped: [], held: [], queue: [], released: 0 }
  Object.defineProperty(window, '__hfTransport', { value: probe })
  const isCleanup = (socket) => { try { return new URL(socket.url).pathname === cleanupPath } catch { return false } }
  const nativeSend = WebSocket.prototype.send
  WebSocket.prototype.send = function send(data) {
    if (probe.dropAckFor && typeof data === 'string' && isCleanup(this)) {
      let frame = null
      try { frame = JSON.parse(data) } catch { frame = null }
      if (frame?.type === 'ack' && frame.ack?.record_id === probe.dropAckFor) {
        probe.dropAckFor = null
        probe.dropped.push({
          at: Date.now(), keys: Object.keys(frame.ack).sort().join(','),
          ack: { cursor: frame.ack.cursor, operation_id: frame.ack.operation_id, record_id: frame.ack.record_id, cleanup_epoch: frame.ack.cleanup_epoch },
        })
        this.close()
        return undefined
      }
    }
    return nativeSend.call(this, data)
  }
  const descriptor = Object.getOwnPropertyDescriptor(WebSocket.prototype, 'onmessage')
  const handlers = new WeakMap()
  Object.defineProperty(WebSocket.prototype, 'onmessage', {
    configurable: true, enumerable: descriptor.enumerable,
    get() { return handlers.get(this) ?? null },
    set(handler) {
      handlers.set(this, handler)
      if (typeof handler !== 'function') {
        descriptor.set.call(this, handler)
        return
      }
      const socket = this
      descriptor.set.call(this, function onmessage(event) {
        if (probe.holdFor && typeof event.data === 'string' && isCleanup(socket)) {
          let frame = null
          try { frame = JSON.parse(event.data) } catch { frame = null }
          if (frame?.type === 'cleanup' && frame.event?.record_id === probe.holdFor) {
            probe.held.push({ at: Date.now(), cursor: frame.event.cursor })
            probe.queue.push([handler, socket, event])
            return undefined
          }
        }
        return handler.call(this, event)
      })
    },
  })
  probe.release = () => {
    probe.holdFor = null
    for (const [handler, socket, event] of probe.queue.splice(0)) {
      probe.released += 1
      handler.call(socket, event)
    }
  }
}

// One native abort of the app's own cleanup transaction for the armed record: after its
// tombstone and event puts and buffer deletes, the cursor put is issued and the transaction is
// aborted with IDBTransaction.abort(). Later transactions pass through.
function installIdbAbortProbe({ userId, recordId }) {
  const probe = { injections: 0, priorPuts: 0, deletesBefore: 0, abortEvent: false, completed: false, requestError: null, browserId: null, event: null }
  Object.defineProperty(window, '__hfIdbAbort', { value: probe })
  const put = IDBObjectStore.prototype.put
  const remove = IDBObjectStore.prototype.delete
  const parse = (key) => { try { return JSON.parse(key) } catch { return null } }
  let target = null
  IDBObjectStore.prototype.delete = function del(...args) {
    if (target !== null && probe.injections === 0 && this.transaction === target && this.name === 'unsynced') probe.deletesBefore += 1
    return remove.apply(this, args)
  }
  IDBObjectStore.prototype.put = function putValue(value, ...rest) {
    if (probe.injections === 0 && this.name === 'cleanup' && value && typeof value.key === 'string') {
      const key = parse(value.key)
      const tx = this.transaction
      if (Array.isArray(key) && key[0] === 'record' && key[1] === userId && key[2] === recordId && tx.mode === 'readwrite' && value.event?.record_id === recordId) {
        target = tx
        probe.priorPuts = 0
        probe.deletesBefore = 0
        probe.event = { cursor: value.event.cursor, operation_id: value.event.operation_id, record_id: value.event.record_id, cleanup_epoch: value.event.cleanup_epoch }
      }
      if (tx === target) {
        if (Array.isArray(key) && key[0] === 'cursor' && key[1] === userId && typeof key[2] === 'string' && value.cursor === probe.event.cursor) {
          probe.injections += 1
          probe.browserId = key[2]
          tx.addEventListener('abort', () => { probe.abortEvent = true })
          tx.addEventListener('complete', () => { probe.completed = true })
          const request = put.call(this, value, ...rest)
          request.addEventListener('error', () => { probe.requestError = request.error ? request.error.name : null })
          tx.abort()
          return request
        }
        probe.priorPuts += 1
      }
    }
    return put.call(this, value, ...rest)
  }
}

// Defers the success callback of the first armed open of the draft database: the connection
// opens, but the app's handler (which starts its transaction) runs only after release, so no
// readwrite transaction holds the stores while cleanup commits.
function installLateWriteProbe() {
  const nativeOpen = IDBFactory.prototype.open
  const probe = { nativeOpen, armed: null, entry: null, release: null }
  Object.defineProperty(window, '__hfLateWrite', { value: probe })
  probe.arm = (recordId, userId) => { probe.armed = { recordId, userId } }
  IDBFactory.prototype.open = function open(...args) {
    const request = nativeOpen.apply(this, args)
    const target = probe.armed
    if (!target || args[0] !== 'houfeng-record-drafts') return request
    probe.armed = null
    const entry = { openedAt: Date.now(), successAt: null, releasedAt: null, delivered: false, transactions: [] }
    probe.entry = entry
    let handler = null
    let pending = null
    Object.defineProperty(request, 'onsuccess', { configurable: true, get() { return handler }, set(value) { handler = value } })
    const deliver = () => {
      if (entry.delivered || !pending || entry.releasedAt === null) return
      entry.delivered = true
      const db = request.result
      const nativeTransaction = db.transaction
      db.transaction = function transaction(...txArgs) {
        const tx = nativeTransaction.apply(this, txArgs)
        const facts = { mode: tx.mode, stores: [...tx.objectStoreNames].sort().join(','), targetTombstoneRead: false, unsyncedPuts: 0, metadataPuts: 0, outcome: null }
        entry.transactions.push(facts)
        const nativeStore = tx.objectStore
        tx.objectStore = function objectStore(name) {
          const store = nativeStore.call(this, name)
          if (name === 'cleanup') {
            const get = store.get
            store.get = function getValue(key) {
              try {
                const parsed = JSON.parse(key)
                if (parsed[0] === 'record' && parsed[1] === target.userId && parsed[2] === target.recordId) facts.targetTombstoneRead = true
              } catch { /* other key */ }
              return get.call(this, key)
            }
            const put = store.put
            store.put = function putValue(...putArgs) { facts.metadataPuts += 1; return put.apply(this, putArgs) }
          } else if (name === 'unsynced') {
            const put = store.put
            store.put = function putValue(...putArgs) { facts.unsyncedPuts += 1; return put.apply(this, putArgs) }
          }
          return store
        }
        tx.addEventListener('complete', () => { facts.outcome = 'complete' })
        tx.addEventListener('abort', () => { facts.outcome = 'abort' })
        return tx
      }
      handler?.call(request, pending)
    }
    request.addEventListener('success', (event) => {
      entry.successAt = Date.now()
      pending = event
      deliver()
    })
    probe.release = () => {
      entry.releasedAt = Date.now()
      deliver()
    }
    return request
  }
}

// ---- UI and API helpers ---------------------------------------------------------------------
const sourceEditor = (page) => page.getByLabel('Markdown 源文', { exact: true })
const titleInput = (page) => page.locator('#main-content').getByPlaceholder('一句话说明这条记录', { exact: true })
const syncBanner = (page) => page.locator('.shell-cleanup-notice').filter({ hasText: '记录客户端清理同步已暂停' })
async function closedUi(page) {
  return await sourceEditor(page).count() === 0 && await page.getByText('记录不存在', { exact: true }).count() >= 1
    && await page.getByText('记录访问已撤销', { exact: true }).count() === 0
}

async function api(page, method, path, body) {
  return page.evaluate(async ({ method, path, body }) => {
    const init = { method, credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } }
    if (body !== null) {
      init.headers['Content-Type'] = 'application/json'
      init.body = JSON.stringify(body)
    }
    const response = await fetch(path, init)
    const text = await response.text()
    let json = null
    try { json = text ? JSON.parse(text) : null } catch { json = null }
    return { status: response.status, json, text }
  }, { method, path, body: body === undefined ? null : body })
}

async function login(page, user, secret, next, expectedUserId, label) {
  await page.goto(`${origin}/login?next=${encodeURIComponent(next)}`)
  await page.locator('#login-username').fill(user)
  await page.locator('#login-password').fill(secret)
  const response = page.waitForResponse((item) => item.request().method() === 'POST' && new URL(item.url()).pathname === '/api/auth/login')
  await page.locator('form.login-page__card button[type="submit"]').click()
  check((await response).status() === 200, `${label}-login-200`)
  const target = new URL(next, origin).pathname
  await page.waitForURL((url) => url.pathname === target)
  const me = await api(page, 'GET', '/api/auth/me')
  check(me.status === 200 && me.json?.user_id === expectedUserId && me.json?.runtime_capabilities?.records === true, `${label}-authenticated-exact-user`)
  return me.json
}

let browser = null
async function newContext() {
  const context = await browser.newContext({ ignoreHTTPSErrors: true, serviceWorkers: 'block', viewport: { width: 1440, height: 900 } })
  context.setDefaultTimeout(STEP_MS)
  context.setDefaultNavigationTimeout(STEP_MS)
  watchAssets(context)
  return context
}

function postDataOf(request) {
  if (typeof request.postData === 'string') return request.postData
  return Buffer.concat((request.postDataEntries ?? []).map((entry) => Buffer.from(entry.bytes ?? '', 'base64'))).toString('utf8')
}

// Pauses POST /api/records (create) at request stage on one page.
async function holdCreate(doc) {
  const hold = { held: null, extra: 0 }
  doc.cdp.on('Fetch.requestPaused', (event) => {
    if (event.request.method === 'POST' && hold.held === null) {
      let body = null
      try { body = JSON.parse(postDataOf(event.request)) } catch { body = null }
      hold.held = { t: now(), requestId: event.requestId, body, url: event.request.url }
      return
    }
    if (event.request.method === 'POST') hold.extra += 1
    void doc.cdp.send('Fetch.continueRequest', { requestId: event.requestId }).catch(() => undefined)
  })
  await doc.cdp.send('Fetch.enable', { patterns: [{ urlPattern: `${origin}/api/records`, requestStage: 'Request' }] })
  return hold
}

// ---- 1. ordinary record: pre-birth target registration, birth, cleanup, durable receipt -----
async function plainRecordCase() {
  step = 'plain-setup'
  const context = await newContext()
  const page = await context.newPage()
  const doc = await instrument(context, page, 'plain')
  await login(page, username, password, '/records', actorId, 'plain')
  await openSocket(doc, 'plain-login')
  const vps = await api(page, 'POST', '/api/vps', { display_name: `P64 browser ${token}`, lifecycle_status: 'active' })
  const vpsId = typeof vps.json?.vps_id === 'string' ? vps.json.vps_id : ''
  check(vps.status === 201 && /^[A-Za-z0-9_-]{1,128}$/.test(vpsId), 'synthetic-vps-created')
  const subject = `vps:${vpsId}:affected:primary`
  const priorSockets = doc.sockets.length
  await page.goto(`${origin}/records/new?subject=${encodeURIComponent(subject)}`)
  const socket = await openSocket(doc, 'plain', priorSockets + 1)
  const title = `P64 plain ${token}`
  const body = `# P64 plain ${token}\n\nordinary browser-born record`
  await titleInput(page).fill(title)
  await sourceEditor(page).fill(body)
  check(await titleInput(page).inputValue() === title && await sourceEditor(page).inputValue() === body, 'plain-editor-values')

  step = 'plain-held-create'
  const hold = await holdCreate(doc)
  const publish = page.locator('#main-content').getByRole('button', { name: '发布修订', exact: true })
  await waitFor('plain-publish-enabled', async () => (await publish.getAttribute('aria-disabled')) !== 'true')
  await publish.click()
  const held = await waitFor('plain-create-held', () => hold.held, 2 * STEP_MS)
  const recordId = held.body?.record_id ?? ''
  const allocationId = held.body?.allocation?.allocation_id ?? ''
  check(held.url === `${origin}/api/records` && RECORD_ID.test(recordId) && /^rqa_[0-9a-f]{32}$/.test(allocationId)
    && held.body.allocation.record_id === recordId, 'plain-held-create-exact')
  const pending = await waitFor('plain-pending-reconcile', () => doc.reconciles.find((entry) => entry.status !== null
    && entry.references.some((reference) => reference?.record_id === recordId && reference.allocation_id === allocationId)))
  check(pending.status === 200 && pending.browserId === socket.browserId && pending.result?.pending?.includes(recordId)
    && !pending.result.allowed?.includes(recordId) && !pending.result.invalidate?.includes(recordId), 'plain-pending-allocation-reconciled-same-browser')
  const heldState = await readDurable(page)
  const bound = heldState.userBuffers(actorId).map((value) => { try { return JSON.parse(value.publication ?? 'null') } catch { return null } })
    .filter((value) => value?.phase === 'bound' && value.request?.record_id === recordId)
  check(heldState.exists && bound.length === 1 && canonical(bound[0].request) === canonical(held.body)
    && !heldState.tombstone(actorId, recordId), 'plain-idb-envelope-equals-held-request')
  const absent = await api(page, 'GET', `/api/records/${recordId}`)
  check(absent.status === 404, 'plain-root-absent-while-held')
  const before = await observe(recordId)
  const target = before.find((entry) => entry.browser_id === socket.browserId)
  check(before.length === 1 && target?.user_id === actorId && typeof target.registered_at === 'string' && target.operation_id === null
    && target.cursor === null && target.epoch === null && target.acknowledged === false, 'plain-durable-target-before-birth')
  const registeredAt = target.registered_at

  step = 'plain-birth'
  const created = page.waitForResponse((item) => item.request().method() === 'POST' && new URL(item.url()).pathname === '/api/records')
  const releasedAt = now()
  await doc.cdp.send('Fetch.continueRequest', { requestId: held.requestId })
  const createdResponse = await created
  const createdJson = await createdResponse.json().catch(() => null)
  check(createdResponse.status() === 201 && createdJson?.record_id === recordId, 'plain-create-201-same-record')
  await page.waitForURL((url) => url.pathname === `/records/${recordId}`)
  await allowedReconcile(doc, 'plain-born', recordId, socket, releasedAt - 1)
  await waitFor('plain-envelope-consumed', async () => (await readDurable(page)).recordBuffers(actorId, recordId).length === 0)
  const born = await observe(recordId)
  check(born.length === 1 && born[0].browser_id === socket.browserId && born[0].registered_at === registeredAt && born[0].acknowledged === false,
    'plain-same-target-after-birth')
  check(hold.extra === 0 && doc.sockets.length === priorSockets + 1, 'plain-create-issued-once-same-socket')

  step = 'plain-purge'
  const purgedAt = now()
  const result = await purge(recordId, '')
  const inbound = await receiveCleanup(doc, 'plain', socket, recordId, purgedAt)
  const event = inbound.event
  check(event.operation_id === result.operation_id, 'plain-event-operation-matches-go')
  await sentAck(doc, 'plain', socket, event, inbound.t)
  await page.getByText('记录不存在', { exact: true }).first().waitFor({ state: 'visible' })
  check(await closedUi(page), 'plain-workspace-closed')
  check(committedCleanup(await waitFor('plain-idb-cleanup', async () => {
    const state = await readDurable(page)
    return state.cursor(actorId, socket.browserId) === event.cursor ? state : null
  }), recordId, socket.browserId, event), 'plain-idb-tombstone-event-cursor')
  const acked = await waitFor('plain-durable-receipt', async () => {
    const targets = await observe(recordId)
    return targets.length === 1 && targets[0].acknowledged === true ? targets : null
  }, STEP_MS, 1000)
  check(acked[0].browser_id === socket.browserId && acked[0].user_id === actorId && acked[0].registered_at === registeredAt
    && acked[0].operation_id === event.operation_id && acked[0].cursor === event.cursor && acked[0].epoch === event.cleanup_epoch,
  'plain-receipt-joins-original-prebirth-target')
  check(doc.sockets.length === priorSockets + 1 && socket.closedAt === null && doc.pageErrors === 0, 'plain-original-socket-kept')
  await settleAssets()
  await context.close()
  return { vpsId }
}

// ---- 2. Comparison-owner cleanup across contexts, tabs and faults --------------------------
async function createOtherUser(page) {
  const otherName = `p64-other-${token}`
  const otherPassword = randomBytes(18).toString('base64url')
  const created = await api(page, 'POST', '/api/admin/users', { username: otherName, password: otherPassword, display_name: 'P64 other user' })
  check(created.status === 201 && USER_ID.test(created.json?.user_id ?? '') && created.json.user_id !== actorId, 'other-user-created-through-admin-api')
  return { userId: created.json.user_id, name: otherName, secret: otherPassword }
}

async function abortDraftMutations(page) {
  await page.route(`${origin}${DRAFTS_PATH}**`, async (route) => {
    if (route.request().method() === 'GET') await route.continue()
    else await route.abort('failed')
  })
}
async function waitBuffer(page, label, key, body) {
  return waitFor(`${label}-local-buffer`, async () => {
    const state = await readDurable(page)
    return state.buffer(key)?.body === body ? state : null
  }, AUTOSAVE_MS + STEP_MS, 250)
}
// The failed autosave rewrites its buffer once (useRecordDraft saveDraft catch); wait for that
// write to settle so later comparisons see one stable durable value.
async function settledBuffer(page, doc, label, key, body) {
  await waitFor(`${label}-autosave-failed`, () => doc.mutations.some((entry) => entry.path === DRAFTS_PATH || entry.path.startsWith(`${DRAFTS_PATH}/`)), AUTOSAVE_MS + STEP_MS)
  let previous = null
  return waitFor(`${label}-buffer-settled`, async () => {
    const value = (await readDurable(page)).buffer(key)
    const settled = value?.body === body && previous !== null && previous.updatedAt === value.updatedAt && previous.payload === value.payload
    previous = value
    return settled ? value : null
  }, STEP_MS, 1000)
}

async function comparisonCase(plain) {
  step = 'main-login'
  const contextX = await newContext()
  const loginPage = await contextX.newPage()
  await instrument(contextX, loginPage, 'main')
  const me = await login(loginPage, username, password, '/records', actorId, 'main')
  check(me.runtime_capabilities?.comparison === true, 'center-comparison-capability-enabled')
  const other = await createOtherUser(loginPage)

  step = 'comparison-prepare'
  const comparison = await prepareComparison({ context: contextX, base, username, password, actorId, check })
  const A = comparison?.recordId
  const B = comparison?.retainedId
  const C = comparison?.unrelatedId
  check(RECORD_ID.test(A ?? '') && RECORD_ID.test(B ?? '') && RECORD_ID.test(C ?? '') && new Set([A, B, C]).size === 3
    && typeof comparison.afterPurge === 'function', 'comparison-identities-returned')
  const cRead = await api(loginPage, 'GET', `/api/records/${C}`)
  check(cRead.status === 200 && cRead.json?.record_id === C, 'unrelated-record-readable-before')
  await settleAssets()
  await loginPage.close()

  // Context Y: other user's local data, then the same user in two tabs (lost ACK, cross-tab).
  step = 'other-user-data'
  const contextY = await newContext()
  const yu = await contextY.newPage()
  const yuDoc = await instrument(contextY, yu, 'other')
  await abortDraftMutations(yu)
  await login(yu, other.name, other.secret, '/records/new', other.userId, 'other-user')
  const otherMarker = `# P64 other user ${token}\n\nother user's local draft`
  await sourceEditor(yu).fill(otherMarker)
  await settledBuffer(yu, yuDoc, 'other-user', `${other.userId}:new`, otherMarker)
  const otherRead = await api(yu, 'GET', `/api/records/${A}`)
  if (otherRead.status === 200) {
    check(otherRead.json?.record_id === A, 'other-user-shared-record-read-authority')
  } else {
    const probe = await yu.evaluate(async (recordId) => {
      const response = await fetch('/api/records/client-cleanup/reconcile', {
        method: 'POST', credentials: 'same-origin', cache: 'no-store',
        headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
        body: JSON.stringify({ browser_id: `browser_${crypto.randomUUID()}`, record_ids: [recordId] }),
      })
      const value = response.ok ? await response.json().catch(() => null) : null
      return { status: response.status, allowed: value?.allowed?.includes(recordId) === true, invalidate: value?.invalidate?.includes(recordId) === true, bodyLength: JSON.stringify(value ?? '').length }
    }, A)
    check([403, 404].includes(otherRead.status) && ((probe.status === 200 && probe.invalidate && !probe.allowed) || [403, 404].includes(probe.status)),
      'other-user-inaccessible-record-reconcile-not-allowed')
  }
  // The other user's session ends without logout; its durable local data stays on this origin.
  await contextY.clearCookies()
  await settleAssets()
  await yu.close({ runBeforeUnload: false })

  step = 'same-user-unrelated-draft'
  const y3 = await contextY.newPage()
  const y3doc = await instrument(contextY, y3, 'unrelated')
  await abortDraftMutations(y3)
  await login(y3, username, password, '/records/new', actorId, 'unrelated')
  const unrelatedMarker = `# P64 unrelated ${token}\n\nsame user's standalone draft`
  await sourceEditor(y3).fill(unrelatedMarker)
  await settledBuffer(y3, y3doc, 'unrelated', `${actorId}:new`, unrelatedMarker)
  await settleAssets()
  await y3.close({ runBeforeUnload: false })

  step = 'lost-ack-tabs'
  const y1 = await contextY.newPage()
  await y1.addInitScript(installTransportProbe)
  const y1doc = await instrument(contextY, y1, 'lost-ack')
  await y1.goto(`${origin}/records/${A}/edit`)
  await sourceEditor(y1).waitFor({ state: 'visible' })
  const y1socket = await openSocket(y1doc, 'lost-ack')
  await allowedReconcile(y1doc, 'lost-ack', A, y1socket)
  const y2 = await contextY.newPage()
  await y2.addInitScript(installTransportProbe)
  const y2doc = await instrument(contextY, y2, 'cross-tab')
  await y2.goto(`${origin}/records/${A}`)
  const y2socket = await openSocket(y2doc, 'cross-tab')
  await allowedReconcile(y2doc, 'cross-tab', A, y2socket)
  check(await y2.getByText('记录不存在', { exact: true }).count() === 0, 'cross-tab-record-view-open')
  check(y1socket.browserId !== y2socket.browserId, 'sibling-tabs-distinct-browser-identities')

  // Context Z: isolated storage, so no sibling can commit the aborted cleanup.
  step = 'idb-abort-tab'
  const contextZ = await newContext()
  const z1 = await contextZ.newPage()
  await z1.addInitScript(installIdbAbortProbe, { userId: actorId, recordId: A })
  const z1doc = await instrument(contextZ, z1, 'idb-abort')
  await abortDraftMutations(z1)
  await login(z1, username, password, `/records/${A}/edit`, actorId, 'idb-abort')
  await sourceEditor(z1).waitFor({ state: 'visible' })
  const z1socket = await openSocket(z1doc, 'idb-abort')
  await allowedReconcile(z1doc, 'idb-abort', A, z1socket)
  const abortMarker = `# P64 abort ${token}\n\nlocal unsynced edit`
  await sourceEditor(z1).fill(abortMarker)
  const zBefore = await settledBuffer(z1, z1doc, 'idb-abort', `${actorId}:${A}`, abortMarker)

  // Context X: late committed save on A plus a deferred unmount write, then a route switch.
  step = 'late-save-setup'
  const x1 = await contextX.newPage()
  await x1.addInitScript(installLateWriteProbe)
  const x1doc = await instrument(contextX, x1, 'late-save')
  await x1.goto(`${origin}/records/${A}/edit`)
  await sourceEditor(x1).waitFor({ state: 'visible' })
  const x1socket = await openSocket(x1doc, 'late-save')
  await allowedReconcile(x1doc, 'late-save', A, x1socket)
  const hold = { held: null, destinationFailed: 0, other: 0, phase: 'source' }
  x1doc.cdp.on('Fetch.requestPaused', (event) => {
    const atResponse = typeof event.responseStatusCode === 'number'
    // A server draft left for A would make the first autosave a PATCH instead of a create.
    if (atResponse && (event.request.method === 'POST' || event.request.method === 'PATCH') && hold.phase === 'source' && hold.held === null) {
      const held = { t: now(), requestId: event.requestId, networkId: event.networkId ?? null, status: event.responseStatusCode, request: null, response: null, ready: false }
      hold.held = held
      try { held.request = JSON.parse(postDataOf(event.request)) } catch { held.request = null }
      void doc_body(x1doc.cdp, event.requestId).then((value) => { held.response = value; held.ready = true })
      return
    }
    if (atResponse && event.request.method === 'POST' && hold.phase === 'destination') {
      // The destination draft's reply is lost, so its local buffer stays durable for comparison.
      hold.destinationFailed += 1
      void x1doc.cdp.send('Fetch.failRequest', { requestId: event.requestId, errorReason: 'Failed' }).catch(() => undefined)
      return
    }
    hold.other += 1
    void x1doc.cdp.send(atResponse ? 'Fetch.continueResponse' : 'Fetch.continueRequest', { requestId: event.requestId }).catch(() => undefined)
  })
  const net = new Map()
  x1doc.cdp.on('Network.loadingFinished', (event) => { net.set(event.requestId, 'finished') })
  x1doc.cdp.on('Network.loadingFailed', (event) => { net.set(event.requestId, event.canceled ? 'canceled' : 'failed') })
  await x1doc.cdp.send('Fetch.enable', { patterns: [{ urlPattern: `${origin}${DRAFTS_PATH}*`, requestStage: 'Response' }] })
  const lateMarker = `# P64 late save ${token}\n\ncommitted autosave`
  await sourceEditor(x1).fill(lateMarker)
  const held = await waitFor('late-save-held', () => hold.held?.ready ? hold.held : null, AUTOSAVE_MS + STEP_MS)
  check([200, 201].includes(held.status) && (held.request?.record_id ?? A) === A && held.request?.payload?.body_markdown === lateMarker
    && /^rdf_[a-z0-9]{1,64}$/.test(held.response?.draft_id ?? '') && held.response.record_id === A, 'late-save-committed-response-held')
  const unmountMarker = `# P64 late save ${token}\n\ndirty at unmount`
  await sourceEditor(x1).fill(unmountMarker)
  const destinationPath = `/records/new?subject=${encodeURIComponent(`vps:${plain.vpsId}:affected:primary`)}`
  await x1.evaluate(({ recordId, userId }) => window.__hfLateWrite.arm(recordId, userId), { recordId: A, userId: actorId })
  hold.phase = 'destination'
  await x1.evaluate((path) => {
    window.history.pushState(null, '', path)
    window.dispatchEvent(new PopStateEvent('popstate', { state: null }))
  }, destinationPath)
  await x1.waitForURL((url) => url.pathname === '/records/new')
  const deferred = await waitFor('late-write-deferred', () => x1.evaluate(() => {
    const entry = window.__hfLateWrite.entry
    return entry && entry.successAt !== null ? { ...entry, transactions: entry.transactions.length } : null
  }))
  check(deferred.releasedAt === null && deferred.transactions === 0, 'unmount-write-deferred-before-transaction')
  await sourceEditor(x1).waitFor({ state: 'visible' })
  const destinationMarker = `# P64 destination ${token}\n\nsubject-prefilled draft`
  await sourceEditor(x1).fill(destinationMarker)
  const destinationKey = `${actorId}:new:vps:${plain.vpsId}`
  await waitFor('destination-reply-lost', () => hold.destinationFailed >= 1, AUTOSAVE_MS + STEP_MS)
  const destinationBefore = await settledBuffer(x1, x1doc, 'destination', destinationKey, destinationMarker)
  check(x1doc.sockets.length === 1 && x1socket.closedAt === null, 'late-save-same-document-socket')

  // Arm the browser faults, then wait until every original target is durable server-side.
  step = 'arm-faults'
  await y1.evaluate((recordId) => { window.__hfTransport.dropAckFor = recordId }, A)
  await y2.evaluate((recordId) => { window.__hfTransport.holdFor = recordId }, A)
  const expected = { 'late-save': x1socket, 'lost-ack': y1socket, 'cross-tab': y2socket, 'idb-abort': z1socket }
  const registered = await waitFor('all-original-targets', async () => {
    const targets = await observe(A)
    return Object.values(expected).every((socket) => targets.some((entry) => entry.browser_id === socket.browserId)) ? targets : null
  }, STEP_MS, 1000)
  const registeredAt = {}
  for (const [label, socket] of Object.entries(expected)) {
    const target = registered.find((entry) => entry.browser_id === socket.browserId)
    check(target.user_id === actorId && typeof target.registered_at === 'string' && target.operation_id === null && target.cursor === null
      && target.epoch === null && target.acknowledged === false, `${label}-durable-target-before-issue`)
    registeredAt[label] = target.registered_at
  }
  check(!registered.some((entry) => entry.user_id === other.userId), 'other-user-no-target-for-record')
  const yBefore = await readDurable(y1)
  const otherBefore = yBefore.buffer(`${other.userId}:new`)
  const unrelatedBefore = yBefore.buffer(`${actorId}:new`)
  check(otherBefore?.body === otherMarker && unrelatedBefore?.body === unrelatedMarker, 'preserved-buffers-present-before')
  const generationBefore = yBefore.generation(actorId)
  for (const doc of [x1doc, y1doc, y2doc, z1doc]) check(!doc.frames.some((frame) => frame.type === 'cleanup'), `${doc.label}-no-cleanup-before-issue`)

  step = 'issue'
  const issuedAt = now()
  const purgeRun = purge(A, B)
  const online = Promise.all([
    (async () => { // late-save document: real delivery and ACK while the late writes stay held
      const inbound = await receiveCleanup(x1doc, 'late-save', x1socket, A, issuedAt)
      await sentAck(x1doc, 'late-save', x1socket, inbound.event, inbound.t)
      check(committedCleanup(await waitFor('late-save-idb-cleanup', async () => {
        const state = await readDurable(x1)
        return state.cursor(actorId, x1socket.browserId) === inbound.event.cursor ? state : null
      }), A, x1socket.browserId, inbound.event), 'late-save-idb-tombstone-event-cursor')
      return inbound.event
    })(),
    (async () => { // lost ACK and cross-tab closure in one context
      const inbound = await receiveCleanup(y1doc, 'lost-ack', y1socket, A, issuedAt)
      const dropped = await waitFor('lost-ack-dropped', () => y1.evaluate(() => window.__hfTransport.dropped[0] ?? null))
      check(dropped.keys === ACK_FIELDS.join(',') && dropped.ack.cursor === inbound.event.cursor && dropped.ack.operation_id === inbound.event.operation_id
        && dropped.ack.record_id === A && dropped.ack.cleanup_epoch === inbound.event.cleanup_epoch, 'lost-ack-dropped-exact-ack')
      await waitFor('lost-ack-socket-closed', () => y1socket.closedAt !== null)
      check(!y1doc.frames.some((frame) => frame.dir === 'out' && frame.type === 'ack'), 'lost-ack-not-forwarded')
      await syncBanner(y1).waitFor({ state: 'visible' })
      check(await closedUi(y1), 'lost-ack-workspace-closed')
      const crossInbound = await receiveCleanup(y2doc, 'cross-tab', y2socket, A, issuedAt)
      await y2.getByText('记录不存在', { exact: true }).first().waitFor({ state: 'visible' })
      const heldFacts = await y2.evaluate(() => ({ held: window.__hfTransport.held.length, released: window.__hfTransport.released }))
      const shared = await readDurable(y2)
      check(heldFacts.held === 1 && heldFacts.released === 0 && shared.cursor(actorId, y2socket.browserId) === null
        && !y2doc.frames.some((frame) => frame.dir === 'out' && frame.type === 'ack'), 'cross-tab-closed-by-broadcast-before-own-delivery')
      check(committedCleanup(shared, A, y1socket.browserId, inbound.event), 'lost-ack-idb-committed-before-drop')
      await y2.evaluate(() => window.__hfTransport.release())
      await sentAck(y2doc, 'cross-tab', y2socket, crossInbound.event, crossInbound.t)
      const own = await waitFor('cross-tab-own-cursor', async () => {
        const state = await readDurable(y2)
        return state.cursor(actorId, y2socket.browserId) === crossInbound.event.cursor ? state : null
      })
      check(sameOperation(crossInbound.event, inbound.event) && sameEvent(own.tombstone(actorId, A)?.event, inbound.event)
        && own.cursor(actorId, y2socket.browserId) === crossInbound.event.cursor, 'cross-tab-own-delivery-applied-after-release')
      check(y2socket.closedAt === null && await syncBanner(y2).count() === 0, 'cross-tab-stream-healthy')
      return { lost: inbound.event, cross: crossInbound.event }
    })(),
    (async () => { // IndexedDB abort: no durable change and no ACK
      const inbound = await receiveCleanup(z1doc, 'idb-abort', z1socket, A, issuedAt)
      const probe = await waitFor('idb-abort-observed', () => z1.evaluate(() => {
        const value = window.__hfIdbAbort
        return value.injections > 0 && (value.abortEvent || value.completed) ? { ...value, event: value.event && { ...value.event } } : null
      }))
      check(probe.injections === 1 && probe.abortEvent && !probe.completed && probe.requestError === 'AbortError' && probe.priorPuts === 2
        && probe.deletesBefore >= 1 && probe.browserId === z1socket.browserId && sameOperation(probe.event, inbound.event)
        && probe.event.cursor === inbound.event.cursor, 'idb-abort-native-at-cursor-put')
      await syncBanner(z1).waitFor({ state: 'visible' })
      await waitFor('idb-abort-socket-closed', () => z1socket.closedAt !== null)
      check(!z1doc.frames.some((frame) => frame.dir === 'out' && frame.type === 'ack'), 'idb-abort-no-ack')
      check(await closedUi(z1), 'idb-abort-workspace-closed')
      const state = await readDurable(z1)
      const buffer = state.buffer(`${actorId}:${A}`)
      check(buffer?.payload === zBefore.payload && buffer.updatedAt === zBefore.updatedAt && !state.tombstone(actorId, A)?.event
        && state.events(actorId, A).length === 0 && state.cursor(actorId, z1socket.browserId) === null, 'idb-abort-rolled-back')
      return inbound.event
    })(),
  ])
  const [result, [xEvent, yEvents, zEvent]] = await Promise.all([purgeRun, online])
  check(xEvent.operation_id === result.operation_id && sameOperation(xEvent, yEvents.lost) && sameOperation(xEvent, zEvent),
    'all-documents-same-cleanup-operation')
  const events = { 'late-save': xEvent, 'lost-ack': yEvents.lost, 'cross-tab': yEvents.cross, 'idb-abort': zEvent }

  step = 'lost-ack-durable'
  const pendingTargets = await waitFor('lost-ack-unreceipted', async () => {
    const targets = await observe(A)
    const find = (label) => targets.find((entry) => entry.browser_id === expected[label].browserId)
    return find('late-save')?.acknowledged && find('cross-tab')?.acknowledged ? targets : null
  }, STEP_MS, 1000)
  const lostTarget = pendingTargets.find((entry) => entry.browser_id === y1socket.browserId)
  const abortTarget = pendingTargets.find((entry) => entry.browser_id === z1socket.browserId)
  check(lostTarget.acknowledged === false && lostTarget.operation_id === result.operation_id && lostTarget.cursor === yEvents.lost.cursor
    && lostTarget.epoch === yEvents.lost.cleanup_epoch, 'lost-ack-event-committed-without-receipt')
  check(abortTarget.acknowledged === false && abortTarget.cursor === zEvent.cursor, 'idb-abort-event-without-receipt')

  step = 'late-release'
  const mutationsBefore = x1doc.mutations.length
  await x1.evaluate(() => window.__hfLateWrite.release())
  const lateWrite = await waitFor('late-write-outcome', () => x1.evaluate(() => {
    const entry = window.__hfLateWrite.entry
    const tx = entry.transactions[0]
    return entry.delivered && tx?.outcome ? { ...tx, count: entry.transactions.length } : null
  }))
  check(lateWrite.count === 1 && lateWrite.mode === 'readwrite' && lateWrite.stores === 'cleanup,unsynced' && lateWrite.targetTombstoneRead
    && lateWrite.outcome === 'abort' && lateWrite.unsyncedPuts === 0 && lateWrite.metadataPuts === 0, 'late-unmount-write-refused-by-tombstone')
  let delivery = 'released'
  try {
    await x1doc.cdp.send('Fetch.continueResponse', { requestId: held.requestId })
  } catch {
    delivery = 'cancelled'
  }
  if (delivery === 'released' && held.networkId) await waitFor('late-save-network-settled', () => net.get(held.networkId))
  await sleep(AUTOSAVE_MS + 3000)
  const afterLate = await readDurable(x1)
  check(committedCleanup(afterLate, A, x1socket.browserId, xEvent), 'late-save-no-resurrected-buffer')
  const destinationAfter = afterLate.buffer(destinationKey)
  check(destinationAfter?.payload === destinationBefore.payload && destinationAfter.updatedAt === destinationBefore.updatedAt
    && await sourceEditor(x1).inputValue() === destinationMarker && new URL(x1.url()).pathname === '/records/new', 'late-save-destination-workspace-intact')
  check(x1doc.mutations.slice(mutationsBefore).length === 0 && x1doc.frames.filter((frame) => frame.type === 'ack').length === 1
    && x1doc.sockets.length === 1 && x1socket.closedAt === null, 'late-save-no-extra-save-publish-or-ack')
  const lateOutcome = delivery === 'released' ? net.get(held.networkId) : 'cancelled'
  check(lateOutcome === 'finished' || lateOutcome === 'canceled' || lateOutcome === 'cancelled',
    lateOutcome === 'finished' ? 'late-save-response-delivered-after-cleanup' : 'late-save-response-abandoned-after-unmount')

  step = 'comparison-after-purge'
  await comparison.afterPurge(result)

  step = 'lost-ack-retry'
  const y1Sockets = y1doc.sockets.length
  const retryAt = now()
  await syncBanner(y1).getByRole('button', { name: '重试同步' }).click()
  const y1retry = await openSocket(y1doc, 'lost-ack-retry', y1Sockets + 1)
  check(y1retry.browserId === y1socket.browserId && y1retry.cursor === yEvents.lost.cursor, 'lost-ack-retry-same-browser-durable-cursor')
  const replay = await receiveCleanup(y1doc, 'lost-ack-replay', y1retry, A, retryAt)
  check(sameEvent(replay.event, yEvents.lost), 'lost-ack-original-event-replayed-at-equal-cursor')
  await sentAck(y1doc, 'lost-ack-replay', y1retry, yEvents.lost, replay.t)
  await waitFor('lost-ack-banner-cleared', async () => await syncBanner(y1).count() === 0)
  check(await y1.evaluate(() => window.__hfTransport.dropped.length) === 1, 'lost-ack-fault-one-shot')

  step = 'idb-abort-retry'
  const zRetryReconciles = z1doc.reconciles.length
  const z1Sockets = z1doc.sockets.length
  const zRetryAt = now()
  await syncBanner(z1).getByRole('button', { name: '重试同步' }).click()
  const zReconcile = await waitFor('idb-abort-retry-reconcile', () => z1doc.reconciles.slice(zRetryReconciles).find((entry) => entry.status !== null && reconcileIncludes(entry, A)))
  check(zReconcile.status === 200 && zReconcile.browserId === z1socket.browserId && zReconcile.result?.invalidate?.includes(A)
    && !zReconcile.result.allowed?.includes(A), 'idb-abort-retry-reconcile-invalidates-purged-record')
  const zRetry = await openSocket(z1doc, 'idb-abort-retry', z1Sockets + 1)
  check(zRetry.browserId === z1socket.browserId && zRetry.cursor === null, 'idb-abort-retry-same-browser-no-cursor')
  const zReplay = await receiveCleanup(z1doc, 'idb-abort-replay', zRetry, A, zRetryAt)
  check(sameEvent(zReplay.event, zEvent), 'idb-abort-original-event-replayed')
  await sentAck(z1doc, 'idb-abort-replay', zRetry, zEvent, zReplay.t)
  await waitFor('idb-abort-banner-cleared', async () => await syncBanner(z1).count() === 0)
  check(committedCleanup(await waitFor('idb-abort-committed', async () => {
    const state = await readDurable(z1)
    return state.cursor(actorId, z1socket.browserId) === zEvent.cursor ? state : null
  }), A, z1socket.browserId, zEvent), 'idb-abort-committed-after-replay')
  check(await z1.evaluate(() => window.__hfIdbAbort.injections) === 1, 'idb-abort-fault-one-shot')

  step = 'durable-receipts'
  const final = await waitFor('all-receipts', async () => {
    const targets = await observe(A)
    return Object.values(expected).every((socket) => targets.find((entry) => entry.browser_id === socket.browserId)?.acknowledged === true) ? targets : null
  }, STEP_MS, 1000)
  for (const [label, socket] of Object.entries(expected)) {
    const target = final.find((entry) => entry.browser_id === socket.browserId)
    check(target.user_id === actorId && target.registered_at === registeredAt[label] && target.operation_id === result.operation_id
      && target.cursor === events[label].cursor && target.epoch === events[label].cleanup_epoch, `${label}-receipt-joins-original-target-event`)
  }
  const yFinal = await readDurable(y1)
  check(committedCleanup(yFinal, A, y1socket.browserId, yEvents.lost) && yFinal.cursor(actorId, y2socket.browserId) === yEvents.cross.cursor,
    'tab-context-idb-agrees-with-receipts')

  step = 'preservation'
  check(yFinal.buffer(`${other.userId}:new`)?.payload === otherBefore.payload && yFinal.buffer(`${other.userId}:new`).updatedAt === otherBefore.updatedAt,
    'other-user-local-draft-preserved')
  check(yFinal.buffer(`${actorId}:new`)?.payload === unrelatedBefore.payload && yFinal.buffer(`${actorId}:new`).updatedAt === unrelatedBefore.updatedAt
    && yFinal.generation(actorId) === generationBefore, 'same-user-unrelated-draft-preserved')
  const cAfter = await api(y1, 'GET', `/api/records/${C}`)
  check(cAfter.status === 200 && canonical(cAfter.json) === canonical(cRead.json), 'unrelated-record-unchanged')
  const aAfter = await api(y1, 'GET', `/api/records/${A}`)
  check(aAfter.status === 404, 'purged-owner-record-unreadable')
  for (const doc of [x1doc, y1doc, y2doc, z1doc]) check(doc.pageErrors === 0, `${doc.label}-no-page-errors`)

  step = 'identities'
  const [opened] = await Promise.all([contextY.waitForEvent('page'), y1.evaluate(() => { window.open('/records', '_blank') })])
  const openedDoc = await instrument(contextY, opened, 'opener')
  const openedSocket = await waitFor('opener-socket', () => openedDoc.sockets[0], STEP_MS)
  check(openedSocket.browserId !== y1socket.browserId && openedSocket.browserId !== y2socket.browserId && openedSocket.cursor === null,
    'opened-document-independent-identity')
  await settleAssets()
  await opened.close({ runBeforeUnload: false })
  const y1Before = y1doc.sockets.length
  await y1.reload()
  const reloaded = await openSocket(y1doc, 'reloaded', y1Before + 1)
  check(reloaded.browserId !== y1socket.browserId && reloaded.cursor === null, 'reloaded-document-independent-identity')

  step = 'disabled-endpoints'
  const finalPage = await contextX.newPage()
  await instrument(contextX, finalPage, 'retained')
  const retainedRead = finalPage.waitForResponse((item) => item.request().method() === 'GET' && new URL(item.url()).pathname === `/api/records/${B}`)
  await finalPage.goto(`${origin}/records/${B}`)
  check((await retainedRead).status() === 200, 'retained-record-ui-loaded')
  await waitFor('retained-ui-settled', async () => await finalPage.getByText('正在加载页面…', { exact: true }).count() === 0
    && await finalPage.getByText('正在加载运维记录', { exact: true }).count() === 0)
  check(await finalPage.getByText('记录不存在', { exact: true }).count() === 0 && await finalPage.getByText('记录访问已撤销', { exact: true }).count() === 0,
    'retained-record-ui-open')
  // B's two evidence materials (copied and newly derived result) must both be rendered and
  // openable, not still pending, before the screenshot.
  const materials = finalPage.locator('ul.record-materials').first()
  await waitFor('retained-materials-rendered', async () => {
    const evidence = materials.locator('li.record-material').filter({ hasText: '系统证据' })
    return await materials.isVisible() && await evidence.count() === 2
      && await evidence.getByRole('link', { name: '查看证据', exact: true }).count() === 2
      && await materials.locator('.record-material__meta').filter({ hasText: /^(读取中|确认中)$/ }).count() === 0
      && await materials.locator('.record-material--stale, .record-material__stale').count() === 0
  }, STEP_MS, 250)
  check(true, 'retained-both-evidence-materials-rendered')
  await finalPage.screenshot({ path: 'browser.png', fullPage: true })
  check(statSync('browser.png').size > 0, 'retained-record-screenshot-captured')
  for (const recordId of [B, C]) {
    for (const route of ['permanent-delete-preview', 'permanent-delete']) {
      const response = await api(finalPage, 'POST', `/api/records/${recordId}/${route}`, {})
      check(response.status === 503 && canonical(response.json) === DISABLED_BODY, `${recordId === B ? 'retained' : 'unrelated'}-${route}-503-unavailable`)
    }
  }

  step = 'logout'
  await y1.locator('.tp-user button.tp-avatar').click()
  await y1.locator('.tp-user__menu').getByRole('menuitem', { name: '退出登录', exact: true }).click()
  await y1.waitForURL((url) => url.pathname === '/login')
  const loggedOut = await waitFor('logout-cleared', async () => {
    const state = await readDurable(y1)
    return state.userBuffers(actorId).length === 0 ? state : null
  })
  check(BigInt(loggedOut.generation(actorId)) > BigInt(generationBefore) && sameEvent(loggedOut.tombstone(actorId, A)?.event, yEvents.lost)
    && loggedOut.buffer(`${other.userId}:new`)?.payload === otherBefore.payload, 'logout-clears-only-own-buffers-keeps-tombstone')

  await settleAssets()
  await contextY.close()
  await contextZ.close()
  await contextX.close()
}

// ---- run ------------------------------------------------------------------------------------
async function doc_body(cdp, requestId) {
  try {
    const { body, base64Encoded } = await cdp.send('Fetch.getResponseBody', { requestId })
    return JSON.parse(Buffer.from(body, base64Encoded ? 'base64' : 'utf8').toString('utf8'))
  } catch {
    return null
  }
}

async function main() {
  step = 'initial'
  readInitial(parseLine(await nextLine(), 'invalid-initial'))

  step = 'launch'
  const require = createRequire(new URL('../../../web/package.json', import.meta.url))
  const { chromium } = require('@playwright/test')
  const tmp = `/proc/${process.pid}/cwd/browser-tmp`
  const tmpStat = lstatSync('browser-tmp')
  check(tmpStat.isDirectory() && !tmpStat.isSymbolicLink() && (tmpStat.mode & 0o077) === 0 && tmpStat.uid === process.getuid(), 'browser-temp-private')
  const home = join(tmp, 'home')
  mkdirSync(home, { recursive: true, mode: 0o700 })
  process.env.TMPDIR = tmp
  browser = await chromium.launch({
    headless: true,
    args: ['--no-proxy-server'],
    env: {
      PATH: process.env.PATH ?? '/usr/bin:/bin', TMPDIR: tmp, HOME: home,
      XDG_CONFIG_HOME: join(home, 'config'), XDG_CACHE_HOME: join(home, 'cache'), XDG_DATA_HOME: join(home, 'data'),
    },
  })
  check(browser.isConnected(), 'real-chromium-launched')

  const plain = await plainRecordCase()
  await comparisonCase(plain)

  step = 'lifecycle'
  await verifyBrowserLifecycle({ browser, base, username, password, actorId, check, newContext })

  step = 'bundle'
  await settleAssets()
  verifyAssets()
  password = ''
  await browser.close()
  browser = null
}

function failureLine(error) {
  const clean = (value) => String(value).replace(/[^A-Za-z0-9_.-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 80) || 'unknown'
  const where = error?.label ? `${step}.${error.label}` : step
  const kind = error instanceof CheckError || error instanceof ProtocolError ? error.name : (error?.name ?? 'Error')
  return `BROWSER_FAILURE ${clean(where)} ${clean(kind)}\n`
}

const watchdog = setTimeout(() => {
  process.stderr.write(failureLine(new CheckError('run-deadline')))
  process.exit(1)
}, RUN_DEADLINE_MS)
try {
  await main()
  clearTimeout(watchdog)
  process.stdout.write(`${JSON.stringify({ action: 'complete', status: 'PASS', checks })}\n`, () => process.exit(0))
} catch (error) {
  clearTimeout(watchdog)
  password = ''
  process.stderr.write(failureLine(error))
  await browser?.close().catch(() => undefined)
  process.exit(1)
}
