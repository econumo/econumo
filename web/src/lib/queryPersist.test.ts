import { waitFor } from '@testing-library/react'
import { AxiosError, type AxiosResponse } from 'axios'
import { dehydrate, hashKey, hydrate, QueryClient } from '@tanstack/react-query'
import { persistQueryClientRestore, persistQueryClientSubscribe } from '@tanstack/react-query-persist-client'
import { IDBFactory } from 'fake-indexeddb'
import { fixtureAccounts, fixtureOwner, fixtureUser } from '@/test/fixtures'
import { installTransactionTracking, resetRevisions } from '@/features/transactions/revisionTracking'
import { delayTransactionCompletion } from '@/test/idbDelay'
import { queryKeys } from '@/app/queryKeys'
import { createAppQueryClient } from './appQueryClient'
import { resetDbForTests } from './db'
import { rememberedEmail } from './config'
import { createKey, loadStoredKey } from './importCrypto'
import { QUERY_CACHE_KEY, clearPersistedQueryCache, createPersistOptions } from './queryPersist'
import { removeToken, setToken } from './storage'
import { retireSession } from './retiredSession'
import { expireSession } from '@/api/client'
import { endAppsSession, installAppsSessionListener, uninstallAppsSessionListenerForTests } from '@/features/apps/session'
import { installAnswerWatch, lastAppliedAnswer, listSessionOf, registerRestoredStamp } from '@/features/apps/listAnswer'
import { appListOptions } from '@/features/apps/appListQuery'
import { useAppInstall } from '@/features/apps/queries'
import { ensureSessionHash, hashToken } from '@/features/apps/sessionHash'
import { getAppList, installApp } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { act, renderHook } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createElement, type ReactNode } from 'react'
import { endAuditSession, installAuditSessionListener, uninstallAuditSessionListenerForTests } from '@/features/audit/session'
import { STORE_TIMEOUT_MS, loadBuckets, putBuckets, putSnapshot, resetTransactionStoreForTests, storeBuster, storeEpoch, tryLoadStored, type Bucket } from './transactionStore'

vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
  installApp: vi.fn(),
}))

// A list fetched in a session (or restored under one) carries its stamp; only such a list is persisted.
function stamped<T extends object[]>(list: T, session = 'session-hash'): T {
  registerRestoredStamp(list as never, session)
  return list
}

// nothing is persisted signed out
function signedIn() {
  localStorage.clear()
  localStorage.setItem('token', 'eco_ses_test')
  localStorage.setItem('sessionUserId', fixtureUser.id)
}

function defaultRetry(): (failureCount: number, error: unknown) => boolean {
  const retry = createAppQueryClient().getDefaultOptions().queries?.retry
  if (typeof retry !== 'function') {
    throw new Error('expected the default query retry to be a function')
  }
  return retry as (failureCount: number, error: unknown) => boolean
}

it('retries without limit while the backend is unreachable (network error, no response)', () => {
  const retry = defaultRetry()
  const networkError = new AxiosError('Network Error', 'ERR_NETWORK')
  expect(retry(1, networkError)).toBe(true)
  expect(retry(50, networkError)).toBe(true)
})

it('keeps the three-attempt default for HTTP errors', () => {
  const retry = defaultRetry()
  const httpError = new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, {
    status: 500,
  } as AxiosResponse)
  expect(retry(2, httpError)).toBe(true)
  expect(retry(3, httpError)).toBe(false)
})

it('keeps the three-attempt default for non-axios errors', () => {
  const retry = defaultRetry()
  const plainError = new Error('boom')
  expect(retry(2, plainError)).toBe(true)
  expect(retry(3, plainError)).toBe(false)
})

it('never persists an authorization request', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: ['authserver', 'authorization-request', {}], state: { status: 'success' } })).toBe(false)
  expect(should({ queryKey: ['accounts'], state: { status: 'success' } })).toBe(true)
  expect(should({ queryKey: ['accounts'], state: { status: 'error' } })).toBe(false)
})

it('never persists a paused write: a login waiting for the network holds the password', () => {
  const client = new QueryClient()
  client.getMutationCache().build(client, {}, {
    context: undefined, data: undefined, error: null, failureCount: 0, failureReason: null,
    isPaused: true, status: 'pending', submittedAt: 1, variables: { password: 'secret' },
  })
  expect(dehydrate(client).mutations).toHaveLength(1)
  expect(dehydrate(client, createPersistOptions().dehydrateOptions).mutations).toEqual([])
})

it('never persists the transactions list: it lives in IndexedDB', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: ['transactions'], state: { status: 'success' } })).toBe(false)
})

it('never persists the app notification list', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: ['appNotifications'], state: { status: 'success', data: { items: [], apps: {} } } })).toBe(false)
})

it('persists a report of up to 37 months and leaves longer ones out', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  const months = (n: number) => ({ months: Array.from({ length: n }, (_, i) => String(i)) })
  for (const key of [['reportFlow', 'mine', '', '', ''], ['reportNetWorth', 'b1', '', '', '']]) {
    expect(should({ queryKey: key, state: { status: 'success', data: months(37) } })).toBe(true)
    expect(should({ queryKey: key, state: { status: 'success', data: months(38) } })).toBe(false)
    expect(should({ queryKey: key, state: { status: 'success', data: months(240) } })).toBe(false)
  }
  expect(should({ queryKey: ['accounts'], state: { status: 'success', data: months(240) } })).toBe(true)
})

describe('restoring the stored transactions', () => {
  beforeEach(() => {
    localStorage.clear()
    window.econumoConfig = {}
    globalThis.indexedDB = new IDBFactory()
    resetDbForTests()
    resetTransactionStoreForTests()
    resetRevisions()
    localStorage.setItem('token', 'eco_ses_test')
    localStorage.setItem('sessionUserId', fixtureUser.id)
  })

  afterEach(() => resetRevisions())

  const row = (id: string, accountId: string) => ({
    id, type: 'expense', accountId, accountRecipientId: null, amount: '1', amountRecipient: '1',
    categoryId: null, description: id, payeeId: null, tagId: null, labelIds: [], date: '2026-07-01 00:00:00',
    recurringId: null, isImported: 0, isAiAssigned: 0, authorId: fixtureOwner.id,
  })
  const bucket = (accountId: string, ids: string[]): Bucket =>
    ({ accountId, revision: 1, items: ids.map((id) => row(id, accountId)), authors: [fixtureOwner] }) as Bucket

  function snapshot(data: Record<string, unknown>, timestamp = Date.now(), owner = fixtureUser.id) {
    const queries = Object.entries(data).map(([key, value]) => ({
      queryKey: [key],
      queryHash: hashKey([key]),
      state: { data: value, dataUpdatedAt: timestamp, status: 'success' },
    }))
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      buster: createPersistOptions().buster,
      timestamp,
      owner,
      clientState: { queries, mutations: [] },
    }))
  }

  async function restoredTransactions() {
    const restored = await createPersistOptions().persister.restoreClient()
    const query = restored?.clientState.queries.find((q) => q.queryHash === hashKey(['transactions']))
    return query?.state as { data: { id: string }[]; dataUpdatedAt: number; status: string } | undefined
  }

  it('adds the buckets of the snapshot accounts as a restored query', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('a2', ['t2']), bucket('gone', ['t3'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts }, 1_000_000)
    vi.spyOn(Date, 'now').mockReturnValue(1_000_500)
    try {
      const state = await restoredTransactions()
      expect(state?.status).toBe('success')
      expect(state?.dataUpdatedAt).toBe(1_000_000)
      expect(state?.data.map((t) => t.id).sort()).toEqual(['t1', 't2'])
    } finally {
      vi.restoreAllMocks()
    }
  })

  it('drops the stored buckets of accounts the snapshot no longer lists', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('gone', ['t3'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
    await vi.waitFor(async () => expect([...(await loadBuckets(fixtureUser.id)).keys()]).toEqual(['a1']))
  })

  it('leaves out an account whose share invite is still pending', async () => {
    const pending = {
      ...fixtureAccounts[0], id: 'a-invite', owner: { id: 'u9', name: 'Bo', avatar: 'face:emerald' },
      sharedAccess: [{ user: { id: fixtureUser.id, name: 'Ada', avatar: 'face:emerald' }, role: 'user', isAccepted: 0 }],
    }
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('a-invite', ['t9'])])
    snapshot({ user: fixtureUser, accounts: [...fixtureAccounts, pending] })
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
  })

  it('without the user in the snapshot, filters by its accounts for the store\'s owner', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('gone', ['t3'])])
    snapshot({ accounts: fixtureAccounts })
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
  })

  it('without the accounts in the snapshot, shows every stored bucket', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('gone', ['t3'])])
    snapshot({ user: fixtureUser })
    expect((await restoredTransactions())?.data.map((t) => t.id).sort()).toEqual(['t1', 't3'])
  })

  it('seeds from the store when the snapshot has expired, and keeps the snapshot', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts }, Date.now() - 25 * 60 * 60 * 1000)
    const restored = await createPersistOptions().persister.restoreClient()
    // the provider discards a snapshot older than maxAge; this one must survive it
    expect(Date.now() - restored!.timestamp).toBeLessThan(createPersistOptions().maxAge)
    expect(restored!.buster).toBe(createPersistOptions().buster)
    expect(restored!.clientState.queries.map((q) => q.queryKey)).toEqual([['user'], ['accounts'], ['transactions']])
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
  })

  it('seeds from the store alone when there is no snapshot', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(2_000_000)
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('a2', ['t2'])])
    vi.mocked(Date.now).mockReturnValue(3_000_000)
    try {
      const restored = await createPersistOptions().persister.restoreClient()
      expect(restored!.timestamp).toBe(3_000_000)
      expect(restored!.buster).toBe(createPersistOptions().buster)
      expect(restored!.clientState.queries.map((q) => q.queryKey)).toEqual([['transactions']])
      const state = await restoredTransactions()
      expect(state?.data.map((t) => t.id).sort()).toEqual(['t1', 't2'])
      // when the buckets were last written
      expect(state?.dataUpdatedAt).toBe(2_000_000)
    } finally {
      vi.restoreAllMocks()
    }
  })

  it('without a localStorage snapshot, restores the copy kept in IndexedDB', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1']), bucket('gone', ['t2'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    const copy = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as unknown
    await putSnapshot(fixtureUser.id, copy)
    localStorage.removeItem(QUERY_CACHE_KEY)
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey)).toEqual([['user'], ['accounts'], ['transactions']])
    // filtered by the copy's accounts, like a localStorage snapshot
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
  })

  it('passes over a snapshot cut down to fit for the complete IndexedDB copy of the same write', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts, payees: [{ id: 'p1', name: 'Corner Coffee' }] }, 1_000_000)
    const full = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as { clientState: { queries: { queryKey: unknown[] }[] } }
    await putSnapshot(fixtureUser.id, full)
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      ...full, truncated: true, clientState: { ...full.clientState, queries: full.clientState.queries.filter((q) => q.queryKey[0] !== 'payees') },
    }))
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey[0])).toContain('payees')
  })

  it('restores the complete IndexedDB copy over a cut-down snapshot also with no transactions stored', async () => {
    snapshot({ user: fixtureUser, accounts: fixtureAccounts, payees: [{ id: 'p1', name: 'Corner Coffee' }] }, 1_000_000)
    const full = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as { clientState: { queries: { queryKey: unknown[] }[] } }
    await putSnapshot(fixtureUser.id, full)
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      ...full, truncated: true, clientState: { ...full.clientState, queries: full.clientState.queries.filter((q) => q.queryKey[0] !== 'payees') },
    }))
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey[0])).toContain('payees')
  })

  it('never restores an IndexedDB copy that names another user over a cut-down snapshot', async () => {
    snapshot({ user: fixtureUser, accounts: fixtureAccounts }, 1_000_000)
    const full = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as { clientState: { queries: { queryKey: unknown[]; state: { data: unknown } }[] } }
    const otherUsers = {
      ...full,
      clientState: { ...full.clientState, queries: full.clientState.queries.map((q) => (q.queryKey[0] === 'user' ? { ...q, state: { ...q.state, data: { ...fixtureUser, id: 'someone-else' } } } : q)) },
    }
    await putSnapshot(fixtureUser.id, otherUsers)
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      ...full, truncated: true, clientState: { ...full.clientState, queries: full.clientState.queries.filter((q) => q.queryKey[0] !== 'accounts') },
    }))
    const restored = await createPersistOptions().persister.restoreClient()
    const user = restored?.clientState.queries.find((q) => q.queryKey[0] === 'user')?.state.data as { id: string } | undefined
    expect(user?.id).toBe(fixtureUser.id)
    expect(restored!.clientState.queries.map((q) => q.queryKey[0])).not.toContain('accounts')
  })

  it('keeps a cut-down snapshot newer than the IndexedDB copy', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts, payees: [{ id: 'p1', name: 'Corner Coffee' }] }, 1_000_000)
    const full = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as { timestamp: number; clientState: { queries: { queryKey: unknown[] }[] } }
    await putSnapshot(fixtureUser.id, full)
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      ...full, timestamp: 2_000_000, truncated: true, clientState: { ...full.clientState, queries: full.clientState.queries.filter((q) => q.queryKey[0] !== 'payees') },
    }))
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey[0])).not.toContain('payees')
  })

  it('ignores an IndexedDB copy of another release', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    const copy = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as Record<string, unknown>
    await putSnapshot(fixtureUser.id, { ...copy, buster: 'older' })
    localStorage.removeItem(QUERY_CACHE_KEY)
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey)).toEqual([['transactions']])
  })

  it('persisting also copies the snapshot into IndexedDB for the session\'s user', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    const client = { buster: createPersistOptions().buster, timestamp: 5, clientState: { queries: [], mutations: [] } }
    await createPersistOptions({ throttleTime: 0 }).persister.persistClient(client)
    await waitFor(async () => expect((await tryLoadStored())?.snapshot).toEqual({ ...client, owner: fixtureUser.id }))
  })

  it('a snapshot of another release is dropped, and the store still seeds', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    const raw = JSON.parse(localStorage.getItem(QUERY_CACHE_KEY)!) as { buster: string }
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({ ...raw, buster: 'older' }))
    const restored = await createPersistOptions().persister.restoreClient()
    expect(restored!.clientState.queries.map((q) => q.queryKey)).toEqual([['transactions']])
    expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
  })

  it('seeds nothing without a session token', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    localStorage.removeItem('token')
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    expect(await restoredTransactions()).toBeUndefined()
    localStorage.removeItem(QUERY_CACHE_KEY)
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
  })

  it('seeds nothing when the store belongs to another user than the session', async () => {
    // A's data is still on disk: B's sign-in clear never got through a stalled IndexedDB
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    localStorage.setItem('sessionUserId', 'u-b')
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
    snapshot({ accounts: fixtureAccounts })
    expect(await restoredTransactions()).toBeUndefined()
  })

  it('seeds nothing while the session\'s user is unknown', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    localStorage.removeItem('sessionUserId')
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
  })

  it('seeds nothing when the snapshot belongs to another user than the store', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: { ...fixtureUser, id: 'u2' }, accounts: fixtureAccounts })
    expect(await restoredTransactions()).toBeUndefined()
  })

  it('seeds nothing from the store of another build', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    window.econumoConfig = { VERSION: 'next' }
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    expect(await restoredTransactions()).toBeUndefined()
  })

  it('restores nothing written by another build of the same version', async () => {
    window.econumoConfig = { VERSION: 'dev', VERSION_REF: 'aaa' }
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    window.econumoConfig = { VERSION: 'dev', VERSION_REF: 'bbb' }
    expect(await restoredTransactions()).toBeUndefined()
  })

  it('seeds nothing when the snapshot accounts carry no revisions (an older server)', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts.map(({ transactionsRevision: _r, ...a }) => a) })
    expect(await restoredTransactions()).toBeUndefined()
  })

  it('a clear forgets the SimpleFIN device key and keeps the remembered email', async () => {
    rememberedEmail('me@example.test')
    await createKey('correct horse')
    expect(await loadStoredKey()).not.toBeNull()

    await clearPersistedQueryCache()

    expect(await loadStoredKey()).toBeNull()
    expect(rememberedEmail()).toBe('me@example.test')
  })

  it('a clear forgets the restored revisions, so the next user adopts none of them', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    expect(await restoredTransactions()).toBeDefined()

    await clearPersistedQueryCache()

    // u2 signs in on the same tab and edits before the first sync lands
    const queryClient = new QueryClient()
    const uninstall = installTransactionTracking(queryClient)
    try {
      queryClient.setQueryData(['user'], { ...fixtureUser, id: 'u2' })
      queryClient.setQueryData(['transactions'], [])
      queryClient.setQueryData(['transactions'], [{ ...row('t-u2', 'a1'), author: fixtureOwner }])
      await new Promise((r) => setTimeout(r, 700))
      expect((await loadBuckets('u2')).size).toBe(0)
    } finally {
      uninstall()
    }
  })

  it('a stalled IndexedDB neither holds the restore nor the clear', async () => {
    globalThis.indexedDB = { open: () => ({}) } as unknown as IDBFactory
    resetDbForTests()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      snapshot({ user: fixtureUser, accounts: fixtureAccounts })
      const restored = await createPersistOptions().persister.restoreClient()
      expect(restored?.clientState.queries.map((q) => q.queryKey)).toEqual([['user'], ['accounts']])
      await clearPersistedQueryCache()
      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
      // a stall is no failure: the store stays on in case the database answers later
      expect(warn).not.toHaveBeenCalled()
    } finally {
      warn.mockRestore()
    }
  }, 10_000)

  it('a restore whose load does not answer in time goes on without transactions', async () => {
    await putBuckets(fixtureUser.id, [bucket('a1', ['t1'])])
    snapshot({ user: fixtureUser, accounts: fixtureAccounts })
    const restore = delayTransactionCompletion(STORE_TIMEOUT_MS + 300)
    try {
      expect(await restoredTransactions()).toBeUndefined()
    } finally {
      restore()
    }
    await new Promise((r) => setTimeout(r, 600))
    // the store stayed on: once the slow load is done, a restore seeds again
    expect((await restoredTransactions())?.data.map((t) => t.id)).toEqual(['t1'])
  }, 10_000)
})

it('the query-cache buster moves with the stored format version too', () => {
  expect(createPersistOptions().buster).toBe(storeBuster())
})

it('never persists an AI match-text answer', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: ['importMatchText', 'l1'], state: { status: 'success' } })).toBe(false)
})

it('never persists what the user typed to find a bank', () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: queryKeys.bankSearch('lake', false), state: { status: 'success' } })).toBe(false)
})

it("never persists billing's subscription view", () => {
  const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
  expect(should({ queryKey: ['billingAccess'], state: { status: 'success' } })).toBe(false)
})

it('never persists audit event queries', () => {
  const options = createPersistOptions()
  const queryClient = new QueryClient()
  const page = { items: [], apps: [], timezone: 'UTC', nextCursor: null }
  queryClient.setQueryData(queryKeys.auditEvents(null), { pages: [page], pageParams: [undefined] })
  queryClient.setQueryData(queryKeys.auditEvents('e1000000-0000-0000-0000-000000000003'), { pages: [page], pageParams: [undefined] })
  queryClient.setQueryData(['user'], fixtureUser)
  expect(dehydrate(queryClient, options.dehydrateOptions).queries.map((q) => q.queryKey)).toEqual([['user']])
})

describe('the apps list in the persisted snapshot', () => {
  const bigLogo = 'data:image/png;base64,' + 'A'.repeat(87_000)
  const smallLogo = 'data:image/png;base64,AAAA'
  const apps = stamped([
    { id: 'a1', name: 'Big', logo: bigLogo, hasNotifications: true },
    { id: 'a2', name: 'Small', logo: smallLogo, hasNotifications: true },
  ])

  beforeEach(() => {
    localStorage.clear()
    window.econumoConfig = {}
    globalThis.indexedDB = new IDBFactory()
    resetDbForTests()
    resetTransactionStoreForTests()
    localStorage.setItem('token', 'eco_ses_test')
    localStorage.setItem('sessionUserId', fixtureUser.id)
  })

  afterEach(() => vi.useRealTimers())

  function snapshotOf(options: ReturnType<typeof createPersistOptions>, queryClient: QueryClient) {
    return { buster: options.buster, timestamp: Date.now(), clientState: dehydrate(queryClient, options.dehydrateOptions) }
  }

  type Stored = { clientState: { queries: { queryKey: unknown[]; state: { data: unknown } }[] } }
  const roots = (stored: Stored | undefined) => stored?.clientState.queries.map((q) => q.queryKey[0]) ?? []
  const fromLocalStorage = () => JSON.parse(localStorage.getItem(QUERY_CACHE_KEY) ?? 'null') as Stored | undefined

  it('the persisted snapshot holds the apps list with trimmed logos and never the authserver root', async () => {
    const queryClient = new QueryClient()
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['authserver', 'connected-apps'], [{ id: 'g1' }])
    queryClient.setQueryData(['appNotifications'], { items: [{ id: 'n1', appId: 'a1', text: 'x', path: '', expiresAt: '' }], apps: {} })
    queryClient.setQueryData(['user'], fixtureUser)
    const options = createPersistOptions({ throttleTime: 0 })
    await options.persister.persistClient(snapshotOf(options, queryClient))

    await waitFor(() => expect(fromLocalStorage()).toBeTruthy())
    const stored = fromLocalStorage()!
    expect(roots(stored).sort()).toEqual(['apps', 'user'])
    const persistedApps = stored.clientState.queries.find((q) => q.queryKey[0] === 'apps')!.state.data as typeof apps
    expect(persistedApps.map((a) => a.logo)).toEqual(['', smallLogo])
    expect(persistedApps.map((a) => a.hasNotifications)).toEqual([false, false])
    // the in-memory list keeps every logo
    expect(queryClient.getQueryData<typeof apps>(['apps'])![0].logo).toBe(bigLogo)

    await waitFor(async () => expect(roots((await tryLoadStored())?.snapshot as Stored | undefined).sort()).toEqual(['apps', 'user']))
    const copy = (await tryLoadStored())!.snapshot as Stored
    expect((copy.clientState.queries.find((q) => q.queryKey[0] === 'apps')!.state.data as typeof apps).map((a) => a.logo)).toEqual(['', smallLogo])
    expect((copy.clientState.queries.find((q) => q.queryKey[0] === 'apps')!.state.data as typeof apps).map((a) => a.hasNotifications)).toEqual([false, false])
  })

  it('a throttled persist queued before sign-out never writes the apps snapshot afterwards', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['user'], fixtureUser)
    const options = createPersistOptions({ throttleTime: 1000 })
    await options.persister.persistClient(snapshotOf(options, queryClient))

    endAppsSession(queryClient)
    removeToken()
    await clearPersistedQueryCache()
    // a late list response cannot refill the cache: the session it was asked for is gone
    queryClient.setQueryData(['apps'], undefined)
    vi.advanceTimersByTime(1500)
    vi.useRealTimers()

    expect(roots(fromLocalStorage())).not.toContain('apps')
    await new Promise((r) => setTimeout(r, 50))
    expect(roots((await tryLoadStored())?.snapshot as Stored | undefined)).not.toContain('apps')
  })

  it('a persist queued before endAppsSession drops the apps query even under the same token', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['user'], fixtureUser)
    const options = createPersistOptions({ throttleTime: 1000 })
    await options.persister.persistClient(snapshotOf(options, queryClient))

    endAppsSession(queryClient)
    vi.advanceTimersByTime(1500)
    vi.useRealTimers()

    expect(roots(fromLocalStorage())).toEqual(['user'])
    await waitFor(async () => expect(roots((await tryLoadStored())?.snapshot as Stored | undefined)).toEqual(['user']))
  })

  it('a persist queued before another tab switched the session user writes no apps, with no frame mounted', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['user'], fixtureUser)
    installAppsSessionListener(queryClient)
    try {
      const options = createPersistOptions({ throttleTime: 1000 })
      await options.persister.persistClient(snapshotOf(options, queryClient))

      window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: 'u1', newValue: 'u2', storageArea: localStorage }))
      expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
      vi.advanceTimersByTime(1500)
      vi.useRealTimers()

      // the event names another user: nothing of this tab is written any more
      expect(fromLocalStorage()).toBeNull()
      await new Promise((r) => setTimeout(r, 50))
      expect(roots((await tryLoadStored())?.snapshot as Stored | undefined)).not.toContain('apps')
    } finally {
      uninstallAppsSessionListenerForTests()
    }
  })

  it('a persist queued under one user is not written with its apps after a switch to another session', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const queryClient = new QueryClient()
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['user'], fixtureUser)
    const options = createPersistOptions({ throttleTime: 1000 })
    await options.persister.persistClient(snapshotOf(options, queryClient))

    localStorage.setItem('token', 'eco_ses_other')
    vi.advanceTimersByTime(1500)
    vi.useRealTimers()

    expect(roots(fromLocalStorage())).toEqual(['user'])
  })
})

describe('another tab signing in as another user', () => {
  const userB = { ...fixtureUser, id: 'u2', name: 'Bob', email: 'bob@example.test' }
  const accountsB = [{ ...fixtureAccounts[0], id: 'b1', name: 'Wallet B', owner: { ...fixtureOwner, id: userB.id } }]

  beforeEach(() => {
    localStorage.clear()
    window.econumoConfig = {}
    globalThis.indexedDB = new IDBFactory()
    resetDbForTests()
    resetTransactionStoreForTests()
    resetRevisions()
    localStorage.setItem('token', 'eco_ses_a')
    localStorage.setItem('sessionUserId', fixtureUser.id)
  })

  afterEach(() => {
    vi.useRealTimers()
    resetRevisions()
  })

  // What this tab sees of the other tab's sign-in: its clear of the shared
  // snapshot and the new session, then the storage events.
  function otherTabSignsInAsB() {
    localStorage.removeItem(QUERY_CACHE_KEY)
    localStorage.setItem('token', 'eco_ses_b')
    localStorage.setItem('sessionUserId', userB.id)
    window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 'eco_ses_a', newValue: 'eco_ses_b', storageArea: localStorage }))
    window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: fixtureUser.id, newValue: userB.id, storageArea: localStorage }))
  }

  async function startPersisting(throttleTime: number) {
    const queryClient = new QueryClient()
    const options = createPersistOptions({ throttleTime })
    await persistQueryClientRestore({ queryClient, ...options })
    const unsubscribe = persistQueryClientSubscribe({ queryClient, ...options })
    installAppsSessionListener(queryClient)
    installAuditSessionListener(queryClient)
    return {
      queryClient,
      stop: () => {
        unsubscribe()
        uninstallAppsSessionListenerForTests()
        uninstallAuditSessionListenerForTests()
      },
    }
  }

  function fillWithA(queryClient: QueryClient) {
    queryClient.setQueryData(['user'], fixtureUser)
    queryClient.setQueryData(['accounts'], fixtureAccounts)
    queryClient.setQueryData(['apps'], stamped([{ id: 'app1', name: 'App', logo: '', hasNotifications: false }]))
    queryClient.setQueryData(['auditEvents', 'all'], { items: [] })
  }

  const holdsA = (value: unknown) => JSON.stringify(value ?? null).includes('Cash')

  it('never stores the cache this tab still holds as the new user\'s', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      fillWithA(queryClient)
      await waitFor(async () => expect((await tryLoadStored())?.userId).toBe(fixtureUser.id))

      otherTabSignsInAsB()
      // the listeners removed the apps and audit queries, which persists the rest
      expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
      // a refresh under the new token lands next to the previous user's lists
      queryClient.setQueryData(['currencies'], [])
      await new Promise((r) => setTimeout(r, 100))

      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
      const stored = await tryLoadStored()
      expect(stored?.userId === userB.id && holdsA(stored.snapshot)).toBe(false)
      expect(holdsA(await createPersistOptions().persister.restoreClient())).toBe(false)
    } finally {
      stop()
    }
  })

  it('drops a write queued before the switch that comes due after it', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const { queryClient, stop } = await startPersisting(1000)
    try {
      fillWithA(queryClient)
      otherTabSignsInAsB()
      vi.advanceTimersByTime(1500)
      vi.useRealTimers()
      await new Promise((r) => setTimeout(r, 50))

      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
      expect(holdsA((await tryLoadStored())?.snapshot)).toBe(false)
    } finally {
      stop()
    }
  })

  it('persists again once this tab signs in itself', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      fillWithA(queryClient)
      otherTabSignsInAsB()
      await new Promise((r) => setTimeout(r, 50))

      await clearPersistedQueryCache()
      queryClient.clear()
      setToken('eco_ses_b2', userB.id)
      queryClient.setQueryData(['user'], userB)
      queryClient.setQueryData(['accounts'], accountsB)
      await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('Wallet B'))
      await waitFor(async () => expect((await tryLoadStored())?.userId).toBe(userB.id))

      const restored = await createPersistOptions().persister.restoreClient()
      expect(JSON.stringify(restored)).toContain('Wallet B')
      expect(holdsA(restored)).toBe(false)
    } finally {
      stop()
    }
  })

  it('keeps persisting when the same user signs in again in another tab', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      localStorage.setItem('token', 'eco_ses_a2')
      window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 'eco_ses_a', newValue: 'eco_ses_a2', storageArea: localStorage }))
      fillWithA(queryClient)
      await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('Cash'))
    } finally {
      stop()
    }
  })

  it('stays fenced when the first user signs in again after another one used the browser', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      fillWithA(queryClient)
      otherTabSignsInAsB()
      // a refresh under B's token lands in this tab's cache
      queryClient.setQueryData(['payees'], [{ id: 'p-b', name: 'Bob Payee' }])
      localStorage.setItem('token', 'eco_ses_a2')
      localStorage.setItem('sessionUserId', fixtureUser.id)
      window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: userB.id, newValue: fixtureUser.id, storageArea: localStorage }))
      queryClient.setQueryData(['tags'], [])
      await new Promise((r) => setTimeout(r, 50))
      expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').not.toContain('Bob Payee')
    } finally {
      stop()
    }
  })

  it('drops a write queued before a switch away and back that comes due after it', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const { queryClient, stop } = await startPersisting(1000)
    try {
      fillWithA(queryClient)
      otherTabSignsInAsB()
      localStorage.setItem('token', 'eco_ses_a2')
      localStorage.setItem('sessionUserId', fixtureUser.id)
      vi.advanceTimersByTime(1500)
      vi.useRealTimers()
      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
    } finally {
      stop()
    }
  })

  it('stays fenced when the events of a switch away and back arrive after both', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      localStorage.setItem('token', 'eco_ses_a2')
      window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: fixtureUser.id, newValue: userB.id, storageArea: localStorage }))
      window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: userB.id, newValue: fixtureUser.id, storageArea: localStorage }))
      fillWithA(queryClient)
      await new Promise((r) => setTimeout(r, 50))
      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
    } finally {
      stop()
    }
  })

  it('keeps the apps list fetched after the same user signed in again in another tab', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      localStorage.setItem('token', 'eco_ses_a2')
      window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 'eco_ses_a', newValue: 'eco_ses_a2', storageArea: localStorage }))
      fillWithA(queryClient)
      await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('"apps"'))
    } finally {
      stop()
    }
  })

  it('writes nothing once this tab signed out, before the sign-out clears the cache', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      fillWithA(queryClient)
      await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
      removeToken()
      localStorage.removeItem(QUERY_CACHE_KEY)
      queryClient.removeQueries({ queryKey: ['apps'] })
      await new Promise((r) => setTimeout(r, 50))
      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
    } finally {
      stop()
    }
  })

  it('binds the session this tab signed in, even if another tab signs in before its next write', async () => {
    const { queryClient, stop } = await startPersisting(0)
    try {
      setToken('eco_ses_b', userB.id)
      // a third user signs in elsewhere before this tab's cache changes
      localStorage.setItem('token', 'eco_ses_c')
      localStorage.setItem('sessionUserId', 'u3')
      queryClient.setQueryData(['user'], userB)
      queryClient.setQueryData(['accounts'], accountsB)
      await new Promise((r) => setTimeout(r, 50))
      expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
    } finally {
      stop()
    }
  })

  it('restores no IndexedDB copy that is not stamped for the session user', async () => {
    await putBuckets(fixtureUser.id, [{ accountId: 'a1', revision: 1, items: [], authors: [] }])
    const unstamped = { buster: createPersistOptions().buster, timestamp: Date.now(), clientState: { queries: [{ queryKey: ['accounts'], queryHash: hashKey(['accounts']), state: { data: fixtureAccounts, dataUpdatedAt: Date.now(), status: 'success' } }], mutations: [] } }
    await putSnapshot(fixtureUser.id, unstamped)
    expect(holdsA(await createPersistOptions().persister.restoreClient())).toBe(false)
    await putSnapshot(fixtureUser.id, { ...unstamped, owner: fixtureUser.id })
    expect(holdsA(await createPersistOptions().persister.restoreClient())).toBe(true)
  })

  it('restores no snapshot written for another user, even without its user query', async () => {
    const write = (owner: string | undefined) => localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
      buster: createPersistOptions().buster,
      timestamp: Date.now(),
      owner,
      clientState: { queries: [{ queryKey: ['accounts'], queryHash: hashKey(['accounts']), state: { data: fixtureAccounts, dataUpdatedAt: Date.now(), status: 'success' } }], mutations: [] },
    }))
    localStorage.setItem('token', 'eco_ses_b')
    localStorage.setItem('sessionUserId', userB.id)

    write(fixtureUser.id)
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()

    write(undefined)
    expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()

    write(userB.id)
    expect(holdsA(await createPersistOptions().persister.restoreClient())).toBe(true)
  })

  describe('acceptance: the session retired by this tab\'s sign-out', () => {
    it('another tab signs in as user B; this tab\'s endAppsSession and endAuditSession removals write nothing', async () => {
      const { queryClient, stop } = await startPersisting(0)
      try {
        fillWithA(queryClient)
        await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
        otherTabSignsInAsB()
        endAppsSession(queryClient)
        endAuditSession(queryClient)
        await new Promise((r) => setTimeout(r, 50))
        expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
        const stored = await tryLoadStored()
        expect(stored?.userId === userB.id && holdsA(stored.snapshot)).toBe(false)
      } finally {
        stop()
      }
    })

    it('the same through this tab\'s own sign-out and expireSession', async () => {
      for (const retire of [() => retireSession(), () => expireSession()]) {
        localStorage.setItem('token', 'eco_ses_a')
        localStorage.setItem('sessionUserId', fixtureUser.id)
        const { queryClient, stop } = await startPersisting(0)
        try {
          fillWithA(queryClient)
          await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('"apps"'))
          const before = localStorage.getItem(QUERY_CACHE_KEY)
          retire()
          endAppsSession(queryClient)
          endAuditSession(queryClient)
          await new Promise((r) => setTimeout(r, 50))
          expect(localStorage.getItem(QUERY_CACHE_KEY)).toBe(before)
        } finally {
          stop()
          localStorage.clear()
        }
      }
    })

    it('A\'s localStorage snapshot is not restored for B, also signed out and when seeding rejects it', async () => {
      const writeA = () => localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({
        buster: createPersistOptions().buster,
        timestamp: Date.now(),
        owner: fixtureUser.id,
        clientState: { queries: [{ queryKey: ['accounts'], queryHash: hashKey(['accounts']), state: { data: fixtureAccounts, dataUpdatedAt: Date.now(), status: 'success' } }], mutations: [] },
      }))
      localStorage.setItem('token', 'eco_ses_b')
      localStorage.setItem('sessionUserId', userB.id)

      // seeding accepts B's own store
      await putBuckets(userB.id, [{ accountId: 'b1', revision: 1, items: [], authors: [] }])
      writeA()
      const seeded = await createPersistOptions().persister.restoreClient()
      expect(holdsA(seeded)).toBe(false)
      expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull()

      // seeding rejects the store of another user
      localStorage.setItem('sessionUserId', fixtureUser.id)
      await putBuckets(fixtureUser.id, [{ accountId: 'a1', revision: 1, items: [], authors: [] }])
      localStorage.setItem('sessionUserId', userB.id)
      writeA()
      expect(holdsA(await createPersistOptions().persister.restoreClient())).toBe(false)

      // signed out, nothing is restored, and B's sign-in elsewhere finds nothing of A written
      localStorage.removeItem('token')
      localStorage.removeItem('sessionUserId')
      writeA()
      expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
      // a session whose user is unknown cannot vouch for it either
      localStorage.setItem('token', 'eco_ses_legacy')
      expect(await createPersistOptions().persister.restoreClient()).toBeUndefined()
      localStorage.removeItem('token')
      const { queryClient, stop } = await startPersisting(0)
      try {
        otherTabSignsInAsB()
        queryClient.setQueryData(['currencies'], [])
        await new Promise((r) => setTimeout(r, 50))
        expect(holdsA(localStorage.getItem(QUERY_CACHE_KEY))).toBe(false)
        expect(holdsA((await tryLoadStored())?.snapshot)).toBe(false)
      } finally {
        stop()
      }
    })

    it('a sign-in during the asynchronous restore: nothing hydrated, no removeClient, no seed deletion', async () => {
      const buster = createPersistOptions().buster
      const snapshotOf = (release: string) => JSON.stringify({
        buster: release,
        timestamp: Date.now(),
        owner: fixtureUser.id,
        clientState: { queries: [
          { queryKey: ['user'], queryHash: hashKey(['user']), state: { data: fixtureUser, dataUpdatedAt: Date.now(), status: 'success' } },
          { queryKey: ['accounts'], queryHash: hashKey(['accounts']), state: { data: fixtureAccounts.map((a) => ({ ...a, transactionsRevision: 1 })), dataUpdatedAt: Date.now(), status: 'success' } },
        ], mutations: [] },
      })
      for (const release of [buster, 'another-release']) {
        globalThis.indexedDB = new IDBFactory()
        resetDbForTests()
        resetTransactionStoreForTests()
        localStorage.setItem('token', 'eco_ses_a')
        localStorage.setItem('sessionUserId', fixtureUser.id)
        await putBuckets(fixtureUser.id, [
          { accountId: fixtureAccounts[0].id, revision: 1, items: [], authors: [] },
          { accountId: 'gone', revision: 1, items: [], authors: [] },
        ])
        const written = snapshotOf(release)
        localStorage.setItem(QUERY_CACHE_KEY, written)
        const restoreDelay = delayTransactionCompletion(100, (_stores, mode) => mode === 'readonly')
        let restored: unknown
        try {
          const restore = createPersistOptions().persister.restoreClient()
          await new Promise((r) => setTimeout(r, 20))
          // B signs in while the store is read
          localStorage.setItem('token', 'eco_ses_b')
          localStorage.setItem('sessionUserId', userB.id)
          restored = await restore
        } finally {
          restoreDelay()
        }
        expect(restored).toBeUndefined()
        expect(localStorage.getItem(QUERY_CACHE_KEY)).toBe(written)
        await new Promise((r) => setTimeout(r, 50))
        expect([...((await tryLoadStored())?.buckets.keys() ?? [])].sort()).toEqual([fixtureAccounts[0].id, 'gone'].sort())
      }
    })

    it('retirement, then the outgoing cache changes: nothing persisted, also after another tab\'s sign-in', async () => {
      const { queryClient, stop } = await startPersisting(0)
      try {
        fillWithA(queryClient)
        await waitFor(async () => expect((await tryLoadStored())?.userId).toBe(fixtureUser.id))
        const before = localStorage.getItem(QUERY_CACHE_KEY)
        retireSession()
        queryClient.setQueryData(['payees'], [{ id: 'p-a', name: 'Late Payee' }])
        await new Promise((r) => setTimeout(r, 50))
        expect(localStorage.getItem(QUERY_CACHE_KEY)).toBe(before)
        expect(JSON.stringify((await tryLoadStored())?.snapshot ?? null)).not.toContain('Late Payee')

        otherTabSignsInAsB()
        queryClient.setQueryData(['tags'], [{ id: 't-a', name: 'Late Tag' }])
        await new Promise((r) => setTimeout(r, 50))
        expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
        const stored = await tryLoadStored()
        expect(JSON.stringify(stored?.snapshot ?? null)).not.toContain('Late Tag')
        expect(stored?.userId === userB.id && holdsA(stored.snapshot)).toBe(false)
      } finally {
        stop()
      }
    })

    it('retirement, then the same user signs in again in another tab: the outgoing cache is not persisted', async () => {
      const { queryClient, stop } = await startPersisting(0)
      try {
        fillWithA(queryClient)
        await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
        retireSession()
        localStorage.removeItem(QUERY_CACHE_KEY)
        localStorage.setItem('token', 'eco_ses_a2')
        localStorage.setItem('sessionUserId', fixtureUser.id)
        window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: null, newValue: 'eco_ses_a2', storageArea: localStorage }))
        window.dispatchEvent(new StorageEvent('storage', { key: 'sessionUserId', oldValue: null, newValue: fixtureUser.id, storageArea: localStorage }))
        queryClient.setQueryData(['payees'], [{ id: 'p-a', name: 'Late Payee' }])
        await new Promise((r) => setTimeout(r, 50))
        expect(localStorage.getItem(QUERY_CACHE_KEY)).toBeNull()
      } finally {
        stop()
      }
    })

    it('the next setToken in this tab persists again', async () => {
      const { queryClient, stop } = await startPersisting(0)
      try {
        fillWithA(queryClient)
        retireSession()
        queryClient.clear()
        setToken('eco_ses_b', userB.id)
        queryClient.setQueryData(['user'], userB)
        queryClient.setQueryData(['accounts'], accountsB)
        await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('Wallet B'))
        await waitFor(async () => expect((await tryLoadStored())?.userId).toBe(userB.id))
      } finally {
        stop()
      }
    })
  })
})

describe('the bridge list after a failed refresh', () => {
  const bridges = [{ provider: 'bridge:monobank', name: 'Monobank' }]
  const failure = () => new AxiosError('Bridges are down', 'ERR_BAD_RESPONSE', { headers: { Authorization: 'Bearer eco_ses_secret' } } as never, null, {
    status: 500, statusText: '', headers: {}, config: { headers: { Authorization: 'Bearer eco_ses_secret' } }, data: { success: false, message: 'Bridges are down' },
  } as unknown as AxiosResponse)

  async function persistedAfter(key: readonly unknown[], data: unknown) {
    const client = new QueryClient()
    client.setQueryData(key, data, { updatedAt: 1000 })
    await client.fetchQuery({ queryKey: key, queryFn: () => Promise.reject(failure()), retry: false }).catch(() => undefined)
    expect(client.getQueryState(key)?.status).toBe('error')
    const options = createPersistOptions({ throttleTime: 0 })
    await options.persister.persistClient({ timestamp: Date.now(), buster: options.buster, clientState: dehydrate(client, options.dehydrateOptions) })
    // the storage persister writes on its own timer, even with no throttle
    await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
    const raw = localStorage.getItem(QUERY_CACHE_KEY) ?? ''
    const snapshot = JSON.parse(raw) as { clientState: { queries: { queryHash: string; state: { status: string; data: unknown; dataUpdatedAt: number; error: unknown } }[] } }
    return { raw, query: snapshot.clientState.queries.find((q) => q.queryHash === hashKey(key)) }
  }

  beforeEach(signedIn)

  it('is kept as the list it held, stale, without the error', async () => {
    const { raw, query } = await persistedAfter(['importBridges', 'https://econumo.example'], bridges)
    expect(query?.state).toMatchObject({ status: 'success', data: bridges, dataUpdatedAt: 1000, error: null })
    expect(raw).not.toContain('eco_ses_secret')
  })

  it('other queries that failed are still left out', async () => {
    const { query } = await persistedAfter(['accounts'], fixtureAccounts)
    expect(query).toBeUndefined()
  })
})

describe('the pending bank rows', () => {
  const holds = [{ id: 'h1', accountId: 'a1', sourceId: 's1', sourceName: 'Bank', payee: 'Corner Coffee', description: '', amount: '-4.50', currency: 'USD', date: '', checkedAt: '' }]

  beforeEach(signedIn)

  it('are never dehydrated', () => {
    const should = createPersistOptions().dehydrateOptions.shouldDehydrateQuery
    expect(should({ queryKey: ['importPending'], state: { status: 'success', data: holds } })).toBe(false)
  })

  it('are absent from a client restored after a cold start', async () => {
    const client = new QueryClient()
    client.setQueryData(['importPending'], holds)
    client.setQueryData(['accounts'], fixtureAccounts)
    const options = createPersistOptions({ throttleTime: 0 })
    await options.persister.persistClient({ timestamp: Date.now(), buster: options.buster, clientState: dehydrate(client, options.dehydrateOptions) })
    await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
    const restored = await createPersistOptions().persister.restoreClient()
    const cold = new QueryClient()
    hydrate(cold, restored!.clientState)
    expect(cold.getQueryData(['accounts'])).toEqual(fixtureAccounts)
    expect(cold.getQueryData(['importPending'])).toBeUndefined()
  })
})

describe('a query whose refresh failed and is being retried', () => {
  beforeEach(signedIn)

  it('is persisted without the failure, which carries the request headers', async () => {
    const client = new QueryClient()
    client.setQueryData(['accounts'], fixtureAccounts, { updatedAt: 1000 })
    const failure = new AxiosError('Network Error', 'ERR_NETWORK', { headers: { Authorization: 'Bearer eco_ses_secret' } } as never)
    let calls = 0
    void client.fetchQuery({
      queryKey: ['accounts'],
      queryFn: () => (calls++ === 0 ? Promise.reject(failure) : new Promise<never>(() => undefined)),
      retry: 1,
      retryDelay: 0,
    })
    await waitFor(() => expect(client.getQueryState(['accounts'])?.fetchFailureCount).toBe(1))
    expect(client.getQueryState(['accounts'])?.status).toBe('success')
    const options = createPersistOptions({ throttleTime: 0 })
    await options.persister.persistClient({ timestamp: Date.now(), buster: options.buster, clientState: dehydrate(client, options.dehydrateOptions) })
    await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY)).not.toBeNull())
    const raw = localStorage.getItem(QUERY_CACHE_KEY) ?? ''
    expect(raw).not.toContain('eco_ses_secret')
    const snapshot = JSON.parse(raw) as { clientState: { queries: { queryKey: unknown[]; state: Record<string, unknown> }[] } }
    expect(snapshot.clientState.queries.find((q) => q.queryKey[0] === 'accounts')?.state).toMatchObject({
      data: fixtureAccounts, error: null, fetchFailureCount: 0, fetchFailureReason: null,
    })
  })
})

describe('a snapshot larger than the storage allows', () => {
  const LIMIT = 50_000
  let setItem: ReturnType<typeof vi.spyOn>
  let warn: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('token', 'eco_ses_test')
    localStorage.setItem('sessionUserId', fixtureUser.id)
    const original = Storage.prototype.setItem
    setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (key === QUERY_CACHE_KEY && value.length > LIMIT) {
        throw new DOMException('The quota has been exceeded.', 'QuotaExceededError')
      }
      original.call(this, key, value)
    })
    warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
  })

  afterEach(() => {
    setItem.mockRestore()
    warn.mockRestore()
  })

  async function persist(client: QueryClient) {
    const options = createPersistOptions({ throttleTime: 0 })
    await options.persister.persistClient({ timestamp: Date.now(), buster: options.buster, clientState: dehydrate(client, options.dehydrateOptions) })
  }
  const stored = () => (JSON.parse(localStorage.getItem(QUERY_CACHE_KEY) ?? 'null') as { clientState: { queries: { queryKey: unknown[] }[] } } | null)
  const roots = () => stored()?.clientState.queries.map((q) => q.queryKey[0]).sort() ?? []

  it('is written without its largest queries, and says so', async () => {
    const client = new QueryClient()
    client.setQueryData(['user'], fixtureUser)
    client.setQueryData(['accounts'], fixtureAccounts)
    client.setQueryData(['payees'], Array.from({ length: 2_000 }, (_, i) => ({ id: 'p' + i, name: 'Corner Coffee and Bakery' })))
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect(roots()).toEqual(['accounts', 'user'])
    expect(warn).toHaveBeenCalledTimes(1)
  })

  it('keeps the apps list of the session it was queued under', async () => {
    const client = new QueryClient()
    client.setQueryData(['apps'], stamped([{ id: 'a1', name: 'Checklists', logo: '', hasNotifications: false }]))
    client.setQueryData(['payees'], Array.from({ length: 2_000 }, (_, i) => ({ id: 'p' + i, name: 'Corner Coffee and Bakery' })))
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect(roots()).toEqual(['apps'])
  })

  it('leaves out other queries before the lists the shell waits for, even larger ones', async () => {
    const client = new QueryClient()
    client.setQueryData(['payees'], Array.from({ length: 600 }, (_, i) => ({ id: 'p' + i, name: 'Corner Coffee and Bakery' })))
    client.setQueryData(['budget', '2026-12'], Array.from({ length: 700 }, (_, i) => ({ id: 'e' + i, name: 'Groceries and household' })))
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect(roots()).toEqual(['payees'])
  })

  it('tries without the other queries before leaving out a list the shell waits for', async () => {
    const client = new QueryClient()
    client.setQueryData(['payees'], Array.from({ length: 900 }, (_, i) => ({ id: 'p' + i, name: 'Corner Coffee and Bakery' })))
    client.setQueryData(['budget', '2026-12'], Array.from({ length: 150 }, (_, i) => ({ id: 'e' + i, name: 'Groceries and household' })))
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect(roots()).toEqual(['payees'])
  })

  it('when many other queries are over the quota, a last pass keeps only the lists the shell waits for', async () => {
    const client = new QueryClient()
    client.setQueryData(['user'], fixtureUser)
    for (let n = 0; n < 30; n++) {
      client.setQueryData(['budget', 'm' + n], 'x'.repeat(60_000))
    }
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect(roots()).toEqual(['user'])
  })

  it('marks a snapshot it cut down', async () => {
    const client = new QueryClient()
    client.setQueryData(['user'], fixtureUser)
    client.setQueryData(['payees'], Array.from({ length: 2_000 }, (_, i) => ({ id: 'p' + i, name: 'Corner Coffee and Bakery' })))
    await persist(client)
    await waitFor(() => expect(stored()).not.toBeNull())
    expect((stored() as unknown as { truncated?: boolean }).truncated).toBe(true)
  })

  it('any other storage error writes nothing and is not retried', async () => {
    setItem.mockImplementation((key: string) => {
      if (key === QUERY_CACHE_KEY) {
        throw new DOMException('The operation is insecure.', 'SecurityError')
      }
    })
    const client = new QueryClient()
    client.setQueryData(['user'], fixtureUser)
    await persist(client)
    await waitFor(() => expect(warn).toHaveBeenCalledTimes(1))
    expect(setItem.mock.calls.filter((call: unknown[]) => call[0] === QUERY_CACHE_KEY)).toHaveLength(1)
  })
})

describe('the kept app list', () => {
  const TOKEN = 'eco_ses_kept'
  const app: AppDto = {
    id: 'a1', name: 'Checklists', description: '', logo: '', icon: 'checklist', origin: 'https://checklists.example.test', page: '/', website: '',
    permissions: ['read'], granted: ['read'], launcherText: 'Two open', isGlobal: true, isInstalled: true, isApproved: true,
    approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: true,
    offline: true, approval: 'appr-1',
    deletesData: false,
  }
  const added: AppDto = { ...app, id: 'b2', name: 'Meals', origin: 'https://meals.example.test' }
  type Entry = { queryKey: unknown[]; econumoSession?: string; state: { data: AppDto[]; status: string } }
  type Stored = { clientState: { queries: Entry[] } }
  const appsEntry = (stored: Stored | undefined | null) => stored?.clientState.queries.find((q) => q.queryKey[0] === 'apps')
  const local = () => JSON.parse(localStorage.getItem(QUERY_CACHE_KEY) ?? 'null') as Stored | null
  const copy = async () => (await tryLoadStored())?.snapshot as Stored | undefined
  let session = ''

  beforeEach(async () => {
    localStorage.clear()
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    globalThis.indexedDB = new IDBFactory()
    resetDbForTests()
    resetTransactionStoreForTests()
    localStorage.setItem('token', TOKEN)
    localStorage.setItem('sessionUserId', fixtureUser.id)
    session = (await ensureSessionHash())!
    expect(session).toBe(await hashToken(TOKEN))
    vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  })

  async function startClient() {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    installAnswerWatch(queryClient)
    const options = createPersistOptions({ throttleTime: 0 })
    await persistQueryClientRestore({ queryClient, ...options })
    const stop = persistQueryClientSubscribe({ queryClient, ...options })
    return { queryClient, stop }
  }

  async function fetchList(queryClient: QueryClient) {
    await act(() => queryClient.fetchQuery({ ...appListOptions(queryClient), staleTime: 0 }))
  }

  it('the stored apps entry carries econumoSession captured at enqueue and no launcherText, in both stores, and no token', async () => {
    const { queryClient, stop } = await startClient()
    try {
      queryClient.setQueryData(['user'], fixtureUser)
      await fetchList(queryClient)
      await waitFor(() => expect(appsEntry(local())).toBeDefined())
      await waitFor(async () => expect(appsEntry(await copy())).toBeDefined())
      for (const stored of [local(), await copy()]) {
        const entry = appsEntry(stored)!
        expect(entry.econumoSession).toBe(session)
        expect(entry.state.data.map((a) => a.name)).toEqual(['Checklists'])
        expect('launcherText' in entry.state.data[0]).toBe(false)
        expect(entry.state.data[0].hasNotifications).toBe(false)
        expect(JSON.stringify(stored)).not.toContain(TOKEN)
      }
    } finally {
      stop()
    }
  })

  it('restore drops an apps entry whose stamp is missing or another session\'s', async () => {
    for (const stamp of [undefined, 'another-session', session]) {
      const queries = [
        { queryKey: ['user'], queryHash: hashKey(['user']), state: { data: fixtureUser, status: 'success', dataUpdatedAt: Date.now() } },
        { queryKey: ['apps'], queryHash: hashKey(['apps']), econumoSession: stamp, state: { data: [app], status: 'success', dataUpdatedAt: Date.now() } },
      ]
      localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({ buster: createPersistOptions().buster, timestamp: Date.now(), owner: fixtureUser.id, clientState: { queries, mutations: [] } }))
      const restored = await createPersistOptions().persister.restoreClient()
      const apps = restored?.clientState.queries.find((q) => q.queryKey[0] === 'apps')
      if (stamp === session) {
        expect(listSessionOf(apps!.state.data as AppDto[])).toBe(session)
      } else {
        expect(apps).toBeUndefined()
        expect(restored?.clientState.queries.map((q) => q.queryKey[0])).toEqual(['user'])
      }
    }
  })

  it('restore filters the apps entry after choosing the IndexedDB copy over a cut-down snapshot', async () => {
    const entry = (stamp: string) => ({ queryKey: ['apps'], queryHash: hashKey(['apps']), econumoSession: stamp, state: { data: [app], status: 'success', dataUpdatedAt: 1 } })
    const user = { queryKey: ['user'], queryHash: hashKey(['user']), state: { data: fixtureUser, status: 'success', dataUpdatedAt: 1 } }
    const buster = createPersistOptions().buster
    const now = Date.now()
    localStorage.setItem(QUERY_CACHE_KEY, JSON.stringify({ buster, timestamp: now - 10, owner: fixtureUser.id, truncated: true, clientState: { queries: [user], mutations: [] } }))
    await putSnapshot(fixtureUser.id, { buster, timestamp: now, owner: fixtureUser.id, clientState: { queries: [user, entry('another-session')], mutations: [] } } as never, storeEpoch())
    let restored = await createPersistOptions().persister.restoreClient()
    expect(restored?.clientState.queries.map((q) => q.queryKey[0])).toEqual(['user'])
    await putSnapshot(fixtureUser.id, { buster, timestamp: now, owner: fixtureUser.id, clientState: { queries: [user, entry(session)], mutations: [] } } as never, storeEpoch())
    restored = await createPersistOptions().persister.restoreClient()
    expect(restored?.clientState.queries.map((q) => q.queryKey[0])).toEqual(['user', 'apps'])
  })

  it('a restored list never yields lastAppliedAnswer, and in a new client the launcher shows the app', async () => {
    const first = await startClient()
    first.queryClient.setQueryData(['user'], fixtureUser)
    await fetchList(first.queryClient)
    await waitFor(() => expect(appsEntry(local())).toBeDefined())
    first.stop()

    vi.mocked(getAppList).mockReturnValue(new Promise(() => {}))
    const second = await startClient()
    try {
      const restored = second.queryClient.getQueryData<AppDto[]>(['apps'])
      expect(restored?.map((a) => a.name)).toEqual(['Checklists'])
      expect(restored?.[0].hasNotifications).toBe(false)
      expect(listSessionOf(restored)).toBe(session)
      expect(lastAppliedAnswer(second.queryClient)).toBeNull()
    } finally {
      second.stop()
    }
  })

  it('restore, an unrelated cache update persists, restore again: the launcher list survives', async () => {
    const first = await startClient()
    first.queryClient.setQueryData(['user'], fixtureUser)
    await fetchList(first.queryClient)
    await waitFor(() => expect(appsEntry(local())).toBeDefined())
    first.stop()

    const second = await startClient()
    second.queryClient.setQueryData(['accounts'], fixtureAccounts)
    await waitFor(() => expect(local()?.clientState.queries.map((q) => q.queryKey[0])).toContain('accounts'))
    expect(appsEntry(local())?.econumoSession).toBe(session)
    second.stop()

    const third = await startClient()
    try {
      expect(third.queryClient.getQueryData<AppDto[]>(['apps'])?.map((a) => a.id)).toEqual(['a1'])
    } finally {
      third.stop()
    }
  })

  it('mutation, failed refetch, persist, restart: the list is restored', async () => {
    const first = await startClient()
    first.queryClient.setQueryData(['user'], fixtureUser)
    await fetchList(first.queryClient)
    vi.mocked(installApp).mockResolvedValue(added)
    vi.mocked(getAppList).mockRejectedValue(new AxiosError('Server Error', 'ERR_BAD_RESPONSE', undefined, undefined, { status: 500 } as AxiosResponse))
    const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client: first.queryClient }, children)
    const { result } = renderHook(() => useAppInstall(), { wrapper })
    await act(() => result.current.mutateAsync({ id: added.id }))
    await act(() => first.queryClient.refetchQueries({ queryKey: ['apps'], type: 'all' }))
    expect(first.queryClient.getQueryState(['apps'])?.status).toBe('error')
    await waitFor(() => expect(appsEntry(local())?.state.data.map((a) => a.id)).toEqual(['a1', 'b2']))
    first.stop()

    const second = await startClient()
    try {
      expect(second.queryClient.getQueryData<AppDto[]>(['apps'])?.map((a) => a.id)).toEqual(['a1', 'b2'])
    } finally {
      second.stop()
    }
  })

  it('a successful list, then a poll failing while retried and failing for good: both snapshots hold the list, no Authorization header, no error', async () => {
    const { queryClient, stop } = await startClient()
    try {
      queryClient.setQueryData(['user'], fixtureUser)
      await fetchList(queryClient)
      const failure = new AxiosError('Network Error', 'ERR_NETWORK', { headers: { Authorization: `Bearer ${TOKEN}` } } as never)
      vi.mocked(getAppList).mockRejectedValue(failure)
      queryClient.setQueryDefaults(['apps'], { retry: 1, retryDelay: 20 })
      void queryClient.refetchQueries({ queryKey: ['apps'] })
      await waitFor(() => expect(queryClient.getQueryState(['apps'])?.fetchFailureCount).toBe(1))
      await waitFor(() => expect(appsEntry(local())).toBeDefined())
      await waitFor(() => expect(queryClient.getQueryState(['apps'])?.status).toBe('error'))
      await new Promise((r) => setTimeout(r, 20))
      await waitFor(async () => expect(appsEntry(await copy())?.state.status).toBe('success'))
      for (const stored of [local(), await copy()]) {
        expect(appsEntry(stored)?.state.status).toBe('success')
        expect(appsEntry(stored)?.state.data.map((a) => a.id)).toEqual(['a1'])
        expect(JSON.stringify(stored)).not.toContain(TOKEN)
        expect(JSON.stringify(stored)).not.toContain('Authorization')
      }
    } finally {
      stop()
    }
  })
})
