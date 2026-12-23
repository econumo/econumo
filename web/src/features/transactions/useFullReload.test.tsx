import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { isResetOwed, resetCodeResetForTests } from '@/features/apps/codeReset'
import { markForReload } from '@/lib/transactionStore'
import { useFullReload } from './useFullReload'
import { http, HttpResponse } from 'msw'
import { IDBFactory } from 'fake-indexeddb'
import { server } from '@/test/msw'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { holdSavedStore, savedRowCount } from '@/test/savedRows'
import { appsIssuer } from '@/lib/config'
import { setToken } from '@/lib/storage'
import { authorityEpoch, authorityOf, ensureAppKeys, readRepair, readStop, resetAppKeysForTests } from '@/features/apps/appKeys'
import { beginListAttempt, endListAttempt, listResolved } from '@/features/apps/connectivity'
import { entryOf } from '@/features/apps/savedEligibility'
import { putRecord, resetSavedStoreForTests, type SavedRecord } from '@/features/apps/savedStore'
import { ensureSessionHash, sessionHashNow } from '@/features/apps/sessionHash'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { error: vi.fn() }) }))
vi.mock('@/lib/transactionStore', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/transactionStore')>()),
  markForReload: vi.fn(async () => {}),
}))

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
}

afterEach(() => {
  onlineManager.setOnline(true)
  vi.clearAllMocks()
})

it('is refused while the query client is offline, whatever navigator.onLine says', async () => {
  onlineManager.setOnline(false)
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(toast).toHaveBeenCalledTimes(1)
  expect(markForReload).not.toHaveBeenCalled()
})

it('reloads while the query client is online even if the browser reports offline', async () => {
  onlineManager.setOnline(true)
  const offline = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
  onTestFinished(() => offline.mockRestore())
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(markForReload).toHaveBeenCalled()
})

describe('apps that keep their code in the browser', () => {
  const app: AppDto = {
    id: 'a', name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/',
    website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true,
    isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: true, deletesData: false, approval: 'appr-1',
  }
  const plain: AppDto = { ...app, id: 'b', origin: 'https://plain.test', offline: false }

  function renderWith(client: QueryClient) {
    return renderHook(() => useFullReload(), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    })
  }

  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    resetCodeResetForTests()
  })

  test('online, a reset is owed for every listed app with offline: true before the list is invalidated, and none is started', async () => {
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app, plain])
    const owedAtInvalidate: boolean[] = []
    vi.spyOn(client, 'invalidateQueries').mockImplementation(async () => {
      owedAtInvalidate.push(isResetOwed(app.origin))
    })
    const { result } = renderWith(client)
    await result.current('settings')
    expect(owedAtInvalidate).toEqual([true])
    expect(isResetOwed(app.origin)).toBe(true)
    expect(isResetOwed(plain.origin)).toBe(false)
    expect(document.querySelector('iframe')).toBeNull()
  })

  test("an app at Econumo's own origin is owed nothing", async () => {
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [{ ...app, origin: window.location.origin }])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
  })

  test('the owed and completed ids survive the reload', async () => {
    localStorage.setItem('econumo-app-reset:https://other.test', 'r1')
    localStorage.setItem('econumo-app-reset-done:https://other.test', 'r0')
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(localStorage.getItem('econumo-app-reset:https://other.test')).toBe('r1')
    expect(localStorage.getItem('econumo-app-reset-done:https://other.test')).toBe('r0')
    expect(localStorage.getItem('econumo-app-reset:https://app.test')).not.toBeNull()
  })

  test('offline nothing is owed', async () => {
    onlineManager.setOnline(false)
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(isResetOwed(app.origin)).toBe(false)
  })

  test('without a list nothing is owed', async () => {
    const { result } = renderWith(new QueryClient())
    await result.current('settings')
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
  })
})

describe('saved app data', () => {
  const listed: AppDto = {
    id: 'a', name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/',
    website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true,
    isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: true, deletesData: false, approval: 'appr-1',
  }
  // gone from the list, its row and keys still on this device
  const unlisted: AppDto = { ...listed, id: 'x', origin: 'https://gone.test' }
  const FAILED = 'Something went wrong. Please try again.'

  async function seed(entry: AppDto): Promise<void> {
    const keys = await ensureAppKeys(entry.id, authorityOf(entryOf(entry)), { token: 'tok', epoch: authorityEpoch(entry.id) })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const now = Date.now()
    const r: SavedRecord = {
      userId: 'u1', issuer: appsIssuer(), appId: entry.id, origin: entry.origin, approval: 'appr-1', permissions: ['read'], granted: ['read'],
      offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
      launcher: { name: entry.name, icon: entry.icon, origin: entry.origin, page: entry.page, isGlobal: true, notForServer: false, logo: '' },
      data: 'kept', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
    }
    expect(await putRecord(r, () => true)).toBe('stored')
  }

  function renderWith(client: QueryClient) {
    return renderHook(() => useFullReload(), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    })
  }

  function listClient(): QueryClient {
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [listed])
    vi.spyOn(client, 'invalidateQueries').mockResolvedValue()
    return client
  }

  const repairs = () => [readRepair('a'), readRepair('x')]
  const stops = () => [readStop('a'), readStop('x')]

  beforeEach(async () => {
    localStorage.clear()
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    resetAppKeysForTests()
    installLocks(fakeLocks())
    await ensureSessionHash()
    await seed(listed)
    await seed(unlisted)
  })

  afterEach(() => {
    removeLocks()
    resetCodeResetForTests()
    window.econumoConfig = {}
  })

  test('Clear the cache and reload deletes every app\'s rows; keys stay', async () => {
    const before = { repairs: repairs(), stops: stops() }
    const { result } = renderWith(listClient())
    await result.current('settings')
    expect(await savedRowCount()).toBe(0)
    expect(repairs()).toEqual(before.repairs)
    expect(stops()).toEqual(before.stops)
    expect(toast.error).not.toHaveBeenCalled()
  })

  test('not committed within 1.5 s: every repair key present moves, apps absent from the list included, and the toast says it failed', async () => {
    const before = repairs()
    const stopsBefore = stops()
    const release = await holdSavedStore()
    const { result } = renderWith(listClient())
    await result.current('settings')
    release()
    expect(toast).toHaveBeenCalledWith('Clearing the cache and reloading…', { id: 'full-reload' })
    expect(toast.error).toHaveBeenCalledWith(FAILED, { id: 'full-reload' })
    const after = repairs()
    expect(after[0]).not.toBe(before[0])
    expect(after[1]).not.toBe(before[1])
    expect(stops()).toEqual(stopsBefore)
    expect(await savedRowCount()).toBe(2)
  })

  test('a sign-in during level 4 stops its repair moves', async () => {
    const before = repairs()
    const release = await holdSavedStore()
    const { result } = renderWith(listClient())
    const run = result.current('settings')
    setToken('tok2', 'u2')
    await run
    release()
    expect(repairs()).toEqual(before)
  })

  test('with the list hanging and the browser online: held after a bounded wait, the saved rows stay', async () => {
    const client = listClient()
    endListAttempt(client, beginListAttempt(client), false)
    expect(onlineManager.isOnline()).toBe(true)
    expect(listResolved(client)).toBe(false)
    let asked = 0
    server.use(http.get('*/api/v1/apps/get-app-list', () => {
      asked++
      return new Promise<Response>(() => {})
    }))
    const { result } = renderWith(client)
    await result.current('settings')
    expect(toast).toHaveBeenCalledWith("You're offline. Clear the cache and reload when you're back online.", { id: 'full-reload' })
    expect(markForReload).not.toHaveBeenCalled()
    expect(await savedRowCount()).toBe(2)
    expect(isResetOwed(listed.origin)).toBe(false)
    // no list observer may exist (the phone layout): the hold asks for the list itself
    expect(asked).toBe(1)
   }, 10_000)

  test('a brief drop with nothing watching the list (the phone layout): the first press asks for the list and reloads once it answers', async () => {
    const client = listClient()
    endListAttempt(client, beginListAttempt(client), false)
    expect(listResolved(client)).toBe(false)
    server.use(http.get('*/api/v1/apps/get-app-list', () => HttpResponse.json({ success: true, message: '', data: [listed] })))
    const { result } = renderWith(client)
    await result.current('settings')
    expect(toast).not.toHaveBeenCalledWith("You're offline. Clear the cache and reload when you're back online.", { id: 'full-reload' })
    expect(markForReload).toHaveBeenCalled()
    expect(await savedRowCount()).toBe(0)
  })

  test('opened offline through the fallback, then a 500: still held, the rows kept', async () => {
    const client = listClient()
    client.setQueryDefaults(queryKeys.apps, { retryDelay: 0 })
    endListAttempt(client, beginListAttempt(client), false)
    let asked = 0
    server.use(http.get('*/api/v1/apps/get-app-list', () => {
      asked++
      return HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 })
    }))
    const { result } = renderWith(client)
    await result.current('settings')
    // the press waited for the list it asked for
    expect(asked).toBeGreaterThan(0)
    expect(listResolved(client)).toBe(false)
    expect(toast).toHaveBeenCalledWith("You're offline. Clear the cache and reload when you're back online.", { id: 'full-reload' })
    await result.current('settings')
    expect(markForReload).not.toHaveBeenCalled()
    expect(await savedRowCount()).toBe(2)
  })
})
