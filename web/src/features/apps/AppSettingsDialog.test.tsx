import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, useNavigate, useParams } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { approveApp, getAppList, installApp, setAppNotifications, uninstallApp, updateApp } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { Toaster } from '@/components/ui/sonner'
import { METRICS, trackEvent } from '@/lib/metrics'
import { resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppSettingsDialog } from './AppSettingsDialog'
import { APPS_REFETCH_MS } from './queries'
import { installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: 'light' }) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'

const app: AppDto = {
  id: ID, name: 'Splitter', description: 'Split bills.', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
  website: '', access: 'read', notifications: false, launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, notificationSettings: { send: true, dot: true }, hasNotifications: false,
}
const byAddress: AppDto = { ...app, isGlobal: false, access: 'write' }

function makeClient(staleTime?: number): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  client.setQueryData(['user'], { id: 'u1', options: [{ name: 'onboarding', value: 'completed' }] })
  return client
}

function Popup({ onOpen }: { onOpen?: boolean }) {
  const { appId = '' } = useParams()
  const navigate = useNavigate()
  return (
    <AppSettingsDialog
      key={appId}
      appId={appId}
      onClose={() => void navigate('/settings/apps')}
      onUninstalled={() => void navigate('/gone')}
      onOpen={onOpen ? () => void navigate('/closed') : undefined}
    />
  )
}

function renderPage(client = makeClient(), opts: { onOpen?: boolean } = {}) {
  const router = createMemoryRouter(
    [
      { path: '/settings/apps/:appId', element: <><Popup onOpen={opts.onOpen} /><Toaster /></> },
      { path: '/settings/apps', element: <div>APPS SETTINGS</div> },
      { path: '/gone', element: <div>GONE</div> },
      { path: '/closed', element: <div>CLOSED</div> },
      { path: '/apps/:appId', element: <div>APP PAGE</div> },
    ],
    { initialEntries: [`/settings/apps/${ID}`] },
  )
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { router, client }
}

async function refetchApps(client: QueryClient, apps: AppDto[]): Promise<void> {
  vi.mocked(getAppList).mockResolvedValue(apps)
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  resetNavTracking()
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  vi.mocked(trackEvent).mockClear()
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  vi.mocked(installApp).mockReset()
  vi.mocked(uninstallApp).mockReset()
  vi.mocked(updateApp).mockReset()
  vi.mocked(setAppNotifications).mockReset()
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
  vi.restoreAllMocks()
})

test('the popup shows name, Official, description, access, Open and Uninstall; Check for updates only for an app installed by address', async () => {
  renderPage()
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('heading', { name: 'App settings' })).toBeInTheDocument()
  expect(await within(dialog).findByText('Read your data')).toBeInTheDocument()
  expect(within(dialog).getByText('Splitter')).toBeInTheDocument()
  expect(within(dialog).getByText('Official')).toBeInTheDocument()
  expect(within(dialog).getByText('Split bills.')).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Check for updates' })).not.toBeInTheDocument()
  expect(document.querySelector('iframe')).toBeNull()
})

test('Open goes to the app', async () => {
  const { router } = renderPage()
  await userEvent.click(await screen.findByRole('button', { name: 'Open' }))
  await waitFor(() => expect(router.state.location.pathname).toBe(`/apps/${ID}`))
})

test.each([
  ['read, without notifications', app, ['Read your data']],
  ['write, with notifications', { ...byAddress, notifications: true }, ['Read and change your data', 'Send you notifications']],
])('the Access block lists what was approved: %s', async (_name, target, rows) => {
  vi.mocked(getAppList).mockResolvedValue([target])
  renderPage()
  const access = await screen.findByRole('list', { name: 'Access' })
  expect(within(access).getAllByRole('listitem').map((li) => li.firstChild?.textContent)).toEqual(rows)
  expect(within(access).queryByRole('button')).not.toBeInTheDocument()
  expect(screen.queryByRole('group', { name: 'Notifications' }) !== null).toBe(target.notifications)
})

test('the popup has no Activity entry', async () => {
  renderPage()
  const dialog = await screen.findByRole('dialog')
  await within(dialog).findByText('Read your data')
  expect(within(dialog).queryByText('Activity')).not.toBeInTheDocument()
})

test('"Official" is plain text, not a badge', async () => {
  renderPage()
  const official = await screen.findByText('Official')
  expect(official.closest('[data-slot="badge"]')).toBeNull()
})

test('Check for updates on an app installed by address sends update-app and confirms', async () => {
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  vi.mocked(updateApp).mockResolvedValue(byAddress)
  renderPage()
  expect(await screen.findByText('Read and change your data')).toBeInTheDocument()
  expect(screen.getByText('From app.test')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Check for updates' }))
  expect(updateApp).toHaveBeenCalledWith(ID)
  expect(await screen.findByText('Checked for updates.')).toBeInTheDocument()
})

test('Escape closes the popup through onClose', async () => {
  const { router } = renderPage()
  await screen.findByText('Read your data')
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
})

test('inside the app Open is a button that only closes the popup', async () => {
  const { router } = renderPage(makeClient(), { onOpen: true })
  await screen.findByText('Read your data')
  expect(screen.queryByRole('link', { name: 'Open' })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Open' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/closed'))
})

test.each([
  ['the list', false],
  ['the app', true],
])('opening the popup from %s fires appAppSettingsView once', async (_name, inApp) => {
  renderPage(makeClient(), { onOpen: inApp })
  await screen.findByRole('button', { name: 'Uninstall' })
  const views = vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.APP_SETTINGS_VIEW)
  expect(views).toEqual([[METRICS.APP_SETTINGS_VIEW, { inApp }]])
})

test.each([
  ['an app installed by address, which leaves the list', byAddress, [] as AppDto[], { global: false, access: 'write' }],
  ['an official app, which stays listed as not installed', app, [{ ...app, isInstalled: false, isApproved: false }], { global: true, access: 'read' }],
])('Uninstall confirms, sends uninstall-app, leaves through onUninstalled and fires appAppUninstall: %s', async (_name, target, after, props) => {
  vi.mocked(getAppList).mockResolvedValue([target])
  vi.mocked(uninstallApp).mockResolvedValue(undefined)
  const { router } = renderPage()
  await userEvent.click(await screen.findByRole('button', { name: 'Uninstall' }))
  const confirm = await screen.findByRole('alertdialog').catch(() => screen.getAllByRole('dialog').at(-1)!)
  expect(within(confirm).getByText('Splitter will lose access to your Econumo data and leave the menu.')).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue(after)
  await userEvent.click(within(confirm).getByRole('button', { name: 'Uninstall' }))
  expect(uninstallApp).toHaveBeenCalledWith(ID)
  await waitFor(() => expect(router.state.location.pathname).toBe('/gone'))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, props)
})

describe('while an uninstall is in flight', () => {
  async function confirmUninstall() {
    await userEvent.click(await screen.findByRole('button', { name: 'Uninstall' }))
    const confirm = await screen.findByRole('alertdialog').catch(() => screen.getAllByRole('dialog').at(-1)!)
    await userEvent.click(within(confirm).getByRole('button', { name: 'Uninstall' }))
  }

  test('the popup cannot be dismissed and Open is disabled; success still leaves', async () => {
    let finish: () => void = () => {}
    vi.mocked(uninstallApp).mockImplementation(() => new Promise<void>((resolve) => { finish = resolve }))
    const { router } = renderPage()
    await confirmUninstall()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open' })).toBeDisabled())
    expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(router.state.location.pathname).toBe(`/settings/apps/${ID}`)
    vi.mocked(getAppList).mockResolvedValue([])
    await act(async () => finish())
    await waitFor(() => expect(router.state.location.pathname).toBe('/gone'))
  })

  test('a failed uninstall gives the controls back', async () => {
    vi.mocked(uninstallApp).mockRejectedValue(new Error('down'))
    const { router } = renderPage()
    await confirmUninstall()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open' })).toBeEnabled())
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
  })
})

test('the header waits for a fresh list before the approval states', async () => {
  const client = makeClient(TEN_MINUTES)
  client.setQueryData(queryKeys.apps, [{ ...app, isApproved: false }])
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage(client)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  expect(screen.getByRole('status')).toBeInTheDocument()
  expect(screen.queryByText('Split bills.')).not.toBeInTheDocument()
  expect(screen.queryByRole('list', { name: 'Access' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
  await act(async () => {
    release([{ ...app, isApproved: false }])
  })
  expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
})

test.each([
  ['not allowed yet', { isApproved: false }],
  ['allowed', { isApproved: true }],
])('an app on the shell origin, %s, can still be uninstalled from the popup, and the pending-uninstall rules apply', async (_what, over) => {
  let finish: () => void = () => {}
  vi.mocked(uninstallApp).mockImplementation(() => new Promise<void>((resolve) => { finish = resolve }))
  vi.mocked(getAppList).mockResolvedValue([{ ...app, ...over, origin: window.location.origin }])
  renderPage(makeClient(), { onOpen: true })
  expect(await screen.findByText("This app can't be opened: it uses Econumo's own address.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  const uninstalls = screen.getAllByRole('button', { name: 'Uninstall' })
  expect(uninstalls).toHaveLength(1)
  await userEvent.click(uninstalls[0])
  await userEvent.click(within(screen.getAllByRole('dialog').at(-1)!).getByRole('button', { name: 'Uninstall' }))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Uninstall' })).toBeDisabled())
  await userEvent.keyboard('{Escape}')
  expect(screen.getByRole('dialog')).toBeInTheDocument()
  await act(async () => finish())
  expect(await screen.findByText('GONE')).toBeInTheDocument()
})

test('a cached app that is not allowed yet never shows Open when the fresh list fails', async () => {
  const client = makeClient(TEN_MINUTES)
  client.setQueryData(queryKeys.apps, [{ ...app, isApproved: false }])
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  renderPage(client, { onOpen: true })
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
})

describe('an app that is not allowed yet', () => {
  const asking: AppDto = { ...app, notifications: true, isApproved: false }

  beforeEach(() => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    vi.mocked(approveApp).mockReset()
  })

  test('the popup shows the consent once, Uninstall after it, Not now and Allow, and no Open', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    renderPage(makeClient(), { onOpen: true })
    const allow = await screen.findByRole('button', { name: 'Allow' })
    expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
    expect(screen.getAllByText('Official')).toHaveLength(1)
    expect(screen.getAllByText('Split bills.')).toHaveLength(1)
    expect(screen.getAllByText('Splitter')).toHaveLength(1)
    expect(screen.getByText(/read your accounts, transactions/)).toBeInTheDocument()
    const access = screen.getByRole('list', { name: 'Access' })
    expect(within(access).getAllByRole('listitem').map((li) => li.firstChild?.textContent)).toEqual(['Read your data', 'Send you notifications'])
    expect(within(access).getByText(/read your accounts, transactions/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
    const uninstall = screen.getByRole('button', { name: 'Uninstall' })
    const consent = screen.getByText('Send you notifications')
    expect(consent.compareDocumentPosition(uninstall) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Not now' })).toBeInTheDocument()
    expect(allow).toBeInTheDocument()
  })

  test('Not now closes the popup', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    const { router } = renderPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
  })

  test('Allow approves what was shown and the popup turns into the settings in place', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    const approved = { ...asking, isApproved: true }
    vi.mocked(approveApp).mockImplementation(async () => {
      vi.mocked(getAppList).mockResolvedValue([approved])
      return approved
    })
    const { router } = renderPage()
    const allow = await screen.findByRole('button', { name: 'Allow' })
    await waitFor(() => expect(allow).toBeEnabled())
    await userEvent.click(allow)
    expect(approveApp).toHaveBeenCalledWith({ id: ID, origin: 'https://app.test', access: 'read', notifications: true, notificationsAcknowledged: true })
    expect(await screen.findByRole('button', { name: 'Open' })).toBeInTheDocument()
    expect(screen.getByText('Read your data')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Send notifications' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
    expect(router.state.location.pathname).toBe(`/settings/apps/${ID}`)
  })
})

test('loading, list error with Try again, missing and uninstalled states', async () => {
  let fail: (e: unknown) => void = () => {}
  vi.mocked(getAppList).mockRejectedValue(new Error('down')).mockImplementationOnce(() => new Promise((_resolve, reject) => { fail = reject }))
  const { client } = renderPage()
  expect(await screen.findByRole('status')).toBeInTheDocument()
  await act(async () => {
    fail(new Error('down'))
  })
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()

  vi.mocked(getAppList).mockResolvedValue([])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Uninstall' })).not.toBeInTheDocument()

  vi.mocked(installApp).mockResolvedValue(app)
  await refetchApps(client, [{ ...app, isInstalled: false, isApproved: false }])
  expect(await screen.findByText('You uninstalled this app. Install it again to open it.')).toBeInTheDocument()
  expect(screen.getByText('Split bills.')).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ id: ID })
  expect(await screen.findByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
})

test('a lost approval swaps the controls for the approval screen', async () => {
  const { client } = renderPage()
  expect(await screen.findByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
  await refetchApps(client, [{ ...app, isApproved: false }])
  expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
})

test('offline shows the offline notice, with the header actions disabled', async () => {
  onlineManager.setOnline(false)
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [byAddress])
  renderPage(client)
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Uninstall' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Check for updates' })).toBeDisabled()
})

describe('the notification switches', () => {
  const notifier: AppDto = { ...app, notifications: true }
  const SEND = { name: 'Send notifications' }
  const DOT = { name: 'Show a dot on the icon' }

  const switchEvents = () => vi.mocked(trackEvent).mock.calls
    .filter(([name]) => name === METRICS.APP_NOTIFICATION_SEND_CHANGE || name === METRICS.APP_NOTIFICATION_DOT_CHANGE)

  // The server's state: every answer and every list refetch read it.
  let stored: AppDto

  beforeEach(() => {
    stored = notifier
    vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored]))
    vi.mocked(setAppNotifications).mockImplementation(({ send, dot }) => {
      stored = { ...stored, notificationSettings: { send, dot } }
      return Promise.resolve(stored)
    })
  })

  test('an approved app that asks for notifications shows both switches with the stored values', async () => {
    stored = { ...notifier, notificationSettings: { send: false, dot: true } }
    renderPage()
    expect(await screen.findByText('Notifications')).toBeInTheDocument()
    expect(screen.getByRole('switch', SEND)).not.toBeChecked()
    expect(screen.getByRole('switch', SEND)).toHaveAccessibleDescription("Notifications from this app reach you the same way as Econumo's own.")
    expect(screen.getByRole('switch', DOT)).toBeChecked()
    expect(screen.getByRole('switch', DOT)).toHaveAccessibleDescription('The dot stays while the app has notifications waiting.')
  })

  test.each([
    ['does not ask', app],
    ['is not approved', { ...notifier, isApproved: false }],
  ])('an app that %s shows no notifications card', async (_name, target) => {
    stored = target
    renderPage()
    expect(await screen.findByText('Split bills.')).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByText('Send notifications')).not.toBeInTheDocument()
  })

  test('turning Send off posts {id, send: false, dot: <current>} and shows the returned values', async () => {
    stored = { ...notifier, notificationSettings: { send: true, dot: false } }
    renderPage()
    await userEvent.click(await screen.findByRole('switch', SEND))
    expect(setAppNotifications).toHaveBeenCalledWith({ id: ID, send: false, dot: false })
    await waitFor(() => expect(screen.getByRole('switch', SEND)).not.toBeChecked())
    expect(screen.getByRole('switch', DOT)).not.toBeChecked()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: false })
  })

  test('turning Dot off posts {id, send: <current>, dot: false}', async () => {
    renderPage()
    await userEvent.click(await screen.findByRole('switch', DOT))
    expect(setAppNotifications).toHaveBeenCalledWith({ id: ID, send: true, dot: false })
    await waitFor(() => expect(screen.getByRole('switch', DOT)).not.toBeChecked())
    expect(screen.getByRole('switch', SEND)).toBeChecked()
  })

  test('offline both switches are disabled and nothing is posted', async () => {
    onlineManager.setOnline(false)
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [notifier])
    renderPage(client)
    const send = await screen.findByRole('switch', SEND)
    expect(send).toBeDisabled()
    expect(screen.getByRole('switch', DOT)).toBeDisabled()
    await userEvent.click(send)
    expect(setAppNotifications).not.toHaveBeenCalled()
  })

  test('both switches are disabled while a save is pending', async () => {
    let answer: () => void = () => {}
    vi.mocked(setAppNotifications).mockImplementation(({ send, dot }) => new Promise((resolve) => {
      answer = () => {
        stored = { ...stored, notificationSettings: { send, dot } }
        resolve(stored)
      }
    }))
    renderPage()
    await userEvent.click(await screen.findByRole('switch', SEND))
    await waitFor(() => expect(screen.getByRole('switch', DOT)).toBeDisabled())
    expect(screen.getByRole('switch', SEND)).toBeDisabled()
    await userEvent.click(screen.getByRole('switch', DOT))
    expect(setAppNotifications).toHaveBeenCalledTimes(1)
    await act(async () => {
      answer()
    })
    await waitFor(() => expect(screen.getByRole('switch', DOT)).toBeEnabled())
    expect(screen.getByRole('switch', SEND)).not.toBeChecked()
    expect(switchEvents()).toEqual([[METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: false }]])
  })

  test('turning both off and on again posts each change once; the cached app follows each answer', async () => {
    const { client } = renderPage()
    const cached = () => client.getQueryData<AppDto[]>(queryKeys.apps)?.[0].notificationSettings
    const toggle = async (name: { name: string }, expected: { send: boolean; dot: boolean }) => {
      await userEvent.click(screen.getByRole('switch', name))
      await waitFor(() => expect(cached()).toEqual(expected))
      await waitFor(() => expect(screen.getByRole('switch', name)).toBeEnabled())
    }
    await screen.findByRole('switch', SEND)
    await toggle(SEND, { send: false, dot: true })
    await toggle(DOT, { send: false, dot: false })
    await toggle(SEND, { send: true, dot: false })
    await toggle(DOT, { send: true, dot: true })
    expect(vi.mocked(setAppNotifications).mock.calls).toEqual([
      [{ id: ID, send: false, dot: true }],
      [{ id: ID, send: false, dot: false }],
      [{ id: ID, send: true, dot: false }],
      [{ id: ID, send: true, dot: true }],
    ])
    expect(screen.getByRole('switch', SEND)).toBeChecked()
    expect(screen.getByRole('switch', DOT)).toBeChecked()
    expect(switchEvents()).toEqual([
      [METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: false }],
      [METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled: false }],
      [METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: true }],
      [METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled: true }],
    ])
  })

  test('a failed save shows the message and keeps the previous values', async () => {
    vi.mocked(setAppNotifications).mockRejectedValue(new Error('down'))
    const { client } = renderPage()
    await userEvent.click(await screen.findByRole('switch', SEND))
    expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
    expect(screen.getByRole('switch', SEND)).toBeChecked()
    expect(screen.getByRole('switch', DOT)).toBeChecked()
    expect(client.getQueryData<AppDto[]>(queryKeys.apps)?.[0].notificationSettings).toEqual({ send: true, dot: true })
    expect(switchEvents()).toEqual([])
  })

  test.each([401, 402])('a save refused with %s shows no inline message: the API client answers it', async (status) => {
    const response = {
      status, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
      data: { success: false, message: 'x', code: status, errors: {} },
    } as AxiosResponse
    vi.mocked(setAppNotifications).mockRejectedValue(new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response))
    renderPage()
    const send = await screen.findByRole('switch', SEND)
    await waitFor(() => expect(send).toBeEnabled())
    await userEvent.click(send)
    await waitFor(() => expect(setAppNotifications).toHaveBeenCalled())
    await waitFor(() => expect(screen.getByRole('switch', SEND)).toBeEnabled())
    expect(screen.queryByText("Couldn't save. Try again.")).not.toBeInTheDocument()
  })

  test('a cached list is not posted from: the switches wait for this page\'s own answer', async () => {
    let answer: () => void = () => {}
    stored = { ...notifier, notificationSettings: { send: true, dot: false } }
    vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { answer = () => resolve([stored]) }))
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [{ ...notifier, notificationSettings: { send: true, dot: true } }])
    renderPage(client)
    const send = await screen.findByRole('switch', SEND)
    expect(send).toBeDisabled()
    expect(screen.getByRole('switch', DOT)).toBeDisabled()
    await userEvent.click(send)
    expect(setAppNotifications).not.toHaveBeenCalled()
    await act(async () => {
      answer()
    })
    await waitFor(() => expect(screen.getByRole('switch', SEND)).toBeEnabled())
    expect(screen.getByRole('switch', DOT)).not.toBeChecked()
    await userEvent.click(screen.getByRole('switch', SEND))
    expect(setAppNotifications).toHaveBeenCalledWith({ id: ID, send: false, dot: false })
  })

  test('an app restored from a snapshot of an earlier build, without notificationSettings, shows the card with disabled switches', async () => {
    vi.mocked(getAppList).mockImplementation(() => new Promise(() => {}))
    const legacy: Partial<AppDto> = { ...notifier }
    delete legacy.notificationSettings
    delete legacy.hasNotifications
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [legacy])
    renderPage(client)
    const send = await screen.findByRole('switch', SEND)
    expect(send).toBeDisabled()
    expect(send).toBeChecked()
    expect(screen.getByRole('switch', DOT)).toBeDisabled()
    expect(screen.getByRole('switch', DOT)).toBeChecked()
  })

  test('a lost answer to a save the server committed: the list is refetched, so the other switch posts the stored value', async () => {
    vi.mocked(setAppNotifications).mockImplementation(({ send, dot }) => {
      stored = { ...stored, notificationSettings: { send, dot } }
      return Promise.reject(new Error('answer lost'))
    })
    renderPage()
    const send = await screen.findByRole('switch', SEND)
    await waitFor(() => expect(send).toBeEnabled())
    await userEvent.click(send)
    await waitFor(() => expect(screen.getByRole('switch', SEND)).not.toBeChecked())
    await waitFor(() => expect(screen.getByRole('switch', DOT)).toBeEnabled())
    vi.mocked(setAppNotifications).mockImplementation(({ send: s, dot: d }) => {
      stored = { ...stored, notificationSettings: { send: s, dot: d } }
      return Promise.resolve(stored)
    })
    await userEvent.click(screen.getByRole('switch', DOT))
    expect(setAppNotifications).toHaveBeenLastCalledWith({ id: ID, send: false, dot: false })
  })

  describe('moving to another app', () => {
    const OTHER = '0190c4c2-7a3b-7c8d-9e0f-123456789abd'
    const other: AppDto = { ...notifier, id: OTHER, name: 'Ledger' }

    beforeEach(() => {
      vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored, other]))
    })

    test('a failed save on one app shows nothing on the next', async () => {
      vi.mocked(setAppNotifications).mockRejectedValue(new Error('down'))
      const { router } = renderPage()
      await userEvent.click(await screen.findByRole('switch', SEND))
      expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
      await act(() => router.navigate(`/settings/apps/${OTHER}`))
      expect(await screen.findByText('Ledger')).toBeInTheDocument()
      expect(screen.queryByText("Couldn't save. Try again.")).not.toBeInTheDocument()
    })

    test('a pending save on one app does not disable the next one\'s switches', async () => {
      vi.mocked(setAppNotifications).mockImplementation(() => new Promise(() => {}))
      const { router } = renderPage()
      const send = await screen.findByRole('switch', SEND)
      await waitFor(() => expect(send).toBeEnabled())
      await userEvent.click(send)
      await waitFor(() => expect(screen.getByRole('switch', DOT)).toBeDisabled())
      await act(() => router.navigate(`/settings/apps/${OTHER}`))
      expect(await screen.findByText('Ledger')).toBeInTheDocument()
      await waitFor(() => expect(screen.getByRole('switch', SEND)).toBeEnabled())
      expect(screen.getByRole('switch', DOT)).toBeEnabled()
    })
  })

  test('after a save the switches are enabled again while the list refetch is still out', async () => {
    renderPage()
    const send = await screen.findByRole('switch', SEND)
    await waitFor(() => expect(send).toBeEnabled())
    vi.mocked(getAppList).mockImplementation(() => new Promise(() => {}))
    await userEvent.click(send)
    await waitFor(() => expect(setAppNotifications).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.getByRole('switch', SEND)).not.toBeChecked())
    await waitFor(() => expect(screen.getByRole('switch', SEND)).toBeEnabled())
    expect(getAppList).toHaveBeenCalledTimes(2)
  })
})

describe('a session change in another tab', () => {
  const NOTICE = 'You signed in or out in another tab.'

  function switchSessionInOtherTab(): void {
    localStorage.setItem('token', 't2')
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 't1', newValue: 't2', storageArea: localStorage }))
    })
  }

  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })

  afterEach(() => {
    uninstallAppsSessionListenerForTests()
    vi.useRealTimers()
  })

  test('the notice replaces the controls and stays after the refetch interval', async () => {
    const client = makeClient()
    installAppsSessionListener(client)
    renderPage(client)
    expect(await screen.findByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
    switchSessionInOtherTab()
    await act(() => vi.advanceTimersByTimeAsync(APPS_REFETCH_MS + 1_000))
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Uninstall' })).toBeNull()
  })

  test('from the approval screen, the notice replaces it and stays', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
    const client = makeClient()
    installAppsSessionListener(client)
    renderPage(client)
    expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
    switchSessionInOtherTab()
    await act(() => vi.advanceTimersByTimeAsync(APPS_REFETCH_MS + 1_000))
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull()
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
  })
})
