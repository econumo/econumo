import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { getAppActivityList, getAppList, installApp, issueAppCode, setAppNotifications, uninstallApp, updateApp } from '@/api/apps'
import type { AppDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { Toaster } from '@/components/ui/sonner'
import { METRICS, trackEvent } from '@/lib/metrics'
import { resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppSettingsPage } from './AppSettingsPage'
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
const C1 = 'a'.repeat(43)

const app: AppDto = {
  id: ID, name: 'Splitter', description: 'Split bills.', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
  settings: '/settings', website: '', access: 'read', notifications: false, launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, notificationSettings: { send: true, dot: true }, hasNotifications: false,
}
const byAddress: AppDto = { ...app, isGlobal: false, access: 'write' }

let codes: { resolve(v: IssueAppCodeResultDto): void; reject(e: unknown): void }[] = []

function refusal(messageCode: string): AxiosError {
  const response = {
    status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'Translated text', code: 400, errors: {}, messageCode },
  } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function makeClient(staleTime?: number): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  client.setQueryData(['user'], { id: 'u1', options: [{ name: 'onboarding', value: 'completed' }] })
  return client
}

function renderPage(client = makeClient()) {
  const router = createMemoryRouter(
    [
      { path: '/settings/apps/:appId', element: <><AppSettingsPage /><Toaster /></> },
      { path: '/settings/apps', element: <div>APPS SETTINGS</div> },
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

function frameEl(): HTMLIFrameElement | null {
  return document.querySelector('iframe')
}

async function findFrame(): Promise<HTMLIFrameElement> {
  await waitFor(() => expect(frameEl()).not.toBeNull())
  return frameEl()!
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
  codes = []
  vi.mocked(trackEvent).mockClear()
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  vi.mocked(getAppActivityList).mockReset().mockResolvedValue({ items: [], apps: [], timezone: 'UTC', nextCursor: null })
  vi.mocked(installApp).mockReset()
  vi.mocked(uninstallApp).mockReset()
  vi.mocked(updateApp).mockReset()
  vi.mocked(setAppNotifications).mockReset()
  vi.mocked(issueAppCode).mockReset().mockImplementation(() => new Promise((resolve, reject) => { codes.push({ resolve, reject }) }))
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
  vi.restoreAllMocks()
})

test('header shows name, access in words, Uninstall, and Check for updates only for an app installed by address', async () => {
  renderPage()
  await findFrame()
  expect(screen.getAllByText('Splitter').length).toBeGreaterThan(0)
  expect(screen.getByText('Can read your data')).toBeInTheDocument()
  expect(screen.getByText('Official')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', `/apps/${ID}`)
  expect(screen.queryByRole('button', { name: 'Check for updates' })).not.toBeInTheDocument()
})

test('Check for updates on an app installed by address sends update-app and confirms', async () => {
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  vi.mocked(updateApp).mockResolvedValue(byAddress)
  renderPage()
  expect(await screen.findByText('Can read and change your data')).toBeInTheDocument()
  expect(screen.getByText('From app.test')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Check for updates' }))
  expect(updateApp).toHaveBeenCalledWith(ID)
  expect(await screen.findByText('Checked for updates.')).toBeInTheDocument()
})

test.each([
  ['an app installed by address, which leaves the list', byAddress, [] as AppDto[], { global: false, access: 'write' }],
  ['an official app, which stays listed as not installed', app, [{ ...app, isInstalled: false, isApproved: false }], { global: true, access: 'read' }],
])('Uninstall confirms, sends uninstall-app, returns to Settings > Apps and fires appAppUninstall: %s', async (_name, target, after, props) => {
  vi.mocked(getAppList).mockResolvedValue([target])
  vi.mocked(uninstallApp).mockResolvedValue(undefined)
  const { router } = renderPage()
  await findFrame()
  await userEvent.click(screen.getByRole('button', { name: 'Uninstall' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('Splitter will lose access to your Econumo data and leave the menu.')).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue(after)
  await userEvent.click(within(dialog).getByRole('button', { name: 'Uninstall' }))
  expect(uninstallApp).toHaveBeenCalledWith(ID)
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, props)
})

test('the settings frame mounts only for an approved app with a settings path, after a fresh fetch', async () => {
  const client = makeClient(TEN_MINUTES)
  client.setQueryData(queryKeys.apps, [app])
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage(client)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  expect(screen.getByText('Can read your data')).toBeInTheDocument()
  expect(screen.getByRole('status')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  await act(async () => {
    release([app])
  })
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/settings')
})

test('an unapproved app shows the approval screen, not the frame', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  renderPage()
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Allow' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('an app without a settings surface shows the header alone', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, settings: '' }])
  const { client } = renderPage()
  expect(await screen.findByText('Can read your data')).toBeInTheDocument()
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.dataUpdateCount).toBeGreaterThan(0))
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
  expect(frameEl()).toBeNull()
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
  expect(screen.getByText('Can read your data')).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ id: ID })
  await findFrame()
})

test('a not_approved refusal from the settings frame swaps it for the approval screen', async () => {
  renderPage()
  const iframe = await findFrame()
  await refuseFromFrame(iframe, refusal('authserver.app_not_approved'))
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(iframe).not.toBeInTheDocument()
})

async function refuseFromFrame(iframe: HTMLIFrameElement, err: unknown): Promise<void> {
  vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
  const send = (data: object) => act(() => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, ...data }, origin: 'https://app.test', source: iframe.contentWindow }))
  })
  send({ type: 'ready' })
  send({ type: 'authorize', codeChallenge: C1 })
  await waitFor(() => expect(codes).toHaveLength(1))
  await act(async () => {
    codes[0].reject(err)
  })
}

test('a not_found refusal from the settings frame follows the refetched list to the missing state', async () => {
  renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockResolvedValue([])
  await refuseFromFrame(iframe, refusal('authserver.app_not_found'))
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a not_installed refusal from the settings frame follows the refetched list to Install', async () => {
  renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isInstalled: false, isApproved: false }])
  await refuseFromFrame(iframe, refusal('authserver.app_not_installed'))
  expect(await screen.findByText('You uninstalled this app. Install it again to open it.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Install' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a not_found refusal while the list keeps failing ends in Try again, not a loader', async () => {
  const { client } = renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(frameEl()).toBe(iframe)
  await refuseFromFrame(iframe, refusal('authserver.app_not_found'))
  expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test.each([
  ['an app installed by address leaves the cached list', byAddress, (apps: AppDto[] | undefined) => expect(apps).toEqual([])],
  ['an official app stays cached as not installed', app, (apps: AppDto[] | undefined) => expect(apps?.[0]).toMatchObject({ isInstalled: false, isApproved: false })],
])('after Uninstall with the list refetch failing, %s', async (_name, target, check) => {
  vi.mocked(getAppList).mockResolvedValue([target])
  vi.mocked(uninstallApp).mockResolvedValue(undefined)
  const { router, client } = renderPage()
  await findFrame()
  await userEvent.click(screen.getByRole('button', { name: 'Uninstall' }))
  const dialog = await screen.findByRole('dialog')
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  await userEvent.click(within(dialog).getByRole('button', { name: 'Uninstall' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
  check(client.getQueryData<AppDto[]>(queryKeys.apps))
})

test('a changed settings path re-keys the frame; a lost approval removes it', async () => {
  const { client } = renderPage()
  const iframe = await findFrame()
  await refetchApps(client, [{ ...app, settings: '/prefs' }])
  await waitFor(() => expect(frameEl()?.getAttribute('src')).toBe('https://app.test/prefs'))
  expect(iframe).not.toBeInTheDocument()
  await refetchApps(client, [{ ...app, settings: '/prefs', isApproved: false }])
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a failed background refetch keeps the settings frame', async () => {
  const { client } = renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(screen.queryByText("Your apps couldn't be loaded.")).not.toBeInTheDocument()
  expect(frameEl()).toBe(iframe)
})

test('offline shows the offline notice and no frame, with the header actions disabled', async () => {
  onlineManager.setOnline(false)
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [byAddress])
  renderPage(client)
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Uninstall' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Check for updates' })).toBeDisabled()
  expect(frameEl()).toBeNull()
})

test('list rows and the header show the app description', async () => {
  renderPage()
  await findFrame()
  expect(screen.getByText('Split bills.')).toBeInTheDocument()
})

test('the settings frame is not capped to the settings column', async () => {
  renderPage()
  const iframe = await findFrame()
  expect(iframe.closest('.lg\\:max-w-xl')).toBeNull()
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
    expect(await screen.findByText('Can read your data')).toBeInTheDocument()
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
      expect(await screen.findByText('Ledger', { selector: 'p' })).toBeInTheDocument()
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
      expect(await screen.findByText('Ledger', { selector: 'p' })).toBeInTheDocument()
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

  async function passRefetchInterval(): Promise<void> {
    await act(() => vi.advanceTimersByTimeAsync(APPS_REFETCH_MS + 1_000))
  }

  function expectFinalNotice(): void {
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
    expect(frameEl()).toBeNull()
    expect(screen.queryByRole('status')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Uninstall' })).toBeNull()
    expect(issueAppCode).not.toHaveBeenCalled()
  }

  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })

  afterEach(() => {
    uninstallAppsSessionListenerForTests()
    vi.useRealTimers()
  })

  test.each([
    ['opened with a cached list', true],
    ['opened directly', false],
  ])('the notice stays after the refetch interval and no frame comes back (%s)', async (_name, cached) => {
    const client = makeClient()
    if (cached) {
      client.setQueryData(queryKeys.apps, [app])
    }
    installAppsSessionListener(client)
    renderPage(client)
    const iframe = await findFrame()
    vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
    act(() => {
      window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'ready' }, origin: 'https://app.test', source: iframe.contentWindow }))
    })
    switchSessionInOtherTab()
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
    await passRefetchInterval()
    await passRefetchInterval()
    expectFinalNotice()
  })

  test('from the approval screen, the notice replaces it and stays', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
    const client = makeClient()
    installAppsSessionListener(client)
    renderPage(client)
    expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
    switchSessionInOtherTab()
    await passRefetchInterval()
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull()
    expectFinalNotice()
  })
})
