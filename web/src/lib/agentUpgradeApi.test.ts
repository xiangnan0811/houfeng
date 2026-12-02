import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  AgentUpgradeResponseError,
  classifyAgentUpgradeError,
  createAgentUpgradeBatch,
  decodeAgentUpgradeBatch,
  getAgentUpgradeBatch,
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
