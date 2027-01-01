import { StrictMode, useState } from 'react'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { AppDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { getAppList, issueAppCode } from '@/api/apps'
import { getUserData } from '@/api/user'
import { RequireAuth } from '@/app/RequireAuth'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, lock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { testConfig } from '@/features/appLock/testUtils'
import { METRICS, trackEvent } from '@/lib/metrics'
import { setToken } from '@/lib/storage'
import { AppFrameHost, type AppFrameHostProps } from './AppFrameHost'
import { useLauncherOverrides } from './launcherStore'
import { appListOptions } from './appListQuery'
import { appliedResults, resetAuthorityForTests } from './authority'
import { lastAppliedAnswer } from './listAnswer'
import { ensureSessionHash, sessionHashNow } from './sessionHash'
import { IDBFactory } from 'fake-indexeddb'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, ensureAppKeys, readRepair, readStop, resetAppKeysForTests, writeAuthority } from './appKeys'
import { entryOf, offlineEndsAt, OFFLINE_CONFIRM_MAX_MS, recordAsApp, SAVED_MAX_AGE_MS } from './savedEligibility'
import { moveDrop } from './listState'
import { putRecord, readRecord, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { SAVE_INTERVAL_MS } from './savedWriter'
import { LOCK_DECISION_MS } from './webLocks'
import { appsIssuer } from '@/lib/config'
import { isResetOwed, oweReset, resetCodeResetForTests, RESET_OPEN_ATTEMPTS, RESET_TIMEOUT_MS, runOwedReset, type ResetResult } from './codeReset'
import { CODE_REQUEST_TIMEOUT_MS, FRAME_PAINT_WAIT_MS, FRAME_READY_TIMEOUT_MS, FRAME_SANDBOX, USER_WAIT_MS, type InitPayload } from './protocol'
import { resetAppAndRows, resetAppReported } from './queries'
import { beginListAttempt, endListAttempt } from './connectivity'
import { answerResetPage, holdSavedStore, resetPageFrames, savedRowCount } from '@/test/savedRows'

type InitMessage = InitPayload & { type: 'init' }

vi.mock('@/api/apps', () => ({ issueAppCode: vi.fn(), getAppList: vi.fn() }))
vi.mock('@/api/user', () => ({ getUserData: vi.fn(() => new Promise(() => {})) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))
const theme = vi.hoisted(() => ({ resolvedTheme: 'light' as string | undefined }))
// Holds the pin of a frame opened from a record until opened: the late offline pin of a hand-over.
const offlinePin = vi.hoisted(() => ({ gate: null as Promise<void> | null }))
vi.mock('./savedFrame', async (importOriginal) => {
  const real = await importOriginal<typeof import('./savedFrame')>()
  return {
    ...real,
    pinFrame: async (...args: Parameters<typeof real.pinFrame>) => {
      const pin = await real.pinFrame(...args)
      if (offlinePin.gate !== null && !('isInstalled' in args[0])) {
        await offlinePin.gate
      }
      return pin
    },
  }
})
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: theme.resolvedTheme }) }))

const C1 = 'a'.repeat(43)
const app: AppDto = {
  id: 'a1', name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed', 
  website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
}

interface Deferred {
  resolve(v: IssueAppCodeResultDto): void
  reject(e: unknown): void
}
let pending: Deferred[] = []
const reload = vi.fn()

function notApproved(): AxiosError {
  const response = {
    status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'x', code: 400, errors: {}, messageCode: 'authserver.app_not_approved' },
  } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function busyError(): AxiosError {
  const response = {
    status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'x', code: 400, errors: {}, messageCode: 'authserver.app_busy' },
  } as AxiosResponse
  return new AxiosError('busy', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  resetAppKeysForTests()
  resetAuthorityForTests()
  seeding = Promise.resolve()
  offlinePin.gate = null
  sessionStorage.clear()
  pending = []
  theme.resolvedTheme = 'light'
  reload.mockReset()
  resetAppLockForTests({ reload })
  useLauncherOverrides.setState({ texts: {} })
  vi.mocked(trackEvent).mockClear()
  vi.mocked(issueAppCode).mockReset()
  vi.mocked(issueAppCode).mockImplementation(() => new Promise((resolve, reject) => { pending.push({ resolve, reject }) }))
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  setToken('t1', 'u1')
  await ensureSessionHash()
  onlineManager.setOnline(true)
})

afterEach(async () => {
  resetAppLockForTests()
  vi.useRealTimers()
  document.querySelectorAll(`iframe[src="${RESET_SRC}"]`).forEach((f) => f.remove())
  resetCodeResetForTests()
  onlineManager.setOnline(true)
  // A list request left open reaches its 15 s limit in a later test and, as a dropped connection is
  // module-wide, takes that test's host offline.
  heldLists.splice(0).forEach((answer) => answer())
  await flush()
  expect(vi.mocked(getAppList).mock.settledResults.filter((r) => r.type === 'incomplete'), 'list requests still open').toEqual([])
})

// List requests without an answer for the rest of the test; its cleanup answers them.
const heldLists: Array<() => void> = []
function holdList(apps: AppDto[]): void {
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { heldLists.push(() => resolve(apps)) }))
}

function makeClient(seedUser = true): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (seedUser) {
    client.setQueryData(['user'], { id: 'u1' })
  }
  return client
}

// A watched, non-manual list fetch answered by the mocked getAppList: the applied answer the
// host's saved-data checks read.
async function seedApplicableAnswer(client: QueryClient, apps: AppDto[]): Promise<void> {
  vi.mocked(getAppList).mockResolvedValue(apps)
  await client.fetchQuery({ ...appListOptions(client), staleTime: 0 })
  await appliedResults(lastAppliedAnswer(client)!)
}

// The seeding of the last rendered host; ready() waits for it.
let seeding: Promise<void> = Promise.resolve()

function renderHost(props: Partial<AppFrameHostProps> = {}, opts: { strict?: boolean; requireAuth?: boolean; client?: QueryClient; answer?: AppDto[] | null } = {}) {
  const onRefusal = vi.fn()
  const onAppRoute = vi.fn()
  const client = opts.client ?? makeClient()
  const answer = opts.answer === undefined ? [props.app ?? app] : opts.answer
  seeding = answer === null ? Promise.resolve() : seedApplicableAnswer(client, answer).catch(() => undefined)
  const all: AppFrameHostProps = { app, path: '/embed', onRefusal, onAppRoute, mode: 'online', record: null, ...props }
  let setProps: (p: AppFrameHostProps) => void = () => {}
  function Harness() {
    const [current, set] = useState(all)
    setProps = set
    return <AppFrameHost {...current} />
  }
  const routes: RouteObject[] = opts.requireAuth
    ? [{ element: <RequireAuth />, children: [{ path: '/', element: <Harness /> }] }, { path: '*', element: <div>ELSEWHERE</div> }]
    : [{ path: '/', element: <Harness /> }, { path: '*', element: <div>ELSEWHERE</div> }]
  const router = createMemoryRouter(routes, { initialEntries: ['/'] })
  const tree = <QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>
  const view = render(opts.strict ? <StrictMode>{tree}</StrictMode> : tree)
  const rerender = (next: Partial<AppFrameHostProps>) => {
    Object.assign(all, next)
    act(() => setProps({ ...all }))
  }
  return { ...view, onRefusal, onAppRoute, router, client, rerender }
}

const RESET_SRC = 'https://app.test/.well-known/econumo-reset.html'
const REQUESTED = 'econumo-app-reset:https://app.test'
const FAILURES = 'econumo-app-reset-failures:https://app.test'

function frameEl(): HTMLIFrameElement {
  return document.querySelector<HTMLIFrameElement>(`iframe:not([src="${RESET_SRC}"])`)!
}

function spyPost(iframe = frameEl()) {
  return vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
}

function fromFrame(data: object, iframe = frameEl()): void {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, ...data }, origin: 'https://app.test', source: iframe.contentWindow }))
  })
}

function storageEvent(key: string | null, oldValue: string | null, newValue: string | null): void {
  act(() => {
    window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue, storageArea: localStorage }))
  })
}

function switchSession(): void {
  localStorage.setItem('token', 't2')
  storageEvent('token', 't1', 't2')
}

const flush = () => act(() => new Promise((r) => setTimeout(r, 0)))

// The stub initPayload settles in a microtask, so this works under fake timers too.
const settleInit = () => act(async () => {
  await seeding
  for (let i = 0; i < 40; i++) {
    await Promise.resolve()
  }
})

async function ready(iframe = frameEl()): Promise<void> {
  fromFrame({ type: 'ready' }, iframe)
  await settleInit()
}

function postedTypes(post: ReturnType<typeof spyPost>): string[] {
  return post.mock.calls.map((c) => (c[0] as { type: string }).type)
}

test('renders the frame with the exact sandbox, no-referrer and src', () => {
  renderHost()
  const iframe = frameEl()
  expect(iframe.getAttribute('sandbox')).toBe(FRAME_SANDBOX)
  expect(iframe.getAttribute('sandbox')).not.toContain('allow-top-navigation')
  expect(iframe.getAttribute('sandbox')).not.toContain('allow-popups-to-escape-sandbox')
  expect(iframe.getAttribute('referrerpolicy')).toBe('no-referrer')
  expect(iframe.getAttribute('src')).toBe('https://app.test/embed')
  expect(iframe.getAttribute('title')).toBe('Splitter')
})

test('refuses an app on the shell origin and renders no iframe', () => {
  renderHost({ app: { ...app, origin: window.location.origin } })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("This app can't be opened: it uses Econumo's own address.")).toBeInTheDocument()
})

test('shows the loader, then the timeout state after 10 s; Try again makes a new frame', () => {
  vi.useFakeTimers()
  renderHost({ loaderSince: 0 })
  const first = frameEl()
  expect(screen.getByRole('status')).toBeInTheDocument()
  expect(first.className).toContain('invisible')
  act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS) })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app didn't respond.")).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(frameEl()).not.toBe(first)
  expect(frameEl()).toBeInTheDocument()
})

test('an app that announced painted stays transparent and inert, under the loader, until painted', async () => {
  renderHost({ loaderSince: 0 })
  spyPost()
  fromFrame({ type: 'ready', paints: true })
  await settleInit()
  expect(frameEl().className).toContain('opacity-0')
  expect(frameEl().className).not.toContain('invisible')
  expect(frameEl().hasAttribute('inert')).toBe(true)
  expect(screen.getByRole('status')).toBeInTheDocument()
  act(() => fromFrame({ type: 'painted' }))
  expect(frameEl().className).not.toContain('opacity-0')
  expect(frameEl().className).not.toContain('invisible')
  expect(frameEl().hasAttribute('inert')).toBe(false)
  expect(screen.queryByRole('status')).toBeNull()
})

test('an app that announced painted and never posts it is shown FRAME_PAINT_WAIT_MS after init', async () => {
  vi.useFakeTimers()
  renderHost()
  spyPost()
  fromFrame({ type: 'ready', paints: true })
  await settleInit()
  act(() => { vi.advanceTimersByTime(FRAME_PAINT_WAIT_MS - 1) })
  expect(frameEl().className).toContain('opacity-0')
  act(() => { vi.advanceTimersByTime(1) })
  expect(frameEl().className).not.toContain('opacity-0')
  expect(frameEl().className).not.toContain('invisible')
})

test('the frame after Try again waits for its own painted', async () => {
  vi.useFakeTimers()
  renderHost()
  spyPost()
  fromFrame({ type: 'ready', paints: true })
  await settleInit()
  act(() => fromFrame({ type: 'painted' }))
  expect(frameEl().className).not.toContain('opacity-0')
  fromFrame({ type: 'failed' })
  await settleInit()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  const second = frameEl()
  spyPost(second)
  expect(second.className).toContain('invisible')
  fromFrame({ type: 'ready', paints: true }, second)
  await settleInit()
  expect(second.className).toContain('opacity-0')
  act(() => fromFrame({ type: 'painted' }, second))
  expect(second.className).not.toContain('opacity-0')
})

test('in StrictMode one authorize yields one issue-app-code call', async () => {
  renderHost({}, { strict: true })
  spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  expect(issueAppCode).toHaveBeenCalledTimes(1)
  expect(issueAppCode).toHaveBeenCalledWith({ id: 'a1', codeChallenge: C1, origin: 'https://app.test' })
})

test('ready shows the frame and posts init; a code reaches it with the echoed challenge', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  renderHost()
  const post = spyPost()
  await ready()
  expect(frameEl().className).not.toContain('invisible')
  expect(screen.queryByRole('status')).toBeNull()
  expect(post).toHaveBeenCalledWith({
    econumo: 1, type: 'init', issuer: window.location.origin, clientId: 'a1', userId: 'u1', path: '/embed',
    language: 'en', theme: 'light', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, permissions: ['read'],
    ai: { ask: false, decisions: false }, saved: null, online: true,
  }, 'https://app.test')
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test')
  window.econumoConfig = {}
})

describe('init.ai', () => {
  const AI_CONFIG = { APPS: true, MCP_URL: window.location.origin + '/mcp', AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  const aiApp: AppDto = { ...app, permissions: ['read', 'ai'], granted: ['read', 'ai'] }

  afterEach(() => {
    window.econumoConfig = {}
  })

  async function initAi(opts: { app?: AppDto; config?: Partial<typeof AI_CONFIG>; user?: object } = {}) {
    window.econumoConfig = { ...AI_CONFIG, ...opts.config }
    const client = makeClient(false)
    client.setQueryData(['user'], opts.user ?? { id: 'u1', accessLevel: 'full', options: [] })
    renderHost({ app: opts.app ?? aiApp }, { client })
    const post = spyPost()
    await ready()
    return (post.mock.calls[0][0] as { ai: unknown }).ai
  }

  test('both on when ai is granted, both config flags are on and the loaded user has AI active', async () => {
    expect(await initAi()).toEqual({ ask: true, decisions: true })
  })

  test.each([
    ['not granted', { app: { ...aiApp, granted: ['read'] } as AppDto }, { ask: false, decisions: false }],
    ['AI_ENABLED off', { config: { AI_ENABLED: false } }, { ask: false, decisions: true }],
    ['AI_DECISIONS_ENABLED off', { config: { AI_DECISIONS_ENABLED: false } }, { ask: true, decisions: false }],
    ["the user's ai option off", { user: { id: 'u1', accessLevel: 'full', options: [{ name: 'ai', value: '0' }] } }, { ask: false, decisions: false }],
    ['a read-only user', { user: { id: 'u1', accessLevel: 'readonly', options: [] } }, { ask: false, decisions: false }],
  ])('%s', async (_name, opts, want) => {
    expect(await initAi(opts)).toEqual(want)
  })

  test('with the user not loaded yet the frame waits; once it loads, init carries its ai', async () => {
    window.econumoConfig = AI_CONFIG
    const client = makeClient(false)
    renderHost({ app: aiApp, loaderSince: 0 }, { client })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByRole('status')).toBeInTheDocument()
    act(() => { client.setQueryData(['user'], { id: 'u1', accessLevel: 'full', options: [] }) })
    await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
    const post = spyPost()
    await ready()
    expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: true, decisions: true })
  })

  test('a failed user load starts the frame with AI off', async () => {
    window.econumoConfig = AI_CONFIG
    vi.mocked(getUserData).mockRejectedValueOnce(new Error('offline'))
    const { client } = renderHost({ app: aiApp }, { client: makeClient(false) })
    await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
    const frame = frameEl()
    const post = spyPost()
    await ready()
    expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: false, decisions: false })
    void client.refetchQueries({ queryKey: ['user'] })
    await flush()
    expect(client.getQueryState(['user'])?.fetchStatus).toBe('fetching')
    expect(frameEl()).toBe(frame)
  })

  test('a user load that keeps retrying starts the frame with AI off after the wait', async () => {
    window.econumoConfig = AI_CONFIG
    vi.mocked(getUserData).mockRejectedValue(new Error('unreachable'))
    const retrying = new QueryClient({ defaultOptions: { queries: { retry: true, retryDelay: 600_000 } } })
    vi.useFakeTimers()
    try {
      renderHost({ app: aiApp }, { client: retrying })
      await act(async () => { await vi.advanceTimersByTimeAsync(USER_WAIT_MS - 1) })
      expect(retrying.getQueryState(['user'])?.fetchFailureCount).toBe(1)
      expect(document.querySelector('iframe')).toBeNull()
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      expect(document.querySelector('iframe')).not.toBeNull()
      const post = spyPost()
      await ready()
      expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: false, decisions: false })
    } finally {
      vi.useRealTimers()
      vi.mocked(getUserData).mockReset()
      retrying.clear()
    }
  })

  test('an app without ai does not wait for the user', async () => {
    window.econumoConfig = AI_CONFIG
    renderHost({}, { client: makeClient(false) })
    const post = spyPost()
    await ready()
    expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: false, decisions: false })
  })
})

test('a session change in another tab removes the frame and offers Reload', () => {
  renderHost()
  switchSession()
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText('You signed in or out in another tab.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
})

test('a session change in another tab removes the apps queries', () => {
  const client = makeClient()
  client.setQueryData(['apps'], [app])
  useLauncherOverrides.setState({ texts: { a1: 'x' } })
  renderHost({}, { client })
  switchSession()
  expect(client.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
})

test('recording the same session user is not a session change', () => {
  localStorage.removeItem('sessionUserId')
  renderHost()
  localStorage.setItem('sessionUserId', 'u1')
  storageEvent('sessionUserId', null, 'u1')
  expect(frameEl()).toBeInTheDocument()
  localStorage.setItem('sessionUserId', 'u2')
  storageEvent('sessionUserId', 'u1', 'u2')
  expect(document.querySelector('iframe')).toBeNull()
})

test('with the user still loading, recording the session user keeps the frame and the apps cache', () => {
  localStorage.removeItem('sessionUserId')
  const client = makeClient(false)
  client.setQueryData(['apps'], [app])
  renderHost({}, { client })
  localStorage.setItem('sessionUserId', 'u1')
  storageEvent('sessionUserId', null, 'u1')
  expect(frameEl()).toBeInTheDocument()
  expect(client.getQueryData(['apps'])).toEqual([app])
  expect(screen.queryByText('You signed in or out in another tab.')).toBeNull()
})

test('a lock taken and lifted while a code is pending still posts nothing', async () => {
  signInWithLock()
  initAppLock()
  unlock()
  renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  act(() => lock())
  act(() => unlock())
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('posts theme and language changes after init', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  theme.resolvedTheme = 'dark'
  rerender({})
  expect(post).not.toHaveBeenCalled()
  await ready()
  expect(post.mock.calls[0][0]).toMatchObject({ type: 'init', theme: 'dark' })
  theme.resolvedTheme = 'light'
  rerender({})
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'theme', theme: 'light' }, 'https://app.test')
  const i18n = (await import('@/app/i18n')).default
  await act(() => i18n.changeLanguage('ru'))
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'language', language: 'ru' }, 'https://app.test')
  await act(() => i18n.changeLanguage('en'))
})

test('a launcher message sets this app\'s override only', () => {
  useLauncherOverrides.setState({ texts: { other: 'Keep' } })
  renderHost()
  fromFrame({ type: 'launcher', text: 'Dinner' })
  expect(useLauncherOverrides.getState().texts).toEqual({ other: 'Keep', a1: 'Dinner' })
  fromFrame({ type: 'launcher', text: '​' })
  expect(useLauncherOverrides.getState().texts).toEqual({ other: 'Keep', a1: '' })
})

test('fires appAppOpen once with the requested permissions and global only', async () => {
  renderHost()
  spyPost()
  await ready()
  await ready()
  expect(trackEvent).toHaveBeenCalledTimes(1)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_OPEN, { app: 'custom', permissions: 'read', global: true })
})

test('a navigate message inside the allowlist moves the shell', () => {
  const { router } = renderHost()
  fromFrame({ type: 'navigate', to: '/settings' })
  expect(router.state.location.pathname).toBe('/')
  fromFrame({ type: 'navigate', to: '/budget' })
  expect(router.state.location.pathname).toBe('/budget')
})

test('posts route when path changes, but not for the app\'s own route', async () => {
  const { rerender, onAppRoute } = renderHost()
  const post = spyPost()
  await ready()
  rerender({ path: '/b' })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/b' }, 'https://app.test')
  post.mockClear()
  fromFrame({ type: 'route', path: '/c' })
  expect(onAppRoute).toHaveBeenCalledWith('/c', false)
  rerender({ path: '/c' })
  expect(postedTypes(post)).toEqual([])
  rerender({ path: '/b' })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/b' }, 'https://app.test')
})

test.each([
  ['busy', 'authserver.app_busy'],
  ['failed', undefined],
])('%s authorize removes the frame and shows Try again', async (_name, messageCode) => {
  const { onRefusal } = renderHost()
  spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  const err = messageCode === undefined
    ? new Error('network')
    : new AxiosError('x', 'ERR_BAD_REQUEST', undefined, undefined, {
      status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
      data: { success: false, message: 'x', code: 400, errors: {}, messageCode },
    } as AxiosResponse)
  pending[0].reject(err)
  await flush()
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  expect(onRefusal).not.toHaveBeenCalled()
})

test('a renewal that fails with busy keeps the frame and answers the next authorize', async () => {
  const { onRefusal } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  const iframe = frameEl()
  fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) })
  pending[1].reject(new AxiosError('x', 'ERR_BAD_REQUEST', undefined, undefined, {
    status: 400, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'x', code: 400, errors: {}, messageCode: 'authserver.app_busy' },
  } as AxiosResponse))
  await flush()
  expect(frameEl()).toBe(iframe)
  expect(onRefusal).not.toHaveBeenCalled()
  fromFrame({ type: 'authorize', codeChallenge: 'c'.repeat(43) })
  pending[2].resolve({ code: 'k3', approval: 'appr-1' })
  await flush()
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: 'c'.repeat(43), code: 'k3' }, 'https://app.test')
})

test('failed removes the frame and shows the failed notice with Try again', async () => {
  const { onRefusal } = renderHost()
  spyPost()
  await ready()
  fromFrame({ type: 'failed' })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(frameEl()).toBeInTheDocument()
  expect(onRefusal).not.toHaveBeenCalled()
})

test('not_approved reaches the page and removes the frame', async () => {
  const { onRefusal } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].reject(notApproved())
  await flush()
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }, 'https://app.test')
  expect(onRefusal).toHaveBeenCalledWith('not_approved')
  expect(document.querySelector('iframe')).toBeNull()
})

test.each(['success', 'refusal'])('the app lock disposes the controller at once (%s)', async (outcome) => {
  signInWithLock()
  initAppLock()
  unlock()
  const { onRefusal } = renderHost({}, { requireAuth: true })
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  act(() => lock())
  if (outcome === 'success') {
    pending[0].resolve({ code: 'k', approval: 'appr-1' })
  } else {
    pending[0].reject(notApproved())
  }
  await flush()
  expect(post).not.toHaveBeenCalled()
  expect(onRefusal).not.toHaveBeenCalled()
})

test.each(['success', 'refusal'])('a cross-tab session switch with a code pending posts nothing (%s)', async (outcome) => {
  const { onRefusal } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  switchSession()
  if (outcome === 'success') {
    pending[0].resolve({ code: 'k', approval: 'appr-1' })
  } else {
    pending[0].reject(notApproved())
  }
  await flush()
  expect(post).not.toHaveBeenCalled()
  expect(onRefusal).not.toHaveBeenCalled()
})

function signInWithLock(): void {
  writeConfig(testConfig({ userId: 'u1' }))
}

test('the storage handler itself disposes: a code pending across a session switch and back is never delivered', async () => {
  const settle: Array<(v: IssueAppCodeResultDto) => void> = []
  vi.mocked(issueAppCode).mockImplementation(() => ({
    then: (ok: (v: IssueAppCodeResultDto) => void) => { settle.push(ok) },
  }) as unknown as Promise<IssueAppCodeResultDto>)
  renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  // The code lands synchronously between the switch and the switch back, before
  // React re-renders: the frame is still mounted and the live token is t1 again,
  // so only the handler's own dispose stops it.
  act(() => {
    localStorage.setItem('token', 't2')
    window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 't1', newValue: 't2', storageArea: localStorage }))
    localStorage.setItem('token', 't1')
    window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 't2', newValue: 't1', storageArea: localStorage }))
    expect(document.querySelector('iframe')).not.toBeNull()
    for (const ok of settle) {
      ok({ code: 'k', approval: 'appr-1' })
    }
  })
  expect(post).not.toHaveBeenCalled()
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText('You signed in or out in another tab.')).toBeInTheDocument()
})

test('with the app lock configured, a session change disposes the frame before the lock store reloads', async () => {
  signInWithLock()
  initAppLock()
  unlock()
  const order: string[] = []
  reload.mockImplementation(() => {
    order.push(document.querySelector('iframe') === null ? 'reload without frame' : 'reload with frame')
  })
  renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  switchSession()
  expect(order).toEqual(['reload without frame'])
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).not.toHaveBeenCalled()
  expect(screen.queryByText('You signed in or out in another tab.')).toBeNull()
})

test('without the app lock, a session change shows the notice with Reload', () => {
  initAppLock()
  renderHost()
  switchSession()
  expect(reload).not.toHaveBeenCalled()
  expect(screen.getByText('You signed in or out in another tab.')).toBeInTheDocument()
  const location = window.location
  const fakeReload = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...location, reload: fakeReload }, configurable: true })
  try {
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    expect(fakeReload).toHaveBeenCalledOnce()
  } finally {
    Object.defineProperty(window, 'location', { value: location, configurable: true })
  }
})

test('live checks read the applied answer: an app refetched as unapproved blocks delivery', async () => {
  const { client } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  await act(() => seedApplicableAnswer(client, [{ ...app, isApproved: false }]))
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('live checks compare the permission lists by value: an equal copy keeps delivery, a changed grant blocks it', async () => {
  const { client } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  await act(() => seedApplicableAnswer(client, [{ ...app, permissions: [...app.permissions], granted: [...app.granted] }]))
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test')

  post.mockClear()
  fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) })
  await act(() => seedApplicableAnswer(client, [{ ...app, granted: [] }]))
  pending[1].resolve({ code: 'k2', approval: 'appr-1' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test.each<[string, Partial<AppDto>]>([
  ['a changed grant', { granted: [] }],
  ['no live grant', { isApproved: false }],
])('messages need only the transport binding: ready, an offline authorize answer and failed are handled with %s', async (_name, change) => {
  const { rerender } = renderHost()
  const post = spyPost()
  rerender({ app: { ...app, ...change } })
  await ready()
  expect(postedTypes(post)).toEqual(['init'])
  act(() => onlineManager.setOnline(false))
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }, 'https://app.test')
  expect(issueAppCode).not.toHaveBeenCalled()
  fromFrame({ type: 'failed' })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
})

test.each<[string, Partial<AppDto>]>([
  ['a changed grant', { granted: [] }],
  ['a revoked approval', { isApproved: false }],
])('with %s, launcher and navigate are ignored while ready still gets its init', async (_name, change) => {
  useLauncherOverrides.setState({ texts: {} })
  const { rerender, router } = renderHost()
  const post = spyPost()
  rerender({ app: { ...app, ...change } })
  fromFrame({ type: 'launcher', text: 'Dinner' })
  fromFrame({ type: 'navigate', to: '/budget' })
  expect(useLauncherOverrides.getState().texts).toEqual({})
  expect(router.state.location.pathname).toBe('/')
  await ready()
  expect(postedTypes(post)).toEqual(['init'])
})

test('unmounting while issue-app-code is pending posts nothing afterwards', async () => {
  const { unmount } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  unmount()
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('a focused frame is blurred while still in the document when the host unmounts', () => {
  const { unmount } = renderHost()
  const iframe = frameEl()
  iframe.focus()
  expect(document.activeElement).toBe(iframe)
  // jsdom cannot blur an iframe, so the call itself is what is checked.
  let blurredInDocument: boolean | null = null
  iframe.blur = () => {
    blurredInDocument = iframe.isConnected
  }
  unmount()
  expect(blurredInDocument).toBe(true)
})

test('an unfocused frame is not blurred when the host unmounts', () => {
  const { unmount } = renderHost()
  const iframe = frameEl()
  const blur = vi.fn()
  iframe.blur = blur
  unmount()
  expect(blur).not.toHaveBeenCalled()
})

test('a path appFrameSrc refuses shows the failed state and no iframe', () => {
  renderHost({ path: '/%252e%252e/x' })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
})

test('refuses an app on the backend origin and renders no iframe', () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: true }
  localStorage.setItem('selfHosted', 'true')
  localStorage.setItem('backendHost', JSON.stringify('https://api.econumo.test'))
  try {
    renderHost({ app: { ...app, origin: 'https://api.econumo.test' } })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByText("This app can't be opened: it uses Econumo's own address.")).toBeInTheDocument()
  } finally {
    window.econumoConfig = {}
  }
})

test('Try again builds the frame from the latest path', () => {
  vi.useFakeTimers()
  const { rerender } = renderHost()
  rerender({ path: '/b' })
  act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS) })
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(frameEl().getAttribute('src')).toBe('https://app.test/b')
})

test('Try again recomputes a frame address that could not be built at mount', () => {
  const { rerender } = renderHost({ path: '/%252e%252e/x' })
  expect(document.querySelector('iframe')).toBeNull()
  rerender({ path: '/ok' })
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(frameEl().getAttribute('src')).toBe('https://app.test/ok')
})

test('a binding already dead at mount shows the failed state, not the loader', () => {
  renderHost({ app: { ...app, isApproved: false } })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.queryByRole('status')).toBeNull()
})

test('two app routes before a re-render are not echoed back', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  await ready()
  post.mockClear()
  fromFrame({ type: 'route', path: '/c' })
  fromFrame({ type: 'route', path: '/d' })
  rerender({ path: '/c' })
  rerender({ path: '/d' })
  expect(postedTypes(post)).toEqual([])
  rerender({ path: '/c' })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/c' }, 'https://app.test')
})

test('after the app reports A, B, A and only the last A renders, Back to B is sent', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  await ready()
  post.mockClear()
  fromFrame({ type: 'route', path: '/a' })
  fromFrame({ type: 'route', path: '/b' })
  fromFrame({ type: 'route', path: '/a' })
  rerender({ path: '/a' })
  expect(postedTypes(post)).toEqual([])
  rerender({ path: '/b' })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/b' }, 'https://app.test')
})

test('appAppOpen is not fired again after Try again', async () => {
  renderHost()
  spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].reject(new Error('network'))
  await flush()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  spyPost()
  await ready()
  expect(frameEl().className).not.toContain('invisible')
  expect(trackEvent).toHaveBeenCalledTimes(1)
})

test('unmounting while issue-app-code is pending and then refused reports nothing', async () => {
  const { unmount, onRefusal } = renderHost()
  const post = spyPost()
  await ready()
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  unmount()
  pending[0].reject(notApproved())
  await flush()
  expect(post).not.toHaveBeenCalled()
  expect(onRefusal).not.toHaveBeenCalled()
})

test('failed before ready shows the failed notice for an app without offline', () => {
  renderHost()
  fromFrame({ type: 'failed' })
  expect(document.querySelector('iframe')).toBeNull()
  expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
})

describe('code reset', () => {
  const cached: AppDto = { ...app, offline: true }
  const RESET_FAILED = 'Could not reset the app. Check your connection and try again.'

  function resetFrames(): HTMLIFrameElement[] {
    return [...document.querySelectorAll<HTMLIFrameElement>(`iframe[src="${RESET_SRC}"]`)]
  }

  function appFrame(): HTMLIFrameElement | null {
    return document.querySelector<HTMLIFrameElement>(`iframe:not([src="${RESET_SRC}"])`)
  }

  beforeEach(async () => {
    await resetSavedStoreForTests()
  })

  // The promise chain from the reset frame's answer to the host's state.
  const settle = () => act(async () => {
    for (let i = 0; i < 10; i++) {
      await Promise.resolve()
    }
  })

  // Reset app also waits for its row deletion, which runs on IndexedDB's tasks: those need
  // setImmediate, so a test faking timers fakes only setTimeout.
  const settleRows = () => act(async () => {
    for (let round = 0; round < 3; round++) {
      await savedRowCount()
      for (let i = 0; i < 10; i++) {
        await Promise.resolve()
      }
    }
  })

  async function answerReset(ok = true): Promise<void> {
    const frames = resetFrames()
    expect(frames).toHaveLength(1)
    const frame = frames[0]
    const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
    act(() => {
      frame.dispatchEvent(new Event('load'))
    })
    const id = (post.mock.calls[0][0] as { id: string }).id
    act(() => {
      window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok }, origin: 'https://app.test', source: frame.contentWindow }))
    })
    await settle()
  }

  async function failReset(): Promise<void> {
    expect(resetFrames()).toHaveLength(1)
    act(() => { vi.advanceTimersByTime(RESET_TIMEOUT_MS) })
    await settle()
  }

  function initOf(post: ReturnType<typeof spyPost>) {
    return post.mock.calls.map((c) => c[0] as { type: string; path?: string }).find((m) => m.type === 'init')
  }

  async function readyNow(): Promise<ReturnType<typeof spyPost>> {
    const post = spyPost()
    await ready()
    return post
  }

  function newRef(): { current: (() => Promise<ResetResult>) | null } {
    return { current: null }
  }

  function resets(): number {
    return vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET).length
  }

  describe('a new frame while a reset is owed', () => {
    test('an app with offline: true runs the owed reset before its frame', async () => {
      oweReset('https://app.test')
      renderHost({ app: cached, path: '/x', loaderSince: 0 })
      expect(appFrame()).toBeNull()
      expect(screen.getByRole('status')).toBeInTheDocument()
      await answerReset()
      expect(isResetOwed('https://app.test')).toBe(false)
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      expect(resetFrames()).toHaveLength(0)
      expect(resets()).toBe(0)
    })

    test('an app without offline gets its frame at once', () => {
      oweReset('https://app.test')
      renderHost()
      expect(appFrame()).not.toBeNull()
      expect(resetFrames()).toHaveLength(0)
    })

    test('a working frame stays when another tab owes a reset', async () => {
      renderHost({ app: cached })
      await readyNow()
      const frame = appFrame()
      localStorage.setItem('econumo-app-reset:https://app.test', 'other-tab')
      storageEvent('econumo-app-reset:https://app.test', null, 'other-tab')
      expect(appFrame()).toBe(frame)
      expect(resetFrames()).toHaveLength(0)
    })
  })

  describe('broken the first time', () => {
    test.each([
      ['failed', () => fromFrame({ type: 'failed' })],
      ['no ready in time', () => act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS) })],
    ])('an app with offline: true online (%s) is reset and reopened at the same path, tracked as auto', async (_how, breakIt) => {
      vi.useFakeTimers()
      const { onAppRoute } = renderHost({ app: cached, path: '/x', loaderSince: 0 })
      const first = appFrame()
      breakIt()
      expect(appFrame()).toBeNull()
      expect(first).not.toBeInTheDocument()
      expect(screen.getByRole('status')).toBeInTheDocument()
      await answerReset()
      const next = appFrame()!
      expect(next).not.toBe(first)
      expect(next.getAttribute('src')).toBe('https://app.test/x')
      expect(initOf(await readyNow())).toMatchObject({ path: '/x' })
      expect(onAppRoute).not.toHaveBeenCalled()
      expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_RESET, { app: 'custom', source: 'auto' })
      expect(resets()).toBe(1)
    })

    test('an app without offline shows today\'s notice and owes nothing', () => {
      renderHost()
      fromFrame({ type: 'failed' })
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
      expect(resetFrames()).toHaveLength(0)
      expect(isResetOwed('https://app.test')).toBe(false)
    })

  })

  describe('broken again', () => {
    test('an app with offline: true shows the notice; Try again resets and opens the manifest\'s page', async () => {
      vi.useFakeTimers()
      const { onAppRoute } = renderHost({ app: cached, path: '/x' })
      fromFrame({ type: 'failed' })
      await answerReset()
      act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS) })
      expect(screen.getByText("The app didn't respond.")).toBeInTheDocument()
      expect(resetFrames()).toHaveLength(0)
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(isResetOwed('https://app.test')).toBe(true)
      await answerReset()
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/embed')
      expect(onAppRoute).toHaveBeenCalledWith('/embed', true)
      expect(initOf(await readyNow())).toMatchObject({ path: '/embed' })
      expect(resets()).toBe(1)
    })

    test('an app without offline keeps today\'s Try again at the latest path', () => {
      const { rerender } = renderHost({ path: '/x' })
      fromFrame({ type: 'failed' })
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      fromFrame({ type: 'failed' })
      rerender({ path: '/y' })
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(resetFrames()).toHaveLength(0)
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/y')
    })
  })

  describe('a reset that fails', () => {
    test('shows the notice with Try again and Open anyway; Try again resets again', async () => {
      vi.useFakeTimers()
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      await failReset()
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(appFrame()).toBeNull()
      // counted when the automatic reset started; Try again adds none
      expect(resets()).toBe(1)
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(screen.getByRole('status')).toBeInTheDocument()
      await answerReset()
      expect(appFrame()).not.toBeNull()
      expect(resets()).toBe(1)
    })

    test('Open anyway opens the frame for one attempt with the reset still owed; its break shows the notice, no reset', async () => {
      vi.useFakeTimers()
      renderHost({ app: cached, path: '/x' })
      fromFrame({ type: 'failed' })
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Open anyway' }))
      expect(resetFrames()).toHaveLength(0)
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      expect(isResetOwed('https://app.test')).toBe(true)
      fromFrame({ type: 'failed' })
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
      expect(resetFrames()).toHaveLength(0)
    })

    test('a reset owed at mount that fails, then Open anyway: its break gets no automatic reset, the next one is broken again', async () => {
      vi.useFakeTimers()
      oweReset('https://app.test')
      renderHost({ app: cached, path: '/x' })
      // answered before the list's 4 s fallback: a list read offline would hold the owed reset
      await act(() => seeding)
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Open anyway' }))
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(0)
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      await answerReset()
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(0)
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
      expect(resets()).toBe(0)
    })

    test('broken path, reset page unreachable, Open anyway: the second failure leads to the manifest\'s page', async () => {
      vi.useFakeTimers()
      const { onAppRoute } = renderHost({ app: cached, path: '/x' })
      fromFrame({ type: 'failed' })
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Open anyway' }))
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      fromFrame({ type: 'failed' })
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Open anyway' }))
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/embed')
      expect(onAppRoute).toHaveBeenCalledWith('/embed', true)
      expect(initOf(await readyNow())).toMatchObject({ path: '/embed' })
    })

    test('the connection dropping during a reset shows the notice at once, both buttons disabled', () => {
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(1)
      act(() => onlineManager.setOnline(false))
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Try again' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Open anyway' })).toBeDisabled()
    })

    test('the list dropping during a reset (no response, the browser still online) ends it the same way, also when the reset then succeeds', async () => {
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(1)
      act(() => moveDrop())
      expect(onlineManager.isOnline()).toBe(true)
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      await answerReset()
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(appFrame()).toBeNull()
    })

    test('the run a drop ended leaves nothing behind: after the reconnect the notice stays', async () => {
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      act(() => onlineManager.setOnline(false))
      act(() => onlineManager.setOnline(true))
      await settle()
      expect(resetFrames()).toHaveLength(0)
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(appFrame()).toBeNull()
      expect(resets()).toBe(1)
    })

    test('offline turned false while the notice shows: its Try again opens the frame and owes no reset', async () => {
      vi.useFakeTimers()
      const { rerender } = renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      await failReset()
      rerender({ app: { ...cached, offline: false } })
      const owed = localStorage.getItem('econumo-app-reset:https://app.test')
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(resetFrames()).toHaveLength(0)
      expect(appFrame()).not.toBeNull()
      expect(localStorage.getItem('econumo-app-reset:https://app.test')).toBe(owed)
    })

    test('offline turned false while the broken-again notice shows: its Try again opens the frame and owes no reset', async () => {
      vi.useFakeTimers()
      const { rerender } = renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      await answerReset()
      fromFrame({ type: 'failed' })
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
      rerender({ app: { ...cached, offline: false } })
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(resetFrames()).toHaveLength(0)
      expect(appFrame()).not.toBeNull()
      expect(isResetOwed('https://app.test')).toBe(false)
    })

    test('the connection dropping right after a reset starts, before the next render, is noticed', async () => {
      vi.useFakeTimers()
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      await failReset()
      act(() => {
        screen.getByRole('button', { name: 'Try again' }).click()
        onlineManager.setOnline(false)
      })
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
    })

    test('offline turned false in a list answer during the reset: its failure opens the frame', async () => {
      vi.useFakeTimers()
      const { rerender } = renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      rerender({ app: { ...cached, offline: false } })
      await failReset()
      expect(screen.queryByText(RESET_FAILED)).toBeNull()
      expect(appFrame()).not.toBeNull()
    })

    test('offline turned false, then the connection drops during the reset: the frame opens, no reset notice', async () => {
      const { rerender } = renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(1)
      rerender({ app: { ...cached, offline: false } })
      act(() => onlineManager.setOnline(false))
      await settle()
      expect(screen.queryByText(RESET_FAILED)).toBeNull()
      expect(resetFrames()).toHaveLength(0)
      expect(appFrame()).not.toBeNull()
    })

    test('Reset app over the app ended by a dropped connection (host listener first) resolves failed, never done after the notice', async () => {
      const ref = newRef()
      renderHost({ app: cached, resetRef: ref })
      await readyNow()
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((r) => { result = r })
      })
      const frame = resetFrames()[0]
      const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
      act(() => {
        frame.dispatchEvent(new Event('load'))
      })
      const id = (post.mock.calls[0][0] as { id: string }).id
      act(() => onlineManager.setOnline(false))
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(resetFrames()).toHaveLength(0)
      act(() => {
        window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok: true }, origin: 'https://app.test', source: frame.contentWindow }))
      })
      await settleRows()
      expect(result).toBe('failed')
      expect(isResetOwed('https://app.test')).toBe(true)
      expect(localStorage.getItem(FAILURES)).toBeNull()
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(resets()).toBe(0)
    })

    test('a dropped connection heard by the reset run before the host also ends in the notice, with failed', async () => {
      oweReset('https://app.test')
      // A run started before the host mounted subscribed first; the host's
      // owed reset and its Reset app join it.
      const direct = runOwedReset('https://app.test')
      expect(resetFrames()).toHaveLength(1)
      const ref = newRef()
      renderHost({ app: cached, resetRef: ref })
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((r) => { result = r })
      })
      const frame = resetFrames()[0]
      const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
      act(() => {
        frame.dispatchEvent(new Event('load'))
      })
      const id = (post.mock.calls[0][0] as { id: string }).id
      act(() => onlineManager.setOnline(false))
      expect(resetFrames()).toHaveLength(0)
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      act(() => {
        window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok: true }, origin: 'https://app.test', source: frame.contentWindow }))
      })
      await settleRows()
      await expect(direct).resolves.toBe('failed')
      expect(result).toBe('failed')
      expect(screen.getByText(RESET_FAILED)).toBeInTheDocument()
      expect(appFrame()).toBeNull()
      expect(resets()).toBe(0)
    })

    test('Try again after a failed reset runs the same owed request again', async () => {
      vi.useFakeTimers()
      renderHost({ app: cached })
      fromFrame({ type: 'failed' })
      const owed = localStorage.getItem(REQUESTED)
      expect(owed).toBeTruthy()
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(localStorage.getItem(REQUESTED)).toBe(owed)
      await failReset()
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      expect(localStorage.getItem(REQUESTED)).toBe(owed)
      expect(localStorage.getItem(FAILURES)).toBe(`${owed} 2`)
    })
  })

  describe('a reset that failed RESET_OPEN_ATTEMPTS times', () => {
    function failedOften(): void {
      oweReset('https://app.test')
      localStorage.setItem(FAILURES, `${localStorage.getItem(REQUESTED)} ${RESET_OPEN_ATTEMPTS}`)
    }

    test('the app\'s frame mounts at once, without a reset frame or a notice, and the reset stays owed', () => {
      failedOften()
      renderHost({ app: cached, path: '/x' })
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      expect(resetFrames()).toHaveLength(0)
      expect(screen.queryByText(RESET_FAILED)).toBeNull()
      expect(isResetOwed('https://app.test')).toBe(true)
    })

    test('its break still starts the automatic reset', async () => {
      failedOften()
      renderHost({ app: cached, path: '/x' })
      fromFrame({ type: 'failed' })
      expect(appFrame()).toBeNull()
      await answerReset()
      expect(isResetOwed('https://app.test')).toBe(false)
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/x')
      expect(resets()).toBe(1)
    })

    test('a request after the count was reached waits for its reset again', () => {
      failedOften()
      oweReset('https://app.test')
      renderHost({ app: cached })
      expect(appFrame()).toBeNull()
      expect(resetFrames()).toHaveLength(1)
    })
  })

  test('unmounting during a reset changes no state', async () => {
    const error = vi.spyOn(console, 'error')
    const { unmount } = renderHost({ app: cached })
    fromFrame({ type: 'failed' })
    unmount()
    await answerReset()
    expect(appFrame()).toBeNull()
    // counted when it started, before the unmount
    expect(resets()).toBe(1)
    expect(error).not.toHaveBeenCalled()
    error.mockRestore()
  })

  test('a reset that ends after a session change shows the session notice, not the app', async () => {
    renderHost({ app: cached })
    fromFrame({ type: 'failed' })
    switchSession()
    await answerReset()
    expect(screen.getByText('You signed in or out in another tab.')).toBeInTheDocument()
    expect(appFrame()).toBeNull()
  })

  test('a refusal other than the page\'s shows the failed notice; Try again makes a new frame and owes no reset', async () => {
    renderHost({ app: cached })
    spyPost()
    await ready()
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    pending[0].reject(new Error('network'))
    await flush()
    expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(resetFrames()).toHaveLength(0)
    expect(appFrame()).not.toBeNull()
    expect(isResetOwed('https://app.test')).toBe(false)
  })

  test('a refusal\'s Try again runs a reset another tab owes', async () => {
    renderHost({ app: cached })
    spyPost()
    await ready()
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    pending[0].reject(new Error('network'))
    await flush()
    oweReset('https://app.test')
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(appFrame()).toBeNull()
    await answerReset()
    expect(appFrame()).not.toBeNull()
  })

  test('in StrictMode an app that breaks is reset once, mounted once and tracked once', async () => {
    const inserted: HTMLIFrameElement[] = []
    const observer = new MutationObserver((records) => {
      for (const r of records) {
        r.addedNodes.forEach((n) => {
          if (n instanceof HTMLIFrameElement) {
            inserted.push(n)
          } else if (n instanceof HTMLElement) {
            inserted.push(...n.querySelectorAll('iframe'))
          }
        })
      }
    })
    renderHost({ app: cached }, { strict: true })
    await readyNow()
    observer.observe(document.body, { childList: true, subtree: true })
    fromFrame({ type: 'failed' })
    await answerReset()
    await act(async () => {})
    observer.disconnect()
    expect(inserted.filter((f) => f.getAttribute('src') === RESET_SRC)).toHaveLength(1)
    expect(inserted.filter((f) => f.getAttribute('src') !== RESET_SRC)).toHaveLength(1)
    expect(resets()).toBe(1)
  })

  test('in StrictMode a reset owed at mount runs once', async () => {
    oweReset('https://app.test')
    renderHost({ app: cached }, { strict: true })
    await answerReset()
    expect(isResetOwed('https://app.test')).toBe(false)
    expect(document.querySelectorAll('iframe')).toHaveLength(1)
    expect(appFrame()).not.toBeNull()
  })

  describe('resetRef', () => {
    test('not offered for an app without offline', () => {
      const ref = newRef()
      renderHost({ resetRef: ref })
      expect(ref.current).toBeNull()
    })

    test('offered for an app with offline: true while online, and cleared on unmount', () => {
      const ref = newRef()
      const { unmount } = renderHost({ app: cached, resetRef: ref })
      expect(ref.current).toBeTypeOf('function')
      act(() => onlineManager.setOnline(false))
      expect(ref.current).toBeNull()
      act(() => onlineManager.setOnline(true))
      expect(ref.current).toBeTypeOf('function')
      unmount()
      expect(ref.current).toBeNull()
    })

    test('replaces the running frame through a reset at the address\'s path and resolves with the result', async () => {
      const ref = newRef()
      const { rerender } = renderHost({ app: cached, resetRef: ref, path: '/a' })
      await readyNow()
      const first = appFrame()
      fromFrame({ type: 'route', path: '/b' })
      rerender({ path: '/c' })
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((r) => { result = r })
      })
      expect(first).not.toBeInTheDocument()
      expect(appFrame()).toBeNull()
      await answerReset()
      await settleRows()
      expect(result).toBe('done')
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/c')
      expect(initOf(await readyNow())).toMatchObject({ path: '/c' })
      expect(resets()).toBe(0)
    })

    test('after two breaks it reopens at the address\'s path, and the next break shows the notice', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const ref = newRef()
      const { rerender } = renderHost({ app: cached, resetRef: ref, path: '/x' })
      fromFrame({ type: 'failed' })
      await answerReset()
      fromFrame({ type: 'failed' })
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
      rerender({ path: '/y' })
      act(() => {
        void ref.current!()
      })
      await answerReset()
      await settleRows()
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/y')
      fromFrame({ type: 'failed' })
      expect(resetFrames()).toHaveLength(0)
      expect(screen.getByText("The app couldn't be opened.")).toBeInTheDocument()
    })

    test('a call resolves with its own result after the host was unmounted', async () => {
      const ref = newRef()
      const { unmount } = renderHost({ app: cached, resetRef: ref })
      await readyNow()
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((r) => { result = r })
      })
      unmount()
      await answerReset()
      await settleRows()
      expect(result).toBe('done')
    })
  })

  describe('holdFrame', () => {
    test('no frame is created while held, also at mount; one comes when released', () => {
      const { rerender } = renderHost({ holdFrame: true, loaderSince: 0 })
      expect(appFrame()).toBeNull()
      expect(screen.getByRole('status')).toBeInTheDocument()
      rerender({ holdFrame: false })
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/embed')
    })

    test('no ready timer runs while held', () => {
      vi.useFakeTimers()
      const { rerender } = renderHost({ holdFrame: true })
      act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS * 3) })
      rerender({ holdFrame: false })
      expect(appFrame()).not.toBeNull()
      expect(screen.queryByText("The app didn't respond.")).toBeNull()
    })

    test('a frame that exists stays when the hold begins', async () => {
      const { rerender } = renderHost()
      await readyNow()
      const frame = appFrame()
      rerender({ holdFrame: true })
      expect(appFrame()).toBe(frame)
    })

    test('a reset under the hold runs, the frame waits for the release, and the address\'s path is reported as the app\'s', async () => {
      const ref = newRef()
      const { rerender, onAppRoute } = renderHost({ app: cached, resetRef: ref, path: '/a' })
      await readyNow()
      rerender({ holdFrame: true })
      fromFrame({ type: 'route', path: '/b' })
      onAppRoute.mockClear()
      act(() => {
        void ref.current!()
      })
      expect(onAppRoute).toHaveBeenCalledWith('/a', true)
      await answerReset()
      await settleRows()
      expect(isResetOwed('https://app.test')).toBe(false)
      expect(appFrame()).toBeNull()
      rerender({ holdFrame: false })
      expect(appFrame()!.getAttribute('src')).toBe('https://app.test/a')
    })

    test('a reset under the hold with no route reported reports nothing', async () => {
      const ref = newRef()
      const { rerender, onAppRoute } = renderHost({ app: cached, resetRef: ref, path: '/a' })
      await readyNow()
      rerender({ holdFrame: true })
      act(() => {
        void ref.current!()
      })
      await answerReset()
      expect(onAppRoute).not.toHaveBeenCalled()
    })
  })
})

describe('saved data and authority', () => {
  const offlineApp: AppDto = { ...app, offline: true }
  let locks: ReturnType<typeof fakeLocks>

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    locks = fakeLocks()
    installLocks(locks)
  })

  afterEach(async () => {
    await flush()
    removeLocks()
  })

  async function readyAndInit(post: ReturnType<typeof spyPost>, iframe = frameEl()): Promise<InitMessage> {
    fromFrame({ type: 'ready' }, iframe)
    await waitFor(() => expect(postedTypes(post)).toContain('init'))
    return post.mock.calls.find((c) => (c[0] as { type: string }).type === 'init')![0] as InitMessage
  }

  async function codeFor(index: number, approval = 'appr-1', challenge = C1): Promise<void> {
    fromFrame({ type: 'authorize', codeChallenge: challenge })
    await waitFor(() => expect(pending.length).toBeGreaterThan(index))
    pending[index].resolve({ code: `k${index}`, approval })
    await flush()
    await flush()
  }

  async function writeRow(data: string): Promise<SavedRecord> {
    const stop = readStop('a1')!
    const now = Date.now()
    const r: SavedRecord = {
      userId: 'u1', issuer: appsIssuer(), appId: 'a1', origin: app.origin, approval: 'appr-1', permissions: ['read'], granted: ['read'], offline: true,
      session: sessionHashNow()!, stop: stop.id, repair: readRepair('a1')!, launcher: { name: app.name, icon: app.icon, origin: app.origin, page: app.page, isGlobal: true, notForServer: false, logo: '' },
      data, savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
    }
    expect(await putRecord(r, () => true)).toBe('stored')
    return r
  }

  test('init.saved from a matching record only after an applicable answer since the mount', async () => {
    const first = renderHost({ app: offlineApp })
    const post1 = spyPost()
    await readyAndInit(post1)
    await waitFor(() => expect(readStop('a1')).not.toBeNull())
    const r = await writeRow('kept')
    first.unmount()

    // the answer was taken before the latest drop: it proves nothing, so the frame waits for a fresh one
    const stale = makeClient()
    await seedApplicableAnswer(stale, [offlineApp])
    act(() => moveDrop())
    let answer: (list: AppDto[]) => void = () => {}
    vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => {
      answer = resolve
    }))
    const asked = vi.mocked(getAppList).mock.calls.length
    renderHost({ app: offlineApp }, { client: stale, answer: null })
    const post2 = spyPost()
    fromFrame({ type: 'ready' })
    await waitFor(() => expect(vi.mocked(getAppList).mock.calls.length).toBeGreaterThan(asked))
    await flush()
    expect(postedTypes(post2)).not.toContain('init')
    act(() => answer([offlineApp]))
    await waitFor(() => expect(postedTypes(post2)).toContain('init'))
    const init = post2.mock.calls.find((c) => (c[0] as { type: string }).type === 'init')![0] as InitMessage
    expect(init.saved).toEqual({ data: 'kept', savedAt: new Date(r.savedAt).toISOString() })
  })

  test('init.saved present as null with no record, and for an app with offline false', async () => {
    const one = renderHost({ app: offlineApp })
    const post = spyPost()
    const init = await readyAndInit(post)
    expect(init).toHaveProperty('saved', null)
    one.unmount()
    renderHost()
    const post2 = spyPost()
    expect(await readyAndInit(post2)).toHaveProperty('saved', null)
  })

  test('a code naming another approval retires the requesting frame through the host wrapper, also after the attempt timed out and for a frame that received no saved data', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    const init = await readyAndInit(post)
    expect(init.saved).toBeNull()
    await codeFor(0)
    expect(postedTypes(post)).toContain('code')
    const sent = vi.mocked(getAppList).mock.calls.length
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS + 1)
    })
    expect(frameEl()).toBeInTheDocument()
    vi.useRealTimers()
    post.mockClear()
    pending[1].resolve({ code: 'late', approval: 'appr-2' })
    await flush()
    await flush()
    expect(post).not.toHaveBeenCalled()
    expect(document.querySelector('iframe')).toBeNull()
    await waitFor(() => expect(vi.mocked(getAppList).mock.calls.length).toBeGreaterThan(sent))
  })

  test('an authoritative refusal arriving after the attempt was superseded still retires that frame, a transient one does not', async () => {
    const { onRefusal, client } = renderHost({ app: offlineApp })
    const post = spyPost()
    await readyAndInit(post)
    await codeFor(0)
    fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) })
    await waitFor(() => expect(pending).toHaveLength(2))
    // a drop answers the challenge: the attempt is no longer current
    act(() => moveDrop())
    pending[1].reject(busyError())
    await flush()
    await flush()
    expect(frameEl()).toBeInTheDocument()
    // back online only with an answer after the drop
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    fromFrame({ type: 'authorize', codeChallenge: 'c'.repeat(43) })
    await waitFor(() => expect(pending).toHaveLength(3))
    act(() => moveDrop())
    pending[2].reject(notApproved())
    await flush()
    await flush()
    expect(document.querySelector('iframe')).toBeNull()
    expect(onRefusal).toHaveBeenCalledWith('not_approved')
  })

  test('a frame that received saved data still answers its own current refusal before it goes', async () => {
    const first = renderHost({ app: offlineApp })
    await readyAndInit(spyPost())
    await waitFor(() => expect(readStop('a1')).not.toBeNull())
    await writeRow('kept')
    first.unmount()
    const { onRefusal } = renderHost({ app: offlineApp })
    const post = spyPost()
    expect((await readyAndInit(post)).saved).not.toBeNull()
    holdList([offlineApp])
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    await waitFor(() => expect(pending).toHaveLength(1))
    pending[0].reject(notApproved())
    await flush()
    await flush()
    expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }, 'https://app.test')
    expect(onRefusal).toHaveBeenCalledWith('not_approved')
  })

  test('an answer moving the app to another origin while the frame pins: nothing of the new origin reaches the frame loaded from the old one', async () => {
    const moved: AppDto = { ...offlineApp, origin: 'https://moved.test' }
    const keys = await ensureAppKeys('a1', authorityOf(entryOf(moved)), { token: 't1', epoch: authorityEpoch('a1') })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const stop = keys.stop
    const now = Date.now()
    expect(await putRecord({
      userId: 'u1', issuer: appsIssuer(), appId: 'a1', origin: moved.origin, approval: 'appr-1', permissions: ['read'], granted: ['read'], offline: true,
      session: sessionHashNow()!, stop: stop.id, repair: readRepair('a1')!, launcher: { name: app.name, icon: app.icon, origin: moved.origin, page: app.page, isGlobal: true, notForServer: false, logo: '' },
      data: 'of the new origin', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
    }, () => true)).toBe('stored')

    // the frame was loaded from the old origin; the applied answer already names the new one
    const client = makeClient()
    await seedApplicableAnswer(client, [moved])
    renderHost({ app: offlineApp }, { client, answer: null })
    const post = spyPost()
    fromFrame({ type: 'ready' })
    await new Promise((r) => setTimeout(r, 300))
    await flush()
    const inits = post.mock.calls.map((c) => c[0] as InitMessage).filter((m) => m.type === 'init')
    expect(inits.filter((m) => m.saved !== null)).toEqual([])
    fromFrame({ type: 'launcher', text: 'Moved' })
    expect(useLauncherOverrides.getState().texts.a1).toBeUndefined()
  })

  test('a stop-key move on a frame without saved data survives a return to the tab', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    expect((await readyAndInit(post)).saved).toBeNull()
    await codeFor(0)
    const iframe = frameEl()
    const stop = readStop('a1')!
    await act(() => writeAuthority('a1', stop, stop, { token: 't1', epoch: authorityEpoch('a1') }))
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(frameEl()).toBe(iframe)
    expect(frameEl().className).not.toContain('invisible')
  })

  test('a refusal for attempt A applies after unmount', async () => {
    const view = renderHost({ app: offlineApp })
    const post = spyPost()
    await readyAndInit(post)
    await waitFor(() => expect(readStop('a1')).not.toBeNull())
    const before = readStop('a1')!
    const epoch = authorityEpoch('a1')
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    await waitFor(() => expect(pending).toHaveLength(1))
    view.unmount()
    holdList([offlineApp])
    pending[0].reject(notApproved())
    await flush()
    expect(readStop('a1')?.id).not.toBe(before.id)
    expect(authorityEpoch('a1')).toBeGreaterThan(epoch)
  })

  test('pagehide hides the frame; pageshow from the back-forward cache or visibilitychange to visible shows it only after session, lock, keys, approval and expiry checks', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    await readyAndInit(post)
    await codeFor(0)
    expect(frameEl().className).not.toContain('invisible')
    act(() => {
      window.dispatchEvent(new Event('pagehide'))
    })
    expect(frameEl().className).toContain('invisible')
    act(() => {
      window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true }))
    })
    expect(frameEl().className).not.toContain('invisible')

    act(() => {
      window.dispatchEvent(new Event('pagehide'))
    })
    // another tab gave the key another approval while this page was away; no storage event reached it
    const stop = readStop('a1')!
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ ...stop, id: 'other-tab', approval: 'appr-2' }))
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(document.querySelector('iframe')).toBeNull()
  })

  test('a permission switched off under the open settings popup: the old frame\'s save is dropped', async () => {
    const both: AppDto = { ...offlineApp, permissions: ['read', 'write'], granted: ['read', 'write'] }
    const { client } = renderHost({ app: both }, { client: makeClient() })
    const post = spyPost()
    await readyAndInit(post)
    await codeFor(0)
    fromFrame({ type: 'save', data: 'first' })
    await waitFor(async () => expect(((await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord | null)?.data).toBe('first'), { timeout: 3000 })
    // the popup keeps the frame's app frozen; the live answer has the switch off
    fromFrame({ type: 'save', data: 'second' })
    await act(() => seedApplicableAnswer(client, [{ ...both, granted: ['read'] }]))
    await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 200))
    const row = (await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord | null
    expect(row?.data ?? null).not.toBe('second')
  })

  test('a launcher override from a frame whose stop moved is ignored', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    await readyAndInit(post)
    await waitFor(() => expect(readStop('a1')).not.toBeNull())
    const pinned = readStop('a1')!
    fromFrame({ type: 'launcher', text: 'Dinner' })
    expect(useLauncherOverrides.getState().stops.a1).toBe(pinned.id)
    await act(() => writeAuthority('a1', pinned, pinned, { token: 't1', epoch: authorityEpoch('a1') }))
    expect(readStop('a1')!.id).not.toBe(pinned.id)
    fromFrame({ type: 'launcher', text: 'Lunch' })
    expect(useLauncherOverrides.getState().stops.a1).toBe(pinned.id)
    expect(useLauncherOverrides.getState().stops.a1).not.toBe(readStop('a1')!.id)
  })
})

describe('offline mode, opened from the record', () => {
  const offlineApp: AppDto = { ...app, offline: true }
  const OFFLINE_NOTICE = 'No internet connection. Data is view-only.'
  let locks: ReturnType<typeof fakeLocks>

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    locks = fakeLocks()
    installLocks(locks)
  })

  afterEach(async () => {
    vi.useRealTimers()
    onlineManager.setOnline(true)
    await flush()
    removeLocks()
  })

  async function seedRecord(over: Partial<SavedRecord> = {}, entry: AppDto = offlineApp): Promise<SavedRecord> {
    const keys = await ensureAppKeys('a1', authorityOf(entryOf(entry)), { token: 't1', epoch: authorityEpoch('a1') })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const now = Date.now()
    const r: SavedRecord = {
      userId: 'u1', issuer: appsIssuer(), appId: 'a1', origin: entry.origin, approval: entry.approval, permissions: [...entry.permissions].sort(), granted: [...entry.granted].sort(),
      offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
      launcher: { name: entry.name, icon: entry.icon, origin: entry.origin, page: entry.page, isGlobal: entry.isGlobal, notForServer: false, logo: '' },
      data: 'kept', savedAt: now - 300_000, confirmedAt: now - 300_000, suspect: false, ...over,
    }
    expect(await putRecord(r, () => true)).toBe('stored')
    return r
  }

  function renderOffline(r: SavedRecord, props: Partial<AppFrameHostProps> = {}, client?: QueryClient) {
    onlineManager.setOnline(false)
    return renderHost({ app: recordAsApp(r), mode: 'offline', record: r, ...props }, { answer: null, client })
  }

  async function initOf(post: ReturnType<typeof spyPost>): Promise<InitMessage> {
    fromFrame({ type: 'ready' })
    await waitFor(() => expect(postedTypes(post)).toContain('init'))
    return post.mock.calls.find((c) => (c[0] as { type: string }).type === 'init')![0] as InitMessage
  }

  test('init carries online false and the saved data; authorize is answered offline; no owed reset runs', async () => {
    const r = await seedRecord()
    oweReset('https://app.test')
    renderOffline(r)
    expect(frameEl()).not.toBeNull()
    expect(document.querySelectorAll(`iframe[src="${RESET_SRC}"]`)).toHaveLength(0)
    const post = spyPost()
    const init = await initOf(post)
    expect(init.online).toBe(false)
    expect(init.saved).toEqual({ data: 'kept', savedAt: new Date(r.savedAt).toISOString() })
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }, 'https://app.test')
    expect(issueAppCode).not.toHaveBeenCalled()
    expect(isResetOwed('https://app.test')).toBe(true)
  })

  test('a frame opened offline receives ready and failed: the forced notice, no Try again, a reset owed', async () => {
    const r = await seedRecord()
    renderOffline(r)
    await initOf(spyPost())
    fromFrame({ type: 'failed' })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByTestId('offline-notice')).toHaveTextContent(OFFLINE_NOTICE)
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(isResetOwed('https://app.test')).toBe(true)
  })

  test('failed offline: the notice, the observed row suspect, a reset owed for the next online open', async () => {
    const r = await seedRecord()
    renderOffline(r)
    expect((await initOf(spyPost())).saved).not.toBeNull()
    fromFrame({ type: 'failed' })
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
    expect(isResetOwed('https://app.test')).toBe(true)
    await waitFor(async () => expect(((await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord).suspect).toBe(true))
    expect(readRepair('a1')).not.toBe(r.repair)
  })

  test('with no load and no ready the notice replaces the frame at 10 s; the record stays', async () => {
    const r = await seedRecord()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    renderOffline(r)
    act(() => { vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS - 1) })
    expect(frameEl()).not.toBeNull()
    act(() => { vi.advanceTimersByTime(1) })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
    vi.useRealTimers()
    expect(((await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord).data).toBe('kept')
  })

  test('a delivery that finds the row no longer usable aborts init: the frame goes, the forced notice shows', async () => {
    const r = await seedRecord()
    renderOffline(r)
    const post = spyPost()
    localStorage.setItem('econumo-app-repair:a1', 'moved')
    fromFrame({ type: 'ready' })
    await waitFor(() => expect(document.querySelector('iframe')).toBeNull())
    expect(postedTypes(post)).not.toContain('init')
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
  })

  test('back online after a failure offline: the owed reset runs, then the frame opens', async () => {
    const r = await seedRecord()
    const { rerender, client } = renderOffline(r, { path: '/x' })
    await initOf(spyPost())
    fromFrame({ type: 'failed' })
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
    act(() => onlineManager.setOnline(true))
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    rerender({ mode: 'online', record: null, app: offlineApp })
    await waitFor(() => expect(document.querySelectorAll(`iframe[src="${RESET_SRC}"]`)).toHaveLength(1))
    expect(isResetOwed('https://app.test')).toBe(true)
  })

  test('back online with the pinned identity: the same iframe gets online true, and its next authorize reaches the server', async () => {
    const r = await seedRecord()
    const { rerender, client } = renderOffline(r)
    const iframe = frameEl()
    const post = spyPost()
    await initOf(post)
    act(() => onlineManager.setOnline(true))
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    rerender({ mode: 'online', record: null, app: offlineApp })
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    await waitFor(() => expect(pending).toHaveLength(1))
    pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
    // saving needs that new code, and now has it
    fromFrame({ type: 'save', data: 'after reconnect' })
    await waitFor(async () => expect(((await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord | null)?.data).toBe('after reconnect'), { timeout: 3000 })
  })

  test('a stop move while offline removes the frame that received saved data, with the notice', async () => {
    const r = await seedRecord()
    renderOffline(r)
    const init = await initOf(spyPost())
    expect(init.saved).not.toBeNull()
    const stop = readStop('a1')!
    const moved = JSON.stringify({ ...stop, id: 'other-tab' })
    localStorage.setItem('econumo-app-stop:a1', moved)
    storageEvent('econumo-app-stop:a1', JSON.stringify(stop), moved)
    await waitFor(() => expect(document.querySelector('iframe')).toBeNull())
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
  })

  test('an online frame going offline expires at offlineEndsAt(delivered); the notice takes its place', async () => {
    const now = Date.now()
    // the answer that opened it confirmed the app just now: the save's 30 days end first
    const r = await seedRecord({ confirmedAt: now - 60_000, savedAt: now - SAVED_MAX_AGE_MS + 60_000 })
    renderHost({ app: offlineApp })
    const post = spyPost()
    const init = await initOf(post)
    expect(init.saved?.data).toBe('kept')
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    act(() => onlineManager.setOnline(false))
    const ends = offlineEndsAt(r)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(ends - Date.now() - 10)
    })
    expect(frameEl()).not.toBeNull()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20)
    })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
  })

  test('a drop with the browser online (an attempt without a response) takes a running frame offline until an answer after it', async () => {
    const { client } = renderHost({ app: offlineApp })
    const post = spyPost()
    expect((await initOf(post)).online).toBe(true)
    act(() => moveDrop())
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'online', online: false }, 'https://app.test')
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }, 'https://app.test')
    expect(issueAppCode).not.toHaveBeenCalled()
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test')
  })

  test('an online frame with nothing delivered keeps running offline', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    expect((await initOf(post)).saved).toBeNull()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    act(() => onlineManager.setOnline(false))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(OFFLINE_CONFIRM_MAX_MS + 1)
    })
    expect(frameEl()).not.toBeNull()
  })

  test('a save(null) after a permission change, while offline, is a withdrawal', async () => {
    renderHost({ app: offlineApp })
    const post = spyPost()
    await initOf(post)
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    await waitFor(() => expect(pending).toHaveLength(1))
    pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await waitFor(() => expect(postedTypes(post)).toContain('code'))
    await seedRecord()
    act(() => onlineManager.setOnline(false))
    // another tab switched a permission: same access, another grant and id
    const stop = readStop('a1')!
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ ...stop, id: 'other-tab', granted: [] }))
    fromFrame({ type: 'save', data: null })
    await waitFor(async () => expect(await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())).toBeNull())
    expect(readStop('a1')?.id).not.toBe('other-tab')
  })

  test('an offline pin that completes after the hand-over installs nothing: the online saved frame saves', async () => {
    const r = await seedRecord()
    let open = () => {}
    offlinePin.gate = new Promise((resolve) => { open = resolve })
    const { rerender, client } = renderOffline(r)
    const iframe = frameEl()
    const post = spyPost()
    act(() => onlineManager.setOnline(true))
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    rerender({ mode: 'online', record: null, app: offlineApp })
    for (let i = 0; i < 5; i++) {
      await flush()
    }
    await act(async () => open())
    await flush()
    const init = await initOf(post)
    expect(init).toMatchObject({ online: true, saved: { data: 'kept' } })
    expect(frameEl()).toBe(iframe)
    fromFrame({ type: 'authorize', codeChallenge: C1 })
    await waitFor(() => expect(pending).toHaveLength(1))
    pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
    fromFrame({ type: 'save', data: 'after the hand-over' })
    await waitFor(async () => expect(((await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' }, Date.now())) as SavedRecord | null)?.data).toBe('after the hand-over'), { timeout: 3000 })
  })

  test('an init whose delivery is held across the hand-over is built from the online saved frame', async () => {
    const r = await seedRecord()
    const { rerender, client } = renderOffline(r)
    const iframe = frameEl()
    const post = spyPost()
    act(() => onlineManager.setOnline(true))
    await act(() => seedApplicableAnswer(client, [offlineApp]))
    await flush()
    const release = await holdSavedStore()
    fromFrame({ type: 'ready' })
    rerender({ mode: 'online', record: null, app: offlineApp })
    // the offline delivery gives up on the held store: offline that is a miss, which would end the frame
    await act(() => new Promise((resolve) => setTimeout(resolve, LOCK_DECISION_MS + 200)))
    release()
    await waitFor(() => expect(postedTypes(post)).toContain('init'), { timeout: 10_000 })
    const init = post.mock.calls.find((c) => (c[0] as { type: string }).type === 'init')![0] as InitMessage
    expect(init).toMatchObject({ online: true, saved: { data: 'kept' } })
    expect(frameEl()).toBe(iframe)
   }, 15_000)

  test('appAppOpenOffline once, at the first ready of a frame opened offline; no appAppOpen', async () => {
    const r = await seedRecord()
    renderOffline(r)
    const post = spyPost()
    await initOf(post)
    act(() => {
      frameEl().dispatchEvent(new Event('load'))
    })
    act(() => {
      frameEl().dispatchEvent(new Event('load'))
    })
    await ready()
    expect(vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN_OFFLINE)).toEqual([
      [METRICS.APP_OPEN_OFFLINE, { app: 'custom', permissions: 'read', global: true }],
    ])
    expect(vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN)).toHaveLength(0)
  })

  test('a user load paused offline starts a frame opened offline with AI off, though the record grants it', async () => {
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp', AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
    const aiApp: AppDto = { ...offlineApp, permissions: ['read', 'ai'], granted: ['read', 'ai'] }
    const r = await seedRecord({}, aiApp)
    const client = makeClient(false)
    renderOffline(r, {}, client)
    await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
    expect(client.getQueryState(['user'])?.fetchStatus).toBe('paused')
    const init = await initOf(spyPost())
    expect(init.permissions).toEqual(['ai', 'read'])
    expect(init.ai).toEqual({ ask: false, decisions: false })
  })
})

describe('resets and suspect records', () => {
  const offlineApp: AppDto = { ...app, offline: true }
  const ORIGIN = 'https://app.test'
  const key = () => ({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' })
  let locks: ReturnType<typeof fakeLocks>

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    locks = fakeLocks()
    installLocks(locks)
  })

  afterEach(async () => {
    vi.useRealTimers()
    onlineManager.setOnline(true)
    await flush()
    removeLocks()
  })

  async function seedRow(over: Partial<SavedRecord> = {}): Promise<SavedRecord> {
    const keys = await ensureAppKeys('a1', authorityOf(entryOf(offlineApp)), { token: 't1', epoch: authorityEpoch('a1') })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const now = Date.now()
    const r: SavedRecord = {
      ...key(), origin: ORIGIN, approval: 'appr-1', permissions: ['read'], granted: ['read'], offline: true,
      session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
      launcher: { name: app.name, icon: app.icon, origin: ORIGIN, page: app.page, isGlobal: true, notForServer: false, logo: '' },
      data: 'kept', savedAt: now - 60_000, confirmedAt: now - 60_000, suspect: false, ...over,
    }
    expect(await putRecord(r, () => true)).toBe('stored')
    return r
  }

  async function row(): Promise<SavedRecord | null> {
    const r = await readRecord(key(), Date.now())
    return r === 'unavailable' ? null : r
  }

  function appFrame(): HTMLIFrameElement | null {
    return document.querySelector<HTMLIFrameElement>(`iframe:not([src="${RESET_SRC}"])`)
  }

  async function initOf(post: ReturnType<typeof spyPost>, iframe = frameEl()): Promise<InitMessage> {
    fromFrame({ type: 'ready' }, iframe)
    await waitFor(() => expect(postedTypes(post)).toContain('init'))
    return post.mock.calls.find((c) => (c[0] as { type: string }).type === 'init')![0] as InitMessage
  }

  async function reopened(): Promise<HTMLIFrameElement> {
    await waitFor(() => expect(resetPageFrames(ORIGIN)).toHaveLength(1))
    await answerResetPage(ORIGIN)
    await waitFor(() => expect(appFrame()).not.toBeNull(), { timeout: 4000 })
    return appFrame()!
  }

  const savingFrame = () => locks.requested.some((r) => r.name === 'econumo-app-save:a1')
  const resetEvents = () => vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_RESET)

  test('level 2 marks the delivered row suspect and moves the repair key; appReset fires at the start; the automatic reopen gets saved null', async () => {
    const r = await seedRow()
    renderHost({ app: offlineApp, path: '/x' })
    const init = await initOf(spyPost())
    expect(init.saved?.data).toBe('kept')
    const repair = readRepair('a1')
    fromFrame({ type: 'failed' })
    expect(resetEvents()).toEqual([[METRICS.APP_RESET, { app: 'custom', source: 'auto' }]])
    await waitFor(async () => expect((await row())?.suspect).toBe(true))
    expect((await row())?.savedAt).toBe(r.savedAt)
    expect(readRepair('a1')).not.toBe(repair)
    const next = await reopened()
    const init2 = await initOf(spyPost(next), next)
    expect(init2.saved).toBeNull()
    expect(resetEvents()).toHaveLength(1)
  })

  test('level 2 without ready in time marks the row read at mount', async () => {
    await seedRow()
    // IndexedDB runs on setImmediate, left real
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    renderHost({ app: offlineApp })
    const tasks = (n: number) => act(async () => {
      for (let i = 0; i < n; i++) {
        await new Promise((res) => setImmediate(res))
      }
    })
    for (let i = 0; i < 200 && !savingFrame(); i++) {
      await tasks(1)
    }
    expect(savingFrame()).toBe(true)
    await tasks(50)
    act(() => { vi.advanceTimersByTime(2 * FRAME_READY_TIMEOUT_MS) })
    vi.useRealTimers()
    expect(appFrame()).toBeNull()
    await waitFor(async () => expect((await row())?.suspect).toBe(true))
  })

  test('a frame failing before ready while the mount read is delayed: once the read finishes, the suspect mark targets that row', async () => {
    const r = await seedRow()
    const release = await holdSavedStore()
    renderHost({ app: offlineApp })
    await waitFor(() => expect(savingFrame()).toBe(true))
    fromFrame({ type: 'failed' })
    expect(appFrame()).toBeNull()
    await act(() => new Promise((res) => setTimeout(res, 100)))
    expect((await Promise.race([row(), new Promise((res) => setTimeout(() => res('stalled'), 50))]))).toBe('stalled')
    release()
    await waitFor(async () => expect((await row())?.suspect).toBe(true))
    expect((await row())?.savedAt).toBe(r.savedAt)
  })

  test('the automatic reopen gets saved null and, with a usable row withheld, never saves', async () => {
    await seedRow()
    renderHost({ app: offlineApp })
    expect((await initOf(spyPost())).saved?.data).toBe('kept')
    // a newer row than the one this frame observed: the mark leaves it usable
    const newer = await seedRow({ data: 'newer', savedAt: Date.now() - 1000, confirmedAt: Date.now() - 1000 })
    const repair = readRepair('a1')
    fromFrame({ type: 'failed' })
    const next = await reopened()
    const post = spyPost(next)
    expect((await initOf(post, next)).saved).toBeNull()
    expect(readRepair('a1')).toBe(repair)
    fromFrame({ type: 'authorize', codeChallenge: C1 }, next)
    await waitFor(() => expect(pending.length).toBeGreaterThan(0))
    pending[pending.length - 1].resolve({ code: 'k', approval: 'appr-1' })
    await waitFor(() => expect(postedTypes(post)).toContain('code'))
    fromFrame({ type: 'save', data: 'overwrite' }, next)
    await act(() => new Promise((res) => setTimeout(res, SAVE_INTERVAL_MS + 200)))
    expect(await row()).toMatchObject({ data: 'newer', savedAt: newer.savedAt, suspect: false })
  })

  test('the mark is bounded at 1.5 s and the reopen does not wait for it', async () => {
    await seedRow()
    renderHost({ app: offlineApp })
    await initOf(spyPost())
    const repair = readRepair('a1')
    const release = await holdSavedStore()
    fromFrame({ type: 'failed' })
    await waitFor(() => expect(resetPageFrames(ORIGIN)).toHaveLength(1))
    await answerResetPage(ORIGIN)
    await waitFor(() => expect(appFrame()).not.toBeNull())
    await act(() => new Promise((res) => setTimeout(res, 1700)))
    release()
    expect(readRepair('a1')).toBe(repair)
    expect((await row())?.suspect).toBe(false)
  })

  test('a frame with another repair value than its pin marks nothing', async () => {
    await seedRow()
    renderHost({ app: offlineApp })
    await initOf(spyPost())
    localStorage.setItem('econumo-app-repair:a1', 'other-tab')
    fromFrame({ type: 'failed' })
    await act(() => new Promise((res) => setTimeout(res, 100)))
    expect((await row())?.suspect).toBe(false)
    expect(readRepair('a1')).toBe('other-tab')
  })

  describe('Reset app through the host', () => {
    function newRef(): { current: (() => Promise<ResetResult>) | null } {
      return { current: null }
    }

    test('deletes the app\'s rows, leaves both keys, owes one reset id and reports done', async () => {
      await seedRow()
      const ref = newRef()
      renderHost({ app: offlineApp, resetRef: ref })
      await initOf(spyPost())
      const stop = readStop('a1')
      const repair = readRepair('a1')
      const setItem = vi.spyOn(Storage.prototype, 'setItem')
      onTestFinished(() => setItem.mockRestore())
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((x) => { result = x })
      })
      await reopened()
      await waitFor(() => expect(result).toBe('done'))
      expect(await row()).toBeNull()
      expect(readStop('a1')).toEqual(stop)
      expect(readRepair('a1')).toBe(repair)
      expect(setItem.mock.calls.filter((c) => c[0] === REQUESTED)).toHaveLength(1)
      expect(resetEvents()).toEqual([])
    })

    test('code reset done, row deletion stalled: \'failed\' for the popup, no reopen before the repair key moved, then the reopen gets saved null', async () => {
      await seedRow()
      const ref = newRef()
      renderHost({ app: offlineApp, resetRef: ref })
      await initOf(spyPost())
      const repair = readRepair('a1')
      const release = await holdSavedStore()
      let result: ResetResult | undefined
      act(() => {
        void ref.current!().then((x) => { result = x })
      })
      await waitFor(() => expect(resetPageFrames(ORIGIN)).toHaveLength(1))
      await answerResetPage(ORIGIN)
      expect(appFrame()).toBeNull()
      await waitFor(() => expect(appFrame()).not.toBeNull(), { timeout: 4000 })
      expect(readRepair('a1')).not.toBe(repair)
      await waitFor(() => expect(result).toBe('failed'))
      release()
      const next = appFrame()!
      expect((await initOf(spyPost(next), next)).saved).toBeNull()
    })

    test('a frame in another tab keeps working: Reset app run there moves no key', async () => {
      await seedRow()
      renderHost({ app: offlineApp })
      const init = await initOf(spyPost())
      expect(init.saved?.data).toBe('kept')
      const iframe = appFrame()
      const stop = readStop('a1')
      expect(resetAppReported(await runReset(resetAppAndRows(offlineApp)))).toBe('done')
      expect(await row()).toBeNull()
      expect(readStop('a1')).toEqual(stop)
      expect(appFrame()).toBe(iframe)
    })

    async function runReset(p: Promise<{ code: ResetResult; rows: boolean }>): Promise<{ code: ResetResult; rows: boolean }> {
      await waitFor(() => expect(resetPageFrames(ORIGIN)).toHaveLength(1))
      await answerResetPage(ORIGIN)
      return p
    }
  })

  test('an owed reset at open is held while the list reads offline with the browser online; the row stays', async () => {
    await seedRow()
    oweReset(ORIGIN)
    const client = makeClient()
    await seedApplicableAnswer(client, [offlineApp])
    act(() => endListAttempt(client, beginListAttempt(client), false))
    renderHost({ app: offlineApp }, { client, answer: null })
    expect(resetPageFrames(ORIGIN)).toHaveLength(0)
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect((await row())?.data).toBe('kept')
  })
})
