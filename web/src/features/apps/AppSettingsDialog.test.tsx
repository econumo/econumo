import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, useNavigate, useParams } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { approveApp, getAppList, installApp, setAppNotifications, setAppPermissions } from '@/api/apps'
import type { AppDto, SetAppPermissionsDto } from '@/api/dto/apps'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { toast } from 'sonner'
import { Toaster } from '@/components/ui/sonner'
import { METRICS, trackEvent } from '@/lib/metrics'
import { resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppSettingsDialog } from './AppSettingsDialog'
import { resetCodeResetForTests, type ResetResult } from './codeReset'
import { APPS_REFETCH_MS } from './queries'
import { installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'
import { IDBFactory } from 'fake-indexeddb'
import { appsIssuer } from '@/lib/config'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { savedRowCount } from '@/test/savedRows'
import { authorityEpoch, authorityOf, ensureAppKeys, resetAppKeysForTests } from './appKeys'
import { beginListAttempt, endListAttempt } from './connectivity'
import { entryOf } from './savedEligibility'
import { putRecord, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { ensureSessionHash, sessionHashNow } from './sessionHash'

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
  website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
}
const byAddress: AppDto = { ...app, isGlobal: false, permissions: ['read', 'write'], granted: ['read', 'write'] }
const NOTIFY: AppDto['permissions'] = ['read', 'notifications']

// set-app-permissions as the server answers it: notify sets the switches whether
// the grant is new or already there; a new grant without it turns both on.
function answerPermissions(stored: AppDto, { permission, on, notify }: SetAppPermissionsDto): AppDto {
  if (!on) {
    return { ...stored, granted: stored.granted.filter((p) => p !== permission) }
  }
  const fresh = !stored.granted.includes(permission)
  const granted = fresh ? [...stored.granted, permission] : stored.granted
  if (permission !== 'notifications') {
    return { ...stored, granted }
  }
  return { ...stored, granted, notificationSettings: notify ?? (fresh ? { send: true, dot: true, status: true } : stored.notificationSettings) }
}

function makeClient(staleTime?: number): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  client.setQueryData(['user'], { id: 'u1', options: [{ name: 'onboarding', value: 'completed' }] })
  return client
}

function Popup({ inApp, onReset }: { inApp?: boolean; onReset?: () => Promise<ResetResult> }) {
  const { appId = '' } = useParams()
  const navigate = useNavigate()
  return <AppSettingsDialog key={appId} appId={appId} inApp={inApp} onReset={onReset} onClose={() => void navigate('/settings/apps')} />
}

// The toaster sits outside the routes, so a toast after the popup closed shows too.
function renderPage(client = makeClient(), opts: { inApp?: boolean; onReset?: () => Promise<ResetResult> } = {}) {
  const router = createMemoryRouter(
    [
      { path: '/settings/apps/:appId', element: <Popup inApp={opts.inApp} onReset={opts.onReset} /> },
      { path: '/settings/apps', element: <div>APPS SETTINGS</div> },
      { path: '/apps/:appId', element: <div>APP PAGE</div> },
    ],
    { initialEntries: [`/settings/apps/${ID}`] },
  )
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
      <Toaster />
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
  vi.mocked(setAppNotifications).mockReset()
  vi.mocked(setAppPermissions).mockReset()
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
  vi.restoreAllMocks()
})

const CLOSE = { name: 'Close' }

// The dialog's own X is labelled Close too; the footer button is the last one.
const footerClose = () => screen.getAllByRole('button', CLOSE).at(-1)!

test('the popup shows name, Official, description and access, a single Close, and no Open, Uninstall or Check for updates', async () => {
  renderPage()
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('heading', { name: 'App settings' })).toBeInTheDocument()
  expect(await within(dialog).findByText('Read your data')).toBeInTheDocument()
  expect(within(dialog).getByText('Splitter')).toBeInTheDocument()
  expect(within(dialog).getByText('Official')).toBeInTheDocument()
  expect(within(dialog).getByText('Split bills.')).toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Uninstall' })).not.toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Check for updates' })).not.toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  expect(within(dialog).queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
  expect(within(dialog).queryByText('App address')).not.toBeInTheDocument()
  expect(within(dialog).queryByText('https://app.test')).not.toBeInTheDocument()
  expect(document.querySelector('iframe')).toBeNull()
})

test('Close in the footer of an app without notifications closes the popup', async () => {
  const { router } = renderPage()
  await screen.findByText('Read your data')
  await userEvent.click(footerClose())
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
})

test('an app installed by address shows its address once, read-only, above Access', async () => {
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  renderPage()
  const access = await screen.findByRole('list', { name: 'Access' })
  const address = screen.getByText('https://app.test')
  expect(screen.getByText('App address')).toBeInTheDocument()
  expect(screen.queryByText('From app.test')).not.toBeInTheDocument()
  expect(address.closest('input, textarea, button, a')).toBeNull()
  expect(address.compareDocumentPosition(access) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

describe('MCP connector', () => {
  const MCP_URL = 'https://app.test/mcp'
  const section = () => screen.queryByRole('heading', { name: 'MCP connector' })

  test.each([['official', app], ['installed by address', byAddress]])('an approved app (%s) with its own MCP server shows the address, and copying it fires the event', async (_name, target) => {
    vi.mocked(getAppList).mockResolvedValue([{ ...target, mcpUrl: MCP_URL }])
    const user = userEvent.setup()
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    renderPage()
    expect(await screen.findByRole('heading', { name: 'MCP connector' })).toBeInTheDocument()
    expect(screen.getByText(MCP_URL)).toBeInTheDocument()
    expect(screen.getByText('Add this address to Claude or another AI assistant as an MCP server. It signs in with your Econumo account.')).toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_MCP_URL_COPY)
    // Copying needs no connection.
    act(() => onlineManager.setOnline(false))
    await user.click(screen.getByRole('button', { name: 'Copy address' }))
    expect(writeText).toHaveBeenCalledExactlyOnceWith(MCP_URL)
    expect(await screen.findByRole('button', { name: 'Address copied' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_MCP_URL_COPY)
  })

  test('a copy the browser refused is neither shown as done nor counted', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, mcpUrl: MCP_URL }])
    const user = userEvent.setup()
    const writeText = vi.fn().mockRejectedValue(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Copy address' }))
    await waitFor(() => expect(writeText).toHaveBeenCalled())
    expect(screen.getByRole('button', { name: 'Copy address' })).toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_MCP_URL_COPY)
  })

  // A list saved before the upgrade lacks the field.
  test.each([['no address', { ...app, mcpUrl: '' }], ['no field', app]])('an app with %s has no section', async (_name, target) => {
    vi.mocked(getAppList).mockResolvedValue([target])
    renderPage()
    await screen.findByText('Read your data')
    expect(section()).not.toBeInTheDocument()
  })

  test('an app not allowed yet has no section', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, mcpUrl: MCP_URL, isApproved: false, granted: [], approval: '' }])
    renderPage()
    await screen.findByText('Split bills.')
    expect(section()).not.toBeInTheDocument()
    expect(screen.queryByText(MCP_URL)).not.toBeInTheDocument()
  })
})

function permissionRows(access: HTMLElement): (string | undefined)[] {
  return within(access).getAllByRole('listitem').map((li) => li.dataset.testid)
}

const ALLOW = { name: 'Allow notifications' }
const ALERTS = { name: 'Alerts' }
const BADGE = { name: 'Badge' }
const STATUS = { name: 'Status text' }

const notificationsList = () => screen.getByRole('list', { name: 'Notifications' })

test.each([
  ['read, without notifications', app, ['app-permission-read'], undefined],
  ['write, notifications granted', { ...byAddress, permissions: ['read', 'write', 'notifications'], granted: ['read', 'write', 'notifications'] } as AppDto, ['app-permission-read', 'app-permission-write'], true],
  ['notifications asked, not granted', { ...app, permissions: NOTIFY }, ['app-permission-read'], false],
])('the Access block lists what the app asks for, notifications aside in their own section: %s', async (_name, target, rows, allowed) => {
  vi.mocked(getAppList).mockResolvedValue([target])
  renderPage()
  const access = await screen.findByRole('list', { name: 'Access' })
  expect(permissionRows(access)).toEqual(rows)
  expect(within(access).queryByRole('button')).not.toBeInTheDocument()
  expect(within(access).queryByRole('switch')).not.toBeInTheDocument()
  expect(screen.queryByTestId('app-permission-notifications')).not.toBeInTheDocument()
  if (allowed === undefined) {
    expect(screen.queryByRole('list', { name: 'Notifications' })).not.toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  } else {
    expect(access.compareDocumentPosition(notificationsList()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(within(notificationsList()).getByRole('switch', ALLOW)).toHaveAttribute('aria-checked', String(allowed))
    expect(screen.queryAllByRole('switch', ALERTS)).toHaveLength(allowed ? 1 : 0)
  }
})

describe('the Allow notifications switch', () => {
  let stored: AppDto

  beforeEach(() => {
    stored = { ...app, permissions: NOTIFY, granted: ['read'] }
    vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored]))
    vi.mocked(setAppPermissions).mockImplementation((req) => {
      stored = answerPermissions(stored, req)
      return Promise.resolve(stored)
    })
  })

  async function allowSwitch() {
    const toggle = await screen.findByRole('switch', ALLOW)
    await waitFor(() => expect(toggle).toBeEnabled())
    return toggle
  }

  const subRows = () => ['send', 'dot', 'status'].map((key) => screen.queryByTestId(`app-notifications-${key}`))

  test('not granted, it shows alone; turning it on posts one set-app-permissions with all three on, shows them on, and fires the event', async () => {
    renderPage()
    const toggle = await allowSwitch()
    expect(toggle).not.toBeChecked()
    expect(screen.getByTestId('app-notifications-allow')).toHaveTextContent('Allow notifications')
    expect(subRows()).toEqual([null, null, null])
    await userEvent.click(toggle)
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    expect(setAppPermissions).toHaveBeenCalledExactlyOnceWith({ id: ID, permissions: NOTIFY, permission: 'notifications', on: true, notify: { send: true, dot: true, status: true } })
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    for (const sub of [ALERTS, BADGE, STATUS]) {
      expect(screen.getByRole('switch', sub)).toBeChecked()
    }
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: true, global: true })
  })

  test('granted, turning it off posts set-app-permissions notifications off, without notify, and hides the three', async () => {
    stored = { ...stored, granted: NOTIFY, notificationSettings: { send: true, dot: false, status: true } }
    renderPage()
    const toggle = await allowSwitch()
    expect(toggle).toBeChecked()
    expect(screen.getByRole('switch', BADGE)).not.toBeChecked()
    await userEvent.click(toggle)
    expect(setAppPermissions).toHaveBeenCalledExactlyOnceWith({ id: ID, permissions: NOTIFY, permission: 'notifications', on: false })
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).not.toBeChecked()
    expect(subRows()).toEqual([null, null, null])
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: false, global: true })
  })

  test('it sends the list as shown: a name this build does not know is left out', async () => {
    stored = { ...stored, permissions: ['read', 'admin', 'notifications'] as AppDto['permissions'] }
    renderPage()
    await userEvent.click(await allowSwitch())
    expect(setAppPermissions).toHaveBeenCalledWith({ id: ID, permissions: NOTIFY, permission: 'notifications', on: true, notify: { send: true, dot: true, status: true } })
  })

  test('offline it is disabled and posts nothing', async () => {
    onlineManager.setOnline(false)
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [stored])
    renderPage(client)
    const toggle = await screen.findByRole('switch', ALLOW)
    expect(toggle).toBeDisabled()
    await userEvent.click(toggle)
    expect(setAppPermissions).not.toHaveBeenCalled()
  })

  test('a failed save shows the message and turns the switch back', async () => {
    vi.mocked(setAppPermissions).mockRejectedValue(new Error('down'))
    renderPage()
    await userEvent.click(await allowSwitch())
    expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
    expect(screen.getByRole('switch', ALLOW)).not.toBeChecked()
    expect(subRows()).toEqual([null, null, null])
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_PERMISSIONS_SET, expect.anything())
  })
})

describe('the ai permission switch', () => {
  const ASKS: AppDto['permissions'] = ['read', 'notifications', 'ai']
  const AI_SWITCH = { name: 'Use AI with your data' }
  let stored: AppDto

  beforeEach(() => {
    stored = { ...app, permissions: ASKS, granted: ['read', 'notifications'] }
    vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored]))
  })

  async function enabledSwitch(name: { name: string }) {
    const toggle = await screen.findByRole('switch', name)
    await waitFor(() => expect(toggle).toBeEnabled())
    return toggle
  }

  test('flipping ai posts that one permission and nothing about notifications', async () => {
    vi.mocked(setAppPermissions).mockImplementation(() => {
      stored = { ...stored, granted: ['read', 'notifications', 'ai'] }
      return Promise.resolve(stored)
    })
    renderPage()
    const toggle = await enabledSwitch(AI_SWITCH)
    expect(toggle).not.toBeChecked()
    await userEvent.click(toggle)
    expect(setAppPermissions).toHaveBeenCalledWith({ id: ID, permissions: ASKS, permission: 'ai', on: true })
    await waitFor(() => expect(screen.getByRole('switch', AI_SWITCH)).toBeChecked())
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
  })

  test('withdrawing notifications posts only notifications', async () => {
    stored = { ...stored, notificationSettings: { send: true, dot: false, status: true } }
    vi.mocked(setAppPermissions).mockImplementation(() => {
      stored = { ...stored, granted: ['read'] }
      return Promise.resolve(stored)
    })
    renderPage()
    await userEvent.click(await enabledSwitch(ALLOW))
    expect(setAppPermissions).toHaveBeenCalledExactlyOnceWith({ id: ID, permissions: ASKS, permission: 'notifications', on: false })
  })

  test('while pending only the named row shows the requested state; a failure shows the saved state again', async () => {
    let reject: (err: Error) => void = () => {}
    vi.mocked(setAppPermissions).mockImplementation(() => new Promise<AppDto>((_resolve, rej) => {
      reject = rej
    }))
    // Both saved off, so a pending state leaking to the other row would show.
    stored = { ...stored, granted: ['read'] }
    renderPage()
    await userEvent.click(await enabledSwitch(ALLOW))
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    expect(screen.getByRole('switch', AI_SWITCH)).not.toBeChecked()
    act(() => reject(new Error('down')))
    expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
    expect(screen.getByRole('switch', ALLOW)).not.toBeChecked()
    expect(screen.getByRole('switch', AI_SWITCH)).not.toBeChecked()
  })

  // Fails the named permission's saves and answers the others as the server does.
  function failing(permission: AppDto['permissions'][number]) {
    vi.mocked(setAppPermissions).mockImplementation((req) => {
      if (req.permission === permission) {
        return Promise.reject(new Error('down'))
      }
      stored = answerPermissions(stored, req)
      return Promise.resolve(stored)
    })
  }

  test('a failed save leaves no message once a later save succeeds: the message is the latest attempt', async () => {
    failing('ai')
    renderPage()
    await userEvent.click(await enabledSwitch(AI_SWITCH))
    expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
    await userEvent.click(await enabledSwitch(ALLOW))
    await waitFor(() => expect(setAppPermissions).toHaveBeenLastCalledWith({ id: ID, permissions: ASKS, permission: 'notifications', on: false }))
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.queryByText("Couldn't save. Try again.")).not.toBeInTheDocument()
  })

  test('a failed notification save leaves no message once a later permission save succeeds', async () => {
    failing('notifications')
    renderPage()
    await userEvent.click(await enabledSwitch(ALLOW))
    expect(await screen.findByText("Couldn't save. Try again.")).toBeInTheDocument()
    await userEvent.click(await enabledSwitch(AI_SWITCH))
    await waitFor(() => expect(screen.getByRole('switch', AI_SWITCH)).toBeChecked())
    await waitFor(() => expect(screen.getByRole('switch', AI_SWITCH)).toBeEnabled())
    expect(screen.queryByText("Couldn't save. Try again.")).not.toBeInTheDocument()
  })
})

describe('an app installed by the administrator', () => {
  test('with notifications: the Access block lists the rest, the Notifications section shows them on, and nothing says who installed it', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: NOTIFY, granted: NOTIFY, approvedByOperator: true }])
    renderPage()
    const access = await screen.findByRole('list', { name: 'Access' })
    expect(permissionRows(access)).toEqual(['app-permission-read'])
    for (const sw of [ALLOW, ALERTS, BADGE, STATUS]) {
      expect(within(notificationsList()).getByRole('switch', sw)).toBeChecked()
    }
    expect(screen.queryByText(/administrator/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  })

  test('without notifications its manifest asks for: Allow notifications off, no switches under it, a Close button', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: NOTIFY, granted: ['read'], approvedByOperator: true }])
    renderPage()
    expect(await screen.findByRole('switch', ALLOW)).not.toBeChecked()
    expect(screen.queryByRole('switch', ALERTS)).not.toBeInTheDocument()
    expect(screen.queryByRole('switch', BADGE)).not.toBeInTheDocument()
    expect(screen.queryByRole('switch', STATUS)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Close' }).length).toBe(2)
  })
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

test('Escape closes the popup through onClose', async () => {
  const { router } = renderPage()
  await screen.findByText('Read your data')
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
})

test.each([
  ['the list', false],
  ['the app', true],
])('opening the popup from %s fires appAppSettingsView once', async (_name, inApp) => {
  renderPage(makeClient(), { inApp })
  await screen.findByText('Read your data')
  const views = vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.APP_SETTINGS_VIEW)
  expect(views).toEqual([[METRICS.APP_SETTINGS_VIEW, { inApp }]])
})

test('an app not allowed yet waits for a fresh list before its description and Close', async () => {
  const client = makeClient(TEN_MINUTES)
  client.setQueryData(queryKeys.apps, [{ ...app, isApproved: false }])
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage(client)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  expect(await screen.findByRole('status')).toBeInTheDocument()
  expect(screen.queryByText('Split bills.')).not.toBeInTheDocument()
  expect(screen.queryByRole('list', { name: 'Access' })).not.toBeInTheDocument()
  expect(screen.getAllByRole('button', CLOSE)).toHaveLength(1)
  await act(async () => {
    release([{ ...app, isApproved: false }])
  })
  expect(await screen.findByText('Split bills.')).toBeInTheDocument()
  expect(screen.getAllByRole('button', CLOSE)).toHaveLength(2)
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
})

test.each([
  ['not allowed yet', { isApproved: false }],
  ['allowed', { isApproved: true }],
])('an app on the shell origin, %s, shows the notice and no Allow or Uninstall', async (_what, over) => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, ...over, origin: window.location.origin }])
  renderPage(makeClient(), { inApp: true })
  expect(await screen.findByText("This app can't be opened: it uses Econumo's own address.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Uninstall' })).not.toBeInTheDocument()
  expect(screen.getAllByRole('button', CLOSE)).toHaveLength(over.isApproved ? 2 : 1)
})

// An HTTP answer; a plain Error is a request that got no response, which opens the view offline.
function serverError(): AxiosError {
  const response = { status: 500, statusText: '', headers: {}, config: { headers: new AxiosHeaders() }, data: {} } as AxiosResponse
  return new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, response)
}

test('a cached app that is not allowed yet shows neither settings nor a footer when the fresh list fails', async () => {
  const client = makeClient(TEN_MINUTES)
  client.setQueryData(queryKeys.apps, [{ ...app, isApproved: false }])
  vi.mocked(getAppList).mockRejectedValue(serverError())
  renderPage(client, { inApp: true })
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  expect(screen.queryByText('Split bills.')).not.toBeInTheDocument()
  expect(screen.getAllByRole('button', CLOSE)).toHaveLength(1)
})

describe('an app that is not allowed yet', () => {
  const asking: AppDto = { ...app, permissions: NOTIFY, granted: [], isApproved: false }

  beforeEach(() => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    vi.mocked(approveApp).mockReset()
  })

  test('the popup shows the card, the description and a single Close: no consent, access, switches or Uninstall', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    renderPage(makeClient(), { inApp: true })
    expect(await screen.findByText('Split bills.')).toBeInTheDocument()
    expect(screen.getAllByText('Splitter')).toHaveLength(1)
    expect(screen.getAllByText('Official')).toHaveLength(1)
    expect(screen.getAllByRole('button', CLOSE)).toHaveLength(2)
    expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Not now' })).not.toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Access' })).not.toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Uninstall' })).not.toBeInTheDocument()
    expect(approveApp).not.toHaveBeenCalled()
  })

  test('an app installed by address shows its address once and no unverified line', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...asking, isGlobal: false }])
    renderPage()
    await screen.findByText('Split bills.')
    expect(screen.getAllByText('https://app.test')).toHaveLength(1)
    expect(screen.queryByText('From app.test')).not.toBeInTheDocument()
    expect(screen.queryByText(/Installed by its address/)).not.toBeInTheDocument()
  })

  test('an app the administrator installed, with its approval taken away, shows no switches', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...asking, approvedByOperator: true, granted: NOTIFY }])
    renderPage()
    await screen.findByText('Split bills.')
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })

  test('Close closes the popup and approves nothing', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    const { router } = renderPage()
    await screen.findByText('Split bills.')
    await userEvent.click(footerClose())
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
    expect(approveApp).not.toHaveBeenCalled()
  })

  test('once the app is allowed elsewhere, the popup turns into the settings in place', async () => {
    vi.mocked(getAppList).mockResolvedValue([asking])
    const { router, client } = renderPage()
    await screen.findByText('Split bills.')
    await refetchApps(client, [{ ...asking, isApproved: true, granted: NOTIFY }])
    expect(await screen.findByRole('switch', ALLOW)).toBeChecked()
    expect(screen.getByRole('switch', ALERTS)).toBeChecked()
    expect(screen.getByRole('switch', BADGE)).toBeChecked()
    expect(screen.getByRole('switch', STATUS)).toBeChecked()
    expect(screen.getByText('Read your data')).toBeInTheDocument()
    expect(screen.getAllByRole('button', CLOSE)).toHaveLength(2)
    expect(router.state.location.pathname).toBe('/settings/apps/' + ID)
  })
})

test('loading, list error with Try again, missing and uninstalled states', async () => {
  let fail: (e: unknown) => void = () => {}
  vi.mocked(getAppList).mockRejectedValue(serverError()).mockImplementationOnce(() => new Promise((_resolve, reject) => { fail = reject }))
  const { client } = renderPage()
  expect(await screen.findByRole('status')).toBeInTheDocument()
  await act(async () => {
    fail(serverError())
  })
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()

  vi.mocked(getAppList).mockResolvedValue([])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()

  vi.mocked(installApp).mockResolvedValue(app)
  await refetchApps(client, [{ ...app, isInstalled: false, isApproved: false }])
  expect(await screen.findByText("This app isn't installed. Install it to open it.")).toBeInTheDocument()
  expect(screen.getByText('Split bills.')).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ id: ID })
  await waitFor(() => expect(screen.getAllByRole('button', CLOSE)).toHaveLength(2))
})

test('a lost approval swaps the settings for the description and Close, with no consent', async () => {
  const notifier: AppDto = { ...app, permissions: NOTIFY, granted: NOTIFY }
  vi.mocked(getAppList).mockResolvedValue([notifier])
  const { client, router } = renderPage()
  await screen.findByRole('switch', ALLOW)
  await refetchApps(client, [{ ...notifier, isApproved: false, granted: [] }])
  await waitFor(() => expect(screen.queryByRole('list', { name: 'Access' })).not.toBeInTheDocument())
  expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
  expect(screen.getByText('Split bills.')).toBeInTheDocument()
  await userEvent.click(footerClose())
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
})

test('offline shows the offline notice', async () => {
  onlineManager.setOnline(false)
  vi.mocked(getAppList).mockResolvedValue([byAddress])
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [byAddress])
  renderPage(client)
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
})

describe('the Notifications section', () => {
  const notifier: AppDto = { ...app, permissions: NOTIFY, granted: NOTIFY }
  const SAVE_FAILED = "Couldn't save. Try again."
  const SWITCH_EVENTS: string[] = [METRICS.APP_NOTIFICATION_SEND_CHANGE, METRICS.APP_NOTIFICATION_DOT_CHANGE, METRICS.APP_NOTIFICATION_STATUS_CHANGE]

  const switchEvents = () => vi.mocked(trackEvent).mock.calls.filter(([name]) => SWITCH_EVENTS.includes(name))

  // The server's state: every answer and every list refetch read it.
  let stored: AppDto

  beforeEach(() => {
    stored = notifier
    vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored]))
    vi.mocked(setAppPermissions).mockImplementation((req) => {
      stored = answerPermissions(stored, req)
      return Promise.resolve(stored)
    })
  })

  const grant = (send: boolean, dot: boolean, status: boolean) => ({ id: ID, permissions: NOTIFY, permission: 'notifications', on: true, notify: { send, dot, status } })
  const withdraw = { id: ID, permissions: NOTIFY, permission: 'notifications', on: false }

  // Waits for the switches to take input and answers the Alerts switch.
  async function ready() {
    const allow = await screen.findByRole('switch', ALLOW)
    await waitFor(() => expect(allow).toBeEnabled())
    return screen.getByRole('switch', ALERTS)
  }

  test('an approved app that asks for notifications shows Allow notifications, the three switches under it with the stored values, and only Close', async () => {
    stored = { ...notifier, notificationSettings: { send: false, dot: true, status: false } }
    renderPage()
    await ready()
    expect(within(notificationsList()).getAllByRole('listitem').map((li) => li.dataset.testid)).toEqual([
      'app-notifications-allow', 'app-notifications-send', 'app-notifications-dot', 'app-notifications-status',
    ])
    expect(screen.getByText('Notifications', { selector: 'h3' })).toBeInTheDocument()
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    expect(screen.getByRole('switch', ALERTS)).not.toBeChecked()
    expect(screen.getByRole('switch', ALERTS)).toHaveAccessibleDescription("Reach you the same way as Econumo's own notifications.")
    expect(screen.getByRole('switch', BADGE)).toBeChecked()
    expect(screen.getByRole('switch', BADGE)).toHaveAccessibleDescription("A dot on the app's icon while it has notifications waiting.")
    expect(screen.getByRole('switch', STATUS)).not.toBeChecked()
    expect(screen.getByRole('switch', STATUS)).toHaveAccessibleDescription('A short line the app shows under its name in the menu.')
    expect(screen.queryByTestId('app-permission-notifications')).not.toBeInTheDocument()
    expect(screen.queryByText('Send you notifications')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', CLOSE)).toHaveLength(2)
  })

  test.each([
    ['does not ask', app],
    ['is not approved', { ...notifier, isApproved: false }],
  ])('an app that %s shows no Notifications section', async (_name, target) => {
    stored = target
    renderPage()
    expect(await screen.findByText('Split bills.')).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.queryByText('Allow notifications')).not.toBeInTheDocument()
  })

  test('granted, turning Badge off saves at once: one set-app-permissions carrying all three, the popup stays, the cache and the event follow', async () => {
    const { router, client } = renderPage()
    await ready()
    await userEvent.click(screen.getByRole('switch', BADGE))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    expect(vi.mocked(setAppPermissions).mock.calls).toEqual([[grant(true, false, true)]])
    expect(setAppNotifications).not.toHaveBeenCalled()
    await waitFor(() => expect(client.getQueryData<AppDto[]>(queryKeys.apps)?.[0].notificationSettings).toEqual({ send: true, dot: false, status: true }))
    await waitFor(() => expect(screen.getByRole('switch', BADGE)).toBeEnabled())
    expect(screen.getByRole('switch', BADGE)).not.toBeChecked()
    expect(screen.getByRole('switch', ALERTS)).toBeChecked()
    expect(screen.getByRole('switch', STATUS)).toBeChecked()
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    expect(router.state.location.pathname).toBe('/settings/apps/' + ID)
    expect(switchEvents()).toEqual([[METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled: false }]])
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_PERMISSIONS_SET, expect.anything())
  })

  test.each([
    ['Alerts', ALERTS, grant(false, true, true), METRICS.APP_NOTIFICATION_SEND_CHANGE],
    ['Status text', STATUS, grant(true, true, false), METRICS.APP_NOTIFICATION_STATUS_CHANGE],
  ])('turning %s off sends the full triple and fires its event', async (_name, sub, body, event) => {
    renderPage()
    await ready()
    await userEvent.click(screen.getByRole('switch', sub))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    expect(vi.mocked(setAppPermissions).mock.calls).toEqual([[body]])
    await waitFor(() => expect(screen.getByRole('switch', sub)).toBeEnabled())
    expect(screen.getByRole('switch', sub)).not.toBeChecked()
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    expect(switchEvents()).toEqual([[event, { enabled: false }]])
  })

  test("changing one switch posts the others' shown values", async () => {
    stored = { ...notifier, notificationSettings: { send: false, dot: true, status: false } }
    renderPage()
    await userEvent.click(await ready())
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalledWith(grant(true, true, false)))
    await waitFor(() => expect(screen.getByRole('switch', ALERTS)).toBeEnabled())
    expect(switchEvents()).toEqual([[METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: true }]])
  })

  test('turning off the last switch on withdraws the permission, and the section shows Allow notifications off alone', async () => {
    stored = { ...notifier, notificationSettings: { send: false, dot: false, status: true } }
    renderPage()
    await ready()
    await userEvent.click(screen.getByRole('switch', STATUS))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    expect(vi.mocked(setAppPermissions).mock.calls).toEqual([[withdraw]])
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).not.toBeChecked()
    expect(screen.queryByRole('switch', ALERTS)).not.toBeInTheDocument()
    expect(screen.queryByRole('switch', BADGE)).not.toBeInTheDocument()
    expect(screen.queryByRole('switch', STATUS)).not.toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: false, global: true })
    expect(switchEvents()).toEqual([])
  })

  test('Allow notifications off withdraws and hides the three; on again turns all three on', async () => {
    stored = { ...notifier, notificationSettings: { send: true, dot: false, status: false } }
    renderPage()
    await ready()
    await userEvent.click(screen.getByRole('switch', ALLOW))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalledWith(withdraw))
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).not.toBeChecked()
    expect(screen.queryByRole('switch', ALERTS)).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('switch', ALLOW))
    await waitFor(() => expect(setAppPermissions).toHaveBeenLastCalledWith(grant(true, true, true)))
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    for (const sub of [ALERTS, BADGE, STATUS]) {
      expect(screen.getByRole('switch', sub)).toBeChecked()
    }
    expect(vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.APP_PERMISSIONS_SET)).toEqual([
      [METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: false, global: true }],
      [METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: true, global: true }],
    ])
  })

  test('offline the switches are disabled and nothing is posted', async () => {
    onlineManager.setOnline(false)
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [notifier])
    renderPage(client)
    await screen.findByRole('switch', ALLOW)
    for (const sw of [ALLOW, ALERTS, BADGE, STATUS]) {
      expect(screen.getByRole('switch', sw)).toBeDisabled()
      await userEvent.click(screen.getByRole('switch', sw))
    }
    expect(footerClose()).toBeEnabled()
    expect(setAppNotifications).not.toHaveBeenCalled()
    expect(setAppPermissions).not.toHaveBeenCalled()
  })

  test('while a save is pending the switches show the target and are disabled, so it is sent once', async () => {
    let answer: () => void = () => {}
    vi.mocked(setAppPermissions).mockImplementation((req) => new Promise((resolve) => {
      answer = () => {
        stored = answerPermissions(stored, req)
        resolve(stored)
      }
    }))
    renderPage()
    await userEvent.click(await ready())
    await waitFor(() => expect(screen.getByRole('switch', BADGE)).toBeDisabled())
    expect(screen.getByRole('switch', ALERTS)).toBeDisabled()
    expect(screen.getByRole('switch', ALERTS)).not.toBeChecked()
    expect(screen.getByRole('switch', ALLOW)).toBeDisabled()
    await userEvent.click(screen.getByRole('switch', ALERTS))
    await userEvent.click(screen.getByRole('switch', BADGE))
    await userEvent.click(screen.getByRole('switch', ALLOW))
    expect(setAppPermissions).toHaveBeenCalledTimes(1)
    await act(async () => {
      answer()
    })
    await waitFor(() => expect(screen.getByRole('switch', ALERTS)).toBeEnabled())
    expect(screen.getByRole('switch', ALERTS)).not.toBeChecked()
    expect(switchEvents()).toEqual([[METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: false }]])
  })

  test('a failed save shows the message, keeps the popup, turns the switch back and changes nothing cached', async () => {
    vi.mocked(setAppPermissions).mockRejectedValue(new Error('down'))
    const { router, client } = renderPage()
    await userEvent.click(await ready())
    expect(await screen.findByRole('alert')).toHaveTextContent(SAVE_FAILED)
    expect(router.state.location.pathname).toBe('/settings/apps/' + ID)
    await waitFor(() => expect(screen.getByRole('switch', ALERTS)).toBeEnabled())
    expect(screen.getByRole('switch', ALERTS)).toBeChecked()
    expect(screen.getByRole('switch', BADGE)).toBeChecked()
    expect(screen.getByRole('switch', STATUS)).toBeChecked()
    expect(client.getQueryData<AppDto[]>(queryKeys.apps)?.[0].notificationSettings).toEqual({ send: true, dot: true, status: true })
    expect(switchEvents()).toEqual([])
  })

  test('a failed Allow notifications off shows the message and the section on again', async () => {
    vi.mocked(setAppPermissions).mockRejectedValue(new Error('down'))
    renderPage()
    await ready()
    await userEvent.click(screen.getByRole('switch', ALLOW))
    expect(await screen.findByText(SAVE_FAILED)).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('switch', ALLOW)).toBeEnabled())
    expect(screen.getByRole('switch', ALLOW)).toBeChecked()
    expect(screen.getByRole('switch', STATUS)).toBeChecked()
  })

  test.each([401, 402])('a save refused with %s shows no inline message: the API client answers it', async (status) => {
    const response = {
      status, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
      data: { success: false, message: 'x', code: status, errors: {} },
    } as AxiosResponse
    vi.mocked(setAppPermissions).mockRejectedValue(new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response))
    renderPage()
    await userEvent.click(await ready())
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    await waitFor(() => expect(screen.getByRole('switch', ALERTS)).toBeEnabled())
    expect(screen.queryByText(SAVE_FAILED)).not.toBeInTheDocument()
  })

  test("a cached list is not saved from: the switches wait for this page's own answer", async () => {
    let answer: () => void = () => {}
    stored = { ...notifier, notificationSettings: { send: true, dot: false, status: true } }
    vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { answer = () => resolve([stored]) }))
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [{ ...notifier, notificationSettings: { send: true, dot: true, status: true } }])
    renderPage(client)
    expect(await screen.findByRole('switch', ALLOW)).toBeDisabled()
    expect(screen.getByRole('switch', BADGE)).toBeDisabled()
    await userEvent.click(screen.getByRole('switch', BADGE))
    expect(setAppPermissions).not.toHaveBeenCalled()
    await act(async () => {
      answer()
    })
    await waitFor(() => expect(screen.getByRole('switch', BADGE)).toBeEnabled())
    expect(screen.getByRole('switch', BADGE)).not.toBeChecked()
    await userEvent.click(screen.getByRole('switch', BADGE))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalledWith(grant(true, true, true)))
  })

  test("a refetch that brings another device's change shows, and the next switch posts from it", async () => {
    const { client } = renderPage()
    await ready()
    await refetchApps(client, [{ ...notifier, notificationSettings: { send: false, dot: true, status: false } }])
    await waitFor(() => expect(screen.getByRole('switch', ALERTS)).not.toBeChecked())
    expect(screen.getByRole('switch', BADGE)).toBeChecked()
    expect(screen.getByRole('switch', STATUS)).not.toBeChecked()
    stored = { ...notifier, notificationSettings: { send: false, dot: true, status: false } }
    await userEvent.click(screen.getByRole('switch', ALERTS))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalledWith(grant(true, true, false)))
  })

  test('withdrawn on another device after the list loaded, a switch still posts one grant with the switches, and it sticks', async () => {
    const { client } = renderPage()
    await ready()
    stored = { ...notifier, granted: ['read'], notificationSettings: { send: false, dot: false, status: false } }
    await userEvent.click(screen.getByRole('switch', BADGE))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    expect(vi.mocked(setAppPermissions).mock.calls).toEqual([[grant(true, false, true)]])
    expect(setAppNotifications).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByRole('switch', BADGE)).toBeEnabled())
    expect(screen.getByRole('switch', ALERTS)).toBeChecked()
    expect(screen.getByRole('switch', BADGE)).not.toBeChecked()
    const cached = client.getQueryData<AppDto[]>(queryKeys.apps)?.[0]
    expect(cached?.granted).toEqual(NOTIFY)
    expect(cached?.notificationSettings).toEqual({ send: true, dot: false, status: true })
    expect(screen.queryByText(SAVE_FAILED)).not.toBeInTheDocument()
  })

  test('an app restored from a snapshot of an earlier build, without notificationSettings, shows all switches on and disabled', async () => {
    vi.mocked(getAppList).mockImplementation(() => new Promise(() => {}))
    const legacy: Partial<AppDto> = { ...notifier }
    delete legacy.notificationSettings
    delete legacy.hasNotifications
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [legacy])
    renderPage(client)
    await screen.findByRole('switch', ALLOW)
    for (const sw of [ALLOW, ALERTS, BADGE, STATUS]) {
      expect(screen.getByRole('switch', sw)).toBeDisabled()
      expect(screen.getByRole('switch', sw)).toBeChecked()
    }
  })

  test('settings a build before Status text wrote show Status text on', async () => {
    vi.mocked(getAppList).mockImplementation(() => new Promise(() => {}))
    const client = makeClient()
    client.setQueryData(queryKeys.apps, [{ ...notifier, notificationSettings: { send: false, dot: true } }])
    renderPage(client)
    expect(await screen.findByRole('switch', STATUS)).toBeChecked()
    expect(screen.getByRole('switch', ALERTS)).not.toBeChecked()
    expect(screen.getByRole('switch', BADGE)).toBeChecked()
  })

  describe('moving to another app', () => {
    const OTHER = '0190c4c2-7a3b-7c8d-9e0f-123456789abd'
    const other: AppDto = { ...notifier, id: OTHER, name: 'Ledger' }

    beforeEach(() => {
      vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored, other]))
    })

    test('a failed save on one app shows nothing on the next', async () => {
      vi.mocked(setAppPermissions).mockRejectedValue(new Error('down'))
      const { router } = renderPage()
      await userEvent.click(await ready())
      expect(await screen.findByText(SAVE_FAILED)).toBeInTheDocument()
      await act(() => router.navigate('/settings/apps/' + OTHER))
      expect(await screen.findByText('Ledger')).toBeInTheDocument()
      expect(screen.queryByText(SAVE_FAILED)).not.toBeInTheDocument()
    })

    test("a pending save on one app does not disable the next one's switches", async () => {
      vi.mocked(setAppPermissions).mockImplementation(() => new Promise(() => {}))
      const { router } = renderPage()
      await userEvent.click(await ready())
      await waitFor(() => expect(screen.getByRole('switch', BADGE)).toBeDisabled())
      await act(() => router.navigate('/settings/apps/' + OTHER))
      expect(await screen.findByText('Ledger')).toBeInTheDocument()
      await waitFor(() => expect(screen.getByRole('switch', ALERTS)).toBeEnabled())
      for (const sw of [ALLOW, BADGE, STATUS]) {
        expect(screen.getByRole('switch', sw)).toBeEnabled()
      }
    })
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
    expect(await screen.findByText('Read your data')).toBeInTheDocument()
    switchSessionInOtherTab()
    await act(() => vi.advanceTimersByTimeAsync(APPS_REFETCH_MS + 1_000))
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
    expect(screen.queryByText('Read your data')).toBeNull()
  })

  test('for an app not allowed yet, the notice replaces the description and Close and stays', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
    const client = makeClient()
    installAppsSessionListener(client)
    renderPage(client)
    expect(await screen.findByText('Split bills.')).toBeInTheDocument()
    switchSessionInOtherTab()
    await act(() => vi.advanceTimersByTimeAsync(APPS_REFETCH_MS + 1_000))
    expect(screen.queryByText('Split bills.')).toBeNull()
    expect(screen.getAllByRole('button', CLOSE)).toHaveLength(1)
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
  })
})

describe('Reset app', () => {
  const offlineApp: AppDto = { ...app, offline: true }
  const RESET_SRC = 'https://app.test/.well-known/econumo-reset.html'
  const REQUESTED = 'econumo-app-reset:https://app.test'
  const HINT = 'Downloads the app again. Changes you have not saved in the app are lost. Nothing in your account is deleted.'
  const DONE = 'The app was reset.'
  const FAILED = 'Could not reset the app. Check your connection and try again.'

  const resetFrames = () => [...document.querySelectorAll<HTMLIFrameElement>(`iframe[src="${RESET_SRC}"]`)]
  const resetEvents = () => vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET)
  const resetButton = () => screen.findByRole('button', { name: 'Reset app' })

  // ok: false is answered twice: once, and once more to the retry.
  async function answerReset(ok: boolean): Promise<void> {
    await waitFor(() => expect(resetFrames()).toHaveLength(1))
    const frame = resetFrames()[0]
    const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
    act(() => {
      frame.dispatchEvent(new Event('load'))
    })
    const id = (post.mock.calls[0][0] as { id: string }).id
    const answer = () => act(async () => {
      window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok }, origin: 'https://app.test', source: frame.contentWindow }))
    })
    await answer()
    if (!ok) {
      await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
      await answer()
    }
    await waitFor(() => expect(resetFrames()).toHaveLength(0))
  }

  function deferred(): { promise: Promise<ResetResult>; resolve: (r: ResetResult) => void } {
    let resolve: (r: ResetResult) => void = () => {}
    const promise = new Promise<ResetResult>((r) => { resolve = r })
    return { promise, resolve }
  }

  beforeEach(() => {
    toast.dismiss()
    vi.mocked(getAppList).mockResolvedValue([offlineApp])
  })

  afterEach(() => {
    resetFrames().forEach((f) => f.remove())
    resetCodeResetForTests()
  })

  test('shows with its hint for an installed, approved app with offline: true', async () => {
    renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    expect(screen.getByText(HINT)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
  })

  test.each([
    ['offline: false', { offline: false }],
    ['not for this server', { notForServer: true }],
    ['not installed', { isInstalled: false, isApproved: false }],
    ['not approved', { isApproved: false }],
    ["at Econumo's own origin", { origin: window.location.origin }],
  ] as [string, Partial<AppDto>][])('does not show for an app %s', async (_name, change) => {
    vi.mocked(getAppList).mockResolvedValue([{ ...offlineApp, ...change }])
    renderPage()
    await screen.findByText('Splitter')
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByRole('button', { name: 'Reset app' })).toBeNull()
    expect(screen.queryByText(HINT)).toBeNull()
  })

  test('is disabled until this view has a fresh list', async () => {
    const client = makeClient(TEN_MINUTES)
    client.setQueryData(queryKeys.apps, [offlineApp])
    vi.mocked(getAppList).mockReturnValue(new Promise(() => {}))
    renderPage(client)
    expect(await resetButton()).toBeDisabled()
  })

  test('is disabled offline', async () => {
    renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    act(() => onlineManager.setOnline(false))
    expect(button).toBeDisabled()
  })

  test('is disabled while a permission switch is being saved', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...offlineApp, permissions: NOTIFY, granted: ['read'] }])
    vi.mocked(setAppPermissions).mockReturnValue(new Promise(() => {}))
    renderPage()
    const button = await resetButton()
    const sw = await screen.findByRole('switch', ALLOW)
    await waitFor(() => expect(sw).toBeEnabled())
    expect(button).toBeEnabled()
    await userEvent.click(sw)
    await waitFor(() => expect(button).toBeDisabled())
  })

  test('opened from Settings, a click owes and runs the reset: one frame, the toast, one settings event, and the button works again', async () => {
    renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    expect(localStorage.getItem(REQUESTED)).not.toBeNull()
    expect(button).toBeDisabled()
    await answerReset(true)
    expect(await screen.findByText(DONE)).toBeInTheDocument()
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
    await waitFor(() => expect(button).toBeEnabled())
    expect(screen.queryByRole('dialog')).toBeInTheDocument()
  })

  test('a failure shows the message as an alert, without a toast, and the button works again; the event came at the start', async () => {
    renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    await answerReset(false)
    const dialog = screen.getByRole('dialog')
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(FAILED)
    expect(screen.getAllByText(FAILED)).toHaveLength(1)
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    await waitFor(() => expect(resetFrames()).toHaveLength(1))
    await waitFor(() => expect(within(dialog).queryByRole('alert')).toBeNull())
  })

  test('two quick clicks run one reset', async () => {
    const run = deferred()
    const onReset = vi.fn(() => run.promise)
    renderPage(makeClient(), { onReset })
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.dblClick(button)
    expect(onReset).toHaveBeenCalledTimes(1)
    await act(async () => run.resolve('done'))
    expect(await screen.findByText(DONE)).toBeInTheDocument()
    expect(resetEvents()).toHaveLength(1)
  })

  test('with onReset the popup runs nothing itself and reports the promise it is given', async () => {
    const run = deferred()
    const onReset = vi.fn(() => run.promise)
    renderPage(makeClient(), { onReset, inApp: true })
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    expect(onReset).toHaveBeenCalledTimes(1)
    expect(localStorage.getItem(REQUESTED)).toBeNull()
    expect(resetFrames()).toHaveLength(0)
    await act(async () => run.resolve('failed'))
    expect(await screen.findByRole('alert')).toHaveTextContent(FAILED)
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
  })

  test('closed while its own reset runs, the toast and the event still come once', async () => {
    const { router } = renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    await userEvent.click(footerClose())
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
    await answerReset(true)
    expect(await screen.findByText(DONE)).toBeInTheDocument()
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
  })

  test('closed while its own reset runs, a failure shows as an error toast', async () => {
    const { router } = renderPage()
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    await userEvent.click(footerClose())
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
    await answerReset(false)
    expect(await screen.findByText(FAILED)).toBeInTheDocument()
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
  })

  test("closed while the host's reset runs, a failure is left to the host's notice", async () => {
    const run = deferred()
    const { router } = renderPage(makeClient(), { onReset: () => run.promise, inApp: true })
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    await userEvent.click(footerClose())
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apps'))
    await act(async () => run.resolve('failed'))
    await act(async () => {})
    expect(screen.queryByText(FAILED)).toBeNull()
  })

  test('a reset that ends after the session changed says nothing; its event came at the start', async () => {
    const run = deferred()
    renderPage(makeClient(), { onReset: () => run.promise })
    const button = await resetButton()
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    setToken('t2', 'u2')
    await act(async () => run.resolve('done'))
    await act(async () => {})
    expect(screen.queryByText(DONE)).toBeNull()
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
  })

  describe('with saved data', () => {
    const SAVED_HINT = 'The data this app saved on this device is deleted too.'

    beforeEach(async () => {
      globalThis.indexedDB = new IDBFactory()
      await resetSavedStoreForTests()
      resetAppKeysForTests()
      installLocks(fakeLocks())
      await ensureSessionHash()
      const keys = await ensureAppKeys(ID, authorityOf(entryOf(offlineApp)), { token: 't1', epoch: authorityEpoch(ID) })
      if (typeof keys === 'string') {
        throw new Error(keys)
      }
      const now = Date.now()
      const r: SavedRecord = {
        userId: 'u1', issuer: appsIssuer(), appId: ID, origin: app.origin, approval: 'appr-1', permissions: ['read'], granted: ['read'],
        offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
        launcher: { name: app.name, icon: app.icon, origin: app.origin, page: app.page, isGlobal: true, notForServer: false, logo: '' },
        data: 'kept', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
      }
      expect(await putRecord(r, () => true)).toBe('stored')
    })

    afterEach(() => {
      removeLocks()
    })

    test('shows resetSavedHint when a record exists, and deletes it with the reset', async () => {
      renderPage()
      const button = await resetButton()
      expect(await screen.findByText(SAVED_HINT)).toBeInTheDocument()
      await waitFor(() => expect(button).toBeEnabled())
      await userEvent.click(button)
      await answerReset(true)
      expect(await screen.findByText(DONE)).toBeInTheDocument()
      expect(await savedRowCount()).toBe(0)
    })

    test('with the list hanging and the browser online, Reset app is held and the saved row stays', async () => {
      const { client } = renderPage()
      const button = await resetButton()
      await waitFor(() => expect(button).toBeEnabled())
      act(() => endListAttempt(client, beginListAttempt(client), false))
      expect(onlineManager.isOnline()).toBe(true)
      await waitFor(() => expect(button).toBeDisabled())
      await userEvent.click(button)
      expect(resetFrames()).toHaveLength(0)
      expect(await savedRowCount()).toBe(1)
    })
  })
})
