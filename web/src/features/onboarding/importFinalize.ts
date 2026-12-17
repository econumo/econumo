import { useEffect } from 'react'
import { create } from 'zustand'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { mintIdempotencyKey } from '@/api/client'
import { finishOnboardingImport } from '@/api/onboarding'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { useUserData } from '@/features/user/queries'
import { writeUser } from '@/features/user/userCache'
import { classify } from '@/lib/keptKey'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId } from '@/lib/storage'
import { emptyDraft, loadDraft, saveDraft } from './draft'
import { notUser, scheduleAiRefresh, StepSessionChangedError } from './finishImport'
import { onboardingProgress } from './onboardingProgress'
import { notAppsDuringRecovery } from '@/features/apps/connectivity'

export type FinalizeState = 'pending' | 'failed' | 'done'

// `key` is the finish-import Idempotency-Key of this upload: every retry sends it again, so a
// lost answer comes back as a replay instead of a second finalisation.
export interface FinalizeEntry {
  uploadId: string
  ids: Id[]
  key: string
  state: FinalizeState
  // the upload only created accounts, every row failed: its failure copy must not claim rows landed
  noRows?: boolean
}

interface FinalizeStore {
  // by `${userId}:${uploadId}`
  entries: Record<string, FinalizeEntry>
}

export const useImportFinalizeStore = create<FinalizeStore>()(() => ({ entries: {} }))

const loaded = new Set<Id>()
const forgotten = new Set<Id>()
const inFlight = new Map<string, Promise<void>>()
// entries this tab only read from storage (another tab's, or restored) and has not run: storage owns them, so this tab never writes them back
const adopted = new Set<string>()
// the stored copy each adopted entry was last taken from, so a write about another upload is no word about it
const seen = new Map<string, string>()
const staleTimers = new Map<string, ReturnType<typeof setTimeout>>()
let listening = false

// A tab closed mid-request never settles its upload: after this long with no word in storage, this
// tab offers Retry setup, whose resend under the upload's own key replays if that request committed.
export const ADOPTED_PENDING_STALE_MS = 30_000

const STORAGE_PREFIX = 'econumo-import-finalize:'
const storageKey = (userId: Id) => `${STORAGE_PREFIX}${userId}`
const entryKey = (userId: Id, uploadId: string) => `${userId}:${uploadId}`
const ownerOf = (key: string) => key.slice(0, key.indexOf(':'))

function readStored(userId: Id): FinalizeEntry[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(storageKey(userId)) ?? '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter(
      (e): e is FinalizeEntry =>
        typeof e === 'object' &&
        e !== null &&
        typeof e.uploadId === 'string' &&
        typeof e.key === 'string' &&
        Array.isArray(e.ids) &&
        e.ids.every((id: unknown) => typeof id === 'string') &&
        (e.state === 'pending' || e.state === 'failed') &&
        (e.noRows === undefined || typeof e.noRows === 'boolean'),
    )
  } catch {
    return []
  }
}

// Merged with what storage holds: another tab's uploads stay, and only the ones this tab
// settled are dropped.
function persist(userId: Id): void {
  const mine = Object.entries(useImportFinalizeStore.getState().entries)
    .filter(([k]) => ownerOf(k) === userId && !adopted.has(k))
    .map(([, e]) => e)
  const merged = new Map(readStored(userId).map((e) => [e.uploadId, e]))
  for (const e of mine) {
    if (e.state === 'done') merged.delete(e.uploadId)
    else merged.set(e.uploadId, e)
  }
  try {
    if (merged.size === 0) localStorage.removeItem(storageKey(userId))
    else localStorage.setItem(storageKey(userId), JSON.stringify([...merged.values()]))
  } catch {
    // storage unavailable: after a reload the failed upload is no longer offered a retry
  }
}

function release(key: string): void {
  adopted.delete(key)
  seen.delete(key)
  const timer = staleTimers.get(key)
  if (timer !== undefined) clearTimeout(timer)
  staleTimers.delete(key)
}

function adopt(key: string, entry: FinalizeEntry): void {
  release(key)
  adopted.add(key)
  const copy = JSON.stringify(entry)
  seen.set(key, copy)
  if (entry.state !== 'pending') return
  staleTimers.set(
    key,
    setTimeout(() => {
      staleTimers.delete(key)
      if (!adopted.has(key) || seen.get(key) !== copy || inFlight.has(key)) return
      useImportFinalizeStore.setState((s) => {
        const e = s.entries[key]
        return e?.state === 'pending' ? { entries: { ...s.entries, [key]: { ...e, state: 'failed' } } } : s
      })
    }, ADOPTED_PENDING_STALE_MS),
  )
}

function update(key: string, change: Partial<FinalizeEntry>): void {
  useImportFinalizeStore.setState((s) => {
    const entry = s.entries[key]
    return entry ? { entries: { ...s.entries, [key]: { ...entry, ...change } } } : s
  })
  persist(ownerOf(key))
}

// Another tab's uploads, so this tab's onboarding waits for them too. One gone from storage was
// settled there; while this tab is not running it, the stored copy is the truth.
function syncFromStorage(userId: Id): void {
  const stored = new Map(readStored(userId).map((e) => [entryKey(userId, e.uploadId), e]))
  useImportFinalizeStore.setState((s) => {
    const entries = { ...s.entries }
    for (const [k, e] of Object.entries(s.entries)) {
      if (ownerOf(k) !== userId || inFlight.has(k) || e.state === 'done') continue
      const theirs = stored.get(k)
      if (!theirs) {
        delete entries[k]
        release(k)
      } else if (adopted.has(k) && seen.get(k) === JSON.stringify(theirs)) {
        continue
      } else if (theirs.state !== e.state || theirs.noRows !== e.noRows) {
        entries[k] = theirs
        adopt(k, theirs)
      }
    }
    for (const [k, e] of stored) {
      if (entries[k]) continue
      entries[k] = e
      adopt(k, e)
    }
    return { entries }
  })
}

function onStorage(event: StorageEvent): void {
  if (!event.key?.startsWith(STORAGE_PREFIX)) return
  const userId = event.key.slice(STORAGE_PREFIX.length)
  if (loaded.has(userId) && !forgotten.has(userId)) syncFromStorage(userId)
}

// An upload whose finalisation was in flight when the page went away is sent again: its key
// makes that safe whether or not the first request committed.
export function loadImportFinalize(queryClient: QueryClient, userId: Id): void {
  if (!listening && typeof window !== 'undefined') {
    listening = true
    window.addEventListener('storage', onStorage)
  }
  if (loaded.has(userId)) return
  loaded.add(userId)
  const restored = readStored(userId)
  if (restored.length === 0) return
  const current = useImportFinalizeStore.getState().entries
  const fresh = restored.filter((e) => !current[entryKey(userId, e.uploadId)])
  useImportFinalizeStore.setState((s) => ({
    entries: { ...Object.fromEntries(fresh.map((e) => [entryKey(userId, e.uploadId), e])), ...s.entries },
  }))
  // only read here: storage owns them until this tab runs one
  for (const e of fresh) adopt(entryKey(userId, e.uploadId), e)
  for (const e of fresh) {
    if (e.state === 'pending') void finalize(queryClient, entryKey(userId, e.uploadId)).catch(() => undefined)
  }
}

// Onboarding is over: the server finalises nothing any more, so nothing is left to retry or block.
function forgetUser(userId: Id): void {
  useImportFinalizeStore.setState((s) => ({ entries: Object.fromEntries(Object.entries(s.entries).filter(([k]) => ownerOf(k) !== userId)) }))
  for (const k of [...adopted]) if (ownerOf(k) === userId) release(k)
  loaded.add(userId)
  forgotten.add(userId)
  try {
    localStorage.removeItem(storageKey(userId))
  } catch {
    // nothing stored either
  }
}

function finalize(queryClient: QueryClient, key: string): Promise<void> {
  let running = inFlight.get(key)
  if (!running) {
    running = run(queryClient, key).finally(() => inFlight.delete(key))
    inFlight.set(key, running)
  }
  return running
}

async function run(queryClient: QueryClient, key: string): Promise<void> {
  const entry = useImportFinalizeStore.getState().entries[key]
  if (!entry || entry.state === 'done') return
  const userId = ownerOf(key)
  // retried here, the upload is this tab's from now on
  release(key)
  update(key, { state: 'pending' })
  // under another session the call would add this user's accounts to the signed-in user's budget
  const session = getSessionUserId()
  if (session !== null && session !== userId) {
    update(key, { state: 'failed' })
    throw new StepSessionChangedError()
  }
  try {
    const result = await finishOnboardingImport({ accountIds: entry.ids }, { idempotencyKey: entry.key })
    await queryClient.cancelQueries({ queryKey: queryKeys.user })
    writeUser(queryClient, result.user, 'mutation')
    if (onboardingProgress(result.user) !== null) {
      const draft = loadDraft(userId) ?? emptyDraft()
      draft.budgetId = result.budgetId || draft.budgetId
      saveDraft(userId, draft)
    }
    void queryClient.invalidateQueries({ predicate: (q) => notUser(q) && notAppsDuringRecovery(queryClient)(q) })
    trackEvent(METRICS.ONBOARDING_IMPORT_FINISHED, { budget: result.budgetId !== '' })
    scheduleAiRefresh(queryClient)
  } catch (err) {
    // the call may have committed with its answer lost: the lists and the user are read again
    void queryClient.invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })
    // a replay is this upload's finalisation, committed earlier
    if (classify(err) !== 'replay') {
      update(key, { state: 'failed' })
      throw err
    }
  }
  settleCovered(key, entry.ids)
  update(key, { state: 'done' })
}

// A failed upload whose accounts a later finalisation carried (an Import pressed again after the
// accounts step failed) has nothing left to do: the server added them with that one.
function settleCovered(key: string, ids: Id[]): void {
  const userId = ownerOf(key)
  const sent = new Set(ids)
  for (const [k, e] of Object.entries(useImportFinalizeStore.getState().entries)) {
    if (k === key || ownerOf(k) !== userId || inFlight.has(k) || e.state !== 'failed' || !e.ids.every((id) => sent.has(id))) continue
    release(k)
    update(k, { state: 'done' })
  }
}

// Settles an upload that landed rows or created accounts during onboarding: its accounts join the
// budget, and the first one also creates the budget and starts the AI review. A retried chunk of the
// same upload reuses its entry, so it is never finalised twice.
export function finalizeImport(queryClient: QueryClient, userId: Id, uploadId: string, ids: Id[], landed = true): Promise<void> {
  loadImportFinalize(queryClient, userId)
  const key = entryKey(userId, uploadId)
  const existing = useImportFinalizeStore.getState().entries[key]
  if (existing?.state === 'done') return Promise.resolve()
  if (!existing) {
    const entry: FinalizeEntry = { uploadId, ids, key: mintIdempotencyKey(), state: 'pending', ...(landed ? {} : { noRows: true }) }
    useImportFinalizeStore.setState((s) => ({ entries: { ...s.entries, [key]: entry } }))
    persist(userId)
  } else if (landed && existing.noRows) {
    update(key, { noRows: false })
  }
  return finalize(queryClient, key)
}

export async function retryImportFinalize(queryClient: QueryClient, userId: Id): Promise<void> {
  // another tab's upload still under way there is left to that tab
  const open = Object.entries(useImportFinalizeStore.getState().entries).filter(
    ([k, e]) => ownerOf(k) === userId && e.state !== 'done' && !(adopted.has(k) && e.state === 'pending'),
  )
  const results = await Promise.allSettled(open.map(([k]) => finalize(queryClient, k)))
  const failure = results.find((r): r is PromiseRejectedResult => r.status === 'rejected')
  if (failure) throw failure.reason
}

function statusOf(entries: Record<string, FinalizeEntry>, userId: Id | undefined): 'failed' | 'pending' | null {
  if (!userId) return null
  let status: 'failed' | 'pending' | null = null
  for (const [k, e] of Object.entries(entries)) {
    if (ownerOf(k) !== userId) continue
    if (e.state === 'failed') return 'failed'
    if (e.state === 'pending') status = 'pending'
  }
  return status
}

// Whether a failed upload landed rows, which picks the failure copy.
function failedWithRows(entries: Record<string, FinalizeEntry>, userId: Id | undefined): boolean {
  return Object.entries(entries).some(([k, e]) => ownerOf(k) === userId && e.state === 'failed' && !e.noRows)
}

export function importFinalizeStatus(userId: Id): 'failed' | 'pending' | null {
  return statusOf(useImportFinalizeStore.getState().entries, userId)
}

// The signed-in user's unsettled uploads, only while their onboarding is in progress.
export function useImportFinalize() {
  const queryClient = useQueryClient()
  const { data: user } = useUserData()
  const userId = user?.id
  const active = onboardingProgress(user) !== null
  const status = useImportFinalizeStore((s) => statusOf(s.entries, userId))
  const rowsLanded = useImportFinalizeStore((s) => failedWithRows(s.entries, userId))
  useEffect(() => {
    if (!userId) return
    if (active) loadImportFinalize(queryClient, userId)
    else forgetUser(userId)
  }, [userId, active, queryClient])
  return {
    status: active ? status : null,
    // with status 'failed': whether the failure copy may say the transactions are in
    rowsLanded,
    retry: () => (userId ? retryImportFinalize(queryClient, userId) : Promise.resolve()),
  }
}

export function resetImportFinalizeMemory(): void {
  useImportFinalizeStore.setState({ entries: {} })
  loaded.clear()
  forgotten.clear()
  inFlight.clear()
  for (const k of [...adopted]) release(k)
}
