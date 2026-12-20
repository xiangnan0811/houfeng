import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  AgentUpgradeResponseError,
  classifyAgentReleaseSourceError,
  classifyAgentUpgradeError,
  createAgentUpgradeBatch,
  decodeAgentReleaseSourceState,
  decodeAgentUpgradeBatch,
  getAgentReleaseSource,
  getAgentUpgradeBatch,
  saveAgentReleaseSource,
  issueAgentUpgradeSetupCommand,
  postAgentUpgradeAction,
} from './agentUpgradeApi'
import { ApiError } from './apiRequest'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

const BATCH = {
  id: 'batch_1',
  version: 'v1.30.0',
  state: 'running',
  revision: 3,
  wave: 1,
  wave_size: 2,
  targets: [{
    instance_id: 'mi_001',
    name: 'Tokyo',
    current_version: 'v1.29.1',
    arch: 'amd64',
    target_digest: 'abc',
    rollback_version: 'v1.29.1',
    wave: 1,
    state: 'issued',
    attempt_id: 'attempt-1',
  }],
  audit: [{ at: '2026-08-20T09:00:00Z', actor: 'operator', action: 'create' }],
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('agent upgrade wire decoding', () => {
  it('normalizes omitted nullable target evidence instead of inventing values', () => {
    const batch = decodeAgentUpgradeBatch(BATCH)
    expect(batch.targets[0]).toMatchObject({
      reason: '',
      live_sequence: null,
      batch_sequence: null,
      confirmed_at: null,
    })
    expect(batch.allowed_actions).toBeNull()
  })

  it('rejects a batch without identity or with a non-integer revision', () => {
    expect(() => decodeAgentUpgradeBatch({ ...BATCH, id: '' })).toThrow(AgentUpgradeResponseError)
    expect(() => decodeAgentUpgradeBatch({ ...BATCH, revision: '3' })).toThrow(AgentUpgradeResponseError)
  })

  it('reports a malformed success body as unavailable data rather than an empty batch', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ batches: 'nope' })))
    const failure = await getAgentUpgradeBatch('batch_1').catch(classifyAgentUpgradeError)
    expect(failure).toMatchObject({ kind: 'malformed' })
  })
})

describe('agent upgrade writes', () => {
  it('sends the preview digest and the caller-owned idempotency key when creating a batch', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(BATCH))
    vi.stubGlobal('fetch', fetchMock)
    const selection = { instance_ids: ['mi_001'], version: 'v1.30.0', canary_ids: ['mi_001'], wave_size: 1 }

    await createAgentUpgradeBatch(selection, 'digest-1', 'key-1')

    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(path).toBe('/api/agent-upgrades/batches')
    expect(init.method).toBe('POST')
    expect((init.headers as Record<string, string>)['Idempotency-Key']).toBe('key-1')
    expect(JSON.parse(String(init.body))).toEqual({ ...selection, preview_digest: 'digest-1' })
  })

  it('posts batch actions with the observed revision', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(BATCH))
    vi.stubGlobal('fetch', fetchMock)

    await postAgentUpgradeAction('batch/1', { action: 'rollback', revision: 3, instance_id: 'mi_001', reason: 'bad' }, 'key-2')

    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(path).toBe('/api/agent-upgrades/batches/batch%2F1/actions')
    expect(JSON.parse(String(init.body))).toEqual({ action: 'rollback', revision: 3, instance_id: 'mi_001', reason: 'bad' })
  })

  it('requests a setup command for one instance with no body and decodes the command and expiry', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ command: 'curl … | sudo sh', expires_at: '2026-08-20T09:10:00Z' }))
    vi.stubGlobal('fetch', fetchMock)

    await expect(issueAgentUpgradeSetupCommand('mi/001')).resolves.toEqual({
      command: 'curl … | sudo sh',
      expires_at: '2026-08-20T09:10:00Z',
      release_source_revision: null,
    })
    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(path).toBe('/api/agent-upgrades/hosts/mi%2F001/setup-command')
    expect(init.method).toBe('POST')
    expect(init.body).toBeUndefined()
  })

  it('refuses a setup command without a usable command or expiry', async () => {
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(jsonResponse({ command: ' ', expires_at: '2026-08-20T09:10:00Z' }))
      .mockResolvedValueOnce(jsonResponse({ command: 'curl', expires_at: 'soon' })))

    await expect(issueAgentUpgradeSetupCommand('mi_001')).rejects.toBeInstanceOf(AgentUpgradeResponseError)
    await expect(issueAgentUpgradeSetupCommand('mi_001')).rejects.toBeInstanceOf(AgentUpgradeResponseError)
  })
})

describe('classifyAgentUpgradeError', () => {
  it('fails closed on a disabled Center and treats conflicts as stale', () => {
    expect(classifyAgentUpgradeError(new ApiError(503, 'x', { code: 'upgrade_unavailable' })).kind).toBe('unavailable')
    expect(classifyAgentUpgradeError(new ApiError(409, 'stale revision', { code: 'upgrade_conflict' }))).toMatchObject({
      kind: 'conflict',
      message: expect.stringContaining('stale revision'),
    })
    expect(classifyAgentUpgradeError(new ApiError(404, 'Request failed: 404')).kind).toBe('not_found')
    expect(classifyAgentUpgradeError(new TypeError('Failed to fetch')).kind).toBe('network')
  })
})

const SOURCE = {
  revision: 3,
  policy: { mode: 'proxy', proxy: 'https://mirror.example.com/gh' },
  effective: { mode: 'proxy', proxy: 'https://mirror.example.com/gh' },
  capability: 'direct_only',
  observed_source: 'direct',
  observed_at: '2026-08-20T09:00:00Z',
  cache: { bytes: 10, limit_bytes: 100, hits: 1, misses: 2, last_error: 'timeout' },
}

describe('agent release source', () => {
  it('decodes inheritance as a null policy and keeps an unreported cache availability unknown', () => {
    const state = decodeAgentReleaseSourceState({ ...SOURCE, policy: null, effective: { mode: 'direct' }, observed_source: '', observed_at: null })
    expect(state.policy).toBeNull()
    expect(state.effective).toEqual({ mode: 'direct' })
    expect(state.cache.available).toBeNull()
    expect(decodeAgentReleaseSourceState({ ...SOURCE, cache: { ...SOURCE.cache, available: false } }).cache.available).toBe(false)
  })

  it('fails closed on sources, capabilities and evidence it cannot interpret', () => {
    for (const body of [
      { ...SOURCE, policy: undefined },
      { ...SOURCE, effective: { mode: 'ftp' } },
      { ...SOURCE, effective: { mode: 'proxy', proxy: 'http://mirror.example.com' } },
      { ...SOURCE, effective: { mode: 'direct', proxy: 'https://mirror.example.com' } },
      { ...SOURCE, capability: 'maybe' },
      { ...SOURCE, observed_source: 'mirror' },
      { ...SOURCE, observed_at: 'yesterday' },
      { ...SOURCE, cache: { ...SOURCE.cache, bytes: -1 } },
      { ...SOURCE, cache: { ...SOURCE.cache, available: 'no' } },
    ]) {
      expect(() => decodeAgentReleaseSourceState(body)).toThrow(AgentUpgradeResponseError)
    }
  })

  it('reads and saves the global and host scopes at the observed revision', async () => {
    const fetchMock = vi.fn().mockImplementation(async () => jsonResponse(SOURCE))
    vi.stubGlobal('fetch', fetchMock)

    await getAgentReleaseSource()
    await getAgentReleaseSource('mi/001')
    await saveAgentReleaseSource(undefined, 0, { mode: 'direct' })
    await saveAgentReleaseSource('mi_001', 3, null)

    const calls = fetchMock.mock.calls as Array<[string, RequestInit | undefined]>
    expect(calls.map(([path, init]) => `${init?.method ?? 'GET'} ${path}`)).toEqual([
      'GET /api/agent-upgrades/release-source',
      'GET /api/agent-upgrades/hosts/mi%2F001/release-source',
      'PUT /api/agent-upgrades/release-source',
      'PUT /api/agent-upgrades/hosts/mi_001/release-source',
    ])
    expect(JSON.parse(String(calls[2]![1]!.body))).toEqual({ revision: 0, policy: { mode: 'direct' } })
    expect(JSON.parse(String(calls[3]![1]!.body))).toEqual({ revision: 3, policy: null })
  })

  it('never sends a reset for the global scope', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    expect(() => saveAgentReleaseSource(undefined, 2, null)).toThrow(AgentUpgradeResponseError)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('reports a stale revision as a conflict and leaves a disabled Center unavailable', () => {
    expect(classifyAgentReleaseSourceError(new ApiError(409, 'stale', { code: 'upgrade_conflict' }), 'host')).toMatchObject({
      kind: 'conflict',
      message: expect.stringContaining('修订已变化'),
    })
    expect(classifyAgentReleaseSourceError(new ApiError(503, 'off', { code: 'upgrade_unavailable' }), 'global').kind).toBe('unavailable')
    const proxyRejected = classifyAgentReleaseSourceError(new ApiError(400, 'invalid request', { code: 'invalid_request' }), 'global', 'proxy')
    expect(proxyRejected.message).toContain('代理地址')
    expect(proxyRejected.message).not.toContain('invalid request')
    const centerRejected = classifyAgentReleaseSourceError(new ApiError(400, 'invalid request', { code: 'invalid_request' }), 'global', 'center')
    expect(centerRejected.message).not.toContain('代理')
    expect(classifyAgentReleaseSourceError(new ApiError(400, 'HTTPS is required', { code: 'upgrade_setup_https_required' }), 'global', 'center').message)
      .toContain('Center 公开地址不是 HTTPS')
  })

  it('decodes the command revision and newest-first policy history', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ command: 'curl', expires_at: '2026-08-20T09:10:00Z', release_source_revision: 4 })))
    await expect(issueAgentUpgradeSetupCommand('mi_001')).resolves.toMatchObject({ release_source_revision: 4 })

    const state = decodeAgentReleaseSourceState({
      ...SOURCE,
      history: [
        { revision: 2, actor: 'bob', at: '2026-08-19T09:00:00Z', policy: { mode: 'center' } },
        { revision: 3, actor: 'alice', at: '2026-08-20T09:00:00Z', policy: null },
      ],
    })
    expect(state.history.map((entry) => [entry.revision, entry.policy])).toEqual([[3, null], [2, { mode: 'center' }]])
    expect(() => decodeAgentReleaseSourceState({ ...SOURCE, history: [{ revision: 1, actor: 'a', at: 'later', policy: null }] }))
      .toThrow(AgentUpgradeResponseError)
  })
})
