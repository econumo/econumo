import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { isCancel } from 'axios'
import { NO_IDEMPOTENCY_KEY_PATHS, api, apiUrl, expireSession, resumeDeletionCleanup, setDeletionConfirmInFlight } from './client'
import { readStop } from '@/features/apps/appKeys'
import { keysNow } from '@/features/apps/savedEligibility'
import { setLauncherOverride, useLauncherOverrides } from '@/features/apps/launcherStore'
import { setToken, getToken } from '@/lib/storage'
import { queryClient } from '@/app/queryClient'
import * as analyticsModule from '@/lib/analytics'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'

vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

// replaces the local sign-out when set, for the clean-up's own ordering
const signOutOverride = vi.hoisted(() => ({ impl: null as null | (() => Promise<void>), calls: 0 }))
vi.mock('@/features/auth/localSignOut', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/auth/localSignOut')>()
  return {
    ...real,
    signOutLocally: async (...args: Parameters<typeof real.signOutLocally>) => {
      signOutOverride.calls++
      return signOutOverride.impl ? signOutOverride.impl() : real.signOutLocally(...args)
    },
  }
})

// records this device's push pass and can replace it; the real one runs otherwise
const pushPass = vi.hoisted(() => ({ impl: null as null | ((userId: string) => Promise<void>), calls: [] as string[] }))
vi.mock('@/features/notifications/push/operations', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/notifications/push/operations')>()
  return {
    ...real,
    signOutPushDevice: async (userId: string, stillValid: () => boolean) => {
      pushPass.calls.push(userId)
      return pushPass.impl ? pushPass.impl(userId) : real.signOutPushDevice(userId, stillValid)
    },
  }
})

const UUID_V7 = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  signOutOverride.impl = null
  signOutOverride.calls = 0
  pushPass.impl = null
  pushPass.calls = []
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

it('on 401 remembers an open reminder link for after sign-in, and nothing else', async () => {
  const assign = vi.fn()
  server.use(
    http.get('*/api/v1/secure', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  for (const [search, kept] of [['?add=transaction&src=push&x=1', '/?add=transaction&src=push'], ['?add=transaction&src=email', '/']]) {
    sessionStorage.clear()
    Object.defineProperty(window, 'location', {
      value: { ...window.location, pathname: '/', search, assign },
      writable: true,
    })
    setToken('expired-tok')
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    expect(takePostLoginRedirect()).toBe(kept)
  }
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

it('does NOT intercept a 401 from schedule-user-deletion: DeleteDataPage decides what it means', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  const { setRouter } = await import('@/app/routerRef')
  const navigate = vi.fn(async () => {})
  setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
  try {
    server.use(
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    setToken('tok', 'u1')
    localStorage.setItem('econumo.deletionCleanup', String(Date.now()))
    await expect(api.post(apiUrl('/api/v1/user/schedule-user-deletion'), {})).rejects.toThrow()
    await new Promise((resolve) => setTimeout(resolve, 300))
    expect(signOutOverride.calls).toBe(0)
    expect(assign).not.toHaveBeenCalled()
    expect(navigate).not.toHaveBeenCalled()
    expect(getToken()).toBe('tok')
  } finally {
    setRouter(null)
  }
})

it('a 401 from confirm-user-deletion is an ordinary expired session', async () => {
  const { setRouter } = await import('@/app/routerRef')
  const navigate = vi.fn(async () => {})
  setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
  try {
    server.use(
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    setToken('tok', 'u1')
    await expect(api.post(apiUrl('/api/v1/user/confirm-user-deletion'), { code: '482913' })).rejects.toThrow()
    expect(navigate).toHaveBeenCalledWith('/login?reason=expired')
    expect(getToken()).toBeNull()
  } finally {
    setRouter(null)
  }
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

describe('an interrupted deletion schedule request', () => {
  const CLEANUP_KEY = 'econumo.deletionCleanup'
  const IN_FLIGHT_KEY = 'econumo.deletionConfirmInFlight'
  const OWED_KEY = 'econumo.deletionCleanupOwed'
  const unauthorized = () =>
    server.use(
      http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
  let assign: ReturnType<typeof vi.fn>
  beforeEach(() => {
    assign = vi.fn()
    Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  })

  it('a 401 within 10 minutes of the schedule request clears the local data and says the deletion is scheduled', async () => {
    unauthorized()
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    localStorage.setItem(CLEANUP_KEY, String(Date.now() - 60_000))
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(getToken()).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
  })

  it('a 401 later than 10 minutes drops the flag and is an ordinary expired session', async () => {
    const { setRouter } = await import('@/app/routerRef')
    const navigate = vi.fn(async () => {})
    setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
    try {
      unauthorized()
      setToken('tok', 'u1')
      localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
      localStorage.setItem(CLEANUP_KEY, String(Date.now() - 11 * 60_000))
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      expect(navigate).toHaveBeenCalledWith('/login?reason=expired')
      expect(assign).not.toHaveBeenCalled()
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
      expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
    } finally {
      setRouter(null)
    }
  })

  it('while the schedule request is in flight, a 401 on another request does nothing; once it settles the flag decides', async () => {
    const { setRouter } = await import('@/app/routerRef')
    const navigate = vi.fn(async () => {})
    setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
    try {
      unauthorized()
      setToken('tok', 'u1')
      localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      setDeletionConfirmInFlight(true)
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await new Promise((resolve) => setTimeout(resolve, 20))
      expect(assign).not.toHaveBeenCalled()
      expect(navigate).not.toHaveBeenCalled()
      expect(getToken()).toBe('tok')
      expect(localStorage.getItem(CLEANUP_KEY)).not.toBeNull()

      setDeletionConfirmInFlight(false)
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    } finally {
      setDeletionConfirmInFlight(false)
      setRouter(null)
    }
  })

  it('a schedule request in flight in another tab mutes a 401 here: no clean-up, no expiry', async () => {
    const { setRouter } = await import('@/app/routerRef')
    const navigate = vi.fn(async () => {})
    setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
    try {
      unauthorized()
      setToken('tok', 'u1')
      localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
      localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      // written as the other tab's page would, not through this module
      localStorage.setItem(IN_FLIGHT_KEY, String(Date.now() - 3_000))
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await new Promise((resolve) => setTimeout(resolve, 20))
      expect(assign).not.toHaveBeenCalled()
      expect(navigate).not.toHaveBeenCalled()
      expect(getToken()).toBe('tok')
      expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
      expect(localStorage.getItem(CLEANUP_KEY)).not.toBeNull()
      expect(localStorage.getItem(IN_FLIGHT_KEY)).not.toBeNull()
    } finally {
      setRouter(null)
    }
  })

  it('a marker older than 10 seconds is a dead tab\'s: it is dropped and the clean-up runs', async () => {
    unauthorized()
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    localStorage.setItem(CLEANUP_KEY, String(Date.now() - 90_000))
    localStorage.setItem(IN_FLIGHT_KEY, String(Date.now() - 11_000))
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(getToken()).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
  })

  it('a marker dated in the future (a clock set back) is dropped and ignored', async () => {
    unauthorized()
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    localStorage.setItem(CLEANUP_KEY, String(Date.now() - 60_000))
    localStorage.setItem(IN_FLIGHT_KEY, String(Date.now() + 60_000))
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(getToken()).toBeNull()
  })

  it('the clean-up owes itself to the next start until the local sign-out resolved', async () => {
    let ownedDuringSignOut: string | null = null
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    signOutOverride.impl = async () => {
      ownedDuringSignOut = localStorage.getItem(OWED_KEY)
      await held
    }
    unauthorized()
    setToken('tok', 'u1')
    localStorage.setItem(CLEANUP_KEY, String(Date.now()))
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await vi.waitFor(() => expect(signOutOverride.calls).toBe(1))
    expect(ownedDuringSignOut).not.toBeNull()
    expect(localStorage.getItem(OWED_KEY)).not.toBeNull()
    release()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('a failed local sign-out leaves the clean-up owed', async () => {
    signOutOverride.impl = () => Promise.reject(new Error('storage gone'))
    unauthorized()
    setToken('tok', 'u1')
    localStorage.setItem(CLEANUP_KEY, String(Date.now()))
    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(OWED_KEY)).not.toBeNull()
  })

  it('a successful response to another request leaves the flag alone', async () => {
    server.use(http.get('*/api/v1/ping', () => HttpResponse.json({ success: true, message: '', data: {} })))
    const stamp = String(Date.now())
    localStorage.setItem(CLEANUP_KEY, stamp)
    await api.get(apiUrl('/api/v1/ping'))
    expect(localStorage.getItem(CLEANUP_KEY)).toBe(stamp)
  })
})

describe('a clean-up owed from an earlier visit', () => {
  const OWED_KEY = 'econumo.deletionCleanupOwed'

  it('is finished at start: the local data goes and the key with it', async () => {
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    localStorage.setItem(OWED_KEY, String(Date.now()))
    await resumeDeletionCleanup()
    expect(signOutOverride.calls).toBe(1)
    expect(getToken()).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('does nothing when nothing is owed', async () => {
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    await resumeDeletionCleanup()
    expect(signOutOverride.calls).toBe(0)
    expect(getToken()).toBe('tok')
    expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
  })

  it('keeps the key when the sign-out fails, and does not throw', async () => {
    signOutOverride.impl = () => Promise.reject(new Error('storage gone'))
    localStorage.setItem(OWED_KEY, String(Date.now()))
    await expect(resumeDeletionCleanup()).resolves.toBeUndefined()
    expect(signOutOverride.calls).toBe(1)
    expect(localStorage.getItem(OWED_KEY)).not.toBeNull()
  })
})

describe('this device\'s push state after a deletion', () => {
  const CLEANUP_KEY = 'econumo.deletionCleanup'
  const OWED_KEY = 'econumo.deletionCleanupOwed'
  const OWED_USER_KEY = 'econumo.deletionCleanupOwedUser'
  const PUSH_KEY = `econumo.push.${window.location.origin}.u1`
  const never = () => new Promise<void>(() => {})
  const unauthorized = () =>
    server.use(
      http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
  let assign: ReturnType<typeof vi.fn>
  beforeEach(() => {
    assign = vi.fn()
    Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  })
  afterEach(() => {
    queryClient.clear()
  })

  describe('a 401 finishing the clean-up', () => {
    const finish = async () => {
      unauthorized()
      localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    }

    it('clears the session user\'s push state on this device, then the markers go and the page redirects', async () => {
      setToken('tok', 'u1')
      localStorage.setItem(PUSH_KEY, JSON.stringify({ remembered: { deviceId: 'd1', endpointHash: 'h' } }))
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
      expect(pushPass.calls).toEqual(['u1'])
      expect(localStorage.getItem(PUSH_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    })

    it('records whose push state is owed alongside the owed clean-up while signing out', async () => {
      let owedUser: string | null = null
      signOutOverride.impl = async () => {
        owedUser = localStorage.getItem(OWED_USER_KEY)
        localStorage.removeItem('token')
        localStorage.removeItem('sessionUserId')
      }
      setToken('tok', 'u1')
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalled())
      expect(owedUser).toBe('u1')
    })

    it('a push pass that rejects changes nothing else', async () => {
      pushPass.impl = () => Promise.reject(new Error('no push'))
      setToken('tok', 'u1')
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
      expect(getToken()).toBeNull()
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    })

    it('a push pass that never settles is cut off by its bound', async () => {
      pushPass.impl = never
      setToken('tok', 'u1')
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'), { timeout: 3000 })
      expect(pushPass.calls).toEqual(['u1'])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    })

    it('a session stored without its user falls back to the cached user', async () => {
      setToken('tok')
      queryClient.setQueryData(['user'], { id: 'u7' })
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalled())
      expect(pushPass.calls).toEqual(['u7'])
    })

    it('no user id anywhere: nothing is attempted and the clean-up finishes', async () => {
      setToken('tok')
      await finish()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
      expect(pushPass.calls).toEqual([])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
    })
  })

  it('an ordinary expired session leaves the push state alone', async () => {
    const { setRouter } = await import('@/app/routerRef')
    setRouter({ navigate: vi.fn(async () => {}) } as unknown as Parameters<typeof setRouter>[0])
    try {
      unauthorized()
      setToken('tok', 'u1')
      localStorage.setItem(PUSH_KEY, JSON.stringify({ remembered: { deviceId: 'd1', endpointHash: 'h' } }))
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await new Promise((r) => setTimeout(r, 50))
      expect(pushPass.calls).toEqual([])
      expect(localStorage.getItem(PUSH_KEY)).not.toBeNull()
    } finally {
      setRouter(null)
    }
  })

  describe('a clean-up owed at start', () => {
    it('clears the push state of the user recorded with the owed clean-up', async () => {
      localStorage.setItem(OWED_KEY, String(Date.now()))
      localStorage.setItem(OWED_USER_KEY, 'u1')
      localStorage.setItem(PUSH_KEY, JSON.stringify({ remembered: { deviceId: 'd1', endpointHash: 'h' } }))
      await resumeDeletionCleanup()
      expect(pushPass.calls).toEqual(['u1'])
      expect(localStorage.getItem(PUSH_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
    })

    it('a session still stored names the user when nothing was recorded', async () => {
      setToken('tok', 'u1')
      localStorage.setItem(OWED_KEY, String(Date.now()))
      await resumeDeletionCleanup()
      expect(pushPass.calls).toEqual(['u1'])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
    })

    it('a push pass that rejects or never settles still clears the owed clean-up', async () => {
      pushPass.impl = () => Promise.reject(new Error('no push'))
      localStorage.setItem(OWED_KEY, String(Date.now()))
      localStorage.setItem(OWED_USER_KEY, 'u1')
      await expect(resumeDeletionCleanup()).resolves.toBeUndefined()
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()

      pushPass.impl = never
      localStorage.setItem(OWED_KEY, String(Date.now()))
      localStorage.setItem(OWED_USER_KEY, 'u1')
      await expect(resumeDeletionCleanup()).resolves.toBeUndefined()
      expect(pushPass.calls).toEqual(['u1', 'u1'])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
    })

    it('no user id: nothing is attempted and nothing throws', async () => {
      localStorage.setItem(OWED_KEY, String(Date.now()))
      await expect(resumeDeletionCleanup()).resolves.toBeUndefined()
      expect(pushPass.calls).toEqual([])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
    })

    it('nothing owed: no push pass', async () => {
      setToken('tok', 'u1')
      await resumeDeletionCleanup()
      expect(pushPass.calls).toEqual([])
    })
  })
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
  expect(NO_IDEMPOTENCY_KEY_PATHS).toEqual(['/api/v1/apps/issue-app-code', '/api/v1/import/call-bridge', '/api/v1/import/cancel-bridge-session'])
  let captured: Headers | undefined
  server.use(
    http.post('*/api/v1/apps/issue-app-code', ({ request }) => {
      captured = request.headers
      return HttpResponse.json({ success: true, message: '', data: { code: 'c' } })
    }),
  )
  await api.post(apiUrl('/api/v1/apps/issue-app-code'), {})
  expect(captured!.has('idempotency-key')).toBe(false)
})

it('on 401 ends the apps session: the apps queries and launcher overrides are gone', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  queryClient.setQueryData(['apps'], [{ id: 'a1' }])
  setLauncherOverride('a1', '3 new', readStop('a1')?.id ?? null)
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

it('an expired session through the real 401 interceptor: every stop key gone, records unusable', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  const stop = (id: string) => JSON.stringify({ id, approval: 'X', origin: 'https://app.test', permissions: [], granted: [], offline: true, allowed: true, revoked: false })
  localStorage.setItem('econumo-app-stop:a1', stop('s1'))
  localStorage.setItem('econumo-app-stop:b2', stop('s2'))
  localStorage.setItem('econumo-app-repair:a1', 'r1')
  server.use(
    http.get('*/api/v1/secure', () =>
      HttpResponse.json({ success: false, message: 'Unauthorized', code: 0, errors: {} }, { status: 401 }),
    ),
  )
  setToken('expired-tok')
  await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
  expect(readStop('a1')).toBeNull()
  expect(readStop('b2')).toBeNull()
  // a record is usable only while its stop key holds the id it was written under
  expect(keysNow('a1').stop).toBeNull()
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

describe('inside the desktop window', () => {
  const SHELL_UA = 'Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)'
  const ok = () => new Response(JSON.stringify({ success: true, message: '', data: {} }), { headers: { 'Content-Type': 'application/json' } })
  let fetchCalls: Array<{ url: string; redirect: RequestRedirect; userAgent: string | null }>
  let adapterCalls: number
  const savedAdapter = api.defaults.adapter

  beforeEach(() => {
    vi.unstubAllGlobals()
    fetchCalls = []
    adapterCalls = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const request = input instanceof Request ? input : new Request(input, init)
      fetchCalls.push({ url: request.url, redirect: request.redirect, userAgent: request.headers.get('User-Agent') })
      return ok()
    }))
    api.defaults.adapter = async (config) => {
      adapterCalls++
      return { data: {}, status: 200, statusText: 'OK', headers: {}, config }
    }
  })

  afterEach(() => {
    api.defaults.adapter = savedAdapter
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function enterShell() {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL_UA)
  }

  const foreign: Array<[string, () => Promise<unknown>]> = [
    ['an absolute url', () => api.get('https://evil.example.test/api/v1/user/get-user-data')],
    ['a baseURL override', () => api.get('/api/v1/user/get-user-data', { baseURL: 'https://evil.example.test' })],
    ['a login-user body', () => api.post('https://evil.example.test/api/v1/user/login-user', { username: 'a@b.test', password: 'secret' })],
    ['an exchange-handoff body', () => api.post('https://evil.example.test/api/v1/oauth/exchange-handoff', { code: 'c', flow: 'f' })],
  ]

  for (const withToken of [true, false]) {
    for (const [name, send] of foreign) {
      it(`refuses ${name} to another origin before sending (${withToken ? 'with' : 'without'} a token)`, async () => {
        enterShell()
        if (withToken) {
          setToken('tok-shell')
        }
        await expect(send()).rejects.toBeTruthy()
        expect(fetchCalls).toEqual([])
        expect(adapterCalls).toBe(0)
      })
    }
  }

  it('sends same-origin requests through fetch, refusing redirects', async () => {
    enterShell()
    setToken('tok-shell')
    await api.post(apiUrl('/api/v1/user/login-user'), { username: 'a@b.test', password: 'secret' })
    await api.post(apiUrl('/api/v1/oauth/exchange-handoff'), { code: 'c', flow: 'f' })
    await api.get(apiUrl('/api/v1/user/get-user-data'))
    expect(fetchCalls.map((c) => [new URL(c.url).pathname, c.redirect])).toEqual([
      ['/api/v1/user/login-user', 'error'],
      ['/api/v1/oauth/exchange-handoff', 'error'],
      ['/api/v1/user/get-user-data', 'error'],
    ])
    expect(fetchCalls.every((c) => new URL(c.url).origin === window.location.origin)).toBe(true)
    expect(adapterCalls).toBe(0)
  })

  it('keeps the window\'s user agent, desktop marker included, on every request', async () => {
    enterShell()
    await api.get(apiUrl('/api/v1/user/get-user-data'))
    await api.post(apiUrl('/api/v1/user/login-user'), { username: 'a@b.test', password: 'secret' })
    expect(fetchCalls.map((c) => c.userAgent)).toEqual([SHELL_UA, SHELL_UA])
  })

  it('leaves requests alone outside the desktop window', async () => {
    await api.get('https://other.example.test/api/v1/user/get-user-data')
    await api.post(apiUrl('/api/v1/user/login-user'), { username: 'a@b.test', password: 'secret' })
    expect(adapterCalls).toBe(2)
    expect(fetchCalls).toEqual([])
  })
})

describe('a retired session\'s requests', () => {
  const ok = (seen: { auth: string | null }) => ({ request }: { request: Request }) => {
    seen.auth = request.headers.get('Authorization')
    return HttpResponse.json({ success: true, message: '', data: {} })
  }

  it('retired requests ignore the current token', async () => {
    const seen = { auth: null as string | null }
    server.use(http.post('*/api/v1/ping', ok(seen)))
    setToken('new-tok')
    await api.post(apiUrl('/api/v1/ping'), {}, { retired: { token: 'old-tok', base: window.location.origin, push: false } })
    expect(seen.auth).toBe('Bearer old-tok')
  })

  it('a retired request leaves for its own base only', async () => {
    server.use(http.post('*/api/v1/ping', ok({ auth: null })))
    await expect(api.post('https://elsewhere.example.test/api/v1/ping', {}, { retired: { token: 'old', base: window.location.origin, push: false } }))
      .rejects.toSatisfy(isCancel)
    await expect(api.post(`${window.location.origin}/api/v1/ping`, {}, { retired: { token: 'old', base: window.location.origin, push: false } }))
      .resolves.toBeTruthy()
  })

  it('retired push request to another origin is cancelled', async () => {
    const seen = { auth: null as string | null }
    server.use(http.post('*/api/v1/ping', ok(seen)))
    const base = 'https://other.example.test'
    await expect(api.post(`${base}/api/v1/ping`, {}, { retired: { token: 'old', base, push: true } })).rejects.toSatisfy(isCancel)
    expect(seen.auth).toBeNull()
    await expect(api.post(`${base}/api/v1/ping`, {}, { retired: { token: 'old', base, push: false } })).resolves.toBeTruthy()
    expect(seen.auth).toBe('Bearer old')
  })

  it('a 401 on a retired request ends nothing', async () => {
    const { setRouter } = await import('@/app/routerRef')
    const navigate = vi.fn(async () => {})
    setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
    server.use(http.post('*/api/v1/ping', () =>
      HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })))
    setToken('same-tok', 'u1')
    try {
      await expect(api.post(apiUrl('/api/v1/ping'), {}, { retired: { token: 'same-tok', base: window.location.origin, push: false } })).rejects.toThrow()
      expect(getToken()).toBe('same-tok')
      expect(navigate).not.toHaveBeenCalled()
    } finally {
      setRouter(null)
    }
  })

  it('expireSession removes every stop key before the token', async () => {
    const { setRouter } = await import('@/app/routerRef')
    setRouter({ navigate: vi.fn(async () => {}) } as unknown as Parameters<typeof setRouter>[0])
    setToken('tok', 'u1')
    localStorage.setItem('econumo-app-stop:a', '{}')
    localStorage.setItem('econumo-app-stop:b', '{}')
    const order: string[] = []
    const real = Storage.prototype.removeItem
    const spy = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (this: Storage, key: string) {
      order.push(key)
      real.call(this, key)
    })
    try {
      expireSession()
    } finally {
      spy.mockRestore()
      setRouter(null)
    }
    expect(localStorage.getItem('econumo-app-stop:a')).toBeNull()
    expect(localStorage.getItem('econumo-app-stop:b')).toBeNull()
    expect(order.indexOf('econumo-app-stop:a')).toBeLessThan(order.indexOf('token'))
    expect(order.indexOf('econumo-app-stop:b')).toBeLessThan(order.indexOf('token'))
    expect(getToken()).toBeNull()
  })

  it('PushRow\'s removeChannelDevice still needs the current session', async () => {
    const { removeChannelDevice } = await import('./notification')
    const seen = { auth: null as string | null }
    server.use(http.post('*/api/v1/notification/remove-channel-device', ok(seen)))
    setToken('new-tok')
    await expect(removeChannelDevice({ token: 'old-tok' }, { provider: 'webpush', deviceId: 'd1' })).rejects.toSatisfy(isCancel)
    expect(seen.auth).toBeNull()
    await removeChannelDevice({ token: 'new-tok' }, { provider: 'webpush', deviceId: 'd1' })
    expect(seen.auth).toBe('Bearer new-tok')
  })
})
