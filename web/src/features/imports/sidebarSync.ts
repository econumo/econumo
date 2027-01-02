import { onlineManager, type QueryClient } from '@tanstack/react-query'
import axios from 'axios'
import * as importsApi from '@/api/imports'
import type { Id } from '@/api/types'
import type { ImportCredentialKeyDto, ImportSourceDto, SyncImportSourceResultDto } from '@/api/dto/imports'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { decryptCredential, loadStoredKey } from '@/lib/importCrypto'
import { METRICS, trackEvent } from '@/lib/metrics'
import { invalidateLedgerViews, scheduleSuggestionRefresh } from './suggestionRefresh'
import { formatDate, parseUtcDateTime } from '@/lib/datetime'
import { runSession } from './bridge/runSession'
import { DEFAULT_SYNC_INTERVAL_HOURS, syncStartDate } from './syncWindow'
import { descriptorFor, isEBridgeProvider, isPullProvider } from './providers'
import { credentialBinding } from './usePullCredential'
import { bridgesQueryOptions } from './useBridges'
import { refreshPendingBank } from './queries'

// The sidebar's sync button also syncs every bank source that is due: the interval its user
// chose has passed since its last sync, on any device. A source's own page has no limit.
// A failed sync does not move that time, so attempts are spaced by this much as well. Any
// attempt the server answered counts, from any surface.
export const SIDEBAR_SYNC_INTERVAL_MS = 10 * 60 * 1000
const LAST_SYNC_PREFIX = 'econumo.pullSyncAt.'

// Kept in memory too: on a device whose storage throws, every pass would otherwise start at the
// same source and, under 429, never reach the last one.
const lastAttempts = new Map<Id, number>()

export function resetPullSyncTimers() {
  lastAttempts.clear()
}

// A time after now was written under a clock set forward, in storage or in this page's memory:
// kept, it would block this source's background sync until that time, and notePullSync could
// never write an earlier one.
function notAfter(at: number, now: number): number {
  return at > now ? 0 : at
}

function storedPullSync(sourceId: Id, now: number): number {
  try {
    return notAfter(Number(localStorage.getItem(LAST_SYNC_PREFIX + sourceId)) || 0, now)
  } catch {
    return 0
  }
}

// `now` is a pass's start: a sync noted while that pass ran is later than it, not in the future.
export function lastPullSync(sourceId: Id, now = Date.now()): number {
  const latest = Math.max(now, Date.now())
  return Math.max(notAfter(lastAttempts.get(sourceId) ?? 0, latest), storedPullSync(sourceId, latest))
}

export function notePullSync(sourceId: Id, now = Date.now()) {
  const at = Math.max(now, lastPullSync(sourceId, now))
  lastAttempts.set(sourceId, at)
  try {
    localStorage.setItem(LAST_SYNC_PREFIX + sourceId, String(at))
  } catch {
    // the in-memory copy still spaces this source's syncs while the page lives
  }
}

// A 429 is the server's rate limit, not an answer about the source: it is not an attempt.
function isRateLimited(err: unknown): boolean {
  return axios.isAxiosError(err) && err.response?.status === 429
}

// Only a failure the server answered says anything about the source. With no answer (offline,
// DNS, a timeout) the sync may never have reached it, and a 429 is the rate limit.
export function failedSyncWasAttempt(err: unknown): boolean {
  return axios.isAxiosError(err) && err.response !== undefined && !isRateLimited(err)
}

// What a sync changes, refreshed the same way whichever surface ran it. The accounts go only
// under the credential the sync was run with: one that finishes after a reconnect or a key
// change must not replace the list of the credential the page shows now.
export function afterPullSync(queryClient: QueryClient, sourceId: Id, binding: string, result: SyncImportSourceResultDto, from: 'settings' | 'sidebar') {
  notePullSync(sourceId)
  queryClient.setQueryData(queryKeys.importExternalAccounts(sourceId, binding), result.accounts)
  void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
  void queryClient.invalidateQueries({ queryKey: queryKeys.importQueue })
  void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
  void queryClient.invalidateQueries({ queryKey: queryKeys.payees })
  if (result.run.importedCount > 0) scheduleSuggestionRefresh(queryClient)
  void queryClient.invalidateQueries({ queryKey: ['importRuns'] })
  void refreshPendingBank(queryClient)
  if (result.run.importedCount + result.run.matchedCount + result.run.amountsUpdatedCount > 0) {
    invalidateLedgerViews(queryClient)
  }
  const metric = isEBridgeProvider(result.run.provider) ? METRICS.BRIDGE_SYNC : METRICS.IMPORT_SYNC
  trackEvent(metric, { trigger: result.run.trigger, imported: result.run.importedCount, matched: result.run.matchedCount, pending: result.pendingCount ?? 0, from })
}

// a failed sync still wrote a run row, and the source's lastRunStatus must
// reach the Inbox badge immediately; a run that failed after committing some
// accounts may have changed their holds
export function afterFailedPullSync(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: ['importRuns'] })
  void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
  void refreshPendingBank(queryClient)
}

let running = false

export interface SidebarSyncTotals {
  imported: number
  matched: number
  failed: number
  pending: number
}

// A bank may keep saying "still working"; the other sources wait behind it.
const BANK_SYNC_LIMIT_MS = 5 * 60_000

type Outcome = SyncImportSourceResultDto | 'failed' | 'not-attempted'

// Nobody is there to answer the bank: a sync that needs the user ends as a failed run.
async function syncBank(queryClient: QueryClient, source: ImportSourceDto, key: ImportCredentialKeyDto, now: number): Promise<Outcome> {
  if (!isEBridgeProvider(source.provider) || !source.connectionId) {
    return 'not-attempted'
  }
  const period = { startDate: syncStartDate(source), endDate: formatDate(new Date()) }
  const done = await runSession(
    { sourceId: source.id, connectionId: source.connectionId, provider: source.provider, key, interactive: false, period, skipIfBusy: true, unlessSyncedSince: now - SIDEBAR_SYNC_INTERVAL_MS },
    { signal: AbortSignal.timeout(BANK_SYNC_LIMIT_MS) },
  )
  if (done.kind === 'accounts' && done.answer.run) {
    const result = { run: done.answer.run, accounts: done.answer.accounts, pendingCount: done.answer.pendingCount }
    afterPullSync(queryClient, source.id, source.connectionId, result, 'sidebar')
    return result
  }
  if (done.kind === 'recent') {
    notePullSync(source.id, done.at)
  }
  if (done.kind === 'ended') {
    void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
  }
  if (done.kind === 'busy' || done.kind === 'recent' || done.kind === 'ended' || done.kind === 'locked') {
    return 'not-attempted'
  }
  afterFailedPullSync(queryClient)
  return 'failed'
}

const HOUR_MS = 3_600_000

function isDue(source: ImportSourceDto, now: number): boolean {
  // with no account mapped there is nothing a sync could import
  if (!source.cards.some((c) => c.state === 'mapped') || now - lastPullSync(source.id, now) < SIDEBAR_SYNC_INTERVAL_MS) {
    return false
  }
  if (!source.lastSyncedAt) {
    return true
  }
  // the server's clock may be a little ahead; a time far ahead says nothing
  const since = Math.abs(now - parseUtcDateTime(source.lastSyncedAt).getTime())
  return since >= (source.syncIntervalHours ?? DEFAULT_SYNC_INTERVAL_HOURS) * HOUR_MS
}

// Syncs each connected source that is due and whose access this device holds, least recently
// attempted first; resolves null when nothing was attempted. Silent on failure: a failing sync
// shows up in the Inbox.
export async function syncPullSourcesIfDue(queryClient: QueryClient, now = Date.now()): Promise<SidebarSyncTotals | null> {
  if (running || !window.isSecureContext || !onlineManager.isOnline()) {
    return null
  }
  running = true
  try {
    const sources = await queryClient.fetchQuery({ queryKey: queryKeys.importSources, queryFn: importsApi.getImportSourceList, staleTime: TEN_MINUTES })
    const hasPull = sources.some((s) => isPullProvider(s.provider) && s.credentialCiphertext)
    const hasBank = sources.some((s) => isEBridgeProvider(s.provider) && s.background)
    if (!hasPull && !hasBank) {
      return null
    }
    // a failed list leaves SimpleFIN's sources: it never reads as "these bridges are gone" anywhere else
    const bridges = hasPull ? await queryClient.fetchQuery(bridgesQueryOptions()).catch(() => []) : []
    const due = sources
      .filter((s) => (isEBridgeProvider(s.provider) ? s.background && s.connected : s.credentialCiphertext && descriptorFor(s.provider, bridges) !== null))
      .filter((s) => isDue(s, now))
      .map((source) => ({ source, last: lastPullSync(source.id, now) }))
      .sort((a, b) => a.last - b.last)
      .map(({ source }) => source)
    if (due.length === 0) {
      return null
    }
    const [key, local] = await Promise.all([
      queryClient.fetchQuery({ queryKey: queryKeys.importCredentialKey, queryFn: importsApi.getImportCredentialKey, staleTime: TEN_MINUTES }),
      loadStoredKey(),
    ])
    if (!key || local?.tag !== key.wrappedDataKey) {
      return null // locked on this device: only a source's page asks for the passphrase
    }
    const totals: SidebarSyncTotals = { imported: 0, matched: 0, failed: 0, pending: 0 }
    let attempted = false
    // one source at a time: each sync holds the single SQLite writer
    for (const source of due) {
      let accessUrl = ''
      if (isPullProvider(source.provider)) {
        try {
          accessUrl = await decryptCredential(source.credentialCiphertext)
        } catch {
          continue // under an older key: its page asks for a reconnect, the others go on
        }
      }
      try {
        let result: Outcome
        if (isPullProvider(source.provider)) {
          result = await importsApi.syncImportSource(source.id, accessUrl, syncStartDate(source))
          afterPullSync(queryClient, source.id, credentialBinding(source, key.wrappedDataKey), result, 'sidebar')
        } else {
          result = await syncBank(queryClient, source, key, now)
          if (result === 'not-attempted') {
            continue
          }
        }
        attempted = true
        notePullSync(source.id, now)
        if (result === 'failed') {
          totals.failed += 1
          continue
        }
        totals.imported += result.run.importedCount
        totals.matched += result.run.matchedCount
        totals.pending += result.pendingCount ?? 0
        if (result.run.status !== 'completed') {
          totals.failed += 1
        }
      } catch (err) {
        if (isRateLimited(err)) {
          break // the rest wait for the next pass, which starts with them
        }
        afterFailedPullSync(queryClient)
        if (!failedSyncWasAttempt(err)) {
          continue // stays due, and first in line next pass; a timeout on one source must not hold up the rest
        }
        attempted = true
        notePullSync(source.id, now)
        totals.failed += 1
      }
    }
    return attempted ? totals : null
  } catch {
    return null
  } finally {
    running = false
  }
}
