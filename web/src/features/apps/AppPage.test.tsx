import { useState, type ReactNode } from 'react'
import { act, cleanup, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { hydrate, IsRestoringProvider, onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { approveApp, getAppList, installApp, issueAppCode, setAppPermissions } from '@/api/apps'
import type { AppDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { testConfig } from '@/features/appLock/testUtils'
import { toast } from 'sonner'
import { Toaster } from '@/components/ui/sonner'
import { METRICS, trackEvent } from '@/lib/metrics'
import { recordPathname, resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppPage } from './AppPage'
import { recoveryActive, requestFreshAnswer } from './connectivity'
import { moveDrop } from './listState'
import { useAppView } from './useAppView'
import { isResetOwed, resetCodeResetForTests } from './codeReset'
import { APPS_REFETCH_MS, oweResetOfListedApps } from './queries'
import { installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'
import { IDBFactory } from 'fake-indexeddb'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, authorityTick, ensureAppKeys, readRepair, readStop, resetAppKeysForTests } from './appKeys'
import { entryOf } from './savedEligibility'
import { ensureSessionHash } from './sessionHash'
import { holdSavedStore, savedRowCount } from '@/test/savedRows'
import { resetAuthorityForTests } from './authority'
import { APP_LOADER_DELAY_MS } from './AppLoader'
import { CODE_REQUEST_TIMEOUT_MS } from './protocol'
import { readRecord, resetSavedStoreForTests } from './savedStore'
import { appsIssuer } from '@/lib/config'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: 'light' }) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
const OTHER = '0190c4c2-7a3b-7c8d-9e0f-123456789abd'
const C1 = 'a'.repeat(43)

const app: AppDto = {
  id: ID, name: 'Splitter', description: 'Split bills.', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
  website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
}

let compact = false

interface Deferred<T> {
  resolve(v: T): void
  reject(e: unknown): void
}
let codes: Deferred<IssueAppCodeResultDto>[] = []

function refusal(data: Record<string, unknown>): AxiosError {
  const response = {
    status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'Translated text', code: 400, errors: {}, ...data },
  } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

// An HTTP answer: never opens offline. A plain Error is a request that got no response.
function serverError(): AxiosError {
  const response = { status: 500, statusText: '', headers: {}, config: { headers: new AxiosHeaders() }, data: {} } as AxiosResponse
  return new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, response)
}

function user(onboarding: 'completed' | 'started' = 'completed') {
  return { id: 'u1', options: [{ name: 'onboarding', value: onboarding }] }
}

function makeClient(opts: { staleTime?: number; onboarding?: 'completed' | 'started' } = {}): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: opts.staleTime }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  client.setQueryData(['user'], user(opts.onboarding))
  return client
}

function renderPage(url: string | string[] = `/apps/${ID}`, client = makeClient()) {
  const initialEntries = typeof url === 'string' ? [url] : url
  const router = createMemoryRouter(
    [
      { path: '/apps/:appId', element: <AppPage /> },
      { path: '/', element: <div>HOME</div> },
      { path: '/budget', element: <div>BUDGET</div> },
      { path: '/settings/apps/:appId', element: <div>APP SETTINGS</div> },
    ],
    { initialEntries, initialIndex: initialEntries.length - 1 },
  )
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
      <Toaster />
    </QueryClientProvider>,
  )
  return { router, client }
}

const RESET_SRC = 'https://app.test/.well-known/econumo-reset.html'

function frameEl(): HTMLIFrameElement | null {
  return document.querySelector<HTMLIFrameElement>(`iframe:not([src="${RESET_SRC}"])`)
}

function resetFrames(): HTMLIFrameElement[] {
  return [...document.querySelectorAll<HTMLIFrameElement>(`iframe[src="${RESET_SRC}"]`)]
}

async function answerReset(): Promise<void> {
  await waitFor(() => expect(resetFrames()).toHaveLength(1))
  const frame = resetFrames()[0]
  const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
  act(() => {
    frame.dispatchEvent(new Event('load'))
  })
  const id = (post.mock.calls[0][0] as { id: string }).id
  await act(async () => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok: true }, origin: 'https://app.test', source: frame.contentWindow }))
  })
  await waitFor(() => expect(resetFrames()).toHaveLength(0))
}

// Every app frame inserted while it runs, reset frames left out.
function watchAppFrames(): { frames: HTMLIFrameElement[]; stop(): void } {
  const frames: HTMLIFrameElement[] = []
  const observer = new MutationObserver((records) => {
    for (const r of records) {
      r.addedNodes.forEach((n) => {
        const found = n instanceof HTMLIFrameElement ? [n] : n instanceof HTMLElement ? [...n.querySelectorAll('iframe')] : []
        frames.push(...found.filter((f) => f.getAttribute('src') !== RESET_SRC))
      })
    }
  })
  observer.observe(document.body, { childList: true, subtree: true })
  return { frames, stop: () => observer.disconnect() }
}

async function findFrame(): Promise<HTMLIFrameElement> {
  await waitFor(() => expect(frameEl()).not.toBeNull())
  return frameEl()!
}

function fromFrame(data: object, iframe: HTMLIFrameElement): void {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, ...data }, origin: 'https://app.test', source: iframe.contentWindow }))
  })
}

// The frame's init is posted once its payload settles, a few microtasks after ready.
async function sendReady(iframe: HTMLIFrameElement): Promise<void> {
  fromFrame({ type: 'ready' }, iframe)
  await act(async () => {
    for (let i = 0; i < 10; i++) {
      await Promise.resolve()
    }
  })
}

async function readyFrame() {
  const iframe = await findFrame()
  const post = vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
  await sendReady(iframe)
  return { iframe, post }
}

async function refetchApps(client: QueryClient, apps: AppDto[]): Promise<void> {
  vi.mocked(getAppList).mockResolvedValue(apps)
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
}

function pointerMove(dx: number) {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: dx, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

async function refuseCode(iframe: HTMLIFrameElement, err: unknown): Promise<void> {
  fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
  await waitFor(() => expect(codes).toHaveLength(1))
  await act(async () => {
    codes[0].reject(err)
  })
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  resetNavTracking()
  compact = false
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: compact, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  codes = []
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  vi.mocked(installApp).mockReset()
  vi.mocked(approveApp).mockReset()
  vi.mocked(issueAppCode).mockReset().mockImplementation(() => new Promise((resolve, reject) => { codes.push({ resolve, reject }) }))
})

afterEach(() => {
  onlineManager.setOnline(true)
  resetFrames().forEach((f) => f.remove())
  resetCodeResetForTests()
  removeToken()
  vi.restoreAllMocks()
})

test('unavailable when the server has no apps', async () => {
  window.econumoConfig = {}
  renderPage()
  expect(await screen.findByText("Apps aren't available on this server.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  expect(getAppList).not.toHaveBeenCalled()
})

test('an installed, approved app this page\'s config does not allow (installs by address turned off since load): a notice with Reload, not a loader', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isGlobal: false }])
  renderPage()
  expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
  expect(screen.queryByRole('status')).toBeNull()
  expect(frameEl()).toBeNull()
})

test('offline shows the offline notice and no frame', async () => {
  onlineManager.setOnline(false)
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [app])
  renderPage(`/apps/${ID}`, client)
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(screen.getByText('Splitter')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('going offline after the frame mounted keeps the same iframe under the offline notice', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  act(() => onlineManager.setOnline(false))
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(frameEl()).toBe(iframe)
  act(() => onlineManager.setOnline(true))
  await waitFor(() => expect(screen.queryByTestId('offline-notice')).toBeNull())
  expect(frameEl()).toBe(iframe)
})

test('a cached approved app does not mount the frame before a fresh fetch', async () => {
  const client = makeClient({ staleTime: TEN_MINUTES })
  client.setQueryData(queryKeys.apps, [app])
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage(`/apps/${ID}`, client)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  expect(screen.getByText('Splitter')).toBeInTheDocument()
  expect(await screen.findByRole('status')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  await act(async () => {
    release([app])
  })
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
})

test('a snapshot restored after the mount does not mount the frame before a fresh fetch', async () => {
  const client = makeClient()
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  renderPage(`/apps/${ID}`, client)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  act(() => {
    hydrate(client, {
      mutations: [],
      queries: [{
        queryKey: queryKeys.apps,
        queryHash: JSON.stringify(queryKeys.apps),
        state: {
          data: [app], dataUpdateCount: 7, dataUpdatedAt: Date.now() - 60_000, error: null, errorUpdateCount: 0, errorUpdatedAt: 0,
          fetchFailureCount: 0, fetchFailureReason: null, fetchMeta: null, isInvalidated: false, status: 'success', fetchStatus: 'idle',
        },
      }],
    } as never)
  })
  expect(await screen.findByText('Splitter')).toBeInTheDocument()
  await act(() => new Promise((r) => setTimeout(r, 0)))
  expect(frameEl()).toBeNull()
  await act(async () => {
    release([app])
  })
  await findFrame()
})

test('a setQueryData success after the mount does not start a frame; only a non-manual success fetched after the mount does', async () => {
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  const { client } = renderPage()
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  act(() => {
    client.setQueryData(queryKeys.apps, [app])
  })
  await act(async () => {
    await new Promise((r) => setTimeout(r, 20))
  })
  expect(frameEl()).toBeNull()
  await act(async () => {
    release([app])
  })
  await findFrame()
})

test('an unapproved fetch, an approval through setQueryData, then a failed refetch: no frame', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  const { client } = renderPage()
  expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
  act(() => {
    client.setQueryData(queryKeys.apps, [app])
  })
  vi.mocked(getAppList).mockRejectedValue(serverError())
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(frameEl()).toBeNull()
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
})

test('a list error shows Try again, which refetches', async () => {
  vi.mocked(getAppList).mockRejectedValue(serverError())
  renderPage()
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  const calls = vi.mocked(getAppList).mock.calls.length
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await findFrame()
  expect(getAppList).toHaveBeenCalledTimes(calls + 1)
})

test('a failed background refetch after a fresh list keeps the same frame', async () => {
  const { client } = renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockRejectedValue(serverError())
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(screen.queryByText("Your apps couldn't be loaded.")).not.toBeInTheDocument()
  expect(frameEl()).toBe(iframe)
})

test('a failed first fetch with only a cached list shows the failed state', async () => {
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [app])
  vi.mocked(getAppList).mockRejectedValue(serverError())
  renderPage(undefined, client)
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test.each([
  ['no cached list', false],
  ['a cached list', true],
])('a list request ending without a response opens offline at once (%s): no record, the offline notice', async (_name, cached) => {
  const client = makeClient()
  if (cached) {
    client.setQueryData(queryKeys.apps, [app])
  }
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  renderPage(undefined, client)
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(screen.queryByText("Your apps couldn't be loaded.")).not.toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('after a kept frame, a successful refetch showing the app unapproved swaps in the approval screen', async () => {
  const { client } = renderPage()
  const iframe = await findFrame()
  vi.mocked(getAppList).mockRejectedValue(serverError())
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(frameEl()).toBe(iframe)
  await refetchApps(client, [{ ...app, isApproved: false }])
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(iframe).not.toBeInTheDocument()
})

test('no frame mounts while the persisted cache is restoring, even with an approved app cached', async () => {
  const client = makeClient()
  client.setQueryData(queryKeys.apps, [app])
  let setRestoring: (v: boolean) => void = () => {}
  function Restoring({ children }: { children: ReactNode }) {
    const [restoring, set] = useState(true)
    setRestoring = set
    return <IsRestoringProvider value={restoring}>{children}</IsRestoringProvider>
  }
  const router = createMemoryRouter([{ path: '/apps/:appId', element: <AppPage /> }], { initialEntries: ['/apps/' + ID] })
  render(
    <QueryClientProvider client={client}>
      <Restoring>
        <RouterProvider router={router} />
      </Restoring>
    </QueryClientProvider>,
  )
  expect(await screen.findByText('Splitter')).toBeInTheDocument()
  await act(() => client.fetchQuery({ queryKey: queryKeys.apps, queryFn: () => Promise.resolve([app]) }))
  await act(() => router.navigate('/apps/' + ID + '?q=1'))
  await act(() => new Promise((r) => setTimeout(r, 0)))
  expect(router.state.location.search).toBe('?q=1')
  expect(frameEl()).toBeNull()
  act(() => setRestoring(false))
  await findFrame()
})

test('an unknown id shows the missing state', async () => {
  vi.mocked(getAppList).mockResolvedValue([])
  renderPage()
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('an uninstalled official app offers Install, which calls install-app with the id', async () => {
  const uninstalled = { ...app, isInstalled: false, isApproved: false }
  vi.mocked(getAppList).mockResolvedValue([uninstalled])
  vi.mocked(installApp).mockResolvedValue(app)
  renderPage()
  expect(await screen.findByText("This app isn't installed. Install it to open it.")).toBeInTheDocument()
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ id: ID })
  await findFrame()
})

test('a read-only user may install an official app', async () => {
  const client = makeClient()
  client.setQueryData(['user'], { ...user(), accessLevel: 'readonly', accessUntil: '' })
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isInstalled: false, isApproved: false }])
  renderPage(`/apps/${ID}`, client)
  expect(await screen.findByRole('button', { name: 'Install' })).toBeEnabled()
  expect(screen.queryByText("Installing a custom app isn't available on a read-only account.")).not.toBeInTheDocument()
})

test('an official app that may not open on this server shows why, without Install', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isInstalled: false, isApproved: false, notForServer: true }])
  renderPage()
  expect(await screen.findByText("This app doesn't work with this server. Its developer limits it to other Econumo servers.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Install' })).not.toBeInTheDocument()
})

test('an unapproved app shows the approval screen in place of the frame', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  renderPage()
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Allow' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('an app on the shell origin is refused before the approval screen', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, origin: window.location.origin, isApproved: false }])
  renderPage()
  expect(await screen.findByText("This app can't be opened: it uses Econumo's own address.")).toBeInTheDocument()
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('an approved app mounts the frame at its page path', async () => {
  renderPage()
  const iframe = await findFrame()
  expect(iframe.getAttribute('src')).toBe('https://app.test/embed')
})

test('a valid p starts the frame there; an invalid p is dropped from the URL', async () => {
  renderPage(`/apps/${ID}?p=%2Fx`)
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/x')
  cleanup()

  const { router } = renderPage(`/apps/${ID}?p=%2F%2Fevil`)
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
  await waitFor(() => expect(router.state.location.search).toBe(''))
  expect(router.state.historyAction).toBe('REPLACE')
})

test('a repeated p is dropped from the URL', async () => {
  const { router } = renderPage(`/apps/${ID}?p=%2Fa&p=%2Fb`)
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
  await waitFor(() => expect(router.state.location.search).toBe(''))
})

test('a route from the app pushes p by default and replaces it when asked', async () => {
  const { router } = renderPage()
  const { iframe } = await readyFrame()
  fromFrame({ type: 'route', path: '/a' }, iframe)
  expect(router.state.location.search).toBe('?p=%2Fa')
  expect(router.state.historyAction).toBe('PUSH')
  fromFrame({ type: 'route', path: '/b', replace: true }, iframe)
  expect(router.state.location.search).toBe('?p=%2Fb')
  expect(router.state.historyAction).toBe('REPLACE')
})

test('a route equal to the current page adds no history entry', async () => {
  const { router } = renderPage(`/apps/${ID}?p=%2Fa`)
  const { iframe } = await readyFrame()
  const before = router.state.location.key
  fromFrame({ type: 'route', path: '/a' }, iframe)
  expect(router.state.location.key).toBe(before)
  expect(router.state.location.search).toBe('?p=%2Fa')
})

test('Back after an app route posts route to the frame and keeps the same iframe element', async () => {
  const { router } = renderPage()
  const { iframe, post } = await readyFrame()
  fromFrame({ type: 'route', path: '/a' }, iframe)
  expect(post.mock.calls.some((c) => (c[0] as { type: string }).type === 'route')).toBe(false)
  await act(() => router.navigate(-1))
  expect(router.state.location.search).toBe('')
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/embed' }, 'https://app.test')
  expect(frameEl()).toBe(iframe)
})

test('a not_approved refusal from the frame swaps it for the approval screen', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_approved' }))
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('approving after a not_approved refusal brings a new frame back', async () => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  vi.mocked(approveApp).mockResolvedValue(app)
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_approved' }))
  const allow = await screen.findByRole('button', { name: 'Allow' })
  pointerMove(4)
  await userEvent.click(allow)
  expect(approveApp).toHaveBeenCalledWith({ id: ID, origin: app.origin, permissions: app.permissions, grant: [] })
  const next = await findFrame()
  expect(next).not.toBe(iframe)
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
})

test('approving opens the app only once an answer shows the approval: a failed refetch after it leaves the failed state', async () => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  vi.mocked(approveApp).mockResolvedValue(app)
  renderPage()
  const allow = await screen.findByRole('button', { name: 'Allow' })
  vi.mocked(getAppList).mockRejectedValue(serverError())
  pointerMove(4)
  await userEvent.click(allow)
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
})

test('approving after a not_installed refusal whose list needs approval brings a new frame back', async () => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  renderPage()
  const { iframe } = await readyFrame()
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_installed' }))
  const allow = await screen.findByRole('button', { name: 'Allow' })
  vi.mocked(approveApp).mockResolvedValue(app)
  vi.mocked(getAppList).mockResolvedValue([app])
  pointerMove(4)
  await userEvent.click(allow)
  expect(await findFrame()).not.toBe(iframe)
  expect(screen.queryByText("The app couldn't be opened.")).not.toBeInTheDocument()
})

test('a 400 without messageCode from issue-app-code shows Try again, not the approval screen', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({}))
  expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
})

test('a not_found refusal follows the refetched list to the missing state', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  vi.mocked(getAppList).mockResolvedValue([])
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_found' }))
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a not_for_server refusal replaces the frame with its notice, while the app stays listed', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_for_server' }))
  expect(await screen.findByText("This app doesn't work with this server. Its developer limits it to other Econumo servers.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()
})

test('a data_deletion_pending refusal shows why the app cannot open yet, with Try again', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_data_deletion_pending' }))
  expect(await screen.findByText('This app is still deleting your earlier data. Try again in a few minutes.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  expect(screen.queryByText("The app couldn't be opened.")).not.toBeInTheDocument()
})

test('after a data_deletion_pending refusal, another refusal shows the general failure', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_data_deletion_pending' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Try again' }))
  await waitFor(() => expect(frameEl()).not.toBe(iframe))
  const next = await findFrame()
  vi.spyOn(next.contentWindow!, 'postMessage').mockImplementation(() => {})
  await sendReady(next)
  fromFrame({ type: 'authorize', codeChallenge: C1 }, next)
  await waitFor(() => expect(codes).toHaveLength(2))
  await act(async () => {
    codes[1].reject(refusal({}))
  })
  expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.queryByText('This app is still deleting your earlier data. Try again in a few minutes.')).not.toBeInTheDocument()
})

test('a not_installed refusal follows the refetched list to Install', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isInstalled: false }])
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_installed' }))
  expect(await screen.findByRole('button', { name: 'Install' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()

  vi.mocked(installApp).mockResolvedValue(app)
  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  const next = await findFrame()
  expect(next).not.toBe(iframe)
  expect(screen.queryByText("The app couldn't be opened.")).not.toBeInTheDocument()
})

test('a not_installed refusal the refetched list contradicts shows Try again instead of a blank area', async () => {
  renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_installed' }))
  expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  const next = await findFrame()
  expect(next).not.toBe(iframe)
})

test('a not_found refusal while the list keeps failing ends in Try again, not a loader', async () => {
  const { client } = renderPage()
  const { iframe } = await readyFrame()
  vi.mocked(getAppList).mockRejectedValue(serverError())
  await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
  await waitFor(() => expect(client.getQueryState(queryKeys.apps)?.status).toBe('error'))
  expect(frameEl()).toBe(iframe)
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_found' }))
  expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('the list refetch without the app (uninstalled in another tab) removes the frame', async () => {
  const { client } = renderPage()
  await findFrame()
  await refetchApps(client, [])
  expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a refetch with isApproved false, or a changed origin or permissions, removes the live iframe', async () => {
  const { client } = renderPage()
  let iframe = await findFrame()
  await refetchApps(client, [{ ...app, isApproved: false }])
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  expect(iframe).not.toBeInTheDocument()

  await refetchApps(client, [app])
  iframe = await findFrame()
  await refetchApps(client, [{ ...app, origin: 'https://moved.test' }])
  await waitFor(() => expect(iframe).not.toBeInTheDocument())
  expect(frameEl()!.getAttribute('src')).toBe('https://moved.test/embed')

  iframe = frameEl()!
  await refetchApps(client, [{ ...app, origin: 'https://moved.test', permissions: ['read', 'write'], granted: ['read', 'write'] }])
  await waitFor(() => expect(iframe).not.toBeInTheDocument())
  expect(frameEl()).not.toBeNull()
})

test('a refetch with changed grants remounts the frame; a new name, an equal list or a changed page does not', async () => {
  const { client } = renderPage()
  let iframe = await findFrame()
  await refetchApps(client, [{ ...app, name: 'Renamed' }])
  expect(await screen.findByText('Renamed')).toBeInTheDocument()
  expect(frameEl()).toBe(iframe)

  await refetchApps(client, [{ ...app, permissions: ['read'], granted: ['read'] }])
  expect(frameEl()).toBe(iframe)

  await refetchApps(client, [{ ...app, permissions: ['read', 'notifications'], granted: ['read', 'notifications'] }])
  await waitFor(() => expect(iframe).not.toBeInTheDocument())
  iframe = frameEl()!
  await refetchApps(client, [{ ...app, permissions: ['read', 'notifications'], granted: ['read'] }])
  await waitFor(() => expect(iframe).not.toBeInTheDocument())
  iframe = frameEl()!
  const post = vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
  await sendReady(iframe)
  post.mockClear()
  // a page change applies on the next open: the running frame neither remounts nor gets a route
  await refetchApps(client, [{ ...app, permissions: ['read', 'notifications'], granted: ['read'], page: '/home' }])
  await act(async () => {
    await Promise.resolve()
  })
  expect(frameEl()).toBe(iframe)
  expect(iframe.getAttribute('src')).toBe('https://app.test/embed')
  expect(post.mock.calls.map((c) => (c[0] as { type: string }).type)).not.toContain('route')
})

test('opening another app carries no approval state from the previous one', async () => {
  vi.mocked(getAppList).mockResolvedValue([app, { ...app, id: OTHER, name: 'Other', origin: 'https://other.test' }])
  const { router } = renderPage()
  const { iframe } = await readyFrame()
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_approved' }))
  expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
  await act(() => router.navigate(`/apps/${OTHER}`))
  expect((await findFrame()).getAttribute('src')).toBe('https://other.test/embed')
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
})

test('Not now with no earlier page goes to the launcher list', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  renderPage()
  await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
  expect(await screen.findByText('HOME')).toBeInTheDocument()
})

test('Not now after app routes and a lost approval leaves the app page in one press', async () => {
  recordPathname('/budget')
  recordPathname(`/apps/${ID}`)
  const { router } = renderPage(['/budget', `/apps/${ID}`])
  const { iframe } = await readyFrame()
  for (const path of ['/a', '/b', '/c']) {
    fromFrame({ type: 'route', path }, iframe)
  }
  expect(router.state.location.search).toBe('?p=%2Fc')
  await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_approved' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
  expect(await screen.findByText('BUDGET')).toBeInTheDocument()
})

test('Not now when the recorded earlier page is this app goes to the launcher list', async () => {
  recordPathname(`/apps/${ID}`)
  recordPathname('/elsewhere')
  vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
  renderPage(['/budget', `/apps/${ID}`])
  await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
  expect(await screen.findByText('HOME')).toBeInTheDocument()
})

test('on phones Back goes to / after onboarding and to /?menu=1 during it', async () => {
  compact = true
  const { router } = renderPage()
  await findFrame()
  await userEvent.click(screen.getByRole('button', { name: 'back' }))
  expect(await screen.findByText('HOME')).toBeInTheDocument()
  expect(router.state.location.search).toBe('')
  cleanup()

  const pending = renderPage(`/apps/${ID}`, makeClient({ onboarding: 'started' }))
  await findFrame()
  await userEvent.click(screen.getByRole('button', { name: 'back' }))
  await waitFor(() => expect(pending.router.state.location.pathname).toBe('/'))
  expect(pending.router.state.location.search).toBe('?menu=1')
})

describe('Back in the header on phones', () => {
  beforeEach(() => {
    compact = true
  })

  const back = () => userEvent.click(screen.getByRole('button', { name: 'back' }))
  const routedPaths = (post: Awaited<ReturnType<typeof readyFrame>>['post']) => post.mock.calls
    .map((c) => c[0] as unknown as { type: string; path?: string }).filter((m) => m.type === 'route').map((m) => m.path)

  test('steps through the pages opened in the app, then leaves to the launcher list', async () => {
    const { router } = renderPage(['/', `/apps/${ID}`])
    const { iframe, post } = await readyFrame()
    fromFrame({ type: 'route', path: '/today' }, iframe)
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    await back()
    expect(router.state.location.search).toBe('?p=%2Ftoday')
    await back()
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    expect(router.state.location.search).toBe('')
    expect(routedPaths(post)).toEqual(['/today', '/embed'])
    expect(frameEl()).toBe(iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('on an inner page opened by a link goes to the start page, replacing the link, then leaves', async () => {
    const { router } = renderPage(['/budget', `/apps/${ID}?p=%2Fc%2F1`])
    const { iframe, post } = await readyFrame()
    await back()
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    expect(router.state.location.search).toBe('')
    expect(router.state.historyAction).toBe('REPLACE')
    expect(routedPaths(post)).toEqual(['/embed'])
    expect(frameEl()).toBe(iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves from the start page also when the app came back to it with its own link', async () => {
    renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    fromFrame({ type: 'route', path: '/embed' }, iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves from a start page the app gave another path, also after Back from a link', async () => {
    const { router } = renderPage(`/apps/${ID}?p=%2Fc%2F1`)
    const { iframe } = await readyFrame()
    await back()
    fromFrame({ type: 'route', path: '/start', replace: true }, iframe)
    expect(router.state.location.search).toBe('?p=%2Fstart')
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves from a start page the app gave another path when its own link led back there', async () => {
    renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/start', replace: true }, iframe)
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    fromFrame({ type: 'route', path: '/start' }, iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves from a start page the app pushed again and then gave another path', async () => {
    renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    fromFrame({ type: 'route', path: '/embed' }, iframe)
    fromFrame({ type: 'route', path: '/start', replace: true }, iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves on the second Back when the start page sends the app forward again with a push', async () => {
    const { router } = renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/lists' }, iframe)
    await back()
    expect(router.state.location.search).toBe('')
    fromFrame({ type: 'route', path: '/lists' }, iframe)
    expect(router.state.location.search).toBe('?p=%2Flists')
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves on the second Back when an inner page sends the app forward again with a push', async () => {
    const { router } = renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/new' }, iframe)
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    await back()
    expect(router.state.location.search).toBe('?p=%2Fnew')
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('a page opened again some time after Back still steps back to the start page', async () => {
    const { router } = renderPage(['/', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    await back()
    const now = vi.spyOn(performance, 'now').mockReturnValue(performance.now() + 700)
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    now.mockRestore()
    await back()
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    expect(router.state.location.search).toBe('')
  })

  test('an inner page that replaced its own path still steps back to the page before it', async () => {
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/today' }, iframe)
    fromFrame({ type: 'route', path: '/new' }, iframe)
    fromFrame({ type: 'route', path: '/c/1', replace: true }, iframe)
    await back()
    expect(router.state.location.search).toBe('?p=%2Ftoday')
  })

  test('a page opened under the settings popup steps back like any other', async () => {
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/today' }, iframe)
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    await act(() => router.navigate(-1))
    await waitFor(() => expect(router.state.location.search).toBe('?p=%2Fc%2F1'))
    await back()
    expect(router.state.location.search).toBe('?p=%2Ftoday')
  })

  test('leaves in one press from an inner page opened by a link while the app is still loading', async () => {
    renderPage(`/apps/${ID}?p=%2Fc%2F1`)
    await findFrame()
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })

  test('leaves in one press from an inner page when a notice or the approval screen stands in place of the app', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
    renderPage(`/apps/${ID}?p=%2Fc%2F1`)
    await screen.findByText('Open an app in Econumo')
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
    cleanup()

    vi.mocked(getAppList).mockResolvedValue([app])
    renderPage()
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/c/1' }, iframe)
    fromFrame({ type: 'failed' }, iframe)
    await screen.findByRole('button', { name: 'Try again' })
    await back()
    expect(await screen.findByText('HOME')).toBeInTheDocument()
  })
})

test('desktop has no Back button', async () => {
  renderPage()
  await findFrame()
  expect(screen.queryByRole('button', { name: 'back' })).not.toBeInTheDocument()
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
    expect(issueAppCode).not.toHaveBeenCalled()
  }

  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })

  afterEach(() => {
    uninstallAppsSessionListenerForTests()
    resetAppLockForTests()
    vi.useRealTimers()
  })

  test('with the app lock configured, the lock reloads the tab and the page shows nothing meanwhile', async () => {
    const reload = vi.fn()
    resetAppLockForTests({ reload })
    writeConfig(testConfig({ userId: 'u1' }))
    const client = makeClient()
    installAppsSessionListener(client)
    initAppLock()
    unlock()
    renderPage(undefined, client)
    await readyFrame()
    switchSessionInOtherTab()
    expect(reload).toHaveBeenCalledOnce()
    expect(frameEl()).toBeNull()
    expect(screen.queryByText(NOTICE)).toBeNull()
    await passRefetchInterval()
    expect(frameEl()).toBeNull()
    expect(screen.queryByText(NOTICE)).toBeNull()
    expect(issueAppCode).not.toHaveBeenCalled()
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
    renderPage(`/apps/${ID}`, client)
    await readyFrame()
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
    renderPage(`/apps/${ID}`, client)
    expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
    switchSessionInOtherTab()
    await passRefetchInterval()
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull()
    expectFinalNotice()
  })
})

describe('the settings popup inside the app', () => {
  test('the gear opens the popup over the app as its own history entry; Back closes it and keeps the frame and its path', async () => {
    const { router } = renderPage()
    const { iframe, post } = await readyFrame()
    fromFrame({ type: 'route', path: '/a' }, iframe)
    post.mockClear()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    expect(new URLSearchParams(router.state.location.search).get('p')).toBe('/a')
    expect(new URLSearchParams(router.state.location.search).get('settings')).toBe('1')
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('Read your data')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Uninstall' })).toBeNull()
    expect(within(dialog).queryByRole('button', { name: 'Open' })).toBeNull()
    expect(document.querySelectorAll('iframe')).toHaveLength(1)
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(router.state.location.search).toBe('?p=%2Fa')
    expect(frameEl()).toBe(iframe)
    expect(post.mock.calls.some((c) => (c[0] as { type: string }).type === 'route')).toBe(false)
  })

  test('Escape and the footer Close close the popup with a step back, leaving the app where it was', async () => {
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(router.state.location.search).toBe(''))
    expect(frameEl()).toBe(iframe)
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    await within(dialog).findByText('Read your data')
    await userEvent.click(within(dialog).getAllByRole('button', { name: 'Close' }).at(-1)!)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(router.state.location.search).toBe('')
    expect(frameEl()).toBe(iframe)
  })

  test('a switch in the popup saves at once and keeps it open; Close then steps back, leaving the app where it was', async () => {
    const notifier: AppDto = { ...app, permissions: ['read', 'notifications'], granted: ['read', 'notifications'] }
    vi.mocked(getAppList).mockResolvedValue([notifier])
    vi.mocked(setAppPermissions).mockReset().mockImplementation(async ({ notify }) => ({ ...notifier, notificationSettings: notify ?? notifier.notificationSettings }))
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    const dot = await within(dialog).findByRole('switch', { name: 'Badge' })
    await waitFor(() => expect(dot).toBeEnabled())
    await userEvent.click(dot)
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalledWith({ id: ID, permissions: ['read', 'notifications'], permission: 'notifications', on: true, notify: { send: true, dot: false, status: true } }))
    await waitFor(() => expect(dot).toBeEnabled())
    expect(within(dialog).queryByRole('button', { name: 'Save' })).toBeNull()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(frameEl()).toBe(iframe)
    await userEvent.click(within(dialog).getAllByRole('button', { name: 'Close' }).at(-1)!)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(router.state.location.search).toBe('')
    expect(frameEl()).toBe(iframe)
  })

  describe('a permission switched in the popup', () => {
    const NOTIFY: AppDto['permissions'] = ['read', 'notifications']
    let stored: AppDto

    beforeEach(() => {
      stored = { ...app, permissions: NOTIFY, granted: ['read'] }
      vi.mocked(getAppList).mockImplementation(() => Promise.resolve([stored]))
      vi.mocked(setAppPermissions).mockReset().mockImplementation(async ({ permission, on, notify }) => {
        const rest = stored.granted.filter((p) => p !== permission)
        stored = { ...stored, granted: on ? [...rest, permission] : rest, notificationSettings: on ? notify ?? { send: true, dot: true, status: true } : stored.notificationSettings }
        return stored
      })
    })

    async function toggle(dialog: HTMLElement) {
      const sw = await within(dialog).findByRole('switch', { name: 'Allow notifications' })
      await waitFor(() => expect(sw).toBeEnabled())
      const calls = vi.mocked(setAppPermissions).mock.calls.length
      await userEvent.click(sw)
      await waitFor(() => expect(setAppPermissions).toHaveBeenCalledTimes(calls + 1))
      await waitFor(() => expect(sw).toBeEnabled())
    }

    test('restarts the frame only when the popup closes, and init then carries the new grant', async () => {
      const { router } = renderPage()
      const { iframe, post } = await readyFrame()
      expect(post.mock.calls[0][0]).toMatchObject({ type: 'init', permissions: ['read'] })
      await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
      const dialog = await screen.findByRole('dialog')
      await toggle(dialog)
      expect(within(dialog).getByRole('switch', { name: 'Allow notifications' })).toBeChecked()
      expect(frameEl()).toBe(iframe)
      await act(() => router.navigate(-1))
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      await waitFor(() => expect(iframe).not.toBeInTheDocument())
      const next = await findFrame()
      const nextPost = vi.spyOn(next.contentWindow!, 'postMessage').mockImplementation(() => {})
      await sendReady(next)
      expect(nextPost.mock.calls[0][0]).toMatchObject({ type: 'init', permissions: ['read', 'notifications'] })
    })

    test.each([
      ['done before the popup closes', true, 'failed'],
      ['still running when it closes', false, 'failed'],
      ['done before the popup closes', true, 'Reset app'],
      ['still running when it closes', false, 'Reset app'],
    ] as const)('with a reset under the popup (%s; answered first: %s; by %s), the app starts once after it closes, with the new grant', async (_when, answerFirst, by) => {
      toast.dismiss()
      vi.mocked(trackEvent).mockClear()
      stored = { ...stored, offline: true }
      const { router } = renderPage()
      const { iframe } = await readyFrame()
      await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
      const dialog = await screen.findByRole('dialog')
      await toggle(dialog)
      const watch = watchAppFrames()
      if (by === 'failed') {
        fromFrame({ type: 'failed' }, iframe)
      } else {
        const button = within(dialog).getByRole('button', { name: 'Reset app' })
        await waitFor(() => expect(button).toBeEnabled())
        await userEvent.click(button)
      }
      expect(iframe).not.toBeInTheDocument()
      if (answerFirst) {
        await answerReset()
        expect(frameEl()).toBeNull()
      }
      await act(() => router.navigate(-1))
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      if (!answerFirst) {
        expect(frameEl()).toBeNull()
        await answerReset()
      }
      const next = await findFrame()
      const nextPost = vi.spyOn(next.contentWindow!, 'postMessage').mockImplementation(() => {})
      await sendReady(next)
      expect(nextPost.mock.calls[0][0]).toMatchObject({ type: 'init', permissions: ['read', 'notifications'] })
      watch.stop()
      expect(watch.frames).toEqual([next])
      const resets = vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET)
      if (by === 'Reset app') {
        expect(screen.getAllByText('The app was reset.')).toHaveLength(1)
        expect(resets).toEqual([[METRICS.APP_RESET, { source: 'settings' }]])
      } else {
        // Counted when the automatic reset starts, whichever host finishes it.
        expect(resets).toEqual([[METRICS.APP_RESET, { source: 'auto' }]])
      }
    })

    test('switched off and on again before closing, the frame stays and an authorization in flight completes', async () => {
      const { router } = renderPage()
      const { iframe, post } = await readyFrame()
      fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
      await waitFor(() => expect(codes).toHaveLength(1))
      await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
      const dialog = await screen.findByRole('dialog')
      await toggle(dialog)
      await toggle(dialog)
      expect(setAppPermissions).toHaveBeenLastCalledWith({ id: ID, permissions: NOTIFY, permission: 'notifications', on: false })
      await act(async () => {
        codes[0].resolve({ code: 'k', approval: 'appr-1' })
      })
      await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
      await act(() => router.navigate(-1))
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      expect(frameEl()).toBe(iframe)
    })
  })

  test('a reset while the popup is open makes no frame until it closes', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'failed' }, iframe)
    await answerReset()
    expect(frameEl()).toBeNull()
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
    expect(router.state.location.search).toBe('')
  })

  test('without p, a route the old frame pushed under the popup is dropped and the history stays', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
    const { router } = renderPage(['/budget', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/b' }, iframe)
    fromFrame({ type: 'failed' }, iframe)
    await answerReset()
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const next = await findFrame()
    expect(next.getAttribute('src')).toBe('https://app.test/embed')
    expect(router.state.location.search).toBe('')
    await act(() => router.navigate(-1))
    expect(router.state.location.pathname).toBe('/budget')
  })

  test('a reset owed at mount under a settings=1 link leaves the address alone', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
    localStorage.setItem('econumo-app-reset:https://app.test', 'owed')
    const { router } = renderPage(['/budget', `/apps/${ID}?settings=1`])
    await screen.findByRole('dialog')
    await answerReset()
    expect(frameEl()).toBeNull()
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect((await findFrame()).getAttribute('src')).toBe('https://app.test/embed')
    expect(router.state.location.search).toBe('')
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    await act(() => router.navigate(-1))
    expect(router.state.location.pathname).toBe('/budget')
  })

  test('a route the old frame reported under the popup is dropped: the history stays, and the new frame, its init and the address agree', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
    const { router } = renderPage(['/budget', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    fromFrame({ type: 'route', path: '/a' }, iframe)
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/b' }, iframe)
    fromFrame({ type: 'failed' }, iframe)
    await answerReset()
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(router.state.historyAction).toBe('POP')
    expect(router.state.location.search).toBe('?p=%2Fa')
    const next = await findFrame()
    expect(next.getAttribute('src')).toBe('https://app.test/a')
    const post = vi.spyOn(next.contentWindow!, 'postMessage').mockImplementation(() => {})
    await sendReady(next)
    expect(post.mock.calls[0][0]).toMatchObject({ type: 'init', path: '/a' })
    expect(router.state.location.search).toBe('?p=%2Fa')
    await act(() => router.navigate(-1))
    expect(router.state.location.pathname).toBe(`/apps/${ID}`)
    expect(router.state.location.search).toBe('')
    await act(() => router.navigate(-1))
    expect(router.state.location.pathname).toBe('/budget')
  })

  test('a link with settings=1 opens the popup; closing it replaces the entry', async () => {
    const { router } = renderPage(['/budget', `/apps/${ID}?settings=1`])
    await screen.findByRole('dialog')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(router.state.location.search).toBe(''))
    expect(router.state.historyAction).toBe('REPLACE')
  })

  test('an app route while the popup is open keeps it open', async () => {
    const { router } = renderPage()
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/b', replace: true }, iframe)
    expect(new URLSearchParams(router.state.location.search).get('settings')).toBe('1')
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  // Reloading while the popup is open keeps the page it was opened on: the
  // app's routes under the popup reach the address only once it is gone.
  describe.each([
    ['the X', async () => userEvent.click(within(screen.getByRole('dialog')).getAllByRole('button', { name: 'Close' })[0])],
    ['Back', async (router: ReturnType<typeof renderPage>['router']) => act(() => router.navigate(-1))],
  ])('app routes under the popup, closed with %s', (_how, closePopup) => {
    const routedPosts = (post: ReturnType<typeof vi.fn>) => post.mock.calls.filter((c) => (c[0] as { type: string }).type === 'route').map((c) => (c[0] as { path: string }).path)

    async function openAtA() {
      const rendered = renderPage(['/budget', `/apps/${ID}`])
      const { iframe, post } = await readyFrame()
      fromFrame({ type: 'route', path: '/a' }, iframe)
      await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
      await screen.findByRole('dialog')
      return { ...rendered, iframe, post }
    }

    test.each([
      ['a push', [{ path: '/b' }], '/b', 'PUSH', '?p=%2Fa'],
      ['a replace', [{ path: '/b', replace: true }], '/b', 'REPLACE', ''],
      ['a push then a replace', [{ path: '/b' }, { path: '/c', replace: true }], '/c', 'PUSH', '?p=%2Fa'],
    ])('after %s, the address takes the latest page once the popup is gone, with no route sent back to the app', async (_what, routes, latest, action, below) => {
      const { router, iframe, post } = await openAtA()
      for (const r of routes) {
        fromFrame({ type: 'route', ...r }, iframe)
      }
      expect(router.state.location.search).toBe('?p=%2Fa&settings=1')
      post.mockClear()
      await closePopup(router)
      await waitFor(() => expect(router.state.location.search).toBe(`?p=${encodeURIComponent(latest)}`))
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(router.state.historyAction).toBe(action)
      expect(frameEl()).toBe(iframe)
      expect(routedPosts(post)).toEqual([])
      await act(() => router.navigate(-1))
      expect(router.state.location.pathname).toBe(`/apps/${ID}`)
      expect(router.state.location.search).toBe(below)
    })

    test('a page change while the popup holds a reported route: the comparison uses the pinned default, no history entry, no route sent', async () => {
      const { router, client } = renderPage(['/budget', `/apps/${ID}`])
      const { iframe, post } = await readyFrame()
      await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
      await screen.findByRole('dialog')
      // the app goes elsewhere and back to its default page under the popup
      fromFrame({ type: 'route', path: '/a' }, iframe)
      fromFrame({ type: 'route', path: '/embed' }, iframe)
      await refetchApps(client, [{ ...app, page: '/home' }])
      post.mockClear()
      await closePopup(router)
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      expect(router.state.historyAction).toBe('POP')
      expect(router.state.location.search).toBe('')
      expect(frameEl()).toBe(iframe)
      expect(routedPosts(post)).toEqual([])
    })

    test('with no route reported, closing steps back to the page it was opened on', async () => {
      const { router, iframe, post } = await openAtA()
      post.mockClear()
      await closePopup(router)
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      expect(router.state.historyAction).toBe('POP')
      expect(router.state.location.search).toBe('?p=%2Fa')
      expect(frameEl()).toBe(iframe)
      expect(routedPosts(post)).toEqual([])
    })
  })

  test('routes under the popup that end on the current page are dropped, and a later Back still reaches the app', async () => {
    const { router } = renderPage(`/apps/${ID}`)
    const { iframe, post } = await readyFrame()
    fromFrame({ type: 'route', path: '/b' }, iframe)
    fromFrame({ type: 'route', path: '/a' }, iframe)
    expect(router.state.location.search).toBe('?p=%2Fa')
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/b' }, iframe)
    fromFrame({ type: 'route', path: '/a' }, iframe)
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(router.state.location.search).toBe('?p=%2Fa')
    post.mockClear()
    await act(() => router.navigate(-1))
    expect(router.state.location.search).toBe('?p=%2Fb')
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/b' }, 'https://app.test')
    expect(frameEl()).toBe(iframe)
  })

  test('leaving the app page with the popup open drops the route the app reported under it', async () => {
    const { router } = renderPage(['/budget', `/apps/${ID}`])
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    await screen.findByRole('dialog')
    fromFrame({ type: 'route', path: '/b' }, iframe)
    await act(() => router.navigate(-2))
    expect(await screen.findByText('BUDGET')).toBeInTheDocument()
    await act(async () => {})
    expect(router.state.location.pathname).toBe('/budget')
  })

  test('after a lost approval the popup has no consent: Close returns to the page, whose Allow brings the app back', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    renderPage()
    const { iframe } = await readyFrame()
    vi.mocked(getAppList).mockResolvedValue([{ ...app, isApproved: false }])
    await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_approved' }))
    expect(await screen.findByText('Open an app in Econumo')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(2))
    expect(within(dialog).getByText('Split bills.')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Allow' })).toBeNull()
    expect(within(dialog).queryByRole('button', { name: 'Not now' })).toBeNull()
    expect(within(dialog).queryByText('Read your data')).toBeNull()
    await userEvent.click(within(dialog).getAllByRole('button', { name: 'Close' }).at(-1)!)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(approveApp).not.toHaveBeenCalled()
    vi.mocked(approveApp).mockImplementation(async () => {
      vi.mocked(getAppList).mockResolvedValue([app])
      return app
    })
    const allow = screen.getByRole('button', { name: 'Allow' })
    pointerMove(4)
    await waitFor(() => expect(allow).toBeEnabled())
    await userEvent.click(allow)
    expect(await findFrame()).not.toBe(iframe)
    expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
    expect(approveApp).toHaveBeenCalledTimes(1)
  })

  test('an approval lost while the popup is open swaps its settings for Close only, over the page\'s consent', async () => {
    const { client } = renderPage()
    await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    await within(dialog).findByText('Read your data')
    await refetchApps(client, [{ ...app, isApproved: false }])
    await waitFor(() => expect(within(dialog).queryByText('Read your data')).toBeNull())
    expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(2)
    expect(within(dialog).queryByRole('button', { name: 'Allow' })).toBeNull()
    expect(frameEl()).toBeNull()
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getByRole('button', { name: 'Allow' })).toBeInTheDocument()
  })
})

describe('Reset app in the popup over the app', () => {
  const DONE = 'The app was reset.'
  const resetEvents = (source: string) => vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET && (c[1] as { source: string }).source === source)

  // A reset asked for while another runs gets a frame of its own after it.
  async function answerAll(): Promise<void> {
    await waitFor(() => expect(resetFrames()).toHaveLength(1))
    for (let frame: HTMLIFrameElement | undefined = resetFrames()[0]; frame !== undefined; frame = resetFrames()[0]) {
      const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
      act(() => {
        frame!.dispatchEvent(new Event('load'))
      })
      const id = (post.mock.calls[0][0] as { id: string }).id
      const answered = frame
      await act(async () => {
        window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok: true }, origin: 'https://app.test', source: answered.contentWindow }))
      })
      await waitFor(() => expect(answered).not.toBeInTheDocument())
      await act(async () => {})
    }
  }

  beforeEach(() => {
    toast.dismiss()
    vi.mocked(trackEvent).mockClear()
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
  })

  async function openPopupOverReadyApp() {
    const rendered = renderPage()
    const { iframe } = await readyFrame()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    const button = await within(dialog).findByRole('button', { name: 'Reset app' })
    await waitFor(() => expect(button).toBeEnabled())
    return { ...rendered, iframe, dialog, button }
  }

  test('takes the frame away, toasts when the reset is done, and opens the app once after the popup closes', async () => {
    const { router, iframe, button } = await openPopupOverReadyApp()
    const watch = watchAppFrames()
    await userEvent.click(button)
    expect(iframe).not.toBeInTheDocument()
    await answerReset()
    expect(await screen.findByText(DONE)).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(frameEl()).toBeNull()
    expect(resetEvents('settings')).toHaveLength(1)
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const next = await findFrame()
    watch.stop()
    expect(watch.frames).toEqual([next])
    expect(resetEvents('auto')).toHaveLength(0)
  })

  test('pressed while the host resets the app on its own, it gives one toast and one settings event', async () => {
    const { iframe, button } = await openPopupOverReadyApp()
    fromFrame({ type: 'failed' }, iframe)
    await waitFor(() => expect(resetFrames()).toHaveLength(1))
    await userEvent.click(button)
    await answerAll()
    await waitFor(() => expect(screen.getAllByText(DONE)).toHaveLength(1))
    await act(async () => {})
    expect(screen.getAllByText(DONE)).toHaveLength(1)
    expect(resetEvents('settings')).toHaveLength(1)
  })

  test('with no host mounted (a notice instead), the popup runs the reset itself', async () => {
    renderPage()
    const { iframe } = await readyFrame()
    await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_installed' }))
    expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    const button = await within(dialog).findByRole('button', { name: 'Reset app' })
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.click(button)
    expect(isResetOwed('https://app.test')).toBe(true)
    await answerReset()
    expect(await screen.findByText(DONE)).toBeInTheDocument()
    expect(resetEvents('settings')).toHaveLength(1)
    expect(isResetOwed('https://app.test')).toBe(false)
  })

  test('with no host mounted, a row deletion that stalls moves the repair key and the popup reports failure', async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    resetAppKeysForTests()
    resetAuthorityForTests()
    installLocks(fakeLocks())
    onTestFinished(() => removeLocks())
    await ensureSessionHash()
    expect(await ensureAppKeys(ID, authorityOf(entryOf({ ...app, offline: true })), { token: 't1', epoch: authorityEpoch(ID) })).not.toBe('unavailable')
    const repair = readRepair(ID)
    expect(repair).not.toBeNull()
    renderPage()
    const { iframe, post } = await readyFrame()
    await waitFor(() => expect(post).toHaveBeenCalledWith(expect.objectContaining({ type: 'init' }), 'https://app.test'))
    await refuseCode(iframe, refusal({ messageCode: 'authserver.app_not_installed' }))
    expect(await screen.findByText("The app couldn't be opened.")).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'App settings' }))
    const dialog = await screen.findByRole('dialog')
    const button = await within(dialog).findByRole('button', { name: 'Reset app' })
    await waitFor(() => expect(button).toBeEnabled())
    await savedRowCount()
    const release = await holdSavedStore()
    onTestFinished(release)
    await userEvent.click(button)
    await answerReset()
    expect(await within(dialog).findByRole('alert', {}, { timeout: 4000 })).toHaveTextContent('Could not reset the app.')
    expect(readRepair(ID)).not.toBe(repair)
    expect(screen.queryByText(DONE)).toBeNull()
  })

  test('Clear the cache and reload leaves a running app alone and only owes its reset', async () => {
    const { client } = renderPage()
    const { iframe } = await readyFrame()
    oweResetOfListedApps(client)
    await act(async () => {})
    expect(frameEl()).toBe(iframe)
    expect(resetFrames()).toHaveLength(0)
    expect(isResetOwed('https://app.test')).toBe(true)
  })

  test('a failure shows the alert in the popup and the host notice once the popup closes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    onTestFinished(() => {
      vi.useRealTimers()
    })
    const { router, button, dialog } = await openPopupOverReadyApp()
    await userEvent.click(button)
    await waitFor(() => expect(resetFrames()).toHaveLength(1))
    await act(() => vi.advanceTimersByTimeAsync(10_000))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Could not reset the app.')
    expect(resetEvents('settings')).toHaveLength(1)
    await act(() => router.navigate(-1))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(await screen.findByText(/Could not reset the app/)).toBeInTheDocument()
    expect(frameEl()).toBeNull()
  })
})

let identityTests = 0

describe('saved data identity', () => {
  const preinstalled: AppDto = { ...app, approval: '', approvedByOperator: true, offline: true }

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    resetAppKeysForTests()
    resetAuthorityForTests()
    installLocks(fakeLocks())
    // Work an earlier test left waiting belongs to its own session.
    identityTests += 1
    setToken('t-identity-' + identityTests, 'u1')
  })

  afterEach(() => {
    vi.useRealTimers()
    removeLocks()
  })

  test('a preinstalled app\'s first code, then the list answer naming the approval: the same iframe element stays', async () => {
    vi.mocked(getAppList).mockResolvedValue([preinstalled])
    const { client } = renderPage()
    const { iframe, post } = await readyFrame()
    await waitFor(() => expect(readStop(ID)?.approval).toBe(''))
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(codes).toHaveLength(1))
    await act(async () => {
      codes[0].resolve({ code: 'k', approval: 'Y' })
    })
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
    expect(readStop(ID)?.approval).toBe('Y')
    await refetchApps(client, [{ ...preinstalled, approval: 'Y' }])
    await act(async () => {
      await new Promise((r) => setTimeout(r, 20))
    })
    expect(frameEl()).toBe(iframe)
  })

  test('a refusal for a code asked online that arrives after the connection dropped removes the frame and the key', async () => {
    const offlineApp = { ...app, offline: true }
    vi.mocked(getAppList).mockResolvedValue([offlineApp])
    renderPage()
    const { iframe, post } = await readyFrame()
    await waitFor(() => {
      if (!post.mock.calls.some((c) => (c[0] as { type: string }).type === 'init')) {
        fromFrame({ type: 'ready' }, iframe)
      }
      expect(post).toHaveBeenCalledWith(expect.objectContaining({ type: 'init' }), 'https://app.test')
    }, { timeout: 3000 })
    await waitFor(() => expect(readStop(ID)).not.toBeNull())
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(codes).toHaveLength(1), { timeout: 3000 })
    vi.mocked(getAppList).mockRejectedValue(new Error('down'))
    act(() => onlineManager.setOnline(false))
    expect(frameEl()).toBe(iframe)
    await act(async () => {
      codes[0].reject(refusal({ messageCode: 'authserver.app_not_found' }))
    })
    await waitFor(() => expect(frameEl()).toBeNull())
    expect(readStop(ID)).toBeNull()
  })

  test('a list answer whose results publish late: the frame mounts once they do, with its keys: it saves', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    const offlineApp = { ...app, offline: true }
    vi.mocked(getAppList).mockResolvedValue([offlineApp])
    const release = locks.hold('econumo-app-authority:' + ID)
    renderPage()
    await waitFor(() => expect(getAppList).toHaveBeenCalled())
    await act(async () => {
      await new Promise((r) => setTimeout(r, 20))
    })
    expect(frameEl()).toBeNull()
    release()
    const iframe = await findFrame()
    const post = vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
    fromFrame({ type: 'ready' }, iframe)
    await waitFor(() => expect(post).toHaveBeenCalledWith(expect.objectContaining({ type: 'init' }), 'https://app.test'))
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(codes).toHaveLength(1))
    await act(async () => {
      codes[0].resolve({ code: 'k', approval: 'appr-1' })
    })
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
    fromFrame({ type: 'save', data: 'mine' }, iframe)
    await waitFor(async () => {
      const row = await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: ID }, Date.now())
      expect(row !== null && row !== 'unavailable' ? row.data : null).toBe('mine')
    }, { timeout: 3000 })
  })

  test('a materialization past the deadline: key still \'\', frame approval unchanged', async () => {
    vi.mocked(getAppList).mockResolvedValue([preinstalled])
    const locks = fakeLocks()
    installLocks(locks)
    renderPage()
    const { iframe, post } = await readyFrame()
    await waitFor(() => expect(readStop(ID)?.approval).toBe(''))
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS - 100)
    })
    const release = locks.hold('econumo-app-authority:' + ID)
    await act(async () => {
      codes[0].resolve({ code: 'k', approval: 'Y' })
      await vi.advanceTimersByTimeAsync(200)
    })
    release()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10)
    })
    expect(readStop(ID)?.approval).toBe('')
    expect(post).not.toHaveBeenCalledWith(expect.objectContaining({ type: 'code', code: 'k' }), 'https://app.test')
  })

  test('two consecutive online failures: one automatic repair only, one opening event (the host survives attempts)', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, offline: true }])
    renderPage()
    const first = await readyFrame()
    await waitFor(() => expect(first.post).toHaveBeenCalledWith(expect.objectContaining({ type: 'init' }), 'https://app.test'))
    fromFrame({ type: 'failed' }, first.iframe)
    await answerReset()
    const second = await readyFrame()
    await waitFor(() => expect(second.post).toHaveBeenCalledWith(expect.objectContaining({ type: 'init' }), 'https://app.test'))
    expect(second.iframe).not.toBe(first.iframe)
    fromFrame({ type: 'failed' }, second.iframe)
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(resetFrames()).toHaveLength(0)
    const resets = vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET)
    expect(resets).toEqual([[METRICS.APP_RESET, { source: 'auto' }]])
    expect(vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN)).toHaveLength(1)
  })

  test('an installed, approved app with notForServer: true in a fresh answer shows the server-exclusion notice without any code request', async () => {
    vi.mocked(getAppList).mockResolvedValue([{ ...app, notForServer: true }])
    renderPage()
    expect(await screen.findByText("This app doesn't work with this server. Its developer limits it to other Econumo servers.")).toBeInTheDocument()
    expect(frameEl()).toBeNull()
    expect(issueAppCode).not.toHaveBeenCalled()
  })
})

test('a refusal during list recovery with a request from before it on the wire: a newer request follows, so the gone check settles', async () => {
  const client = makeClient()
  const releases: Array<(apps: AppDto[]) => void> = []
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { releases.push(resolve) }))
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useAppView(ID), { wrapper })
  await waitFor(() => expect(releases.length).toBeGreaterThan(0))
  await act(async () => {
    releases.at(-1)!([app])
  })
  act(() => moveDrop())
  expect(recoveryActive(client)).toBe(true)
  // the refusal's own loss already started a request, before the view noted it
  act(() => requestFreshAnswer(client, authorityTick()))
  await waitFor(() => expect(releases).toHaveLength(2))
  act(() => result.current.onRefusal('not_found'))
  await act(async () => {
    releases[1]([app])
  })
  await waitFor(() => expect(releases).toHaveLength(3))
})

describe('the loader of a quick open', () => {
  const loaders = () => screen.queryAllByRole('status')
  const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))

  function holdList(): Array<(apps: AppDto[]) => void> {
    const releases: Array<(apps: AppDto[]) => void> = []
    vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { releases.push(resolve) }))
    return releases
  }

  async function answer(releases: Array<(apps: AppDto[]) => void>): Promise<void> {
    await act(async () => {
      releases.at(-1)!([app])
    })
    for (let i = 0; i < 5; i++) {
      await tick(0)
    }
  }

  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('none before 500 ms from the page mount, one at 500 ms', async () => {
    holdList()
    renderPage()
    await tick(0)
    expect(loaders()).toHaveLength(0)
    await tick(APP_LOADER_DELAY_MS - 1)
    expect(loaders()).toHaveLength(0)
    await tick(1)
    expect(loaders()).toHaveLength(1)
  })

  test("the view's loader giving way to the host's keeps the one deadline", async () => {
    const releases = holdList()
    renderPage()
    await tick(400)
    await answer(releases)
    expect(frameEl()).not.toBeNull()
    expect(loaders()).toHaveLength(0)
    await tick(APP_LOADER_DELAY_MS - 400 - 1)
    expect(loaders()).toHaveLength(0)
    await tick(1)
    expect(loaders()).toHaveLength(1)
    await sendReady(frameEl()!)
    expect(loaders()).toHaveLength(0)
  })

  test('a ready before 500 ms never shows one', async () => {
    const releases = holdList()
    renderPage()
    await tick(100)
    await answer(releases)
    const iframe = frameEl()!
    vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
    await tick(100)
    expect(loaders()).toHaveLength(0)
    await sendReady(iframe)
    await tick(2_000)
    expect(loaders()).toHaveLength(0)
  })

  test('after the deadline a frame replaced by the answer shows it at once', async () => {
    const releases = holdList()
    const { client } = renderPage()
    await tick(100)
    await answer(releases)
    const iframe = frameEl()!
    vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
    await sendReady(iframe)
    await tick(1_000)
    expect(loaders()).toHaveLength(0)
    vi.mocked(getAppList).mockResolvedValue([{ ...app, approval: 'appr-2' }])
    await act(() => client.invalidateQueries({ queryKey: queryKeys.apps }))
    await tick(0)
    expect(frameEl()).not.toBe(iframe)
    expect(frameEl()).not.toBeNull()
    expect(loaders()).toHaveLength(1)
  })
})
