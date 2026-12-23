import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { installFakeShell } from '@/test/fakeDesktopShell'
import { connectionStore } from '@/features/imports/bridge/connectionStore'
import { STORE_BRIDGE_CONNECTIONS, dbRequest } from '@/lib/db'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isFreshAccount, openAuthorizationUrl, resetDesktopSignInForTests, storedDesktopNonce, takeOAuthFlow, useDesktopSignIn, useExchangeHandoff, useStartOAuth } from './oauthQueries'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

function wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = {}
  resetDesktopSignInForTests()
  vi.mocked(trackEvent).mockClear()
})

afterEach(() => {
  vi.restoreAllMocks()
})

const START = { success: true, message: '' }

it('outside the desktop window the start request is exactly {provider, client: web}', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  let body: unknown
  server.use(http.post('*/api/v1/oauth/start-login', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ ...START, data: { url: 'https://idp/1', flow: 'f1' } })
  }))
  const { result } = renderHook(() => useStartOAuth(), { wrapper })
  await result.current.mutateAsync({ provider: 'google', intent: 'login' })
  expect(body).toEqual({ provider: 'google', client: 'web' })
  expect(assign).toHaveBeenCalledWith('https://idp/1')
})

describe('in the desktop window', () => {
  let shell: ReturnType<typeof installFakeShell>
  let assign: ReturnType<typeof vi.fn>
  beforeEach(() => {
    shell = installFakeShell()
    assign = vi.fn()
    Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  })
  afterEach(() => shell.uninstall())

  it('sends the desktop return fields and opens the system browser instead of navigating', async () => {
    let body: unknown
    server.use(http.post('*/api/v1/oauth/start-link', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ ...START, data: { url: 'https://idp/link', flow: 'fl' } })
    }))
    const { result } = renderHook(() => useStartOAuth(), { wrapper })
    await result.current.mutateAsync({ provider: 'oidc', intent: 'link' })
    expect(body).toEqual({ provider: 'oidc', client: 'desktop', returnPort: 50001, returnNonce: 'nonce-1' })
    expect(assign).not.toHaveBeenCalled()
    expect(shell.opened()).toEqual(['https://idp/link'])
    expect(storedDesktopNonce()).toBe('nonce-1')
    expect(useDesktopSignIn.getState()).toMatchObject({ active: { nonce: 'nonce-1', intent: 'link' }, waiting: true })
    expect(takeOAuthFlow()).toBe('fl')
  })

  it('a second start overtakes a first whose start-login answers last', async () => {
    let releaseFirst!: () => void
    const firstHeld = new Promise<void>((resolve) => { releaseFirst = resolve })
    server.use(http.post('*/api/v1/oauth/start-login', async ({ request }) => {
      const { returnNonce } = (await request.json()) as { returnNonce: string }
      if (returnNonce === 'nonce-1') {
        await firstHeld
        return HttpResponse.json({ ...START, data: { url: 'https://idp/first', flow: 'f-first' } })
      }
      return HttpResponse.json({ ...START, data: { url: 'https://idp/second', flow: 'f-second' } })
    }))
    const a = renderHook(() => useStartOAuth(), { wrapper })
    const b = renderHook(() => useStartOAuth(), { wrapper })
    const first = a.result.current.mutateAsync({ provider: 'google', intent: 'login' })
    await waitFor(() => expect(shell.messages.filter((m) => m.op === 'signin.begin')).toHaveLength(1))
    await new Promise((resolve) => setTimeout(resolve, 20))
    await b.result.current.mutateAsync({ provider: 'apple', intent: 'login' })
    releaseFirst()
    await first
    expect(shell.opened()).toEqual(['https://idp/second'])
    expect(storedDesktopNonce()).toBe('nonce-2')
    expect(sessionStorage.getItem('oauthFlow')).toBe('f-second')
    expect(shell.cancelled()).toContain('nonce-1')
    expect(useDesktopSignIn.getState().active?.nonce).toBe('nonce-2')
  })

  it('a refused open cancels the attempt and fails the start', async () => {
    shell.uninstall()
    shell = installFakeShell({ open: false })
    server.use(http.post('*/api/v1/oauth/start-login', () => HttpResponse.json({ ...START, data: { url: 'https://idp/1', flow: 'f1' } })))
    const { result } = renderHook(() => useStartOAuth(), { wrapper })
    await expect(result.current.mutateAsync({ provider: 'google', intent: 'login' })).rejects.toThrow()
    expect(shell.cancelled()).toEqual(['nonce-1'])
    expect(storedDesktopNonce()).toBe('')
    expect(sessionStorage.getItem('oauthFlow')).toBeNull()
    expect(useDesktopSignIn.getState()).toMatchObject({ active: null, waiting: false })
  })

  it('a start whose nonce cannot be stored cancels the attempt and opens nothing', async () => {
    server.use(http.post('*/api/v1/oauth/start-login', () => HttpResponse.json({ ...START, data: { url: 'https://idp/1', flow: 'f1' } })))
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    try {
      const { result } = renderHook(() => useStartOAuth(), { wrapper })
      await expect(result.current.mutateAsync({ provider: 'google', intent: 'login' })).rejects.toThrow()
    } finally {
      setItem.mockRestore()
    }
    expect(shell.opened()).toEqual([])
    expect(shell.cancelled()).toEqual(['nonce-1'])
    expect(useDesktopSignIn.getState()).toMatchObject({ active: null, waiting: false })
  })

  it('a successful exchange reports the browser sign-in', async () => {
    server.use(http.post('*/api/v1/oauth/exchange-handoff', () =>
      HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '', createdAt: '2020-01-01 00:00:00' } })))
    const { result } = renderHook(() => useExchangeHandoff(), { wrapper })
    await result.current.mutateAsync({ code: 'code', flow: 'f1' })
    expect(vi.mocked(trackEvent)).toHaveBeenCalledWith(METRICS.DESKTOP_BROWSER_SIGN_IN)
  })
})

it('an exchange outside the desktop window does not report a browser sign-in', async () => {
  server.use(http.post('*/api/v1/oauth/exchange-handoff', () =>
    HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '', createdAt: '2020-01-01 00:00:00' } })))
  const { result } = renderHook(() => useExchangeHandoff(), { wrapper })
  await result.current.mutateAsync({ code: 'code', flow: 'f1' })
  expect(vi.mocked(trackEvent)).not.toHaveBeenCalledWith(METRICS.DESKTOP_BROWSER_SIGN_IN)
})

it('openAuthorizationUrl assigns location', () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  openAuthorizationUrl('https://idp/a')
  expect(assign).toHaveBeenCalledWith('https://idp/a')
})

it('useStartOAuth posts to start-login for login and start-link for link, then navigates', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  const hits: string[] = []
  server.use(
    http.post('*/api/v1/oauth/start-login', () => { hits.push('login'); return HttpResponse.json({ success: true, message: '', data: { url: 'https://idp/1', flow: 'f1' } }) }),
    http.post('*/api/v1/oauth/start-link', () => { hits.push('link'); return HttpResponse.json({ success: true, message: '', data: { url: 'https://idp/2', flow: 'f2' } }) }),
  )
  const { result } = renderHook(() => useStartOAuth(), { wrapper })
  await result.current.mutateAsync({ provider: 'google', intent: 'login' })
  expect(sessionStorage.getItem('oauthFlow')).toBe('f1')
  await result.current.mutateAsync({ provider: 'google', intent: 'link' })
  await waitFor(() => expect(hits).toEqual(['login', 'link']))
  expect(assign).toHaveBeenNthCalledWith(1, 'https://idp/1')
  expect(assign).toHaveBeenNthCalledWith(2, 'https://idp/2')
  expect(takeOAuthFlow()).toBe('f2')
  expect(takeOAuthFlow()).toBe('') // single use
})

it('useExchangeHandoff keeps the bank connections of that user and nobody else', async () => {
  setToken('old', 'somebody-else')
  await connectionStore.begin('theirs', { connectionId: 'theirs.0', loginId: 'l1', connection: 'c1' })
  setToken('old', 'u1')
  await connectionStore.begin('mine', { connectionId: 'mine.0', loginId: 'l2', connection: 'c2' })
  localStorage.clear()
  server.use(http.post('*/api/v1/oauth/exchange-handoff', () =>
    HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '' } })))
  const { result } = renderHook(() => useExchangeHandoff(), { wrapper })
  await result.current.mutateAsync({ code: 'code', flow: 'f1' })
  expect(await dbRequest(STORE_BRIDGE_CONNECTIONS, 'readonly', (s) => s.getAllKeys())).toEqual(['mine'])
})

it('useExchangeHandoff stores the token and clears the persisted cache', async () => {
  localStorage.setItem('econumo.query-cache', '{"stale":true}')
  let body: unknown
  server.use(http.post('*/api/v1/oauth/exchange-handoff', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '' } })
  }))
  const { result } = renderHook(() => useExchangeHandoff(), { wrapper })
  await result.current.mutateAsync({ code: 'code', flow: 'f1' })
  expect(body).toEqual({ code: 'code', flow: 'f1' })
  expect(localStorage.getItem('token')).toBe('eco_ses_new')
  expect(localStorage.getItem('sessionUserId')).toBe('u1')
  expect(localStorage.getItem('econumo.query-cache')).toBeNull()
})

// The app returns from the browser sheet into the SAME SPA instance, so the
// previous user's queries are still in memory and still inside their
// staleTime; dropping only the persisted snapshot would show them to whoever
// signed in next.
it('useExchangeHandoff empties the in-memory cache of the previous session', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  qc.setQueryData(['user', 'data'], { id: 'previous-user' })
  qc.setQueryData(['accounts'], [{ id: 'a1', name: 'Previous account' }])
  server.use(http.post('*/api/v1/oauth/exchange-handoff', () =>
    HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u2', options: [], accessLevel: 'full', accessUntil: '' } })))
  const { result } = renderHook(() => useExchangeHandoff(), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>,
  })
  await result.current.mutateAsync({ code: 'code', flow: 'f1' })
  expect(qc.getQueryData(['user', 'data'])).toBeUndefined()
  expect(qc.getQueryData(['accounts'])).toBeUndefined()
  expect(qc.getQueryCache().getAll()).toHaveLength(0)
})

describe('isFreshAccount', () => {
  const now = new Date('2026-09-07T12:00:00Z')

  it('is fresh when createdAt is within the last two minutes', () => {
    expect(isFreshAccount('2026-09-07 11:59:00', now)).toBe(true)
  })

  it('is not fresh when createdAt is older than two minutes', () => {
    expect(isFreshAccount('2026-09-07 11:00:00', now)).toBe(false)
  })

  it('is not fresh when createdAt is malformed', () => {
    expect(isFreshAccount('not-a-date', now)).toBe(false)
  })
})
