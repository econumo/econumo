import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { onlineManager, type InvalidateQueryFilters, type Query, type QueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { appsAvailable } from '@/lib/config'
import { authorityTick } from './appKeys'
import { answerOf, answerState, errorStartTick, lastAppliedAnswer, subscribeAnswers } from './listAnswer'
import { lastDropTick, mountAppView, moveDrop, onDrop } from './listState'

export { dropSerial, mountedAppViews, onDrop } from './listState'

export const LIST_ATTEMPT_TIMEOUT_MS = 15_000
export const LIST_RECOVERY_DELAYS_MS = [5_000, 10_000, 20_000, 60_000]
export const OFFLINE_LIST_WAIT_MS = 4_000
export const INVALIDATION_WAIT_MS = 15_000

const APPS_ROOT = queryKeys.apps[0]

export interface ListRecovery {
  retain(appId: string): () => void
  offline(appId: string): boolean
  subscribe(fn: () => void): () => void
}

interface Attempt {
  tick: number
  fallback: ReturnType<typeof setTimeout>
}

interface State {
  client: QueryClient
  attempts: Map<number, Attempt>
  nextAttempt: number
  // the tick of the latest drop or 4 s fallback, and the start tick of the latest successful answer
  unresolvedAt: number
  resolvedBy: number
  retained: Map<string, number>
  // retained app → the tick it went offline at; only an answer started after it clears it
  offline: Map<string, number>
  listeners: Set<() => void>
  recovering: boolean
  timer: ReturnType<typeof setTimeout> | null
  step: number
  permit: boolean
  waiters: Set<() => void>
  edits: { tick: number; edit: (list: AppDto[]) => AppDto[] }[]
  settled: { tick: number; result: 'success' | 'error' }[]
  trailingAfter: number | null
  probe: (() => Promise<void>) | null
}

const states = new WeakMap<QueryClient, State>()

function isAppsQuery(query: Query): boolean {
  return query.queryKey[0] === APPS_ROOT && query.queryKey.length === 1
}

function stateOf(client: QueryClient): State {
  const known = states.get(client)
  if (known) {
    return known
  }
  const s: State = {
    client,
    attempts: new Map(),
    nextAttempt: 0,
    // created while offline (a browser starting offline): that drop was before any listener
    unresolvedAt: onlineManager.isOnline() ? 0 : lastDropTick(),
    resolvedBy: lastAppliedAnswer(client)?.start.tick ?? 0,
    retained: new Map(),
    offline: new Map(),
    listeners: new Set(),
    recovering: false,
    timer: null,
    step: 0,
    permit: false,
    waiters: new Set(),
    edits: [],
    settled: [],
    trailingAfter: null,
    probe: null,
  }
  states.set(client, s)
  onDrop(() => unresolve(s, lastDropTick()))
  onlineManager.subscribe(() => changed(s))
  subscribeAnswers(() => clearAnswered(s))
  client.getQueryCache().subscribe((event) => {
    if (event.type !== 'updated' || !isAppsQuery(event.query)) {
      return
    }
    const { action } = event
    if (action.type === 'success' && !action.manual) {
      const answer = answerOf(action.data as AppDto[] | undefined)
      if (answer !== null) {
        s.resolvedBy = Math.max(s.resolvedBy, answer.start.tick)
        settle(s, answer.start.tick, 'success')
      }
    } else if (action.type === 'error') {
      const tick = errorStartTick(action.error)
      if (tick !== null) {
        settle(s, tick, 'error')
      }
    }
  })
  return s
}

function settle(s: State, tick: number, result: 'success' | 'error'): void {
  s.settled.push({ tick, result })
  if (s.settled.length > 32) {
    s.settled.shift()
  }
  fireTrailing(s)
  changed(s)
}

function changed(s: State): void {
  for (const fn of [...s.listeners]) {
    fn()
  }
}

function markOffline(s: State, appId: string, tick: number): void {
  if (!s.offline.has(appId)) {
    s.offline.set(appId, tick)
  }
}

function unresolve(s: State, tick: number): void {
  s.unresolvedAt = Math.max(s.unresolvedAt, tick)
  for (const appId of s.retained.keys()) {
    markOffline(s, appId, tick)
  }
  recompute(s)
  changed(s)
}

function clearAnswered(s: State): void {
  const a = lastAppliedAnswer(s.client)
  if (a === null || !onlineManager.isOnline()) {
    return
  }
  let any = false
  for (const [appId, since] of [...s.offline]) {
    const state = answerState(a, appId).state
    if (a.start.tick > since && (state === 'applicable' || state === 'absent')) {
      s.offline.delete(appId)
      any = true
    }
  }
  if (any) {
    recompute(s)
    changed(s)
  }
}

function listResolvedIn(s: State): boolean {
  return onlineManager.isOnline() && (s.unresolvedAt === 0 || s.resolvedBy > s.unresolvedAt)
}

function recompute(s: State): void {
  const active = s.offline.size > 0
  if (active && !s.recovering) {
    s.recovering = true
    s.step = 0
    schedule(s)
  } else if (!active && s.recovering) {
    s.recovering = false
    s.permit = false
    if (s.timer !== null) {
      clearTimeout(s.timer)
      s.timer = null
    }
    const waiting = [...s.waiters]
    s.waiters.clear()
    for (const wake of waiting) {
      wake()
    }
  }
}

function schedule(s: State): void {
  const delay = LIST_RECOVERY_DELAYS_MS[Math.min(s.step, LIST_RECOVERY_DELAYS_MS.length - 1)]
  s.step += 1
  s.timer = setTimeout(() => {
    s.timer = null
    if (!s.recovering) {
      return
    }
    dispatchPoint(s)
    schedule(s)
  }, delay)
}

function appsQuery(s: State): Query | undefined {
  return s.client.getQueryCache().find({ queryKey: queryKeys.apps, exact: true })
}

// A point joining a request still on the wire grants nothing, so no permit is ever banked.
function dispatchPoint(s: State): void {
  if (s.attempts.size > 0) {
    return
  }
  s.permit = true
  const [waiter] = s.waiters
  if (waiter !== undefined) {
    s.waiters.delete(waiter)
    s.permit = false
    waiter()
    return
  }
  void s.client.refetchQueries({ queryKey: queryKeys.apps, exact: true }, { cancelRefetch: false })
  // A dispatch paused offline keeps its permit for when it runs; one that never started leaves none.
  if (s.permit && appsQuery(s)?.state.fetchStatus !== 'paused') {
    s.permit = false
  }
}

// null when the dispatch may go at once; otherwise it waits, abort-aware and without a
// request, for the next schedule point's permit or the end of recovery.
export function waitForPermit(client: QueryClient, ctx?: { readonly signal: AbortSignal }): Promise<void> | null {
  const s = stateOf(client)
  if (!s.recovering) {
    return null
  }
  if (s.permit) {
    s.permit = false
    return null
  }
  return new Promise((resolve, reject) => {
    // Read only here: reading the query's signal changes what an unmount does to the fetch.
    const signal = ctx?.signal
    const onAbort = () => {
      s.waiters.delete(wake)
      reject(signal?.reason ?? new Error('aborted'))
    }
    const wake = () => {
      signal?.removeEventListener('abort', onAbort)
      resolve()
    }
    s.waiters.add(wake)
    signal?.addEventListener('abort', onAbort, { once: true })
  })
}

export function beginListAttempt(client: QueryClient, tick: number = authorityTick()): number {
  const s = stateOf(client)
  const id = ++s.nextAttempt
  // Unresolved from just before the attempt's start: its own late answer, and any answer started
  // after it, resolve the fallback (on a slow server every answer may come after 4 s).
  const fallback = setTimeout(() => {
    if (s.attempts.has(id)) {
      unresolve(s, tick - 0.5)
    }
  }, OFFLINE_LIST_WAIT_MS)
  s.attempts.set(id, { tick, fallback })
  if (s.trailingAfter !== null && tick > s.trailingAfter) {
    s.trailingAfter = null
  }
  return id
}

export function endListAttempt(client: QueryClient, attempt: number, gotResponse: boolean): void {
  const s = stateOf(client)
  const a = s.attempts.get(attempt)
  if (a === undefined) {
    return
  }
  clearTimeout(a.fallback)
  s.attempts.delete(attempt)
  const oldest = Math.min(...[...s.attempts.values()].map((x) => x.tick))
  s.edits = s.edits.filter((e) => e.tick > oldest)
  if (!gotResponse) {
    moveDrop()
  }
  fireTrailing(s)
}

export function listResolved(client: QueryClient): boolean {
  return listResolvedIn(stateOf(client))
}

function useClientValue<T>(client: QueryClient, read: () => T): T {
  const subscribe = useCallback((changed: () => void) => {
    const onChange = changed
    const s = stateOf(client)
    s.listeners.add(onChange)
    const offOnline = onlineManager.subscribe(onChange)
    const offAnswers = subscribeAnswers(onChange)
    return () => {
      s.listeners.delete(onChange)
      offOnline()
      offAnswers()
    }
  }, [client])
  return useSyncExternalStore(subscribe, read, read)
}

export function useListResolved(client: QueryClient): boolean {
  return useClientValue(client, () => listResolved(client))
}

// appListQuery imports this module, so it hands its probe over instead.
export function bindListProbe(client: QueryClient, probe: () => Promise<void>): void {
  stateOf(client).probe = probe
}

export function listSettledSince(client: QueryClient, tick: number): { result: 'success' | 'error'; tick: number } | null {
  const settled = stateOf(client).settled
  for (let i = settled.length - 1; i >= 0; i--) {
    if (settled[i].tick > tick) {
      return settled[i]
    }
  }
  return null
}

export function useListSettledSince(client: QueryClient, tick: number | null): { result: 'success' | 'error'; tick: number } | null {
  const key = useClientValue(client, () => {
    const settled = tick === null ? null : listSettledSince(client, tick)
    return settled === null ? '' : `${settled.result}:${settled.tick}`
  })
  if (key === '') {
    return null
  }
  const [result, at] = key.split(':')
  return { result: result as 'success' | 'error', tick: Number(at) }
}

export function recordCacheEdit(client: QueryClient, edit: (list: AppDto[]) => AppDto[]): void {
  const s = stateOf(client)
  if (s.attempts.size > 0) {
    s.edits.push({ tick: authorityTick(), edit })
  }
}

export function replayCacheEdits(client: QueryClient, startTick: number, list: AppDto[]): AppDto[] {
  let next = list
  for (const e of stateOf(client).edits) {
    if (e.tick > startTick) {
      next = e.edit(next)
    }
  }
  return next
}

export function useMountedAppView(client: QueryClient, appId: string): void {
  useEffect(() => mountAppView(client, appId), [client, appId])
}

// At client creation, so a drop before any list request or view is heard.
export function installConnectivity(client: QueryClient): void {
  stateOf(client)
}

export function listRecovery(client: QueryClient): ListRecovery {
  const s = stateOf(client)
  return {
    retain(appId) {
      // With apps unavailable no list runs: browser connectivity alone decides.
      if (!appsAvailable()) {
        return () => {}
      }
      s.retained.set(appId, (s.retained.get(appId) ?? 0) + 1)
      if (!listResolvedIn(s)) {
        markOffline(s, appId, s.unresolvedAt || authorityTick())
      }
      recompute(s)
      changed(s)
      let released = false
      return () => {
        if (released) {
          return
        }
        released = true
        const left = (s.retained.get(appId) ?? 1) - 1
        if (left <= 0) {
          s.retained.delete(appId)
          s.offline.delete(appId)
        } else {
          s.retained.set(appId, left)
        }
        recompute(s)
        changed(s)
      }
    },
    offline(appId) {
      return s.offline.has(appId) || !onlineManager.isOnline()
    },
    subscribe(fn) {
      s.listeners.add(fn)
      return () => {
        s.listeners.delete(fn)
      }
    },
  }
}

export function useListOffline(client: QueryClient, appId: string): boolean {
  return useClientValue(client, () => {
    if (!appsAvailable()) {
      return !onlineManager.isOnline()
    }
    const s = stateOf(client)
    return s.retained.has(appId) ? listRecovery(client).offline(appId) : !listResolvedIn(s)
  })
}

export function recoveryActive(client: QueryClient): boolean {
  return stateOf(client).recovering
}

export function useListRecovery(client: QueryClient, appId: string, active: boolean): void {
  useEffect(() => (active ? listRecovery(client).retain(appId) : undefined), [client, appId, active])
}

export function requestAppsRefetch(client: QueryClient): Promise<void> {
  if (recoveryActive(client)) {
    return client.invalidateQueries({ queryKey: queryKeys.apps, refetchType: 'none' })
  }
  return client.invalidateQueries({ queryKey: queryKeys.apps })
}

export function notAppsDuringRecovery(client: QueryClient): (q: Query) => boolean {
  return (q) => !(q.queryKey[0] === APPS_ROOT && recoveryActive(client))
}

function fetchNow(s: State): void {
  if (s.recovering) {
    if (s.timer !== null) {
      clearTimeout(s.timer)
      s.timer = null
    }
    s.step = Math.max(0, s.step - 1)
    dispatchPoint(s)
    schedule(s)
    return
  }
  const query = appsQuery(s)
  // A list restored from storage that nothing has mounted yet has no queryFn: a refetch would only
  // fail, and a view mounting meanwhile would join it.
  if (query === undefined || query.isDisabled() || query.options.queryFn === undefined) {
    void s.probe?.()
    return
  }
  void s.client.refetchQueries({ queryKey: queryKeys.apps, exact: true }, { cancelRefetch: false })
}

// Runs once the request in flight settled, from the cache event or, for a cancelled fetch,
// from the end of its transport.
function fireTrailing(s: State): void {
  if (s.trailingAfter === null || s.attempts.size > 0 || appsQuery(s)?.state.fetchStatus === 'fetching') {
    return
  }
  s.trailingAfter = null
  fetchNow(s)
}

export function requestFreshAnswer(client: QueryClient, afterTick: number): void {
  const s = stateOf(client)
  const inFlight = [...s.attempts.values()]
  if (inFlight.some((a) => a.tick > afterTick)) {
    return
  }
  if (inFlight.length > 0) {
    s.trailingAfter = Math.max(s.trailingAfter ?? 0, afterTick)
    return
  }
  fetchNow(s)
}

export function boundedInvalidate(client: QueryClient, filters: InvalidateQueryFilters): Promise<void> {
  return bounded(client.invalidateQueries(filters))
}

/** Fetches both lists of the sidebar again: a move may rewrite the keys of other rows of either kind. */
export function refetchAppsAndAccounts(client: QueryClient): Promise<unknown> {
  return Promise.all([bounded(requestAppsRefetch(client)), boundedInvalidate(client, { queryKey: queryKeys.accounts })])
}

export function bounded(p: Promise<unknown>): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, INVALIDATION_WAIT_MS)
    void p.catch(() => undefined).finally(() => {
      clearTimeout(timer)
      resolve()
    })
  })
}
