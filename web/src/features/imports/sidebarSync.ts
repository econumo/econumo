import { onlineManager, type QueryClient } from '@tanstack/react-query'
import axios from 'axios'
import * as importsApi from '@/api/imports'
import type { Id } from '@/api/types'
import type { SyncImportSourceResultDto } from '@/api/dto/imports'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { decryptCredential, loadStoredKey } from '@/lib/importCrypto'
import { METRICS, trackEvent } from '@/lib/metrics'
import { invalidateLedgerViews, scheduleSuggestionRefresh } from './suggestionRefresh'
import { syncStartDate } from './syncWindow'
import { descriptorFor, isPullProvider } from './providers'
import { credentialBinding } from './usePullCredential'
import { bridgesQueryOptions } from './useBridges'
import { refreshPendingBank } from './queries'

// The sidebar's sync button also pulls every pull source, but each at most once per interval:
// every sync is a real round trip to the bank bridge. Any attempt the server answered counts,
// from any surface (a source's page has no limit), so a tap right after a manual sync does not
// sync that source again.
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
  trackEvent(METRICS.IMPORT_SYNC, { trigger: result.run.trigger, imported: result.run.importedCount, matched: result.run.matchedCount, pending: result.pendingCount ?? 0, from })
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

// Syncs each connected pull source that is due and whose access URL this device can decrypt,
// least recently attempted first; resolves null when nothing was attempted. Silent on failure:
// a failing sync shows up in the Inbox.
export async function syncPullSourcesIfDue(queryClient: QueryClient, now = Date.now()): Promise<SidebarSyncTotals | null> {
  if (running || !window.isSecureContext || !onlineManager.isOnline()) {
    return null
  }
  running = true
  try {
    const sources = await queryClient.fetchQuery({ queryKey: queryKeys.importSources, queryFn: importsApi.getImportSourceList, staleTime: TEN_MINUTES })
    if (!sources.some((s) => isPullProvider(s.provider) && s.credentialCiphertext)) {
      return null
    }
    // a failed list leaves SimpleFIN's sources: it never reads as "these bridges are gone" anywhere else
    const bridges = await queryClient.fetchQuery(bridgesQueryOptions()).catch(() => [])
    const due = sources
      .filter((s) => s.credentialCiphertext && descriptorFor(s.provider, bridges) !== null)
      .map((source) => ({ source, last: lastPullSync(source.id, now) }))
      .filter(({ last }) => now - last >= SIDEBAR_SYNC_INTERVAL_MS)
      .sort((a, b) => a.last - b.last)
      .map(({ source }) => source)
    if (due.length === 0) {
      return null
    }
    const [wrapped, local] = await Promise.all([
      queryClient.fetchQuery({ queryKey: queryKeys.importCredentialKey, queryFn: importsApi.getImportCredentialKey, staleTime: TEN_MINUTES }),
      loadStoredKey(),
    ])
    if (!wrapped || local?.tag !== wrapped.wrappedDataKey) {
      return null // locked on this device: only a source's page asks for the passphrase
    }
    const totals: SidebarSyncTotals = { imported: 0, matched: 0, failed: 0, pending: 0 }
    let attempted = false
    // one source at a time: each sync holds the single SQLite writer
    for (const source of due) {
      let accessUrl: string
      try {
        accessUrl = await decryptCredential(source.credentialCiphertext)
      } catch {
        continue // under an older key: its page asks for a reconnect, the others go on
      }
      try {
        const result = await importsApi.syncImportSource(source.id, accessUrl, syncStartDate(source))
        attempted = true
        afterPullSync(queryClient, source.id, credentialBinding(source, wrapped.wrappedDataKey), result, 'sidebar')
        notePullSync(source.id, now)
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
