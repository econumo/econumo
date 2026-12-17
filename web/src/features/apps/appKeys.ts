import { v4 as uuidv4 } from 'uuid'
import type { AppPermission } from '@/api/dto/apps'
import { getToken, onSignedIn } from '@/lib/storage'
import { runUnderLock } from './webLocks'

export const STOP_KEY_PREFIX = 'econumo-app-stop:'
export const REPAIR_KEY_PREFIX = 'econumo-app-repair:'

export function removeAllStopKeys(): void {
  try {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith(STOP_KEY_PREFIX)) {
        try {
          localStorage.removeItem(key)
        } catch {
          // the next key still goes
        }
      }
    }
  } catch {
    // storage unavailable: no key can have been written either
  }
}

// Per tab: while a deletion schedule request of this session is unanswered,
// nothing may recreate an authority or save for it (the sidebar keeps polling).
const pendingDeletions = new Map<string, number>()
const deletionRefusedListeners = new Set<(token: string) => void>()

// The end callback is told whether the deletion was scheduled: one that was not leaves the
// session in place, and whatever was held back meanwhile has to be asked for again.
export function beginDeletionPending(token: string): (scheduled?: boolean) => void {
  pendingDeletions.set(token, (pendingDeletions.get(token) ?? 0) + 1)
  let ended = false
  return (scheduled = false) => {
    if (ended) {
      return
    }
    ended = true
    const left = (pendingDeletions.get(token) ?? 1) - 1
    if (left > 0) {
      pendingDeletions.set(token, left)
      return
    }
    pendingDeletions.delete(token)
    if (!scheduled) {
      for (const fn of [...deletionRefusedListeners]) {
        fn(token)
      }
    }
  }
}

export function onDeletionRefused(fn: (token: string) => void): () => void {
  deletionRefusedListeners.add(fn)
  return () => {
    deletionRefusedListeners.delete(fn)
  }
}

export function deletionPending(token: string | null): boolean {
  return token !== null && pendingDeletions.has(token)
}

export interface AuthorityFields {
  approval: string
  origin: string
  permissions: AppPermission[]
  granted: AppPermission[]
  offline: boolean
  allowed: boolean
  revoked: boolean
}

export interface StopValue extends AuthorityFields {
  id: string
}

export interface AuthorityEntry {
  origin: string
  approval: string
  permissions: AppPermission[]
  granted: AppPermission[]
  offline: boolean
  installed: boolean
  approved: boolean
  allowed: boolean
}

// Plain sort, not the display order: a permission this build does not know still counts.
function sortedSet(values: readonly AppPermission[]): AppPermission[] {
  return [...new Set(values)].sort()
}

export function authorityOf(e: AuthorityEntry): AuthorityFields {
  return {
    approval: e.approval,
    origin: e.origin,
    permissions: sortedSet(e.permissions),
    granted: sortedSet(e.granted),
    offline: e.offline,
    allowed: e.allowed,
    revoked: !(e.installed && e.approved && e.allowed),
  }
}

export function grantOf(f: AuthorityFields): string {
  return JSON.stringify([f.approval, f.origin, sortedSet(f.permissions), sortedSet(f.granted), f.offline, f.allowed, f.revoked])
}

export function accessOf(f: Pick<AuthorityFields, 'approval' | 'origin' | 'revoked'>): string {
  return f.revoked ? 'revoked' : JSON.stringify([f.approval, f.origin])
}

export type AuthorityChange = 'same' | 'loss' | 'gain'

export function classify(key: AuthorityFields, next: AuthorityFields): AuthorityChange {
  if (grantOf(key) === grantOf(next)) {
    return 'same'
  }
  const lost =
    (next.revoked && !key.revoked) ||
    next.approval !== key.approval ||
    next.origin !== key.origin ||
    (key.offline && !next.offline) ||
    (key.allowed && !next.allowed) ||
    key.permissions.some((p) => !next.permissions.includes(p)) ||
    key.granted.some((p) => !next.granted.includes(p))
  return lost ? 'loss' : 'gain'
}

function fieldsOf(v: AuthorityFields): AuthorityFields {
  return {
    approval: v.approval,
    origin: v.origin,
    permissions: sortedSet(v.permissions),
    granted: sortedSet(v.granted),
    offline: v.offline,
    allowed: v.allowed,
    revoked: v.revoked,
  }
}

type KeyKind = 'stop' | 'repair'
type KeysListener = (appId: string | null, kind: KeyKind) => void

const keysListeners = new Set<KeysListener>()
let storageListening = false

function notifyKeys(appId: string | null, kind: KeyKind): void {
  for (const fn of [...keysListeners]) {
    try {
      fn(appId, kind)
    } catch {
      // a listener's failure does not undo the key change
    }
  }
}

function onStorage(e: StorageEvent): void {
  if (e.key === null) {
    notifyKeys(null, 'stop')
    notifyKeys(null, 'repair')
  } else if (e.key.startsWith(STOP_KEY_PREFIX)) {
    notifyKeys(e.key.slice(STOP_KEY_PREFIX.length), 'stop')
  } else if (e.key.startsWith(REPAIR_KEY_PREFIX)) {
    notifyKeys(e.key.slice(REPAIR_KEY_PREFIX.length), 'repair')
  }
}

export function onAppKeysChanged(fn: KeysListener): () => void {
  keysListeners.add(fn)
  if (!storageListening && typeof window !== 'undefined') {
    window.addEventListener('storage', onStorage)
    storageListening = true
  }
  return () => {
    keysListeners.delete(fn)
  }
}

let storeOff = false

export function savedStoreOff(): boolean {
  return storeOff
}

export function turnSavedStoreOff(): void {
  storeOff = true
}

function isPermissionList(v: unknown): v is AppPermission[] {
  return Array.isArray(v) && v.every((p) => typeof p === 'string')
}

function readJson(key: string): unknown {
  try {
    const raw = localStorage.getItem(key)
    return raw === null ? null : JSON.parse(raw)
  } catch {
    return null
  }
}

function asStop(v: unknown): StopValue | null {
  if (typeof v !== 'object' || v === null) {
    return null
  }
  const o = v as Record<string, unknown>
  if (
    typeof o.id !== 'string' ||
    typeof o.approval !== 'string' ||
    typeof o.origin !== 'string' ||
    !isPermissionList(o.permissions) ||
    !isPermissionList(o.granted) ||
    typeof o.offline !== 'boolean' ||
    typeof o.allowed !== 'boolean' ||
    typeof o.revoked !== 'boolean'
  ) {
    return null
  }
  return { id: o.id, ...fieldsOf(o as unknown as AuthorityFields) }
}

export function readStop(appId: string): StopValue | null {
  return asStop(readJson(STOP_KEY_PREFIX + appId))
}

export function readRepair(appId: string): string | null {
  try {
    const value = localStorage.getItem(REPAIR_KEY_PREFIX + appId)
    return value ? value : null
  } catch {
    return null
  }
}

function removeKey(key: string): boolean {
  try {
    if (localStorage.getItem(key) === null) {
      return false
    }
    localStorage.removeItem(key)
    return true
  } catch {
    return false
  }
}

export function removeStop(appId: string): void {
  if (removeKey(STOP_KEY_PREFIX + appId)) {
    notifyKeys(appId, 'stop')
  }
}

function keyedAppIds(prefix: string): string[] {
  try {
    return Object.keys(localStorage)
      .filter((k) => k.startsWith(prefix))
      .map((k) => k.slice(prefix.length))
  } catch {
    return []
  }
}

export function removeStopsWhere(pred: (appId: string, v: StopValue) => boolean): void {
  for (const appId of keyedAppIds(STOP_KEY_PREFIX)) {
    const v = readStop(appId)
    if (v !== null && pred(appId, v)) {
      removeStop(appId)
    }
  }
}

// A key that cannot be written is removed (a missing key matches nothing) and the store goes off.
function storeKey(appId: string, kind: KeyKind, value: string): boolean {
  const key = (kind === 'stop' ? STOP_KEY_PREFIX : REPAIR_KEY_PREFIX) + appId
  try {
    localStorage.setItem(key, value)
    notifyKeys(appId, kind)
    return true
  } catch {
    removeKey(key)
    turnSavedStoreOff()
    notifyKeys(appId, kind)
    return false
  }
}

let tick = 0
let issuerEpoch = 0
const appEpochs = new Map<string, number>()
const epochListeners = new Set<(appId: string | null) => void>()

export function authorityTick(): number {
  tick += 1
  return tick
}

export function authorityEpoch(appId: string): number {
  return Math.max(appEpochs.get(appId) ?? 0, issuerEpoch)
}

function notifyEpoch(appId: string | null): void {
  for (const fn of [...epochListeners]) {
    try {
      fn(appId)
    } catch {
      // a listener's failure does not undo the move
    }
  }
}

// `before` runs ahead of the listeners, so a reader they wake already sees who made the move.
export function bumpAuthorityEpoch(appId: string, before?: (moved: number) => void): number {
  const moved = authorityTick()
  appEpochs.set(appId, moved)
  before?.(moved)
  notifyEpoch(appId)
  return moved
}

// One notification with appId null: the issuer move concerns every app, also ones this tab never kept anything for.
export function bumpIssuerEpoch(): number {
  issuerEpoch = authorityTick()
  notifyEpoch(null)
  return issuerEpoch
}

// appId null: an issuer-wide move (every app's epoch moved).
export function onEpochMove(fn: (appId: string | null) => void): () => void {
  epochListeners.add(fn)
  return () => {
    epochListeners.delete(fn)
  }
}

const trusted = new Map<string, AuthorityFields>()

export function trustedAuthority(appId: string): AuthorityFields | null {
  return trusted.get(appId) ?? null
}

export function setTrustedAuthority(appId: string, f: AuthorityFields | null): void {
  if (f === null) {
    trusted.delete(appId)
  } else {
    trusted.set(appId, f)
  }
}

export type KeySnapshot = { stop: StopValue | null; repair: string | null; trusted: AuthorityFields | null; epoch: number; pending: AuthorityFields[] }

export function keySnapshot(appId: string): KeySnapshot {
  return { stop: readStop(appId), repair: readRepair(appId), trusted: trustedAuthority(appId), epoch: authorityEpoch(appId), pending: [...pendingAuthority(appId)] }
}

export function authorityAppIds(): Set<string> {
  return new Set([...keyedAppIds(STOP_KEY_PREFIX), ...keyedAppIds(REPAIR_KEY_PREFIX), ...trusted.keys()])
}

interface Writer {
  fields: AuthorityFields
  invalidated: boolean
}

const writers = new Map<string, Set<Writer>>()

function addWriter(appId: string, fields: AuthorityFields): Writer {
  const w: Writer = { fields, invalidated: false }
  const set = writers.get(appId) ?? new Set<Writer>()
  set.add(w)
  writers.set(appId, set)
  return w
}

function dropWriter(appId: string, w: Writer): void {
  const set = writers.get(appId)
  if (set === undefined) {
    return
  }
  set.delete(w)
  if (set.size === 0) {
    writers.delete(appId)
  }
}

export function pendingAuthority(appId: string): ReadonlyArray<AuthorityFields> {
  return [...(writers.get(appId) ?? [])].map((w) => w.fields)
}

export function pendingAppIds(): string[] {
  return [...writers.keys()]
}

export function invalidateWriters(appId: string, concerns: (f: AuthorityFields) => boolean): boolean {
  let any = false
  for (const w of [...(writers.get(appId) ?? [])]) {
    if (concerns(w.fields)) {
      w.invalidated = true
      dropWriter(appId, w)
      any = true
    }
  }
  return any
}

export type WriteResult = { result: 'written'; stop: StopValue } | { result: 'changed' | 'unavailable' }

export interface WriteOpts {
  token: string
  epoch: number
  check?: () => boolean
  id?: string
}

function sessionCurrent(token: string): boolean {
  return getToken() === token && !deletionPending(token)
}

type Guarded<T> = { ok: true; value: T } | { ok: false; why: 'refused' | 'unavailable' }

// The shared frame of every authority write: refused at call time unless the session is the one
// the work started under, registered as a waiting writer, then rechecked inside the lock, since
// a retirement, a sign-in, a deletion or an epoch move may land while it waits.
async function underAuthorityLock<T>(appId: string, fields: AuthorityFields, opts: WriteOpts, body: () => Guarded<T>): Promise<Guarded<T>> {
  if (storeOff) {
    return { ok: false, why: 'unavailable' }
  }
  if (!sessionCurrent(opts.token) || fields.revoked) {
    return { ok: false, why: 'refused' }
  }
  const writer = addWriter(appId, fields)
  const run = await runUnderLock(`econumo-app-authority:${appId}`, (): Guarded<T> => {
    try {
      if (writer.invalidated || !sessionCurrent(opts.token) || authorityEpoch(appId) !== opts.epoch) {
        return { ok: false, why: 'refused' }
      }
      return body()
    } finally {
      dropWriter(appId, writer)
    }
  })
  if (!run.ran) {
    dropWriter(appId, writer)
    turnSavedStoreOff()
    return { ok: false, why: 'unavailable' }
  }
  return run.value
}

function putStop(appId: string, fields: AuthorityFields, id: string | undefined): Guarded<StopValue> {
  const stop: StopValue = { id: id ?? uuidv4(), ...fieldsOf(fields) }
  return storeKey(appId, 'stop', JSON.stringify(stop)) ? { ok: true, value: stop } : { ok: false, why: 'unavailable' }
}

function toResult(g: Guarded<StopValue>): WriteResult {
  if (g.ok) {
    return { result: 'written', stop: g.value }
  }
  return { result: g.why === 'unavailable' ? 'unavailable' : 'changed' }
}

export async function writeAuthority(appId: string, replaces: StopValue | 'absent', next: AuthorityFields, opts: WriteOpts): Promise<WriteResult> {
  const g = await underAuthorityLock(appId, fieldsOf(next), opts, () => {
    const current = readStop(appId)
    const holds = replaces === 'absent' ? current === null : current?.id === replaces.id
    if (!holds || (opts.check && !opts.check())) {
      return { ok: false, why: 'refused' }
    }
    return putStop(appId, next, opts.id)
  })
  return toResult(g)
}

export async function materializeStop(appId: string, approval: string, expected: AuthorityFields, opts: WriteOpts): Promise<WriteResult> {
  if (approval === '') {
    return { result: 'changed' }
  }
  const unmaterialized = grantOf({ ...expected, approval: '' })
  const next = { ...fieldsOf(expected), approval }
  const g = await underAuthorityLock(appId, next, opts, () => {
    const current = readStop(appId)
    if (current === null || grantOf(current) !== unmaterialized || (opts.check && !opts.check())) {
      return { ok: false, why: 'refused' }
    }
    return putStop(appId, next, opts.id)
  })
  return toResult(g)
}

interface Exemption {
  frameId: string
  id: string
  epoch: number
}

const exemptions = new Map<string, Exemption>()

export function exemptFrame(appId: string): string | null {
  const ex = exemptions.get(appId)
  if (ex === undefined) {
    return null
  }
  const current = readStop(appId)
  if (authorityEpoch(appId) !== ex.epoch || (current !== null && current.id !== ex.id)) {
    exemptions.delete(appId)
    return null
  }
  return ex.frameId
}

// The exemption is registered before the removal so the listeners the removal fires already see
// it; the frame's access matching the removed key is the caller's to check beforehand.
export async function withdrawStop(appId: string, frameId: string, opts: WriteOpts): Promise<WriteResult> {
  if (!sessionCurrent(opts.token)) {
    return { result: 'changed' }
  }
  const removed = readStop(appId)
  if (removed === null) {
    return { result: 'changed' }
  }
  const id = uuidv4()
  exemptions.set(appId, { frameId, id, epoch: opts.epoch })
  removeStop(appId)
  return writeAuthority(appId, 'absent', fieldsOf(removed), { token: opts.token, epoch: opts.epoch, check: opts.check, id })
}

export async function ensureAppKeys(
  appId: string,
  from: AuthorityFields,
  opts: WriteOpts,
): Promise<{ stop: StopValue; repair: string } | 'stale' | 'unavailable'> {
  const g = await underAuthorityLock(appId, fieldsOf(from), opts, (): Guarded<{ stop: StopValue; repair: string }> => {
    if (opts.check && !opts.check()) {
      return { ok: false, why: 'refused' }
    }
    let stop = readStop(appId)
    if (stop !== null && grantOf(stop) !== grantOf(from)) {
      return { ok: false, why: 'refused' }
    }
    if (stop === null) {
      const put = putStop(appId, from, opts.id)
      if (!put.ok) {
        return put
      }
      stop = put.value
    }
    let repair = readRepair(appId)
    if (repair === null) {
      repair = uuidv4()
      if (!storeKey(appId, 'repair', repair)) {
        return { ok: false, why: 'unavailable' }
      }
    }
    return { ok: true, value: { stop, repair } }
  })
  if (g.ok) {
    return g.value
  }
  return g.why === 'unavailable' ? 'unavailable' : 'stale'
}

export function moveRepair(appId: string): boolean {
  return storeKey(appId, 'repair', uuidv4())
}

export function moveAllRepairKeys(): void {
  for (const appId of keyedAppIds(REPAIR_KEY_PREFIX)) {
    moveRepair(appId)
  }
}

// The trusted authorities and exemptions belong to the session that made them; the epoch move voids
// any work of that session still waiting.
export function endSessionAuthority(): void {
  trusted.clear()
  exemptions.clear()
  bumpIssuerEpoch()
}

onSignedIn(endSessionAuthority)

export function resetAppKeysForTests(): void {
  storeOff = false
  pendingDeletions.clear()
  tick = 0
  issuerEpoch = 0
  appEpochs.clear()
  epochListeners.clear()
  keysListeners.clear()
  trusted.clear()
  writers.clear()
  exemptions.clear()
}
