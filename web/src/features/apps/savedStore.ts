import type { AppPermission } from '@/api/dto/apps'
import { getSessionUserId, getToken } from '@/lib/storage'
import { deletionPending, moveRepair, readRepair, readStop, savedStoreOff, turnSavedStoreOff } from './appKeys'
import { PERSISTED_LOGO_MAX_CHARS } from './persist'
import { SAVE_MAX_BYTES } from './protocol'
import { OFFLINE_CONFIRM_MAX_MS, SAVED_MAX_AGE_MS, keysNow, recordCurrent, withinAge } from './savedEligibility'
import { sessionHashNow } from './sessionHash'
import { LOCK_DECISION_MS } from './webLocks'

export { SAVE_MAX_BYTES as SAVED_APP_MAX_BYTES } from './protocol'
export { LOCK_DECISION_MS as SAVED_IDB_TIMEOUT_MS } from './webLocks'
export { OFFLINE_CONFIRM_MAX_MS, SAVED_MAX_AGE_MS } from './savedEligibility'
export const SAVED_TOTAL_MAX_BYTES = 10_485_760

// Its own database: raising the version of `econumo` would leave a rolled-back build unable to open its transactions.
const DB_NAME = 'econumo-apps'
const DB_VERSION = 1
const STORE = 'saved'

export interface RecordKey {
  userId: string
  issuer: string
  appId: string
}

export interface SavedLauncher {
  name: string
  icon: string
  origin: string
  page: string
  isGlobal: boolean
  notForServer: boolean
  logo: string
}

export interface SavedRecord extends RecordKey {
  origin: string
  approval: string
  permissions: AppPermission[]
  granted: AppPermission[]
  offline: boolean
  session: string
  stop: string
  repair: string
  launcher: SavedLauncher
  data: string
  savedAt: number
  confirmedAt: number
  suspect: boolean
}

export type Unavailable = 'unavailable'

interface EraseCtx {
  token: string | null
  userId: string | null
  sessionHash: string | null
  now: number
}

const SUPERSEDED = new Error('a newer open replaced this one')

let opening: Promise<IDBDatabase> | null = null
// Deleting only ever removes data, so it is still tried while the store is off for another reason,
// a failed write included (a full disk): only a database that cannot be opened skips it.
let idbFailed = false

function connect(): Promise<IDBDatabase> {
  if (opening !== null) {
    return opening
  }
  const p: Promise<IDBDatabase> = new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, DB_VERSION)
    req.onupgradeneeded = () => {
      req.result.createObjectStore(STORE, { keyPath: ['userId', 'issuer', 'appId'] })
    }
    req.onsuccess = () => {
      const db = req.result
      // An open given up at the timeout must not become the connection a later open already replaced.
      if (opening !== p) {
        db.close()
        reject(SUPERSEDED)
        return
      }
      const drop = () => {
        if (opening === p) {
          opening = null
        }
      }
      db.onversionchange = () => {
        db.close()
        drop()
      }
      db.onclose = drop
      resolve(db)
    }
    req.onerror = () => reject(req.error ?? new Error('open failed'))
  })
  opening = p
  p.catch(() => {
    if (opening === p) {
      opening = null
    }
  })
  return p
}

type Outcome<T> = { kind: 'done'; value: T } | { kind: 'cancelled' } | { kind: 'gave-up' }

interface Tx {
  store: IDBObjectStore
  alive(): boolean
  cancel(): void
}

// One transaction bounded at 1.5 s. Given up, it is abandoned: a late open or start does nothing,
// a started transaction is aborted, so nothing it queued commits. Only an IndexedDB error, not a
// stall, turns the store off.
function run<T>(mode: IDBTransactionMode, body: (tx: Tx) => () => T): Promise<Outcome<T>> {
  return new Promise((resolve) => {
    let over = false
    let connected = false
    let t: IDBTransaction | null = null
    let conn: Promise<IDBDatabase>
    const finish = (o: Outcome<T>) => {
      if (!over) {
        over = true
        clearTimeout(timer)
        resolve(o)
      }
    }
    const fail = (unopenable = false) => {
      if (!over) {
        idbFailed ||= unopenable
        turnSavedStoreOff()
        finish({ kind: 'gave-up' })
      }
    }
    const timer = setTimeout(() => {
      if (over) {
        return
      }
      over = true
      if (!connected && opening === conn) {
        opening = null
      }
      try {
        t?.abort()
      } catch {
        // already finished
      }
      resolve({ kind: 'gave-up' })
    }, LOCK_DECISION_MS)
    try {
      conn = connect()
    } catch {
      fail(true)
      return
    }
    conn.then(
      (db) => {
        connected = true
        if (over) {
          return
        }
        let cancelled = false
        let tx: IDBTransaction
        try {
          tx = db.transaction(STORE, mode)
        } catch {
          fail()
          return
        }
        t = tx
        let result: (() => T) | null = null
        tx.oncomplete = () => finish(cancelled || result === null ? { kind: 'cancelled' } : { kind: 'done', value: result() })
        tx.onabort = () => (cancelled ? finish({ kind: 'cancelled' }) : fail())
        try {
          result = body({
            store: tx.objectStore(STORE),
            alive: () => !over && !cancelled,
            cancel: () => {
              if (!cancelled) {
                cancelled = true
                tx.abort()
              }
            },
          })
        } catch {
          try {
            tx.abort()
          } catch {
            // already aborted
          }
          fail()
        }
      },
      (e: unknown) => {
        connected = true
        if (e === SUPERSEDED) {
          finish({ kind: 'gave-up' })
        } else {
          fail(true)
        }
      },
    )
  })
}

const encoder = new TextEncoder()

function dataBytes(data: string): number {
  return encoder.encode(data).length
}

function keyOf(k: RecordKey): IDBValidKey {
  return [k.userId, k.issuer, k.appId]
}

const isStrings = (o: Record<string, unknown>, keys: string[]) => keys.every((k) => typeof o[k] === 'string')

function asRecord(v: unknown): SavedRecord | null {
  if (typeof v !== 'object' || v === null) {
    return null
  }
  const o = v as Record<string, unknown>
  const l = o.launcher as Record<string, unknown> | null
  const ok =
    isStrings(o, ['userId', 'issuer', 'appId', 'origin', 'approval', 'session', 'stop', 'repair', 'data']) &&
    typeof o.savedAt === 'number' &&
    typeof o.confirmedAt === 'number' &&
    typeof o.suspect === 'boolean' &&
    typeof o.offline === 'boolean' &&
    Array.isArray(o.permissions) &&
    Array.isArray(o.granted) &&
    typeof l === 'object' &&
    l !== null &&
    isStrings(l, ['name', 'icon', 'origin', 'page', 'logo']) &&
    typeof l.isGlobal === 'boolean' &&
    typeof l.notForServer === 'boolean'
  return ok ? (o as unknown as SavedRecord) : null
}

function expired(r: SavedRecord, now: number): boolean {
  return now - r.confirmedAt > OFFLINE_CONFIRM_MAX_MS || now - r.savedAt > SAVED_MAX_AGE_MS
}

function unusable(r: SavedRecord | null, ctx: EraseCtx): boolean {
  return (
    r === null ||
    ctx.token === null ||
    (ctx.userId !== null && r.userId !== ctx.userId) ||
    r.session !== ctx.sessionHash ||
    readStop(r.appId)?.id !== r.stop ||
    readRepair(r.appId) !== r.repair ||
    expired(r, ctx.now) ||
    dataBytes(r.data) > SAVE_MAX_BYTES
  )
}

// Keys are read again per row, and the session before every step: a retirement or a sign-in
// between the call and the transaction leaves every row alone.
function sweep(tx: Tx, ctx: EraseCtx, keep: (r: SavedRecord) => void, done: () => void): void {
  const req = tx.store.openCursor()
  req.onsuccess = () => {
    if (!tx.alive()) {
      return
    }
    if (getToken() !== ctx.token) {
      tx.cancel()
      return
    }
    const cursor = req.result
    if (cursor === null) {
      done()
      return
    }
    const r = asRecord(cursor.value)
    if (unusable(r, ctx)) {
      cursor.delete()
    } else {
      keep(r as SavedRecord)
    }
    cursor.continue()
  }
}

export async function readRecord(key: RecordKey, now: number): Promise<SavedRecord | null | Unavailable> {
  if (savedStoreOff()) {
    return 'unavailable'
  }
  const o = await run('readwrite', (tx) => {
    let found: SavedRecord | null = null
    const req = tx.store.get(keyOf(key))
    req.onsuccess = () => {
      if (!tx.alive() || req.result === undefined) {
        return
      }
      const r = asRecord(req.result)
      if (r === null || expired(r, now)) {
        tx.store.delete(keyOf(key))
      } else {
        found = r
      }
    }
    return () => found
  })
  return o.kind === 'done' ? o.value : 'unavailable'
}

export async function listRecords(userId: string, issuer: string, now: number): Promise<SavedRecord[] | Unavailable> {
  if (savedStoreOff()) {
    return 'unavailable'
  }
  const o = await run('readwrite', (tx) => {
    const found: SavedRecord[] = []
    const req = tx.store.openCursor()
    req.onsuccess = () => {
      const cursor = req.result
      if (!tx.alive() || cursor === null) {
        return
      }
      const r = asRecord(cursor.value)
      if (r === null || expired(r, now)) {
        cursor.delete()
      } else if (r.userId === userId && r.issuer === issuer) {
        found.push(r)
      }
      cursor.continue()
    }
    return () => found
  })
  return o.kind === 'done' ? o.value : 'unavailable'
}

export async function putRecord(next: SavedRecord, stillMay: () => boolean): Promise<'stored' | 'refused' | Unavailable> {
  if (savedStoreOff()) {
    return 'unavailable'
  }
  const token = getToken()
  const sessionHash = sessionHashNow()
  if (token === null || sessionHash === null || dataBytes(next.data) > SAVE_MAX_BYTES) {
    return 'refused'
  }
  const row: SavedRecord = {
    ...next,
    launcher: { ...next.launcher, logo: next.launcher.logo.length > PERSISTED_LOGO_MAX_CHARS ? '' : next.launcher.logo },
  }
  const ctx: EraseCtx = { token, userId: getSessionUserId(), sessionHash, now: Date.now() }
  const o = await run('readwrite', (tx) => {
    let stored = false
    const others: SavedRecord[] = []
    const same = (r: SavedRecord) => r.userId === row.userId && r.issuer === row.issuer && r.appId === row.appId
    sweep(
      tx,
      ctx,
      (r) => {
        if (!same(r)) {
          others.push(r)
        }
      },
      () => {
        if (deletionPending(token) || (ctx.userId !== null && row.userId !== ctx.userId) || !recordCurrent(row, keysNow(row.appId)) || !stillMay()) {
          return
        }
        let total = dataBytes(row.data) + others.reduce((sum, r) => sum + dataBytes(r.data), 0)
        for (const r of [...others].sort((a, b) => a.savedAt - b.savedAt)) {
          if (total <= SAVED_TOTAL_MAX_BYTES) {
            break
          }
          tx.store.delete(keyOf(r))
          total -= dataBytes(r.data)
        }
        tx.store.put(row)
        stored = true
      },
    )
    return () => stored
  })
  if (o.kind === 'gave-up') {
    return 'unavailable'
  }
  return o.kind === 'done' && o.value ? 'stored' : 'refused'
}

export async function deleteRecordIf(key: RecordKey, pred: (row: SavedRecord) => boolean): Promise<void> {
  if (idbFailed) {
    return
  }
  await run('readwrite', (tx) => {
    const req = tx.store.get(keyOf(key))
    req.onsuccess = () => {
      const r = asRecord(req.result)
      if (tx.alive() && r !== null && pred(r)) {
        tx.store.delete(keyOf(key))
      }
    }
    return () => undefined
  })
}

// The repair key moves inside the transaction that marks the row it was compared with, so no
// writer in any tab can overwrite the mark with a save under the old key.
export async function markSuspect(key: RecordKey, observedSavedAt: number, stillCurrent: () => boolean): Promise<boolean> {
  if (savedStoreOff()) {
    return false
  }
  const o = await run('readwrite', (tx) => {
    let marked = false
    const req = tx.store.get(keyOf(key))
    req.onsuccess = () => {
      const r = asRecord(req.result)
      if (!tx.alive() || r === null || r.savedAt !== observedSavedAt || !stillCurrent()) {
        return
      }
      moveRepair(key.appId)
      tx.store.put({ ...r, suspect: true })
      marked = true
    }
    return () => marked
  })
  return o.kind === 'done' && o.value
}

export async function deleteAppRows(appId: string | null, token: string | null): Promise<boolean> {
  if (idbFailed) {
    return false
  }
  const o = await run('readwrite', (tx) => {
    let swept = false
    const req = tx.store.openCursor()
    req.onsuccess = () => {
      if (!tx.alive()) {
        return
      }
      if (getToken() !== token) {
        tx.cancel()
        return
      }
      const cursor = req.result
      if (cursor === null) {
        swept = true
        return
      }
      if (appId === null || asRecord(cursor.value)?.appId === appId) {
        cursor.delete()
      }
      cursor.continue()
    }
    return () => swept
  })
  return o.kind === 'done' && o.value
}

export async function eraseUnusable(ctx: { token: string | null; userId: string | null; sessionHash: string | null; now: number }): Promise<void> {
  if (idbFailed || (ctx.token !== null && ctx.sessionHash === null)) {
    return
  }
  await run('readwrite', (tx) => {
    sweep(tx, ctx, () => {}, () => {})
    return () => undefined
  })
}

export async function renewConfirmedAt(rows: Array<{ key: RecordKey; approval: string }>, at: number): Promise<void> {
  if (savedStoreOff() || rows.length === 0) {
    return
  }
  // Aged by the clock, not by `at`: a row saved after that answer arrived is not from the future.
  const now = Math.max(at, Date.now())
  await run('readwrite', (tx) => {
    for (const { key, approval } of rows) {
      const req = tx.store.get(keyOf(key))
      req.onsuccess = () => {
        const r = asRecord(req.result)
        if (!tx.alive() || r === null || r.approval !== approval || !recordCurrent(r, keysNow(r.appId)) || !withinAge(r, now) || at <= r.confirmedAt) {
          return
        }
        tx.store.put({ ...r, confirmedAt: at })
      }
    }
    return () => undefined
  })
}

export function resetSavedStoreForTests(): Promise<void> {
  const previous = opening
  opening = null
  idbFailed = false
  previous?.then(
    (db) => db.close(),
    () => {},
  )
  return Promise.resolve()
}
