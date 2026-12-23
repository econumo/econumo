import { act, renderHook, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider, useQuery, type UseMutationResult } from '@tanstack/react-query'
import { AxiosError, type AxiosResponse } from 'axios'
import { IDBFactory } from 'fake-indexeddb'
import { createElement, type ReactNode } from 'react'
import { approveApp, getAppList, installApp, previewApp, setAppOrder, setAppPermissions, uninstallApp, updateApp } from '@/api/apps'
import { revokeConnectedApp } from '@/api/authserver'
import type { AppDto, AppPreviewDto, AppRemovalDto } from '@/api/dto/apps'
import { appsIssuer } from '@/lib/config'
import { getToken, removeToken, setToken } from '@/lib/storage'
import { useRevokeConnectedApp } from '@/features/authserver/queries'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { appListOptions } from './appListQuery'
import {
  accessOf,
  authorityEpoch,
  authorityOf,
  beginDeletionPending,
  bumpAuthorityEpoch,
  ensureAppKeys,
  exemptFrame,
  grantOf,
  moveRepair,
  pendingAuthority,
  readRepair,
  readStop,
  resetAppKeysForTests,
  setTrustedAuthority,
  trustedAuthority,
  turnSavedStoreOff,
  withdrawStop,
  writeAuthority,
  type AuthorityFields,
  type StopValue,
} from './appKeys'
import {
  AUTHORITATIVE_REFUSALS,
  appliedResults,
  applyCodeAnswer,
  applyLoss,
  applyMutationAnswer,
  applyRefusal,
  applyRemoval,
  confirmedAt,
  launcherTextHeld,
  materializeApproval,
  mutationContext,
  onConfirmed,
  rememberAppContext,
  renewConfirmations,
  resetAuthorityForTests,
  takeAppContext,
} from './authority'
import { appRefusalOf, type AppRefusal } from './errors'
import { clearLauncherOverride, resetLauncherOverrides, setLauncherOverride, useLauncherOverrides } from './launcherStore'
import { answerState, lastAppliedAnswer, subscribeAnswers, useAnswerSerial, type ListAnswer } from './listAnswer'
import { dropSerial, mountAppView, moveDrop } from './listState'
import { useAppInstall, useAppOrder, useAppUninstall, useAppUpdate, useAppApprove, usePreviewApp, useSetAppNotify, useSetAppPermissions, useDismissAppNotification } from './queries'
import { putRecord, readRecord, renewConfirmedAt, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { entryOf } from './savedEligibility'
import { ensureSessionHash } from './sessionHash'

vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
  installApp: vi.fn(),
  approveApp: vi.fn(),
  updateApp: vi.fn(),
  uninstallApp: vi.fn(),
  setAppPermissions: vi.fn(),
  setAppOrder: vi.fn(),
  previewApp: vi.fn(),
}))
vi.mock('./savedStore', async (importOriginal) => {
  const real = await importOriginal<typeof import('./savedStore')>()
  return { ...real, renewConfirmedAt: vi.fn(real.renewConfirmedAt) }
})
vi.mock('@/api/authserver', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/authserver')>()),
  revokeConnectedApp: vi.fn(),
  getConnectedApps: vi.fn(() => Promise.resolve([])),
}))
vi.mock('@/api/notification', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/notification')>()),
  getAppNotificationList: vi.fn(() => Promise.resolve({ items: [], apps: {} })),
}))

const APP: AppDto = {
  id: 'a1', name: 'Notes', description: '', logo: '', icon: 'note', origin: 'https://notes.example.test', page: '/', website: '',
  permissions: ['read', 'write', 'notifications'], granted: ['read', 'notifications'], launcherText: '', isGlobal: true, isInstalled: true,
  isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true },
  hasNotifications: false, offline: true, deletesData: false, approval: 'X',
}
const OTHER: AppDto = { ...APP, id: 'b2', name: 'Meals', origin: 'https://meals.example.test', approval: 'M' }
const GAIN: AppDto = { ...APP, granted: ['read', 'write', 'notifications'] }
const REDUCED: AppDto = { ...APP, granted: ['read'] }

const fieldsOf = (app: AppDto): AuthorityFields => authorityOf(entryOf(app))
const lockOf = (id: string) => `econumo-app-authority:${id}`

let seq = 0
function seedKey(app: AppDto = APP, over: Partial<AuthorityFields> = {}): StopValue {
  const v: StopValue = { id: `seed-${++seq}`, ...fieldsOf(app), ...over }
  localStorage.setItem(`econumo-app-stop:${app.id}`, JSON.stringify(v))
  return v
}

let locks: ReturnType<typeof fakeLocks>
// One per test: work an earlier test left waiting (a lock it never released) belongs to its own session.
let TOKEN = ''
let tests = 0
let pending: Array<{ settled: boolean; resolve: (list: AppDto[]) => void; reject: (e: unknown) => void }> = []

const requests = () => vi.mocked(getAppList).mock.calls.length
const flushAll = async (n = 8) => {
  for (let i = 0; i < n; i++) {
    await act(() => new Promise((r) => setTimeout(r, 0)))
  }
}

function makeClient(): QueryClient {
  const c = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  appListOptions(c)
  return c
}

interface Transport {
  index: number
  answer(list: AppDto[]): Promise<void>
  fail(): Promise<void>
}

function transport(index: number, done: Promise<unknown> = Promise.resolve()): Transport {
  return {
    index,
    async answer(list) {
      pending[index].resolve(list)
      await act(async () => {
        await done
      })
      await flushAll()
    },
    async fail() {
      pending[index].reject(new AxiosError('Network Error', 'ERR_NETWORK'))
      await act(async () => {
        await done
      })
      await flushAll()
    },
  }
}

async function begin(c: QueryClient): Promise<Transport> {
  const index = pending.length
  const done = c.fetchQuery({ ...appListOptions(c), staleTime: 0, retry: false }).catch(() => undefined)
  await waitFor(() => expect(pending.length).toBe(index + 1))
  return transport(index, done)
}

async function beginCancelled(c: QueryClient): Promise<Transport> {
  const t = await begin(c)
  await act(() => c.cancelQueries({ queryKey: ['apps'] }))
  return t
}

// The trailing request a rule started on its own.
async function trailing(at: number): Promise<Transport> {
  await waitFor(() => expect(pending.length).toBeGreaterThan(at))
  return transport(at)
}

async function fetchList(c: QueryClient, list: AppDto[]): Promise<ListAnswer> {
  const t = await begin(c)
  await t.answer(list)
  const a = lastAppliedAnswer(c)!
  await act(async () => {
    await appliedResults(a)
  })
  return a
}

const stateOf = (a: ListAnswer | null, id = 'a1') => answerState(a, id).state

function serialMoves(): { count: () => number; off: () => void } {
  let n = 0
  const off = subscribeAnswers(() => {
    n += 1
  })
  return { count: () => n, off }
}

function wrapperFor(c: QueryClient) {
  return ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client: c }, children)
}

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  tests += 1
  TOKEN = `tok-${tests}`
  setToken(TOKEN, 'u1')
  await ensureSessionHash()
  resetAppKeysForTests()
  resetAuthorityForTests()
  resetLauncherOverrides()
  onlineManager.setOnline(true)
  locks = fakeLocks()
  installLocks(locks)
  pending = []
  vi.mocked(getAppList).mockReset().mockImplementation(() => new Promise<AppDto[]>((resolve, reject) => {
    const entry = {
      settled: false,
      resolve: (list: AppDto[]) => {
        entry.settled = true
        resolve(list)
      },
      reject: (e: unknown) => {
        entry.settled = true
        reject(e)
      },
    }
    pending.push(entry)
  }))
})

// A request left open would reach its 15 s limit during a later test, and its drop or its trailing
// request would land there: signed out, a trailing request ends before the transport, and each open
// one is answered with an HTTP error (no drop) before the next test.
afterEach(async () => {
  removeToken()
  for (const p of pending.filter((x) => !x.settled)) {
    p.reject(new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, { status: 500, data: {} } as AxiosResponse))
  }
  await flushAll()
  removeLocks()
  vi.restoreAllMocks()
})

const LOSSES: Array<[string, AppDto[]]> = [
  ['approval changed', [{ ...APP, approval: 'Y' }]],
  ['origin changed', [{ ...APP, origin: 'https://elsewhere.example.test' }]],
  ['offline turned off', [{ ...APP, offline: false }]],
  ['a permission gone', [{ ...APP, permissions: ['read', 'notifications'] }]],
  ['a grant gone', [REDUCED]],
  ['revoked', [{ ...APP, isApproved: false }]],
  ['missing', []],
  ['X to empty approval', [{ ...APP, approval: '' }]],
]

describe('negative rule', () => {
  describe.each(['applied', 'cancelled', 'not selected'] as const)('from an answer %s', (transportKind) => {
    test.each(LOSSES)('%s: the key is gone at once, nothing written, the epoch moved, the override cleared, subscribers told, a refetch asked', async (_name, list) => {
      const c = makeClient()
      const key = seedKey()
      setLauncherOverride('a1', 'Live', key.id)
      const before = authorityEpoch('a1')
      let t: Transport
      if (transportKind === 'applied') {
        t = await begin(c)
      } else if (transportKind === 'cancelled') {
        t = await beginCancelled(c)
      } else {
        t = await beginCancelled(c)
        // a newer request is selected first; the older one then still lands
        const newer = await begin(c)
        await newer.answer([GAIN])
      }
      const moves = serialMoves()
      const sent = requests()
      await t.answer(list)
      moves.off()
      expect(readStop('a1')).toBeNull()
      expect(authorityEpoch('a1')).toBeGreaterThan(before)
      expect(useLauncherOverrides.getState().texts).not.toHaveProperty('a1')
      expect(moves.count()).toBeGreaterThan(0)
      expect(requests()).toBe(sent + 1)
    })
  })

  test('an addition in a cancelled answer moves nothing', async () => {
    const c = makeClient()
    const key = seedKey()
    const before = authorityEpoch('a1')
    const t = await beginCancelled(c)
    await t.answer([GAIN])
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(before)
    expect(requests()).toBe(1)
  })

  test("'' to Y with every other field equal is not a loss", async () => {
    const c = makeClient()
    const key = seedKey(APP, { approval: '' })
    const before = authorityEpoch('a1')
    const t = await beginCancelled(c)
    await t.answer([APP])
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(before)
  })

  test('a grant change under the same approval between start and answer does not block the loss', async () => {
    const c = makeClient()
    seedKey()
    const t = await beginCancelled(c)
    seedKey(GAIN)
    await t.answer([REDUCED])
    expect(readStop('a1')).toBeNull()
  })

  test('another approval in the key since start: the loss is not applied', async () => {
    const c = makeClient()
    seedKey()
    const t = await beginCancelled(c)
    const y = seedKey({ ...APP, approval: 'Y' })
    await t.answer([])
    expect(readStop('a1')).toEqual(y)
    expect(requests()).toBe(1)
  })

  test('evidence for another session does nothing', async () => {
    const c = makeClient()
    const key = seedKey()
    const before = authorityEpoch('a1')
    applyLoss(c, 'a1', 'another-token', () => true)
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(before)
    const t = await beginCancelled(c)
    setToken('tok-2', 'u1')
    seedKey()
    const kept = readStop('a1')
    await t.answer([])
    expect(readStop('a1')).toEqual(kept)
  })

  test('after a restart with no live list, a cancelled answer dropping notifications under the same approval is a loss, one adding it is not', async () => {
    const c = makeClient()
    seedKey()
    const dropping = await beginCancelled(c)
    await dropping.answer([{ ...APP, granted: ['read'] }])
    expect(readStop('a1')).toBeNull()

    const without = seedKey({ ...APP, granted: ['read'] })
    const adding = await trailing(1)
    await act(() => c.cancelQueries({ queryKey: ['apps'] }))
    await adding.answer([APP])
    expect(readStop('a1')).toEqual(without)
  })

  test('two apps lost in one answer: both keys gone', async () => {
    const c = makeClient()
    seedKey()
    seedKey(OTHER)
    const t = await begin(c)
    await t.answer([])
    expect(readStop('a1')).toBeNull()
    expect(readStop('b2')).toBeNull()
  })

  test('store off with a key surviving a restart: a reduction against that key removes it', async () => {
    removeLocks()
    turnSavedStoreOff()
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    await t.answer([REDUCED])
    expect(readStop('a1')).toBeNull()
  })

  test('an app with no key, no T, nothing pending and not applicable: a missing entry moves no epoch and requests nothing', async () => {
    const c = makeClient()
    mountAppView(c, 'a1')
    const before = authorityEpoch('a1')
    const t = await begin(c)
    await t.answer([])
    expect(authorityEpoch('a1')).toBe(before)
    expect(requests()).toBe(1)
    expect(stateOf(lastAppliedAnswer(c))).toBe('absent')
  })

  test('a trailing list started with no key captures eligible X, an uninstall succeeds before it returns: the epoch moved, the list establishes nothing, also when the next refetch fails', async () => {
    const c = makeClient()
    const t = await begin(c)
    const ctx = mutationContext(['a1'])!
    applyRemoval(c, { appId: 'a1', approval: 'X' }, null, ctx)
    await t.answer([APP])
    const a = lastAppliedAnswer(c)!
    expect(stateOf(a)).toBe('inconclusive')
    expect(readStop('a1')).toBeNull()
    const next = await trailing(1)
    await next.fail()
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
    expect(readStop('a1')).toBeNull()
  })

  test('disabled, then a delayed answer for an app never seen here: nothing established', async () => {
    const c = makeClient()
    const t = await begin(c)
    applyRefusal(c, 'a1', 'disabled', { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    await t.answer([OTHER])
    expect(stateOf(lastAppliedAnswer(c), 'b2')).toBe('inconclusive')
    expect(readStop('b2')).toBeNull()
  })

  test("a cancelled answer removing a permission under X while save(null)'s replacement waits: the replacement is not written and the withdrawing frame is told at once", async () => {
    const c = makeClient()
    seedKey()
    const t = await beginCancelled(c)
    const release = locks.hold(lockOf('a1'))
    const told: Array<string | null> = []
    const withdrawal = withdrawStop('a1', 'frame-1', { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    expect(exemptFrame('a1')).toBe('frame-1')
    expect(pendingAuthority('a1')).toHaveLength(1)
    const { onEpochMove } = await import('./appKeys')
    const off = onEpochMove((id) => told.push(id))
    await t.answer([{ ...APP, permissions: ['read', 'notifications'] }])
    off()
    expect(pendingAuthority('a1')).toHaveLength(0)
    expect(told).toContain('a1')
    expect(exemptFrame('a1')).toBeNull()
    release()
    expect((await withdrawal).result).toBe('changed')
    expect(readStop('a1')).toBeNull()
  })

  test('a delayed removal for X while T holds Y: T kept, the epoch moved, one refetch', async () => {
    removeLocks()
    turnSavedStoreOff()
    const c = makeClient()
    const y = fieldsOf({ ...APP, approval: 'Y' })
    await fetchList(c, [{ ...APP, approval: 'Y' }])
    expect(trustedAuthority('a1')).toEqual(y)
    vi.mocked(uninstallApp).mockResolvedValue({ appId: 'a1', approval: 'X' })
    const before = authorityEpoch('a1')
    const { result } = renderHook(() => {
      useQuery({ ...appListOptions(c), refetchOnMount: false, retry: false })
      return useAppUninstall()
    }, { wrapper: wrapperFor(c) })
    await flushAll()
    const sent = requests()
    // not awaited: the uninstall waits for its refetch, which this transport never answers
    act(() => result.current.mutate({ id: 'a1', isGlobal: true }))
    await waitFor(() => expect(requests()).toBe(sent + 1))
    await flushAll()
    expect(trustedAuthority('a1')).toEqual(y)
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
    expect(requests()).toBe(sent + 1)
  })

  test('a permission gain with Web Locks unavailable: the surviving old key is removed, an offline restart cannot use it', async () => {
    removeLocks()
    const c = makeClient()
    seedKey()
    await fetchList(c, [GAIN])
    expect(readStop('a1')).toBeNull()
    expect(trustedAuthority('a1')).toEqual(fieldsOf(GAIN))
  })

  test('one loss: exactly one trailing request after the request in flight settles', async () => {
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    await t.answer([])
    await flushAll(20)
    expect(requests()).toBe(2)
  })
})

describe('convergence', () => {
  test('a reduction with T only ends after one trailing request', async () => {
    removeLocks()
    const c = makeClient()
    await fetchList(c, [APP])
    expect(trustedAuthority('a1')).toEqual(fieldsOf(APP))
    const t = await begin(c)
    await t.answer([REDUCED])
    expect(trustedAuthority('a1')).toBeNull()
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
    const next = await trailing(2)
    await next.answer([REDUCED])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    expect(trustedAuthority('a1')).toEqual(fieldsOf(REDUCED))
    await flushAll(20)
    expect(requests()).toBe(3)
  })

  test('a reduction with a disk key only ends after one trailing request', async () => {
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    await t.answer([REDUCED])
    expect(readStop('a1')).toBeNull()
    const next = await trailing(1)
    await next.answer([REDUCED])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    expect(grantOf(readStop('a1')!)).toBe(grantOf(fieldsOf(REDUCED)))
    await flushAll(20)
    expect(requests()).toBe(2)
  })

  test('a reduction with a waiting writer whose lock stays blocked ends after one trailing request', async () => {
    const c = makeClient()
    const release = locks.hold(lockOf('a1'))
    const write = writeAuthority('a1', 'absent', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    expect(pendingAuthority('a1')).toHaveLength(1)
    const t = await begin(c)
    await t.answer([REDUCED])
    expect(pendingAuthority('a1')).toHaveLength(0)
    const next = await trailing(1)
    await next.answer([REDUCED])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    await flushAll(20)
    expect(requests()).toBe(2)
    release()
    expect((await write).result).not.toBe('written')
    expect(readStop('a1')).toBeNull()
  }, 10_000)

  test('repeated absence ends after one trailing request', async () => {
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    await t.answer([])
    expect(stateOf(lastAppliedAnswer(c))).toBe('absent')
    const next = await trailing(1)
    await next.answer([])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('absent')
    await flushAll(20)
    expect(requests()).toBe(2)
  })

  test('two overlapping transports started with no key, T or writer: the cancelled one returns the app revoked first, the selected one returns it eligible later: nothing established, one fresh request', async () => {
    const c = makeClient()
    const first = await beginCancelled(c)
    const second = await begin(c)
    await first.answer([{ ...APP, isApproved: false }])
    await second.answer([APP])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('inconclusive')
    expect(readStop('a1')).toBeNull()
    await flushAll(20)
    expect(requests()).toBe(3)
  })

  test("a mutation answer reducing the grant while save(null)'s replacement waits: the replacement is invalidated and leaves pendingAuthority at once", async () => {
    const c = makeClient()
    seedKey()
    const ctx = mutationContext(['a1'])!
    const release = locks.hold(lockOf('a1'))
    const withdrawal = withdrawStop('a1', 'frame-1', { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    expect(pendingAuthority('a1')).toHaveLength(1)
    const applying = applyMutationAnswer(c, REDUCED, ctx)
    expect(pendingAuthority('a1')).toHaveLength(0)
    release()
    await applying
    expect((await withdrawal).result).toBe('changed')
    expect(readStop('a1')).toBeNull()
  })
})

describe('delayed writers', () => {
  test("save(null) removes X and queues its replacement; a refusal lands before the lock callback: the replacement is not written", async () => {
    const c = makeClient()
    seedKey()
    const release = locks.hold(lockOf('a1'))
    const withdrawal = withdrawStop('a1', 'frame-1', { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    applyRefusal(c, 'a1', 'not_approved', { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    release()
    expect((await withdrawal).result).toBe('changed')
    expect(readStop('a1')).toBeNull()
  })

  test('a cancelled answer reporting a loss while only a pending write exists voids it', async () => {
    const c = makeClient()
    const release = locks.hold(lockOf('a1'))
    const write = writeAuthority('a1', 'absent', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    const t = await beginCancelled(c)
    await t.answer([REDUCED])
    release()
    expect((await write).result).toBe('changed')
    expect(readStop('a1')).toBeNull()
  })

  test('ensureAppKeys and a positive write queued behind a loss write nothing', async () => {
    const c = makeClient()
    const release = locks.hold(lockOf('a1'))
    const ensured = ensureAppKeys('a1', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    const write = writeAuthority('a1', 'absent', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    await act(() => Promise.resolve())
    applyLoss(c, 'a1', TOKEN, () => true)
    release()
    expect(await ensured).toBe('stale')
    expect((await write).result).toBe('changed')
    expect(readStop('a1')).toBeNull()
  })

  test('disabled voids every pending write, T entry and applicable state of the issuer', async () => {
    const c = makeClient()
    const a = await fetchList(c, [APP, OTHER])
    expect(stateOf(a, 'a1')).toBe('applicable')
    expect(stateOf(a, 'b2')).toBe('applicable')
    setTrustedAuthority('c3', fieldsOf({ ...APP, id: 'c3' }))
    const release = locks.hold(lockOf('d4'))
    const write = writeAuthority('d4', 'absent', fieldsOf({ ...APP, id: 'd4' }), { token: TOKEN, epoch: authorityEpoch('d4') })
    await act(() => Promise.resolve())
    applyRefusal(c, 'a1', 'disabled', { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    expect(readStop('a1')).toBeNull()
    expect(readStop('b2')).toBeNull()
    expect(trustedAuthority('c3')).toBeNull()
    expect(pendingAuthority('d4')).toHaveLength(0)
    expect(stateOf(a, 'a1')).toBe('inconclusive')
    expect(stateOf(a, 'b2')).toBe('inconclusive')
    release()
    expect((await write).result).toBe('changed')
  })
})

describe('refusals', () => {
  test.each([...AUTHORITATIVE_REFUSALS])('%s removes the key of that access while the token is current', (refusal) => {
    const c = makeClient()
    seedKey()
    seedKey(OTHER)
    applyRefusal(c, 'a1', refusal, { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    expect(readStop('a1')).toBeNull()
    expect(readStop('b2') === null).toBe(refusal === 'disabled')
  })

  test.each([...AUTHORITATIVE_REFUSALS].filter((r) => r !== 'disabled'))('%s for another access or another session leaves the key', (refusal) => {
    const c = makeClient()
    const key = seedKey()
    applyRefusal(c, 'a1', refusal, { token: TOKEN, access: accessOf(fieldsOf({ ...APP, approval: 'Y' })) })
    applyRefusal(c, 'a1', refusal, { token: 'other', access: accessOf(fieldsOf(APP)) })
    expect(readStop('a1')).toEqual(key)
  })

  test('the six authoritative refusals are exactly these', () => {
    expect([...AUTHORITATIVE_REFUSALS].sort()).toEqual(['disabled', 'manifest_changed', 'not_approved', 'not_for_server', 'not_found', 'not_installed'])
  })

  test.each<AppRefusal>(['busy', 'too_many', 'invalid', 'rate_limited', 'failed'])('%s leaves the key, the record and its usability unchanged', (refusal) => {
    const c = makeClient()
    const key = seedKey()
    const before = authorityEpoch('a1')
    applyRefusal(c, 'a1', refusal, { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(before)
  })

  test('a network failure reads as failed and withdraws nothing', () => {
    const c = makeClient()
    const key = seedKey()
    applyRefusal(c, 'a1', appRefusalOf(new AxiosError('Network Error', 'ERR_NETWORK')), { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    expect(readStop('a1')).toEqual(key)
  })
})

describe('positive rule', () => {
  test.each(['applied', 'cancelled'] as const)('a loss, then the next fresh answer: the reduced grant is written and the app is applicable (first answer %s)', async (kind) => {
    const c = makeClient()
    seedKey()
    const t = kind === 'applied' ? await begin(c) : await beginCancelled(c)
    await t.answer([REDUCED])
    expect(readStop('a1')).toBeNull()
    const next = await trailing(1)
    await next.answer([REDUCED])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('applicable')
    expect(grantOf(readStop('a1')!)).toBe(grantOf(fieldsOf(REDUCED)))
  })

  test("a missing entry for a retained app, then the next fresh answer: 'absent' after the start-key checks", async () => {
    const c = makeClient()
    mountAppView(c, 'a1')
    seedKey()
    const t = await begin(c)
    await t.answer([])
    const next = await trailing(1)
    await next.answer([])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('absent')
  })

  test("a missing entry for a retained app with the repair key moved during the request: 'inconclusive'", async () => {
    const c = makeClient()
    mountAppView(c, 'a1')
    await ensureAppKeys('a1', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    const t = await begin(c)
    moveRepair('a1')
    await t.answer([])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('inconclusive')
  })

  test("X to '', then the next fresh answer: '' is established", async () => {
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    await t.answer([{ ...APP, approval: '' }])
    expect(readStop('a1')).toBeNull()
    const next = await trailing(1)
    await next.answer([{ ...APP, approval: '' }])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('applicable')
    expect(readStop('a1')!.approval).toBe('')
  })

  test("an equal entry with the repair key moved during the request: 'inconclusive' and a refetch", async () => {
    const c = makeClient()
    await ensureAppKeys('a1', fieldsOf(APP), { token: TOKEN, epoch: authorityEpoch('a1') })
    const t = await begin(c)
    moveRepair('a1')
    await t.answer([APP])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('inconclusive')
    await flushAll()
    expect(requests()).toBe(2)
  })

  test("an answer started before the app's latest loss: 'inconclusive', even with equal contents", async () => {
    const c = makeClient()
    seedKey()
    const t = await begin(c)
    applyLoss(c, 'a1', TOKEN, () => false)
    await t.answer([APP])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('inconclusive')
  })

  test.each(['a stop key', 'a drop', 'a newer selected answer', 'a new session', 'a moved epoch'] as const)(
    "%s between start and the locked check: nothing written, 'inconclusive'",
    async (change) => {
      const c = makeClient()
      const seeded = seedKey(REDUCED)
      const release = locks.hold(lockOf('a1'))
      const t = await begin(c)
      await t.answer([GAIN])
      const a = lastAppliedAnswer(c)!
      let kept: StopValue | null = seeded
      if (change === 'a stop key') {
        kept = seedKey(REDUCED)
      } else if (change === 'a drop') {
        moveDrop()
      } else if (change === 'a newer selected answer') {
        const newer = await begin(c)
        await newer.answer([GAIN])
      } else if (change === 'a new session') {
        setToken('tok-2', 'u1')
      } else {
        bumpAuthorityEpoch('a1')
      }
      release()
      const results = await appliedResults(a)
      expect(results.get('a1')?.result).toBe('inconclusive')
      if (change !== 'a newer selected answer') {
        expect(readStop('a1')).toEqual(kept)
      }
    },
  )

  test('a gain written by an answer voids the earlier applicable result; the writing answer itself is applicable', async () => {
    const c = makeClient()
    const first = await fetchList(c, [APP])
    expect(stateOf(first)).toBe('applicable')
    const second = await fetchList(c, [GAIN])
    expect(stateOf(first)).toBe('inconclusive')
    expect(stateOf(second)).toBe('applicable')
  })

  test("two apps, one gain written and the other app's write delayed: the first app reads 'pending', never 'inconclusive', then 'applicable'", async () => {
    const c = makeClient()
    const release = locks.hold(lockOf('b2'))
    const seen: string[] = []
    const off = subscribeAnswers(() => {
      seen.push(stateOf(lastAppliedAnswer(c)))
    })
    const t = await begin(c)
    await t.answer([APP, OTHER])
    const a = lastAppliedAnswer(c)!
    expect(readStop('a1')).not.toBeNull()
    expect(stateOf(a)).toBe('pending')
    expect(a.results).toBeNull()
    release()
    await act(async () => {
      await appliedResults(a)
    })
    off()
    expect(stateOf(a)).toBe('applicable')
    expect(seen).not.toContain('inconclusive')
  })

  test("a view mounted outside recovery for an app with no key, no T and no entry: 'absent' only after the start-key checks", async () => {
    const c = makeClient()
    mountAppView(c, 'a1')
    const release = locks.hold(lockOf('a1'))
    const t = await begin(c)
    await t.answer([OTHER])
    const a = lastAppliedAnswer(c)!
    expect(stateOf(a)).toBe('pending')
    release()
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('absent')
  })

  test('setQueryData and a restored list change nothing', async () => {
    const c = makeClient()
    await fetchList(c, [APP])
    const key = readStop('a1')
    const epoch = authorityEpoch('a1')
    act(() => {
      c.setQueryData(['apps'], [REDUCED])
    })
    await flushAll()
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(epoch)
    expect(requests()).toBe(1)
  })

  test('confirmedAt moves only on applicable answers and posted codes', async () => {
    const c = makeClient()
    expect(confirmedAt('a1', 'X')).toBeNull()
    const a = await fetchList(c, [APP])
    expect(confirmedAt('a1', 'X')).toBe(a.receivedAt)
    const t = await begin(c)
    applyLoss(c, 'a1', TOKEN, () => false)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(confirmedAt('a1', 'X')).toBe(a.receivedAt)
    await renewConfirmations({ appId: 'a1', approval: 'X', token: TOKEN, at: a.receivedAt + 5 })
    expect(confirmedAt('a1', 'X')).toBe(a.receivedAt + 5)
    await renewConfirmations({ appId: 'a1', approval: 'X', token: TOKEN, at: a.receivedAt - 5 })
    expect(confirmedAt('a1', 'X')).toBe(a.receivedAt + 5)
  })

  test('a component sees pending, then applicable, after the writes finish', async () => {
    const c = makeClient()
    const release = locks.hold(lockOf('a1'))
    const { result } = renderHook(() => {
      useAnswerSerial(c)
      return stateOf(lastAppliedAnswer(c))
    }, { wrapper: wrapperFor(c) })
    const t = await begin(c)
    await t.answer([APP])
    expect(result.current).toBe('pending')
    release()
    await waitFor(() => expect(result.current).toBe('applicable'))
  })

  test("an invalidation after publication reads 'inconclusive' at once", async () => {
    const c = makeClient()
    const a = await fetchList(c, [APP])
    expect(stateOf(a)).toBe('applicable')
    applyLoss(c, 'a1', TOKEN, () => true)
    expect(stateOf(a)).toBe('inconclusive')
  })

  test('a loss, then the trailing request starts as soon as the first settles, with no timer advanced', async () => {
    vi.useFakeTimers()
    try {
      const c = makeClient()
      seedKey()
      c.setQueryData(['apps'], [APP])
      const done = c.fetchQuery({ ...appListOptions(c), staleTime: 0, retry: false })
      await vi.advanceTimersByTimeAsync(0)
      expect(pending).toHaveLength(1)
      pending[0].resolve([REDUCED])
      await done
      await vi.advanceTimersByTimeAsync(0)
      expect(pending).toHaveLength(2)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('store off', () => {
  test.each(['no locks', 'full storage'] as const)('%s: no key written; the first answer is applicable and sets T', async (mode) => {
    if (mode === 'no locks') {
      removeLocks()
    } else {
      const setItem = Storage.prototype.setItem
      vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, k: string, v: string) {
        if (k.startsWith('econumo-app-stop:')) {
          throw new DOMException('full', 'QuotaExceededError')
        }
        setItem.call(this, k, v)
      })
    }
    const c = makeClient()
    const a = await fetchList(c, [APP])
    expect(readStop('a1')).toBeNull()
    expect(stateOf(a)).toBe('applicable')
    expect(trustedAuthority('a1')).toEqual(fieldsOf(APP))
  })

  test.each(['applied', 'cancelled'] as const)('a reduced grant: the first answer (%s) invalidates against T, the next fresh one is applicable with the reduced grant', async (kind) => {
    removeLocks()
    const c = makeClient()
    await fetchList(c, [APP])
    const t = kind === 'applied' ? await begin(c) : await beginCancelled(c)
    await t.answer([REDUCED])
    expect(trustedAuthority('a1')).toBeNull()
    const next = await trailing(2)
    await next.answer([REDUCED])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('applicable')
    expect(trustedAuthority('a1')).toEqual(fieldsOf(REDUCED))
  })

  test("a permission gain mutation moves the epoch: the earlier list answer reads 'inconclusive'", async () => {
    removeLocks()
    const c = makeClient()
    const a = await fetchList(c, [APP])
    const ctx = mutationContext(['a1'])!
    await applyMutationAnswer(c, GAIN, ctx)
    expect(trustedAuthority('a1')).toEqual(fieldsOf(GAIN))
    expect(stateOf(a)).toBe('inconclusive')
  })

  test('an older answer started before the mutation cannot overwrite T', async () => {
    removeLocks()
    const c = makeClient()
    await fetchList(c, [APP])
    const t = await begin(c)
    await applyMutationAnswer(c, GAIN, mutationContext(['a1'])!)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(grantOf(trustedAuthority('a1') ?? fieldsOf(GAIN))).toBe(grantOf(fieldsOf(GAIN)))
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
  })

  test("a permission mutation followed by a failed refetch leaves the app 'inconclusive'", async () => {
    removeLocks()
    const c = makeClient()
    await fetchList(c, [APP])
    await applyMutationAnswer(c, GAIN, mutationContext(['a1'])!)
    const next = await trailing(1)
    await next.fail()
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
  })

  test('a token-bound launcher override is cleared by a loss', () => {
    removeLocks()
    const c = makeClient()
    setLauncherOverride('a1', 'Live', null)
    expect(useLauncherOverrides.getState().texts).toHaveProperty('a1')
    applyLoss(c, 'a1', TOKEN, () => true)
    expect(useLauncherOverrides.getState().texts).not.toHaveProperty('a1')
  })
})

describe('renewals', () => {
  let hash: string

  function record(app: AppDto, over: Partial<SavedRecord> = {}): SavedRecord {
    return {
      userId: 'u1', issuer: appsIssuer(), appId: app.id, origin: app.origin, approval: app.approval ?? '',
      permissions: [...app.permissions], granted: [...app.granted], offline: true, session: hash,
      stop: readStop(app.id)!.id, repair: readRepair(app.id)!,
      launcher: { name: app.name, icon: 'note', origin: app.origin, page: '/', isGlobal: true, notForServer: false, logo: '' },
      data: 'data', savedAt: Date.now() - 10_000, confirmedAt: Date.now() - 10_000, suspect: false, ...over,
    }
  }

  const rowOf = async (appId: string) => {
    const r = await readRecord({ userId: 'u1', issuer: appsIssuer(), appId }, Date.now())
    return r === 'unavailable' ? null : r
  }

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    hash = (await ensureSessionHash())!
    for (const app of [APP, OTHER]) {
      await ensureAppKeys(app.id, fieldsOf(app), { token: TOKEN, epoch: authorityEpoch(app.id) })
    }
  })

  test('an applicable answer renews confirmedAt of every current record with that approval, also of an app not opened here, at receivedAt', async () => {
    expect(await putRecord(record(APP), () => true)).toBe('stored')
    expect(await putRecord(record(OTHER), () => true)).toBe('stored')
    const c = makeClient()
    const a = await fetchList(c, [APP, OTHER])
    await waitFor(async () => expect((await rowOf('b2'))?.confirmedAt).toBe(a.receivedAt))
    expect((await rowOf('a1'))?.confirmedAt).toBe(a.receivedAt)
  })

  test('never backwards; an expired or foreign row is not renewed', async () => {
    const later = Date.now() + 60_000
    expect(await putRecord(record(APP, { confirmedAt: later - 1 }), () => true)).toBe('stored')
    expect(await putRecord(record(OTHER, { approval: 'other' }), () => true)).toBe('stored')
    await renewConfirmations({ appId: 'a1', approval: 'X', token: TOKEN, at: later - 30_000 })
    await renewConfirmations({ appId: 'b2', approval: 'M', token: TOKEN, at: Date.now() })
    await renewConfirmations({ appId: 'a1', approval: 'X', token: 'other', at: Date.now() })
    expect((await rowOf('a1'))?.confirmedAt).toBe(later - 1)
    expect((await rowOf('b2'))?.confirmedAt).toBeLessThan(Date.now() - 5_000)
  })

  test('onConfirmed fires for a running frame', async () => {
    const seen: Array<[string, number]> = []
    const off = onConfirmed('a1', (approval, at) => seen.push([approval, at]))
    const c = makeClient()
    const a = await fetchList(c, [APP])
    off()
    expect(seen).toEqual([['X', a.receivedAt]])
  })
})

describe('removals', () => {
  test('a removal takes the key only while its approval is exactly the returned one, and its origin when known', () => {
    const c = makeClient()
    seedKey({ ...APP, approval: 'Y' })
    applyRemoval(c, { appId: 'a1', approval: 'X' }, null, mutationContext(['a1'])!)
    expect(readStop('a1')).not.toBeNull()
    applyRemoval(c, { appId: 'a1', approval: 'Y' }, 'https://elsewhere.example.test', mutationContext(['a1'])!)
    expect(readStop('a1')).not.toBeNull()
    applyRemoval(c, { appId: 'a1', approval: 'Y' }, APP.origin, mutationContext(['a1'])!)
    expect(readStop('a1')).toBeNull()
  })

  test('appId "" does nothing; another session does nothing', () => {
    const c = makeClient()
    const key = seedKey()
    const before = authorityEpoch('a1')
    applyRemoval(c, { appId: '', approval: '' }, null, mutationContext('all')!)
    expect(authorityEpoch('a1')).toBe(before)
    const ctx = mutationContext(['a1'])!
    setToken('tok-2', 'u1')
    seedKey()
    const kept = readStop('a1')
    applyRemoval(c, { appId: 'a1', approval: 'X' }, null, ctx)
    expect(readStop('a1')).toEqual(kept)
    expect(key.id).not.toBe(kept!.id)
  })

  test.each(['uninstall', 'revoke', 'refusal'] as const)("%s before any mount leaves no key and the next answer reads 'absent'", async (kind) => {
    const c = makeClient()
    await fetchList(c, [APP])
    expect(readStop('a1')).not.toBeNull()
    const removal: AppRemovalDto = { appId: 'a1', approval: 'X' }
    if (kind === 'uninstall') {
      vi.mocked(uninstallApp).mockResolvedValue(removal)
      const { result } = renderHook(() => useAppUninstall(), { wrapper: wrapperFor(c) })
      await act(() => result.current.mutateAsync({ id: 'a1', isGlobal: true }))
    } else if (kind === 'revoke') {
      vi.mocked(revokeConnectedApp).mockResolvedValue(removal)
      const { result } = renderHook(() => useRevokeConnectedApp(), { wrapper: wrapperFor(c) })
      await act(() => result.current.mutateAsync('a1'))
    } else {
      applyRefusal(c, 'a1', 'not_installed', { token: TOKEN, access: accessOf(fieldsOf(APP)) })
    }
    expect(readStop('a1')).toBeNull()
    const next = await trailing(1)
    await next.answer([])
    const a = lastAppliedAnswer(c)!
    await act(async () => {
      await appliedResults(a)
    })
    expect(stateOf(a)).toBe('absent')
  })
})

describe('code answers', () => {
  const frameOf = () => ({ token: TOKEN, frameApproval: 'X', frameOrigin: APP.origin, firstMaterialization: false })

  test("a code with another approval than the frame's effective one removes a key of the frame's approval", () => {
    const c = makeClient()
    seedKey()
    applyCodeAnswer(c, 'a1', 'Y', frameOf())
    expect(readStop('a1')).toBeNull()
  })

  test('a code naming Y after settings established Y in this tab leaves the key alone', () => {
    const c = makeClient()
    const y = seedKey({ ...APP, approval: 'Y' })
    applyCodeAnswer(c, 'a1', 'Y', frameOf())
    expect(readStop('a1')).toEqual(y)
  })

  test('a late code answer, never posted, still applies', () => {
    const c = makeClient()
    seedKey()
    // the wrapper applies it on receipt, whether or not the frame is still there to post it to
    applyCodeAnswer(c, 'a1', 'Z', frameOf())
    expect(readStop('a1')).toBeNull()
  })

  test("an empty pin's first code does not", () => {
    const c = makeClient()
    const key = seedKey(APP, { approval: '' })
    const before = authorityEpoch('a1')
    applyCodeAnswer(c, 'a1', 'X', { ...frameOf(), frameApproval: '', firstMaterialization: true })
    expect(readStop('a1')).toEqual(key)
    expect(authorityEpoch('a1')).toBe(before)
  })
})

describe('materializeApproval', () => {
  const empty = () => ({ ...fieldsOf(APP), approval: '' })
  const optsFor = (over: Partial<{ deadline: number; stillValid: () => boolean }> = {}) => ({
    deadline: Date.now() + 10_000, epoch: authorityEpoch('a1'), stillValid: () => true, ...over,
  })

  test('moves "" to the approval once, only with the expected fields', async () => {
    seedKey(APP, { approval: '' })
    expect(await materializeApproval('a1', 'X', empty(), TOKEN, optsFor())).toBe('moved')
    expect(readStop('a1')!.approval).toBe('X')
    expect(await materializeApproval('a1', 'X', empty(), TOKEN, optsFor())).toBe('already')
    seedKey(GAIN, { approval: '' })
    expect(await materializeApproval('a1', 'X', empty(), TOKEN, optsFor())).toBe('refused')
  })

  test.each(['past its deadline', 'after a drop', 'with the attempt superseded'] as const)('%s: nothing written', async (why) => {
    seedKey(APP, { approval: '' })
    const drops = dropSerial()
    const opts = why === 'past its deadline'
      ? optsFor({ deadline: Date.now() - 1 })
      : why === 'after a drop'
        ? optsFor({ stillValid: () => dropSerial() === drops })
        : optsFor({ stillValid: () => false })
    if (why === 'after a drop') {
      moveDrop()
    }
    expect(await materializeApproval('a1', 'X', empty(), TOKEN, opts)).toBe('refused')
    expect(readStop('a1')!.approval).toBe('')
  })

  test('the materialization moves no epoch: the next list answer naming that approval is applicable without a write', async () => {
    const c = makeClient()
    seedKey(APP, { approval: '' })
    const before = authorityEpoch('a1')
    expect(await materializeApproval('a1', 'X', empty(), TOKEN, optsFor())).toBe('moved')
    expect(authorityEpoch('a1')).toBe(before)
    const moved = readStop('a1')
    const a = await fetchList(c, [APP])
    expect(stateOf(a)).toBe('applicable')
    expect(readStop('a1')).toEqual(moved)
  })
})

describe('mutations', () => {
  test("a permission gain compares against the context's keys, not the current ones", async () => {
    const c = makeClient()
    seedKey()
    const ctx = mutationContext(['a1'])!
    seedKey(GAIN)
    const sent = requests()
    await applyMutationAnswer(c, GAIN, ctx)
    await flushAll()
    expect(requests()).toBe(sent + 1)
  })

  test('a permission loss invalidates and the refetch establishes the reduced grant', async () => {
    const c = makeClient()
    renderHook(() => useQuery({ ...appListOptions(c), retry: false }), { wrapper: wrapperFor(c) })
    await waitFor(() => expect(requests()).toBe(1))
    await transport(0).answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    vi.mocked(setAppPermissions).mockResolvedValue(REDUCED)
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper: wrapperFor(c) })
    // not awaited: the hook's invalidation waits for the refetch answered below
    act(() => result.current.mutate({ id: 'a1', permissions: APP.permissions, permission: 'notifications', on: false }))
    await waitFor(() => expect(readStop('a1')).toBeNull())
    const next = await trailing(1)
    await next.answer([REDUCED])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    expect(grantOf(readStop('a1')!)).toBe(grantOf(fieldsOf(REDUCED)))
  })

  test('install by address and Connected apps revoke snapshot every key', async () => {
    seedKey()
    seedKey(OTHER)
    expect([...mutationContext('all')!.keys.keys()].sort()).toEqual(['a1', 'b2'])
    const c = makeClient()
    vi.mocked(installApp).mockResolvedValue(APP)
    const before = authorityEpoch('a1')
    const { result } = renderHook(() => useAppInstall(), { wrapper: wrapperFor(c) })
    await act(() => result.current.mutateAsync({ url: APP.origin, permissions: APP.permissions, grant: [] }))
    // an unchanged grant compared against the snapshot taken before the request
    expect(authorityEpoch('a1')).toBe(before)
  })

  test('the existing AppSession guards still drop an answer of another session', async () => {
    const c = makeClient()
    let finish: (app: AppDto) => void = () => {}
    vi.mocked(setAppPermissions).mockImplementation(() => new Promise((r) => {
      finish = r
    }))
    const onSuccess = vi.fn()
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper: wrapperFor(c) })
    act(() => result.current.mutate({ id: 'a1', permissions: APP.permissions, permission: 'write', on: true }, { onSuccess }))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    setToken('tok-2', 'u1')
    finish(GAIN)
    await flushAll()
    expect(onSuccess).not.toHaveBeenCalled()
    expect(readStop('a1')).toBeNull()
    expect(trustedAuthority('a1')).toBeNull()
  })

  test('TData, .data and mutateAsync are unchanged for every app mutation', () => {
    const c = makeClient()
    const { result } = renderHook(() => ({
      install: useAppInstall(), approve: useAppApprove(), update: useAppUpdate(), uninstall: useAppUninstall(), order: useAppOrder(),
      notify: useSetAppNotify(), permissions: useSetAppPermissions(), preview: usePreviewApp(), dismiss: useDismissAppNotification(),
    }), { wrapper: wrapperFor(c) })
    expectTypeOf(result.current.install.data).toEqualTypeOf<AppDto | undefined>()
    expectTypeOf(result.current.approve.mutateAsync).returns.toEqualTypeOf<Promise<AppDto>>()
    expectTypeOf(result.current.update.data).toEqualTypeOf<AppDto | undefined>()
    expectTypeOf(result.current.uninstall.mutateAsync).returns.toEqualTypeOf<Promise<AppRemovalDto>>()
    expectTypeOf(result.current.order.mutateAsync).returns.toEqualTypeOf<Promise<void>>()
    expectTypeOf(result.current.notify.data).toEqualTypeOf<AppDto | undefined>()
    expectTypeOf(result.current.permissions.mutateAsync).returns.toEqualTypeOf<Promise<AppDto>>()
    expectTypeOf(result.current.preview).toMatchTypeOf<UseMutationResult<AppPreviewDto, unknown, string, unknown>>()
    expectTypeOf(result.current.dismiss.mutateAsync).returns.toEqualTypeOf<Promise<void>>()
    void approveApp
    void updateApp
    void setAppOrder
    void previewApp
  })

  test('a context is consumed once', () => {
    const ctx = mutationContext(['a1'])!
    const entry = { ...APP }
    rememberAppContext(entry, ctx)
    expect(takeAppContext(entry)).toBe(ctx)
    expect(takeAppContext(entry)).toBeNull()
  })

  test('a null token at capture does no authority work', () => {
    removeToken()
    expect(getToken()).toBeNull()
    expect(mutationContext(['a1'])).toBeNull()
    expect(mutationContext('all')).toBeNull()
  })

  test("useSetAppNotify's cached no-op answer moves nothing", async () => {
    const c = makeClient()
    const quiet = { ...APP, granted: ['read' as const] }
    await fetchList(c, [quiet])
    const before = authorityEpoch('a1')
    const key = readStop('a1')
    const { result } = renderHook(() => useSetAppNotify(), { wrapper: wrapperFor(c) })
    await act(() => result.current.mutateAsync({ id: 'a1', permissions: APP.permissions, send: false, dot: false, status: false }))
    expect(setAppPermissions).not.toHaveBeenCalled()
    expect(authorityEpoch('a1')).toBe(before)
    expect(readStop('a1')).toEqual(key)
  })
})

describe('launcher text hold', () => {
  test('a loss holds the launcher text until the next applicable answer', async () => {
    const c = makeClient()
    await fetchList(c, [APP])
    expect(launcherTextHeld('a1')).toBe(false)
    applyLoss(c, 'a1', TOKEN, () => false)
    expect(launcherTextHeld('a1')).toBe(true)
    await fetchList(c, [APP])
    expect(launcherTextHeld('a1')).toBe(false)
  })

  test('a stop move holds the launcher text until the next applicable answer', async () => {
    const c = makeClient()
    await fetchList(c, [APP])
    seedKey()
    expect(launcherTextHeld('a1')).toBe(true)
    await fetchList(c, [APP])
    expect(launcherTextHeld('a1')).toBe(false)
    clearLauncherOverride('a1')
  })
})

describe('fix round 1', () => {
  test.each(['store on', 'store off'] as const)('%s: an eligible answer during a pending deletion establishes nothing and asks for no fresh list', async (mode) => {
    if (mode === 'store off') {
      removeLocks()
    }
    const c = makeClient()
    const end = beginDeletionPending(TOKEN)
    try {
      const t = await begin(c)
      await t.answer([APP])
      const a = lastAppliedAnswer(c)!
      await act(async () => {
        await appliedResults(a)
      })
      await flushAll(20)
      expect(requests()).toBe(1)
      expect(readStop('a1')).toBeNull()
      expect(trustedAuthority('a1')).toBeNull()
      expect(stateOf(a)).toBe('inconclusive')
    } finally {
      end()
    }
  })

  test('a mutation answer applied after a session change behind the lock runs none of its callbacks', async () => {
    const c = makeClient()
    c.setQueryData(['apps'], [APP])
    vi.mocked(setAppPermissions).mockResolvedValue(GAIN)
    const release = locks.hold(lockOf('a1'))
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper: wrapperFor(c) })
    act(() => result.current.mutate({ id: 'a1', permissions: APP.permissions, permission: 'write', on: true }))
    await waitFor(() => expect(setAppPermissions).toHaveBeenCalled())
    await flushAll()
    setToken('tok-2', 'u1')
    release()
    await flushAll(20)
    expect(c.getQueryData<AppDto[]>(['apps'])?.[0]?.granted).not.toEqual(GAIN.granted)
  })

  test('a mutation answer revoking an app with nothing held moves the epoch: an older list in flight establishes nothing', async () => {
    const c = makeClient()
    const t = await begin(c)
    const ctx = mutationContext(['a1'])!
    const before = authorityEpoch('a1')
    await applyMutationAnswer(c, { ...APP, isApproved: false }, ctx, { refetch: false })
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(readStop('a1')).toBeNull()
    expect(trustedAuthority('a1')).toBeNull()
    expect(stateOf(lastAppliedAnswer(c))).not.toBe('applicable')
  })

  test.each(['key', 'T'] as const)("a list answer naming Y over a %s of '' writes Y and moves the epoch", async (holder) => {
    if (holder === 'T') {
      removeLocks()
      turnSavedStoreOff()
      setTrustedAuthority('a1', { ...fieldsOf(APP), approval: '' })
    } else {
      seedKey(APP, { approval: '' })
    }
    const c = makeClient()
    const before = authorityEpoch('a1')
    const a = await fetchList(c, [APP])
    expect(stateOf(a)).toBe('applicable')
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
    expect((holder === 'key' ? readStop('a1') : trustedAuthority('a1'))!.approval).toBe('X')
  })

  test('a mutation loss with refetch off sends exactly one request, the hook\'s own', async () => {
    const c = makeClient()
    renderHook(() => useQuery({ ...appListOptions(c), retry: false }), { wrapper: wrapperFor(c) })
    await waitFor(() => expect(requests()).toBe(1))
    await transport(0).answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(readStop('a1')).not.toBeNull()
    vi.mocked(setAppPermissions).mockResolvedValue(REDUCED)
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper: wrapperFor(c) })
    act(() => result.current.mutate({ id: 'a1', permissions: APP.permissions, permission: 'notifications', on: false }))
    await waitFor(() => expect(readStop('a1')).toBeNull())
    await flushAll(20)
    expect(requests()).toBe(2)
  })

  test('a failed confirmation renewal neither rejects the applied results nor escapes unhandled', async () => {
    vi.mocked(renewConfirmedAt).mockRejectedValueOnce(new Error('renewal failed'))
    const c = makeClient()
    const a = await fetchList(c, [APP])
    expect(renewConfirmedAt).toHaveBeenCalled()
    expect(stateOf(a)).toBe('applicable')
  })
})

describe('fix round 2', () => {
  test('a refused deletion asks for the list again, and the app it held back becomes applicable', async () => {
    const c = makeClient()
    const end = beginDeletionPending(TOKEN)
    const t = await begin(c)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    await flushAll()
    expect(requests()).toBe(1)
    act(() => end(false))
    const next = await trailing(1)
    await next.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    expect(readStop('a1')).not.toBeNull()
  })

  test('a deletion refused before any answer was held back still asks for the list again', async () => {
    const c = makeClient()
    const t = await begin(c)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    await flushAll()
    expect(requests()).toBe(1)
    // DeleteDataPage removed every stop key; the 400 or 429 came back at once
    const end = beginDeletionPending(TOKEN)
    act(() => end(false))
    const next = await trailing(1)
    await next.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(readStop('a1')).not.toBeNull()
  })

  test('a cancelled request from before the approval answering after the approved answer: a fresh list is asked for, and the app is applicable again', async () => {
    const c = makeClient()
    // started while the app was not yet approved; a refetch cancels it, its transport goes on
    const stale = await beginCancelled(c)
    const fresh = await begin(c)
    await fresh.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    const before = pending.length
    await stale.answer([{ ...APP, isApproved: false, granted: [], approval: '' }])
    await flushAll()
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
    const next = await trailing(before)
    await next.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
  })

  test('a scheduled deletion asks for nothing', async () => {
    const c = makeClient()
    const end = beginDeletionPending(TOKEN)
    const t = await begin(c)
    await t.answer([APP])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    act(() => end(true))
    await flushAll(20)
    expect(requests()).toBe(1)
  })

  test('a deletion beginning while the answer waits for the lock: the store-off check refuses T and asks for nothing', async () => {
    const c = makeClient()
    seedKey()
    const release = locks.hold(lockOf('a1'))
    let end = () => {}
    try {
      const t = await begin(c)
      await t.answer([APP])
      end = beginDeletionPending(TOKEN)
      await act(async () => {
        await appliedResults(lastAppliedAnswer(c)!)
      })
      await flushAll(20)
      expect(trustedAuthority('a1')).toBeNull()
      expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
      expect(requests()).toBe(1)
    } finally {
      end()
      release()
    }
  })
})

describe('fix round 3: evidence older than the holder', () => {
  test('a poll starts, a grant is added, the old poll answers: the new key stays, the epoch moves, a fresh answer settles it', async () => {
    const c = makeClient()
    await fetchList(c, [APP])
    const stale = await beginCancelled(c)
    await applyMutationAnswer(c, GAIN, mutationContext(['a1'])!, { refetch: false })
    const gained = readStop('a1')!
    expect(grantOf(gained)).toBe(grantOf(fieldsOf(GAIN)))
    await fetchList(c, [GAIN])
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
    const before = authorityEpoch('a1')
    const at = pending.length
    await stale.answer([APP])
    expect(readStop('a1')).toEqual(gained)
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
    expect(stateOf(lastAppliedAnswer(c))).toBe('inconclusive')
    const next = await trailing(at)
    await next.answer([GAIN])
    await act(async () => {
      await appliedResults(lastAppliedAnswer(c)!)
    })
    expect(readStop('a1')).toEqual(gained)
    expect(stateOf(lastAppliedAnswer(c))).toBe('applicable')
  })

  test('store off, the same sequence: T stays, the epoch moves', async () => {
    removeLocks()
    turnSavedStoreOff()
    const c = makeClient()
    await fetchList(c, [APP])
    const stale = await beginCancelled(c)
    await applyMutationAnswer(c, GAIN, mutationContext(['a1'])!, { refetch: false })
    const before = authorityEpoch('a1')
    await stale.answer([APP])
    expect(trustedAuthority('a1')).toEqual(fieldsOf(GAIN))
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
  })

  test("a loss against the key held at the start also removes the key save(null) wrote in its place", async () => {
    const c = makeClient()
    const key = seedKey()
    const t = await beginCancelled(c)
    const w = await withdrawStop('a1', 'frame-1', { token: TOKEN, epoch: authorityEpoch('a1') })
    expect(w.result).toBe('written')
    expect(readStop('a1')!.id).not.toBe(key.id)
    await t.answer([REDUCED])
    expect(readStop('a1')).toBeNull()
  })

  test('a mutation answer that lost nothing since its own start leaves a key written meanwhile', async () => {
    const c = makeClient()
    seedKey()
    const ctx = mutationContext(['a1'])!
    const newer = seedKey(GAIN)
    const before = authorityEpoch('a1')
    await applyMutationAnswer(c, APP, ctx, { refetch: false })
    expect(readStop('a1')).toEqual(newer)
    expect(authorityEpoch('a1')).toBeGreaterThan(before)
  })

  test('a mutation answer that is a loss against the key at its start removes it', async () => {
    const c = makeClient()
    seedKey()
    await applyMutationAnswer(c, REDUCED, mutationContext(['a1'])!, { refetch: false })
    expect(readStop('a1')).toBeNull()
  })
})
