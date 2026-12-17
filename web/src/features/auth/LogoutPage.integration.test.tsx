import { render } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { IDBFactory } from 'fake-indexeddb'
import { server } from '@/test/msw'
import { backendHost } from '@/lib/config'
import { setToken } from '@/lib/storage'
import { STORE_PENDING_WRITES, dbRequest, resetDbForTests } from '@/lib/db'
import { putBuckets, resetTransactionStoreForTests, tryLoadStored } from '@/lib/transactionStore'
import { resetPendingWritesForTests } from '@/features/pendingWrites/store'
import { APP_LOCK_CONFIG_KEY } from '@/features/appLock/keys'
import { readPushState, writePushState } from '@/features/notifications/push/store'
import { queryClient } from '@/app/queryClient'
import { capture, resetAnalyticsIdentity } from '@/lib/analytics'
import { LogoutPage } from './LogoutPage'

const calls = vi.hoisted(() => [] as string[])

vi.mock('@/lib/analytics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/analytics')>()
  return {
    ...actual,
    capture: vi.fn((event: string) => {
      calls.push(`capture:${event}`)
    }),
    resetAnalyticsIdentity: vi.fn((opts?: Parameters<typeof actual.resetAnalyticsIdentity>[0]) => {
      calls.push('reset')
      return actual.resetAnalyticsIdentity(opts)
    }),
  }
})

const assign = vi.fn()

interface Seen {
  path: string
  origin: string
  auth: string | null
  token: string | null
  stopKeys: string[]
}

let seen: Seen[] = []

function record(request: Request): void {
  const url = new URL(request.url)
  seen.push({
    path: url.pathname,
    origin: url.origin,
    auth: request.headers.get('Authorization'),
    token: localStorage.getItem('token'),
    stopKeys: Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-stop:')),
  })
}

const ok = (data: unknown = {}) => HttpResponse.json({ success: true, message: '', data })

function renderPage() {
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  const router = createMemoryRouter([{ path: '/logout', element: <LogoutPage /> }], { initialEntries: ['/logout'] })
  return render(<RouterProvider router={router} />)
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = { PRODUCT_ANALYTICS: true }
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  resetTransactionStoreForTests()
  resetPendingWritesForTests()
  queryClient.clear()
  assign.mockClear()
  vi.mocked(capture).mockClear()
  vi.mocked(resetAnalyticsIdentity).mockClear()
  calls.length = 0
  seen = []
})

afterEach(() => {
  window.econumoConfig = {}
})

it('retires the session before any request', async () => {
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', ({ request }) => {
      record(request)
      return ok()
    }),
    http.post('*/api/v1/user/logout-user', ({ request }) => {
      record(request)
      return ok({ result: 'ok', logoutUrl: '' })
    }),
  )
  setToken('old-tok', 'u1')
  localStorage.setItem('econumo-app-stop:a1', '{}')
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h1' } })
  const base = new URL(backendHost()).origin
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(seen.map((s) => s.path)).toEqual(['/api/v1/notification/remove-channel-device', '/api/v1/user/logout-user'])
  for (const s of seen) {
    expect(s).toMatchObject({ origin: base, auth: 'Bearer old-tok', token: null, stopKeys: [] })
  }
})

it('a logout request that never answers ends on the login page after 5 s', async () => {
  server.use(http.post('*/api/v1/user/logout-user', () => new Promise<Response>(() => {})))
  setToken('old-tok', 'u1')
  const started = Date.now()
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'), { timeout: 8000 })
  expect(Date.now() - started).toBeGreaterThanOrEqual(4900)
  expect(Date.now() - started).toBeLessThan(7500)
}, 10000)

it('server address changed meanwhile: requests still go to the captured base', async () => {
  window.econumoConfig = { PRODUCT_ANALYTICS: true, ALLOW_CUSTOM_API: true }
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', ({ request }) => {
      record(request)
      localStorage.setItem('backendHost', JSON.stringify('https://moved.example.test'))
      localStorage.setItem('selfHosted', 'true')
      return ok()
    }),
    http.post('*/api/v1/user/logout-user', ({ request }) => {
      record(request)
      return ok({ result: 'ok', logoutUrl: '' })
    }),
  )
  setToken('old-tok', 'u1')
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h1' } })
  const base = new URL(backendHost()).origin
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(backendHost()).toBe('https://moved.example.test')
  expect(seen.map((s) => s.origin)).toEqual([base, base])
})

it('a sign-in in another tab during the logout request: the new session keeps everything', async () => {
  const signInElsewhere = async () => {
    localStorage.setItem('token', 'new-tok')
    localStorage.setItem('sessionUserId', 'u1')
    localStorage.setItem('econumo.query-cache', '{"owner":"u1","new":true}')
    localStorage.setItem(APP_LOCK_CONFIG_KEY, '{"userId":"u1","new":true}')
    localStorage.setItem('authMethods', '{"password":true}')
    writePushState('u1', { remembered: { deviceId: 'd-new', endpointHash: 'h-new' } })
    await putBuckets('u1', [{ accountId: 'acc-new', revision: 1, items: [], authors: [] }])
    await dbRequest(STORE_PENDING_WRITES, 'readwrite', (s) => s.put({ key: 'pw-new', seq: 1, userId: 'u1' }))
  }
  server.use(http.post('*/api/v1/user/logout-user', async () => {
    await signInElsewhere()
    return ok({ result: 'ok', logoutUrl: '' })
  }))
  setToken('old-tok', 'u1')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  await new Promise((r) => setTimeout(r, 50))
  expect(localStorage.getItem('token')).toBe('new-tok')
  expect(localStorage.getItem('sessionUserId')).toBe('u1')
  expect(localStorage.getItem('econumo.query-cache')).toBe('{"owner":"u1","new":true}')
  expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBe('{"userId":"u1","new":true}')
  expect(localStorage.getItem('authMethods')).toBe('{"password":true}')
  expect(readPushState('u1').remembered?.deviceId).toBe('d-new')
  expect([...((await tryLoadStored())?.buckets.keys() ?? [])]).toEqual(['acc-new'])
  expect(await dbRequest(STORE_PENDING_WRITES, 'readonly', (s) => s.getAll())).toHaveLength(1)
})

it('no token at sign-out: local clean-up runs, no push, no logout request', async () => {
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', ({ request }) => {
      record(request)
      return ok()
    }),
    http.post('*/api/v1/user/logout-user', ({ request }) => {
      record(request)
      return ok()
    }),
  )
  localStorage.setItem('econumo.query-cache', '{"stale":true}')
  localStorage.setItem('econumo-app-stop:a1', '{}')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(seen).toEqual([])
  expect(localStorage.getItem('econumo.query-cache')).toBeNull()
  expect(localStorage.getItem('econumo-app-stop:a1')).toBeNull()
  expect(capture).not.toHaveBeenCalled()
})

it('a session with no user id: push skipped, logout sent', async () => {
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', ({ request }) => {
      record(request)
      return ok()
    }),
    http.post('*/api/v1/user/logout-user', ({ request }) => {
      record(request)
      return ok()
    }),
  )
  setToken('old-tok')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(seen.map((s) => [s.path, s.auth])).toEqual([['/api/v1/user/logout-user', 'Bearer old-tok']])
})

it('USER_LOGOUT is captured with the outgoing identity, and analytics is reset after it', async () => {
  server.use(http.post('*/api/v1/user/logout-user', () => {
    calls.push('logout-request')
    return ok()
  }))
  setToken('old-tok', 'u1')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(calls[0]).toBe('capture:user_logout')
  expect(calls.indexOf('reset')).toBeGreaterThan(0)
  expect(calls.filter((c) => c === 'reset')).toHaveLength(1)
})
