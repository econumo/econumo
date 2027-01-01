import type { QueryCacheNotifyEvent, QueryClient } from '@tanstack/react-query'
import { fetchUser } from '@/features/user/userCache'
import * as transactionApi from '@/api/transaction'
import type { AccountDto } from '@/api/dto/account'
import type { TransactionDto } from '@/api/dto/transaction'
import type { CurrentUserDto, UserDto } from '@/api/dto/user'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { fetchAccounts } from '@/features/accounts/accountsQuery'
import { refetchPayeesIfUnknown } from '@/features/classifications/unknownPayees'
import { isPendingForMe } from '@/features/connections/shared'
import { bindSession, liveOwner, type PersistSession, type SessionBinding } from '@/lib/sessionBinding'
import { RELOAD_REVISION, deleteBuckets, putBuckets, storeEpoch, tryLoadBuckets, type Bucket } from '@/lib/transactionStore'
import { assemble, hasRevisions, syncBuckets, type SyncOutput } from './sync'

const WRITE_THROUGH_DELAY_MS = 500

interface Landing {
  /** the raw accounts list the sync compared against */
  accounts: AccountDto[]
  /** null: an older server, nothing was synced by revision */
  revisions: Map<string, number> | null
}

// Revision of every stored bucket as this page knows it.
let revisions = new Map<string, number>()
// The revisions and the cached list describe every bucket (a sync landed or a
// restore seeded them), so a sync starts from memory instead of IndexedDB.
let inMemory = false
// Accounts whose bucket revision moved through noteOwnWrite and must be written.
const marked = new Set<string>()
// The rows each bucket held when it was last synced or written; a row object
// that is not in here was changed by a local patch.
let baseline = new Map<string, TransactionDto[]>()
let dirty = false
let writeTimer: ReturnType<typeof setTimeout> | null = null
// The session the cached list belongs to: another tab's sign-in changes the
// stored one under this tab, whose list still holds the previous user's rows.
let binding: SessionBinding | null = null
// Who the pending write-through is for, taken when it was scheduled: the user
// query may refresh under another tab's session before the timer fires.
let pendingOwner: { session: PersistSession; userId: string | undefined } | null = null
// A sync's outcome takes effect only when its result actually lands in the
// cache: a result that is cancelled or overwritten must not move the revisions.
let landing: Landing | null = null
let fullReload = false
// Sequence number of the newest run, and of the newest run that was a full reload.
let runSeq = 0
let fullSeq = 0

function isKey(key: readonly unknown[], wanted: readonly unknown[]): boolean {
  return key.length === wanted.length && key[0] === wanted[0]
}

function visibleAccounts(queryClient: QueryClient, raw: AccountDto[]): AccountDto[] {
  const userId = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id
  return raw.filter((a) => !isPendingForMe(a, userId))
}

function revisionsDiffer(accounts: AccountDto[]): boolean {
  return accounts.length !== revisions.size || accounts.some((a) => revisions.get(a.id) !== a.transactionsRevision)
}

function followAccounts(queryClient: QueryClient, raw: AccountDto[] | undefined): void {
  if (!raw) {
    return
  }
  const accounts = visibleAccounts(queryClient, raw)
  if (hasRevisions(accounts) && revisionsDiffer(accounts)) {
    void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
  }
}

function groupByAccount(rows: TransactionDto[]): Map<string, TransactionDto[]> {
  const out = new Map<string, TransactionDto[]>()
  const add = (id: string, row: TransactionDto) => {
    const list = out.get(id)
    if (list) {
      list.push(row)
    } else {
      out.set(id, [row])
    }
  }
  for (const row of rows) {
    add(row.accountId, row)
    if (row.accountRecipientId && row.accountRecipientId !== row.accountId) {
      add(row.accountRecipientId, row)
    }
  }
  return out
}

function sameRows(a: TransactionDto[], b: TransactionDto[]): boolean {
  return a.length === b.length && a.every((row, i) => row === b[i])
}

function toBucket(accountId: string, revision: number, rows: TransactionDto[]): Bucket {
  const authors = new Map<string, UserDto>()
  const items = rows.map(({ author, ...rest }) => {
    authors.set(author.id, author)
    return { ...rest, authorId: author.id }
  })
  return { accountId, revision, items, authors: [...authors.values()] }
}

// This tab may still write the store for `userId`: the session the cached list
// belongs to is still its binding's, stored, and that user's.
function mayStore(userId: string, session: PersistSession | undefined): boolean {
  return session !== undefined && binding !== null && binding.current() === session && liveOwner(session) === userId
}

function flushWriteThrough(queryClient: QueryClient): Promise<void> {
  if (writeTimer !== null) {
    clearTimeout(writeTimer)
    writeTimer = null
  }
  const owner = pendingOwner
  pendingOwner = null
  if (!dirty) {
    return Promise.resolve()
  }
  dirty = false
  // during a full reload the cached rows are what is being replaced
  if (!inMemory) {
    marked.clear()
    return Promise.resolve()
  }
  const data = queryClient.getQueryData<TransactionDto[]>(queryKeys.transactions)
  // a write noted without a patch (noteOwnWrite) is flushed by the next sync, under the session then
  const session = owner ? owner.session : binding?.current()
  const userId = owner?.userId ?? queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id ?? session?.userId ?? undefined
  if (!data || !userId || !mayStore(userId, session)) {
    marked.clear()
    return Promise.resolve()
  }
  const grouped = groupByAccount(data)
  const changed: Bucket[] = []
  // only accounts with a stored bucket: anything else is downloaded by the next sync
  for (const [accountId, revision] of revisions) {
    const rows = grouped.get(accountId) ?? []
    // an account with no rows has no baseline entry either
    if (!marked.has(accountId) && sameRows(baseline.get(accountId) ?? [], rows)) {
      continue
    }
    changed.push(toBucket(accountId, revision, rows))
    baseline.set(accountId, rows)
  }
  marked.clear()
  return putBuckets(userId, changed)
}

function scheduleWriteThrough(queryClient: QueryClient): void {
  dirty = true
  if (pendingOwner === null && binding !== null) {
    pendingOwner = { session: binding.current(), userId: queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id }
  }
  if (writeTimer !== null) {
    clearTimeout(writeTimer)
  }
  writeTimer = setTimeout(() => void flushWriteThrough(queryClient), WRITE_THROUGH_DELAY_MS)
}

function onTransactionsData(queryClient: QueryClient, data: TransactionDto[] | undefined, manual: boolean): void {
  if (!data) {
    return
  }
  if (manual) {
    scheduleWriteThrough(queryClient)
    return
  }
  baseline = groupByAccount(data)
  const outcome = landing
  landing = null
  if (!outcome) {
    return
  }
  revisions = outcome.revisions ?? new Map()
  inMemory = outcome.revisions !== null
  marked.clear()
  // the accounts moved while the sync ran (a local write, a refetch): compare again
  const current = queryClient.getQueryData<AccountDto[]>(queryKeys.accounts)
  if (current !== outcome.accounts) {
    followAccounts(queryClient, current)
  }
}

function onCacheEvent(queryClient: QueryClient, event: QueryCacheNotifyEvent): void {
  // Bound on the first cache event (the boot restore's), not at install:
  // app/queryClient installs the tracking while a circular import is still
  // loading this module.
  binding ??= bindSession()
  const key = event.query.queryKey
  if (event.type === 'updated' && event.action.type === 'success') {
    if (isKey(key, queryKeys.accounts)) {
      followAccounts(queryClient, event.action.data as AccountDto[] | undefined)
    } else if (isKey(key, queryKeys.transactions)) {
      onTransactionsData(queryClient, event.action.data as TransactionDto[] | undefined, event.action.manual === true)
    }
  } else if (event.type === 'added' && isKey(key, queryKeys.transactions)) {
    // a query restored with data starts out as what is stored
    const data = event.query.state.data as TransactionDto[] | undefined
    if (data) {
      baseline = groupByAccount(data)
    }
  }
}

// Touches no module state when called: queryClient.ts installs this while the
// api -> queryClient import cycle may still be evaluating this module.
export function installTransactionTracking(queryClient: QueryClient): () => void {
  const unsubscribe = queryClient.getQueryCache().subscribe((event) => onCacheEvent(queryClient, event))
  return () => {
    unsubscribe()
    binding?.dispose()
    binding = null
  }
}

/**
 * Records a write this client made. The server moves a touched account's
 * revision by exactly one per write, so `stored + 1` means the local patch is
 * the whole change and the account need not be downloaded; anything else
 * leaves it stale for the next sync. Call before the response's accounts reach
 * the cache, or the accounts subscription sees the move first.
 */
export function noteOwnWrite(accounts: AccountDto[], touchedAccountIds: (string | null | undefined)[]): void {
  for (const id of new Set(touchedAccountIds)) {
    if (!id) {
      continue
    }
    const known = revisions.get(id)
    const next = accounts.find((a) => a.id === id)?.transactionsRevision
    if (known !== undefined && next === known + 1) {
      revisions.set(id, next)
      marked.add(id)
      dirty = true
    }
  }
}

/**
 * Call before writing what a write answered into the accounts list. A request in
 * flight may have read the accounts before the write and would put the old
 * balances back when it lands. It is asked again once the cancel settles: the
 * answer written meanwhile need not hold what that request was started for.
 */
export function beginAccountsWrite(queryClient: QueryClient): void {
  if (queryClient.isFetching({ queryKey: queryKeys.accounts, exact: true }) === 0) {
    return
  }
  void queryClient.cancelQueries({ queryKey: queryKeys.accounts, exact: true })
    // a request started since then already reads past the write
    .then(() => queryClient.invalidateQueries({ queryKey: queryKeys.accounts, exact: true }, { cancelRefetch: false }))
}

/**
 * Call before patching the transactions list, and writing the accounts, for a
 * write this client made. Cancels a sync that read the rows before the write,
 * and an accounts request that read the balances. Returns false when there
 * is no list yet (the first load was in flight): patching would turn the one
 * row into the whole list, so a fresh load is started instead.
 */
export function beginLocalWrite(queryClient: QueryClient): boolean {
  beginAccountsWrite(queryClient)
  void queryClient.cancelQueries({ queryKey: queryKeys.transactions })
  if (queryClient.getQueryData(queryKeys.transactions) !== undefined) {
    return true
  }
  void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
  return false
}

/**
 * Patches the cached list for a write whose response carries no transactions
 * (a classification merged or deleted, a recurring template linked or
 * deleted). A sync in flight read the rows before the write and would put
 * them back when it lands, so it is cancelled first and run again on the
 * patched list once the cancel settles. Without a list nothing is patched.
 */
export function patchTransactions(queryClient: QueryClient, update: (rows: TransactionDto[]) => TransactionDto[]): void {
  const cancelled = queryClient.isFetching({ queryKey: queryKeys.transactions }) > 0
    ? queryClient.cancelQueries({ queryKey: queryKeys.transactions })
    : null
  const rows = queryClient.getQueryData<TransactionDto[]>(queryKeys.transactions)
  if (rows !== undefined) {
    queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, update(rows))
  }
  if (cancelled) {
    void cancelled.then(() => queryClient.invalidateQueries({ queryKey: queryKeys.transactions }))
  }
}

// The sync stops trusting the cached list: a retry after a failed reload
// reads the store, which holds what arrived and the marked rest, and downloads
// only the marked buckets.
export function requestFullReload(): void {
  fullReload = true
  inMemory = false
  landing = null
}

export function consumeFullReload(): boolean {
  const full = fullReload
  fullReload = false
  return full
}

/**
 * Adopts restored buckets. `rows` must be the very list the restored query
 * holds: the write-through tells changed rows by identity, and a restore into
 * a query a component already created raises no event this module sees.
 */
export function seedRevisions(buckets: Map<string, Bucket>, rows: TransactionDto[]): void {
  revisions = new Map([...buckets].map(([id, b]) => [id, b.revision]))
  baseline = groupByAccount(rows)
  inMemory = true
  // restored for the session stored now
  binding?.rebind()
}

export function resetRevisions(): void {
  if (writeTimer !== null) {
    clearTimeout(writeTimer)
    writeTimer = null
  }
  revisions = new Map()
  inMemory = false
  marked.clear()
  baseline = new Map()
  dirty = false
  pendingOwner = null
  // the list is emptied: what comes next belongs to the session stored now
  binding?.rebind()
  landing = null
  fullReload = false
}

// Every bucket the page holds: the cached list regrouped under the revisions
// it was synced at, local patches included. Null without a landed or seeded
// list (first boot, after a reset, a garbage-collected query); the sync then
// reads IndexedDB.
function bucketsInMemory(queryClient: QueryClient): Map<string, Bucket> | null {
  const data = queryClient.getQueryData<TransactionDto[]>(queryKeys.transactions)
  if (!inMemory || !data) {
    return null
  }
  const grouped = groupByAccount(data)
  return new Map([...revisions].map(([id, revision]) => [id, toBucket(id, revision, grouped.get(id) ?? [])]))
}

function inBackground(write: Promise<void>): void {
  write.catch((e: unknown) => console.warn('Could not store transactions', e))
}

export async function transactionsQueryFn(
  queryClient: QueryClient,
  opts: { full: boolean; signal?: AbortSignal },
): Promise<TransactionDto[]> {
  const seq = ++runSeq
  if (opts.full) {
    fullSeq = seq
  }
  // A cancelled run (a local write, or a newer sync) must neither download nor
  // land. A cancelled full reload is re-run: a newer sync started before this
  // one noticed, so it did not see the request. A newer full run already is
  // that re-run; queueing another would make two full runs cancel each other
  // for good.
  const superseded = () => {
    if (!opts.signal?.aborted) {
      return false
    }
    if (opts.full && fullSeq === seq) {
      fullReload = true
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
    }
    return true
  }
  // a clear (logout, login) while this runs makes every store call below a no-op
  const at = storeEpoch()
  // and a session another tab started makes its writes no-ops too
  binding ??= bindSession()
  const session = binding.current()
  const user = await queryClient.fetchQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: TEN_MINUTES })
  const raw = await queryClient.fetchQuery({ queryKey: queryKeys.accounts, queryFn: fetchAccounts, staleTime: TEN_MINUTES })
  if (superseded()) {
    return []
  }
  const accounts = raw.filter((a) => !isPendingForMe(a, user.id))
  if (!hasRevisions(accounts)) {
    const list = await transactionApi.getTransactionList()
    if (!opts.signal?.aborted && storeEpoch() === at) {
      landing = { accounts: raw, revisions: null }
      refetchPayeesIfUnknown(queryClient, list.map((t) => t.payeeId))
    }
    return list
  }
  // Writes are never awaited: a write that does not complete on some device
  // must not hold the list. IndexedDB runs transactions on the same stores in
  // the order they were created, so a load started after a write still sees
  // it. Unsaved patches would otherwise be lost to the next boot.
  inBackground(flushWriteThrough(queryClient))
  // Reading the whole store on every sync would deserialize every bucket each
  // time; after the first sync (or a seeded restore) the page has them all.
  // null from the store: it did not answer in time — download everything.
  const stored = bucketsInMemory(queryClient) ?? (await tryLoadBuckets(user.id, at))
  if (superseded()) {
    return []
  }
  let out: SyncOutput
  try {
    out = await syncBuckets({
      accounts,
      stored: stored ?? new Map(),
      full: opts.full,
      fetch: (ids) => transactionApi.getAccountTransactionList(ids, opts.signal),
      // stored as each arrives, so a failed or interrupted download keeps what it got
      persist: (buckets) => {
        if (!opts.signal?.aborted && mayStore(user.id, session)) {
          inBackground(putBuckets(user.id, buckets, at))
        }
      },
      signal: opts.signal,
    })
  } catch (e) {
    // the cancel aborted the download itself
    if (superseded()) {
      return []
    }
    throw e
  }
  if (superseded()) {
    return []
  }
  if (mayStore(user.id, session)) {
    inBackground(deleteBuckets(user.id, out.removed, at))
  }
  if (opts.signal?.aborted) {
    return []
  }
  // after a clear (logout, login) nothing of this run may become the page's state
  if (storeEpoch() === at) {
    landing = { accounts: raw, revisions: new Map([...out.buckets].map(([id, b]) => [id, b.revision])) }
    refetchPayeesIfUnknown(queryClient, out.changed.flatMap((b) => b.items.map((t) => t.payeeId)))
    // a bucket the page already had, changed elsewhere (another device, an import and what the
    // AI job filled in on it): the views computed from the ledger are stale too
    if (out.changed.some((b) => movedElsewhere(stored?.get(b.accountId)?.revision, b.revision))) {
      invalidateBudgetViews(queryClient)
    }
  }
  return assemble(out.buckets)
}

function movedElsewhere(before: number | undefined, after: number): boolean {
  return before !== undefined && before !== RELOAD_REVISION && before !== after
}

// What a transaction write changes besides the transaction list, the low balance warnings included.
export function invalidateBudgetViews(queryClient: QueryClient): void {
  for (const queryKey of [queryKeys.budget, queryKeys.debts, queryKeys.budgetPlan, queryKeys.budgetTransactions, queryKeys.notifications]) {
    void queryClient.invalidateQueries({ queryKey })
  }
}
