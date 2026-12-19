import { useCallback, useSyncExternalStore } from 'react'
import { hashKey, notifyManager, type QueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { getToken } from '@/lib/storage'
import { watchAnswers } from './answers'
import { authorityAppIds, authorityEpoch, authorityTick, keySnapshot, onEpochMove, pendingAppIds, type KeySnapshot } from './appKeys'
import { SessionChangedError } from './errors'
import { dropSerial, mountedAppViews, onDrop } from './listState'
import { allowedHere } from './savedEligibility'

export interface ListStart {
  token: string
  tick: number
  dropSerial: number
  keys: Map<string, KeySnapshot>
}

export type AppAnswerResult = 'applicable' | 'absent' | 'inconclusive'

export interface ListAnswer {
  session: string | null
  token: string
  receivedAt: number
  start: ListStart
  entries: ReadonlyMap<string, AppDto>
  results: ReadonlyMap<string, { result: AppAnswerResult; since: number }> | null
  ownMoves: Map<string, number>
}

export type AnswerState = { state: 'pending' } | { state: 'inconclusive' } | { state: 'absent' } | { state: 'applicable'; entry: AppDto }

const APPS_HASH = hashKey(queryKeys.apps)

// Keyed by the very array the query function returned (structuralSharing is off), so an
// array made by setQueryData or a restore carries no answer, and a cancelled fetch's array,
// which never reaches the cache, cannot lend its answer to another.
const answers = new WeakMap<AppDto[], ListAnswer>()
const stamps = new WeakMap<AppDto[], string>()
const applied = new WeakMap<QueryClient, ListAnswer>()
const watched = new WeakSet<QueryClient>()
const errorStarts = new WeakMap<object, number>()

// authority.ts binds the positive rule here: it imports this module, so it hands its handler over.
let onApplied: ((client: QueryClient, answer: ListAnswer) => void) | null = null

export function bindAnswerApplied(fn: (client: QueryClient, answer: ListAnswer) => void): void {
  onApplied = fn
}

let serial = 0
const listeners = new Set<() => void>()

function notify(): void {
  serial += 1
  for (const fn of [...listeners]) {
    fn()
  }
}

export function subscribeAnswers(fn: () => void): () => void {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

export function startListRequest(client: QueryClient): ListStart {
  const token = getToken()
  if (token === null) {
    throw new SessionChangedError()
  }
  const ids = new Set([...authorityAppIds(), ...pendingAppIds(), ...mountedAppViews(client)])
  const keys = new Map([...ids].map((id) => [id, keySnapshot(id)]))
  return { token, tick: authorityTick(), dropSerial: dropSerial(), keys }
}

export function attachAnswer(list: AppDto[], answer: ListAnswer): void {
  answers.set(list, answer)
}

export function answerOf(list: AppDto[] | undefined): ListAnswer | null {
  return list === undefined ? null : (answers.get(list) ?? null)
}

export function markErrorStart(err: unknown, tick: number): void {
  if (typeof err === 'object' && err !== null) {
    errorStarts.set(err, tick)
  }
}

export function errorStartTick(err: unknown): number | null {
  return typeof err === 'object' && err !== null ? (errorStarts.get(err) ?? null) : null
}

export function lastAppliedAnswer(client: QueryClient): ListAnswer | null {
  return applied.get(client) ?? null
}

export function clearAppliedAnswer(client: QueryClient): void {
  if (applied.delete(client)) {
    notify()
  }
}

export function installAnswerWatch(client: QueryClient): void {
  watchAnswers(client)
  if (watched.has(client)) {
    return
  }
  watched.add(client)
  // A drop or an epoch move (null: issuer-wide) can turn any app's state 'inconclusive' without a
  // new answer, so every reader of the answers hears of them.
  onEpochMove(() => notify())
  onDrop(() => notify())
  client.getQueryCache().subscribe((event) => {
    if (event.query.queryHash !== APPS_HASH) {
      return
    }
    if (event.type === 'removed') {
      clearAppliedAnswer(client)
      return
    }
    if (event.type !== 'updated' || event.action.type !== 'success' || event.action.manual) {
      return
    }
    const answer = answerOf(event.action.data as AppDto[] | undefined)
    if (answer !== null) {
      applied.set(client, answer)
      notify()
      onApplied?.(client, answer)
    }
  })
}

export function publishResults(client: QueryClient, a: ListAnswer, results: ReadonlyMap<string, { result: AppAnswerResult; since: number }>): boolean {
  if (lastAppliedAnswer(client) !== a || getToken() !== a.token || dropSerial() !== a.start.dropSerial) {
    return false
  }
  a.results = results
  notify()
  return true
}

function eligible(entry: AppDto | undefined): boolean {
  return entry !== undefined && entry.isInstalled && entry.isApproved && allowedHere(entry)
}

export function answerState(a: ListAnswer | null, appId: string): AnswerState {
  if (a === null) {
    return { state: 'pending' }
  }
  if (a.start.dropSerial !== dropSerial()) {
    return { state: 'inconclusive' }
  }
  const result = a.results?.get(appId)
  const since = result?.since ?? a.start.tick
  const epoch = authorityEpoch(appId)
  if (epoch > since && a.ownMoves.get(appId) !== epoch) {
    return { state: 'inconclusive' }
  }
  if (a.results === null) {
    return { state: 'pending' }
  }
  const entry = a.entries.get(appId)
  if (result === undefined) {
    return eligible(entry) ? { state: 'inconclusive' } : { state: 'absent' }
  }
  if (result.result === 'applicable') {
    return entry === undefined ? { state: 'inconclusive' } : { state: 'applicable', entry }
  }
  return { state: result.result }
}

export function applicableEntry(a: ListAnswer | null, appId: string): AppDto | null {
  const s = answerState(a, appId)
  return s.state === 'applicable' ? s.entry : null
}

export function whenSettled(
  client: QueryClient,
  appId: string,
  withinMs: number,
  settled: (s: AnswerState) => boolean = (s) => s.state !== 'pending',
): Promise<AnswerState> {
  installAnswerWatch(client)
  return new Promise((resolve) => {
    let done = false
    let off = () => {}
    const finish = (s: AnswerState) => {
      if (done) {
        return
      }
      done = true
      clearTimeout(timer)
      off()
      resolve(s)
    }
    const timer = setTimeout(() => finish(answerState(lastAppliedAnswer(client), appId)), withinMs)
    const check = () => {
      const s = answerState(lastAppliedAnswer(client), appId)
      if (settled(s)) {
        finish(s)
      }
    }
    off = subscribeAnswers(check)
    check()
  })
}

export function freshSince(client: QueryClient, mountTick: number): boolean {
  const a = lastAppliedAnswer(client)
  return a !== null && a.start.tick > mountTick
}

function answerSerial(): number {
  return serial
}

export function useAnswerSerial(client: QueryClient): number {
  const subscribe = useCallback((changed: () => void) => {
    // Batched like the query observers, so a render never lands between a cache write and the
    // mutation callbacks that follow it.
    const onChange = notifyManager.batchCalls(changed)
    installAnswerWatch(client)
    return subscribeAnswers(onChange)
  }, [client])
  return useSyncExternalStore(subscribe, answerSerial, answerSerial)
}

export function registerRestoredStamp(list: AppDto[], session: string): void {
  stamps.set(list, session)
}

export function listSessionOf(list: AppDto[] | undefined): string | null {
  if (list === undefined) {
    return null
  }
  return answers.get(list)?.session ?? stamps.get(list) ?? null
}

export function carryStamp(prev: AppDto[] | undefined, next: AppDto[]): void {
  const session = listSessionOf(prev)
  if (session !== null && prev !== next) {
    stamps.set(next, session)
  }
}
