import { act, cleanup, render, renderHook, screen, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { IDBFactory } from 'fake-indexeddb'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { useLockStore } from '@/features/appLock/lockStore'
import { appsIssuer } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
import { server } from '@/test/msw'
import { answerResetPage, holdSavedStore, resetPageFrames } from '@/test/savedRows'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { AppPage } from './AppPage'
import { appListOptions } from './appListQuery'
import { authorityEpoch, authorityOf, ensureAppKeys, readStop, removeStop, resetAppKeysForTests } from './appKeys'
import { resetAuthorityForTests } from './authority'
import { oweReset, resetCodeResetForTests } from './codeReset'
import { LIST_ATTEMPT_TIMEOUT_MS, OFFLINE_LIST_WAIT_MS } from './connectivity'
import { entryOf, OFFLINE_CONFIRM_MAX_MS } from './savedEligibility'
import { putRecord, readRecord, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { SAVE_INTERVAL_MS } from './savedWriter'
import { ensureSessionHash, sessionHashNow } from './sessionHash'
import { useOfflineRecord } from './useOfflineRecord'

vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: 'light' }) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
const C1 = 'a'.repeat(43)
const LIST = '*/api/v1/apps/get-app-list'

const app: AppDto = {
  id: ID, name: 'Checklists', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
  website: '', permissions: ['read', 'write'], granted: ['write', 'read'], launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false,
  notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: true, deletesData: false, approval: 'appr-1',
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const fail500 = () => HttpResponse.json({ success: false, message: 'x', code: 500, errors: {} }, { status: 500 })

interface ListCall {
  at: number
  abortedAt: number | null
}

let calls: ListCall[] = []
let answer: () => Response | Promise<Response> = () => HttpResponse.error()

// A server that hangs honours the abort, as a real connection does.
function hang(request: Request, call: ListCall): Promise<Response> {
  return new Promise((resolve) => {
    request.signal.addEventListener('abort', () => {
      call.abortedAt = Date.now()
      resolve(HttpResponse.error())
    })
  })
}

const gateway = (status: number) => new HttpResponse('<html><body>' + status + ' from the proxy</body></html>',{ status, headers: { 'Content-Type': 'text/html' } })
const html200 = () => HttpResponse.html('<html><body>Sign in to the Wi-Fi</body></html>')
const foreign200 = () => HttpResponse.json({ status: 'ok' })

type ListReply = 'hang' | 'error' | '500' | '502' | '503' | '504' | 'html' | 'foreign' | 'ids' | 'partial' | 'badPermissions' | AppDto[]

function reply(next: Exclude<ListReply, 'hang'>): Response {
  switch (next) {
    case 'error':
      return HttpResponse.error()
    case '500':
      return fail500()
    case '502':
    case '503':
    case '504':
      return gateway(Number(next))
    case 'html':
      return html200()
    case 'foreign':
      return foreign200()
    case 'ids':
      return ok([{ id: ID }])
    case 'partial': {
      const { granted: _granted, ...rest } = app
      return ok([rest])
    }
    case 'badPermissions':
      return ok([{ ...app, permissions: 'read' }])
    default:
      return ok(next)
  }
}

function serveList(next: ListReply): void {
  answer = () => reply(next as Exclude<ListReply, 'hang'>)
  server.use(http.get(LIST, ({ request }) => {
    const call: ListCall = { at: Date.now(), abortedAt: null }
    calls.push(call)
    return next === 'hang' ? hang(request, call) : answer()
  }))
}

async function seedRecord(over: Partial<SavedRecord> = {}): Promise<SavedRecord> {
  const keys = await ensureAppKeys(ID, authorityOf(entryOf(app)), { token: 't1', epoch: authorityEpoch(ID) })
  if (typeof keys === 'string') {
    throw new Error(keys)
  }
  const now = Date.now()
  const r: SavedRecord = {
    userId: 'u1', issuer: appsIssuer(), appId: ID, origin: app.origin, approval: 'appr-1', permissions: ['read', 'write'], granted: ['read', 'write'],
    offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
    launcher: { name: app.name, icon: app.icon, origin: app.origin, page: app.page, isGlobal: true, notForServer: false, logo: '' },
    data: 'lists', savedAt: now - 5 * 60_000, confirmedAt: now - 5 * 60_000, suspect: false, ...over,
  }
  expect(await putRecord(r, () => true)).toBe('stored')
  return r
}

function makeClient(cached?: AppDto[]): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
  client.setQueryData(['user'], { id: 'u1', options: [{ name: 'onboarding', value: 'completed' }] })
  if (cached !== undefined) {
    client.setQueryData(queryKeys.apps, cached)
  }
  return client
}

function renderPage(client = makeClient()) {
  const router = createMemoryRouter([{ path: '/apps/:appId', element: <AppPage /> }, { path: '*', element: <div>ELSEWHERE</div> }], {
    initialEntries: [`/apps/${ID}`],
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { client, router }
}

const RESET_SRC = 'https://app.test/.well-known/econumo-reset.html'

function frameEl(): HTMLIFrameElement | null {
  return document.querySelector<HTMLIFrameElement>(`iframe:not([src="${RESET_SRC}"])`)
}

// Each list request waits for its own answer.
function holdList(): Array<(r: Response) => void> {
  const held: Array<(r: Response) => void> = []
  server.use(http.get(LIST, () => {
    calls.push({ at: Date.now(), abortedAt: null })
    return new Promise<Response>((resolve) => held.push(resolve))
  }))
  return held
}

async function answerHeld(held: Array<(r: Response) => void>, r: Response): Promise<void> {
  await act(async () => {
    held.at(-1)!(r)
  })
}

async function findFrame(timeout = 1000): Promise<HTMLIFrameElement> {
  return waitFor(() => {
    const f = frameEl()
    expect(f).not.toBeNull()
    return f!
  }, { timeout })
}

function initOf(post: ReturnType<typeof spy>): { type: string; online?: boolean; saved?: unknown } {
  return post.mock.calls.map((c) => c[0] as { type: string; online?: boolean; saved?: unknown }).find((m) => m.type === 'init')!
}

function fromFrame(data: object, iframe: HTMLIFrameElement): void {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, ...data }, origin: 'https://app.test', source: iframe.contentWindow }))
  })
}

function spy(iframe: HTMLIFrameElement) {
  return vi.spyOn(iframe.contentWindow!, 'postMessage').mockImplementation(() => {})
}

function types(post: ReturnType<typeof spy>): string[] {
  return post.mock.calls.map((c) => (c[0] as { type: string }).type)
}

// The app script repeats ready until init; one sent before the frame is bound is dropped.
async function readyUntilInit(iframe: HTMLIFrameElement, post: ReturnType<typeof spy>): Promise<void> {
  await waitFor(() => {
    if (!types(post).includes('init')) {
      fromFrame({ type: 'ready' }, iframe)
    }
    expect(types(post)).toContain('init')
  }, { timeout: 3000 })
}

const line = () => screen.queryByTestId('offline-saved-line')

async function advance(ms: number): Promise<void> {
  for (let left = ms; left > 0; left -= Math.min(left, 500)) {
    await act(() => vi.advanceTimersByTimeAsync(Math.min(left, 500)))
  }
}

beforeEach(async () => {
  localStorage.clear()
  sessionStorage.clear()
  calls = []
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  globalThis.indexedDB = new IDBFactory()
  await resetSavedStoreForTests()
  resetAppKeysForTests()
  resetAuthorityForTests()
  installLocks(fakeLocks())
  setToken('t1', 'u1')
  await ensureSessionHash()
  onlineManager.setOnline(true)
  vi.mocked(trackEvent).mockClear()
  server.use(http.post('*/api/v1/apps/issue-app-code', () => ok({ code: 'k', approval: 'appr-1' })))
})

afterEach(() => {
  cleanup()
  resetPageFrames('https://app.test').forEach((f) => f.remove())
  resetCodeResetForTests()
  vi.useRealTimers()
  useLockStore.setState({ locked: false })
  onlineManager.setOnline(true)
  removeLocks()
  removeToken()
})

describe('a server that hangs with the browser online', () => {
  test.each([
    ['no cached list', undefined],
    ['a cached list', [app]],
  ])('opens from the record at once, the line after 4 s; the request is aborted at 15 s, never earlier, and the next one starts at the first recovery point after the abort (%s)', async (_name, cached) => {
    const r = await seedRecord()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    serveList('hang')
    const t0 = Date.now()
    renderPage(makeClient(cached))
    await waitFor(() => expect(calls).toHaveLength(1))
    const iframe = await findFrame()
    expect(Date.now() - t0).toBeLessThan(OFFLINE_LIST_WAIT_MS - 500)
    expect(iframe.getAttribute('src')).toBe('https://app.test/embed')
    expect(line()).toBeNull()
    expect(screen.queryByRole('status')).toBeNull()
    const post = spy(iframe)
    await readyUntilInit(iframe, post)
    expect(initOf(post)).toMatchObject({ online: false, saved: { data: 'lists', savedAt: new Date(r.savedAt).toISOString() } })
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }, 'https://app.test')
    expect(line()).toBeNull()
    await advance(OFFLINE_LIST_WAIT_MS - (Date.now() - t0) + 500)
    await waitFor(() => expect(line()).not.toBeNull())
    expect(frameEl()).toBe(iframe)
    expect(screen.queryByText("Your apps couldn't be loaded.")).toBeNull()
    // still the first request: the recovery point at 9 s joins it
    await advance(LIST_ATTEMPT_TIMEOUT_MS - OFFLINE_LIST_WAIT_MS - 1500)
    expect(calls).toHaveLength(1)
    expect(calls[0].abortedAt).toBeNull()
    await advance(1500)
    await waitFor(() => expect(calls[0].abortedAt).not.toBeNull())
    expect(calls[0].abortedAt! - calls[0].at).toBeGreaterThanOrEqual(LIST_ATTEMPT_TIMEOUT_MS)
    // the next recovery point after the abort: 4 + 5 + 10 s
    await advance(19_000 - (Date.now() - t0) - 500)
    expect(calls).toHaveLength(1)
    await advance(1500)
    await waitFor(() => expect(calls).toHaveLength(2))
    expect(calls[1].at - t0).toBeGreaterThanOrEqual(19_000)
    expect(calls[1].at - t0).toBeLessThan(21_000)
    expect(frameEl()).toBe(iframe)
  })

  test('a 500 does not open offline before the fallback, and not after it either', async () => {
    await seedRecord()
    serveList('500')
    renderPage()
    expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await advance(OFFLINE_LIST_WAIT_MS + 1000)
    expect(frameEl()).toBeNull()
    expect(screen.queryByTestId('offline-notice')).toBeNull()
  })
})

describe('an online open from the record while the list is pending', () => {
  async function openEarly(client = makeClient()) {
    const r = await seedRecord()
    const held = holdList()
    const page = renderPage(client)
    const iframe = await findFrame()
    expect(held).toHaveLength(1)
    const post = spy(iframe)
    return { ...page, r, held, iframe, post }
  }

  test('the matching answer after ready: the same iframe goes online and signs in, the line never shows', async () => {
    const { held, iframe, post } = await openEarly()
    await readyUntilInit(iframe, post)
    expect(initOf(post).online).toBe(false)
    await answerHeld(held, ok([app]))
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(line()).toBeNull()
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
  })

  test('the matching answer applied before its results are published: the same iframe waits for them, then goes online', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    const { held, iframe, post } = await openEarly()
    await readyUntilInit(iframe, post)
    const release = locks.hold(`econumo-app-authority:${ID}`)
    await answerHeld(held, ok([app]))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(frameEl()).toBe(iframe)
    act(() => release())
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
  })

  test('waiting for the results, then the list in error: the early frame gives way to the list error', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    const { client, held, iframe, post } = await openEarly()
    await readyUntilInit(iframe, post)
    const release = locks.hold(`econumo-app-authority:${ID}`)
    await answerHeld(held, ok([app]))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(frameEl()).toBe(iframe)
    serveList('500')
    await act(async () => {
      await client.refetchQueries({ queryKey: queryKeys.apps, exact: true }).catch(() => undefined)
    })
    expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
    expect(frameEl()).toBeNull()
    act(() => release())
  })

  test('an early frame handed over before its first ready keeps the online first-ready limit', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { held, iframe } = await openEarly()
    const load = () => act(() => {
      iframe.dispatchEvent(new Event('load'))
    })
    await answerHeld(held, ok([app]))
    await advance(500)
    load()
    await advance(7_500)
    load()
    await advance(7_000)
    expect(frameEl()).toBe(iframe)
    expect(document.querySelector(`iframe[src="${RESET_SRC}"]`)).toBeNull()
  })

  test('the matching answer before ready: the same iframe, its first init online, a code for authorize', async () => {
    const { held, iframe, post } = await openEarly()
    await answerHeld(held, ok([app]))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(frameEl()).toBe(iframe)
    expect(types(post)).not.toContain('init')
    await readyUntilInit(iframe, post)
    expect(initOf(post)).toMatchObject({ online: true, saved: { data: 'lists' } })
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
  })

  test('an answer with another approval removes the early frame; a new online one mounts', async () => {
    const { held, iframe } = await openEarly()
    // the new approval is a loss of the record's: the requests after it get the same answer
    serveList([{ ...app, approval: 'appr-2' }])
    await answerHeld(held, ok([{ ...app, approval: 'appr-2' }]))
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    const next = await findFrame()
    expect(next).not.toBe(iframe)
    expect(line()).toBeNull()
  })

  test('an answer withdrawing the approval removes the early frame; the consent shows', async () => {
    const { held, iframe } = await openEarly()
    await answerHeld(held, ok([{ ...app, isApproved: false }]))
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    expect(await screen.findByRole('button', { name: 'Allow' })).toBeInTheDocument()
    expect(frameEl()).toBeNull()
  })

  test('a 500 removes the early frame and shows the list error; Try again with the list hanging opens no early frame', async () => {
    const { held, iframe } = await openEarly()
    // the query's retries get the same answer
    serveList('500')
    await answerHeld(held, fail500())
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const again = holdList()
    act(() => screen.getByRole('button', { name: 'Try again' }).click())
    await waitFor(() => expect(again).toHaveLength(1))
    await advance(OFFLINE_LIST_WAIT_MS - 1000)
    expect(frameEl()).toBeNull()
    // only the 4 s fallback opens it
    await advance(1500)
    await findFrame()
    expect(line()).not.toBeNull()
  })

  test('a 500 before the record read finished: no early frame', async () => {
    await seedRecord()
    const release = await holdSavedStore()
    serveList('500')
    renderPage()
    expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
    const held = holdList()
    release()
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
    // the record is read now; Try again leaves the error behind, and still no early frame
    act(() => screen.getByRole('button', { name: 'Try again' }).click())
    await waitFor(() => expect(held).toHaveLength(1))
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
  })

  test.each([
    ['a network error', 'error'],
    ['a 503', '503'],
  ] as const)('%s after the early open keeps the same iframe, now an offline view with the line; a later answer hands it over', async (_name, failure) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { held, iframe, post } = await openEarly()
    await readyUntilInit(iframe, post)
    serveList(failure)
    await answerHeld(held, reply(failure))
    await waitFor(() => expect(line()).not.toBeNull())
    expect(frameEl()).toBe(iframe)
    expect(screen.queryByText("Your apps couldn't be loaded.")).toBeNull()
    serveList([app])
    await advance(5_500)
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(line()).toBeNull()
  })

  describe('counting the open', () => {
    const opens = () => vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN).length
    const offlineOpens = () => vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN_OFFLINE).length

    test('handed over after ready: one appAppOpen, no appAppOpenOffline', async () => {
      const { held, iframe, post } = await openEarly()
      await readyUntilInit(iframe, post)
      expect(opens() + offlineOpens()).toBe(0)
      await answerHeld(held, ok([app]))
      await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
      expect(opens()).toBe(1)
      expect(offlineOpens()).toBe(0)
    })

    test('handed over before ready: one appAppOpen at ready', async () => {
      const { held, iframe, post } = await openEarly()
      await answerHeld(held, ok([app]))
      await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
      expect(opens()).toBe(0)
      await readyUntilInit(iframe, post)
      expect(opens()).toBe(1)
      expect(offlineOpens()).toBe(0)
    })

    test('the list unreachable for 4 s after ready: one appAppOpenOffline; the matching answer later adds no appAppOpen', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      const { held, iframe, post } = await openEarly()
      await readyUntilInit(iframe, post)
      expect(offlineOpens()).toBe(0)
      await advance(OFFLINE_LIST_WAIT_MS + 500)
      await waitFor(() => expect(line()).not.toBeNull())
      expect(offlineOpens()).toBe(1)
      await answerHeld(held, ok([app]))
      await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
      expect(offlineOpens()).toBe(1)
      expect(opens()).toBe(0)
    })

    test('an error answer after ready: none', async () => {
      const { held, iframe, post } = await openEarly()
      await readyUntilInit(iframe, post)
      serveList('500')
      await answerHeld(held, fail500())
      await waitFor(() => expect(iframe).not.toBeInTheDocument())
      expect(opens() + offlineOpens()).toBe(0)
    })

    test('leaving the page before the answer: none', async () => {
      const { router, iframe, post } = await openEarly()
      await readyUntilInit(iframe, post)
      await act(() => router.navigate('/elsewhere'))
      expect(await screen.findByText('ELSEWHERE')).toBeInTheDocument()
      expect(opens() + offlineOpens()).toBe(0)
    })
  })

  test('a reset owed for the origin: no early frame; the answer runs the reset first', async () => {
    await seedRecord()
    oweReset('https://app.test')
    const held = holdList()
    renderPage()
    await waitFor(() => expect(held).toHaveLength(1))
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
    await answerHeld(held, ok([app]))
    await waitFor(() => expect(resetPageFrames('https://app.test')).toHaveLength(1))
    expect(frameEl()).toBeNull()
    await answerResetPage('https://app.test')
    await findFrame()
  })

  test('a reset owed by another tab during the early frame: the answer removes it and the online frame resets first', async () => {
    const { held, iframe } = await openEarly()
    oweReset('https://app.test')
    await answerHeld(held, ok([app]))
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    await waitFor(() => expect(resetPageFrames('https://app.test')).toHaveLength(1))
    await answerResetPage('https://app.test')
    expect(await findFrame()).not.toBe(iframe)
  })

  test('a stop key moved before the open: no early frame', async () => {
    await seedRecord()
    removeStop(ID)
    const held = holdList()
    renderPage()
    await waitFor(() => expect(held).toHaveLength(1))
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
  })

  test.each([
    ['without', undefined],
    ['with', [app]],
  ])('the apps query in error from before the mount (%s a cached list): no early frame', async (_name, cached) => {
    await seedRecord()
    const client = makeClient(cached)
    serveList('500')
    await client.fetchQuery({ ...appListOptions(client), staleTime: 0 }).catch(() => undefined)
    expect(client.getQueryState(queryKeys.apps)?.status).toBe('error')
    const held = holdList()
    renderPage(client)
    await waitFor(() => expect(held.length).toBeGreaterThan(0))
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
  })

  test('the answer before the record read: an online frame, no early one', async () => {
    await seedRecord()
    const release = await holdSavedStore()
    serveList([app])
    renderPage()
    const iframe = await findFrame()
    const post = spy(iframe)
    release()
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBe(iframe)
    await readyUntilInit(iframe, post)
    expect(initOf(post).online).toBe(true)
  })

  test('the app lock closing while the record is read: no early frame', async () => {
    await seedRecord()
    const release = await holdSavedStore()
    const held = holdList()
    renderPage()
    await waitFor(() => expect(held).toHaveLength(1))
    act(() => useLockStore.setState({ locked: true }))
    release()
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
  })

  test('the session changing while the record is read: no early frame', async () => {
    await seedRecord()
    const release = await holdSavedStore()
    const held = holdList()
    renderPage()
    await waitFor(() => expect(held).toHaveLength(1))
    act(() => setToken('t2', 'u1'))
    release()
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(frameEl()).toBeNull()
  })
})

test('offline mount after a restart from the record alone: a request failing without a response opens offline at once', async () => {
  const r = await seedRecord()
  serveList('error')
  renderPage()
  const iframe = await waitFor(() => {
    const f = frameEl()
    expect(f).not.toBeNull()
    return f!
  })
  expect(iframe.getAttribute('src')).toBe('https://app.test/embed')
  const post = spy(iframe)
  await readyUntilInit(iframe, post)
  const init = post.mock.calls.map((c) => c[0] as { type: string; online?: boolean; saved?: unknown }).find((m) => m.type === 'init')!
  expect(init.online).toBe(false)
  expect(init.saved).toEqual({ data: 'lists', savedAt: new Date(r.savedAt).toISOString() })
  expect(screen.getByText('Checklists')).toBeInTheDocument()
  expect(vi.mocked(trackEvent).mock.calls.filter((c) => c[0] === METRICS.APP_OPEN_OFFLINE)).toHaveLength(1)
})

describe('a gateway error or a body that is not the app list counts as no answer', () => {
  test.each([
    ['503', '503'],
    ['502', '502'],
    ['504', '504'],
    ['a 200 with an HTML body', 'html'],
    ['a 200 with JSON that is not the app list', 'foreign'],
    ['a 200 with an array of id-only objects', 'ids'],
    ['a 200 with an entry missing an authority field', 'partial'],
    ['a 200 with an entry whose permissions are not a list', 'badPermissions'],
  ] as const)('%s opens offline at once, like a missing response, and withdraws nothing', async (_name, next) => {
    const r = await seedRecord()
    const stop = readStop(ID)
    serveList(next)
    renderPage(makeClient([app]))
    const iframe = await waitFor(() => {
      const f = frameEl()
      expect(f).not.toBeNull()
      return f!
    }, { timeout: OFFLINE_LIST_WAIT_MS - 1000 })
    const post = spy(iframe)
    await readyUntilInit(iframe, post)
    const init = post.mock.calls.map((c) => c[0] as { type: string; online?: boolean; saved?: unknown }).find((m) => m.type === 'init')!
    expect(init.online).toBe(false)
    expect(init.saved).toEqual({ data: 'lists', savedAt: new Date(r.savedAt).toISOString() })
    expect(screen.queryByText("Your apps couldn't be loaded.")).toBeNull()
    expect(readStop(ID)).toEqual(stop)
  })
})

test('the line above the frame renders the time since the save', async () => {
  await seedRecord()
  serveList('error')
  renderPage()
  const iframe = await waitFor(() => {
    expect(frameEl()).not.toBeNull()
    return frameEl()!
  })
  expect(await screen.findByTestId('offline-saved-line')).toHaveTextContent('Offline. Saved 5 minutes ago. You can read but not change anything.')
  fromFrame({ type: 'failed' }, iframe)
  await waitFor(() => expect(frameEl()).toBeNull())
  expect(line()).toBeNull()
  expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
})

test.each([
  ['no record', false],
  ['a record older than 7 days since its confirmation', true],
])('not openable offline (%s): the offline notice, though the browser is online', async (_name, old) => {
  if (old) {
    await seedRecord({ confirmedAt: Date.now() - OFFLINE_CONFIRM_MAX_MS - 1000 })
  }
  serveList('error')
  renderPage()
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a saved data store that never answers: the offline notice after 1.5 s, not a loader', async () => {
  // iOS after a background kill: the open request never settles
  globalThis.indexedDB = { open: () => ({}) } as unknown as IDBFactory
  await resetSavedStoreForTests()
  serveList('error')
  renderPage()
  expect(await screen.findByTestId('offline-notice', {}, { timeout: 3000 })).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('app lock on: the notice, no frame', async () => {
  await seedRecord()
  useLockStore.setState({ locked: true })
  serveList('error')
  renderPage()
  expect(await screen.findByTestId('offline-notice')).toBeInTheDocument()
  expect(frameEl()).toBeNull()
})

test('a restored list marking the app uninstalled does not hide a usable newer record', async () => {
  await seedRecord()
  serveList('error')
  renderPage(makeClient([{ ...app, isInstalled: false, isApproved: false }]))
  await waitFor(() => expect(frameEl()).not.toBeNull())
  expect(screen.queryByText('You uninstalled this app. Install it again to open it.')).toBeNull()
})

describe('back online', () => {
  async function openOffline() {
    await seedRecord()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    serveList('error')
    const page = renderPage()
    await waitFor(() => expect(frameEl()).not.toBeNull())
    const iframe = frameEl()!
    const post = spy(iframe)
    await readyUntilInit(iframe, post)
    return { ...page, iframe, post }
  }

  test('offline, then a 500, then a success: offline until the success, then the same iframe goes online and signs in', async () => {
    const { iframe, post } = await openOffline()
    serveList('500')
    await advance(5_500)
    await waitFor(() => expect(calls).toHaveLength(2))
    await advance(100)
    expect(frameEl()).toBe(iframe)
    expect(line()).not.toBeNull()
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }, 'https://app.test')

    serveList([app])
    await advance(10_500)
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(line()).toBeNull()
    fromFrame({ type: 'authorize', codeChallenge: 'b'.repeat(43) }, iframe)
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: 'b'.repeat(43), code: 'k' }, 'https://app.test'))
  })

  test('offline, then a 503, then a success: offline until the success, then the same iframe goes online', async () => {
    const { iframe, post } = await openOffline()
    serveList('503')
    await advance(5_500)
    await waitFor(() => expect(calls).toHaveLength(2))
    await advance(100)
    expect(frameEl()).toBe(iframe)
    expect(line()).not.toBeNull()
    expect(post).not.toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test')

    serveList([app])
    await advance(10_500)
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(line()).toBeNull()
  })

  test('a slow answer to a request started before the view mounted keeps the offline iframe until a fresh answer, then it goes online', async () => {
    await seedRecord()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const held: Array<(r: Response) => void> = []
    server.use(http.get(LIST, () => {
      calls.push({ at: Date.now(), abortedAt: null })
      return new Promise<Response>((resolve) => held.push(resolve))
    }))
    const client = makeClient()
    // the sidebar's poll, already on the wire
    void client.prefetchQuery(appListOptions(client))
    await waitFor(() => expect(calls).toHaveLength(1))
    renderPage(client)
    await advance(OFFLINE_LIST_WAIT_MS + 500)
    await waitFor(() => expect(frameEl()).not.toBeNull())
    const iframe = frameEl()!
    const post = spy(iframe)
    await readyUntilInit(iframe, post)
    await act(async () => {
      held[0](ok([app]))
    })
    await advance(100)
    expect(frameEl()).toBe(iframe)
    // the view's own fresh answer brings the same iframe online
    await waitFor(() => expect(held.length).toBeGreaterThan(1))
    await act(async () => {
      held.at(-1)!(ok([app]))
    })
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(line()).toBeNull()
  })

  test('brought online before its first init: the frame gets the saved data in init and saves', async () => {
    await seedRecord()
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const held: Array<(r: Response) => void> = []
    server.use(http.get(LIST, () => new Promise<Response>((resolve) => held.push(resolve))))
    renderPage()
    await advance(OFFLINE_LIST_WAIT_MS + 500)
    await waitFor(() => expect(frameEl()).not.toBeNull())
    const iframe = frameEl()!
    const post = spy(iframe)
    await act(async () => {
      held.at(-1)!(ok([app]))
    })
    await waitFor(() => expect(line()).toBeNull())
    await advance(100)
    expect(frameEl()).toBe(iframe)
    expect(types(post)).not.toContain('init')
    await readyUntilInit(iframe, post)
    const init = post.mock.calls.map((c) => c[0] as { type: string; online?: boolean; saved?: unknown }).find((m) => m.type === 'init')!
    expect(init).toMatchObject({ online: true, saved: { data: 'lists' } })
    fromFrame({ type: 'authorize', codeChallenge: C1 }, iframe)
    await waitFor(() => expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }, 'https://app.test'))
    fromFrame({ type: 'save', data: 'lists, edited' }, iframe)
    await advance(SAVE_INTERVAL_MS + 500)
    await waitFor(async () => expect(await readRecord({ userId: 'u1', issuer: appsIssuer(), appId: ID }, Date.now())).toMatchObject({ data: 'lists, edited' }))
  })

  test('a page-only change in the answer keeps the reconnecting iframe and sends no route', async () => {
    const { iframe, post } = await openOffline()
    serveList([{ ...app, page: '/home' }])
    await advance(5_500)
    await waitFor(() => expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'online', online: true }, 'https://app.test'))
    expect(frameEl()).toBe(iframe)
    expect(types(post)).not.toContain('route')
  })

  test('an answer that differs removes the frame: the state the list gives', async () => {
    const { iframe } = await openOffline()
    serveList([{ ...app, granted: ['read'] }])
    await advance(5_500)
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    expect(line()).toBeNull()
    // the list gives a frame under the new grant, a new one
    await waitFor(() => expect(frameEl()).not.toBeNull())
    expect(frameEl()).not.toBe(iframe)
  })

  test('an answer showing the app absent removes the frame opened offline', async () => {
    const { iframe } = await openOffline()
    serveList([])
    await advance(5_500)
    await waitFor(() => expect(iframe).not.toBeInTheDocument())
    expect(await screen.findByText("This app isn't installed.")).toBeInTheDocument()
    // the record is unusable at once: its stop key is gone; the bytes go later
    expect(readStop(ID)).toBeNull()
  })
})

describe('useOfflineRecord', () => {
  test('reads the usable record of the current keys', async () => {
    const r = await seedRecord()
    const { result } = renderHook(() => useOfflineRecord(ID))
    await waitFor(() => expect(result.current.loaded).toBe(true))
    expect(result.current.record).toEqual(r)
  })

  test('a record read for one identity, then the keys move before it resolves: no record', async () => {
    await seedRecord()
    const stop = readStop(ID)!
    const { result } = renderHook(() => useOfflineRecord(ID))
    // another tab moves the stop key while the read runs: nothing read under the old one holds
    localStorage.setItem(`econumo-app-stop:${ID}`, JSON.stringify({ ...stop, id: 'another-tab' }))
    await waitFor(() => expect(result.current.loaded).toBe(true))
    expect(result.current.record).toBeNull()
  })
})
