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
import { getSessionUserId, getToken, hasToken, lastTabSession } from './storage'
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
    void deleteBuckets(owner, [...stored.buckets.keys()].filter((id) => !buckets.has(id)))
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

interface PersistSession {
  token: string | null
  userId: string | null
}

function storedSession(): PersistSession {
  return { token: getToken(), userId: getSessionUserId() }
}

// The stored session's user when the cache bound to `session` may be written
// under it: the same user (signed in again in another tab, with a new token,
// is still the same data), or a session bound before its user was recorded.
// Undefined when it may not; signed out, nothing is written: the memory may
// still hold the previous user's lists until the sign-out clears it.
function liveOwner(session: PersistSession): string | null | undefined {
  const token = getToken()
  const userId = getSessionUserId()
  if (token === null || session.token === null) {
    return undefined
  }
  if (session.userId === null ? session.token === token : session.userId === userId) {
    return userId
  }
  return undefined
}

interface SessionBinding {
  rebind: () => void
  current: () => PersistSession
}

const SIGNED_OUT: PersistSession = { token: null, userId: null }

// The session the in-memory cache belongs to. A sign-in in another tab changes
// the stored token and user under this tab, whose cache still holds the
// previous user's lists, so the session is read when the cache is restored and
// moves on only with this tab's own sign-in or sign-out, as this tab stored it.
// Once another session was seen in between, the binding stays void even if the
// first user comes back: meanwhile this tab's queries ran under the other
// token, and the cache may hold that user's lists too.
function bindSession(): SessionBinding {
  let generation = lastTabSession().generation
  let session = storedSession()
  // The event's own value counts, not only what is stored when it is handled:
  // a suspended tab may get a whole sign-out and sign-in back at once.
  const watch = (event: StorageEvent) => {
    if (event.storageArea !== null && event.storageArea !== localStorage) {
      return
    }
    const signedOut = event.key === null || (event.key === 'token' && event.newValue === null)
    const otherUser = event.key === 'sessionUserId' && event.newValue !== null
      && session.userId !== null && event.newValue !== session.userId
    if (signedOut || otherUser) {
      session = SIGNED_OUT
    } else if (event.key === 'token' || event.key === 'sessionUserId') {
      current()
    }
  }
  const current = () => {
    const moved = lastTabSession()
    if (moved.generation !== generation) {
      generation = moved.generation
      session = { token: moved.token, userId: moved.userId }
    }
    // a session signed in before its user was kept learns it once recorded
    if (session.userId === null && session.token !== null && session.token === getToken()) {
      session = { ...session, userId: getSessionUserId() }
    }
    if (session !== SIGNED_OUT && liveOwner(session) === undefined) {
      session = SIGNED_OUT
    }
    return session
  }
  window.addEventListener('storage', watch)
  return {
    rebind: () => {
      generation = lastTabSession().generation
      session = storedSession()
    },
    current,
  }
}

interface QueuedSession {
  binding: SessionBinding
  session: PersistSession
  // the apps list is fenced by token: another sign-in of the same user moves it
  token: string | null
  appsEpoch: number
}

// Both writes are throttled, so the session a snapshot was queued under is
// checked again when it is written: a list queued before a sign-out or a user
// switch must not land afterwards.
const queuedSessions = new WeakMap<PersistedClient, QueuedSession>()

function queueSession(client: PersistedClient, binding: SessionBinding, session: PersistSession): void {
  queuedSessions.set(client, { binding, session, token: getToken(), appsEpoch: persistedAppsEpoch() })
}

// The binding replaces its session on any change, so a write queued before a
// switch away and back is no longer its current one.
function queuedOwner(client: PersistedClient): string | null | undefined {
  const queued = queuedSessions.get(client)
  return queued && queued.binding.current() === queued.session ? liveOwner(queued.session) : undefined
}

function fencedForWrite(client: PersistedClient): PersistedClient {
  const queued = queuedSessions.get(client)
  const queuedToken = queued && queued.appsEpoch === persistedAppsEpoch() ? queued.token : null
  return trimPersistedApps(client, { queuedToken, currentToken: getToken() })
}

// The restore keeps only a snapshot stamped with the session's user.
function stamped(client: PersistedClient, owner: string | null): StoredClient {
  return owner === null ? client : { ...client, owner }
}

class ForeignSessionError extends Error {}

function serializeForWrite(client: PersistedClient): string {
  const owner = queuedOwner(client)
  if (owner === undefined) {
    throw new ForeignSessionError()
  }
  return JSON.stringify(stamped(fencedForWrite(client), owner))
}

function withTransactionRestore(inner: Persister, binding: SessionBinding, maxAge: number, buster: string, throttleTime: number): Persister {
  // The IndexedDB copy is written at most once per throttleTime: the provider
  // hands over a snapshot on every cache change.
  let latest: PersistedClient | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  const copyToStore = () => {
    timer = null
    const client = latest
    latest = null
    const owner = client && queuedOwner(client)
    if (client && owner) {
      void putSnapshot(owner, stamped(fencedForWrite(client), owner), storeEpoch())
    }
  }
  return {
    persistClient: (client) => {
      const session = binding.current()
      if (liveOwner(session) === undefined) {
        return Promise.resolve()
      }
      queueSession(client, binding, session)
      latest = client
      timer ??= setTimeout(copyToStore, throttleTime)
      return inner.persistClient(client)
    },
    removeClient: () => inner.removeClient(),
    restoreClient: async () => {
      binding.rebind()
      const snapshot = await inner.restoreClient()
      // signed out: the next sign-in clears the store anyway
      const owner = sessionOwner()
      if (!owner) {
        // a session whose user is unknown cannot vouch for a copy stamped with one
        return hasToken() && (snapshot as StoredClient | undefined)?.owner !== undefined ? undefined : snapshot
      }
      const stored = await tryLoadStored()
      // another tab may have signed in while the store was read
      if (sessionOwner() !== owner) {
        return undefined
      }
      // a snapshot of another release must contribute nothing: response shapes may differ
      const ofThisRelease = (c: PersistedClient | undefined) => (c?.timestamp && c.buster === buster ? c : undefined)
      // the copy beside the buckets stands in when localStorage lost its own
      const release = ofThisRelease(snapshot) as StoredClient | undefined
      // written for another user, or before the user was known
      const foreign = release !== undefined && release.owner !== owner
      const local = foreign ? undefined : release
      const storedCopy = stored?.userId === owner ? ofThisRelease(stored.snapshot as PersistedClient | undefined) as StoredClient | undefined : undefined
      // the store's owner alone does not vouch for it: an earlier build could file a copy under the wrong user
      const copy = storedCopy?.owner === owner ? storedCopy : undefined
      // A snapshot cut down to fit localStorage may lack a list the shell waits
      // for; the IndexedDB copy of the same write holds all of it.
      // A copy written while another tab switched users may hold the previous user's lists.
      const copyUser = copy && snapshotData<CurrentUserDto>(copy, queryKeys.user)
      const preferCopy = local?.truncated === true && copy !== undefined && copy.timestamp >= local.timestamp
        && copyUser !== undefined && copyUser.id === owner
      const usable = preferCopy ? copy : (local ?? copy)
      const seed = loadSeed(usable, owner, stored)
      // A foreign snapshot is left for the next write to replace: by now another
      // tab may have written a valid one in its place.
      if (!seed) {
        return preferCopy ? copy : (foreign ? undefined : snapshot)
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
      if (snapshot && !foreign) {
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

// What the shell waits for before it shows anything (useIsFullyLoaded in
// ApplicationLayout), and the launcher's list: left out only when nothing else is.
const KEPT_LAST: ReadonlySet<unknown> = new Set([
  queryKeys.accounts, queryKeys.folders, queryKeys.categories, queryKeys.payees, queryKeys.tags,
  queryKeys.currencies, queryKeys.currencyRates, queryKeys.user, queryKeys.budgets, queryKeys.apps,
].map((key) => key[0]))
const MAX_SHRINKS = 8

type StoredClient = PersistedClient & { truncated?: true; owner?: string }

// The order in which a snapshot's queries are left out, measured once on what
// is actually written (fencedForWrite trims the apps list).
const shrinkOrders = new WeakMap<PersistedClient, ShrinkOrder>()

interface ShrinkOrder {
  order: string[]
  sizes: Map<string, number>
  keptLast: Set<string>
}

function shrinkOrderOf(client: PersistedClient): ShrinkOrder {
  const known = shrinkOrders.get(client)
  if (known) {
    return known
  }
  const written = new Map(fencedForWrite(client).clientState.queries.map((q) => [q.queryHash, JSON.stringify(q).length]))
  const keptLast = new Set(client.clientState.queries.filter((q) => KEPT_LAST.has(q.queryKey[0])).map((q) => q.queryHash))
  const sizes = new Map(client.clientState.queries.map((q) => [q.queryHash, written.get(q.queryHash) ?? 0]))
  const order = [...sizes.keys()].sort((a, b) =>
    Number(keptLast.has(a)) - Number(keptLast.has(b)) || (sizes.get(b) ?? 0) - (sizes.get(a) ?? 0))
  return { order, sizes, keptLast }
}

// Safari keeps about 5 MB of localStorage per site. A snapshot that does not
// fit is written without its largest queries rather than not at all; each pass
// leaves out at least a quarter of what remains, so it takes a few passes.
function shrinkOnQuota({ persistedClient, error, errorCount }: { persistedClient: PersistedClient; error: Error; errorCount: number }): PersistedClient | undefined {
  if (error instanceof ForeignSessionError) {
    return undefined
  }
  const queries = persistedClient.clientState.queries
  if (!isQuotaError(error) || errorCount > MAX_SHRINKS || queries.length === 0) {
    console.warn('The query cache could not be stored', error)
    return undefined
  }
  if (errorCount === 1) {
    console.warn('The query cache does not fit in storage; its largest queries are left out', error)
  }
  const plan = shrinkOrderOf(persistedClient)
  const present = new Set(queries.map((q) => q.queryHash))
  const remaining = plan.order.filter((hash) => present.has(hash))
  const total = remaining.reduce((sum, hash) => sum + (plan.sizes.get(hash) ?? 0), 0)
  const dropped = new Set<string>()
  let freed = 0
  // The last pass keeps only the lists the shell waits for, when any other query is left.
  const last = errorCount === MAX_SHRINKS && remaining.some((hash) => !plan.keptLast.has(hash))
  for (const hash of remaining) {
    if (last) {
      if (!plan.keptLast.has(hash)) {
        dropped.add(hash)
      }
      continue
    }
    // A pass that left something out tries again before the first list the shell waits for.
    if (dropped.size > 0 && (freed * 4 >= total || plan.keptLast.has(hash))) {
      break
    }
    dropped.add(hash)
    freed += plan.sizes.get(hash) ?? 0
  }
  const next: StoredClient = {
    ...persistedClient,
    truncated: true,
    clientState: { ...persistedClient.clientState, queries: queries.filter((q) => !dropped.has(q.queryHash)) },
  }
  shrinkOrders.set(next, plan)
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
  const binding = bindSession()
  return {
    persister: withoutFailures(withTransactionRestore(
      createSyncStoragePersister({
        storage: window.localStorage,
        key: QUERY_CACHE_KEY,
        throttleTime,
        serialize: serializeForWrite,
        retry: shrinkOnQuota,
      }),
      binding,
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
