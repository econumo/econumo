import { readdirSync, readFileSync } from 'node:fs'
import { act, cleanup, renderHook } from '@testing-library/react'
import { focusManager, onlineManager, QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { AxiosError, type AxiosResponse } from 'axios'
import type { ReactNode } from 'react'
import { getAppList, installApp, setAppPermissions, uninstallApp } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { setToken } from '@/lib/storage'
import { authorityOf, authorityTick, bumpAuthorityEpoch, resetAppKeysForTests } from './appKeys'
import { appListOptions, APPS_REFETCH_MS, probeAppList } from './appListQuery'
import {
  beginListAttempt,
  dropSerial,
  installConnectivity,
  listRecovery,
  listResolved,
  listSettledSince,
  mountedAppViews,
  notAppsDuringRecovery,
  OFFLINE_LIST_WAIT_MS,
  recoveryActive,
  requestAppsRefetch,
  requestFreshAnswer,
  useListOffline,
  useListRecovery,
  useMountedAppView,
} from './connectivity'
import { answerState, freshSince, lastAppliedAnswer } from './listAnswer'
import { moveDrop } from './listState'
import { useAppInstall, useAppList, useAppListReady, useAppUninstall, useAppUpdate, useSetAppNotify, useSetAppPermissions } from './queries'
import { entryOf } from './savedEligibility'
import { ensureSessionHash } from './sessionHash'

vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
  installApp: vi.fn(),
  uninstallApp: vi.fn(),
  setAppPermissions: vi.fn(),
  updateApp: vi.fn(),
}))
vi.mock('@/api/notification', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/notification')>()),
  getAppNotificationList: vi.fn(() => Promise.resolve({ items: [], apps: {} })),
}))

const APP: AppDto = {
  id: 'a1', name: 'Notes', description: '', logo: '', icon: 'note', origin: 'https://notes.example.test', page: '/', website: '',
  permissions: ['read', 'notifications'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true,
  approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false,
  offline: true, approval: 'appr-1',
  deletesData: false,
}
const OTHER: AppDto = { ...APP, id: 'b2', name: 'Meals', origin: 'https://meals.example.test' }

interface Call {
  signal: AbortSignal
  at: number
  resolve: (list: AppDto[]) => void
  reject: (err: unknown) => void
}

let calls: Call[] = []
let now = 0

const networkError = () => new AxiosError('Network Error', 'ERR_NETWORK')
const httpError = (status = 500) => new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, { status, data: {} } as AxiosResponse)

// A transport that honours the abort, as axios does.
function hanging(): void {
  vi.mocked(getAppList).mockImplementation((opts) => new Promise<AppDto[]>((resolve, reject) => {
    calls.push({ signal: opts.signal, at: now, resolve, reject })
    opts.signal.addEventListener('abort', () => reject(new AxiosError('canceled', 'ERR_CANCELED')))
  }))
}

const flush = () => act(() => vi.advanceTimersByTimeAsync(0))
async function advance(ms: number): Promise<void> {
  for (let left = ms; left > 0; left -= Math.min(left, 1_000)) {
    const step = Math.min(left, 1_000)
    now += step
    await act(() => vi.advanceTimersByTimeAsync(step))
  }
  await flush()
}

function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 1_000 }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}

function useList() {
  const client = useQueryClient()
  return useQuery(appListOptions(client))
}

function useView(appId = APP.id, retain = true) {
  const client = useQueryClient()
  const q = useQuery(appListOptions(client))
  useListRecovery(client, appId, retain)
  return { q, offline: useListOffline(client, appId) }
}

async function answer(i: number, list: AppDto[] = [APP]): Promise<void> {
  calls[i].resolve(list)
  await flush()
}

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  await ensureSessionHash()
  resetAppKeysForTests()
  onlineManager.setOnline(true)
  focusManager.setFocused(undefined)
  calls = []
  now = 0
  vi.mocked(getAppList).mockReset()
  hanging()
  vi.useFakeTimers()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  onlineManager.setOnline(true)
  focusManager.setFocused(undefined)
})

describe('list attempts and drops', () => {
  test('an attempt with no response at 15 s is aborted and counts as a drop', async () => {
    const { wrapper } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    expect(calls).toHaveLength(1)
    const before = dropSerial()
    await advance(14_000)
    expect(calls[0].signal.aborted).toBe(false)
    await advance(1_000)
    expect(calls[0].signal.aborted).toBe(true)
    expect(dropSerial()).toBe(before + 1)
  })

  test('an HTTP error is a response', async () => {
    const { wrapper } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    const before = dropSerial()
    calls[0].reject(httpError())
    await flush()
    expect(dropSerial()).toBe(before)
  })

  test('onlineManager offline moves dropSerial', () => {
    const before = dropSerial()
    onlineManager.setOnline(false)
    expect(dropSerial()).toBe(before + 1)
  })

  test('useListOffline after 4 s without a response, and at once when an attempt ends without one', async () => {
    const first = setup()
    const slow = renderHook(() => useView(), { wrapper: first.wrapper })
    await flush()
    expect(slow.result.current.offline).toBe(false)
    await advance(3_000)
    expect(slow.result.current.offline).toBe(false)
    await advance(1_000)
    expect(slow.result.current.offline).toBe(true)
    slow.unmount()

    const second = setup()
    const failing = renderHook(() => useView(), { wrapper: second.wrapper })
    await flush()
    expect(failing.result.current.offline).toBe(false)
    calls.at(-1)!.reject(networkError())
    await flush()
    expect(failing.result.current.offline).toBe(true)
  })

  test('a 500 never sets it', async () => {
    vi.mocked(getAppList).mockImplementation(() => {
      calls.push({ signal: new AbortController().signal, at: now, resolve: () => {}, reject: () => {} })
      return Promise.reject(httpError())
    })
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await advance(70_000)
    expect(result.current.offline).toBe(false)
    expect(listResolved(client)).toBe(true)
    expect(recoveryActive(client)).toBe(false)
  })

  test('offline, reconnect, a 500, then success: offline until the applicable success, the 500 does not clear it', async () => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    await answer(0)
    expect(result.current.offline).toBe(false)
    act(() => onlineManager.setOnline(false))
    expect(result.current.offline).toBe(true)
    act(() => onlineManager.setOnline(true))
    expect(result.current.offline).toBe(true)
    await advance(5_000)
    expect(calls).toHaveLength(2)
    calls[1].reject(httpError())
    await flush()
    expect(result.current.offline).toBe(true)
    await advance(10_000)
    expect(calls).toHaveLength(3)
    // the success clears it once applyAnswer finds the app applicable in it
    await answer(2)
    expect(answerState(lastAppliedAnswer(client), APP.id).state).toBe('applicable')
    expect(result.current.offline).toBe(false)
    expect(recoveryActive(client)).toBe(false)
  })

  test('the 4 s fallback opens a view offline without moving dropSerial; a running frame stays online', async () => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    const before = dropSerial()
    await advance(4_000)
    expect(result.current.offline).toBe(true)
    expect(listResolved(client)).toBe(false)
    // a frame goes offline only when dropSerial moves
    expect(dropSerial()).toBe(before)
  })

  test('a slow server answering every attempt after its 4 s fallback: that answer resolves the list and the view', async () => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    await advance(4_000)
    expect(result.current.offline).toBe(true)
    expect(listResolved(client)).toBe(false)
    await advance(2_000)
    await answer(0)
    expect(listResolved(client)).toBe(true)
    expect(result.current.offline).toBe(false)
    expect(recoveryActive(client)).toBe(false)
  })

  test('a fallback firing after a newer attempt answered leaves the list resolved', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    await answer(0)
    // an older attempt still on the wire, its fallback armed
    beginListAttempt(client)
    await advance(1_000)
    void client.refetchQueries({ queryKey: ['apps'], exact: true })
    await flush()
    expect(calls).toHaveLength(2)
    await answer(1)
    expect(listResolved(client)).toBe(true)
    await advance(3_000)
    expect(listResolved(client)).toBe(true)
  })

  test('a client created while the browser is offline: after the reconnect listResolved stays false until an answer', async () => {
    onlineManager.setOnline(false)
    const { wrapper, client } = setup()
    installConnectivity(client)
    onlineManager.setOnline(true)
    expect(listResolved(client)).toBe(false)
    renderHook(() => useList(), { wrapper })
    await flush()
    await answer(0)
    expect(listResolved(client)).toBe(true)
  })

  test('opening offline through the 4 s fallback, a 500, then Settings: listResolved stays false', async () => {
    const { wrapper, client } = setup()
    const view = renderHook(() => useView(), { wrapper })
    await flush()
    await advance(4_000)
    calls[0].reject(httpError())
    await flush()
    view.unmount()
    const settings = renderHook(() => useList(), { wrapper })
    await advance(70_000)
    expect(listResolved(client)).toBe(false)
    settings.unmount()
  })

  test('a client-wide success leaving the mounted app inconclusive keeps that view offline; an absent result resolves it', async () => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    calls[0].reject(networkError())
    await flush()
    expect(result.current.offline).toBe(true)
    await advance(5_000)
    // an epoch move for a1 while the request runs leaves a1 inconclusive in its answer
    bumpAuthorityEpoch(APP.id)
    await answer(1, [OTHER])
    expect(listResolved(client)).toBe(true)
    expect(answerState(lastAppliedAnswer(client), APP.id).state).toBe('inconclusive')
    expect(answerState(lastAppliedAnswer(client), OTHER.id).state).toBe('applicable')
    expect(result.current.offline).toBe(true)
    await advance(10_000)
    await answer(calls.length - 1, [OTHER])
    expect(answerState(lastAppliedAnswer(client), APP.id).state).toBe('absent')
    expect(result.current.offline).toBe(false)
  })

  test('with apps unavailable, a browser drop then online: nothing retained, browser connectivity alone', async () => {
    window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    expect(calls).toHaveLength(0)
    act(() => onlineManager.setOnline(false))
    expect(result.current.offline).toBe(true)
    act(() => onlineManager.setOnline(true))
    expect(result.current.offline).toBe(false)
    expect(recoveryActive(client)).toBe(false)
  })
})

describe('the recovery schedule', () => {
  async function failingView(views = 1) {
    vi.mocked(getAppList).mockImplementation(() => {
      calls.push({ signal: new AbortController().signal, at: now, resolve: () => {}, reject: () => {} })
      return Promise.reject(networkError())
    })
    const { wrapper, client } = setup()
    const hook = renderHook(() => {
      for (let i = 0; i < views; i++) {
        useView()
      }
    }, { wrapper })
    await flush()
    return { client, hook }
  }

  test('useListRecovery refetches at 5, 10, 20, then every 60 s while active and stops when the last view releases it', async () => {
    const { client, hook } = await failingView()
    expect(recoveryActive(client)).toBe(true)
    await advance(155_000)
    expect(calls.map((c) => c.at)).toEqual([0, 5_000, 15_000, 35_000, 95_000, 155_000])
    hook.unmount()
    expect(recoveryActive(client)).toBe(false)
    await advance(120_000)
    expect(calls).toHaveLength(6)
  })

  test.each([['gain', ['read', 'notifications']], ['loss', []]] as const)('a permission %s during recovery asks for the list at once, not at the next schedule point', async (_name, granted) => {
    const { wrapper, client } = setup()
    renderHook(() => useView(), { wrapper })
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    await flush()
    await answer(0)
    act(() => moveDrop())
    await flush()
    expect(recoveryActive(client)).toBe(true)
    // into the 60 s backoff, every attempt ended
    for (const ms of [5_000, 10_000, 20_000]) {
      await advance(ms)
      calls[calls.length - 1].reject(networkError())
      await flush()
    }
    const sent = calls.length
    vi.mocked(setAppPermissions).mockResolvedValue({ ...APP, granted: [...granted] })
    act(() => result.current.mutate({ id: APP.id, permissions: APP.permissions, permission: 'notifications', on: granted.length > 0 }))
    await advance(1_000)
    expect(calls).toHaveLength(sent + 1)
    await answer(sent, [{ ...APP, granted: [...granted] }])
    expect(answerState(lastAppliedAnswer(client), APP.id).state).toBe('applicable')
    expect(recoveryActive(client)).toBe(false)
  })

  test('the page and the settings dialog mounted together run one schedule', async () => {
    await failingView(2)
    await advance(35_000)
    expect(calls.map((c) => c.at)).toEqual([0, 5_000, 15_000, 35_000])
  })

  test('while recovery is active the query\'s retries and 60 s polling do not run', async () => {
    const { client } = await failingView()
    expect(client.getQueryState(['apps'])?.status).toBe('error')
    await advance(4_000)
    expect(calls).toHaveLength(1)
    await advance(57_000)
    expect(calls).toHaveLength(4)
    expect(client.getQueryState(['apps'])?.fetchStatus).toBe('idle')
  })

  test('the sidebar poll resumes once the last view releases recovery', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    const view = renderHook(() => useView(), { wrapper })
    await flush()
    await advance(16_000)
    expect(recoveryActive(client)).toBe(true)
    view.unmount()
    expect(recoveryActive(client)).toBe(false)
    const before = calls.length
    await advance(61_000)
    expect(calls.length).toBeGreaterThan(before)
  })

  test('with no view owning recovery, appsRetry and polling run as today', async () => {
    vi.mocked(getAppList).mockImplementation(() => {
      calls.push({ signal: new AbortController().signal, at: now, resolve: () => {}, reject: () => {} })
      return Promise.reject(networkError())
    })
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await advance(3_000)
    expect(calls.map((c) => c.at)).toEqual([0, 1_000, 2_000])
    expect(client.getQueryState(['apps'])?.status).toBe('error')
    vi.mocked(getAppList).mockImplementation(() => {
      calls.push({ signal: new AbortController().signal, at: now, resolve: () => {}, reject: () => {} })
      return Promise.resolve([APP])
    })
    await advance(60_000)
    expect(calls.at(-1)!.at).toBe(62_000)
    await advance(60_000)
    expect(calls.at(-1)!.at).toBe(122_000)
  })

  test('recovery never cancels an attempt inside its 15 s, with and without cached data', async () => {
    for (const cached of [false, true]) {
      calls = []
      now = 0
      const { wrapper, client } = setup()
      if (cached) {
        client.setQueryData(['apps'], [APP])
      }
      const { unmount } = renderHook(() => useView(), { wrapper })
      await flush()
      expect(calls).toHaveLength(1)
      await advance(9_000)
      expect(recoveryActive(client)).toBe(true)
      expect(calls).toHaveLength(1)
      expect(calls[0].signal.aborted).toBe(false)
      await advance(6_000)
      expect(calls[0].signal.aborted).toBe(true)
      await advance(4_000)
      expect(calls.map((c) => c.at)).toEqual([0, 19_000])
      unmount()
    }
  })

  test('a schedule point joining a request still on the wire grants no permit', async () => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    await advance(9_000)
    expect(recoveryActive(client)).toBe(true)
    expect(calls).toHaveLength(1)
    // an answer that resolves nothing: recovery goes on
    calls[0].reject(httpError())
    await flush()
    // the point at 9 s joined it: a dispatch now waits for the next point
    void result.current.q.refetch()
    await flush()
    expect(calls).toHaveLength(1)
    await advance(10_000)
    expect(calls).toHaveLength(2)
  })

  test('focus between a 15 s abort and the next schedule point sends nothing', async () => {
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    renderHook(() => useView(), { wrapper })
    await flush()
    await advance(15_000)
    expect(calls[0].signal.aborted).toBe(true)
    act(() => focusManager.setFocused(false))
    act(() => focusManager.setFocused(true))
    await advance(1_000)
    expect(calls).toHaveLength(1)
    await advance(3_000)
    expect(calls.map((c) => c.at)).toEqual([0, 19_000])
  })

  test('a waiting dispatch moves no error or data count and no dropSerial', async () => {
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    const { result } = renderHook(() => useView(), { wrapper })
    await flush()
    await advance(15_000)
    const state = client.getQueryState(['apps'])!
    const counts = [state.dataUpdateCount, state.errorUpdateCount]
    const drops = dropSerial()
    void result.current.q.refetch().catch(() => undefined)
    act(() => focusManager.setFocused(true))
    await advance(3_000)
    const after = client.getQueryState(['apps'])!
    expect([after.dataUpdateCount, after.errorUpdateCount]).toEqual(counts)
    expect(dropSerial()).toBe(drops)
    expect(calls).toHaveLength(1)
  })

  test('recovery beginning while a retry sleeps: that retry waits for the next permit and sends one request there', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    calls[0].reject(httpError())
    await flush()
    // the retry sleeps 1 s; a view of an unresolved app begins recovery meanwhile
    const view = renderHook(() => useView(), { wrapper })
    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    expect(recoveryActive(client)).toBe(true)
    await advance(4_000)
    expect(calls).toHaveLength(1)
    await advance(1_000)
    expect(calls.map((c) => c.at)).toEqual([0, 5_000])
    view.unmount()
  })

  test('a reconnect resuming a paused retry during recovery waits for the permit', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useView(), { wrapper })
    await flush()
    calls[0].reject(httpError())
    act(() => onlineManager.setOnline(false))
    await advance(2_000)
    expect(recoveryActive(client)).toBe(true)
    act(() => onlineManager.setOnline(true))
    await advance(2_000)
    expect(calls).toHaveLength(1)
    await advance(1_000)
    expect(calls.map((c) => c.at)).toEqual([0, 5_000])
  })

  test('a schedule point whose dispatch started paused offline still sends its request when it runs', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useView(), { wrapper })
    await flush()
    calls[0].reject(networkError())
    await flush()
    act(() => onlineManager.setOnline(false))
    await advance(5_000)
    expect(calls).toHaveLength(1)
    expect(client.getQueryState(['apps'])?.fetchStatus).toBe('paused')
    act(() => onlineManager.setOnline(true))
    await flush()
    expect(calls).toHaveLength(2)
  })

  test('a polling observer, a mount, a mutation invalidation, ApproveAppPanel\'s refetch and Try again during recovery start no extra request and cancel nothing', async () => {
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    renderHook(() => useView(), { wrapper })
    await flush()
    await advance(4_000)
    expect(recoveryActive(client)).toBe(true)
    renderHook(() => useList(), { wrapper })
    await act(async () => {
      void requestAppsRefetch(client)
      void requestAppsRefetch(client)
    })
    await advance(10_000)
    expect(calls).toHaveLength(1)
    expect(calls[0].signal.aborted).toBe(false)
    await advance(1_000)
    expect(calls[0].signal.aborted).toBe(true)
    await advance(4_000)
    expect(calls.map((c) => c.at)).toEqual([0, 19_000])
  })

  test('Try again, the global invalidations, focus and reconnect during recovery start no apps request', async () => {
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    client.setQueryData(['accounts'], [])
    renderHook(() => useView(), { wrapper })
    await flush()
    await advance(15_000)
    expect(recoveryActive(client)).toBe(true)
    await act(async () => {
      void requestAppsRefetch(client)
      void client.invalidateQueries({ predicate: notAppsDuringRecovery(client) })
      focusManager.setFocused(true)
      onlineManager.setOnline(false)
      onlineManager.setOnline(true)
    })
    await advance(3_000)
    expect(calls).toHaveLength(1)
    expect(client.getQueryState(['apps'])?.isInvalidated).toBe(true)
  })

  test('each of the eight global invalidations passes notAppsDuringRecovery', () => {
    const sites = [
      'app/layouts/ApplicationLayout.tsx', 'features/user/queries.ts', 'features/connections/queries.ts',
      'features/onboarding/importFinalize.ts', 'features/onboarding/useDay0.ts', 'features/csvImport/ImportWizard.tsx',
      'features/transactions/useFullReload.ts', 'lib/queryPersist.ts',
    ]
    for (const site of sites) {
      const source = readFileSync(`${process.cwd()}/src/${site}`, 'utf8')
      expect(source, site).toContain('invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })')
      expect(source, site).not.toContain('invalidateQueries()')
    }
  })

  test('every predicate-scoped invalidation that can match the apps list passes notAppsDuringRecovery', () => {
    const root = `${process.cwd()}/src`
    const offenders: string[] = []
    const walk = (dir: string) => {
      for (const entry of readdirSync(dir, { withFileTypes: true })) {
        const path = `${dir}/${entry.name}`
        if (entry.isDirectory()) {
          walk(path)
        } else if (/\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name)) {
          readFileSync(path, 'utf8').split('\n').forEach((line, i) => {
            const scoped = line.includes('invalidateQueries({ predicate')
            // a predicate over the debt forecast keys never matches ['apps']
            if (scoped && !line.includes('notAppsDuringRecovery') && !line.includes('isDebtForecastKey')) {
              offenders.push(`${path.slice(root.length + 1)}:${i + 1}`)
            }
          })
        }
      }
    }
    walk(root)
    expect(offenders).toEqual([])
  })

  test('a global invalidation during a hanging fetch with cached data starts no request and cancels nothing', async () => {
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    renderHook(() => useView(), { wrapper })
    await flush()
    await advance(4_000)
    await act(async () => {
      void client.invalidateQueries({ predicate: notAppsDuringRecovery(client) })
    })
    await flush()
    expect(calls).toHaveLength(1)
    expect(calls[0].signal.aborted).toBe(false)
    expect(client.getQueryState(['apps'])?.fetchStatus).toBe('fetching')
    // a cancelled fetch would drop this answer and keep [APP]
    await answer(0, [OTHER])
    expect(client.getQueryData<AppDto[]>(['apps'])?.map((a) => a.id)).toEqual([OTHER.id])
  })
})

describe('mutation edits and a kept poll', () => {
  function useMutations() {
    return { install: useAppInstall(), uninstall: useAppUninstall(), notify: useSetAppNotify(), update: useAppUpdate() }
  }

  beforeEach(() => {
    vi.mocked(uninstallApp).mockResolvedValue({ appId: APP.id, approval: 'appr-1' })
    vi.mocked(installApp).mockResolvedValue(OTHER)
    vi.mocked(setAppPermissions).mockResolvedValue({ ...APP, granted: ['read', 'notifications'] })
  })

  type Kind = 'install' | 'uninstall' | 'notify'
  const run = (m: ReturnType<typeof useMutations>, kind: Kind) => {
    if (kind === 'install') {
      m.install.mutate({ id: OTHER.id })
    } else if (kind === 'uninstall') {
      m.uninstall.mutate({ id: APP.id, isGlobal: false })
    } else {
      m.notify.mutate({ id: APP.id, permissions: APP.permissions, send: true, dot: true, status: true })
    }
  }
  const edited = (kind: Kind, list: AppDto[] | undefined) => {
    if (kind === 'install') {
      return list?.some((a) => a.id === OTHER.id)
    }
    if (kind === 'uninstall') {
      return list !== undefined && !list.some((a) => a.id === APP.id)
    }
    return list?.find((a) => a.id === APP.id)?.granted.includes('notifications')
  }

  test.each<Kind>(['install', 'uninstall', 'notify'])('outside recovery, a %s during a poll cancels the poll: the edit stays, also when the refetch fails', async (kind) => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => ({ list: useList(), m: useMutations() }), { wrapper })
    await flush()
    await answer(0)
    await advance(60_000)
    expect(calls).toHaveLength(2)
    act(() => run(result.current.m, kind))
    await flush()
    expect(edited(kind, client.getQueryData(['apps']))).toBe(true)
    // the old poll answers the old list; the refetch after the edit fails
    calls[1].resolve([APP])
    calls[2].reject(httpError())
    await advance(3_000)
    calls.slice(3).forEach((c) => c.reject(httpError()))
    await advance(3_000)
    expect(edited(kind, client.getQueryData(['apps']))).toBe(true)
    expect(recoveryActive(client)).toBe(false)
  })

  test.each<Kind>(['install', 'uninstall', 'notify'])('during recovery, a %s completing in the 4 s fallback, then the older poll answering: the edit stays, also when the next refresh fails', async (kind) => {
    const { wrapper, client } = setup()
    const { result } = renderHook(() => ({ view: useView(), m: useMutations() }), { wrapper })
    await flush()
    await answer(0)
    await advance(60_000)
    expect(calls).toHaveLength(2)
    await advance(4_000)
    expect(recoveryActive(client)).toBe(true)
    act(() => run(result.current.m, kind))
    await flush()
    expect(calls).toHaveLength(2)
    expect(calls[1].signal.aborted).toBe(false)
    await answer(1, [APP])
    expect(edited(kind, client.getQueryData(['apps']))).toBe(true)
    await advance(10_000)
    calls.slice(2).forEach((c) => c.reject(httpError()))
    await flush()
    expect(edited(kind, client.getQueryData(['apps']))).toBe(true)
  })

  test('invalidateAppsAndNotices during recovery starts no apps request when the mutation changed no grant', async () => {
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ id: 'same', ...authorityOf(entryOf(APP)) }))
    vi.mocked((await import('@/api/apps')).updateApp).mockResolvedValue(APP)
    const { wrapper, client } = setup()
    client.setQueryData(['apps'], [APP])
    const { result } = renderHook(() => ({ view: useView(), m: useMutations() }), { wrapper })
    await flush()
    await advance(15_000)
    expect(recoveryActive(client)).toBe(true)
    await act(() => result.current.m.update.mutateAsync(APP.id))
    await advance(1_000)
    expect(calls).toHaveLength(1)
  })
})

describe('fresh answers', () => {
  test('a mount and a request start ordered by authorityTick: a request started before the mount is not fresh for it', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    const mountTick = authorityTick()
    await answer(0)
    expect(lastAppliedAnswer(client)).not.toBeNull()
    expect(freshSince(client, mountTick)).toBe(false)
    expect(freshSince(client, 0)).toBe(true)
  })

  test('a view mounting during a sidebar request started before it gets a trailing fetch and becomes fresh from it', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    expect(calls).toHaveLength(1)
    const mountTick = authorityTick()
    requestFreshAnswer(client, mountTick)
    requestFreshAnswer(client, mountTick)
    await flush()
    expect(calls).toHaveLength(1)
    // no grant is written by the first answer: a written gain would void the trailing request
    await answer(0, [])
    expect(freshSince(client, mountTick)).toBe(false)
    expect(calls).toHaveLength(2)
    await answer(1)
    expect(freshSince(client, mountTick)).toBe(true)
    expect(calls).toHaveLength(2)
  })

  test('probeAppList with no observer mounted publishes results', async () => {
    const { client } = setup()
    const probe = probeAppList(client)
    await flush()
    await flush()
    expect(calls).toHaveLength(1)
    await answer(0)
    await act(() => probe)
    expect(lastAppliedAnswer(client)?.entries.get(APP.id)?.name).toBe('Notes')
    await flush()
    expect(answerState(lastAppliedAnswer(client), APP.id).state).toBe('applicable')
  })

  test('listSettledSince ignores setQueryData', async () => {
    const { wrapper, client } = setup()
    renderHook(() => useList(), { wrapper })
    await flush()
    const tick = authorityTick()
    act(() => client.setQueryData(['apps'], [APP]))
    expect(listSettledSince(client, tick)).toBeNull()
    vi.mocked(getAppList).mockImplementation(() => Promise.reject(httpError()))
    void requestAppsRefetch(client)
    await flush()
    // retried twice before it settles
    expect(listSettledSince(client, tick)).toBeNull()
    await advance(3_000)
    expect(listSettledSince(client, tick)?.result).toBe('error')
    act(() => client.setQueryData(['apps'], [APP, OTHER]))
    expect(listSettledSince(client, tick)?.result).toBe('error')
  })

  test('mountedAppViews holds every mounted view, independent of recovery', () => {
    const { wrapper, client } = setup()
    const page = renderHook(() => useMountedAppView(client, 'a1'), { wrapper })
    const dialog = renderHook(() => useMountedAppView(client, 'a1'), { wrapper })
    expect([...mountedAppViews(client)]).toEqual(['a1'])
    page.unmount()
    expect([...mountedAppViews(client)]).toEqual(['a1'])
    dialog.unmount()
    expect([...mountedAppViews(client)]).toEqual([])
    expect(listRecovery(client).offline('a1')).toBe(false)
  })
})

describe('useAppListReady', () => {
  function renderReady(initial = true) {
    const { client, wrapper } = setup()
    const view = renderHook(({ wanted }) => useAppListReady(useAppList(wanted), wanted), { wrapper, initialProps: { wanted: initial } })
    return { client, ...view }
  }

  it('waits for the first answer', async () => {
    const { result } = renderReady()
    await flush()
    expect(result.current).toBe(false)
    await answer(0, [])
    expect(result.current).toBe(true)
  })

  it('a first failure ends the wait, before any retry', async () => {
    const { result } = renderReady()
    await flush()
    calls[0].reject(networkError())
    await flush()
    expect(result.current).toBe(true)
    expect(calls).toHaveLength(1)
  })

  it('after a failed cycle the next poll does not hold it again', async () => {
    const { result } = renderReady()
    await flush()
    for (let i = 0; i < 3; i++) {
      calls[i].reject(networkError())
      await flush()
      await advance(2_000)
    }
    expect(calls).toHaveLength(3)
    await advance(APPS_REFETCH_MS)
    // the poll's request is on the wire, with no failure of its own yet
    expect(calls).toHaveLength(4)
    expect(result.current).toBe(true)
  })

  it('a list that never answers holds it for the limit only, and each new wait anew', async () => {
    const { result, rerender } = renderReady()
    await flush()
    await advance(OFFLINE_LIST_WAIT_MS - 1_000)
    expect(result.current).toBe(false)
    await advance(1_000)
    expect(result.current).toBe(true)
    rerender({ wanted: false })
    expect(result.current).toBe(true)
    rerender({ wanted: true })
    expect(result.current).toBe(false)
  })

  it('a list known from before is enough', () => {
    const { client, wrapper } = setup()
    client.setQueryData(['apps'], [APP])
    const { result } = renderHook(() => useAppListReady(useAppList()), { wrapper })
    expect(result.current).toBe(true)
  })

  it('never waits offline, with apps switched off or while not wanted', async () => {
    onlineManager.setOnline(false)
    const offline = renderReady()
    expect(offline.result.current).toBe(true)
    offline.unmount()
    onlineManager.setOnline(true)
    expect(renderReady(false).result.current).toBe(true)
    window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
    expect(renderReady().result.current).toBe(true)
  })
})
