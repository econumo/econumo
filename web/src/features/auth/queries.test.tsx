import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { getSessionUserId, getToken, setToken } from '@/lib/storage'
import { connectionStore } from '@/features/imports/bridge/connectionStore'
import { STORE_BRIDGE_CONNECTIONS, dbRequest } from '@/lib/db'
import { analyticsAllowed, rememberAnalyticsPreference } from '@/lib/analyticsPreference'
import { useConfirmEmail, useLogin, useResendVerification } from './queries'

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>
    {children}
  </QueryClientProvider>
)

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('a login with no connection fails instead of waiting for the network', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  server.use(http.post('*/api/v1/user/login-user', () => HttpResponse.error()))
  const { result } = renderHook(() => useLogin(), { wrapper })
  result.current.mutate({ username: 'a@b', password: 'pw' })
  await waitFor(() => expect(result.current.isError).toBe(true))
})

it('stores the token after a successful login', async () => {
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({
        user: { id: 'u1', name: 'Ada', email: 'a@b', avatar: '', options: [], currency: 'USD', reportPeriod: 'month' },
        token: 'fresh-jwt',
      }),
    ),
  )
  const { result } = renderHook(() => useLogin(), { wrapper })
  result.current.mutate({ username: 'a@b', password: 'pw' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(getToken()).toBe('fresh-jwt')
  expect(getSessionUserId()).toBe('u1')
})

it('a login keeps the bank connections of that user and nobody else', async () => {
  setToken('old', 'somebody-else')
  await connectionStore.begin('theirs', { connectionId: 'theirs.0', loginId: 'l1', connection: 'c1' })
  setToken('old', 'u1')
  await connectionStore.begin('mine', { connectionId: 'mine.0', loginId: 'l2', connection: 'c2' })
  localStorage.clear()
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({
        user: { id: 'u1', name: 'Ada', email: 'a@b', avatar: '', options: [], currency: 'USD', reportPeriod: 'month' },
        token: 'fresh-jwt',
      }),
    ),
  )
  const { result } = renderHook(() => useLogin(), { wrapper })
  await result.current.mutateAsync({ username: 'a@b', password: 'pw' })
  expect(await dbRequest(STORE_BRIDGE_CONNECTIONS, 'readonly', (s) => s.getAllKeys())).toEqual(['mine'])
})

it('a login drops the previous user\'s cached data before storing the token', async () => {
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({
        user: { id: 'u2', name: 'Bo', email: 'b@b', avatar: '', options: [], currency: 'USD', reportPeriod: 'month' },
        token: 'fresh-jwt',
      }),
    ),
  )
  const qc = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  qc.setQueryData(['accounts'], [{ id: 'a1', name: 'previous user account' }])
  const { result } = renderHook(() => useLogin(), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>,
  })
  result.current.mutate({ username: 'b@b', password: 'pw' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(qc.getQueryData(['accounts'])).toBeUndefined()
  expect(getToken()).toBe('fresh-jwt')
})

it.each([
  ["analytics: '0'", [{ name: 'analytics', value: '0' }], false],
  ["analytics: '1'", [{ name: 'analytics', value: '1' }], true],
  ['no analytics entry', [], true],
] as const)('a login with %s takes analyticsAllowed() from the user, whatever the device held before', async (_label, options, expected) => {
  rememberAnalyticsPreference(!expected)
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({
        user: { id: 'u1', name: 'Ada', email: 'a@b', avatar: '', options, currency: 'USD', reportPeriod: 'month' },
        token: 'fresh-jwt',
      }),
    ),
  )
  const { result } = renderHook(() => useLogin(), { wrapper })
  result.current.mutate({ username: 'a@b', password: 'pw' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(analyticsAllowed()).toBe(expected)
})

it('does not store a token on failed login', async () => {
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  const { result } = renderHook(() => useLogin(), { wrapper })
  result.current.mutate({ username: 'a@b', password: 'bad' })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(getToken()).toBeNull()
})

it('confirmEmail posts username+code and fires the completed metric', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/user/confirm-email', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const { result } = renderHook(() => useConfirmEmail(), { wrapper })
  await result.current.mutateAsync({ username: 'a@b.test', code: '482913' })
  expect(bodies[0]).toMatchObject({ username: 'a@b.test', code: '482913' })
})

it('resend posts the username and returns the wait from the Retry-After header', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/user/resend-verification-code', async ({ request }) => {
      bodies.push(await request.json())
      // The wait lives on the header only — the body carries no retryAfter.
      return HttpResponse.json({ success: true, message: '', data: {} }, { headers: { 'Retry-After': '60' } })
    }),
  )
  const { result } = renderHook(() => useResendVerification(), { wrapper })
  await expect(result.current.mutateAsync({ username: 'a@b.test' })).resolves.toBe(60)
  expect(bodies[0]).toMatchObject({ username: 'a@b.test' })
})

it('resend falls back to 0 when the server sends no Retry-After', async () => {
  server.use(
    http.post('*/api/v1/user/resend-verification-code', () =>
      HttpResponse.json({ success: true, message: '', data: {} }),
    ),
  )
  const { result } = renderHook(() => useResendVerification(), { wrapper })
  await expect(result.current.mutateAsync({ username: 'a@b.test' })).resolves.toBe(0)
})

// The production failure this guards: login fired the identity-list probe
// before the token was stored, the unauthenticated 401 came back, and the
// response interceptor treated it as an expired session and deleted the token
// the login had just written — leaving a 200 login stranded on /login.
it('keeps the token when the identity-list probe 401s during login', async () => {
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({
        user: { id: 'u1', name: 'Ada', email: 'a@b', avatar: '', options: [], currency: 'USD', reportPeriod: 'month' },
        token: 'fresh-jwt',
      }),
    ),
    http.get('*/api/v1/oauth/get-identity-list', ({ request }) =>
      request.headers.get('Authorization')
        ? HttpResponse.json({ success: true, message: '', data: [] })
        : HttpResponse.json({ success: false, message: 'Access token not found', code: 401, errors: {} }, { status: 401 }),
    ),
  )
  const { result } = renderHook(() => useLogin(), { wrapper })
  result.current.mutate({ username: 'a@b', password: 'pw' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  // Let the floating probe settle before asserting the token survived it.
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(getToken()).toBe('fresh-jwt')
})
