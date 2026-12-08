import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { NO_IDEMPOTENCY_KEY_PATHS, api, apiUrl } from './client'
import { setLauncherOverride, useLauncherOverrides } from '@/features/apps/launcherStore'
import { setToken, getToken } from '@/lib/storage'
import { queryClient } from '@/app/queryClient'
import * as analyticsModule from '@/lib/analytics'

vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

const UUID_V7 = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('sends the standard headers on every request', async () => {
  let captured: Headers | undefined
  server.use(
    http.get('*/api/v1/ping', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  setToken('tok123')
  await api.get(apiUrl('/api/v1/ping'))
  expect(captured!.get('accept')).toBe('application/json')
  expect(captured!.get('authorization')).toBe('Bearer tok123')
  expect(captured!.get('x-timezone')).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone)
  expect(captured!.has('x-request-id')).toBe(false)
  expect(captured!.has('idempotency-key')).toBe(false)
})

it('mints an Idempotency-Key on a POST', async () => {
  let captured: Headers | undefined
  server.use(
    http.post('*/api/v1/ping', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  await api.post(apiUrl('/api/v1/ping'), {})
  expect(captured!.get('idempotency-key')).toMatch(UUID_V7)
  expect(captured!.has('x-request-id')).toBe(false)
})

it('keeps an Idempotency-Key the caller set', async () => {
  let captured: Headers | undefined
  server.use(
    http.post('*/api/v1/ping', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  await api.post(apiUrl('/api/v1/ping'), {}, { headers: { 'Idempotency-Key': 'stored-key' } })
  expect(captured!.get('idempotency-key')).toBe('stored-key')
})

it('omits Authorization when there is no token', async () => {
  let captured: Headers | undefined
  server.use(
    http.get('*/api/v1/ping', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  await api.get(apiUrl('/api/v1/ping'))
  expect(captured!.get('authorization')).toBeNull()
})

it('on 401 purges the token and redirects to /login?reason=expired', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', {
    value: { ...window.location, assign },
    writable: true,
  })
  server.use(
    http.get('*/api/v1/secure', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
  expect(getToken()).toBeNull()
  expect(assign).toHaveBeenCalledWith('/login?reason=expired')
})

it('on 401 resets the analytics identity so the next person on a shared browser is not linked', async () => {
  const resetSpy = vi.spyOn(analyticsModule, 'resetAnalyticsIdentity')
  server.use(
    http.get('*/api/v1/secure', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
  expect(resetSpy).toHaveBeenCalledTimes(1)
  resetSpy.mockRestore()
})

it('does NOT redirect on 401 from login-user (invalid credentials case)', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', {
    value: { ...window.location, assign },
    writable: true,
  })
  server.use(
    http.post('*/api/v1/user/login-user', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  await expect(api.post(apiUrl('/api/v1/user/login-user'), {})).rejects.toThrow()
  expect(assign).not.toHaveBeenCalled()
})

it('does NOT intercept a 401 from logout-user — LogoutPage owns its own cleanup and exit', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', {
    value: { ...window.location, assign },
    writable: true,
  })
  server.use(
    http.post('*/api/v1/user/logout-user', () =>
      HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.post(apiUrl('/api/v1/user/logout-user'), {})).rejects.toThrow()
  expect(assign).not.toHaveBeenCalled()
  expect(getToken()).toBe('expired-tok')
})

it('a 401 for a push call reaches the caller without clearing the token or navigating', async () => {
  const { setRouter } = await import('@/app/routerRef')
  const { removeChannelDevice } = await import('./notification')
  const navigate = vi.fn(async () => {})
  setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
  const reset = vi.spyOn(analyticsModule, 'resetAnalyticsIdentity')
  let auth: string | null = null
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', ({ request }) => {
      auth = request.headers.get('Authorization')
      return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
    }),
  )
  setToken('dead-tok')
  try {
    await expect(removeChannelDevice({ token: 'dead-tok' }, { provider: 'webpush', deviceId: 'd1' })).rejects.toThrow()
    expect(auth).toBe('Bearer dead-tok')
    expect(getToken()).toBe('dead-tok')
    expect(navigate).not.toHaveBeenCalled()
    expect(reset).not.toHaveBeenCalled()
  } finally {
    reset.mockRestore()
    setRouter(null)
  }
})

it('on 402 fires the metric, toasts once by id, and invalidates the user query', async () => {
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
  server.use(
    http.post('*/api/v1/category/create-category', () =>
      HttpResponse.json(
        { success: false, message: 'Read-only access. Write operations are disabled.', code: 402, errors: {} },
        { status: 402 },
      ),
    ),
  )
  await expect(api.post(apiUrl('/api/v1/category/create-category'), {})).rejects.toThrow()
  expect(toast.error).toHaveBeenCalledWith(expect.any(String), { id: 'subscription-readonly' })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['user'] })
  invalidate.mockRestore()
})

it('on 401 navigates via the registered router instead of a page load', async () => {
  const { setRouter } = await import('@/app/routerRef')
  const navigate = vi.fn(async () => {})
  setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
  const assign = vi.fn()
  Object.defineProperty(window, 'location', {
    value: { ...window.location, assign },
    writable: true,
  })
  server.use(
    http.get('*/api/v1/x', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.get(apiUrl('/api/v1/x'))).rejects.toThrow()
  expect(navigate).toHaveBeenCalledWith('/login?reason=expired')
  expect(assign).not.toHaveBeenCalled()
  setRouter(null)
})

it('a 401 from open-profile reaches the caller without clearing the token or navigating', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', {
    value: { ...window.location, assign },
    writable: true,
  })
  server.use(
    http.post('*/api/v1/desktop/open-profile', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('keep-me')
  await expect(api.post(apiUrl('/api/v1/desktop/open-profile'), {})).rejects.toThrow()
  expect(assign).not.toHaveBeenCalled()
  expect(getToken()).toBe('keep-me')
})

it('sends no Idempotency-Key to issue-app-code, whatever the backend host', async () => {
  expect(NO_IDEMPOTENCY_KEY_PATHS).toEqual(['/api/v1/authserver/issue-app-code'])
  let captured: Headers | undefined
  server.use(
    http.post('*/api/v1/authserver/issue-app-code', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: { code: 'c' } })
    }),
  )
  await api.post(apiUrl('/api/v1/authserver/issue-app-code'), {})
  expect(captured!.has('idempotency-key')).toBe(false)
})

it('on 401 ends the apps session: the apps queries and launcher overrides are gone', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  queryClient.setQueryData(['apps'], [{ id: 'a1' }])
  setLauncherOverride('a1', '3 new')
  server.use(
    http.get('*/api/v1/secure', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
  expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
})

it('a 401 for an earlier session leaves the current token and does not navigate', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  server.use(
    http.get('*/api/v1/secure', () => {
      setToken('new-tok')
      return HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 })
    }),
  )
  setToken('old-tok')
  await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
  expect(getToken()).toBe('new-tok')
  expect(assign).not.toHaveBeenCalled()
})
