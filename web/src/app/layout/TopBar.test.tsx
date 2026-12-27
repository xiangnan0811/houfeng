import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, type InitialEntry } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '../../lib/theme-context'
import { invalidateRecordNotificationUnreadCount } from '../../lib/recordInboxUnreadApi'
import { TopBar } from './TopBar'
import { ThemeSwitcher, NotificationBell } from './RailTools'
import { GlobalSearch } from './GlobalSearch'
import { UserChip } from './UserChip'

const user = {
  user_id: 'u1',
  username: 'admin',
  role: 'admin',
  display_name: '',
  runtime_capabilities: { records: true, comparison: true, portability: true },
  management_capabilities: { access: false },
}

function Navigation({user: current, onLogout=vi.fn(), onChangePassword=vi.fn()}: {user:typeof user | null; onLogout?:()=>void;onChangePassword?:()=>void}) {
  return <>
    <TopBar slotRef={()=>{}} user={current} />
    {current && <><GlobalSearch recordsEnabled={current.runtime_capabilities.records}/><ThemeSwitcher/>{current.runtime_capabilities.records && <NotificationBell/>}<UserChip user={current} onLogout={onLogout} onChangePassword={onChangePassword}/></>}
  </>
}
function renderTopBar(entry: InitialEntry = '/', currentUser: typeof user | null = user) {
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <ThemeProvider>
        <Navigation user={currentUser} />
      </ThemeProvider>
    </MemoryRouter>,
  )
}

describe('TopBar theme menu', () => {
  it('titles the comparison workbench instead of a record detail', async () => {
    renderTopBar('/records/compare')
    expect(await screen.findByText('横向比较')).toBeInTheDocument()
    expect(screen.queryByText('运维记录详情')).not.toBeInTheDocument()
  })

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ unread_count: 0 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.className = ''
  })

  it('does not fetch record notifications when the records platform is off', () => {
    const fetchMock = vi.mocked(fetch)
    renderTopBar('/', {
      ...user,
      runtime_capabilities: { records: false, comparison: false, portability: false },
    })
    expect(screen.queryByRole('link', { name: /记录通知/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button',{name:'全局搜索'}))
    expect(screen.getByRole('combobox')).toHaveAttribute('placeholder','主机、IP、服务商或订阅')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('links to the private record inbox and renders its bounded unread count beside the bell icon', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ unread_count: 12 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }))
    renderTopBar()

    const inbox = await screen.findByRole('link', { name: '记录通知，12 条未读' })
    expect(inbox).toHaveAttribute('href', '/record-inbox')
    await waitFor(() => expect(inbox).toHaveTextContent('12'))
    expect(inbox.querySelector('svg')).toBeInTheDocument()
    expect(inbox.querySelector('b')).toHaveTextContent('12')
  })

  it('shows unread availability failures explicitly instead of a false zero', async () => {
    vi.mocked(fetch).mockRejectedValueOnce(new Error('unavailable'))
    renderTopBar()

    expect(await screen.findByRole('link', { name: '记录通知，未读数暂不可用' })).toHaveAttribute('href', '/record-inbox')
    expect(screen.queryByRole('link', { name: '记录通知' })).not.toBeInTheDocument()
  })

  it('refreshes the narrow unread seam on focus and inbox invalidation', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(new Response(JSON.stringify({ unread_count: 1 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ unread_count: 2 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ unread_count: 3 }), { status: 200 }))
    renderTopBar()
    expect(await screen.findByRole('link', { name: '记录通知，1 条未读' })).toBeInTheDocument()

    fireEvent.focus(window)
    expect(await screen.findByRole('link', { name: '记录通知，2 条未读' })).toBeInTheDocument()
    invalidateRecordNotificationUnreadCount()
    expect(await screen.findByRole('link', { name: '记录通知，3 条未读' })).toBeInTheDocument()
  })

  it('exposes menu button state and six radio menu items', () => {
    renderTopBar()
    const trigger = screen.getByRole('button', { name: '切换主题' })

    expect(trigger).toHaveAttribute('aria-haspopup', 'menu')
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    expect(trigger).not.toHaveAttribute('aria-controls')
    fireEvent.click(trigger)

    const menu = screen.getByRole('menu', { name: '切换主题' })
    expect(menu).toHaveAttribute('id', trigger.getAttribute('aria-controls'))
    const options = screen.getAllByRole('menuitemradio')
    expect(options).toHaveLength(6)
    expect(options.filter((option) => option.getAttribute('aria-checked') === 'true')).toHaveLength(1)
    const firstOption = options[0]
    if (!firstOption) throw new Error('theme menu must expose a first option')
    expect(firstOption).toHaveFocus()
  })

  it('moves focus with Arrow, Home, and End without changing the selected theme', () => {
    renderTopBar()
    fireEvent.click(screen.getByRole('button', { name: '切换主题' }))
    const options = screen.getAllByRole('menuitemradio')
    const initiallyChecked = options.find((option) => option.getAttribute('aria-checked') === 'true')
    const [firstOption, secondOption] = options
    const lastOption = options.at(-1)
    if (!firstOption || !secondOption || !lastOption) {
      throw new Error('theme menu must expose its options')
    }

    fireEvent.keyDown(firstOption, { key: 'ArrowDown' })
    expect(secondOption).toHaveFocus()
    fireEvent.keyDown(secondOption, { key: 'End' })
    expect(lastOption).toHaveFocus()
    fireEvent.keyDown(lastOption, { key: 'Home' })
    expect(firstOption).toHaveFocus()
    fireEvent.keyDown(firstOption, { key: 'ArrowUp' })
    expect(lastOption).toHaveFocus()
    expect(initiallyChecked).toHaveAttribute('aria-checked', 'true')
  })

  it('activates a keyboard choice once, closes, and restores trigger focus', () => {
    renderTopBar()
    const trigger = screen.getByRole('button', { name: '切换主题' })
    fireEvent.click(trigger)
    const precision = screen.getByRole('menuitemradio', { name: '精密 深色' })

    if (fireEvent.keyDown(precision, { key: 'Enter' })) fireEvent.click(precision)

    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(trigger).toHaveFocus()
    expect(document.documentElement.className).toBe('theme-precision-dark')
    fireEvent.click(trigger)
    expect(screen.getByRole('menuitemradio', { name: '精密 深色' })).toHaveAttribute('aria-checked', 'true')
  })

  it('does not mark a houfeng item for the dark-only observatory preset in light mode', () => {
    localStorage.setItem('houfeng.theme.preset', 'observatory')
    localStorage.setItem('houfeng.theme.mode', 'light')
    renderTopBar()
    expect(document.documentElement.className).toBe('theme-houfeng-light')
    const trigger = screen.getByRole('button', { name: '切换主题' })
    expect(trigger.querySelector('svg')).toBeInTheDocument()
    fireEvent.click(trigger)

    const options = screen.getAllByRole('menuitemradio')
    expect(options.filter((option) => option.getAttribute('aria-checked') === 'true')).toHaveLength(0)
    fireEvent.keyDown(options[0]!, { key: 'Escape' })
    expect(localStorage.getItem('houfeng.theme.preset')).toBe('observatory')
  })

  it('follows the system scheme without dropping the chosen preset', () => {
    renderTopBar()
    const trigger = screen.getByRole('button', { name: '切换主题' })
    fireEvent.click(trigger)
    fireEvent.click(screen.getByRole('menuitemradio', { name: '观测台' }))
    fireEvent.click(trigger)
    fireEvent.click(screen.getByRole('menuitemradio', { name: '跟随系统' }))

    expect(localStorage.getItem('houfeng.theme.preset')).toBe('observatory')
    expect(localStorage.getItem('houfeng.theme.mode')).toBe('system')
    fireEvent.click(trigger)
    expect(screen.getByRole('menuitemradio', { name: '跟随系统' })).toHaveAttribute('aria-checked', 'true')
  })

  it('closes on Escape, Tab, and outside pointer press', () => {
    renderTopBar()
    const trigger = screen.getByRole('button', { name: '切换主题' })

    fireEvent.click(trigger)
    const escapeOption = screen.getAllByRole('menuitemradio')[0]
    if (!escapeOption) throw new Error('theme menu must expose an option')
    fireEvent.keyDown(escapeOption, { key: 'Escape' })
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(trigger).toHaveFocus()

    fireEvent.click(trigger)
    const tabOption = screen.getAllByRole('menuitemradio')[0]
    if (!tabOption) throw new Error('theme menu must expose an option')
    fireEvent.keyDown(tabOption, { key: 'Tab' })
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()

    fireEvent.click(trigger)
    fireEvent.mouseDown(document.body)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })
})

describe('TopBar VPS breadcrumb', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ unread_count: 0 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.className = ''
  })

  it('keeps the inventory title without a return link', () => {
    renderTopBar('/vps')
    expect(screen.getByText('VPS 资产')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '返回 VPS 列表' })).not.toBeInTheDocument()
  })

  it('renders one inventory return link with the current route label', () => {
    renderTopBar({
      pathname: '/vps/vps_001',
      state: { vpsInventoryHref: '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001' },
    })

    const returnLink = screen.getByRole('link', { name: '返回 VPS 列表' })
    expect(returnLink).toHaveTextContent('VPS 资产')
    expect(returnLink).toHaveAttribute('href', '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001')
    expect(screen.getByText('VPS 详情')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: '返回 VPS 列表' })).toHaveLength(1)
  })

  it('keeps sibling route labels next to the same inventory return link', () => {
    renderTopBar({
      pathname: '/vps/vps_001/ip-quality',
      state: { vpsInventoryHref: '/vps?workspace=ledger' },
    })
    expect(screen.getByRole('link', { name: '返回 VPS 列表' })).toHaveAttribute('href', '/vps?workspace=ledger')
    expect(screen.getByText('IP 质量')).toBeInTheDocument()
    expect(screen.queryByText('VPS 详情')).not.toBeInTheDocument()
  })

  it.each(['https://example.invalid/vps', '/settings', '/vps/vps_001', '/vps#frag'])(
    'falls back to /vps when location state is not an inventory href: %s',
    (vpsInventoryHref) => {
      renderTopBar({ pathname: '/vps/vps_001', state: { vpsInventoryHref } })
      expect(screen.getByRole('link', { name: '返回 VPS 列表' })).toHaveAttribute('href', '/vps')
    },
  )
  it('carries location state through the VPS return link on click', () => {
    const navState = {
      vpsInventoryHref: '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001',
      monitoringListHref: '/monitoring?view=all',
    }

    function LocationProbe() {
      const loc = useLocation()
      return (
        <div data-testid="vps-probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </div>
      )
    }

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/vps/vps_001',
          state: navState,
        }]}
      >
        <ThemeProvider>
          <Routes>
            <Route path="/vps/:vpsId" element={<TopBar slotRef={vi.fn()} user={user} />} />
            <Route path="/vps" element={<LocationProbe />} />
          </Routes>
        </ThemeProvider>
      </MemoryRouter>,
    )

    const returnLink = screen.getByRole('link', { name: '返回 VPS 列表' })
    expect(returnLink).toHaveAttribute('href', '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001')
    fireEvent.click(returnLink)

    expect(screen.getByTestId('vps-probe')).toHaveTextContent(
      '/vps?workspace=workbench&view=unlinked&q=Tokyo&selected=vps_001',
    )
    expect(JSON.parse(screen.getByTestId('vps-probe').getAttribute('data-state')!)).toEqual(navState)
  })
})

describe('TopBar monitoring breadcrumb', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ unread_count: 0 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.className = ''
  })

  it('keeps the list title without a return link', () => {
    renderTopBar('/monitoring')
    expect(screen.getByText('监控')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: '返回监控实例列表' })).not.toBeInTheDocument()
  })

  it('returns to the validated list href from detail and compare', () => {
    renderTopBar({
      pathname: '/monitoring/mi_001',
      state: { monitoringListHref: '/monitoring?view=abnormal&q=Tokyo', vpsInventoryHref: '/vps?q=keep' },
    })
    expect(screen.getByRole('link', { name: '返回监控实例列表' })).toHaveAttribute(
      'href',
      '/monitoring?view=abnormal&q=Tokyo',
    )
    expect(screen.getByText('监控实例详情')).toBeInTheDocument()
  })

  it.each([
    { pathname: '/monitoring/mi_001/records', title: '记录' },
    { pathname: '/monitoring/mi_001/evidence', title: '证据' },
    { pathname: '/vps/vps_001/records', title: '记录' },
    { pathname: '/vps/vps_001/evidence', title: '证据' },
    { pathname: '/targets/tg_001/records', title: '记录' },
    { pathname: '/targets/tg_001/evidence', title: '证据' },
    { pathname: '/evidence/evs_9', title: '证据' },
    { pathname: '/monitoring/upgrades', title: 'Agent 升级记录' },
    { pathname: '/monitoring/upgrades/batch_1', title: 'Agent 升级批次' },
  ])('titles nested $pathname as $title', ({ pathname, title }) => {
    renderTopBar(pathname)
    expect(screen.getByText(title)).toBeInTheDocument()
    expect(screen.queryByText('监控实例详情')).not.toBeInTheDocument()
    expect(screen.queryByText('VPS 详情')).not.toBeInTheDocument()
    expect(screen.queryByText('目标详情')).not.toBeInTheDocument()
    expect(screen.queryByText('候风')).not.toBeInTheDocument()
  })

  it.each(['/monitoring/mi_001', '/settings', '/monitoring#frag'])(
    'falls back to /monitoring when location state is not a list href: %s',
    (monitoringListHref) => {
      renderTopBar({ pathname: '/monitoring/mi_001', state: { monitoringListHref } })
      expect(screen.getByRole('link', { name: '返回监控实例列表' })).toHaveAttribute('href', '/monitoring')
    },
  )
  it('carries location state through the monitoring return link on click', () => {
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_001&q=Tokyo&sort=name_asc',
      vpsInventoryHref: '/vps?workspace=workbench&selected=vps_001',
      return_vps: 'vps_001',
    }

    function LocationProbe() {
      const loc = useLocation()
      return (
        <div data-testid="probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </div>
      )
    }

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/monitoring/mi_001',
          state: navState,
        }]}
      >
        <ThemeProvider>
          <Routes>
            <Route path="/monitoring/:monitoringInstanceId" element={<TopBar slotRef={vi.fn()} user={user} />} />
            <Route path="/monitoring" element={<LocationProbe />} />
          </Routes>
        </ThemeProvider>
      </MemoryRouter>,
    )

    const returnLink = screen.getByRole('link', { name: '返回监控实例列表' })
    expect(returnLink).toHaveAttribute('href', '/monitoring?view=abnormal&selected=mi_001&q=Tokyo&sort=name_asc')
    fireEvent.click(returnLink)

    expect(screen.getByTestId('probe')).toHaveTextContent(
      '/monitoring?view=abnormal&selected=mi_001&q=Tokyo&sort=name_asc',
    )
    expect(JSON.parse(screen.getByTestId('probe').getAttribute('data-state')!)).toEqual(navState)
  })

  it('preserves return link and location state from monitoring compare', () => {
    const navState = {
      monitoringListHref: '/monitoring?view=abnormal&selected=mi_001&selected=mi_002',
      vpsInventoryHref: '/vps?workspace=ledger',
    }

    function LocationProbe() {
      const loc = useLocation()
      return (
        <div data-testid="probe" data-state={JSON.stringify(loc.state)}>
          {loc.pathname}{loc.search}
        </div>
      )
    }

    render(
      <MemoryRouter
        initialEntries={[{
          pathname: '/monitoring/compare',
          search: '?id=mi_001&id=mi_002',
          state: navState,
        }]}
      >
        <ThemeProvider>
          <Routes>
            <Route path="/monitoring/compare" element={<TopBar slotRef={vi.fn()} user={user} />} />
            <Route path="/monitoring" element={<LocationProbe />} />
          </Routes>
        </ThemeProvider>
      </MemoryRouter>,
    )

    expect(screen.getByText('监控实例对比')).toBeInTheDocument()
    const returnLink = screen.getByRole('link', { name: '返回监控实例列表' })
    expect(returnLink).toHaveAttribute('href', '/monitoring?view=abnormal&selected=mi_001&selected=mi_002')
    fireEvent.click(returnLink)

    expect(screen.getByTestId('probe')).toHaveTextContent('/monitoring?view=abnormal&selected=mi_001&selected=mi_002')
    expect(JSON.parse(screen.getByTestId('probe').getAttribute('data-state')!)).toEqual(navState)
  })
})

describe('TopBar account menu', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ unread_count: 0 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.className = ''
  })

  it('exposes an accessible account menu with keyboard navigation and focus restoration', () => {
    renderTopBar()
    const trigger = screen.getByRole('button', { name: 'admin 用户菜单' })
    expect(trigger).toHaveClass('user-chip__trigger')
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu')
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    expect(trigger).toHaveAttribute('aria-controls')

    fireEvent.click(trigger)
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    const menu = screen.getByRole('menu', { name: 'admin 用户菜单' })
    expect(menu).toHaveAttribute('id', trigger.getAttribute('aria-controls'))
    const items = screen.getAllByRole('menuitem')
    expect(items.map((item) => item.textContent)).toEqual(['修改密码', '退出登录'])
    expect(items[0]).toHaveFocus()

    fireEvent.keyDown(items[0]!, { key: 'ArrowDown' })
    expect(items[1]).toHaveFocus()
    fireEvent.keyDown(items[1]!, { key: 'Home' })
    expect(items[0]).toHaveFocus()
    fireEvent.keyDown(items[0]!, { key: 'End' })
    expect(items[1]).toHaveFocus()
    fireEvent.keyDown(items[1]!, { key: 'ArrowUp' })
    expect(items[0]).toHaveFocus()

    fireEvent.keyDown(items[0]!, { key: 'Escape' })
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(trigger).toHaveFocus()

    fireEvent.keyDown(trigger, { key: 'ArrowUp' })
    const lastItem = screen.getAllByRole('menuitem')[1]!
    expect(lastItem).toHaveFocus()
    // 原生 Tab 不被拦截：菜单关闭，真实焦点继续前移，而不是被拉回触发按钮。
    expect(fireEvent.keyDown(lastItem, { key: 'Tab' })).toBe(true)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(trigger).not.toHaveFocus()

    fireEvent.click(trigger)
    fireEvent.mouseDown(document.body)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('invokes optional callbacks when menu items are activated', () => {
    const onLogout = vi.fn()
    const onChangePassword = vi.fn()
    render(
      <MemoryRouter>
        <ThemeProvider>
          <Navigation user={user} onLogout={onLogout} onChangePassword={onChangePassword} />
        </ThemeProvider>
      </MemoryRouter>,
    )

    const trigger = screen.getByRole('button', { name: 'admin 用户菜单' })
    fireEvent.click(trigger)
    fireEvent.click(screen.getByRole('menuitem', { name: '修改密码' }))
    expect(onChangePassword).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()

    fireEvent.click(trigger)
    fireEvent.click(screen.getByRole('menuitem', { name: '退出登录' }))
    expect(onLogout).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('hands focus back to the trigger before running the logout command', () => {
    let focusedDuringLogout: Element | null = null
    const onLogout = vi.fn(() => { focusedDuringLogout = document.activeElement })
    render(
      <MemoryRouter>
        <ThemeProvider>
          <Navigation user={user} onLogout={onLogout} />
        </ThemeProvider>
      </MemoryRouter>,
    )

    const trigger = screen.getByRole('button', { name: 'admin 用户菜单' })
    fireEvent.keyDown(trigger, { key: 'ArrowUp' })
    fireEvent.click(screen.getByRole('menuitem', { name: '退出登录' }))
    expect(onLogout).toHaveBeenCalledTimes(1)
    expect(focusedDuringLogout).toBe(trigger)
    expect(trigger).toHaveFocus()
  })
})

describe('TopBar extended breadcrumbs', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ unread_count: 0 }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    document.documentElement.className = ''
  })

  it.each([
    { pathname: '/targets/tg_001', returnLabel: '返回入口探测列表', returnHref: '/targets', parentText: '入口探测', title: '目标详情' },
    { pathname: '/archive/arc_001', returnLabel: '返回归档列表', returnHref: '/archive', parentText: '归档', title: '归档详情' },
    { pathname: '/records/rec_001', returnLabel: '返回运维记录列表', returnHref: '/records', parentText: '运维记录', title: '运维记录详情' },
    { pathname: '/records/compare', returnLabel: '返回运维记录列表', returnHref: '/records', parentText: '运维记录', title: '横向比较' },
    { pathname: '/record-inbox', returnLabel: '返回运维记录列表', returnHref: '/records', parentText: '运维记录', title: '记录通知' },
  ])('renders breadcrumb on $pathname', ({ pathname, returnLabel, returnHref, parentText, title }) => {
    renderTopBar(pathname)
    const link = screen.getByRole('link', { name: returnLabel })
    expect(link).toHaveAttribute('href', returnHref)
    expect(link).toHaveTextContent(parentText)
    expect(screen.getByText(title)).toBeInTheDocument()
  })

  it.each([
    { pathname: '/targets', title: '入口探测', forbiddenReturnLabel: '返回入口探测列表' },
    { pathname: '/archive', title: '归档', forbiddenReturnLabel: '返回归档列表' },
    { pathname: '/records', title: '运维记录', forbiddenReturnLabel: '返回运维记录列表' },
  ])('does not render breadcrumb on list route $pathname', ({ pathname, title, forbiddenReturnLabel }) => {
    renderTopBar(pathname)
    expect(screen.getByText(title)).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: forbiddenReturnLabel })).not.toBeInTheDocument()
  })

  it.each([
    { pathname: '/targets/', title: '入口探测' },
    { pathname: '/TARGETS', title: '入口探测' },
    { pathname: '/archive/', title: '归档' },
    { pathname: '/Records/', title: '运维记录' },
  ])('treats router list path $pathname as a list without a breadcrumb', ({ pathname, title }) => {
    const { container } = renderTopBar(pathname)
    expect(container.querySelector('.tp-vps-crumb')).toBeNull()
    expect(screen.getByText(title)).toBeInTheDocument()
  })

  it('matches detail routes case-insensitively and with a trailing slash', () => {
    renderTopBar('/Targets/tg_001/')
    expect(screen.getByRole('link', { name: '返回入口探测列表' })).toHaveAttribute('href', '/targets')
    expect(screen.getByText('目标详情')).toBeInTheDocument()
  })

  it.each([
    { listHref: '/targets?view=stale&group=edge', expected: '/targets?view=stale&group=edge' },
    { listHref: '/targets/?q=api', expected: '/targets?q=api' },
    { listHref: '/targets', expected: '/targets' },
  ])('returns to the originating target list $listHref', ({ listHref, expected }) => {
    renderTopBar({ pathname: '/targets/tg_001', state: { targetListHref: listHref } })
    expect(screen.getByRole('link', { name: '返回入口探测列表' })).toHaveAttribute('href', expected)
  })

  it.each([
    { targetListHref: 'https://evil.example/targets' },
    { targetListHref: '//evil.example/targets' },
    { targetListHref: '/vps?view=all' },
    { targetListHref: '/targets/tg_002' },
    { targetListHref: '/targets?q=a#frag' },
    { targetListHref: 42 },
  ])('falls back to /targets for unvalidated target list state %o', (state) => {
    renderTopBar({ pathname: '/targets/tg_001', state })
    expect(screen.getByRole('link', { name: '返回入口探测列表' })).toHaveAttribute('href', '/targets')
  })

  it.each(['/records/rec_001', '/records/compare', '/record-inbox'])(
    'omits the records breadcrumb on %s when the records platform is off',
    (pathname) => {
      renderTopBar(pathname, { ...user, runtime_capabilities: { records: false, comparison: false, portability: false } })
      expect(screen.queryByRole('link', { name: '返回运维记录列表' })).not.toBeInTheDocument()
    },
  )
})
