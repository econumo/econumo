import { render, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { navigateTo } from '@/app/routerRef'
import i18n from '@/app/i18n'
import { IDBFactory } from 'fake-indexeddb'
import { resetDbForTests } from '@/lib/db'
import { resetTransactionStoreForTests } from '@/lib/transactionStore'
import { addChange } from '@/features/pendingWrites/queue'
import { loadPendingWrites, mutate, resetPendingWritesForTests } from '@/features/pendingWrites/store'
import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_CONFIG_KEY } from '@/features/appLock/keys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { installFakeShell } from '@/test/fakeDesktopShell'
import { queryClient } from '@/app/queryClient'
import { readStop } from '@/features/apps/appKeys'
import { setLauncherOverride, useLauncherOverrides } from '@/features/apps/launcherStore'
import { LogoutPage } from './LogoutPage'
import { LoginPage } from './LoginPage'
import { signOutPush, signOutPushLocal } from '@/features/notifications/push/operations'
import { writePushState } from '@/features/notifications/push/store'

// Tracks real call order (not just "was called") so a refactor that moves
// resetAnalyticsIdentity relative to the logout event or the token removal
// fails these tests, even though each function still behaves normally.
const order: string[] = []

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return {
    ...actual,
    trackEvent: vi.fn((...args: Parameters<typeof actual.trackEvent>) => {
      order.push('trackEvent')
      return actual.trackEvent(...args)
    }),
  }
})

vi.mock('@/lib/analytics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/analytics')>()
  return {
    ...actual,
    resetAnalyticsIdentity: vi.fn((opts?: Parameters<typeof actual.resetAnalyticsIdentity>[0]) => {
      order.push('resetAnalyticsIdentity')
      return actual.resetAnalyticsIdentity(opts)
    }),
  }
})

vi.mock('@/lib/storage', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/storage')>()
  return {
    ...actual,
    removeToken: vi.fn(() => {
      order.push('removeToken')
      return actual.removeToken()
    }),
  }
})

vi.mock('@/app/routerRef', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/app/routerRef')>()
  return {
    ...actual,
    navigateTo: vi.fn(actual.navigateTo),
  }
})

vi.mock('@/features/notifications/push/operations', () => ({
  signOutPush: vi.fn(async () => ['h1']),
  signOutPushLocal: vi.fn(async () => {}),
}))

const assign = vi.fn()

function renderPage(state?: unknown) {
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  const router = createMemoryRouter([{ path: '/logout', element: <LogoutPage /> }], { initialEntries: [{ pathname: '/logout', state }] })
  return render(<RouterProvider router={router} />)
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  order.length = 0
  assign.mockClear()
  vi.mocked(navigateTo).mockClear()
})

it('cleans push up before logout with the captured user and token, and again after the local sign-out', async () => {
  const calls: string[] = []
  vi.mocked(signOutPush).mockImplementation(async (retired) => {
    calls.push(['signOutPush', retired.userId, retired.token, localStorage.getItem('token')].join(':'))
    return ['h1']
  })
  vi.mocked(signOutPushLocal).mockImplementation(async (userId, hashes, stillValid) => {
    calls.push(['local', userId, hashes.join(), localStorage.getItem('token'), stillValid()].join(':'))
  })
  server.use(http.post('*/api/v1/user/logout-user', () => {
    calls.push('logout')
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  setToken('tok', 'u1')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(calls).toEqual(['signOutPush:u1:tok:', 'logout', 'local:u1:h1::true'])
})

it('a dead session: a 401 on the push removal does not hijack the sign-out', async () => {
  const actual = await vi.importActual<typeof import('@/features/notifications/push/operations')>('@/features/notifications/push/operations')
  vi.mocked(signOutPush).mockImplementationOnce((retired) => actual.signOutPush(retired))
  const removes: string[] = []
  const dead = () => HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
  server.use(
    http.post('*/api/v1/notification/remove-channel-device', async ({ request }) => {
      removes.push(((await request.json()) as { deviceId: string }).deviceId)
      return dead()
    }),
    http.post('*/api/v1/user/logout-user', dead),
  )
  setToken('tok', 'u1')
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h1' } })
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(removes).toEqual(['d1'])
  expect(navigateTo).not.toHaveBeenCalled()
  expect(order).toEqual(['removeToken', 'trackEvent', 'resetAnalyticsIdentity'])
  expect(localStorage.getItem('token')).toBeNull()
})

it('still logs out when the push cleanup never answers', async () => {
  const actual = await vi.importActual<typeof import('@/features/notifications/push/operations')>('@/features/notifications/push/operations')
  vi.mocked(signOutPush).mockImplementationOnce((retired) => actual.signOutPush(retired, 50))
  vi.mocked(signOutPushLocal).mockImplementationOnce(() => new Promise(() => {}))
  server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
  setToken('tok', 'u1')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'), { timeout: 4000 })
  expect(localStorage.getItem('token')).toBeNull()
})

it('calls logout, purges the token and redirects to /login', async () => {
  let called = false
  server.use(
    http.post('*/api/v1/user/logout-user', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  setToken('tok')
  localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(called).toBe(true)
  expect(localStorage.getItem('token')).toBeNull()
  expect(localStorage.getItem('econumo.query-cache')).toBeNull()
  // The session is retired first; the logout event is tracked for it at once,
  // under the outgoing identity, and only then is the identity reset.
  expect(order).toEqual(['removeToken', 'trackEvent', 'resetAnalyticsIdentity'])
})

it('ends the apps session: the apps queries and launcher overrides are gone', async () => {
  server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
  setToken('tok')
  queryClient.setQueryData(['apps'], [{ id: 'a1' }])
  setLauncherOverride('a1', '3 new', readStop('a1')?.id ?? null)
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
})

it('still redirects to /login when IndexedDB never answers', async () => {
  globalThis.indexedDB = { open: () => ({}) } as unknown as IDBFactory
  resetDbForTests()
  resetTransactionStoreForTests()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  try {
    server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
    setToken('tok')
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'), { timeout: 4000 })
  } finally {
    vi.restoreAllMocks()
    globalThis.indexedDB = new IDBFactory()
    resetDbForTests()
    resetTransactionStoreForTests()
  }
})

describe('the queue of unsent changes', () => {
  const queueOne = async () => {
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }))
    server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
    setToken('tok', 'u1')
  }
  const stored = async () => {
    resetPendingWritesForTests()
    return loadPendingWrites('u1')
  }

  it('is cleared by a sign-out', async () => {
    await queueOne()
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(await stored()).toEqual([])
  })

  it('stays for the same user to sign back in when the sign-out asks to keep it', async () => {
    await queueOne()
    renderPage({ keepPendingWrites: true })
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(localStorage.getItem('token')).toBeNull()
    expect(await stored()).toHaveLength(1)
  })

  it('stays when the session is already gone too', async () => {
    await queueOne()
    localStorage.removeItem('token')
    renderPage({ keepPendingWrites: true })
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(await stored()).toHaveLength(1)
  })
})

it('navigates to the IdP end-session url when logout returns one', async () => {
  localStorage.setItem('token', 'eco_ses_x')
  server.use(http.post('*/api/v1/user/logout-user', () =>
    HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: 'https://idp/end?x=1', provider: 'oidc' } })))
  renderPage()
  await waitFor(() => expect(assign).toHaveBeenCalledWith('https://idp/end?x=1'))
  expect(localStorage.getItem('token')).toBeNull()
})

describe('in the desktop window', () => {
  let shell: ReturnType<typeof installFakeShell>
  afterEach(() => {
    shell.uninstall()
    sessionStorage.clear()
    vi.restoreAllMocks()
  })

  it('opens the end-session url in the system browser, then lands on /login', async () => {
    shell = installFakeShell()
    localStorage.setItem('token', 'eco_ses_x')
    server.use(http.post('*/api/v1/user/logout-user', () =>
      HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: 'https://idp/end?x=1', provider: 'oidc' } })))
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(shell.opened()).toEqual(['https://idp/end?x=1'])
    expect(assign).not.toHaveBeenCalledWith('https://idp/end?x=1')
    expect(localStorage.getItem('token')).toBeNull()
    expect(sessionStorage.getItem('desktopLogoutUrl')).toBeNull()
  })

  it('lands on /login when the shell does not answer the open within 5 s', async () => {
    shell = installFakeShell({ open: 'silent' })
    localStorage.setItem('token', 'eco_ses_x')
    server.use(http.post('*/api/v1/user/logout-user', () =>
      HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: 'https://idp/end', provider: 'oidc' } })))
    renderPage()
    await vi.waitFor(() => expect(shell.opened()).toEqual(['https://idp/end']))
    expect(assign).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'), { timeout: 8000 })
    expect(sessionStorage.getItem('desktopLogoutUrl')).toBe('https://idp/end')
  }, 15000)

  it('a refused same-origin end-session open still lands on /login, which offers the link', async () => {
    shell = installFakeShell({ open: false })
    localStorage.setItem('token', 'eco_ses_x')
    server.use(
      http.post('*/api/v1/user/logout-user', () =>
        HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: '/oidc/end-session?state=1', provider: 'oidc' } })),
      http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
    )
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    const endSession = new URL('/oidc/end-session?state=1', window.location.href).href
    expect(shell.opened()).toEqual([endSession])

    window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
    const login = createMemoryRouter([{ path: '/login', element: <LoginPage /> }], { initialEntries: ['/login'] })
    const { findByRole } = render(
      <QueryClientProvider client={new QueryClient()}>
        <RouterProvider router={login} />
      </QueryClientProvider>,
    )
    expect(await findByRole('link', { name: endSession })).toHaveAttribute('href', endSession)
  })
})

it('redirects to /login for a provider session without an end-session url', async () => {
  localStorage.setItem('token', 'eco_ses_x')
  server.use(
    http.post('*/api/v1/user/logout-user', () =>
      HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: '', provider: 'google' } })),
  )
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(localStorage.getItem('token')).toBeNull()
})

// Google and Apple publish no end_session_endpoint, so no url comes back and
// there is nothing to tell the user about: the local logout is the whole exit.
it('renders nothing and does not fetch the provider list', async () => {
  localStorage.setItem('token', 'eco_ses_x')
  let providerListCalled = false
  server.use(
    http.post('*/api/v1/user/logout-user', () =>
      HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: '', provider: 'google' } })),
    http.get('*/api/v1/oauth/get-provider-list', () => {
      providerListCalled = true
      return HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })
    }),
  )
  const { container } = renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  expect(providerListCalled).toBe(false)
  expect(container).toBeEmptyDOMElement()
})

// A language switch must not re-run the effect and issue a second logout.
it('a language change does not re-run the effect', async () => {
  localStorage.setItem('token', 'eco_ses_x')
  let logoutCalls = 0
  server.use(
    http.post('*/api/v1/user/logout-user', () => {
      logoutCalls += 1
      return HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: '', provider: 'google' } })
    }),
  )
  renderPage()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  await i18n.changeLanguage('de')
  await i18n.changeLanguage('en')
  expect(logoutCalls).toBe(1)
})

describe('the app lock', () => {
  const configure = () => {
    server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
    setToken('tok', 'u1')
    localStorage.setItem(APP_LOCK_CONFIG_KEY, '{"v":1}')
    localStorage.setItem(APP_LOCK_ATTEMPTS_KEY, '{"failedAttempts":3,"lockedUntil":null}')
  }

  it('is removed by a sign-out, after the token', async () => {
    configure()
    const removeItem = vi.spyOn(Storage.prototype, 'removeItem')
    try {
      renderPage()
      await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
      expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
      expect(localStorage.getItem(APP_LOCK_ATTEMPTS_KEY)).toBeNull()
      const keys = removeItem.mock.calls.map(([key]) => key)
      expect(keys.indexOf('token')).toBeLessThan(keys.indexOf(APP_LOCK_CONFIG_KEY))
    } finally {
      removeItem.mockRestore()
    }
  })

  it('is removed when the session is already gone', async () => {
    configure()
    localStorage.removeItem('token')
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
  })

  it('stays when the same user signs back in after setting a password', async () => {
    configure()
    renderPage({ keepPendingWrites: true })
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBe('{"v":1}')
  })

  it('is removed by Forgot PIN and the attempts limit, which keep the queue', async () => {
    configure()
    renderPage({ keepPendingWrites: true, resetAppLock: true })
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(localStorage.getItem(APP_LOCK_ATTEMPTS_KEY)).toBeNull()
  })
})

describe('switching profile in the desktop app', () => {
  beforeEach(() => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    sessionStorage.setItem('econumo.desktopKey', 'key-1')
    vi.mocked(trackEvent).mockClear()
    server.use(http.post('*/api/v1/user/logout-user', () => HttpResponse.json({ success: true, message: '', data: {} })))
    setToken('tok', 'u1')
  })

  afterEach(() => {
    sessionStorage.clear()
  })

  it('signs out, counts a log out and lands on the profile chooser', async () => {
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/profiles'))
    expect(localStorage.getItem('token')).toBeNull()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_LOGOUT, undefined, { asSession: expect.objectContaining({ token: 'tok' }) })
    expect(order).toEqual(['removeToken', 'trackEvent', 'resetAnalyticsIdentity'])
  })

  it('a window without the desktop key goes to the sign-in page', async () => {
    sessionStorage.clear()
    renderPage()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  })
})

describe('every step hanging (push, logout, local push, desktop hand-off)', () => {
  afterEach(() => {
    vi.useRealTimers()
    sessionStorage.clear()
  })

  it('still ends within 10 s of retirement', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    vi.mocked(signOutPush).mockImplementationOnce(() => new Promise(() => {}))
    vi.mocked(signOutPushLocal).mockImplementationOnce(() => new Promise(() => {}))
    server.use(http.post('*/api/v1/user/logout-user', () => new Promise<Response>(() => {})))
    setToken('tok', 'u1')
    renderPage()
    await vi.advanceTimersByTimeAsync(7_000)
    expect(assign).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3_000)
    expect(assign).toHaveBeenCalledWith('/login')
  })

  it('with a desktop hand-off that never answers, still ends within 10 s of retirement', async () => {
    const shell = installFakeShell({ open: 'silent' })
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    try {
      vi.mocked(signOutPush).mockImplementationOnce(() => new Promise(() => {}))
      vi.mocked(signOutPushLocal).mockImplementationOnce(() => new Promise(() => {}))
      server.use(http.post('*/api/v1/user/logout-user', () =>
        HttpResponse.json({ success: true, message: '', data: { result: 'test', logoutUrl: 'https://idp/end', provider: 'oidc' } })))
      setToken('tok', 'u1')
      renderPage()
      await vi.advanceTimersByTimeAsync(10_000)
      expect(assign).toHaveBeenCalledWith('/login')
    } finally {
      shell.uninstall()
    }
  })
})
