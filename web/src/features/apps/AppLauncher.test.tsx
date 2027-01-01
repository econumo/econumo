import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getAppList, setAppPermissions } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { useSidebarStore } from '@/app/uiStore'
import { removeToken, setToken } from '@/lib/storage'
import { IDBFactory } from 'fake-indexeddb'
import { appsIssuer } from '@/lib/config'
import { authorityEpoch, authorityOf, ensureAppKeys, readStop, resetAppKeysForTests } from './appKeys'
import { entryOf } from './savedEligibility'
import { putRecord, resetSavedStoreForTests } from './savedStore'
import { ensureSessionHash, sessionHashNow } from './sessionHash'
import { listRecovery, recoveryActive } from './connectivity'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { resetLauncherOverrides, setLauncherOverride } from './launcherStore'
import { endAppsSession, useSetAppNotify } from './queries'
import { installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'
import { SidebarTree } from '@/features/sidebar/SidebarTree'
import { accountRow, folderRow } from '@/test/sidebarRows'
import { coreHandlers } from '@/test/fixtures'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'

vi.mock('@/api/apps')

const PNG = 'data:image/png;base64,QUJD'

function makeApp(over: Partial<AppDto>): AppDto {
  return {
    id: 'a1', name: 'Splitter', description: '', logo: PNG, icon: 'note', origin: 'https://app.test', page: '/',
    website: '', permissions: ['read', 'notifications'], granted: ['read', 'notifications'], launcherText: '', isGlobal: false,
    isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1', ...over,
  }
}

let compact = false

// The one account stands in a hidden folder, so beside the apps only the prompt for a first account shows.
const hiddenAccount = accountRow({ folderId: 'f-hidden' })
const folders = [folderRow({ id: 'f-hidden', position: 0, isVisible: 0 }), folderRow({ id: 'f-tools', name: 'Tools', position: 1 })]

function renderSidebar(opts: { url?: string; collapsed?: boolean; client?: QueryClient } = {}) {
  const client = opts.client ?? makeClient()
  client.setQueryData(queryKeys.accounts, [hiddenAccount])
  client.setQueryData(queryKeys.folders, folders)
  const router = createMemoryRouter([{ path: '*', element: <SidebarTree collapsed={opts.collapsed ?? false} /> }], {
    initialEntries: [opts.url ?? '/'],
  })
  const view = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { router, client, ...view }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 } } })
}

const launcherButtons = () => screen.queryAllByRole('button').filter((b) => b.getAttribute('aria-expanded') === null && !/Add account/.test(b.textContent ?? ''))

function expectNoApps() {
  // the tree itself is there
  expect(screen.getByRole('button', { name: /^Add account/ })).toBeInTheDocument()
  expect(launcherButtons()).toEqual([])
  expect(screen.queryByText('Apps')).toBeNull()
}

beforeEach(() => {
  localStorage.clear()
  compact = false
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: compact, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  // user installation on: the fixtures are not global, and only an app allowed here is applicable
  window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  useSidebarStore.setState({ appsOpen: true, folderOpen: {} })
  server.use(...coreHandlers({ accounts: [hiddenAccount], folders }))
  resetLauncherOverrides()
  resetAppKeysForTests()
  vi.mocked(getAppList).mockReset()
})

afterEach(() => {
  uninstallAppsSessionListenerForTests()
  onlineManager.setOnline(true)
  removeToken()
  window.econumoConfig = {}
})

test('only the account prompt shows without installed apps or when apps are unavailable', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ isInstalled: false })])
  const none = renderSidebar()
  await vi.waitFor(() => expect(getAppList).toHaveBeenCalled())
  await act(async () => {})
  expectNoApps()
  none.unmount()

  vi.mocked(getAppList).mockReset().mockResolvedValue([])
  const empty = renderSidebar()
  await vi.waitFor(() => expect(getAppList).toHaveBeenCalled())
  await act(async () => {})
  expectNoApps()
  empty.unmount()

  window.econumoConfig = {}
  vi.mocked(getAppList).mockReset().mockResolvedValue([makeApp({})])
  renderSidebar()
  await act(async () => {})
  expectNoApps()
  expect(getAppList).not.toHaveBeenCalled()
})

test('only the account prompt shows and no list is asked for while ECONUMO_APPS is off', async () => {
  window.econumoConfig = { APPS: false, MCP_URL: window.location.origin + '/mcp' }
  vi.mocked(getAppList).mockResolvedValue([makeApp({})])
  renderSidebar()
  await act(async () => {})
  expectNoApps()
  expect(getAppList).not.toHaveBeenCalled()
})

test('only the account prompt shows when the page is opened at an address other than the issuer', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: 'https://econumo.example.test/mcp' }
  vi.mocked(getAppList).mockResolvedValue([makeApp({})])
  renderSidebar()
  await act(async () => {})
  expectNoApps()
  expect(getAppList).not.toHaveBeenCalled()
})

test('desktop: a row per installed app in list order with logo, name and launcher text', async () => {
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'b2', name: 'Meals', launcherText: 'Soup tonight' }),
    makeApp({ id: 'a1', name: 'Splitter', launcherText: '2 bills open' }),
  ])
  const { router } = renderSidebar()
  expect(await screen.findByText('Apps')).toBeInTheDocument()
  const rows = launcherButtons()
  expect(rows.map((r) => within(r).getByTitle(/./).textContent)).toEqual(['Meals', 'Splitter'])
  expect(rows[0]).toHaveTextContent('Soup tonight')
  expect(rows[1]).toHaveTextContent('2 bills open')
  expect(rows[0].querySelector('img')).toHaveAttribute('src', PNG)
  expect(rows[0].querySelector('.size-9 img')!.parentElement).toHaveClass('size-6')
  expect(rows[0]).toHaveClass('flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left')

  await userEvent.click(rows[1])
  expect(router.state.location.pathname).toBe('/apps/a1')
})

test('a row without launcher text is one line', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: '' })])
  renderSidebar()
  const name = await screen.findByText('Splitter')
  expect(name.parentElement!.children).toHaveLength(1)
})

test("the open app's row has the selected look and aria-current", async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ id: 'a1', name: 'Splitter' }), makeApp({ id: 'b2', name: 'Meals' })])
  renderSidebar({ url: '/apps/a1' })
  const selected = (await screen.findByText('Splitter')).closest('button')!
  expect(selected).toHaveAttribute('aria-current', 'page')
  expect(selected.className).toContain('from-econumo-magenta')
  const other = screen.getByText('Meals').closest('button')!
  expect(other).not.toHaveAttribute('aria-current')
  expect(other.className).not.toContain('from-econumo-magenta')
})

test('another route with the same id selects nothing', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ id: 'a1', name: 'Splitter' })])
  renderSidebar({ url: '/settings/apps/a1' })
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).not.toHaveAttribute('aria-current')
})

test('an installed app waiting for consent shows a dot and "Action required" instead of its launcher text', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ isApproved: false, launcherText: 'Stored' }), makeApp({ id: 'b2', name: 'Meals' })])
  setLauncherOverride('a1', 'Live', readStop('a1')?.id ?? null)
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).not.toHaveTextContent('Stored')
  expect(row).not.toHaveTextContent('Live')
  expect(row).toHaveTextContent('Action required')
  expect(row).toHaveAttribute('title', 'Splitter — Action required')
  expect(row.querySelector('[data-testid="app-dot"]')).not.toBeNull()
  const approved = screen.getByText('Meals').closest('button')!
  expect(approved).not.toHaveTextContent('Action required')
  expect(approved.querySelector('[data-testid="app-dot"]')).toBeNull()
})

test('phone tile and rail show the call to action too', async () => {
  compact = true
  vi.mocked(getAppList).mockResolvedValue([makeApp({ isApproved: false })])
  const phone = renderSidebar()
  const tile = (await screen.findByText('Splitter')).closest('button')!
  expect(tile).toHaveTextContent('Action required')
  expect(tile.querySelector('[data-testid="app-dot"]')).not.toBeNull()
  phone.unmount?.()
})

test('a frame override replaces the stored text in this tab', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Stored' })])
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).toHaveTextContent('Stored')
  act(() => setLauncherOverride('a1', 'Soup', readStop('a1')?.id ?? null))
  expect(row).toHaveTextContent('Soup')
  expect(row).not.toHaveTextContent('Stored')
  act(() => setLauncherOverride('a1', '', readStop('a1')?.id ?? null))
  expect(row).not.toHaveTextContent('Stored')
  expect(screen.getByText('Splitter').parentElement!.children).toHaveLength(1)
})

test('without the notifications grant the row shows no launcher text, stored or from a frame', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Stored', granted: ['read'] })])
  setLauncherOverride('a1', 'Live', readStop('a1')?.id ?? null)
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).not.toHaveTextContent('Stored')
  expect(row).not.toHaveTextContent('Live')
  expect(screen.getByText('Splitter').parentElement!.children).toHaveLength(1)
})

test('with Status text off the row shows no launcher text, and the frame text returns with it', async () => {
  const quiet = makeApp({ launcherText: 'Stored', notificationSettings: { send: true, dot: true, status: false } })
  vi.mocked(getAppList).mockResolvedValue([quiet])
  const { client } = renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  act(() => setLauncherOverride('a1', 'Live', readStop('a1')?.id ?? null))
  expect(row).not.toHaveTextContent('Stored')
  expect(row).not.toHaveTextContent('Live')
  act(() => client.setQueryData(['apps'], [{ ...quiet, notificationSettings: { send: true, dot: true, status: true } }]))
  await waitFor(() => expect(row).toHaveTextContent('Live'))
  expect(row).not.toHaveTextContent('Stored')
})

test('the group collapses and the state is remembered', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({})])
  renderSidebar()
  await screen.findByText('Splitter')
  await userEvent.click(screen.getByRole('button', { name: /Apps/ }))
  expect(screen.queryByText('Splitter')).toBeNull()
  expect(useSidebarStore.getState().appsOpen).toBe(false)
  expect(JSON.parse(localStorage.getItem('sidebarFolders')!).state.appsOpen).toBe(false)
})

test('phone: tiles in the account tile grid', async () => {
  compact = true
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Soup' })])
  renderSidebar()
  const tile = (await screen.findByText('Splitter')).closest('button')!
  expect(tile.closest('ul')).toHaveClass('grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3')
  expect(tile).toHaveClass('relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl p-3 pb-2 text-left')
  // As tall as an account tile: a 24 px logo like the account icon, and a text
  // line that keeps its height when the app set no text.
  expect(tile.querySelector('img')!.parentElement).toHaveClass('size-6')
  expect(tile).toHaveTextContent('Soup')
  expect(tile.lastElementChild).toHaveClass('min-h-5')
  expect(screen.getByText('Apps')).toHaveClass('text-lg')
})

test('rail: logo buttons with name and text in the title, even when the group is collapsed', async () => {
  useSidebarStore.setState({ appsOpen: false })
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'a1', name: 'Splitter', launcherText: '2 bills open' }),
    makeApp({ id: 'b2', name: 'Meals' }),
  ])
  const { router } = renderSidebar({ collapsed: true, url: '/apps/b2' })
  const first = await screen.findByRole('button', { name: 'Splitter' })
  expect(first).toHaveAttribute('title', 'Splitter — 2 bills open')
  expect(first).toHaveClass('size-10')
  const second = screen.getByRole('button', { name: 'Meals' })
  expect(second).toHaveAttribute('title', 'Meals')
  expect(second).toHaveAttribute('aria-current', 'page')
  expect(second.className).toContain('from-econumo-magenta')
  expect(screen.queryByText('Apps')).toBeNull()

  await userEvent.click(first)
  expect(router.state.location.pathname).toBe('/apps/a1')
})

test('an unsafe logo falls back to the app icon', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ logo: 'https://app.test/logo.png', icon: 'restaurant' })])
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row.querySelector('img')).toBeNull()
  expect(row).toHaveTextContent('restaurant')
})

test('uninstalled official apps have no launcher', async () => {
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'g1', name: 'Official one', isGlobal: true, isInstalled: false, isApproved: false }),
    makeApp({ id: 'a1', name: 'Splitter' }),
  ])
  renderSidebar()
  await screen.findByText('Splitter')
  expect(screen.queryByText('Official one')).toBeNull()
})

describe('the notification dot', () => {
  const kinds = ['row', 'rail', 'tile'] as const
  const DESCRIPTION = '⁨Notes⁩: notifications waiting'

  function notes(over: Partial<AppDto> = {}): AppDto {
    return makeApp({ id: 'n1', name: 'Notes', hasNotifications: true, ...over })
  }

  function renderKind(kind: (typeof kinds)[number], client?: QueryClient) {
    compact = kind === 'tile'
    return renderSidebar({ collapsed: kind === 'rail', client })
  }

  async function settled(client: QueryClient) {
    await waitFor(() => expect(client.getQueryState(['apps'])?.fetchStatus).toBe('idle'))
    await act(async () => {})
  }

  test.each(kinds)('the %s launcher shows a dot and its button is described by it', async (kind) => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    renderKind(kind)
    const button = await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(button).toHaveAccessibleDescription(DESCRIPTION))
    const dot = within(button).getByTestId('app-dot')
    expect(dot).toHaveClass('absolute -top-0.5 -right-0.5 size-2 rounded-full bg-primary ring-2 ring-econumo-card')
    expect(dot).toHaveAttribute('aria-hidden', 'true')
  })

  test.each(kinds)('the dot of the selected %s launcher is white on the selected look, with a ring of that look', async (kind) => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    compact = kind === 'tile'
    renderSidebar({ collapsed: kind === 'rail', url: '/apps/n1' })
    const button = await screen.findByRole('button', { name: 'Notes' })
    expect(button).toHaveAttribute('aria-current', 'page')
    const dot = await within(button).findByTestId('app-dot')
    expect(dot).toHaveClass('bg-white ring-2 ring-econumo-magenta')
    expect(dot).not.toHaveClass('bg-primary')
  })

  test('the name in the description is isolated from the surrounding text direction', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes({ name: 'نوتس' })])
    renderKind('row')
    const button = await screen.findByRole('button', { name: 'نوتس' })
    await waitFor(() => expect(button).toHaveAccessibleDescription('⁨نوتس⁩: notifications waiting'))
  })

  test('a rail launcher with launcher text and a dot is described by both', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes({ launcherText: '2 bills open' })])
    renderKind('rail')
    const button = await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(button).toHaveAccessibleDescription(`2 bills open ${DESCRIPTION}`))
  })

  test('a rail launcher with launcher text and no dot is described by its title, as before', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes({ launcherText: '2 bills open', hasNotifications: false })])
    const { client } = renderKind('rail')
    const button = await screen.findByRole('button', { name: 'Notes' })
    await settled(client)
    expect(button).not.toHaveAttribute('aria-describedby')
    expect(button).toHaveAccessibleDescription('Notes — 2 bills open')
  })

  test.each(kinds)('back online, the %s launcher shows no dot until the reconnect refetch answers', async (kind) => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    renderKind(kind)
    await waitFor(() => expect(screen.getByTestId('app-dot')).toBeInTheDocument())
    let release!: (apps: AppDto[]) => void
    vi.mocked(getAppList).mockClear().mockReturnValue(new Promise((resolve) => { release = resolve }))
    act(() => onlineManager.setOnline(false))
    expect(screen.queryByTestId('app-dot')).toBeNull()
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(screen.queryByText(DESCRIPTION)).toBeNull()
    await act(async () => release([notes()]))
    await waitFor(() => expect(screen.getByTestId('app-dot')).toBeInTheDocument())
  })

  test.each(kinds)('the %s launcher of an app without notifications has no description and no dot', async (kind) => {
    vi.mocked(getAppList).mockResolvedValue([notes({ hasNotifications: false })])
    const { client } = renderKind(kind)
    const button = await screen.findByRole('button', { name: 'Notes' })
    await settled(client)
    expect(button).not.toHaveAttribute('aria-describedby')
    expect(button).not.toHaveAccessibleDescription(DESCRIPTION)
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(screen.queryByText(DESCRIPTION)).toBeNull()
  })

  test.each(kinds)('no %s dot while offline, even when the last successful list says the app has notifications', async (kind) => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    renderKind(kind)
    const button = await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(button).toHaveAccessibleDescription(DESCRIPTION))
    act(() => onlineManager.setOnline(false))
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(button).not.toHaveAttribute('aria-describedby')
    expect(screen.getByRole('button', { name: 'Notes' })).toBe(button)
  })

  test('while an app view owns the list\'s recovery, the launcher\'s poll and reconnect start no request of their own', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    onTestFinished(() => {
      vi.useRealTimers()
    })
    vi.mocked(getAppList).mockResolvedValue([notes()])
    const { client } = renderKind('row')
    await screen.findByRole('button', { name: 'Notes' })
    const release = listRecovery(client).retain('a1')
    onTestFinished(release)
    vi.mocked(getAppList).mockClear().mockRejectedValue(new Error('down'))
    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    expect(recoveryActive(client)).toBe(true)
    await act(() => vi.advanceTimersByTimeAsync(4_900))
    expect(getAppList).not.toHaveBeenCalled()
    await act(() => vi.advanceTimersByTimeAsync(100))
    expect(getAppList).toHaveBeenCalledTimes(1)
    await act(() => vi.advanceTimersByTimeAsync(60_000))
    // the schedule's 10 s and 20 s points, nothing from the minute poll
    expect(getAppList).toHaveBeenCalledTimes(3)
    expect(screen.getByRole('button', { name: 'Notes' })).toBeInTheDocument()
  })

  // The launcher mounts after the answer that lists it, which must still count as live.
  test('a launcher first shown when its folder is opened has its dot without another request', async () => {
    useSidebarStore.setState({ folderOpen: { 'f-tools': false } })
    vi.mocked(getAppList).mockResolvedValue([notes({ folderId: 'f-tools', sortKey: 'a1' })])
    renderKind('row')
    await userEvent.click(await screen.findByRole('button', { name: 'Tools' }))
    const button = screen.getByRole('button', { name: 'Notes' })
    expect(within(button).getByTestId('app-dot')).toBeInTheDocument()
    await act(async () => {})
    expect(getAppList).toHaveBeenCalledTimes(1)
  })

  test('no dot before the list was fetched after mount', async () => {
    const client = makeClient()
    client.setQueryData(['apps'], [notes()])
    vi.mocked(getAppList).mockReturnValue(new Promise(() => {}))
    renderKind('row', client)
    const button = await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    expect(client.getQueryState(['apps'])?.fetchStatus).toBe('fetching')
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(button).not.toHaveAttribute('aria-describedby')
  })

  test('no call to action from a cached list, nor for an app on Econumo\'s own address', async () => {
    const cached = makeClient()
    cached.setQueryData(['apps'], [notes({ isApproved: false, hasNotifications: false })])
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    const first = renderKind('row', cached)
    await waitFor(() => expect(cached.getQueryState(['apps'])?.status).toBe('error'))
    expect(screen.queryByText('Action required')).toBeNull()
    expect(screen.queryByTestId('app-dot')).toBeNull()
    first.unmount()

    vi.mocked(getAppList).mockReset().mockResolvedValue([notes({ isApproved: false, hasNotifications: false, origin: window.location.origin })])
    renderKind('row')
    await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    expect(screen.queryByText('Action required')).toBeNull()
    expect(screen.queryByTestId('app-dot')).toBeNull()
  })

  test('no call to action for an app that leaves this server out', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes({ isApproved: false, hasNotifications: false, notForServer: true })])
    renderKind('row')
    await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    expect(screen.queryByText('Action required')).toBeNull()
    expect(screen.queryByTestId('app-dot')).toBeNull()
  })

  test('no dot when the refetch after mount failed, whatever the cached list says', async () => {
    const cached = makeClient()
    cached.setQueryData(['apps'], [notes()])
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    const first = renderKind('row', cached)
    await waitFor(() => expect(cached.getQueryState(['apps'])?.status).toBe('error'))
    expect(screen.getByRole('button', { name: 'Notes' })).not.toHaveAttribute('aria-describedby')
    expect(screen.queryByTestId('app-dot')).toBeNull()
    first.unmount()

    vi.mocked(getAppList).mockReset().mockResolvedValueOnce([notes()]).mockRejectedValue(new Error('down'))
    const { client } = renderKind('row')
    const button = await screen.findByRole('button', { name: 'Notes' })
    await waitFor(() => expect(button).toHaveAccessibleDescription(DESCRIPTION))
    act(() => { void client.refetchQueries({ queryKey: ['apps'] }) })
    await waitFor(() => expect(client.getQueryState(['apps'])?.status).toBe('error'))
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(screen.getByRole('button', { name: 'Notes' })).not.toHaveAttribute('aria-describedby')
  })

  test('no dot after the session ended, and none from a list answer of the previous session', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    const first = renderKind('row')
    await waitFor(() => expect(screen.getByTestId('app-dot')).toBeInTheDocument())
    act(() => {
      removeToken()
      endAppsSession(first.client)
    })
    await waitFor(() => expect(screen.queryByTestId('app-dot')).toBeNull())
    expect(screen.queryByText(DESCRIPTION)).toBeNull()
    first.unmount()

    setToken('t1', 'u1')
    let release!: (apps: AppDto[]) => void
    vi.mocked(getAppList).mockReset().mockReturnValue(new Promise((resolve) => { release = resolve }))
    const client = makeClient()
    client.setQueryData(['apps'], [notes()])
    renderKind('row', client)
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    setToken('t2', 'u2')
    await act(async () => release([notes()]))
    await settled(client)
    expect(screen.queryByTestId('app-dot')).toBeNull()
    expect(screen.queryByText(DESCRIPTION)).toBeNull()
  })

  test('a session change in another tab removes the dot', async () => {
    vi.mocked(getAppList).mockResolvedValue([notes()])
    const client = makeClient()
    installAppsSessionListener(client)
    renderKind('row', client)
    await waitFor(() => expect(screen.getByTestId('app-dot')).toBeInTheDocument())
    vi.mocked(getAppList).mockReturnValue(new Promise(() => {}))
    act(() => {
      localStorage.setItem('token', 't2')
      window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 't1', newValue: 't2', storageArea: localStorage }))
    })
    await waitFor(() => expect(screen.queryByTestId('app-dot')).toBeNull())
    expect(screen.queryByText(DESCRIPTION)).toBeNull()
  })

  test('the dot does not change the order of launchers', async () => {
    vi.mocked(getAppList).mockResolvedValue([
      makeApp({ id: 'a1', name: 'Splitter' }),
      notes(),
      makeApp({ id: 'b2', name: 'Meals' }),
    ])
    renderKind('row')
    await waitFor(() => expect(screen.getByTestId('app-dot')).toBeInTheDocument())
    const launchers = launcherButtons()
    expect(launchers.map((b) => b.textContent)).toEqual(['Splitter', 'Notes', 'Meals'])
    expect(within(launchers[1]).getByTestId('app-dot')).toBeInTheDocument()
  })
})

describe('listed text and holds', () => {
  afterEach(() => removeLocks())

  test('listed text comes only from an applicable answer', async () => {
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    const client = makeClient()
    client.setQueryData(['apps'], [makeApp({ launcherText: 'Restored' })])
    renderSidebar({ client })
    const row = (await screen.findByText('Splitter')).closest('button')!
    await vi.waitFor(() => expect(getAppList).toHaveBeenCalled())
    await act(async () => {})
    expect(row).not.toHaveTextContent('Restored')
    vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Live list' })])
    await act(() => client.refetchQueries({ queryKey: ['apps'] }))
    await waitFor(() => expect(row).toHaveTextContent('Live list'))
  })

  test('a stop move clears the launcher text until the next applicable answer', async () => {
    installLocks(fakeLocks())
    vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Stored' })])
    const { client } = renderSidebar()
    const row = (await screen.findByText('Splitter')).closest('button')!
    await waitFor(() => expect(row).toHaveTextContent('Stored'))
    const key = readStop('a1')!
    act(() => {
      localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ ...key, id: 'another-tab' }))
      window.dispatchEvent(new StorageEvent('storage', { key: 'econumo-app-stop:a1', storageArea: localStorage }))
    })
    expect(row).not.toHaveTextContent('Stored')
    await act(() => client.refetchQueries({ queryKey: ['apps'] }))
    await waitFor(() => expect(row).toHaveTextContent('Stored'))
  })

  test('a notification switch through the real useSetAppNotify keeps the launcher override while Status text is hidden', async () => {
    const app = makeApp({ launcherText: 'Stored' })
    vi.mocked(getAppList).mockResolvedValue([app])
    const quiet = { ...app, notificationSettings: { send: true, dot: true, status: false } }
    vi.mocked(setAppPermissions).mockResolvedValue(quiet)
    const client = makeClient()
    const notify: { current: ReturnType<typeof useSetAppNotify> | null } = { current: null }
    function Switch() {
      notify.current = useSetAppNotify()
      return null
    }
    render(<QueryClientProvider client={client}><Switch /></QueryClientProvider>)
    renderSidebar({ client })
    const row = (await screen.findByText('Splitter')).closest('button')!
    await waitFor(() => expect(row).toHaveTextContent('Stored'))
    act(() => setLauncherOverride('a1', 'Live', readStop('a1')?.id ?? null))
    expect(row).toHaveTextContent('Live')
    vi.mocked(getAppList).mockResolvedValue([quiet])
    await act(() => notify.current!.mutateAsync({ id: 'a1', permissions: app.permissions, send: true, dot: true, status: false }))
    await waitFor(() => expect(row).not.toHaveTextContent('Live'))
    vi.mocked(setAppPermissions).mockResolvedValue(app)
    vi.mocked(getAppList).mockResolvedValue([app])
    await act(() => notify.current!.mutateAsync({ id: 'a1', permissions: app.permissions, send: true, dot: true, status: true }))
    await waitFor(() => expect(row).toHaveTextContent('Live'))
  })
})

describe('apps a saved record opens offline', () => {
  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    installLocks(fakeLocks())
    await ensureSessionHash()
  })

  afterEach(() => removeLocks())

  async function seedRecord(app: AppDto): Promise<void> {
    const keys = await ensureAppKeys(app.id, authorityOf(entryOf(app)), { token: 't1', epoch: authorityEpoch(app.id) })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const now = Date.now()
    expect(await putRecord({
      userId: 'u1', issuer: appsIssuer(), appId: app.id, origin: app.origin, approval: app.approval, permissions: [...app.permissions].sort(), granted: [...app.granted].sort(),
      offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
      launcher: { name: app.name, icon: app.icon, origin: app.origin, page: app.page, isGlobal: app.isGlobal, notForServer: false, logo: '' },
      data: 'lists', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
    }, () => true)).toBe('stored')
  }

  test('the launcher shows an app from its record when the list lacks it, with no launcher text from a restored list', async () => {
    const saved = makeApp({ id: 'r1', name: 'Checklists', origin: 'https://lists.test', offline: true, launcherText: 'Restored text' })
    await seedRecord(saved)
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    const client = makeClient()
    // the restored list has it as uninstalled
    client.setQueryData(['apps'], [makeApp({}), { ...saved, isInstalled: false }])
    renderSidebar({ client })
    const row = (await screen.findByText('Checklists')).closest('button')!
    expect(screen.getByText('Splitter')).toBeInTheDocument()
    expect(row).not.toHaveTextContent('Restored text')
    await userEvent.click(row)
    expect(screen.getAllByText('Checklists')).toHaveLength(1)
  })

  test('no launcher from a record whose stop key moved', async () => {
    const saved = makeApp({ id: 'r1', name: 'Checklists', origin: 'https://lists.test', offline: true })
    await seedRecord(saved)
    localStorage.setItem('econumo-app-stop:r1', JSON.stringify({ ...readStop('r1')!, id: 'another-tab' }))
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    const client = makeClient()
    client.setQueryData(['apps'], [makeApp({})])
    renderSidebar({ client })
    expect(await screen.findByText('Splitter')).toBeInTheDocument()
    await act(async () => {
      await new Promise((r) => setTimeout(r, 50))
    })
    expect(screen.queryByText('Checklists')).toBeNull()
  })
})
