import { describe, expect, it } from 'vitest'

import { ApiError } from './apiRequest'
import { backupDownloadPath, backupErrorMessage, parseBackupStatus } from './backupApi'

const SHA = 'a'.repeat(64)

function raw(overrides: Record<string, unknown> = {}) {
  return {
    policy: { enabled: true, time: '04:00', keep: 3 },
    running: false,
    pending: false,
    next_at: '2026-12-20T20:00:00Z',
    error: '',
    archives: [
      { id: 'houfeng-20261218T200000Z-daily-0000000000000001.age', kind: 'daily', created_at: '2026-12-18T20:00:00Z', bytes: 10, sha256: SHA },
      { id: 'houfeng-20261219T080000Z-manual-0000000000000002.age', kind: 'manual', created_at: '2026-12-19T08:00:00Z', bytes: 20, sha256: SHA },
    ],
    ...overrides,
  }
}

describe('parseBackupStatus', () => {
  it('maps empty next_at and error to null and orders archives newest first', () => {
    const status = parseBackupStatus(raw({ next_at: '', error: '  ' }))
    expect(status.next_at).toBeNull()
    expect(status.error).toBeNull()
    expect(status.archives.map((archive) => archive.kind)).toEqual(['manual', 'daily'])
  })

  it.each([
    ['unknown kind', raw({ archives: [{ id: 'x.age', kind: 'weekly', created_at: '2026-12-18T20:00:00Z', bytes: 1, sha256: SHA }] })],
    ['uppercase sha', raw({ archives: [{ id: 'x.age', kind: 'daily', created_at: '2026-12-18T20:00:00Z', bytes: 1, sha256: 'A'.repeat(64) }] })],
    ['path in id', raw({ archives: [{ id: '../x.age', kind: 'daily', created_at: '2026-12-18T20:00:00Z', bytes: 1, sha256: SHA }] })],
    ['bad time', raw({ policy: { enabled: true, time: '24:00', keep: 3 } })],
    ['zero keep', raw({ policy: { enabled: true, time: '04:00', keep: 0 } })],
    ['missing archives', raw({ archives: null })],
  ])('rejects %s as malformed instead of rendering it', (_label, body) => {
    expect(() => parseBackupStatus(body)).toThrow(expect.objectContaining({ code: 'backup_malformed' }))
  })
})

describe('backupErrorMessage', () => {
  it('shows safe Chinese host text for conflicts and validation errors', () => {
    expect(backupErrorMessage(new ApiError(409, '已有备份正在运行'), 'run')).toBe('已有备份正在运行')
    expect(backupErrorMessage(new ApiError(400, '保留份数超出范围'), 'save')).toBe('保留份数超出范围')
  })

  it('replaces raw non-Chinese host text with fixed copy', () => {
    expect(backupErrorMessage(new ApiError(409, 'EBUSY lock held by pid 42'), 'run')).toBe('已有备份在进行或排队。')
    expect(backupErrorMessage(new ApiError(500, '内部错误详情'), 'read')).toBe('备份状态暂时无法读取。')
  })

  it('names the unavailable host service', () => {
    const error = new ApiError(503, '备份服务不可用', { code: 'backup_service_unavailable' })
    expect(backupErrorMessage(error, 'save')).toBe('宿主机备份服务不可用。')
  })
})

describe('backupDownloadPath', () => {
  it('keeps the archive file name as one encoded path segment', () => {
    expect(backupDownloadPath('houfeng-a b.age')).toBe('/api/settings/backups/houfeng-a%20b.age/download')
  })
})
