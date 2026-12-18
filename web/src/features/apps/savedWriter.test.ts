import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { setToken } from '@/lib/storage'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, ensureAppKeys, moveRepair, readRepair, readStop, removeStop, resetAppKeysForTests, type AuthorityFields } from './appKeys'
import { renewConfirmations, resetAuthorityForTests } from './authority'
import { moveDrop } from './listState'
import type { FramePin } from './savedFrame'
import { putRecord, readRecord, resetSavedStoreForTests, type SavedLauncher, type SavedRecord } from './savedStore'
import { cancelQueuedSave, queueSave, SAVE_INTERVAL_MS } from './savedWriter'
import { ensureSessionHash, resetSessionHashForTests } from './sessionHash'

vi.mock('./savedStore', async (importOriginal) => {
  const real = await importOriginal<typeof import('./savedStore')>()
  return { ...real, putRecord: vi.fn(real.putRecord) }
})

const ISSUER = 'http://localhost:3000'
const LAUNCHER: SavedLauncher = { name: 'Notes', icon: 'note', origin: 'https://notes.test', page: '/', isGlobal: true, notForServer: false, logo: '' }

let hash: string
let tests = 0
let token = ''

function fields(over: Partial<AuthorityFields> = {}): AuthorityFields {
  return { ...authorityOf({ approval: 'X', origin: 'https://notes.test', permissions: ['read'], granted: ['read'], offline: true, installed: true, approved: true, allowed: true }), ...over }
}

async function pinFor(appId: string, over: Partial<AuthorityFields> = {}): Promise<FramePin> {
  const f = fields(over)
  const keys = await ensureAppKeys(appId, f, { token, epoch: authorityEpoch(appId) })
  if (typeof keys === 'string') {
    throw new Error(keys)
  }
  return { frameId: `f-${appId}`, appId, userId: 'u1', issuer: ISSUER, token, sessionHash: hash, fields: f, keys, emptyApproval: false }
}

const read = (appId: string) => readRecord({ userId: 'u1', issuer: ISSUER, appId }, Date.now())

beforeEach(async () => {
  localStorage.clear()
  globalThis.indexedDB = new IDBFactory()
  await resetSavedStoreForTests()
  resetAppKeysForTests()
  resetAuthorityForTests()
  resetSessionHashForTests()
  installLocks(fakeLocks())
  tests += 1
  token = `tok-${tests}`
  setToken(token, 'u1')
  hash = (await ensureSessionHash()) as string
})

afterEach(() => {
  vi.useRealTimers()
  removeLocks()
})

async function elapse(ms: number): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms)
}

// The put runs on the real fake-indexeddb clock: let it settle after the timer fired.
async function settle(): Promise<void> {
  vi.useRealTimers()
  await new Promise((r) => setTimeout(r, 50))
}

test('three saves in 300 ms → one put with the last data', async () => {
  const pin = await pinFor('a')
  const put = vi.mocked(putRecord)
  put.mockClear()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  queueSave(pin, LAUNCHER, 'one', () => true)
  await elapse(100)
  queueSave(pin, LAUNCHER, 'two', () => true)
  await elapse(100)
  queueSave(pin, LAUNCHER, 'three', () => true)
  await elapse(SAVE_INTERVAL_MS)
  await settle()
  expect(put).toHaveBeenCalledTimes(1)
  const row = (await read('a')) as SavedRecord
  expect(row.data).toBe('three')
  expect(row.stop).toBe(readStop('a')!.id)
  expect(row.repair).toBe(readRepair('a'))
  expect(row.session).toBe(hash)
  expect(row.launcher).toEqual(LAUNCHER)
})

test('rows of another session are erased before the write', async () => {
  const pinA = await pinFor('a')
  const pinB = await pinFor('b')
  // written under this session; after the next sign-in its session hash no longer matches
  expect(await putRecord(rowOf(pinB), () => true)).toBe('stored')
  setToken(`${token}-next`, 'u1')
  hash = (await ensureSessionHash()) as string
  token = `${token}-next`
  const pin = { ...pinA, token, sessionHash: hash }
  queueSave(pin, LAUNCHER, 'mine', () => true)
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 100))
  expect(((await read('a')) as SavedRecord).data).toBe('mine')
  expect(await read('b')).toBeNull()
})

function rowOf(pin: FramePin): SavedRecord {
  const now = Date.now()
  return {
    userId: 'u1', issuer: ISSUER, appId: pin.appId, origin: pin.fields.origin, approval: pin.fields.approval, permissions: pin.fields.permissions,
    granted: pin.fields.granted, offline: true, session: hash, stop: pin.keys!.stop.id, repair: pin.keys!.repair, launcher: LAUNCHER,
    data: 'b-data', savedAt: now, confirmedAt: now, suspect: false,
  }
}

test('a write that waits: one put with the latest data and the confirmation renewed meanwhile', async () => {
  const pin = await pinFor('a')
  const put = vi.mocked(putRecord)
  put.mockClear()
  let publish = () => {}
  const answer = new Promise<void>((r) => {
    publish = r
  })
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  queueSave(pin, LAUNCHER, 'one', () => true, () => answer)
  await elapse(SAVE_INTERVAL_MS + 100)
  queueSave(pin, LAUNCHER, 'two', () => true, () => answer)
  await elapse(SAVE_INTERVAL_MS + 100)
  expect(put).not.toHaveBeenCalled()
  const renewed = Date.now()
  await renewConfirmations({ appId: 'a', approval: pin.fields.approval, token, at: renewed })
  publish()
  await settle()
  expect(put).toHaveBeenCalledTimes(1)
  expect(put.mock.calls[0][0]).toMatchObject({ data: 'two', confirmedAt: renewed })
})

test('a refused write is not tried again once a newer string was written', async () => {
  const pin = await pinFor('a')
  const put = vi.mocked(putRecord)
  put.mockClear()
  let refuse = () => {}
  put.mockImplementationOnce(() => new Promise((r) => {
    refuse = () => r('refused')
  }))
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  queueSave(pin, LAUNCHER, 'one', () => true)
  await elapse(SAVE_INTERVAL_MS)
  queueSave(pin, LAUNCHER, 'two', () => true)
  await elapse(SAVE_INTERVAL_MS)
  await settle()
  refuse()
  await settle()
  expect(put.mock.calls.map(([r]) => r.data)).toEqual(['one', 'two'])
  expect(((await read('a')) as SavedRecord).data).toBe('two')
})

test('a refused write is tried once more when it is still the newest', async () => {
  const pin = await pinFor('a')
  const put = vi.mocked(putRecord)
  put.mockClear()
  put.mockResolvedValueOnce('refused')
  queueSave(pin, LAUNCHER, 'one', () => true)
  await vi.waitFor(async () => expect(((await read('a')) as SavedRecord | null)?.data).toBe('one'), { timeout: SAVE_INTERVAL_MS + 1_000 })
  expect(put).toHaveBeenCalledTimes(2)
})

test('a drop while a write waits cancels it', async () => {
  const pin = await pinFor('a')
  const put = vi.mocked(putRecord)
  put.mockClear()
  let publish = () => {}
  const answer = new Promise<void>((r) => {
    publish = r
  })
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  queueSave(pin, LAUNCHER, 'one', () => true, () => answer)
  await elapse(SAVE_INTERVAL_MS + 100)
  moveDrop()
  publish()
  await settle()
  expect(put).not.toHaveBeenCalled()
})

test('a drop cancels the queued write', async () => {
  const pin = await pinFor('a')
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  queueSave(pin, LAUNCHER, 'one', () => true)
  moveDrop()
  await elapse(SAVE_INTERVAL_MS * 2)
  await settle()
  expect(await read('a')).toBeNull()
})

test('cancelQueuedSave drops the write of that frame only', async () => {
  const pinA = await pinFor('a')
  const pinB = await pinFor('b')
  queueSave(pinA, LAUNCHER, 'a', () => true)
  queueSave(pinB, LAUNCHER, 'b', () => true)
  cancelQueuedSave(pinA.frameId)
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 100))
  expect(await read('a')).toBeNull()
  expect(((await read('b')) as SavedRecord).data).toBe('b')
})

test('a put after a stop move is refused inside the transaction', async () => {
  const pin = await pinFor('a')
  queueSave(pin, LAUNCHER, 'late', () => true)
  removeStop('a')
  await ensureAppKeys('a', fields(), { token, epoch: authorityEpoch('a') })
  expect(readStop('a')!.id).not.toBe(pin.keys!.stop.id)
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 100))
  expect(await read('a')).toBeNull()
})

test('a repair move refuses the put too', async () => {
  const pin = await pinFor('a')
  queueSave(pin, LAUNCHER, 'late', () => true)
  moveRepair('a')
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 100))
  expect(await read('a')).toBeNull()
})

test('stillMay false inside a delayed transaction (the frame disposed, or a drop, while the transaction waited) → no put', async () => {
  const pin = await pinFor('a')
  let may = true
  const calls: boolean[] = []
  queueSave(pin, LAUNCHER, 'late', () => {
    calls.push(may)
    return may
  })
  // The transaction is queued behind another tab's; meanwhile the frame went away.
  expect(await read('a')).toBeNull()
  const real = (globalThis.indexedDB as IDBFactory)
  const db = await new Promise<IDBDatabase>((resolve) => {
    const req = real.open('econumo-apps', 1)
    req.onsuccess = () => resolve(req.result)
  })
  const t = db.transaction('saved', 'readwrite')
  let held = true
  const spin = () => {
    if (held) {
      t.objectStore('saved').get(['none', 'none', 'none']).onsuccess = spin
    }
  }
  spin()
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 50))
  may = false
  held = false
  await new Promise((r) => setTimeout(r, 200))
  db.close()
  expect(new Set(calls)).toEqual(new Set([false]))
  expect(await read('a')).toBeNull()
})

test('a string save from an app whose live entry has offline false is refused', async () => {
  const pin = await pinFor('a', { offline: false })
  vi.mocked(putRecord).mockClear()
  queueSave(pin, LAUNCHER, 'x', () => true)
  await new Promise((r) => setTimeout(r, SAVE_INTERVAL_MS + 100))
  expect(putRecord).not.toHaveBeenCalled()
  expect(await read('a')).toBeNull()
})
