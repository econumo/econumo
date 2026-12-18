import { IDBFactory, IDBObjectStore as FakeObjectStore } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { removeToken, setToken } from '@/lib/storage'
import { retireSession } from '@/lib/retiredSession'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, beginDeletionPending, ensureAppKeys, moveRepair, readRepair, readStop, removeStop, resetAppKeysForTests, savedStoreOff, turnSavedStoreOff } from './appKeys'
import {
  SAVED_APP_MAX_BYTES,
  SAVED_IDB_TIMEOUT_MS,
  SAVED_MAX_AGE_MS,
  OFFLINE_CONFIRM_MAX_MS,
  deleteAppRows,
  deleteRecordIf,
  eraseUnusable,
  listRecords,
  markSuspect,
  putRecord,
  readRecord,
  renewConfirmedAt,
  resetSavedStoreForTests,
  type RecordKey,
  type SavedRecord,
} from './savedStore'
import { ensureSessionHash, resetSessionHashForTests } from './sessionHash'

const ISSUER = 'http://localhost:3000'
const DB = 'econumo-apps'
const STORE = 'saved'

let real: IDBFactory
let hash: string

interface Stalling {
  stall(): void
  resume(): void
}

// Every open of the store passes here, so a test can hold the next open's success back.
function installFactory(): Stalling {
  real = new IDBFactory()
  let stallNext = false
  const resumes: Array<() => void> = []
  const factory = {
    open(name: string, version?: number) {
      const req = real.open(name, version)
      if (!stallNext) {
        return req
      }
      stallNext = false
      const held: Record<string, unknown> = {
        onsuccess: null,
        onerror: null,
        onupgradeneeded: null,
        onblocked: null,
        get result() {
          return req.result
        },
        get error() {
          return req.error
        },
      }
      const call = (k: string, e: Event) => (held[k] as ((e: Event) => void) | null)?.call(held, e)
      req.onupgradeneeded = (e) => call('onupgradeneeded', e)
      req.onsuccess = (e) => resumes.push(() => call('onsuccess', e))
      req.onerror = (e) => call('onerror', e)
      return held as unknown as IDBOpenDBRequest
    },
    deleteDatabase: (name: string) => real.deleteDatabase(name),
    databases: () => real.databases(),
    cmp: (a: unknown, b: unknown) => real.cmp(a, b),
  }
  globalThis.indexedDB = factory as unknown as IDBFactory
  return {
    stall: () => {
      stallNext = true
    },
    resume: () => {
      for (const fn of resumes.splice(0)) {
        fn()
      }
    },
  }
}

function rawDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = real.open(DB, 1)
    req.onupgradeneeded = () => req.result.createObjectStore(STORE, { keyPath: ['userId', 'issuer', 'appId'] })
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function seed(...rows: SavedRecord[]): Promise<void> {
  const db = await rawDb()
  await new Promise<void>((resolve, reject) => {
    const t = db.transaction(STORE, 'readwrite')
    for (const r of rows) {
      t.objectStore(STORE).put(r)
    }
    t.oncomplete = () => resolve()
    t.onerror = () => reject(t.error)
  })
  db.close()
}

async function stored(): Promise<SavedRecord[]> {
  const db = await rawDb()
  const rows = await new Promise<SavedRecord[]>((resolve, reject) => {
    const req = db.transaction(STORE, 'readonly').objectStore(STORE).getAll()
    req.onsuccess = () => resolve(req.result as SavedRecord[])
    req.onerror = () => reject(req.error)
  })
  db.close()
  return rows
}

const appIds = async () => (await stored()).map((r) => `${r.userId}/${r.appId}`).sort()

// Another tab's transaction on the store that does not end until released.
async function holdStore(): Promise<() => void> {
  const db = await rawDb()
  const t = db.transaction(STORE, 'readwrite')
  let held = true
  const spin = () => {
    if (held) {
      t.objectStore(STORE).get(['none', 'none', 'none']).onsuccess = spin
    }
  }
  spin()
  return () => {
    held = false
    t.oncomplete = () => db.close()
  }
}

async function keysFor(appId: string): Promise<void> {
  const made = await ensureAppKeys(
    appId,
    authorityOf({ approval: 'ap-1', origin: 'https://share.example.test', permissions: ['read'], granted: ['read'], offline: true, installed: true, approved: true, allowed: true }),
    { token: 'tok', epoch: authorityEpoch(appId) },
  )
  if (typeof made === 'string') {
    throw new Error(`keys for ${appId}: ${made}`)
  }
}

function rec(appId: string, over: Partial<SavedRecord> = {}): SavedRecord {
  const now = Date.now()
  return {
    userId: 'u1',
    issuer: ISSUER,
    appId,
    origin: 'https://share.example.test',
    approval: 'ap-1',
    permissions: ['read'],
    granted: ['read'],
    offline: true,
    session: hash,
    stop: readStop(appId)?.id ?? 'no-stop',
    repair: readRepair(appId) ?? 'no-repair',
    launcher: { name: appId, icon: 'share', origin: 'https://share.example.test', page: '/', isGlobal: true, notForServer: false, logo: '' },
    data: `data of ${appId}`,
    savedAt: now - 1000,
    confirmedAt: now - 1000,
    suspect: false,
    ...over,
  }
}

const key = (appId: string, userId = 'u1'): RecordKey => ({ userId, issuer: ISSUER, appId })
const ctxNow = () => ({ token: 'tok', userId: 'u1', sessionHash: hash, now: Date.now() })

let stalling: Stalling

beforeEach(async () => {
  localStorage.clear()
  stalling = installFactory()
  await resetSavedStoreForTests()
  resetAppKeysForTests()
  resetSessionHashForTests()
  installLocks(fakeLocks())
  setToken('tok', 'u1')
  hash = (await ensureSessionHash()) as string
  await keysFor('a')
  await keysFor('b')
})

afterEach(() => {
  vi.useRealTimers()
  removeLocks()
})

const always = () => true

describe('putRecord', () => {
  test('stores a current record and reads it back', async () => {
    expect(await putRecord(rec('a'), always)).toBe('stored')
    expect(await readRecord(key('a'), Date.now())).toEqual(rec('a', { savedAt: expect.any(Number), confirmedAt: expect.any(Number) }))
    expect(await listRecords('u1', ISSUER, Date.now())).toHaveLength(1)
    expect(await listRecords('u2', ISSUER, Date.now())).toEqual([])
  })

  test('putRecord refuses when stillMay turns false', async () => {
    let may = true
    const put = putRecord(rec('a'), () => may)
    may = false
    expect(await put).toBe('refused')
    expect(await stored()).toEqual([])
  })

  test('refuses a record whose keys are no longer current', async () => {
    const r = rec('a')
    moveRepair('a')
    expect(await putRecord(r, always)).toBe('refused')
    const s = rec('b')
    removeStop('b')
    expect(await putRecord(s, always)).toBe('refused')
    expect(await putRecord(rec('a', { session: 'other' }), always)).toBe('refused')
    expect(await putRecord(rec('a', { suspect: true }), always)).toBe('refused')
    expect(await stored()).toEqual([])
  })

  test('refuses data over 1 MB of UTF-8, counted in bytes', async () => {
    expect(SAVED_APP_MAX_BYTES).toBe(1_048_576)
    const twoByte = 'é'.repeat(SAVED_APP_MAX_BYTES / 2 + 1)
    expect(await putRecord(rec('a', { data: twoByte }), always)).toBe('refused')
    expect(await putRecord(rec('a', { data: 'x'.repeat(SAVED_APP_MAX_BYTES) }), always)).toBe('stored')
  })

  test('keeps the logo only under 16 KB', async () => {
    const big = rec('a', { launcher: { ...rec('a').launcher, logo: 'x'.repeat(16_385) } })
    expect(await putRecord(big, always)).toBe('stored')
    expect((await stored())[0].launcher.logo).toBe('')
  })

  test('putRecord erases every unusable row first', async () => {
    const usable = rec('b')
    await seed(
      usable,
      rec('a', { userId: 'u2' }),
      rec('c', { session: 'other-session' }),
      rec('b', { issuer: 'https://other.test', stop: 'old-stop' }),
      rec('b', { issuer: 'https://third.test', repair: 'old-repair' }),
      rec('b', { issuer: 'https://fourth.test', savedAt: Date.now() - SAVED_MAX_AGE_MS - 1 }),
      rec('b', { issuer: 'https://fifth.test', data: 'x'.repeat(SAVED_APP_MAX_BYTES + 1) }),
    )
    expect(await putRecord(rec('a'), always)).toBe('stored')
    expect(await appIds()).toEqual(['u1/a', 'u1/b'])
  })

  test('total over 10 MB drops the least recently saved app', async () => {
    const mb = 'x'.repeat(1_000_000)
    const now = Date.now()
    const ids = ['c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l']
    for (const id of ids) {
      await keysFor(id)
    }
    await seed(...ids.map((id, n) => rec(id, { data: mb, savedAt: now - 100_000 + (id === 'f' ? -1 : n) })))
    expect(await putRecord(rec('a', { data: mb }), always)).toBe('stored')
    const left = await appIds()
    expect(left).toHaveLength(10)
    expect(left).not.toContain('u1/f')
    expect(left).toContain('u1/a')
  })
})

test('putRecord refuses while a deletion is pending or for another user', async () => {
  const end = beginDeletionPending('tok')
  expect(await putRecord(rec('a'), always)).toBe('refused')
  end()
  expect(await putRecord(rec('a', { userId: 'u2' }), always)).toBe('refused')
  expect(await stored()).toEqual([])
  expect(await putRecord(rec('a'), always)).toBe('stored')
})

test('with the store off for another reason, reads and saves stop but deletions still run', async () => {
  await seed(rec('a'), rec('b'))
  turnSavedStoreOff()
  expect(await readRecord(key('a'), Date.now())).toBe('unavailable')
  expect(await putRecord(rec('a'), always)).toBe('unavailable')
  expect(await deleteAppRows('a', 'tok')).toBe(true)
  await deleteRecordIf(key('b'), always)
  expect(await stored()).toEqual([])
})

test('a write that fails (a full disk) turns saving off but deletions, the reset and the erase still run', async () => {
  await seed(rec('a'), rec('b'), rec('c', { session: 'f'.repeat(64) }))
  const put = vi.spyOn(FakeObjectStore.prototype, 'put').mockImplementation(() => {
    throw new DOMException('full', 'QuotaExceededError')
  })
  expect(await putRecord(rec('a', { data: 'newer' }), always)).toBe('unavailable')
  put.mockRestore()
  expect(savedStoreOff()).toBe(true)
  await eraseUnusable({ token: 'tok', userId: 'u1', sessionHash: hash, now: Date.now() })
  expect((await stored()).map((r) => r.appId).sort()).toEqual(['a', 'b'])
  expect(await deleteAppRows('a', 'tok')).toBe(true)
  await deleteRecordIf(key('b'), always)
  expect(await stored()).toEqual([])
})

test('deleteRecordIf checks the row inside its transaction', async () => {
  const old = rec('a', { savedAt: 1 })
  await seed(old)
  stalling.stall()
  const seen: number[] = []
  const del = deleteRecordIf(key('a'), (row: SavedRecord) => {
    seen.push(row.savedAt)
    return row.savedAt === 1
  })
  await seed(rec('a', { savedAt: 2 }))
  stalling.resume()
  await del
  expect(seen).toEqual([2])
  expect((await stored()).map((r) => r.savedAt)).toEqual([2])
  await deleteRecordIf(key('a'), (row) => row.savedAt === 2)
  expect(await stored()).toEqual([])
})

test('readRecord deletes a row past 7 days without confirmation or 30 days since the save', async () => {
  const now = Date.now()
  await keysFor('c')
  await seed(
    rec('a', { confirmedAt: now - OFFLINE_CONFIRM_MAX_MS - 1 }),
    rec('b', { savedAt: now - SAVED_MAX_AGE_MS - 1, confirmedAt: now }),
    rec('c', { confirmedAt: now - OFFLINE_CONFIRM_MAX_MS, savedAt: now - SAVED_MAX_AGE_MS }),
  )
  expect(await readRecord(key('a'), now)).toBeNull()
  expect(await readRecord(key('b'), now)).toBeNull()
  expect(await readRecord(key('c'), now)).not.toBeNull()
  expect(await appIds()).toEqual(['u1/c'])
  expect(await listRecords('u1', ISSUER, now + 1)).toEqual([])
  expect(await stored()).toEqual([])
})

test('renewConfirmedAt does not revive an expired, foreign-session or other-approval row', async () => {
  const now = Date.now()
  await keysFor('c')
  await keysFor('d')
  await seed(
    rec('a', { confirmedAt: now - 1000 }),
    rec('b', { confirmedAt: now - OFFLINE_CONFIRM_MAX_MS - 1 }),
    rec('c', { session: 'other', confirmedAt: now - 1000 }),
    rec('d', { approval: 'ap-2', confirmedAt: now - 1000 }),
  )
  await renewConfirmedAt(['a', 'b', 'c', 'd', 'none'].map((id) => ({ key: key(id), approval: 'ap-1' })), now)
  const byApp = Object.fromEntries((await stored()).map((r) => [r.appId, r.confirmedAt]))
  expect(byApp).toEqual({ a: now, b: now - OFFLINE_CONFIRM_MAX_MS - 1, c: now - 1000, d: now - 1000 })
})

test('renewConfirmedAt moves a row saved after the answer arrived but before its renewal ran', async () => {
  const now = Date.now()
  await seed(rec('a', { savedAt: now - 10, confirmedAt: now - 5000 }))
  await renewConfirmedAt([{ key: key('a'), approval: 'ap-1' }], now - 1000)
  expect((await stored())[0].confirmedAt).toBe(now - 1000)
})

describe('eraseUnusable', () => {
  test('eraseUnusable deletes only unusable, expired or oversize rows', async () => {
    const now = Date.now()
    await keysFor('c')
    await seed(
      rec('a'),
      rec('b', { userId: 'u2' }),
      rec('c', { session: 'other' }),
      rec('a', { issuer: 'https://2.test', stop: 'old' }),
      rec('a', { issuer: 'https://3.test', repair: 'old' }),
      rec('a', { issuer: 'https://4.test', confirmedAt: now - OFFLINE_CONFIRM_MAX_MS - 1 }),
      rec('a', { issuer: 'https://6.test', data: 'x'.repeat(SAVED_APP_MAX_BYTES + 1) }),
      rec('nokeys'),
      rec('c'),
    )
    await eraseUnusable(ctxNow())
    expect((await stored()).map((r) => `${r.issuer} ${r.appId}`).sort()).toEqual([`${ISSUER} a`, `${ISSUER} c`])
  })

  test('signed out, every row is unusable', async () => {
    await seed(rec('a'), rec('b', { userId: 'u2' }))
    removeToken()
    await eraseUnusable({ token: null, userId: null, sessionHash: null, now: Date.now() })
    expect(await stored()).toEqual([])
  })

  test('never erases with an unknown hash while a token exists', async () => {
    await seed(rec('a', { session: 'other' }))
    await eraseUnusable({ token: 'tok', userId: 'u1', sessionHash: null, now: Date.now() })
    expect(await stored()).toHaveLength(1)
  })

  test('a retirement or a new sign-in while eraseUnusable waits for its transaction → nothing deleted', async () => {
    await seed(rec('a', { session: 'other' }), rec('b', { stop: 'old' }))
    let release = await holdStore()
    let erase = eraseUnusable(ctxNow())
    retireSession()
    release()
    await erase
    expect(await stored()).toHaveLength(2)

    setToken('tok', 'u1')
    release = await holdStore()
    erase = eraseUnusable(ctxNow())
    setToken('tok-2', 'u1')
    release()
    await erase
    expect(await stored()).toHaveLength(2)
  })

  test('the signed-out startup sweep followed by a sign-in deletes nothing', async () => {
    await seed(rec('a'))
    removeToken()
    const release = await holdStore()
    const erase = eraseUnusable({ token: null, userId: null, sessionHash: null, now: Date.now() })
    setToken('tok', 'u1')
    release()
    await erase
    expect(await stored()).toHaveLength(1)
  })
})

test('markSuspect leaves a newer row alone and moves the repair key only with the mark', async () => {
  await seed(rec('a', { savedAt: 5 }))
  const repair = readRepair('a')
  expect(await markSuspect(key('a'), 4, always)).toBe(false)
  expect(readRepair('a')).toBe(repair)
  expect((await stored())[0].suspect).toBe(false)

  expect(await markSuspect(key('a'), 5, () => false)).toBe(false)
  expect(readRepair('a')).toBe(repair)

  expect(await markSuspect(key('a'), 5, always)).toBe(true)
  expect(readRepair('a')).not.toBe(repair)
  expect(await stored()).toMatchObject([{ appId: 'a', savedAt: 5, suspect: true }])
})

describe('deleteAppRows', () => {
  test('deletes the app’s rows, or every row for null', async () => {
    await seed(rec('a'), rec('a', { userId: 'u2' }), rec('b'))
    expect(await deleteAppRows('a', 'tok')).toBe(true)
    expect(await appIds()).toEqual(['u1/b'])
    expect(await deleteAppRows(null, 'tok')).toBe(true)
    expect(await stored()).toEqual([])
  })

  test('deleteAppRows reports false on a stalled transaction', async () => {
    await seed(rec('a'))
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const release = await holdStore()
    const del = deleteAppRows('a', 'tok')
    await vi.advanceTimersByTimeAsync(SAVED_IDB_TIMEOUT_MS)
    expect(await del).toBe(false)
    release()
    vi.useRealTimers()
    expect(await stored()).toHaveLength(1)
    expect(savedStoreOff()).toBe(false)
  })

  test('a stalled deletion abandoned at 1.5 s, then a replacement save committed, then the deletion’s open resumes: the replacement survives', async () => {
    await seed(rec('a', { data: 'old' }))
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    stalling.stall()
    const del = deleteAppRows('a', 'tok')
    await vi.advanceTimersByTimeAsync(SAVED_IDB_TIMEOUT_MS)
    expect(await del).toBe(false)
    vi.useRealTimers()
    expect(await putRecord(rec('a', { data: 'replacement' }), always)).toBe('stored')
    stalling.resume()
    await new Promise((r) => setTimeout(r, 20))
    expect((await stored()).map((r) => r.data)).toEqual(['replacement'])
    expect(await readRecord(key('a'), Date.now())).toMatchObject({ data: 'replacement' })
  })

  test('a sign-out while the deletion waits: nothing deleted', async () => {
    await seed(rec('a'))
    const release = await holdStore()
    const del = deleteAppRows('a', 'tok')
    retireSession()
    release()
    expect(await del).toBe(false)
    expect(await stored()).toHaveLength(1)
  })
})

test('reads give up after 1.5 s with \'unavailable\'', async () => {
  await seed(rec('a'))
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const release = await holdStore()
  const read = readRecord(key('a'), Date.now())
  const list = listRecords('u1', ISSUER, Date.now())
  await vi.advanceTimersByTimeAsync(SAVED_IDB_TIMEOUT_MS - 1)
  let settled = false
  void read.then(() => {
    settled = true
  })
  await vi.advanceTimersByTimeAsync(0)
  expect(settled).toBe(false)
  await vi.advanceTimersByTimeAsync(1)
  expect(await read).toBe('unavailable')
  expect(await list).toBe('unavailable')
  release()
  vi.useRealTimers()
  expect(savedStoreOff()).toBe(false)
  expect(await readRecord(key('a'), Date.now())).toMatchObject({ appId: 'a' })
})

test('an IndexedDB error turns the store off', async () => {
  globalThis.indexedDB = {
    open() {
      const req: Record<string, unknown> = { onsuccess: null, onerror: null, onupgradeneeded: null, result: undefined, error: new DOMException('broken', 'UnknownError') }
      queueMicrotask(() => (req.onerror as ((e: Event) => void) | null)?.(new Event('error')))
      return req as unknown as IDBOpenDBRequest
    },
  } as unknown as IDBFactory
  expect(await readRecord(key('a'), Date.now())).toBe('unavailable')
  expect(savedStoreOff()).toBe(true)
  expect(await putRecord(rec('a'), always)).toBe('unavailable')
  expect(await listRecords('u1', ISSUER, Date.now())).toBe('unavailable')
  expect(await markSuspect(key('a'), 1, always)).toBe(false)
  expect(await deleteAppRows('a', 'tok')).toBe(false)
})

test('opening uses database econumo-apps, never econumo', async () => {
  expect(await putRecord(rec('a'), always)).toBe('stored')
  const names = (await real.databases()).map((d) => d.name)
  expect(names).toEqual(['econumo-apps'])
})
