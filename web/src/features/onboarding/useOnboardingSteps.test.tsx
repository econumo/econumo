import { renderHook, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import * as metrics from '@/lib/metrics'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { removeToken, setToken } from '@/lib/storage'
import { markOnboardingStepDone } from './onboardingProgress'
import type { NotificationsStepStatus } from './useNotificationsStep'
import { connectOptions, useOnboardingSteps } from './useOnboardingSteps'

// The notifications step's own reads are covered by useNotificationsStep.test; here only its status matters.
const notifications = vi.hoisted(() => {
  let status: NotificationsStepStatus = 'hidden'
  const listeners = new Set<() => void>()
  return {
    get: () => status,
    set: (next: NotificationsStepStatus) => {
      status = next
      listeners.forEach((l) => l())
    },
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
  }
})
vi.mock('./useNotificationsStep', async () => {
  const { useSyncExternalStore } = await import('react')
  return { useNotificationsStep: () => ({ status: useSyncExternalStore(notifications.subscribe, notifications.get) }) }
})

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'
const MAC_SAFARI = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15'
const ANDROID_FIREFOX = 'Mozilla/5.0 (Android 14; Mobile; rv:130.0) Gecko/130.0 Firefox/130.0'
const DESKTOP = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36'

// onboarding in progress with these answers ("" = none yet, stored as "started")
const userWith = (value: string) => ({
  ...fixtureUser,
  options: fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value: value || 'started' } : o)),
})

function setDevice(ua: string, standalone = false) {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(ua)
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('standalone') ? standalone : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function setup(user: unknown, extra: Record<string, unknown> = {}, cachedApps?: AppDto[], stale: [readonly unknown[], unknown][] = []) {
  server.use(...coreHandlers({ user, ...extra }))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // as restored from the persisted cache: data with no answer from this visit
  if (cachedApps !== undefined) queryClient.setQueryData(queryKeys.apps, cachedApps)
  for (const [key, data] of stale) queryClient.setQueryData(key, data, { updatedAt: 1 })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return { queryClient, ...renderHook(() => useOnboardingSteps(), { wrapper }) }
}

const keys = (steps: { key: string }[]) => steps.map((s) => s.key)

beforeEach(() => {
  notifications.set('hidden')
  localStorage.clear()
  window.econumoConfig = {}
  setDevice(DESKTOP)
})

afterEach(() => vi.restoreAllMocks())

it('gives desktop Linux Chrome the three shared steps', async () => {
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan'])
  expect(result.current.current).toBe('categories')
  expect(result.current.allResolved).toBe(false)
})

it('gives Mac Safari the shared steps and Connect', async () => {
  setDevice(MAC_SAFARI)
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'connect'])
})

it('gives a phone with push the notifications step before Connect', async () => {
  setDevice(IPHONE)
  notifications.set('shown')
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'notifications', 'connect'])
})

it('keeps a notifications step whose check failed, so its Try again stays reachable', async () => {
  setDevice(ANDROID_FIREFOX)
  notifications.set('error')
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'notifications'])
})

it('leaves the notifications step out on a phone where it is hidden', async () => {
  setDevice(IPHONE)
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'connect'])
})

it('never lists the notifications step on a desktop, whatever is stored', async () => {
  // a desktop status is always hidden; the step list checks the device itself as well
  notifications.set('shown')
  for (const stored of ['~notifications', '!notifications', 'notifications']) {
    const { result, unmount } = setup(userWith(`categories,accounts,plan,${stored}`))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan'])
    unmount()
  }
})

it('a pending hand-off keeps the desktop from being all resolved', async () => {
  const { result } = setup(userWith('categories,!accounts,plan,~notifications'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBeNull()
  expect(result.current.handoffPending).toBe(true)
  expect(result.current.allResolved).toBe(false)
})

it('on a phone, a pending hand-off is the open notifications step', async () => {
  setDevice(IPHONE, true)
  notifications.set('shown')
  const { result } = setup(userWith('~notifications'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.steps.find((s) => s.key === 'notifications')).toEqual({ key: 'notifications', state: 'open' })
  expect(result.current.handoffPending).toBe(true)
})

it('reads the notifications answers from the option', async () => {
  setDevice(IPHONE)
  notifications.set('shown')
  const { result } = setup(userWith('categories,accounts,plan,!notifications,!connect'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.steps.find((s) => s.key === 'notifications')?.state).toBe('skipped')
  expect(result.current.allResolved).toBe(true)
})

it('is not ready while the notifications status is pending, and stays ready once it settled', async () => {
  setDevice(IPHONE)
  notifications.set('pending')
  const { result } = setup(userWith('categories,accounts,plan,!connect'))
  await new Promise((r) => setTimeout(r, 50))
  expect(result.current.ready).toBe(false)
  expect(result.current.allResolved).toBe(false)
  act(() => notifications.set('shown'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBe('notifications')
  // Try again on the step reads afresh: the page must not blank out under it
  act(() => notifications.set('pending'))
  expect(result.current.ready).toBe(true)
  expect(result.current.allResolved).toBe(false)
})

it('reads an answer given to the former Apple Wallet step as the Connect answer', async () => {
  setDevice(IPHONE, true)
  const { result } = setup(userWith('import,categories,accounts,plan,!apple_wallet'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.steps.at(-1)).toEqual({ key: 'connect', state: 'skipped' })
  expect(result.current.allResolved).toBe(true)
})

it('progress saved by earlier versions: import answers and home screen keys are ignored', async () => {
  const { result } = setup(userWith('!import,home_screen,categories'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan'])
  expect(result.current.current).toBe('accounts')
})

it('a user who was on the Import step lands on the first open step', async () => {
  const { result } = setup(userWith('started'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBe('categories')
})

it('the current step is the first one still open', async () => {
  const { result } = setup(userWith('import,categories,accounts'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBe('plan')
})

it('reads a ! key as skipped', async () => {
  const { result } = setup(userWith('!categories'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.steps[0]).toEqual({ key: 'categories', state: 'skipped' })
  expect(result.current.current).toBe('accounts')
})

it('is all resolved once every visible step is done or skipped', async () => {
  const { result } = setup(userWith('import,!categories,accounts,!plan'))
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBeNull()
  expect(result.current.allResolved).toBe(true)
})

it('marks Connect done once an import source exists', async () => {
  setDevice(IPHONE)
  const { result } = setup(userWith(''), { importSources: [{ id: 's1', provider: 'apple-wallet', name: 'Wallet', cards: [] }] })
  await waitFor(() => expect(result.current.steps.find((s) => s.key === 'connect')?.state).toBe('done'))
})

it('answering the notifications step only fires its metric: its own routes wrote it', async () => {
  setDevice(IPHONE)
  notifications.set('shown')
  const track = vi.spyOn(metrics, 'trackEvent')
  const posts: unknown[] = []
  server.use(http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
    posts.push(await request.json())
    return HttpResponse.json({ success: true, message: '', data: { user: userWith('') } })
  }))
  const { result } = setup(userWith(''))
  await waitFor(() => expect(result.current.ready).toBe(true))
  await act(() => result.current.skip('notifications'))
  await act(() => result.current.markDone('notifications'))
  expect(posts).toEqual([])
  expect(track).toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_SKIP, { step: 'notifications' })
  expect(track).toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_DONE, { step: 'notifications' })
})

// The server's copy of the option: get-user-data reads it, a POST replaces it
// (after an optional delay, so a user fetch can answer first).
function serveOption(initial: string, postDelayMs = 0) {
  const state = { stored: initial, posts: [] as unknown[] }
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: userWith(state.stored) } })),
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const body = (await request.json()) as { value: string }
      state.posts.push(body)
      await new Promise((r) => setTimeout(r, postDelayMs))
      state.stored = body.value
      return HttpResponse.json({ success: true, message: '', data: { user: userWith(body.value) } })
    }),
  )
  return state
}

it('markDone writes the option and fires the done metric; a revisited skip turns into done', async () => {
  const track = vi.spyOn(metrics, 'trackEvent')
  const { result } = setup(userWith('!plan'))
  const state = serveOption('!plan')
  await waitFor(() => expect(result.current.ready).toBe(true))
  await act(() => result.current.markDone('plan'))
  expect(state.posts).toEqual([{ value: 'plan' }])
  expect(result.current.steps.find((s) => s.key === 'plan')).toEqual({ key: 'plan', state: 'done' })
  expect(track).toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_DONE, { step: 'plan' })
})

it('skip on a revisited done step keeps it done and writes nothing', async () => {
  const track = vi.spyOn(metrics, 'trackEvent')
  const { result } = setup(userWith('categories'))
  const state = serveOption('categories')
  await waitFor(() => expect(result.current.ready).toBe(true))
  await act(() => result.current.skip('categories'))
  expect(state.posts).toEqual([])
  expect(result.current.steps[0]).toEqual({ key: 'categories', state: 'done' })
  expect(track).not.toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_SKIP, expect.anything())
})

it('a registered user ("started") is in the flow and has the answer written into the onboarding option', async () => {
  const registered = userWith('')
  const posts: unknown[] = []
  let stored = registered
  const { result } = setup(registered)
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: stored } })),
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const body = (await request.json()) as { value: string }
      posts.push(body)
      stored = userWith(body.value)
      return HttpResponse.json({ success: true, message: '', data: { user: stored } })
    }),
  )
  await waitFor(() => expect(result.current.ready).toBe(true))
  expect(result.current.current).toBe('categories')
  await act(() => result.current.skip('categories'))
  expect(posts).toEqual([{ value: '!categories' }])
  await waitFor(() => expect(result.current.steps[0]).toEqual({ key: 'categories', state: 'skipped' }))
})

it('a completed onboarding writes nothing', async () => {
  const posts: unknown[] = []
  server.use(http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
    posts.push(await request.json())
    return HttpResponse.json({ success: true, message: '', data: { user: fixtureUser } })
  }))
  const { result } = setup(fixtureUser)
  await waitFor(() => expect(result.current.ready).toBe(true))
  await act(() => result.current.skip('categories'))
  expect(posts).toEqual([])
})

it('two quick skips keep both', async () => {
  const { result } = setup(userWith(''))
  const state = serveOption('')
  await waitFor(() => expect(result.current.ready).toBe(true))
  act(() => {
    void result.current.skip('plan')
    void result.current.skip('categories')
  })
  await waitFor(() => expect(state.posts).toEqual([{ value: '!plan' }, { value: '!plan,!categories' }]))
  await waitFor(() => expect(state.stored).toBe('!plan,!categories'))
  await new Promise((r) => setTimeout(r, 50))
  expect(result.current.steps.filter((s) => s.state === 'skipped').map((s) => s.key)).toEqual(['categories', 'plan'])
})

it('a user fetch answering before the write lands does not bring the step back', async () => {
  const { result, queryClient } = setup(userWith(''))
  const state = serveOption('', 100)
  await waitFor(() => expect(result.current.ready).toBe(true))
  act(() => {
    markOnboardingStepDone(queryClient, 'plan')
    // what the CSV import does right after: refetch everything, the user included
    void queryClient.invalidateQueries()
  })
  const plan = () => result.current.steps.find((s) => s.key === 'plan')?.state
  await waitFor(() => expect(state.stored).toBe('plan'))
  await waitFor(() => expect(plan()).toBe('done'))
  await new Promise((r) => setTimeout(r, 100))
  expect(plan()).toBe('done')
  expect(state.posts).toEqual([{ value: 'plan' }])
})

it('answering a step already in that state fires no metric and writes nothing', async () => {
  const track = vi.spyOn(metrics, 'trackEvent')
  const { result } = setup(userWith('categories,!plan'))
  const state = serveOption('categories,!plan')
  await waitFor(() => expect(result.current.ready).toBe(true))
  await act(() => result.current.markDone('categories'))
  await act(() => result.current.skip('plan'))
  expect(state.posts).toEqual([])
  expect(track).not.toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_DONE, expect.anything())
  expect(track).not.toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_STEP_SKIP, expect.anything())
})

it('is ready as soon as the import source list fails, without waiting for retries', async () => {
  server.use(...coreHandlers({ user: userWith('') }))
  server.use(http.get('*/api/v1/import/get-source-list', () => HttpResponse.json({ success: false, message: 'Not found', code: 404, errors: {} }, { status: 404 })))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 3 } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useOnboardingSteps(), { wrapper })
  // the first retry alone would wait a second
  await waitFor(() => expect(result.current.ready).toBe(true), { timeout: 800 })
  expect(result.current.current).toBe('categories')
})

it('leaves apple_wallet out of connectOptions when Wallet is off', () => {
  setDevice(MAC_SAFARI)
  window.econumoConfig = {}
  expect(connectOptions(false)).toEqual(['apple_wallet'])
  window.econumoConfig = { IMPORT_APPLE_WALLET: false }
  expect(connectOptions(false)).toEqual([])
})

it('connectOptions includes mcp in desktop mode with no MCP_URL', () => {
  window.econumoConfig = { APP_MODE: 'desktop', IMPORT_APPLE_WALLET: false }
  expect(connectOptions(false)).toEqual(['mcp'])
})

describe('the banks of the Connect step', () => {
  const secure = (value: boolean) => Object.defineProperty(window, 'isSecureContext', { value, configurable: true })
  const service = { provider: 'ebridge:hub:lake', name: 'Lakeside Bank', via: '', logo: '', needsNewerVersion: false, signupUrl: '' }
  beforeEach(() => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    setDevice(DESKTOP)
    secure(true)
  })
  afterEach(() => secure(false))
  const keys = async (extra: Record<string, unknown>) => {
    const { result } = setup(userWith('categories,accounts,plan'), extra)
    await waitFor(() => expect(result.current.ready).toBe(true))
    return result.current.steps.map((s) => s.key)
  }

  it('list the step on a computer when a bridge offers some', async () => {
    expect(await keys({ bankSearch: { items: [service], links: [] } })).toContain('connect')
    expect(await keys({ importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] })).toContain('connect')
  })

  it('do not without a bridge, on an insecure page, or while Econumo is too old for them', async () => {
    expect(await keys({})).not.toContain('connect')
    expect(await keys({ bankSearch: { items: [{ ...service, needsNewerVersion: true }], links: [] } })).not.toContain('connect')
    secure(false)
    expect(await keys({ bankSearch: { items: [service], links: [] } })).not.toContain('connect')
  })

  it.each([
    ['added', [], [service], true],
    ['removed', [service], [], false],
  ])('follow this visit\'s list, not a stale restored one: a bridge %s since', async (_, was, now, listed) => {
    const { result, queryClient } = setup(userWith('categories,accounts,plan'), {}, undefined, [[queryKeys.bridgeServices, { items: was, links: [] }]])
    // the last answer to arrive
    server.use(http.get('*/api/v1/import/search-bank-list', async () => {
      await delay(300)
      return HttpResponse.json({ success: true, message: '', data: { items: now, links: [] } })
    }))
    await waitFor(() => expect(result.current.ready).toBe(true))
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.bridgeServices)).toEqual({ items: now, links: [] }))
    expect(result.current.steps.some((s) => s.key === 'connect')).toBe(listed)
  })
})

describe('the Apps step', () => {
  const app = (id: string, over: Partial<AppDto> = {}): AppDto => ({
    id, name: `App ${id}`, description: '', logo: '', icon: 'apps', origin: `https://${id}.test`, page: '/', website: '',
    permissions: ['read'], granted: [], launcherText: '', isGlobal: true, isInstalled: false, isApproved: false, approvedByOperator: false,
    notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: '', ...over,
  })
  let listCalls = 0
  const serveApps = (apps: AppDto[] | 'error') => {
    listCalls = 0
    server.use(http.get('*/api/v1/apps/get-app-list', () => {
      listCalls++
      return apps === 'error'
        ? HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
        : HttpResponse.json({ success: true, message: '', data: apps })
    }))
  }
  const appsOn = () => {
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp', IMPORT_APPLE_WALLET: false }
    setToken('t1', fixtureUser.id)
  }
  afterEach(() => removeToken())

  it('is listed after Budget & plan when an official app is not installed', async () => {
    appsOn()
    serveApps([app('a'), app('b', { isInstalled: true })])
    const { result } = setup(userWith('categories,accounts,plan'))
    await waitFor(() => expect(result.current.ready).toBe(true))
    await waitFor(() => expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'apps', 'connect']))
    expect(result.current.current).toBe('apps')
  })

  it.each([
    ['installed, by the user or the operator', [app('a', { isInstalled: true })]],
    ['not for this server', [app('a', { notForServer: true })]],
    ['installed by address', [app('a', { isGlobal: false, isInstalled: false })]],
    ['none at all', []],
  ])('is left out when every official app is %s', async (_label, apps) => {
    appsOn()
    serveApps(apps)
    const { result } = setup(userWith(''))
    await waitFor(() => expect(listCalls).toBe(1))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan', 'connect'])
  })

  it('waits for this visit\'s list over a stale restored one', async () => {
    appsOn()
    // the fresh list lands after everything else the page waits for
    server.use(http.get('*/api/v1/apps/get-app-list', async () => {
      await delay(300)
      return HttpResponse.json({ success: true, message: '', data: [app('a')] })
    }))
    const { result } = setup(userWith('categories,accounts,plan'), {}, [])
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).toContain('apps')
  })

  it('never asks for the list with apps off on the server', async () => {
    serveApps([app('a')])
    setToken('t1', fixtureUser.id)
    const { result } = setup(userWith(''))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).toEqual(['categories', 'accounts', 'plan'])
    expect(listCalls).toBe(0)
  })

  it('is ready without the step when the list fails', async () => {
    appsOn()
    serveApps('error')
    const { result } = setup(userWith(''))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).not.toContain('apps')
  })

  it('stays listed once the last offered app is installed', async () => {
    appsOn()
    serveApps([app('a')])
    const { result, queryClient } = setup(userWith(''))
    await waitFor(() => expect(keys(result.current.steps)).toContain('apps'))
    act(() => queryClient.setQueryData(queryKeys.apps, [app('a', { isInstalled: true })]))
    expect(keys(result.current.steps)).toContain('apps')
  })

  it('does not push the step in when the list loads after the page is ready', async () => {
    appsOn()
    serveApps('error')
    const { result, queryClient } = setup(userWith(''))
    await waitFor(() => expect(result.current.ready).toBe(true))
    act(() => queryClient.setQueryData(queryKeys.apps, [app('a')]))
    expect(keys(result.current.steps)).not.toContain('apps')
  })

  it('stays ready while a later list request waits for its answer', async () => {
    appsOn()
    serveApps('error')
    const { result, queryClient } = setup(userWith(''))
    await waitFor(() => expect(result.current.ready).toBe(true))
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.apps)).toMatchObject({ status: 'error', fetchStatus: 'idle' }), { timeout: 10_000 })
    // the next poll, or one held back for the recovery schedule: the failure count starts over
    server.use(http.get('*/api/v1/apps/get-app-list', () => delay('infinite')))
    act(() => void queryClient.refetchQueries({ queryKey: queryKeys.apps }))
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.apps)).toMatchObject({ fetchStatus: 'fetching', fetchFailureCount: 0 }))
    expect(result.current.ready).toBe(true)
  }, 15_000)

  it('leaves an answered step out with apps off on the server', async () => {
    setToken('t1', fixtureUser.id)
    const { result } = setup(userWith('categories,!apps'))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).not.toContain('apps')
  })

  it('leaves an answered step out when the list fails', async () => {
    appsOn()
    serveApps('error')
    const { result } = setup(userWith('categories,!apps'))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(keys(result.current.steps)).not.toContain('apps')
  })

  it('keeps an answered step listed with its answer', async () => {
    appsOn()
    serveApps([])
    const { result } = setup(userWith('categories,!apps'))
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(result.current.steps.find((s) => s.key === 'apps')).toEqual({ key: 'apps', state: 'skipped' })
  })
})
