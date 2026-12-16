import { StrictMode, useState } from 'react'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, type RouteObject } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { AppDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { issueAppCode } from '@/api/apps'
import { getUserData } from '@/api/user'
import { RequireAuth } from '@/app/RequireAuth'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, lock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { testConfig } from '@/features/appLock/testUtils'
import { METRICS, trackEvent } from '@/lib/metrics'
import { setToken } from '@/lib/storage'
import { AppFrameHost, type AppFrameHostProps } from './AppFrameHost'
import { useLauncherOverrides } from './launcherStore'
import { FRAME_READY_TIMEOUT_MS, FRAME_SANDBOX, USER_WAIT_MS } from './protocol'

vi.mock('@/api/apps', () => ({ issueAppCode: vi.fn() }))
vi.mock('@/api/user', () => ({ getUserData: vi.fn(() => new Promise(() => {})) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))
const theme = vi.hoisted(() => ({ resolvedTheme: 'light' as string | undefined }))
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: theme.resolvedTheme }) }))

const C1 = 'a'.repeat(43)
const app: AppDto = {
  id: 'a1', name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed', 
  website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true }, hasNotifications: false, offline: false,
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

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  pending = []
  theme.resolvedTheme = 'light'
  reload.mockReset()
  resetAppLockForTests({ reload })
  useLauncherOverrides.setState({ texts: {} })
  vi.mocked(trackEvent).mockClear()
  vi.mocked(issueAppCode).mockReset()
  vi.mocked(issueAppCode).mockImplementation(() => new Promise((resolve, reject) => { pending.push({ resolve, reject }) }))
  setToken('t1', 'u1')
})

afterEach(() => {
  resetAppLockForTests()
  vi.useRealTimers()
})

function makeClient(seedUser = true): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (seedUser) {
    client.setQueryData(['user'], { id: 'u1' })
  }
  return client
}

function renderHost(props: Partial<AppFrameHostProps> = {}, opts: { strict?: boolean; requireAuth?: boolean; client?: QueryClient } = {}) {
  const onRefusal = vi.fn()
  const onAppRoute = vi.fn()
  const client = opts.client ?? makeClient()
  const all: AppFrameHostProps = { app, path: '/embed', onRefusal, onAppRoute, ...props }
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

function frameEl(): HTMLIFrameElement {
  return document.querySelector('iframe')!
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
  renderHost()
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

test('in StrictMode one authorize yields one issue-app-code call', () => {
  renderHost({}, { strict: true })
  spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  expect(issueAppCode).toHaveBeenCalledTimes(1)
  expect(issueAppCode).toHaveBeenCalledWith({ id: 'a1', codeChallenge: C1, origin: 'https://app.test' })
})

test('ready shows the frame and posts init; a code reaches it with the echoed challenge', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  expect(frameEl().className).not.toContain('invisible')
  expect(screen.queryByRole('status')).toBeNull()
  expect(post).toHaveBeenCalledWith({
    econumo: 1, type: 'init', issuer: window.location.origin, clientId: 'a1', userId: 'u1', path: '/embed',
    language: 'en', theme: 'light', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, permissions: ['read'],
    ai: { ask: false, decisions: false },
  }, 'https://app.test')
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].resolve({ code: 'k' })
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

  function initAi(opts: { app?: AppDto; config?: Partial<typeof AI_CONFIG>; user?: object } = {}) {
    window.econumoConfig = { ...AI_CONFIG, ...opts.config }
    const client = makeClient(false)
    client.setQueryData(['user'], opts.user ?? { id: 'u1', accessLevel: 'full', options: [] })
    renderHost({ app: opts.app ?? aiApp }, { client })
    const post = spyPost()
    fromFrame({ type: 'ready' })
    return (post.mock.calls[0][0] as { ai: unknown }).ai
  }

  test('both on when ai is granted, both config flags are on and the loaded user has AI active', () => {
    expect(initAi()).toEqual({ ask: true, decisions: true })
  })

  test.each([
    ['not granted', { app: { ...aiApp, granted: ['read'] } as AppDto }, { ask: false, decisions: false }],
    ['AI_ENABLED off', { config: { AI_ENABLED: false } }, { ask: false, decisions: true }],
    ['AI_DECISIONS_ENABLED off', { config: { AI_DECISIONS_ENABLED: false } }, { ask: true, decisions: false }],
    ["the user's ai option off", { user: { id: 'u1', accessLevel: 'full', options: [{ name: 'ai', value: '0' }] } }, { ask: false, decisions: false }],
    ['a read-only user', { user: { id: 'u1', accessLevel: 'readonly', options: [] } }, { ask: false, decisions: false }],
  ])('%s', (_name, opts, want) => {
    expect(initAi(opts)).toEqual(want)
  })

  test('with the user not loaded yet the frame waits; once it loads, init carries its ai', async () => {
    window.econumoConfig = AI_CONFIG
    const client = makeClient(false)
    renderHost({ app: aiApp }, { client })
    expect(document.querySelector('iframe')).toBeNull()
    expect(screen.getByRole('status')).toBeInTheDocument()
    act(() => { client.setQueryData(['user'], { id: 'u1', accessLevel: 'full', options: [] }) })
    await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
    const post = spyPost()
    fromFrame({ type: 'ready' })
    expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: true, decisions: true })
  })

  test('a failed user load starts the frame with AI off', async () => {
    window.econumoConfig = AI_CONFIG
    vi.mocked(getUserData).mockRejectedValueOnce(new Error('offline'))
    const { client } = renderHost({ app: aiApp }, { client: makeClient(false) })
    await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
    const frame = frameEl()
    const post = spyPost()
    fromFrame({ type: 'ready' })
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
      fromFrame({ type: 'ready' })
      expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: false, decisions: false })
    } finally {
      vi.useRealTimers()
      vi.mocked(getUserData).mockReset()
      retrying.clear()
    }
  })

  test('a user load paused offline starts the frame with AI off', async () => {
    window.econumoConfig = AI_CONFIG
    onlineManager.setOnline(false)
    try {
      const { client } = renderHost({ app: aiApp }, { client: makeClient(false) })
      await waitFor(() => expect(document.querySelector('iframe')).not.toBeNull())
      expect(client.getQueryState(['user'])?.fetchStatus).toBe('paused')
      const post = spyPost()
      fromFrame({ type: 'ready' })
      expect((post.mock.calls[0][0] as { ai: unknown }).ai).toEqual({ ask: false, decisions: false })
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('an app without ai does not wait for the user', () => {
    window.econumoConfig = AI_CONFIG
    renderHost({}, { client: makeClient(false) })
    const post = spyPost()
    fromFrame({ type: 'ready' })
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
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  act(() => lock())
  act(() => unlock())
  pending[0].resolve({ code: 'k' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('posts theme and language changes after init', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  theme.resolvedTheme = 'dark'
  rerender({})
  expect(post).not.toHaveBeenCalled()
  fromFrame({ type: 'ready' })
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

test('fires appAppOpen once with the requested permissions and global only', () => {
  renderHost()
  spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'ready' })
  expect(trackEvent).toHaveBeenCalledTimes(1)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_OPEN, { permissions: 'read', global: true })
})

test('a navigate message inside the allowlist moves the shell', () => {
  const { router } = renderHost()
  fromFrame({ type: 'navigate', to: '/settings' })
  expect(router.state.location.pathname).toBe('/')
  fromFrame({ type: 'navigate', to: '/budget' })
  expect(router.state.location.pathname).toBe('/budget')
})

test('posts route when path changes, but not for the app\'s own route', () => {
  const { rerender, onAppRoute } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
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
  fromFrame({ type: 'ready' })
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

test('failed removes the frame and shows the failed notice with Try again', () => {
  const { onRefusal } = renderHost()
  spyPost()
  fromFrame({ type: 'ready' })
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
  fromFrame({ type: 'ready' })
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
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  act(() => lock())
  if (outcome === 'success') {
    pending[0].resolve({ code: 'k' })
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
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  switchSession()
  if (outcome === 'success') {
    pending[0].resolve({ code: 'k' })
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

test('the storage handler itself disposes: a code pending across a session switch and back is never delivered', () => {
  const settle: Array<(v: IssueAppCodeResultDto) => void> = []
  vi.mocked(issueAppCode).mockImplementation(() => ({
    then: (ok: (v: IssueAppCodeResultDto) => void) => { settle.push(ok) },
  }) as unknown as Promise<IssueAppCodeResultDto>)
  renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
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
      ok({ code: 'k' })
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
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  switchSession()
  expect(order).toEqual(['reload without frame'])
  pending[0].resolve({ code: 'k' })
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

test('live checks read current props: an app record refetched as unapproved blocks delivery', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  rerender({ app: { ...app, isApproved: false } })
  pending[0].resolve({ code: 'k' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('live checks compare the permission lists by value: an equal copy keeps delivery, a changed grant blocks it', async () => {
  const { rerender } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  rerender({ app: { ...app, permissions: [...app.permissions], granted: [...app.granted] } })
  pending[0].resolve({ code: 'k' })
  await flush()
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test')

  post.mockClear()
  fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) })
  rerender({ app: { ...app, granted: [] } })
  pending[1].resolve({ code: 'k2' })
  await flush()
  expect(post).not.toHaveBeenCalled()
})

test('unmounting while issue-app-code is pending posts nothing afterwards', async () => {
  const { unmount } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  unmount()
  pending[0].resolve({ code: 'k' })
  await flush()
  expect(post).not.toHaveBeenCalled()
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

test('two app routes before a re-render are not echoed back', () => {
  const { rerender } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  post.mockClear()
  fromFrame({ type: 'route', path: '/c' })
  fromFrame({ type: 'route', path: '/d' })
  rerender({ path: '/c' })
  rerender({ path: '/d' })
  expect(postedTypes(post)).toEqual([])
  rerender({ path: '/c' })
  expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'route', path: '/c' }, 'https://app.test')
})

test('after the app reports A, B, A and only the last A renders, Back to B is sent', () => {
  const { rerender } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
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
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  pending[0].reject(new Error('network'))
  await flush()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  spyPost()
  fromFrame({ type: 'ready' })
  expect(frameEl().className).not.toContain('invisible')
  expect(trackEvent).toHaveBeenCalledTimes(1)
})

test('unmounting while issue-app-code is pending and then refused reports nothing', async () => {
  const { unmount, onRefusal } = renderHost()
  const post = spyPost()
  fromFrame({ type: 'ready' })
  fromFrame({ type: 'authorize', codeChallenge: C1 })
  post.mockClear()
  unmount()
  pending[0].reject(notApproved())
  await flush()
  expect(post).not.toHaveBeenCalled()
  expect(onRefusal).not.toHaveBeenCalled()
})
