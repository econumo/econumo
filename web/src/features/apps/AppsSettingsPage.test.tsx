import type { ReactNode } from 'react'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { IsRestoringProvider, onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { getAppList, installApp, setAppOrder, uninstallApp } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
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
    website: '', access: 'read', notifications: false, launcherText: '', isGlobal: false, isInstalled: true, isApproved: true, notificationSettings: { send: true, dot: true }, hasNotifications: false, ...over,
  }
}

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
    ],
    { initialEntries: opts.at ?? ['/settings/apps'] },
  )
  render(
    <QueryClientProvider client={client}>
      <IsRestoringProvider value={opts.restoring ?? false}>
        <RouterProvider router={router} />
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
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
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

test('lists installed apps in server order with Official and Not allowed yet marks', async () => {
  renderPage()
  await screen.findByText('App a')
  expect(rowNames()).toEqual(['App a', 'App b', 'App c'])
  const rows = screen.getAllByTestId('installed-row')
  expect(rows[0]).toHaveTextContent('Official')
  expect(rows[1]).toHaveTextContent('Not allowed yet')
  expect(rows[2]).not.toHaveTextContent('Not allowed yet')
  expect(rows[0].querySelector('a')).toHaveAttribute('href', '/settings/apps/a')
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
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_INSTALL, { access: 'read', global: true }))
})

test('Install is disabled offline', async () => {
  renderPage()
  await screen.findByText('Available apps')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Install' })).toBeDisabled()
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

test('the install-by-address section is absent when the server turned it off', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  renderPage()
  await screen.findByText('App a')
  expect(screen.queryByText('Install by address')).not.toBeInTheDocument()
})

test('the install-by-address section shows when the server allows it', async () => {
  renderPage()
  await screen.findByText('App a')
  expect(screen.getByText('Install by address')).toBeInTheDocument()
})

describe('the Activity link', () => {
  it.each([
    ['with no apps', () => vi.mocked(getAppList).mockResolvedValue([]), 'No apps are installed.'],
    ['with a failed list', () => vi.mocked(getAppList).mockRejectedValue(new Error('down')), "Your apps couldn't be loaded."],
    ['with apps', () => vi.mocked(getAppList).mockResolvedValue([a]), 'App a'],
  ])('links to activity even with no apps: %s', async (_name, arrange, shown) => {
    arrange()
    renderPage()
    expect(await screen.findByText(shown)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Activity' })).toHaveAttribute('href', '/settings/profile/activity')
  })

  it('is there while the list is still loading', () => {
    vi.mocked(getAppList).mockImplementation(() => new Promise(() => {}))
    renderPage({ restoring: true })
    expect(screen.getByRole('link', { name: 'Activity' })).toHaveAttribute('href', '/settings/profile/activity')
  })

  it('is absent when the server has apps off', async () => {
    window.econumoConfig = {}
    renderPage()
    await screen.findByText("Apps aren't available on this server.")
    expect(screen.queryByRole('link', { name: 'Activity' })).toBeNull()
  })
})

describe('the settings popup', () => {
  it('the grip is the first thing in a row, before the logo and the name', async () => {
    renderPage()
    await screen.findByText('App a')
    const row = screen.getAllByTestId('installed-row')[0].firstElementChild as HTMLElement
    expect(row.firstElementChild).toHaveAccessibleName('Drag to reorder')
  })

  it('tapping a row opens the popup over the list; Back closes it', async () => {
    renderPage()
    await userEvent.click(await screen.findByText('About a'))
    expect(lastRouter.state.location.pathname).toBe('/settings/apps/a')
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    expect(screen.getByText('About b')).toBeInTheDocument()
    await act(() => lastRouter.navigate(-1))
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('closing a popup opened from the list steps back over its entry', async () => {
    renderPage({ at: ['/settings', '/settings/apps'] })
    await userEvent.click(await screen.findByText('About a'))
    await screen.findByRole('dialog')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(lastRouter.state.location.pathname).toBe('/settings/apps'))
    await act(() => lastRouter.navigate(-1))
    expect(lastRouter.state.location.pathname).toBe('/settings')
  })

  it('Back while an uninstall is in flight leaves the list where it is when the uninstall succeeds', async () => {
    let finish: () => void = () => {}
    vi.mocked(uninstallApp).mockReset().mockImplementation(() => new Promise<void>((resolve) => { finish = resolve }))
    renderPage({ at: ['/settings', '/settings/apps'] })
    await userEvent.click(await screen.findByText('About a'))
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(await within(dialog).findByRole('button', { name: 'Uninstall' }))
    await userEvent.click(within(screen.getAllByRole('dialog').at(-1)!).getByRole('button', { name: 'Uninstall' }))
    await waitFor(() => expect(uninstallApp).toHaveBeenCalledTimes(1))
    await act(() => lastRouter.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
    vi.mocked(getAppList).mockResolvedValue([b, c, offer])
    await act(async () => finish())
    await waitFor(() => expect(screen.queryByText('About a')).toBeNull())
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
  })

  it('a click on the grip does not open the popup', async () => {
    renderPage()
    await screen.findByText('App a')
    await userEvent.click(screen.getAllByRole('button', { name: 'Drag to reorder' })[0])
    expect(lastRouter.state.location.pathname).toBe('/settings/apps')
  })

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
