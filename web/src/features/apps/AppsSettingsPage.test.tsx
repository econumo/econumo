import type { ReactNode } from 'react'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { IsRestoringProvider, onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { approveApp, getAppList, installApp, setAppOrder, uninstallApp, updateApp } from '@/api/apps'
import type { AppDto, AppRemovalDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
import { Toaster } from '@/components/ui/sonner'
import { AppsSettingsPage } from './AppsSettingsPage'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

// jsdom cannot drive dnd-kit pointer drags (no layout): this stands in for a
// completed drop that moves the row to the end, through the real onReorder.
vi.mock('@/components/SortableList', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/components/SortableList')>()),
  SortableList: <T extends { id: string }>({ items, onReorder, renderItem, disabled }: {
    items: T[]
    onReorder: (ids: string[], movedId: string) => void
    renderItem: (item: T, handle: { attributes: Record<string, never>; listeners: undefined }) => ReactNode
    disabled?: boolean
  }) => (
    <ul>
      {items.map((item) => (
        <li key={item.id} data-testid="installed-row">
          {renderItem(item, { attributes: {}, listeners: undefined })}
          <button
            type="button"
            aria-label={`drop-last ${item.id}`}
            disabled={disabled}
            onClick={() => onReorder([...items.filter((i) => i.id !== item.id).map((i) => i.id), item.id], item.id)}
          />
        </li>
      ))}
    </ul>
  ),
}))

function makeApp(id: string, over: Partial<AppDto> = {}): AppDto {
  return {
    id, name: `App ${id}`, description: `About ${id}`, logo: '', icon: 'apps', origin: `https://${id}.test`, page: '/', 
    website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: false, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1', ...over,
  }
}

const removal: AppRemovalDto = { appId: 'a', approval: 'appr-1' }

const a = makeApp('a', { isGlobal: true })
const b = makeApp('b', { isApproved: false })
const c = makeApp('c')
const offer = makeApp('offer', { isGlobal: true, isInstalled: false, isApproved: false })

function renderPage(opts: { cached?: AppDto[]; restoring?: boolean; at?: string[] } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  if (opts.cached) {
    client.setQueryData(queryKeys.apps, opts.cached)
  }
  const router = createMemoryRouter(
    [
      { path: '/settings/apps', element: <AppsSettingsPage /> },
      { path: '/settings/apps/:appId', element: <AppsSettingsPage /> },
      { path: '/settings', element: <div>SETTINGS</div> },
      { path: '/apps/:appId', element: <div>APP PAGE</div> },
    ],
    { initialEntries: opts.at ?? ['/settings/apps'] },
  )
  render(
    <QueryClientProvider client={client}>
      <IsRestoringProvider value={opts.restoring ?? false}>
        <RouterProvider router={router} />
        <Toaster />
      </IsRestoringProvider>
    </QueryClientProvider>,
  )
  lastRouter = router
  return client
}

let lastRouter: ReturnType<typeof createMemoryRouter>

function rowNames(): string[] {
  return screen.getAllByTestId('installed-row').map((row) => row.querySelector('.truncate.text-sm')?.textContent ?? '')
}

beforeEach(() => {
  localStorage.clear()
  setCompact(false)
  window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  vi.mocked(trackEvent).mockClear()
  vi.mocked(getAppList).mockReset().mockResolvedValue([a, b, c, offer])
  vi.mocked(installApp).mockReset()
  vi.mocked(setAppOrder).mockReset()
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
})

test('lists installed apps in server order with the Official mark and no consent mark', async () => {
  renderPage()
  await screen.findByText('App a')
  expect(rowNames()).toEqual(['App a', 'App b', 'App c'])
  const rows = screen.getAllByTestId('installed-row')
  expect(rows[0]).toHaveTextContent('Official')
  expect(rows[1]).not.toHaveTextContent('Official')
  expect(screen.queryByText('Not allowed yet')).toBeNull()
  expect(rows[0].querySelector('a')).toBeNull()
})

test('list rows show the app description', async () => {
  renderPage()
  expect(await screen.findByText('About a')).toBeInTheDocument()
  expect(screen.getByText('About offer')).toBeInTheDocument()
})

test('dragging sends set-app-order with the new ids and fires appAppReorder', async () => {
  vi.mocked(setAppOrder).mockResolvedValue(undefined)
  renderPage()
  await screen.findByText('App a')
  vi.mocked(getAppList).mockResolvedValue([b, c, a, offer])
  await userEvent.click(screen.getByRole('button', { name: 'drop-last a' }))
  expect(setAppOrder).toHaveBeenCalledWith(['b', 'c', 'a'])
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_REORDER, {}))
  await waitFor(() => expect(rowNames()).toEqual(['App b', 'App c', 'App a']))
})

test('a failed reorder returns the rows to the server order', async () => {
  let fail: (e: unknown) => void = () => {}
  vi.mocked(setAppOrder).mockImplementation(() => new Promise((_resolve, reject) => { fail = reject }))
  renderPage()
  await screen.findByText('App a')
  await userEvent.click(screen.getByRole('button', { name: 'drop-last a' }))
  expect(rowNames()).toEqual(['App b', 'App c', 'App a'])
  expect(screen.getByRole('button', { name: 'drop-last a' })).toBeDisabled()
  const response = { status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() }, data: { success: false, message: 'No', code: 400, errors: {} } } as AxiosResponse
  await act(async () => {
    fail(new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response))
  })
  await waitFor(() => expect(rowNames()).toEqual(['App a', 'App b', 'App c']))
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_REORDER, {})
})

test('drag handles are disabled offline', async () => {
  renderPage()
  await screen.findByText('App a')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
  for (const handle of screen.getAllByRole('button', { name: 'Drag to reorder' })) {
    expect(handle).toBeDisabled()
  }
  expect(screen.getByRole('button', { name: 'drop-last a' })).toBeDisabled()
})

test('drag handles stay disabled until this view has fetched the list itself', async () => {
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage({ cached: [a, b, c] })
  expect(await screen.findByText('App a')).toBeInTheDocument()
  for (const handle of screen.getAllByRole('button', { name: 'Drag to reorder' })) {
    expect(handle).toBeDisabled()
  }
  await act(async () => {
    release([a, b, c])
  })
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Drag to reorder' })[0]).toBeEnabled())
})

test('while the persisted cache is restoring the page shows the loader, not the list', async () => {
  renderPage({ cached: [a, b, c], restoring: true })
  expect(await screen.findByRole('status')).toBeInTheDocument()
  expect(screen.queryByText('App a')).not.toBeInTheDocument()
})

test('available official apps offer Install, which sends install-app with the id', async () => {
  vi.mocked(installApp).mockResolvedValue({ ...offer, isInstalled: true, isApproved: true })
  renderPage()
  expect(await screen.findByText('Available apps')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ id: 'offer' })
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_INSTALL, { app: 'custom', permissions: 'read', global: true }))
})

test('Install is disabled offline', async () => {
  renderPage()
  await screen.findByText('Available apps')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Install' })).toBeDisabled()
})

test('a read-only user may install an official app, not a custom one', async () => {
  const client = renderPage()
  act(() => {
    client.setQueryData(queryKeys.user, { id: 'u1', accessLevel: 'readonly', accessUntil: '', options: [] })
  })
  await screen.findByText('Available apps')
  expect(screen.getByRole('button', { name: 'Install' })).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Install a custom app' })).toBeDisabled()
  expect(screen.getAllByText("Installing a custom app isn't available on a read-only account.")).toHaveLength(1)
})

test('an official app that may not open on this server is not offered', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...offer, notForServer: true }])
  renderPage()
  expect(await screen.findByText('No apps are installed.')).toBeInTheDocument()
  expect(screen.queryByText('Available apps')).not.toBeInTheDocument()
})

test('no installed apps shows the empty line', async () => {
  vi.mocked(getAppList).mockResolvedValue([offer])
  renderPage()
  expect(await screen.findByText('No apps are installed.')).toBeInTheDocument()
})

test('a failed list shows Try again, which refetches', async () => {
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  renderPage()
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue([a])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('App a')).toBeInTheDocument()
})

test('without apps on the server the page says so and never loads the list', async () => {
  window.econumoConfig = {}
  renderPage()
  expect(await screen.findByText("Apps aren't available on this server.")).toBeInTheDocument()
  expect(getAppList).not.toHaveBeenCalled()
})

test('the custom app button is absent when the server turned install by address off', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  renderPage()
  await screen.findByText('App a')
  expect(screen.queryByRole('button', { name: 'Install a custom app' })).not.toBeInTheDocument()
})

test('the custom app button opens the install popup; the page has no inline address field', async () => {
  renderPage()
  await screen.findByText('App a')
  expect(screen.queryByLabelText('App address')).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Install a custom app' }))
  expect(await screen.findByRole('dialog', { name: 'Install a custom app' })).toBeInTheDocument()
  expect(screen.getByLabelText('App address')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

test('the custom app button is disabled offline', async () => {
  renderPage()
  await screen.findByText('App a')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Install a custom app' })).toBeDisabled()
})

test('on a phone the custom app button is an icon in the header', async () => {
  setCompact(true)
  renderPage()
  await screen.findByText('App a')
  const button = screen.getByRole('button', { name: 'Install a custom app' })
  expect(button).toHaveAttribute('title', 'Install a custom app')
  expect(button).not.toHaveTextContent('Install a custom app')
})

function setCompact(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023') ? compact : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function menuItems(): string[] {
  return screen.getAllByRole('menuitem').map((item) => item.textContent ?? '')
}

async function openMenu(name: string) {
  await userEvent.click(await screen.findByRole('button', { name: 'actions ' + name }))
  return screen.findByRole('menu')
}

test('the toolbar has no Activity link: Activity lives under Profile', async () => {
  renderPage()
  await screen.findByText('App a')
  expect(screen.queryByRole('link', { name: 'Activity' })).toBeNull()
  expect(screen.queryByText('Activity')).toBeNull()
})

describe('the row menu', () => {
  beforeEach(() => {
    vi.mocked(uninstallApp).mockReset()
    vi.mocked(updateApp).mockReset()
  })

  it.each([
    ['an allowed official app', 'App a', ['Settings', 'Uninstall']],
    ['an app not allowed yet, installed by address', 'App b', ['Settings', 'Check for updates', 'Uninstall']],
    ['an allowed app installed by address', 'App c', ['Settings', 'Check for updates', 'Uninstall']],
  ])('%s offers its actions in order', async (_name, app, items) => {
    renderPage()
    await openMenu(app)
    expect(menuItems()).toEqual(items)
    expect(screen.getByRole('menuitem', { name: 'Uninstall' })).toHaveAttribute('data-variant', 'destructive')
  })

  it.each([
    ['not allowed yet', { isApproved: false }],
    ['allowed', { isApproved: true }],
  ])('an app on the shell origin, %s, offers only its settings and Uninstall', async (_name, over) => {
    vi.mocked(getAppList).mockResolvedValue([makeApp('s', { ...over, isGlobal: true, origin: window.location.origin })])
    renderPage()
    await openMenu('App s')
    expect(menuItems()).toEqual(['Settings', 'Uninstall'])
  })

  it('a desktop row click opens the menu, not the popup', async () => {
    renderPage()
    await userEvent.click(await screen.findByText('About a'))
    expect(await screen.findByRole('menu')).toBeInTheDocument()
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
  })

  it('Settings opens the popup over the list; Back closes it', async () => {
    renderPage()
    await openMenu('App a')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Settings' }))
    expect(lastRouter.state.location.pathname).toBe('/settings/apps/a')
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    expect(screen.getByText('About b')).toBeInTheDocument()
    await act(() => lastRouter.navigate(-1))
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('Settings on an app not allowed yet opens the popup with no consent: its card, description and Close', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    renderPage()
    await openMenu('App b')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Settings' }))
    expect(lastRouter.state.location.pathname).toBe('/settings/apps/b')
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(2))
    expect(within(dialog).getByText('About b')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Allow' })).toBeNull()
    expect(within(dialog).queryByRole('button', { name: 'Not now' })).toBeNull()
    expect(approveApp).not.toHaveBeenCalled()
  })

  it('closing a popup opened from the menu steps back over its entry', async () => {
    renderPage({ at: ['/settings', '/settings/apps'] })
    await openMenu('App a')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Settings' }))
    await screen.findByRole('dialog')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(lastRouter.state.location.pathname).toBe('/settings/apps'))
    await act(() => lastRouter.navigate(-1))
    expect(lastRouter.state.location.pathname).toBe('/settings')
  })

  it('Check for updates sends update-app and confirms', async () => {
    vi.mocked(updateApp).mockResolvedValue(c)
    renderPage()
    await openMenu('App c')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Check for updates' }))
    expect(updateApp).toHaveBeenCalledWith('c')
    expect(await screen.findByText('Checked for updates.')).toBeInTheDocument()
  })

  it.each([
    ['an app installed by address', 'c', { app: 'custom', global: false, permissions: 'read' }],
    ['an official app', 'a', { app: 'custom', global: true, permissions: 'read' }],
  ])('Uninstall confirms, sends uninstall-app once, drops the row, stays on the list and fires appAppUninstall: %s', async (_name, id, props) => {
    let finish: () => void = () => {}
    vi.mocked(uninstallApp).mockImplementation(() => new Promise<AppRemovalDto>((resolve) => { finish = () => resolve(removal) }))
    renderPage({ at: ['/settings', '/settings/apps'] })
    await openMenu('App ' + id)
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('dialog')
    expect(within(confirm).getByText('App ' + id + ' will lose access to your Econumo data and leave the menu.')).toBeInTheDocument()
    vi.mocked(getAppList).mockResolvedValue([a, b, c, offer].filter((app) => app.id !== id))
    await userEvent.click(within(confirm).getByRole('button', { name: 'Uninstall' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await openMenu('App ' + id)
    expect(screen.getByRole('menuitem', { name: 'Uninstall' })).toHaveAttribute('data-disabled')
    await userEvent.keyboard('{Escape}')
    await act(async () => finish())
    await waitFor(() => expect(screen.queryByText('App ' + id)).toBeNull())
    expect(uninstallApp).toHaveBeenCalledTimes(1)
    expect(uninstallApp).toHaveBeenCalledWith(id)
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, props)
  })

  it('the confirmation says an app that deletes data is asked to delete it', async () => {
    vi.mocked(getAppList).mockResolvedValue([a, b, { ...c, deletesData: true }, offer])
    renderPage()
    await openMenu('App c')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('dialog')
    expect(within(confirm).getByText('App c will lose access to your Econumo data and leave the menu. App c will also be asked to delete the data it keeps about you.')).toBeInTheDocument()
  })

  it('the confirmation of an app that does not delete data does not mention deletion', async () => {
    renderPage()
    await openMenu('App c')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('dialog')
    expect(within(confirm).queryByText(/asked to delete/)).toBeNull()
  })

  it('the confirmation cannot uninstall while offline', async () => {
    renderPage()
    await openMenu('App c')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('dialog')
    act(() => onlineManager.setOnline(false))
    expect(within(confirm).getByRole('button', { name: 'Uninstall' })).toBeDisabled()
    act(() => onlineManager.setOnline(true))
    expect(within(confirm).getByRole('button', { name: 'Uninstall' })).toBeEnabled()
  })

  it('Cancel in the confirmation uninstalls nothing', async () => {
    renderPage()
    await openMenu('App c')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }))
    expect(uninstallApp).not.toHaveBeenCalled()
    expect(screen.getByText('App c')).toBeInTheDocument()
  })

  it('an app on the shell origin can be uninstalled from the menu', async () => {
    const shell = makeApp('s', { isApproved: false, origin: window.location.origin })
    vi.mocked(getAppList).mockResolvedValue([shell])
    vi.mocked(uninstallApp).mockResolvedValue(removal)
    renderPage()
    await openMenu('App s')
    await userEvent.click(screen.getByRole('menuitem', { name: 'Uninstall' }))
    vi.mocked(getAppList).mockResolvedValue([])
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Uninstall' }))
    expect(uninstallApp).toHaveBeenCalledWith('s')
    expect(await screen.findByText('No apps are installed.')).toBeInTheDocument()
  })

  it('offline the writes are disabled; Settings is not', async () => {
    renderPage()
    await screen.findByText('App c')
    act(() => onlineManager.setOnline(false))
    await openMenu('App c')
    expect(screen.getByRole('menuitem', { name: 'Uninstall' })).toHaveAttribute('data-disabled')
    expect(screen.getByRole('menuitem', { name: 'Check for updates' })).toHaveAttribute('data-disabled')
    expect(screen.getByRole('menuitem', { name: 'Settings' })).not.toHaveAttribute('data-disabled')
  })

  it('a click on the grip opens nothing', async () => {
    renderPage()
    await screen.findByText('App a')
    await userEvent.click(screen.getAllByRole('button', { name: 'Drag to reorder' })[0])
    expect(screen.queryByRole('menu')).toBeNull()
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
  })

  it('the grip is the first thing in a row, before the logo and the name', async () => {
    renderPage()
    await screen.findByText('App a')
    const row = screen.getAllByTestId('installed-row')[0].firstElementChild as HTMLElement
    expect(row.firstElementChild).toHaveAccessibleName('Drag to reorder')
  })
})

describe('on a phone', () => {
  beforeEach(() => {
    setCompact(true)
    vi.mocked(uninstallApp).mockReset()
  })

  it('a row has no 3-dots button; tapping it opens the action sheet titled with the app', async () => {
    renderPage()
    await screen.findByText('About c')
    // the row itself is the one "actions" button, no 3-dots trigger beside it
    expect(screen.getAllByRole('button', { name: 'actions App c' })).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'actions App c' })).toHaveAttribute('aria-haspopup', 'dialog')
    await userEvent.click(screen.getByText('About c'))
    const sheet = await screen.findByRole('dialog', { name: 'App c' })
    expect(within(sheet).getAllByRole('button').map((button) => button.textContent).filter((text) => text !== '' && text !== 'Close')).toEqual(
      ['Settings', 'Check for updates', 'Uninstall'],
    )
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
  })

  it('the row is reachable by keyboard: Tab focuses it, Enter and Space open the sheet', async () => {
    renderPage()
    const row = await screen.findByRole('button', { name: 'actions App c' })
    row.focus()
    expect(row).toHaveFocus()
    await userEvent.keyboard('{Enter}')
    expect(await screen.findByRole('dialog', { name: 'App c' })).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'App c' })).toBeNull())
    row.focus()
    await userEvent.keyboard(' ')
    expect(await screen.findByRole('dialog', { name: 'App c' })).toBeInTheDocument()
  })

  it('the sheet of an app not allowed yet has no Allow', async () => {
    renderPage()
    await userEvent.click(await screen.findByText('About b'))
    const sheet = await screen.findByRole('dialog', { name: 'App b' })
    expect(within(sheet).getByRole('button', { name: 'Settings' })).toBeInTheDocument()
    expect(within(sheet).queryByRole('button', { name: 'Allow' })).toBeNull()
  })

  it('Uninstall in the sheet runs the same confirmation', async () => {
    vi.mocked(uninstallApp).mockResolvedValue(removal)
    renderPage()
    await userEvent.click(await screen.findByText('About c'))
    await userEvent.click(within(await screen.findByRole('dialog', { name: 'App c' })).getByRole('button', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('dialog', { name: 'Uninstall' })
    vi.mocked(getAppList).mockResolvedValue([a, b, offer])
    await userEvent.click(within(confirm).getByRole('button', { name: 'Uninstall' }))
    expect(uninstallApp).toHaveBeenCalledWith('c')
    await waitFor(() => expect(screen.queryByText('About c')).toBeNull())
  })
})

describe('the settings popup', () => {
  it('a deep link shows the list with the popup open; closing replaces it with the list', async () => {
    renderPage({ at: ['/settings', '/settings/apps/c'] })
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('App c')).toBeInTheDocument()
    expect(screen.getByText('About a')).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(lastRouter.state.location.pathname).toBe('/settings/apps'))
    await act(() => lastRouter.navigate(-1))
    expect(lastRouter.state.location.pathname).toBe('/settings')
  })
})
