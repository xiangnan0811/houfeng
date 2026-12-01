import { describe, expect, it } from 'vitest'

import type { AgentUpgradeBatch, AgentUpgradeBatchTarget } from '../../lib/agentUpgradeApi'
import {
  BATCH_ACTIONS,
  TARGET_ACTIONS,
  batchActions,
  blockedActions,
  countBatchTargets,
  releaseExceptions,
  targetActions,
} from './agentUpgradePresentation'

function target(instanceId: string, wave: number, state: string, overrides: Partial<AgentUpgradeBatchTarget> = {}): AgentUpgradeBatchTarget {
  return {
    instance_id: instanceId,
    name: instanceId,
    current_version: 'v1.29.1',
    observed_version: '',
    arch: 'amd64',
    target_digest: 'digest',
    rollback_version: 'v1.29.1',
    wave,
    state,
    reason: '',
    attempt_id: '',
    live_sequence: null,
    batch_sequence: null,
    confirmed_at: null,
    attempts: [],
    attempts_truncated: false,
    allowed_actions: [],
    action_requires_reason: [],
    action_reasons: {},
    ...overrides,
  }
}

function batch(state: string, wave: number, targets: AgentUpgradeBatchTarget[], overrides: Partial<AgentUpgradeBatch> = {}): AgentUpgradeBatch {
  return {
    id: 'b1',
    version: 'v1.30.0',
    state,
    revision: 4,
    wave,
    wave_size: 1,
    created_at: '2026-08-20T09:00:00Z',
    rollback_source_id: '',
    targets,
    audit: [],
    allowed_actions: [],
    action_requires_reason: [],
    action_reasons: {},
    ...overrides,
  }
}

describe('Center-authorised actions', () => {
  it('offers exactly the known actions Center allows, in a stable order', () => {
    const value = batch('running', 1, [], { allowed_actions: ['cancel', 'unknown', 'release_wave'] })
    expect(batchActions(value)).toEqual(['release_wave', 'cancel'])
    expect(targetActions(target('a', 1, 'failed', { allowed_actions: ['rollback', 'retry'] }))).toEqual(['retry', 'rollback'])
  })

  it('fails closed when Center did not state availability, even where a local rule would allow it', () => {
    const succeeded = target('a', 1, 'succeeded', { allowed_actions: null })
    expect(batchActions(batch('running', 1, [succeeded], { allowed_actions: null }))).toEqual([])
    expect(targetActions(succeeded)).toEqual([])
  })

  it('lists blocked actions with Center reason codes but never an allowed one', () => {
    const value = batch('paused', 1, [], {
      allowed_actions: ['cancel'],
      action_reasons: { resume: 'targets_unresolved', cancel: 'ignored', other: 'x' },
    })
    expect(blockedActions(value, BATCH_ACTIONS)).toEqual([{ action: 'resume', reason: 'targets_unresolved' }])
    expect(blockedActions(target('a', 1, 'failed', { action_reasons: { retry: 'no_terminal_proof' } }), TARGET_ACTIONS))
      .toEqual([{ action: 'retry', reason: 'no_terminal_proof' }])
  })
})

describe('releaseExceptions', () => {
  it('never treats a failed canary as an ordinary-wave exception', () => {
    const canary = target('a', 1, 'failed', { reason: 'not_started' })
    const ordinary = target('b', 2, 'failed', { reason: 'rolled_back' })
    const later = target('c', 3, 'failed')
    expect(releaseExceptions(batch('paused', 2, [canary, ordinary, later]))).toEqual([ordinary])
  })
})

describe('countBatchTargets', () => {
  it('counts awaiting-reconciliation permits as unresolved', () => {
    const counts = countBatchTargets([target('a', 1, 'uncertain'), target('b', 1, 'issued'), target('c', 2, 'pending')])
    expect(counts).toMatchObject({ unresolved: 2, uncertain: 1, pending: 1, total: 3 })
  })
})
