import { onlineManager, QueryClient } from '@tanstack/react-query'
import { IDBFactory } from 'fake-indexeddb'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { getAppList } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { appsIssuer } from '@/lib/config'
import { removeToken, setToken } from '@/lib/storage'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { appListOptions } from './appListQuery'
import { authorityEpoch, authorityOf, bumpAuthorityEpoch, ensureAppKeys, grantOf, moveRepair, readRepair, readStop, removeStop, resetAppKeysForTests, writeAuthority } from './appKeys'
import { appliedResults, renewConfirmations, resetAuthorityForTests } from './authority'
import { answerState, lastAppliedAnswer, type ListAnswer } from './listAnswer'
import { dropSerial, moveDrop } from './listState'
import { codeAnswerRetires, createSavedFrame, initCheck, pinFrame, type FramePin, type SavedFrame } from './savedFrame'
import { putRecord, readRecord, resetSavedStoreForTests, type SavedLauncher, type SavedRecord } from './savedStore'
import { entryOf, OFFLINE_CONFIRM_MAX_MS, SAVED_MAX_AGE_MS } from './savedEligibility'
import { SAVE_INTERVAL_MS } from './savedWriter'
import { ensureSessionHash, resetSessionHashForTests } from './sessionHash'

vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
}))
vi.mock('./savedStore', async (importOriginal) => {
  const real = await importOriginal<typeof import('./savedStore')>()
  return { ...real, putRecord: vi.fn(real.putRecord) }
})

const APP: AppDto = {
  id: 'a1', name: 'Notes', description: '', logo: '', icon: 'note', origin: 'https://notes.example.test', page: '/', website: '',
  permissions: ['read', 'write'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true,
  isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true },
  hasNotifications: false, offline: true, deletesData: false, approval: 'X',
}
const EMPTY: AppDto = { ...APP, approval: '', approvedByOperator: true }
const LAUNCHER: SavedLauncher = { name: 'Notes', icon: 'note', origin: APP.origin, page: '/', isGlobal: true, notForServer: false, logo: '' }
const SAVE_LOCK = 'econumo-app-save:a1'
const AUTHORITY_LOCK = 'econumo-app-authority:a1'

let locks: ReturnType<typeof fakeLocks>
let token = ''
let tests = 0
let frames: SavedFrame[] = []
let client: QueryClient

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))
const key = () => ({ userId: 'u1', issuer: appsIssuer(), appId: 'a1' })
const row = async () => readRecord(key(), Date.now())

function makeClient(): QueryClient {
  const c = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  appListOptions(c)
  return c
}

async function answer(list: AppDto[], c = client): Promise<ListAnswer> {
  vi.mocked(getAppList).mockResolvedValue(list)
  await c.fetchQuery({ ...appListOptions(c), staleTime: 0 })
  const a = lastAppliedAnswer(c)!
  await appliedResults(a)
  return a
}

// A list request whose results stay unpublished while the app's authority lock is held elsewhere.
async function pendingAnswer(list: AppDto[]): Promise<() => Promise<void>> {
  const release = locks.hold(AUTHORITY_LOCK)
  vi.mocked(getAppList).mockResolvedValue(list)
  await client.fetchQuery({ ...appListOptions(client), staleTime: 0 })
  expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('pending')
  return async () => {
    release()
    await appliedResults(lastAppliedAnswer(client)!)
  }
}

// List requests stay unanswered until the test ends: one left open would time out 15 s later and
// count as a drop in another test.
const endListRequests: (() => void)[] = []
function noListAnswer(): void {
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => {
    endListRequests.push(() => resolve([]))
  }))
}

interface Mounted {
  frame: SavedFrame
  pin: FramePin
  removed: string[]
}

async function mount(app: AppDto = APP, opts: { frameId?: string; autoReopen?: boolean } = {}): Promise<Mounted> {
  const frameId = opts.frameId ?? `frame-${frames.length + 1}`
  const pin = await pinFrame(app, { frameId, token, userId: 'u1', issuer: appsIssuer(), client }, { epoch: authorityEpoch(app.id), stillValid: () => true })
  if (pin === 'stale') {
    throw new Error('stale pin')
  }
  const removed: string[] = []
  const frame = createSavedFrame(pin, { mode: 'online', autoReopen: opts.autoReopen ?? false, launcher: LAUNCHER, client, onRemove: (why) => removed.push(why) })
  frames.push(frame)
  return { frame, pin, removed }
}

// ready: the delivery, then init posted with it
async function init(m: Mounted): Promise<Awaited<ReturnType<SavedFrame['deliver']>>> {
  const c = await m.frame.deliver(lastAppliedAnswer(client))
  if (c !== 'gone') {
    m.frame.commitDelivery(c)
  }
  return c
}

const attempt = (deadline = Date.now() + 15_000) => ({ deadline, epoch: authorityEpoch('a1'), stillValid: () => Date.now() < deadline })

// The controller's order: onCode, codeStillValid right before posting, then noteCodePosted.
async function code(m: Mounted, approval: string, deadline?: number): Promise<'posted' | 'refused'> {
  const verdict = await m.frame.noteCode(approval, attempt(deadline))
  if (verdict !== 'post' || !m.frame.codeStillValid(approval)) {
    return 'refused'
  }
  m.frame.noteCodePosted(approval, Date.now())
  return 'posted'
}

async function seedRow(pin: FramePin, over: Partial<SavedRecord> = {}): Promise<SavedRecord> {
  const now = Date.now()
  const r: SavedRecord = {
    userId: 'u1', issuer: appsIssuer(), appId: 'a1', origin: APP.origin, approval: pin.fields.approval, permissions: pin.fields.permissions,
    granted: pin.fields.granted, offline: true, session: pin.sessionHash!, stop: pin.keys!.stop.id, repair: pin.keys!.repair, launcher: LAUNCHER,
    data: 'saved data', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false, ...over,
  }
  expect(await putRecord(r, () => true)).toBe('stored')
  return r
}

// A frame that may save: an applicable answer, the save lock, its delivery and a code.
async function writer(): Promise<Mounted> {
  await answer([APP])
  const m = await mount()
  await init(m)
  expect(await code(m, 'X')).toBe('posted')
  expect(m.frame.canSave()).toBe(true)
  return m
}

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  globalThis.indexedDB = new IDBFactory()
  await resetSavedStoreForTests()
  resetAppKeysForTests()
  resetAuthorityForTests()
  resetSessionHashForTests()
  onlineManager.setOnline(true)
  locks = fakeLocks()
  installLocks(locks)
  tests += 1
  token = `tok-${tests}`
  setToken(token, 'u1')
  await ensureSessionHash()
  vi.mocked(getAppList).mockReset().mockResolvedValue([APP])
  vi.mocked(putRecord).mockClear()
  client = makeClient()
  frames = []
})

afterEach(async () => {
  for (const f of frames) {
    f.dispose()
  }
  vi.mocked(getAppList).mockResolvedValue([])
  for (const end of endListRequests.splice(0)) {
    end()
  }
  vi.useRealTimers()
  vi.restoreAllMocks()
  onlineManager.setOnline(true)
  await wait(10)
  removeToken()
  removeLocks()
})

describe('the save lock', () => {
  test('only the frame that got the save lock saves', async () => {
    const a = await writer()
    const b = await mount(APP)
    await init(b)
    expect(await code(b, 'X')).toBe('posted')
    expect(a.frame.writer).toBe(true)
    expect(b.frame.writer).toBe(false)
    expect(b.frame.canSave()).toBe(false)
  })

  test('a frame that missed it never saves, also after the holder closed', async () => {
    const a = await writer()
    const b = await mount(APP)
    await init(b)
    await code(b, 'X')
    a.frame.dispose()
    await wait(10)
    expect(locks.held.has(SAVE_LOCK)).toBe(false)
    expect(b.frame.canSave()).toBe(false)
    b.frame.save('mine')
    await wait(SAVE_INTERVAL_MS + 100)
    expect(putRecord).not.toHaveBeenCalled()
  })

  test('no Web Locks → canSave false, saved null', async () => {
    removeLocks()
    await answer([APP])
    const m = await mount()
    expect(m.pin.keys).toBeNull()
    expect(await init(m)).toBeNull()
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(false)
  })

  test('a writer that can no longer save cancels its queued write and releases the lock', async () => {
    const m = await writer()
    m.frame.save('queued')
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, { ...stop, granted: ['read', 'write'] }, { token, epoch: authorityEpoch('a1') })
    await wait(10)
    expect(locks.held.has(SAVE_LOCK)).toBe(false)
    expect(m.frame.canSave()).toBe(false)
    await wait(SAVE_INTERVAL_MS + 100)
    expect(putRecord).not.toHaveBeenCalled()
  })
})

describe('delivery', () => {
  test('init.saved from a matching row', async () => {
    await answer([APP])
    const first = await mount()
    const r = await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    const c = await init(m)
    expect(c).toEqual({ saved: { data: 'saved data', savedAt: new Date(r.savedAt).toISOString() }, observed: { savedAt: r.savedAt, confirmedAt: r.confirmedAt } })
    expect(m.frame.receivedSaved).toBe(true)
    expect(m.frame.delivered).toEqual({ savedAt: r.savedAt, confirmedAt: r.confirmedAt })
    expect(m.frame.observed).toEqual(m.frame.delivered)
  })

  test('deliver re-reads after the lock and returns null when the row changed to another identity', async () => {
    await answer([APP])
    const m = await mount()
    await seedRow(m.pin)
    // another identity: written under a stop value that is not this pin's
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, stop, { token, epoch: authorityEpoch('a1') })
    await putRecord({ ...(await row() as SavedRecord), stop: readStop('a1')!.id }, () => true)
    expect(await init(m)).toBeNull()
    expect(m.frame.receivedSaved).toBe(false)
  })

  test('deliver withholds a suspect row', async () => {
    await answer([APP])
    const m = await mount()
    const r = await seedRow(m.pin)
    await putRaw({ ...r, suspect: true })
    expect(await init(m)).toBeNull()
  })

  test('a read that gave up (1.5 s) → null and canSave false', async () => {
    await answer([APP])
    const m0 = await mount()
    await seedRow(m0.pin)
    m0.frame.dispose()
    await wait(10)
    const release = await holdStore()
    const m = await mount()
    expect(await init(m)).toBeNull()
    release()
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.writer).toBe(true)
    expect(m.frame.canSave()).toBe(false)
  }, 10_000)

  test('a frame failing before ready while the mount read is delayed: once the read finishes, initialObserved is that row', async () => {
    await answer([APP])
    const m0 = await mount()
    const r = await seedRow(m0.pin)
    m0.frame.dispose()
    await wait(10)
    const release = await holdStore()
    const m = await mount()
    await wait(300)
    expect(m.frame.initialObserved).toBeNull()
    release()
    await wait(100)
    expect(m.frame.initialObserved).toEqual({ savedAt: r.savedAt, confirmedAt: r.confirmedAt })
    expect(m.frame.observed).toEqual(m.frame.initialObserved)
  })

  test('deliver waits for pending results and follows a newer answer', async () => {
    const m = await (async () => {
      await answer([APP])
      const first = await mount()
      await seedRow(first.pin)
      first.frame.dispose()
      await wait(10)
      return mount()
    })()
    const release = await pendingAnswer([APP])
    let settled = false
    const delivering = m.frame.deliver(lastAppliedAnswer(client)).then((c) => {
      settled = true
      return c
    })
    await wait(50)
    expect(settled).toBe(false)
    await release()
    const c = await delivering
    expect(c).not.toBeNull()
    expect(c).not.toBe('gone')
  })

  test('a newer answer that lands during the row read: the row is still delivered, and the frame saves', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    await m.frame.readSettled()
    const releaseStore = await holdStore()
    const delivering = m.frame.deliver(lastAppliedAnswer(client))
    await wait(20)
    const publish = await pendingAnswer([APP])
    releaseStore()
    await wait(50)
    await publish()
    const c = await delivering
    expect(c).toMatchObject({ saved: { data: 'saved data' } })
    m.frame.commitDelivery(c as Exclude<typeof c, 'gone'>)
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(true)
  })

  test('a newer answer that lands during the row read and lost the approval: nothing is delivered', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    await m.frame.readSettled()
    const releaseStore = await holdStore()
    const delivering = m.frame.deliver(lastAppliedAnswer(client))
    await wait(20)
    await answer([{ ...APP, isApproved: false, approval: '' }])
    releaseStore()
    expect(await delivering).toBeNull()
  })

  test('an inconclusive answer delivers nothing and withholds a usable row from saving', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    moveDrop()
    expect(await init(m)).toBeNull()
    await answer([APP])
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(false)
  })

  test('the app document reloads in the same frame: the row it saved is delivered to it, and it goes on saving', async () => {
    const m = await writer()
    m.frame.save('first')
    await vi.waitFor(async () => expect(await row()).toMatchObject({ data: 'first' }), { timeout: SAVE_INTERVAL_MS + 2000 })
    expect(await init(m)).toMatchObject({ saved: { data: 'first' } })
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(true)
  })

  test('a reloaded document whose usable row is withheld does not save, also after an earlier delivery', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    expect(await init(m)).not.toBeNull()
    moveDrop()
    expect(await init(m)).toBeNull()
    await answer([APP])
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(false)
  })

  test('an app with offline false: saved null, never saves', async () => {
    const plain = { ...APP, offline: false }
    await answer([plain])
    const m = await mount(plain)
    expect(await init(m)).toBeNull()
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(false)
  })
})

describe('saving', () => {
  test('a save is put with the pin, the launcher and the data', async () => {
    const m = await writer()
    m.frame.save('latest')
    expect(m.frame.savedString).toBe(true)
    await wait(SAVE_INTERVAL_MS + 100)
    const r = (await row()) as SavedRecord
    expect(r.data).toBe('latest')
    expect(r.stop).toBe(m.pin.keys!.stop.id)
    expect(r.approval).toBe('X')
  })

  test('a save that arrives while a newer answer is pending is stored once it settles', async () => {
    const m = await writer()
    const publish = await pendingAnswer([APP])
    m.frame.save('during')
    await publish()
    await vi.waitFor(async () => expect(await row()).toMatchObject({ data: 'during' }), { timeout: SAVE_INTERVAL_MS + 2000 })
  })

  test('a queued save whose write falls on a pending answer waits for it', async () => {
    const m = await writer()
    m.frame.save('queued')
    const publish = await pendingAnswer([APP])
    await wait(SAVE_INTERVAL_MS + 100)
    expect(await row()).toBeNull()
    await publish()
    await vi.waitFor(async () => expect(await row()).toMatchObject({ data: 'queued' }), { timeout: 2000 })
  })

  test('a newer answer that lands while the write waits for the store: the string is stored once it settles', async () => {
    const m = await writer()
    const releaseStore = await holdStore()
    m.frame.save('writing')
    await vi.waitFor(() => expect(putRecord).toHaveBeenCalledTimes(1), { timeout: SAVE_INTERVAL_MS + 1000 })
    const publish = await pendingAnswer([APP])
    releaseStore()
    await wait(50)
    await publish()
    await vi.waitFor(async () => expect(await row()).toMatchObject({ data: 'writing' }), { timeout: 2000 })
  })

  test('a save that arrives while the answer that loses the approval is pending is never stored', async () => {
    const m = await writer()
    const publish = await pendingAnswer([{ ...APP, isApproved: false, approval: '' }])
    m.frame.save('lost')
    await publish()
    await wait(SAVE_INTERVAL_MS + 200)
    expect(await row()).toBeNull()
  })

  test('an app with offline false that posts a string during a pending answer does not count as having saved', async () => {
    const plain = { ...APP, offline: false }
    await answer([plain])
    const m = await mount(plain)
    await init(m)
    expect(await code(m, 'X')).toBe('posted')
    const publish = await pendingAnswer([plain])
    m.frame.save('x')
    expect(m.frame.savedString).toBe(false)
    await publish()
  })

  test('a save at the moment the browser goes offline, before dropSerial moved, is refused', async () => {
    const m = await writer()
    vi.spyOn(onlineManager, 'isOnline').mockReturnValue(false)
    expect(m.frame.canSave()).toBe(false)
    m.frame.save('x')
    await wait(SAVE_INTERVAL_MS + 100)
    expect(putRecord).not.toHaveBeenCalled()
  })

  test('a save queued before a drop, then a reconnect and a new code: the queued write is dropped, not put', async () => {
    const m = await writer()
    m.frame.save('before the drop')
    moveDrop()
    m.frame.noteDrop()
    await answer([APP])
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(true)
    await wait(SAVE_INTERVAL_MS + 100)
    expect(putRecord).not.toHaveBeenCalled()
  })

  test('an answer from before the latest drop, or a setQueryData edit, does not enable saving', async () => {
    const m = await writer()
    moveDrop()
    m.frame.noteDrop()
    expect(m.frame.canSave()).toBe(false)
    // No fresh answer comes: the code waits for one and is refused, the edit standing in for none.
    noListAnswer()
    expect(await code(m, 'X', Date.now() + 100)).toBe('refused')
    client.setQueryData(['apps'], [{ ...APP }])
    expect(await code(m, 'X', Date.now() + 100)).toBe('refused')
    expect(m.frame.canSave()).toBe(false)
  })

  test('a moved repair key ends saving and removes no frame', async () => {
    const m = await writer()
    m.frame.save('x')
    moveRepair('a1')
    expect(m.frame.canSave()).toBe(false)
    await wait(SAVE_INTERVAL_MS + 100)
    expect(putRecord).not.toHaveBeenCalled()
    expect(m.removed).toEqual([])
  })

  test('confirmDeadline is not enforced online', async () => {
    const m = await writer()
    const deadline = m.frame.confirmDeadline()
    vi.spyOn(Date, 'now').mockReturnValue(deadline + 1)
    expect(m.frame.canSave()).toBe(true)
    expect(m.removed).toEqual([])
  })

  test('the confirmation deadline follows a later applicable answer\'s receivedAt, never the saved-data age', async () => {
    await answer([APP])
    const first = await mount()
    const now = Date.now()
    const r = await seedRow(first.pin, { savedAt: now - SAVED_MAX_AGE_MS + 60_000, confirmedAt: now - 60_000 })
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    await init(m)
    expect(m.frame.delivered).toEqual({ savedAt: r.savedAt, confirmedAt: r.confirmedAt })
    expect(m.frame.confirmDeadline()).toBe(r.savedAt + SAVED_MAX_AGE_MS)
    const plain = await mount()
    expect(plain.frame.confirmDeadline()).toBeLessThanOrEqual(Date.now() + OFFLINE_CONFIRM_MAX_MS)
    const later = Date.now() + 5_000
    await renewConfirmations({ appId: 'a1', approval: 'X', token, at: later })
    expect(plain.frame.confirmDeadline()).toBe(later + OFFLINE_CONFIRM_MAX_MS)
    expect(m.frame.confirmDeadline()).toBe(r.savedAt + SAVED_MAX_AGE_MS)
  })
})

describe('codes', () => {
  test('a code with approval \'\' is refused', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    expect(await m.frame.noteCode('', attempt())).toBe('refuse')
  })

  test('a non-empty pin is never matched by a live approval \'\'', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await answer([EMPTY])
    expect(m.frame.codeStillValid('X')).toBe(false)
  })

  test('another approval than a non-empty pin\'s → \'refuse\' and the stop key removed', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    expect(readStop('a1')).not.toBeNull()
    expect(codeAnswerRetires(m.frame, client, 'Z')).toBe(true)
    expect(readStop('a1')).toBeNull()
    expect(await m.frame.noteCode('Z', attempt())).toBe('refuse')
  })

  test('a list and key both changed to another grant → the code is refused for this pin', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await answer([{ ...APP, granted: ['read', 'write'] }])
    expect(grantOf(readStop('a1')!)).not.toBe(grantOf(m.pin.fields))
    expect(await code(m, 'X')).toBe('refused')
  })

  test('a frame pinned to the old grant fails codeStillValid after a permission gain mutation', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, authorityOf(entryOf({ ...APP, granted: ['read', 'write'] })), { token, epoch: authorityEpoch('a1') })
    expect(m.frame.codeStillValid('X')).toBe(false)
  })

  test('a permission switched off during onCode under the same approval → nothing posted, no code-since-drop', async () => {
    const plain = await mount(APP).catch(() => null)
    plain?.frame.dispose()
    await answer([{ ...APP, granted: ['read', 'write'] }])
    const m = await mount({ ...APP, granted: ['read', 'write'] })
    await init(m)
    expect(await m.frame.noteCode('X', attempt())).toBe('post')
    await answer([APP])
    expect(m.frame.codeStillValid('X')).toBe(false)
    expect(m.frame.canSave()).toBe(false)
  })

  test('a poll publishing \'pending\' during onCode: the code is posted once results are applicable', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    const release = await pendingAnswer([APP])
    const verdict = m.frame.noteCode('X', attempt())
    await wait(30)
    await release()
    expect(await verdict).toBe('post')
    expect(m.frame.codeStillValid('X')).toBe(true)
  })

  test('an equal approval while the answer is \'pending\' waits, and is refused at the deadline', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    const release = await pendingAnswer([APP])
    const started = Date.now()
    expect(await m.frame.noteCode('X', attempt(Date.now() + 200))).toBe('refuse')
    expect(Date.now() - started).toBeGreaterThanOrEqual(150)
    await release()
  })

  test('an \'inconclusive\' answer is waited out: the code is posted once a fresh one is applicable', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    bumpAuthorityEpoch('a1')
    expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('inconclusive')
    const release = locks.hold(AUTHORITY_LOCK)
    const verdict = m.frame.noteCode('X', attempt())
    // The fresh answer passes through 'pending' before its results are out.
    await vi.waitFor(() => expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('pending'))
    release()
    expect(await verdict).toBe('post')
    expect(m.frame.codeStillValid('X')).toBe(true)
  })

  test('an \'inconclusive\' answer followed by a lost approval still refuses the code', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    bumpAuthorityEpoch('a1')
    vi.mocked(getAppList).mockResolvedValue([])
    expect(await m.frame.noteCode('X', attempt())).toBe('refuse')
    expect(m.removed).toContain('absent')
  })

  test('an \'inconclusive\' answer followed by another grant posts no code', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    bumpAuthorityEpoch('a1')
    vi.mocked(getAppList).mockResolvedValue([{ ...APP, granted: ['read', 'write'] }])
    expect(await code(m, 'X')).toBe('refused')
  })

  test('an answer that stays \'inconclusive\' is refused at the deadline, after one request', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    vi.mocked(getAppList).mockReset()
    noListAnswer()
    bumpAuthorityEpoch('a1')
    const started = Date.now()
    expect(await m.frame.noteCode('X', attempt(Date.now() + 200))).toBe('refuse')
    expect(Date.now() - started).toBeGreaterThanOrEqual(150)
    expect(getAppList).toHaveBeenCalledTimes(1)
  })

  test('the wait for a fresh answer ends with the attempt, on a drop', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    noListAnswer()
    bumpAuthorityEpoch('a1')
    const serial = dropSerial()
    const started = Date.now()
    const verdict = m.frame.noteCode('X', { ...attempt(), stillValid: () => dropSerial() === serial })
    moveDrop()
    expect(await verdict).toBe('refuse')
    expect(Date.now() - started).toBeLessThan(2_000)
  })

  test('an \'absent\' answer removes the running frame', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    const a = await answer([])
    m.frame.noteAnswer(a)
    expect(m.removed).toContain('absent')
    expect(await m.frame.noteCode('X', attempt())).toBe('refuse')
  })

  test('the materialized approval is used by the next code and by a reconnecting frame', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    expect(await code(m, 'Y')).toBe('posted')
    expect(m.frame.approval).toBe('Y')
    expect(await code(m, 'Y')).toBe('posted')
    moveDrop()
    m.frame.noteDrop()
    await answer([{ ...EMPTY, approval: 'Y' }])
    expect(await code(m, 'Y')).toBe('posted')
    expect(await m.frame.noteCode('Z', attempt())).toBe('refuse')
  })
})

describe('an empty-approval frame', () => {
  test('saved null, never saves, its first code \'post\' and not removed by its own move', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    expect(m.pin.emptyApproval).toBe(true)
    expect(await init(m)).toBeNull()
    expect(await code(m, 'Y')).toBe('posted')
    expect(readStop('a1')!.approval).toBe('Y')
    expect(m.removed).toEqual([])
    expect(m.frame.writer).toBe(false)
    expect(m.frame.canSave()).toBe(false)
  })

  test('an empty pin materializes with the pinned fields, the code is posted, and the next list answer naming the approval keeps the frame online', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    expect(await code(m, 'Y')).toBe('posted')
    expect(grantOf(readStop('a1')!)).toBe(grantOf({ ...m.pin.fields, approval: 'Y' }))
    const a = await answer([{ ...EMPTY, approval: 'Y' }])
    m.frame.noteAnswer(a)
    expect(m.removed).toEqual([])
    expect(m.frame.codeStillValid('Y')).toBe(true)
    expect(await code(m, 'Y')).toBe('posted')
  })

  test('the next list answer naming the materialized approval does not remount the frame', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    await code(m, 'Y')
    m.frame.noteAnswer(await answer([{ ...EMPTY, approval: 'Y' }]))
    expect(m.removed).toEqual([])
  })

  test('materializeApproval \'already\' → posted', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, { ...stop, approval: 'Y' }, { token, epoch: authorityEpoch('a1') })
    expect(await code(m, 'Y')).toBe('posted')
  })

  test('materializeApproval \'unavailable\' → the code is posted, saving off for this frame', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    const release = locks.hold(AUTHORITY_LOCK)
    expect(await m.frame.noteCode('Y', attempt())).toBe('post')
    release()
    expect(m.frame.pin!.keys).not.toBeNull()
    expect(m.frame.canSave()).toBe(false)
  }, 10_000)
})

describe('withdrawal', () => {
  test('withdraw from a non-writer, after a drop, offline and with keys null', async () => {
    await writer()
    const b = await mount()
    const r = await seedRow(b.pin)
    await init(b)
    await code(b, 'X')
    expect(b.frame.writer).toBe(false)
    moveDrop()
    b.frame.noteDrop()
    onlineManager.setOnline(false)
    const before = readStop('a1')!
    expect(b.frame.canWithdraw()).toBe('yes')
    await b.frame.withdraw()
    expect(readStop('a1')?.id).not.toBe(before.id)
    expect(await row()).toBeNull()
    expect(r.data).toBe('saved data')
    onlineManager.setOnline(true)
  })

  test('withdraw with keys null still removes the stop key', async () => {
    removeLocks()
    await answer([APP])
    const m = await mount()
    expect(m.pin.keys).toBeNull()
    await init(m)
    await code(m, 'X')
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ id: 'other-tab', ...m.pin.fields }))
    await m.frame.withdraw()
    expect(localStorage.getItem('econumo-app-stop:a1')).toBeNull()
  })

  test('the withdrawing frame stays after its own move (also offline): the notifications fire after the exemption is registered, and the frame keeps its original pin', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    await init(m)
    await code(m, 'X')
    expect(m.frame.receivedSaved).toBe(true)
    const pin = m.frame.pin
    onlineManager.setOnline(false)
    await m.frame.withdraw()
    expect(m.removed).toEqual([])
    expect(m.frame.pin).toBe(pin)
    expect(readStop('a1')?.id).not.toBe(pin!.keys!.stop.id)
    onlineManager.setOnline(true)
  })

  test("a withdrawal waiting for the lock leaves the row a newer session saved meanwhile", async () => {
    await answer([APP])
    const m = await mount()
    await seedRow(m.pin)
    await init(m)
    const release = locks.hold(AUTHORITY_LOCK)
    const withdrawal = m.frame.withdraw()
    await wait(10)
    setToken(`-next`, 'u1')
    const session = (await ensureSessionHash())!
    expect(session).not.toBe(m.pin.sessionHash)
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ id: 'next', ...m.pin.fields }))
    await seedRow(m.pin, { session, stop: 'next', data: 'of the next session' })
    release()
    await withdrawal
    expect(await row()).toMatchObject({ data: 'of the next session' })
  })

  test('the withdrawing frame is removed by a later write', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const m = await mount()
    await init(m)
    await code(m, 'X')
    await m.frame.withdraw()
    expect(m.removed).toEqual([])
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, stop, { token, epoch: authorityEpoch('a1') })
    expect(m.removed).toEqual(['stop'])
  })

  test('canWithdraw: an unreadable repair key → \'unavailable\' and withdrawal proceeds', async () => {
    await answer([APP])
    const m = await mount()
    await seedRow(m.pin)
    await init(m)
    await code(m, 'X')
    localStorage.removeItem('econumo-app-repair:a1')
    expect(m.frame.canWithdraw()).toBe('unavailable')
    await m.frame.withdraw()
    expect(readStop('a1')?.id).not.toBe(m.pin.keys!.stop.id)
    expect(await readRecordRaw()).toEqual([])
  })

  test('canWithdraw: unreadable storage → \'unavailable\'', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await code(m, 'X')
    const real = Storage.prototype.getItem
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (this: Storage, k: string) {
      if (k.startsWith('econumo-app-')) {
        throw new Error('denied')
      }
      return real.call(this, k)
    })
    expect(m.frame.canWithdraw()).toBe('unavailable')
  })

  test('canWithdraw: a readable key with another access → \'no\'', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await code(m, 'X')
    const stop = readStop('a1')!
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ ...stop, approval: 'Q' }))
    expect(m.frame.canWithdraw()).toBe('no')
    await m.frame.withdraw()
    expect(readStop('a1')!.approval).toBe('Q')
  })

  test('a moved stop key removes frames with receivedSaved or savedString; others stay', async () => {
    await answer([APP])
    const first = await mount()
    await seedRow(first.pin)
    first.frame.dispose()
    await wait(10)
    const saver = await mount()
    await init(saver)
    expect(saver.frame.receivedSaved).toBe(true)
    await code(saver, 'X')
    saver.frame.save('mine')
    expect(saver.frame.savedString).toBe(true)
    const reader = await mount()
    await init(reader)
    expect(reader.frame.receivedSaved).toBe(true)
    await deleteAll()
    const plain = await mount()
    await init(plain)
    expect(plain.frame.receivedSaved).toBe(false)
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, stop, { token, epoch: authorityEpoch('a1') })
    expect(saver.removed).toEqual(['stop'])
    expect(reader.removed).toEqual(['stop'])
    expect(plain.removed).toEqual([])
  })
})

describe('degraded shells', () => {
  test('full storage at pin → keys null, frame opens online, saved null, withdraw works', async () => {
    await answer([APP])
    localStorage.removeItem('econumo-app-stop:a1')
    localStorage.removeItem('econumo-app-repair:a1')
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    const m = await mount()
    expect(m.pin.keys).toBeNull()
    expect(await init(m)).toBeNull()
    expect(await code(m, 'X')).toBe('posted')
    expect(m.frame.canSave()).toBe(false)
    setItem.mockRestore()
    expect(m.frame.canWithdraw()).not.toBe('no')
    await m.frame.withdraw()
  })

  test('with the shell\'s hashing failing (crypto.subtle present for the client\'s PKCE), without Web Locks and with full storage: a normal and a preinstalled app sign in online, saved null, no list refetch loop', async () => {
    removeLocks()
    resetSessionHashForTests()
    vi.spyOn(crypto.subtle, 'digest').mockRejectedValue(new Error('no hashing here'))
    setToken(`${token}-nohash`, 'u1')
    token = `${token}-nohash`
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation((k: string) => {
      if (k.startsWith('econumo-app-')) {
        throw new DOMException('full', 'QuotaExceededError')
      }
    })
    const other = { ...EMPTY, id: 'b2', origin: 'https://other.example.test' }
    await answer([APP, other])
    const sent = vi.mocked(getAppList).mock.calls.length
    const m = await mount()
    expect(m.pin.sessionHash).toBeNull()
    expect(m.pin.keys).toBeNull()
    expect(await init(m)).toBeNull()
    expect(await code(m, 'X')).toBe('posted')
    const pin = await pinFrame(other, { frameId: 'pre', token, userId: 'u1', issuer: appsIssuer(), client }, { epoch: authorityEpoch('b2'), stillValid: () => true })
    expect(pin).not.toBe('stale')
    const pre = createSavedFrame(pin as FramePin, { mode: 'online', autoReopen: false, launcher: LAUNCHER, client })
    frames.push(pre)
    expect(await pre.deliver(lastAppliedAnswer(client))).toBeNull()
    expect(await pre.noteCode('Y', { deadline: Date.now() + 15_000, epoch: authorityEpoch('b2'), stillValid: () => true })).toBe('post')
    expect(pre.codeStillValid('Y')).toBe(true)
    await wait(200)
    expect(vi.mocked(getAppList).mock.calls.length).toBe(sent)
  })
})

async function readRecordRaw(): Promise<SavedRecord[]> {
  const db = await openRaw()
  const rows = await new Promise<SavedRecord[]>((resolve) => {
    const req = db.transaction('saved', 'readonly').objectStore('saved').getAll()
    req.onsuccess = () => resolve(req.result as SavedRecord[])
  })
  db.close()
  return rows
}

async function putRaw(r: SavedRecord): Promise<void> {
  const db = await openRaw()
  await new Promise<void>((resolve) => {
    const t = db.transaction('saved', 'readwrite')
    t.objectStore('saved').put(r)
    t.oncomplete = () => resolve()
  })
  db.close()
}

async function deleteAll(): Promise<void> {
  const db = await openRaw()
  await new Promise<void>((resolve) => {
    const t = db.transaction('saved', 'readwrite')
    t.objectStore('saved').clear()
    t.oncomplete = () => resolve()
  })
  db.close()
}

function openRaw(): Promise<IDBDatabase> {
  return new Promise((resolve) => {
    const req = (globalThis.indexedDB as IDBFactory).open('econumo-apps', 1)
    req.onupgradeneeded = () => req.result.createObjectStore('saved', { keyPath: ['userId', 'issuer', 'appId'] })
    req.onsuccess = () => resolve(req.result)
  })
}

// Another tab's transaction on the store that does not end until released.
async function holdStore(): Promise<() => void> {
  const db = await openRaw()
  const t = db.transaction('saved', 'readwrite')
  let held = true
  const spin = () => {
    if (held) {
      t.objectStore('saved').get(['none', 'none', 'none']).onsuccess = spin
    }
  }
  spin()
  return () => {
    held = false
    t.oncomplete = () => db.close()
  }
}

describe('launcherStopId: the stop key a launcher text is bound to', () => {
  test('after the frame\'s own withdrawal: the new key id', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await code(m, 'X')
    const before = readStop('a1')!.id
    await m.frame.withdraw()
    await wait(10)
    const after = readStop('a1')
    expect(after).not.toBeNull()
    expect(after!.id).not.toBe(before)
    expect(m.frame.launcherStopId()).toBe(after!.id)
  })

  test('after its first code materialized the approval: the new key id', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    expect(await code(m, 'Y')).toBe('posted')
    expect(m.frame.launcherStopId()).toBe(readStop('a1')!.id)
    expect(m.frame.launcherStopId()).not.toBe(m.pin.keys!.stop.id)
  })

  test('a key another writer materialized: the pin\'s own id, so the text stays hidden', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    const stop = readStop('a1')!
    await writeAuthority('a1', stop, { ...stop, approval: 'Y' }, { token, epoch: authorityEpoch('a1') })
    expect(await code(m, 'Y')).toBe('posted')
    expect(m.frame.launcherStopId()).toBe(m.pin.keys!.stop.id)
  })

  test('its own materialization with the first code refused after it: the retry still knows the key', async () => {
    await answer([EMPTY])
    const m = await mount(EMPTY)
    await init(m)
    expect(await m.frame.noteCode('Y', attempt())).toBe('post')
    // the controller never posted it (codeStillValid failed): the next code meets the key as it is
    expect(await code(m, 'Y')).toBe('posted')
    expect(m.frame.launcherStopId()).toBe(readStop('a1')!.id)
  })

  test('a key of another grant: the pin\'s own id, so the text stays hidden', async () => {
    await answer([APP])
    const m = await mount()
    await init(m)
    await code(m, 'X')
    localStorage.setItem('econumo-app-stop:a1', JSON.stringify({ ...readStop('a1')!, id: 'other', granted: [] }))
    expect(m.frame.launcherStopId()).toBe(m.pin.keys!.stop.id)
  })
})

describe('initCheck: keys moved while init was built', () => {
  const pinKeys = () => {
    const stop = readStop('a1')
    const repair = readRepair('a1')
    if (stop === null || repair === null) {
      throw new Error('no keys')
    }
    return { stop, repair }
  }

  async function seedKeys(): Promise<void> {
    const made = await ensureAppKeys('a1', authorityOf(entryOf(APP)), { token, epoch: authorityEpoch('a1') })
    if (typeof made === 'string') {
      throw new Error(made)
    }
  }

  test.each([
    ['online, the stop key moved', false, 'stop', 'saved-null'],
    ['online, the repair key moved', false, 'repair', 'saved-null'],
    ['offline, the stop key moved', true, 'stop', 'abort'],
    ['offline, the repair key moved (a suspect mark)', true, 'repair', 'abort'],
    ['offline, nothing moved', true, 'none', 'ok'],
  ] as const)('%s', async (_name, offline, move, expected) => {
    await seedKeys()
    const keys = pinKeys()
    if (move === 'stop') {
      removeStop('a1')
    } else if (move === 'repair') {
      moveRepair('a1')
    }
    expect(initCheck({ appId: 'a1', offline, delivering: true, keys })).toBe(expected)
  })

  test('nothing delivered: ok whatever moved', async () => {
    await seedKeys()
    const keys = pinKeys()
    removeStop('a1')
    expect(initCheck({ appId: 'a1', offline: true, delivering: false, keys })).toBe('ok')
  })
})
