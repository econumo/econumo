import type { QueryClient } from '@tanstack/react-query'
import type { AppDto, AppRemovalDto } from '@/api/dto/apps'
import { appsIssuer } from '@/lib/config'
import { getSessionUserId, getToken } from '@/lib/storage'
import { appApproval } from './appFields'
import {
  accessOf,
  authorityAppIds,
  authorityEpoch,
  authorityOf,
  authorityTick,
  bumpAuthorityEpoch,
  bumpIssuerEpoch,
  classify,
  deletionPending,
  onDeletionRefused,
  grantOf,
  invalidateWriters,
  keySnapshot,
  materializeStop,
  pendingAppIds,
  pendingAuthority,
  readRepair,
  readStop,
  removeStop,
  removeStopsWhere,
  savedStoreOff,
  setTrustedAuthority,
  trustedAuthority,
  turnSavedStoreOff,
  writeAuthority,
  type AuthorityFields,
  type KeySnapshot,
} from './appKeys'
import { recoveryActive, requestFreshAnswer } from './connectivity'
import type { AppRefusal } from './errors'
import { clearLauncherOverride, resetLauncherOverrides } from './launcherStore'
import { answerState, applicableEntry, bindAnswerApplied, lastAppliedAnswer, publishResults, type AppAnswerResult, type ListAnswer, type ListStart } from './listAnswer'
import { dropSerial, mountedAppViews } from './listState'
import { renewConfirmedAt } from './savedStore'
import { entryOf } from './savedEligibility'
import { runUnderLock } from './webLocks'

type Result = { result: AppAnswerResult; since: number }

const NO_SNAPSHOT: KeySnapshot = { stop: null, repair: null, trusted: null, epoch: 0, pending: [] }

const lockName = (appId: string) => `econumo-app-authority:${appId}`

function nonNull<T>(v: T | null | undefined): v is T {
  return v !== null && v !== undefined
}

// null: missing or revoked, which no holder may keep.
function fieldsFor(entry: AppDto | undefined): AuthorityFields | null {
  if (entry === undefined) {
    return null
  }
  const f = authorityOf(entryOf(entry))
  return f.revoked ? null : f
}

function sameGrant(a: AuthorityFields | null, b: AuthorityFields | null): boolean {
  return a === null ? b === null : b !== null && grantOf(a) === grantOf(b)
}

function lossAgainst(held: AuthorityFields, next: AuthorityFields | null): boolean {
  if (next === null) {
    return true
  }
  return classify(held, held.approval === '' && next.approval !== '' ? { ...next, approval: '' } : next) === 'loss'
}

const sameStopId = (a: { id: string } | null, b: { id: string } | null) => (a?.id ?? null) === (b?.id ?? null)

// Per tab and per session: the token each entry was made under is checked on every read.
const held = new Map<string, string>()
const applicableStops = new Map<string, { token: string; stop: string | null }>()
const confirmations = new Map<string, { token: string; at: Map<string, number> }>()
const confirmListeners = new Map<string, Set<(approval: string, at: number) => void>>()
const contexts = new WeakMap<AppDto, AppMutationContext>()
const applying = new WeakMap<ListAnswer, Promise<ReadonlyMap<string, Result>>>()
const deferredBy = new Map<string, QueryClient>()

interface Concerns {
  key: (f: AuthorityFields) => boolean
  trusted: (f: AuthorityFields) => boolean
  writer: (f: AuthorityFields) => boolean
}

// The holders an answer asked under `snap` takes away. It must be a loss against what was held at
// the start: an answer that only lacks a grant added since is older than the holder, which stays.
// A real loss also takes a holder rewritten since under the same access (save(null)'s new key).
// A waiting writer needs no such care: the epoch move refuses it anyway.
function lossSince(snap: KeySnapshot, next: AuthorityFields | null): Concerns {
  const lost = (f: AuthorityFields) => lossAgainst(f, next)
  const since = (start: AuthorityFields | null) => (f: AuthorityFields) =>
    start !== null && accessOf(f) === accessOf(start) && lost(start) && lost(f)
  const atStart = [snap.stop, snap.trusted, ...snap.pending].filter(nonNull).map(accessOf)
  return { key: since(snap.stop), trusted: since(snap.trusted), writer: (f) => atStart.includes(accessOf(f)) && lost(f) }
}

// `voidedAsks`: a list answer's loss, which no mutation's own refetch follows.
function lossOn(client: QueryClient, appId: string, token: string, c: Concerns, own?: ListAnswer, refetch = true, voidedAsks = false): void {
  if (getToken() !== token) {
    return
  }
  let removed = false
  const key = readStop(appId)
  if (key !== null && c.key(key)) {
    removeStop(appId)
    removed = true
  }
  const t = trustedAuthority(appId)
  if (t !== null && c.trusted(t)) {
    setTrustedAuthority(appId, null)
    removed = true
  }
  if (invalidateWriters(appId, c.writer)) {
    removed = true
  }
  held.set(appId, token)
  clearLauncherOverride(appId)
  // The move voids an applicable result even when every holder is newer than the evidence (a
  // cancelled request from before an approval answering late): only a fresh answer restores it.
  const voided = voidedAsks && applicableEntry(lastAppliedAnswer(client), appId) !== null
  const moved = bumpAuthorityEpoch(appId, (m) => own?.ownMoves.set(appId, m))
  if ((removed || voided) && refetch) {
    requestFreshAnswer(client, moved)
  }
}

export function applyLoss(client: QueryClient, appId: string, token: string, concerns: (a: AuthorityFields) => boolean, own?: ListAnswer): void {
  lossOn(client, appId, token, { key: concerns, trusted: concerns, writer: concerns }, own)
}

// `own`: the answer carrying the evidence, so its own move does not void its own 'absent'.
export function applyLosses(client: QueryClient, list: AppDto[], start: ListStart, own?: ListAnswer): void {
  if (getToken() !== start.token) {
    return
  }
  const entries = new Map(list.map((app) => [app.id, app]))
  const selected = lastAppliedAnswer(client)
  const ids = new Set([...entries.keys(), ...start.keys.keys(), ...authorityAppIds(), ...pendingAppIds()])
  for (const id of selected?.entries.keys() ?? []) {
    if (applicableEntry(selected, id) !== null) {
      ids.add(id)
    }
  }
  for (const id of ids) {
    const entry = entries.get(id)
    const next = fieldsFor(entry)
    const applicable = selected === null ? null : fieldsFor(applicableEntry(selected, id) ?? undefined)
    const holders = [readStop(id), trustedAuthority(id), ...pendingAuthority(id), applicable].filter(nonNull)
    // A revoked entry is said outright; a missing one speaks only for an app this tab holds something for.
    const said = entry !== undefined && next === null
    if (!said && !holders.some((h) => lossAgainst(h, next))) {
      continue
    }
    lossOn(client, id, start.token, lossSince(start.keys.get(id) ?? NO_SNAPSHOT, next), own, true, true)
  }
}

interface Start {
  token: string
  tick: number
  dropSerial: number
  snap: KeySnapshot
  stillSelected: () => boolean
}

interface Established {
  result: Result | 'refused' | 'deferred'
}

// The positive rule for one app: anything is established only when the start still holds under
// the authority lock. `mine` is this call's own epoch move, which its later checks accept.
async function establish(appId: string, next: AuthorityFields | null, s: Start, ownMoves: Map<string, number> | null, ownAbsent: boolean): Promise<Established> {
  // Nothing is granted while this session's deletion is unanswered. Asking for a fresh list here
  // would only loop; a refused deletion asks once it is answered (onDeletionRefused below).
  if (next !== null && deletionPending(s.token)) {
    return { result: 'deferred' }
  }
  const epoch = authorityEpoch(appId)
  if (epoch >= s.tick && !ownAbsent) {
    return { result: 'refused' }
  }
  let mine: number | null = null
  // Absence is also satisfied by a holder removed since the start (the answer's own loss, most often).
  const keyHolds = () => sameStopId(readStop(appId), s.snap.stop) || (next === null && readStop(appId) === null)
  const trustedHolds = () => sameGrant(trustedAuthority(appId), s.snap.trusted) || (next === null && trustedAuthority(appId) === null)
  const holds = () =>
    getToken() === s.token &&
    (next === null || !deletionPending(s.token)) &&
    dropSerial() === s.dropSerial &&
    s.stillSelected() &&
    authorityEpoch(appId) === (mine ?? epoch) &&
    keyHolds() &&
    readRepair(appId) === s.snap.repair &&
    trustedHolds()
  const move = () => {
    mine = bumpAuthorityEpoch(appId, (m) => ownMoves?.set(appId, m))
  }
  const applicable = (): Established => ({ result: { result: 'applicable', since: mine ?? s.tick } })
  if (!savedStoreOff()) {
    const key = readStop(appId)
    if (next === null || (key !== null && sameGrant(key, next))) {
      const run = await runUnderLock(lockName(appId), () => {
        if (!holds()) {
          return false
        }
        if (next === null) {
          removeStop(appId)
          setTrustedAuthority(appId, null)
        }
        return true
      })
      if (run.ran) {
        if (!run.value) {
          return { result: 'refused' }
        }
        return next === null ? { result: { result: 'absent', since: s.tick } } : applicable()
      }
      turnSavedStoreOff()
    } else {
      const w = await writeAuthority(appId, key ?? 'absent', next, {
        token: s.token,
        epoch,
        check: () => {
          if (!holds()) {
            return false
          }
          move()
          return true
        },
      })
      if (w.result === 'written') {
        return applicable()
      }
      if (w.result === 'changed') {
        return { result: 'refused' }
      }
    }
  }
  // Store off: T stands in for the key, and a surviving key that differs can no longer be kept current.
  if (!holds()) {
    return { result: 'refused' }
  }
  const key = readStop(appId)
  if (key !== null && (next === null || !sameGrant(key, next))) {
    removeStop(appId)
  }
  if (next === null) {
    setTrustedAuthority(appId, null)
    return { result: { result: 'absent', since: s.tick } }
  }
  const t = trustedAuthority(appId)
  if (!sameGrant(t, next)) {
    setTrustedAuthority(appId, next)
    move()
  }
  return applicable()
}

async function applyAnswerNow(client: QueryClient, a: ListAnswer): Promise<ReadonlyMap<string, Result>> {
  const ids = new Set([...a.entries.keys(), ...authorityAppIds(), ...mountedAppViews(client), ...a.start.keys.keys()])
  const results = new Map<string, Result>()
  const stillSelected = () => lastAppliedAnswer(client) === a
  await Promise.all(
    [...ids].map(async (id) => {
      const next = fieldsFor(a.entries.get(id))
      const ownAbsent = next === null && a.ownMoves.get(id) === authorityEpoch(id)
      const start: Start = { token: a.token, tick: a.start.tick, dropSerial: a.start.dropSerial, snap: a.start.keys.get(id) ?? NO_SNAPSHOT, stillSelected }
      const done = await establish(id, next, start, a.ownMoves, ownAbsent)
      if (done.result === 'refused' || done.result === 'deferred') {
        results.set(id, { result: 'inconclusive', since: a.start.tick })
        if (done.result === 'deferred' || deletionPending(a.token)) {
          deferredBy.set(a.token, client)
        } else if (getToken() === a.token && stillSelected() && dropSerial() === a.start.dropSerial) {
          requestFreshAnswer(client, Math.max(authorityEpoch(id), a.start.tick))
        }
      } else {
        results.set(id, done.result)
      }
    }),
  )
  if (stillSelected() && getToken() === a.token && dropSerial() === a.start.dropSerial) {
    // Before the readers are told, so the first render after the answer already shows the text.
    for (const [id, r] of results) {
      if (r.result === 'applicable') {
        held.delete(id)
        applicableStops.set(id, { token: a.token, stop: readStop(id)?.id ?? null })
      }
    }
    if (publishResults(client, a, results)) {
      try {
        await renewConfirmations(a)
      } catch {
        // a failed renewal leaves the older confirmation in the store; the results stand
      }
    }
  }
  return results
}

export function applyAnswer(client: QueryClient, answer: ListAnswer): Promise<ReadonlyMap<string, Result>> {
  const known = applying.get(answer)
  if (known !== undefined) {
    return known
  }
  const run = applyAnswerNow(client, answer)
  applying.set(answer, run)
  return run
}

// The run the applied answer started, for a reader that must wait for its results.
export function appliedResults(answer: ListAnswer): Promise<ReadonlyMap<string, Result>> {
  return applying.get(answer) ?? Promise.resolve(new Map())
}

// The client of the latest applied answer: a deletion refused before any answer was held back
// still asks it for a fresh list, since every stop key went before the request.
let answeringClient: QueryClient | null = null

onDeletionRefused((token) => {
  const client = deferredBy.get(token) ?? answeringClient
  deferredBy.delete(token)
  if (client !== null && getToken() === token) {
    requestFreshAnswer(client, authorityTick())
  }
})

bindAnswerApplied((client, answer) => {
  answeringClient = client
  applyAnswer(client, answer).catch(() => {})
})

export interface AppMutationContext {
  token: string
  userId: string | null
  tick: number
  dropSerial: number
  keys: Map<string, KeySnapshot>
}

export function mutationContext(appIds: string[] | 'all'): AppMutationContext | null {
  const token = getToken()
  if (token === null) {
    return null
  }
  const ids = appIds === 'all' ? [...new Set([...authorityAppIds(), ...pendingAppIds()])] : appIds
  const keys = new Map(ids.map((id) => [id, keySnapshot(id)]))
  return { token, userId: getSessionUserId(), tick: authorityTick(), dropSerial: dropSerial(), keys }
}

export function rememberAppContext(entry: AppDto, ctx: AppMutationContext | null): void {
  if (ctx !== null) {
    contexts.set(entry, ctx)
  }
}

export function takeAppContext(entry: AppDto): AppMutationContext | null {
  const ctx = contexts.get(entry) ?? null
  contexts.delete(entry)
  return ctx
}

// `refetch: false` when the caller refetches the list itself right after: a fetch it starts then
// begins after this move, so it is the fresh answer. During recovery that refetch only marks the
// list stale (requestAppsRefetch), so the fresh answer is asked for here either way.
export async function applyMutationAnswer(client: QueryClient, entry: AppDto, ctx: AppMutationContext, opts: { refetch?: boolean } = {}): Promise<void> {
  if (getToken() !== ctx.token) {
    return
  }
  const recovering = recoveryActive(client)
  const refetch = opts.refetch ?? true
  const id = entry.id
  const next = fieldsFor(entry)
  const lost = (f: AuthorityFields) => lossAgainst(f, next)
  const snap = ctx.keys.get(id) ?? NO_SNAPSHOT
  const now = [readStop(id), trustedAuthority(id), ...pendingAuthority(id)].filter(nonNull)
  const then = [snap.stop, snap.trusted, ...snap.pending].filter(nonNull)
  // A revocation or a reduction moves the epoch even with nothing held, so an older list in
  // flight cannot establish the grant it carries.
  if (next === null || [...now, ...then].some(lost)) {
    lossOn(client, id, ctx.token, lossSince(snap, next), undefined, refetch && !recovering)
    if (recovering) {
      requestFreshAnswer(client, authorityEpoch(id))
    }
    return
  }
  const base = savedStoreOff() ? snap.trusted : snap.stop
  if (next !== null && sameGrant(base, next)) {
    return
  }
  if (next !== null) {
    await establish(id, next, { token: ctx.token, tick: ctx.tick, dropSerial: ctx.dropSerial, snap, stillSelected: () => true }, null, false)
  }
  // Written (the epoch moved) or refused: either way only a list started from here on can say more.
  if ((refetch || recoveryActive(client)) && getToken() === ctx.token) {
    requestFreshAnswer(client, Math.max(authorityEpoch(id), ctx.tick))
  }
}

export function applyRemoval(client: QueryClient, removed: AppRemovalDto, origin: string | null, ctx: AppMutationContext): void {
  if (removed.appId === '') {
    return
  }
  applyLoss(client, removed.appId, ctx.token, (f) => f.approval === removed.approval && (origin === null || f.origin === origin))
}

export const AUTHORITATIVE_REFUSALS: ReadonlySet<AppRefusal> = new Set<AppRefusal>(['not_approved', 'manifest_changed', 'not_found', 'not_installed', 'not_for_server', 'disabled'])

export function applyRefusal(client: QueryClient, appId: string, refusal: AppRefusal, ctx: { token: string; access: string }): void {
  if (!AUTHORITATIVE_REFUSALS.has(refusal) || getToken() !== ctx.token) {
    return
  }
  if (refusal !== 'disabled') {
    applyLoss(client, appId, ctx.token, (f) => accessOf(f) === ctx.access)
    return
  }
  // The server turned apps off: nothing this tab holds for any app of the issuer stands.
  removeStopsWhere(() => true)
  for (const id of authorityAppIds()) {
    setTrustedAuthority(id, null)
    held.set(id, ctx.token)
  }
  for (const id of pendingAppIds()) {
    invalidateWriters(id, () => true)
  }
  resetLauncherOverrides()
  const moved = bumpIssuerEpoch()
  requestFreshAnswer(client, moved)
}

export function applyCodeAnswer(client: QueryClient, appId: string, approval: string, ctx: { token: string; frameApproval: string; frameOrigin: string; firstMaterialization: boolean }): void {
  if (ctx.firstMaterialization || ctx.frameApproval === '' || approval === ctx.frameApproval) {
    return
  }
  applyLoss(client, appId, ctx.token, (f) => f.approval === ctx.frameApproval && f.origin === ctx.frameOrigin)
}

export async function materializeApproval(
  appId: string,
  approval: string,
  expected: AuthorityFields,
  token: string,
  opts: { deadline: number; epoch: number; stillValid: () => boolean },
): Promise<'moved' | 'already' | 'refused' | 'unavailable'> {
  const w = await materializeStop(appId, approval, expected, {
    token,
    epoch: opts.epoch,
    check: () => Date.now() < opts.deadline && opts.stillValid(),
  })
  if (w.result === 'written') {
    return 'moved'
  }
  if (w.result === 'unavailable') {
    return 'unavailable'
  }
  const key = readStop(appId)
  const within = Date.now() < opts.deadline && opts.stillValid()
  return within && key !== null && grantOf(key) === grantOf({ ...expected, approval }) ? 'already' : 'refused'
}

function confirmationsOf(appId: string, token: string): Map<string, number> {
  const known = confirmations.get(appId)
  if (known !== undefined && known.token === token) {
    return known.at
  }
  const at = new Map<string, number>()
  confirmations.set(appId, { token, at })
  return at
}

function confirm(appId: string, approval: string, token: string, at: number): boolean {
  const byApproval = confirmationsOf(appId, token)
  if ((byApproval.get(approval) ?? -Infinity) >= at) {
    return false
  }
  byApproval.set(approval, at)
  for (const fn of [...(confirmListeners.get(appId) ?? [])]) {
    try {
      fn(approval, at)
    } catch {
      // a listener's failure does not undo the confirmation
    }
  }
  return true
}

export function confirmedAt(appId: string, approval: string): number | null {
  const token = getToken()
  const known = confirmations.get(appId)
  if (token === null || known === undefined || known.token !== token) {
    return null
  }
  return known.at.get(approval) ?? null
}

export async function renewConfirmations(src: ListAnswer | { appId: string; approval: string; token: string; at: number }): Promise<void> {
  if (getToken() !== src.token) {
    return
  }
  const confirmed: Array<{ appId: string; approval: string }> = []
  let at: number
  if ('entries' in src) {
    at = src.receivedAt
    for (const id of src.entries.keys()) {
      const s = answerState(src, id)
      if (s.state === 'applicable') {
        confirmed.push({ appId: id, approval: appApproval(s.entry) })
      }
    }
  } else {
    at = src.at
    confirmed.push({ appId: src.appId, approval: src.approval })
  }
  const rows = confirmed.filter((c) => confirm(c.appId, c.approval, src.token, at))
  const userId = getSessionUserId()
  const issuer = appsIssuer()
  if (rows.length === 0 || userId === null || issuer === '') {
    return
  }
  await renewConfirmedAt(rows.map((c) => ({ key: { userId, issuer, appId: c.appId }, approval: c.approval })), at)
}

export function onConfirmed(appId: string, fn: (approval: string, at: number) => void): () => void {
  const set = confirmListeners.get(appId) ?? new Set()
  set.add(fn)
  confirmListeners.set(appId, set)
  return () => {
    set.delete(fn)
    if (set.size === 0) {
      confirmListeners.delete(appId)
    }
  }
}

export function launcherTextHeld(appId: string): boolean {
  const token = getToken()
  if (token === null) {
    return false
  }
  if (held.get(appId) === token) {
    return true
  }
  const seen = applicableStops.get(appId)
  return seen !== undefined && seen.token === token && seen.stop !== (readStop(appId)?.id ?? null)
}

export function resetAuthorityForTests(): void {
  answeringClient = null
  held.clear()
  applicableStops.clear()
  deferredBy.clear()
  confirmations.clear()
  confirmListeners.clear()
}
