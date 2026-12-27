import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { BackupSettingsSection } from './BackupSettingsSection'

const SHA = '0123456789abcdef'.repeat(4)
const DAILY_ID = 'houfeng-20261218T200000Z-daily-00000000000000aa.age'
const MANUAL_ID = 'houfeng-20261219T020000Z-manual-00000000000000bb.age'

const STATUS = {
  policy: { enabled: true, time: '04:00', keep: 3 },
  running: false,
  pending: false,
  next_at: '2026-12-19T20:00:00Z',
  error: '',
  archives: [
    { id: DAILY_ID, kind: 'daily', created_at: '2026-12-18T20:00:00Z', bytes: 5 * 1024 * 1024, sha256: SHA },
    { id: MANUAL_ID, kind: 'manual', created_at: '2026-12-19T02:00:00Z', bytes: 2048, sha256: 'f'.repeat(64) },
  ],
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

type Call = { url: string; method: string; body: unknown }

function stubFetch(handler: (call: Call) => Response) {
  const calls: Call[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const call = { url, method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined }
    calls.push(call)
    return handler(call)
  }))
  return calls
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** 向导一次只显示一步，按步骤名跳转。 */
function guideStep(name: string) {
  fireEvent.click(within(screen.getByRole('dialog', { name: '灾难恢复向导' })).getByRole('button', { name: new RegExp(`^\\d${name}$`) }))
}

describe('BackupSettingsSection', () => {
  it('explains an unconfigured host service with setup guidance and keeps restore guidance for imported files', async () => {
    stubFetch(() => jsonResponse({ error: '备份服务不可用', code: 'backup_service_unavailable' }, 503))
    render(<BackupSettingsSection />)

    expect(await screen.findByRole('heading', { name: '宿主机备份服务未就绪' })).toBeInTheDocument()
    expect(screen.getByLabelText('备份服务安装命令示例')).toHaveTextContent('houfeng-backup install --project-directory /srv/houfeng --recipient age1…')
    expect(screen.queryByRole('button', { name: '立即备份' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '灾难恢复向导' }))
    expect(screen.getByRole('dialog', { name: '灾难恢复向导' })).toHaveTextContent('recovery-images/')
    expect(screen.queryByRole('button', { name: '本机备份记录' })).not.toBeInTheDocument()
    expect(screen.getByText(/从异地副本（例如 Xirang）或离线介质取回/)).toHaveTextContent('不要把文件上传到 Center')
  })

  it('shows status facts, host error and newest-first history with ciphertext digests and same-origin downloads', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-19T03:00:00Z'))
    stubFetch(() => jsonResponse({ ...STATUS, error: '上次备份失败：磁盘空间不足' }))
    render(<BackupSettingsSection />)

    expect(await screen.findByText('最近一次失败')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('上次备份失败：磁盘空间不足')
    const facts = screen.getByRole('region', { name: '数据备份' })
    expect(within(facts).getByText('下次自动备份').nextElementSibling).toHaveTextContent('12-20 04:00')
    expect(within(facts).getByTitle('2026-12-20 04:00 北京时间')).toBeInTheDocument()
    expect(within(facts).getByText('本机合计').nextElementSibling).toHaveTextContent('2 份 · 5.0 MB')

    const [newestRow, olderRow] = within(screen.getByRole('region', { name: '备份记录列表' })).getAllByRole('row').slice(1) as [HTMLElement, HTMLElement]
    expect(newestRow).toHaveTextContent('手动')
    expect(olderRow).toHaveTextContent('每日')
    expect(within(olderRow).getByTitle(SHA)).toHaveTextContent('01234567…abcdef')
    expect(within(olderRow).getByRole('link', { name: `下载 ${DAILY_ID}` })).toHaveAttribute('href', `/api/settings/backups/${DAILY_ID}/download`)
    expect(screen.getByText(/不代表备份已解密验证/)).toBeInTheDocument()
  })

  it('flags an enabled schedule whose newest backup is stale', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-22T03:00:00Z'))
    stubFetch(() => jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    expect(await screen.findByText('最近一次备份已超过 48 小时，请检查宿主机备份服务。')).toBeInTheDocument()
  })

  it('shows an empty history state', async () => {
    stubFetch(() => jsonResponse({ ...STATUS, policy: { ...STATUS.policy, enabled: false }, next_at: '', archives: [] }))
    render(<BackupSettingsSection />)

    expect(await screen.findByRole('heading', { name: '还没有备份' })).toBeInTheDocument()
    expect(screen.getByText('自动备份未启用')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '本机备份记录' })).not.toBeInTheDocument()
  })

  it('validates and saves the policy, adopting the returned status', async () => {
    const calls = stubFetch((call) => call.method === 'PUT'
      ? jsonResponse({ ...STATUS, policy: { enabled: false, time: '03:30', keep: 7 } })
      : jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    const keep = await screen.findByLabelText('每池保留份数')
    fireEvent.change(keep, { target: { value: '31' } })
    expect(screen.getByText('请输入 1–30 的整数。')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存策略' })).toBeDisabled()

    fireEvent.change(keep, { target: { value: '7' } })
    fireEvent.change(screen.getByLabelText('执行时间（北京时间）'), { target: { value: '03:30' } })
    fireEvent.click(screen.getByRole('switch', { name: '每日自动备份' }))
    fireEvent.click(screen.getByRole('button', { name: '保存策略' }))

    expect(await screen.findByText('备份策略已保存。')).toBeInTheDocument()
    expect(calls.find((call) => call.method === 'PUT')).toEqual({
      url: '/api/settings/backups',
      method: 'PUT',
      body: { enabled: false, time: '03:30', keep: 7 },
    })
    expect(screen.getByText('自动备份未启用')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存策略' })).toBeDisabled()
  })

  it('surfaces host policy rejection without dropping the draft', async () => {
    stubFetch((call) => call.method === 'PUT' ? jsonResponse({ error: '执行时间与维护窗口冲突' }, 400) : jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.change(await screen.findByLabelText('执行时间（北京时间）'), { target: { value: '02:00' } })
    fireEvent.click(screen.getByRole('button', { name: '保存策略' }))

    expect(await screen.findByText('执行时间与维护窗口冲突')).toBeInTheDocument()
    expect(screen.getByLabelText('执行时间（北京时间）')).toHaveValue('02:00')
    expect(screen.getByRole('button', { name: '放弃' })).toBeEnabled()
    expect(screen.getByRole('button', { name: '保存策略' })).toBeEnabled()
  })

  it('queues a manual backup and reflects the pending state from the 202 response', async () => {
    const calls = stubFetch((call) => call.method === 'POST'
      ? jsonResponse({ ...STATUS, pending: true }, 202)
      : jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.click(await screen.findByRole('button', { name: '立即备份' }))

    expect(await screen.findByRole('button', { name: '已在排队' })).toBeDisabled()
    expect(screen.getByText('已排队')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('已提交手动备份')
    expect(calls.find((call) => call.method === 'POST')).toEqual({ url: '/api/settings/backups/run', method: 'POST', body: {} })
  })

  it('drops the submitted notice once a refresh shows the manual backup has finished', async () => {
    stubFetch((call) => call.method === 'POST' ? jsonResponse({ ...STATUS, pending: true }, 202) : jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.click(await screen.findByRole('button', { name: '立即备份' }))
    expect(await screen.findByText(/已提交手动备份/)).toBeInTheDocument()

    fireEvent(window, new Event('focus'))

    expect(await screen.findByRole('button', { name: '立即备份' })).toBeEnabled()
    await waitFor(() => expect(screen.queryByText(/已提交手动备份/)).not.toBeInTheDocument())
  })

  it('shows a run conflict from the host', async () => {
    stubFetch((call) => call.method === 'POST' ? jsonResponse({ error: '已有备份正在进行' }, 409) : jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.click(await screen.findByRole('button', { name: '立即备份' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('已有备份正在进行')
  })

  it('builds the independent wizard command for a chosen local archive without asking for the private key', async () => {
    stubFetch(() => jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.click(await screen.findByRole('button', { name: `用 ${DAILY_ID} 恢复` }))
    expect(screen.getByLabelText('恢复使用的备份')).toHaveValue(DAILY_ID)
    guideStep('取得恢复程序')
    expect(screen.getByText(/先填写有效的两个目录，才能生成命令/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '去填写' }))

    fireEvent.change(screen.getByLabelText('新项目目录'), { target: { value: 'srv/houfeng' } })
    expect(screen.getByText('新项目目录须为绝对路径。')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('新项目目录'), { target: { value: '/srv/houfeng' } })
    fireEvent.change(screen.getByLabelText('归档目录'), { target: { value: '/srv/houfeng/archives' } })
    expect(screen.getByText('归档目录不能与新项目目录相同或互相包含。')).toBeInTheDocument()

    // 逐键输入：中间出现的结尾空格不能被吞掉。
    const archives = screen.getByLabelText('归档目录')
    for (const value of ['/srv/my', '/srv/my ', '/srv/my b', '/srv/my backups']) fireEvent.change(archives, { target: { value } })
    expect(archives).toHaveValue('/srv/my backups')
    guideStep('取得恢复程序')
    await waitFor(() => expect(screen.getByLabelText('恢复向导启动命令')).toHaveTextContent(
      "./houfeng-restore wizard --project-directory /srv/houfeng --archive-directory '/srv/my backups'",
    ))
    expect(screen.getByLabelText('核对备份摘要命令')).toHaveTextContent(`sha256sum '/srv/my backups/${DAILY_ID}'`)
    expect(screen.getByLabelText('查看镜像清单命令')).toHaveTextContent(`'/srv/my backups/${DAILY_ID}.images'`)
    const extract = screen.getByLabelText('取得恢复程序命令')
    expect(extract).toHaveTextContent(`tar='/srv/my backups/recovery-images'/"\${image#sha256:}.tar"`)
    expect(extract).toHaveTextContent('docker create --network none --entrypoint /bin/false "$image"')
    expect(extract).toHaveTextContent('docker cp "$container:/usr/local/bin/houfeng-restore" ./houfeng-restore')
    expect(screen.getByRole('button', { name: '复制恢复向导启动命令' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '复制核对备份摘要命令' })).toBeInTheDocument()
    guideStep('打开恢复向导')
    expect(screen.getByText(/口令可以重复使用/)).toHaveTextContent('无操作 30 分钟')
    expect(screen.queryByText(/一次性/)).not.toBeInTheDocument()
    expect(document.querySelector('input[type="file"], input[type="password"], textarea')).toBeNull()
  })

  it('returns the guide to the local source when a history row is chosen for restore', async () => {
    stubFetch(() => jsonResponse(STATUS))
    render(<BackupSettingsSection />)

    fireEvent.click(await screen.findByRole('button', { name: '灾难恢复向导' }))
    fireEvent.click(screen.getByRole('button', { name: '导入的备份文件' }))
    expect(screen.queryByLabelText('恢复使用的备份')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))

    fireEvent.click(screen.getByRole('button', { name: `用 ${MANUAL_ID} 恢复` }))
    expect(screen.getByLabelText('恢复使用的备份')).toHaveValue(MANUAL_ID)
  })

  it('keeps a stale reading visible when a background refresh fails', async () => {
    let fail = false
    stubFetch(() => fail ? jsonResponse({ error: 'boom' }, 500) : jsonResponse({ ...STATUS, running: true }))
    render(<BackupSettingsSection />)
    expect(await screen.findByRole('button', { name: '备份进行中…' })).toBeDisabled()

    fail = true
    fireEvent(window, new Event('focus'))

    expect(await screen.findByText(/备份状态暂时无法读取。 以下为上次读取的状态。/)).toBeInTheDocument()
    expect(screen.getByText('正在备份')).toBeInTheDocument()
  })

  it('treats 403 as forbidden', async () => {
    stubFetch(() => jsonResponse({ error: 'forbidden' }, 403))
    render(<BackupSettingsSection />)

    expect(await screen.findByRole('heading', { name: '无权管理备份' })).toBeInTheDocument()
  })
})
