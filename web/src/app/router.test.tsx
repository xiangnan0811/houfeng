import { matchRoutes } from 'react-router-dom'
import { describe, expect, it } from 'vitest'

import * as commandAuditPageModule from '../pages/CommandAuditPage'
import { appRoutes } from './router'
import { RequireAuth } from './RequireAuth'

describe('appRoutes error recovery', () => {
  it('provides an error element for protected route failures', () => {
    const matches = matchRoutes(appRoutes, '/events')

    expect(matches).not.toBeNull()
    expect(matches?.some(({ route }) => route.errorElement != null)).toBe(true)
  })
})

describe('command audit route', () => {
  it('keeps the lazy page module named-only like the other routes', () => {
    expect('default' in commandAuditPageModule).toBe(false)
  })

  it('is registered below the private route boundary', () => {
    const matches = matchRoutes(appRoutes, '/command-audit')

    expect(matches).not.toBeNull()
    expect(matches?.some(({ route }) => route.path === 'command-audit')).toBe(true)
    expect(matches?.some(({ route }) => {
      const element = route.element as { type?: unknown } | undefined
      return element?.type === RequireAuth
    })).toBe(true)
  })
})

describe('record inbox route', () => {
  it('is registered below the private route boundary', () => {
    const matches = matchRoutes(appRoutes, '/record-inbox')

    expect(matches).not.toBeNull()
    expect(matches?.some(({ route }) => route.path === 'record-inbox')).toBe(true)
    expect(matches?.some(({ route }) => {
      const element = route.element as { type?: unknown } | undefined
      return element?.type === RequireAuth
    })).toBe(true)
  })
})

describe('record workspace routes', () => {
  it('keeps static new ahead of the dynamic record id', () => {
    const created = matchRoutes(appRoutes, '/records/new')
    const compare = matchRoutes(appRoutes, '/records/compare')
    const trash = matchRoutes(appRoutes, '/records/trash')
    const detail = matchRoutes(appRoutes, '/records/rec_001')
    const edit = matchRoutes(appRoutes, '/records/rec_001/edit')
    const revision = matchRoutes(appRoutes, '/records/rec_001/revisions/rrv_001')

    expect(created?.some(({ route }) => route.path === 'records/new')).toBe(true)
    expect(compare?.some(({ route }) => route.path === 'records/compare')).toBe(true)
    expect(compare?.some(({ route }) => route.path === 'records/:recordId')).toBe(false)
    expect(trash?.some(({ route }) => route.path === 'records/trash')).toBe(true)
    expect(trash?.some(({ route }) => route.path === 'records/:recordId')).toBe(false)
    expect(detail?.some(({ route }) => route.path === 'records/:recordId')).toBe(true)
    expect(edit?.some(({ route }) => route.path === 'records/:recordId/edit')).toBe(true)
    expect(revision?.some(({ route }) => route.path === 'records/:recordId/revisions/:revisionId')).toBe(true)
    expect(created?.some(({ route }) => route.path === 'records/:recordId')).toBe(false)
  })

  it('stays below the private route boundary', () => {
    const matches = matchRoutes(appRoutes, '/records/new')
    expect(matches?.some(({ route }) => {
      const element = route.element as { type?: unknown } | undefined
      return element?.type === RequireAuth
    })).toBe(true)
  })
})

describe('subject activity routes', () => {
  it('registers all nine subject variants ahead of detail catch-alls', () => {
    const cases: Array<[string, string, string]> = [
      ['/vps/vps_001/activity', 'vps/:vpsId/activity', 'vps/:vpsId'],
      ['/vps/vps_001/records', 'vps/:vpsId/records', 'vps/:vpsId'],
      ['/vps/vps_001/evidence', 'vps/:vpsId/evidence', 'vps/:vpsId'],
      ['/monitoring/mi_001/activity', 'monitoring/:monitoringInstanceId/activity', 'monitoring/:monitoringInstanceId'],
      ['/monitoring/mi_001/records', 'monitoring/:monitoringInstanceId/records', 'monitoring/:monitoringInstanceId'],
      ['/monitoring/mi_001/evidence', 'monitoring/:monitoringInstanceId/evidence', 'monitoring/:monitoringInstanceId'],
      ['/targets/tg_001/activity', 'targets/:targetId/activity', 'targets/:targetId'],
      ['/targets/tg_001/records', 'targets/:targetId/records', 'targets/:targetId'],
      ['/targets/tg_001/evidence', 'targets/:targetId/evidence', 'targets/:targetId'],
    ]

    for (const [path, expected, catchAll] of cases) {
      const matches = matchRoutes(appRoutes, path)
      expect(matches?.some(({ route }) => route.path === expected), path).toBe(true)
      expect(matches?.some(({ route }) => route.path === catchAll), path).toBe(false)
      expect(matches?.some(({ route }) => {
        const element = route.element as { type?: unknown } | undefined
        return element?.type === RequireAuth
      }), path).toBe(true)
    }
  })

  it('keeps VPS detail as the catch-all after activity views', () => {
    const vpsDetail = matchRoutes(appRoutes, '/vps/vps_001')
    expect(vpsDetail?.some(({ route }) => route.path === 'vps/:vpsId')).toBe(true)
  })
})

describe('agent upgrade routes', () => {
  it('resolves upgrade history and batches ahead of monitoring instance detail', () => {
    for (const [path, expected] of [
      ['/monitoring/upgrades', 'monitoring/upgrades'],
      ['/monitoring/upgrades/batch_1', 'monitoring/upgrades/:batchId'],
    ]) {
      const matches = matchRoutes(appRoutes, path!)
      expect(matches?.some(({ route }) => route.path === expected), path).toBe(true)
      expect(matches?.some(({ route }) => route.path === 'monitoring/:monitoringInstanceId'), path).toBe(false)
    }
  })
})

describe('evidence snapshot route', () => {
  it('is protected and not swallowed by record or wildcard routes', () => {
    const matches = matchRoutes(appRoutes, '/evidence/evs_9')
    expect(matches?.some(({ route }) => route.path === 'evidence/:evidenceId')).toBe(true)
    expect(matches?.some(({ route }) => route.path === 'records/:recordId')).toBe(false)
    expect(matches?.some(({ route }) => route.path === '*')).toBe(false)
    expect(matches?.some(({ route }) => {
      const element = route.element as { type?: unknown } | undefined
      return element?.type === RequireAuth
    })).toBe(true)
  })
})
