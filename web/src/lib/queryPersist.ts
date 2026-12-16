import { hashKey, type QueryClient, type QueryState } from '@tanstack/react-query'
import type { PersistedClient, Persister } from '@tanstack/react-query-persist-client'
import { createSyncStoragePersister } from '@tanstack/query-sync-storage-persister'
import type { AccountDto } from '@/api/dto/account'
import type { TransactionDto } from '@/api/dto/transaction'
import type { CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { isPendingForMe } from '@/features/connections/shared'
import { resetRevisions, seedRevisions } from '@/features/transactions/revisionTracking'
import { clearTransactionDraft } from '@/features/transactions/transactionDraft'
import { resetUserCacheSession } from '@/features/user/userCache'
import { resetNumberFormatCapture } from '@/features/numberFormat/useCaptureNumberFormat'
import { assemble, hasRevisions } from '@/features/transactions/sync'
import { CACHE_MAX_AGE_MS } from './appQueryClient'
import { persistedAppsEpoch, trimPersistedApps } from '@/features/apps/persist'
import { getSessionUserId, getToken, hasToken } from './storage'
import { forgetKey } from './importCrypto'
import { clearTransactions, deleteBuckets, putSnapshot, storeBuster, storeEpoch, tryLoadStored, type StoredTransactions } from './transactionStore'

// Vue parity: the Quasar app keeps every store in localStorage, so a page
// reload starts from cached data and refreshes in the background instead of
// blocking on the boot loader.
export const QUERY_CACHE_KEY = 'econumo.query-cache'

function snapshotData<T>(snapshot: PersistedClient, key: readonly unknown[]): T | undefined {
  const hash = hashKey(key)
  return snapshot.clientState.queries.find((q) => q.queryHash === hash)?.state.data as T | undefined
}

interface Seed {
  rows: TransactionDto[]
  savedAt: number | undefined
}

// `snapshot`: the restored cache of this release, fresh or expired, if any.
// `owner`: the user the session token was issued to; the store's meta must
// name the same one, so it seeds without the snapshot too.
function loadSeed(snapshot: PersistedClient | undefined, owner: string, stored: StoredTransactions | null): Seed | null {
  const user = snapshot && snapshotData<CurrentUserDto>(snapshot, queryKeys.user)
  const raw = snapshot && snapshotData<AccountDto[]>(snapshot, queryKeys.accounts)
  if (user && user.id !== owner) {
    return null
  }
  if (!stored || stored.userId !== owner) {
    return null
  }
  let buckets = stored.buckets
  if (raw) {
    const accounts = raw.filter((a) => !isPendingForMe(a, stored.userId))
    // an older server: nothing is synced by revision
    if (!hasRevisions(accounts)) {
      return null
    }
    buckets = new Map()
    for (const a of accounts) {
      const bucket = stored.buckets.get(a.id)
      if (bucket) {
        buckets.set(a.id, bucket)
      }
    }
    // The sync works from what is seeded here and never sees the rest of the
    // store, so a bucket of an account that is gone (a share revoked, an account
    // deleted) would stay on disk.
    void deleteBuckets([...stored.buckets.keys()].filter((id) => !buckets.has(id)))
  }
  // without the snapshot's accounts every stored bucket is shown; the sync
  // that follows drops the accounts that are gone
  if (buckets.size === 0) {
    return null
  }
  const rows = assemble(buckets)
  seedRevisions(buckets, rows)
  return { rows, savedAt: stored.savedAt }
}

// Putting the transactions back as a restored query (rather than setQueryData
// after the restore) keeps the boot loader suppressed, and lands as a restore,
// not as a local edit to write back.
function withTransactions(client: PersistedClient, rows: TransactionDto[], updatedAt: number): PersistedClient {
  const state: QueryState<TransactionDto[], Error> = {
    data: rows,
    dataUpdateCount: 1,
    dataUpdatedAt: updatedAt,
    error: null,
    errorUpdateCount: 0,
    errorUpdatedAt: 0,
    fetchFailureCount: 0,
    fetchFailureReason: null,
    fetchMeta: null,
    isInvalidated: false,
    status: 'success',
    fetchStatus: 'idle',
  }
  const hash = hashKey(queryKeys.transactions)
  return {
    ...client,
    clientState: {
      ...client.clientState,
      queries: [
        ...client.clientState.queries.filter((q) => q.queryHash !== hash),
        { queryKey: queryKeys.transactions, queryHash: hash, state, dehydratedAt: updatedAt },
      ],
    },
  }
}

function sessionOwner(): string | null {
  return hasToken() ? getSessionUserId() : null
}

interface QueuedSession {
  token: string | null
  appsEpoch: number
}

// Both writes are throttled, so the session a snapshot was queued under is
// checked again when it is written: a list queued before a sign-out or a user
// switch must not land afterwards.
const queuedSessions = new WeakMap<PersistedClient, QueuedSession>()

function queueSession(client: PersistedClient): void {
  queuedSessions.set(client, { token: getToken(), appsEpoch: persistedAppsEpoch() })
}

function fencedForWrite(client: PersistedClient): PersistedClient {
  const queued = queuedSessions.get(client)
  const queuedToken = queued && queued.appsEpoch === persistedAppsEpoch() ? queued.token : null
  return trimPersistedApps(client, { queuedToken, currentToken: getToken() })
}

function withTransactionRestore(inner: Persister, maxAge: number, buster: string, throttleTime: number): Persister {
  // The IndexedDB copy is written at most once per throttleTime: the provider
  // hands over a snapshot on every cache change.
  let latest: PersistedClient | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  const copyToStore = () => {
    timer = null
    const client = latest
    latest = null
    const owner = sessionOwner()
    if (client && owner) {
      void putSnapshot(owner, fencedForWrite(client), storeEpoch())
    }
  }
  return {
    persistClient: (client) => {
      queueSession(client)
      latest = client
      timer ??= setTimeout(copyToStore, throttleTime)
      return inner.persistClient(client)
    },
    removeClient: () => inner.removeClient(),
    restoreClient: async () => {
      const snapshot = await inner.restoreClient()
      // signed out: the next sign-in clears the store anyway
      const owner = sessionOwner()
      if (!owner) {
        return snapshot
      }
      const stored = await tryLoadStored()
      // a snapshot of another release must contribute nothing: response shapes may differ
      const ofThisRelease = (c: PersistedClient | undefined) => (c?.timestamp && c.buster === buster ? c : undefined)
      // the copy beside the buckets stands in when localStorage lost its own
      const usable = ofThisRelease(snapshot)
        ?? (stored?.userId === owner ? ofThisRelease(stored.snapshot as PersistedClient | undefined) : undefined)
      const seed = loadSeed(usable, owner, stored)
      if (!seed) {
        return snapshot
      }
      if (usable && Date.now() - usable.timestamp <= maxAge) {
        return withTransactions(usable, seed.rows, usable.timestamp)
      }
      if (usable) {
        // Past maxAge the provider would discard the snapshot, and without the
        // accounts and the rest of it the boot loader would cover the seeded
        // list (an offline start after a day away). Re-stamped, it is restored
        // and then refreshed like any other.
        return withTransactions({ ...usable, timestamp: Date.now() }, seed.rows, seed.savedAt ?? 0)
      }
      if (snapshot) {
        await inner.removeClient()
      }
      return withTransactions({ buster, timestamp: Date.now(), clientState: { queries: [], mutations: [] } }, seed.rows, seed.savedAt ?? 0)
    },
  }
}

// A report spans up to 240 months; anything past three years is fetched again
// rather than kept in the localStorage snapshot, which has a few MB to share.
// 37: the 3y preset in December, with its opening month.
const PERSISTED_REPORT_MONTHS = 37

function isLongReport(key: readonly unknown[], data: unknown): boolean {
  if (key[0] !== queryKeys.reportFlow[0] && key[0] !== queryKeys.reportNetWorth[0]) {
    return false
  }
  const months = (data as { months?: unknown } | undefined)?.months
  return !Array.isArray(months) || months.length > PERSISTED_REPORT_MONTHS
}

// The bridge list names Settings' bridge rows and each bridge page's title, so a list that
// failed to refresh is kept as the list it held: otherwise a reload during an outage would show
// the error row alone. It is stored as a stale success.
function isHeldBridgeList(query: { queryKey: readonly unknown[]; state: { status: string; data?: unknown } }): boolean {
  return query.queryKey[0] === queryKeys.importBridges('')[0] && query.state.status === 'error' && query.state.data !== undefined
}

// A failure carries the request's headers, the session token among them, and a
// query keeps its last one while it is retried, its status still success.
function withoutFailures(inner: Persister): Persister {
  return {
    ...inner,
    persistClient: (client) => inner.persistClient({
      ...client,
      clientState: {
        ...client.clientState,
        queries: client.clientState.queries.map((q) => ({
          ...q,
          state: {
            ...q.state,
            ...(isHeldBridgeList(q) ? { status: 'success' as const } : {}),
            error: null,
            fetchFailureCount: 0,
            fetchFailureReason: null,
          },
        })),
      },
    }),
  }
}

function isQuotaError(error: unknown): boolean {
  return error instanceof DOMException
    && (error.name === 'QuotaExceededError' || error.name === 'NS_ERROR_DOM_QUOTA_REACHED')
}

// Safari keeps about 5 MB of localStorage per site. A snapshot that does not
// fit is written without its largest queries rather than not at all.
function shrinkOnQuota({ persistedClient, error, errorCount }: { persistedClient: PersistedClient; error: Error; errorCount: number }): PersistedClient | undefined {
  const queries = persistedClient.clientState.queries
  if (!isQuotaError(error) || queries.length === 0) {
    console.warn('The query cache could not be stored', error)
    return undefined
  }
  if (errorCount === 1) {
    console.warn('The query cache does not fit in storage; its largest queries are left out', error)
  }
  let largest = 0
  let largestSize = -1
  queries.forEach((q, i) => {
    const size = JSON.stringify(q.state.data ?? null).length
    if (size > largestSize) {
      largest = i
      largestSize = size
    }
  })
  const next = { ...persistedClient, clientState: { ...persistedClient.clientState, queries: queries.filter((_, i) => i !== largest) } }
  const queued = queuedSessions.get(persistedClient)
  if (queued) {
    queuedSessions.set(next, queued)
  }
  return next
}

// throttleTime: tests pass 0 — the persister's 1 s default equals waitFor's
// default timeout, so asserting on the written snapshot would race it.
export function createPersistOptions({ throttleTime = 1000 }: { throttleTime?: number } = {}) {
  // a build may change response shapes; never restore across builds
  const buster = storeBuster()
  return {
    persister: withoutFailures(withTransactionRestore(
      createSyncStoragePersister({
        storage: window.localStorage,
        key: QUERY_CACHE_KEY,
        throttleTime,
        serialize: (client) => JSON.stringify(fencedForWrite(client)),
        retry: shrinkOnQuota,
      }),
      CACHE_MAX_AGE_MS,
      buster,
      throttleTime,
    )),
    maxAge: CACHE_MAX_AGE_MS,
    buster,
    dehydrateOptions: {
      // an authorization request carries single-use OAuth state and is only
      // meaningful for the page that asked; transactions are kept in IndexedDB
      shouldDehydrateQuery: (query: { queryKey: readonly unknown[]; state: { status: string; data?: unknown } }) =>
        query.queryKey[0] !== 'authserver' &&
        // another account's entries must never be restored, and the list is never shown offline
        query.queryKey[0] !== queryKeys.auditEventsAll[0] &&
        query.queryKey[0] !== queryKeys.transactions[0] &&
        // a metered AI answer: a restored one would be applied with AI off
        query.queryKey[0] !== 'importMatchText' &&
        // billing's view gates warnings and the sale request: a restored one
        // would act before a purchase made since is known
        query.queryKey[0] !== queryKeys.billingAccess[0] &&
        // read before any session; whether a profile has a password must be current
        query.queryKey[0] !== queryKeys.desktopProfiles[0] &&
        // a restored notice could be shown or opened after the app lost its approval
        query.queryKey[0] !== queryKeys.appNotifications[0] &&
        // a hold is "now" at the bank: a restored list would show holds long settled
        query.queryKey[0] !== queryKeys.importPending[0] &&
        (query.state.status === 'success' || isHeldBridgeList(query)) &&
        !isLongReport(query.queryKey, query.state.data),
      // A paused login carries the password, and a restored mutation has no
      // function to resume with anyway.
      shouldDehydrateMutation: () => false,
    },
  }
}

// The cache holds one user's finances — purge it whenever the session owner
// can change (logout, and login as a possibly different user).
// The SimpleFIN device key goes with the rest of the user's data, so a sign-in
// on this browser (the same user's included) asks for the passphrase again. A
// slow or broken IndexedDB must not hold up the sign-out.
const FORGET_KEY_TIMEOUT_MS = 1500

export async function clearPersistedQueryCache(): Promise<void> {
  localStorage.removeItem(QUERY_CACHE_KEY)
  clearTransactionDraft()
  resetRevisions()
  resetUserCacheSession()
  resetNumberFormatCapture()
  await Promise.all([clearTransactions(), forgetImportKey()])
}

function forgetImportKey(): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, FORGET_KEY_TIMEOUT_MS)
    forgetKey().catch(() => undefined).finally(() => {
      clearTimeout(timer)
      resolve()
    })
  })
}

// After a restore the data may be minutes old (or edited from another
// device), yet staleTime keeps it "fresh" — force a background refresh so
// every boot shows cached data instantly and then catches up, Vue-style.
export function refreshRestoredQueries(queryClient: QueryClient) {
  if (queryClient.getQueryCache().getAll().length > 0) {
    void queryClient.invalidateQueries()
  }
}
