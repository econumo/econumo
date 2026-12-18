import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { getToken, setToken } from '@/lib/storage'
import { retireSession } from '@/lib/retiredSession'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import {
  accessOf,
  authorityEpoch,
  authorityOf,
  authorityTick,
  beginDeletionPending,
  onDeletionRefused,
  bumpAuthorityEpoch,
  bumpIssuerEpoch,
  classify,
  ensureAppKeys,
  exemptFrame,
  grantOf,
  invalidateWriters,
  materializeStop,
  moveAllRepairKeys,
  moveRepair,
  onAppKeysChanged,
  onEpochMove,
  pendingAuthority,
  readRepair,
  readStop,
  removeStop,
  removeStopsWhere,
  resetAppKeysForTests,
  savedStoreOff,
  setTrustedAuthority,
  trustedAuthority,
  turnSavedStoreOff,
  withdrawStop,
  writeAuthority,
  type AuthorityFields,
  type StopValue,
  type WriteOpts,
  type WriteResult,
} from './appKeys'
import { LOCK_DECISION_MS } from './webLocks'

const APP = 'app-1'
const STOP = `econumo-app-stop:${APP}`
const REPAIR = `econumo-app-repair:${APP}`
const LOCK = `econumo-app-authority:${APP}`

function fields(over: Partial<AuthorityFields> = {}): AuthorityFields {
  return {
    approval: 'ap-1',
    origin: 'https://app.test',
    permissions: ['read'],
    granted: [],
    offline: true,
    allowed: true,
    revoked: false,
    ...over,
  }
}

function opts(over: Partial<WriteOpts> = {}, appId = APP): WriteOpts {
  return { token: getToken()!, epoch: authorityEpoch(appId), ...over }
}

function putStop(value: StopValue, appId = APP): void {
  localStorage.setItem(`econumo-app-stop:${appId}`, JSON.stringify(value))
}

async function flush(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0)
}

function track<T>(p: Promise<T>) {
  const state: { done: boolean; value?: T } = { done: false }
  void p.then((v) => {
    state.done = true
    state.value = v
  })
  return state
}

let locks: ReturnType<typeof fakeLocks>

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  resetAppKeysForTests()
  locks = fakeLocks()
  installLocks(locks)
  setToken('eco_ses_one', 'user-1')
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
  removeLocks()
  localStorage.clear()
})

async function written(p: Promise<WriteResult>): Promise<StopValue> {
  const r = await p
  if (r.result !== 'written') {
    throw new Error(`expected written, got ${r.result}`)
  }
  return r.stop
}

describe('authority projections', () => {
  test('authorityOf sorts permissions; uninstalled, unapproved or not allowed → revoked; another granted set changes grantOf but not accessOf', () => {
    const entry = {
      origin: 'https://app.test',
      approval: 'ap-1',
      permissions: ['write', 'read', 'notifications'] as AuthorityFields['permissions'],
      granted: ['notifications', 'ai'] as AuthorityFields['granted'],
      offline: true,
      installed: true,
      approved: true,
      allowed: true,
    }
    const f = authorityOf(entry)
    expect(f).toEqual({
      approval: 'ap-1',
      origin: 'https://app.test',
      permissions: ['notifications', 'read', 'write'],
      granted: ['ai', 'notifications'],
      offline: true,
      allowed: true,
      revoked: false,
    })
    expect(authorityOf({ ...entry, installed: false }).revoked).toBe(true)
    expect(authorityOf({ ...entry, approved: false }).revoked).toBe(true)
    const notAllowed = authorityOf({ ...entry, allowed: false })
    expect(notAllowed.revoked).toBe(true)
    expect(notAllowed.allowed).toBe(false)

    const other = authorityOf({ ...entry, granted: ['notifications'] })
    expect(grantOf(other)).not.toBe(grantOf(f))
    expect(accessOf(other)).toBe(accessOf(f))
    expect(accessOf(authorityOf({ ...entry, approval: 'ap-2' }))).not.toBe(accessOf(f))
    expect(accessOf(notAllowed)).not.toBe(accessOf(f))
    expect(grantOf(authorityOf({ ...entry, permissions: ['read', 'notifications', 'write'] }))).toBe(grantOf(f))
  })

  test('classify: after a restart (fields from the stored key only) a dropped notifications grant under the same approval is a loss, an added one a gain, an equal one same', async () => {
    const stored = await written(writeAuthority(APP, 'absent', fields({ permissions: ['notifications', 'read'], granted: ['notifications'] }), opts()))
    resetAppKeysForTests()
    const key = readStop(APP)!
    expect(key).toEqual(stored)
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: [] }))).toBe('loss')
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: ['notifications'] }))).toBe('same')
    expect(classify(key, fields({ permissions: ['ai', 'notifications', 'read'], granted: ['ai', 'notifications'] }))).toBe('gain')
    expect(classify(key, fields({ permissions: ['read'], granted: [] }))).toBe('loss')
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: ['notifications'], approval: 'ap-2' }))).toBe('loss')
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: ['notifications'], origin: 'https://other.test' }))).toBe('loss')
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: ['notifications'], offline: false }))).toBe('loss')
    expect(classify(key, fields({ permissions: ['notifications', 'read'], granted: ['notifications'], revoked: true }))).toBe('loss')
    expect(classify(fields({ offline: false }), fields())).toBe('gain')
  })
})

describe('reading and removing', () => {
  test('unreadable JSON reads as null', () => {
    localStorage.setItem(STOP, '{not json')
    expect(readStop(APP)).toBeNull()
    localStorage.setItem(STOP, JSON.stringify({ id: 'x', approval: 'ap-1' }))
    expect(readStop(APP)).toBeNull()
    localStorage.setItem(STOP, JSON.stringify({ ...fields(), id: 'x', permissions: 'read' }))
    expect(readStop(APP)).toBeNull()
    localStorage.setItem(REPAIR, '')
    expect(readRepair(APP)).toBeNull()
    localStorage.setItem(REPAIR, 'r-1')
    expect(readRepair(APP)).toBe('r-1')
  })

  test('removeStop is synchronous and needs no lock', () => {
    removeLocks()
    putStop({ ...fields(), id: 's-1' })
    removeStop(APP)
    expect(readStop(APP)).toBeNull()
  })

  test('removeStopsWhere removes only the keys it names', () => {
    putStop({ ...fields(), id: 's-1' }, 'a')
    putStop({ ...fields({ origin: 'https://b.test' }), id: 's-2' }, 'b')
    removeStopsWhere((appId, v) => appId === 'a' || v.origin === 'https://nowhere.test')
    expect(readStop('a')).toBeNull()
    expect(readStop('b')).not.toBeNull()
  })
})

describe('writing the stop key', () => {
  test('writeAuthority replaces only the value it names', async () => {
    const v1 = await written(writeAuthority(APP, 'absent', fields(), opts()))
    expect(readStop(APP)).toEqual(v1)
    expect(await writeAuthority(APP, 'absent', fields(), opts())).toEqual({ result: 'changed' })
    const v2 = await written(writeAuthority(APP, v1, fields({ granted: ['notifications'] }), opts()))
    expect(await writeAuthority(APP, v1, fields(), opts())).toEqual({ result: 'changed' })
    expect(readStop(APP)).toEqual(v2)

    const release = locks.hold(LOCK)
    const late = track(writeAuthority(APP, v2, fields(), opts()))
    await vi.advanceTimersByTimeAsync(LOCK_DECISION_MS)
    expect(late.value).toEqual({ result: 'unavailable' })
    expect(savedStoreOff()).toBe(true)
    release()
    await flush()
    expect(readStop(APP)).toEqual(v2)
  })

  test('a new id on every write', async () => {
    const v1 = await written(writeAuthority(APP, 'absent', fields(), opts()))
    const v2 = await written(writeAuthority(APP, v1, fields(), opts()))
    expect(v2.id).not.toBe(v1.id)
    expect(grantOf(v2)).toBe(grantOf(v1))
  })

  test('a revoked authority is never written', async () => {
    expect(await writeAuthority(APP, 'absent', fields({ revoked: true }), opts())).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
  })

  test('check false inside the lock → \'changed\'', async () => {
    let checked = false
    const check = vi.fn(() => {
      checked = locks.held.has(LOCK)
      return false
    })
    expect(await writeAuthority(APP, 'absent', fields(), opts({ check }))).toEqual({ result: 'changed' })
    expect(checked).toBe(true)
    expect(readStop(APP)).toBeNull()
    // The replaces comparison comes first: a mismatch never asks.
    putStop({ ...fields(), id: 's-1' })
    check.mockClear()
    expect(await writeAuthority(APP, 'absent', fields(), opts({ check }))).toEqual({ result: 'changed' })
    expect(check).not.toHaveBeenCalled()
  })

  test('a write whose origin token is not getToken() at call time writes nothing', async () => {
    const stale = opts()
    setToken('eco_ses_two', 'user-1')
    expect(await writeAuthority(APP, 'absent', fields(), stale)).toEqual({ result: 'changed' })
    expect(pendingAuthority(APP)).toEqual([])
    expect(locks.requested).toEqual([])
    expect(readStop(APP)).toBeNull()
    expect(savedStoreOff()).toBe(false)
  })

  test('retirement while writeAuthority, materializeStop or withdrawStop waits for the lock → nothing written, also after a new sign-in', async () => {
    putStop({ ...fields(), id: 's-0' }, 'withdrawn')
    putStop({ ...fields({ approval: '' }), id: 's-1' }, 'materialized')
    const release = [locks.hold(LOCK), locks.hold('econumo-app-authority:materialized'), locks.hold('econumo-app-authority:withdrawn')]
    const a = track(writeAuthority(APP, 'absent', fields(), opts()))
    const m = track(materializeStop('materialized', 'ap-1', fields({ approval: '' }), opts({}, 'materialized')))
    const w = track(withdrawStop('withdrawn', 'frame-1', opts({}, 'withdrawn')))
    expect(readStop('withdrawn')).toBeNull()

    retireSession()
    setToken('eco_ses_two', 'user-2')
    // The next session's own key, with the fields the old materialization expected.
    putStop({ ...fields({ approval: '' }), id: 's-2' }, 'materialized')
    release.forEach((r) => r())
    await flush()

    expect(a.value).toEqual({ result: 'changed' })
    expect(m.value).toEqual({ result: 'changed' })
    expect(w.value).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
    expect(readStop('materialized')?.id).toBe('s-2')
    expect(readStop('withdrawn')).toBeNull()
    expect(savedStoreOff()).toBe(false)
  })

  test('every writer refuses while deletion is pending for its token', async () => {
    putStop({ ...fields({ approval: '' }), id: 's-1' }, 'materialized')
    putStop({ ...fields(), id: 's-2' }, 'withdrawn')
    const end = beginDeletionPending(getToken()!)
    expect(await writeAuthority(APP, 'absent', fields(), opts())).toEqual({ result: 'changed' })
    expect(await materializeStop('materialized', 'ap-1', fields({ approval: '' }), opts({}, 'materialized'))).toEqual({ result: 'changed' })
    expect(await withdrawStop('withdrawn', 'frame-1', opts({}, 'withdrawn'))).toEqual({ result: 'changed' })
    expect(await ensureAppKeys(APP, fields(), opts())).toBe('stale')
    expect(readStop(APP)).toBeNull()
    expect(readRepair(APP)).toBeNull()
    expect(readStop('materialized')?.approval).toBe('')
    expect(locks.requested).toEqual([])
    end()

    // A deletion that starts while a write waits for its lock refuses it too.
    const release = locks.hold(LOCK)
    const late = track(writeAuthority(APP, 'absent', fields(), opts()))
    const endLate = beginDeletionPending(getToken()!)
    release()
    await flush()
    expect(late.value).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
    endLate()
  })

  test('a deletion that ends unscheduled is reported once, after its last overlapping attempt', () => {
    const seen: string[] = []
    const off = onDeletionRefused((token) => seen.push(token))
    const token = getToken()!
    const first = beginDeletionPending(token)
    const second = beginDeletionPending(token)
    first(false)
    expect(seen).toEqual([])
    second(false)
    second(false)
    expect(seen).toEqual([token])
    beginDeletionPending(token)(true)
    expect(seen).toEqual([token])
    off()
  })

  test('a throwing setItem removes the key and turns the store off', async () => {
    const v1 = await written(writeAuthority(APP, 'absent', fields(), opts()))
    const real = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (key.startsWith('econumo-app-')) {
        throw new DOMException('full', 'QuotaExceededError')
      }
      real.call(this, key, value)
    })
    expect(await writeAuthority(APP, v1, fields({ granted: ['notifications'] }), opts())).toEqual({ result: 'unavailable' })
    expect(readStop(APP)).toBeNull()
    expect(savedStoreOff()).toBe(true)
  })

  test('a throwing setItem in ensureAppKeys removes the key and turns the store off', async () => {
    const real = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (key.startsWith('econumo-app-')) {
        throw new DOMException('full', 'QuotaExceededError')
      }
      real.call(this, key, value)
    })
    expect(await ensureAppKeys(APP, fields(), opts())).toBe('unavailable')
    expect(readStop(APP)).toBeNull()
    expect(readRepair(APP)).toBeNull()
    expect(savedStoreOff()).toBe(true)
  })

  test('a store already off writes nothing', async () => {
    turnSavedStoreOff()
    expect(await writeAuthority(APP, 'absent', fields(), opts())).toEqual({ result: 'unavailable' })
    expect(await ensureAppKeys(APP, fields(), opts())).toBe('unavailable')
    expect(readStop(APP)).toBeNull()
  })
})

describe('materializeStop', () => {
  test('materializeStop moves \'\' only with every other field as expected', async () => {
    putStop({ ...fields({ approval: '' }), id: 's-1' })
    expect(await materializeStop(APP, '', fields({ approval: '' }), opts())).toEqual({ result: 'changed' })
    expect(await materializeStop(APP, 'ap-1', fields({ approval: '', granted: ['notifications'] }), opts())).toEqual({ result: 'changed' })
    expect(await materializeStop(APP, 'ap-1', fields({ approval: '', origin: 'https://other.test' }), opts())).toEqual({ result: 'changed' })
    expect(readStop(APP)?.id).toBe('s-1')

    const moved = await written(materializeStop(APP, 'ap-1', fields({ approval: '' }), opts()))
    expect(moved).toEqual({ ...fields({ approval: 'ap-1' }), id: moved.id })
    expect(moved.id).not.toBe('s-1')
    // Another tab already wrote the approval: nothing moves.
    expect(await materializeStop(APP, 'ap-1', fields({ approval: '' }), opts())).toEqual({ result: 'changed' })
    expect(readStop(APP)).toEqual(moved)
  })
})

describe('withdrawStop', () => {
  test('withdrawStop: listeners fired by the removal already see exemptFrame(appId) === frameId; another write first → key left absent, exemption ends with that write', async () => {
    const v1 = await written(writeAuthority(APP, 'absent', fields(), opts()))
    const seen: (string | null)[] = []
    const off = onAppKeysChanged((appId, kind) => {
      if (appId === APP && kind === 'stop') {
        seen.push(readStop(APP) === null ? exemptFrame(APP) : `present:${exemptFrame(APP)}`)
      }
    })
    const r = await withdrawStop(APP, 'frame-1', opts())
    off()
    expect(seen[0]).toBe('frame-1')
    if (r.result !== 'written') {
      throw new Error(r.result)
    }
    expect(r.stop).toEqual({ ...v1, id: r.stop.id })
    expect(r.stop.id).not.toBe(v1.id)
    expect(readStop(APP)).toEqual(r.stop)
    expect(exemptFrame(APP)).toBe('frame-1')

    // Another tab writes while the replacement waits for the lock: that write ends the exemption.
    const release = locks.hold(LOCK)
    const w = track(withdrawStop(APP, 'frame-2', opts()))
    expect(readStop(APP)).toBeNull()
    expect(exemptFrame(APP)).toBe('frame-2')
    putStop({ ...fields(), id: 'other-tab' })
    expect(exemptFrame(APP)).toBeNull()
    release()
    await flush()
    expect(w.value).toEqual({ result: 'changed' })
    expect(readStop(APP)?.id).toBe('other-tab')
    expect(exemptFrame(APP)).toBeNull()
  })

  test('withdrawStop: a writer naming the removed value writes nothing, and a second withdrawal while the first waits finds the key absent', async () => {
    const v1 = await written(writeAuthority(APP, 'absent', fields(), opts()))
    const release = locks.hold(LOCK)
    const first = track(writeAuthority(APP, v1, fields({ granted: ['notifications'] }), opts()))
    const w = track(withdrawStop(APP, 'frame-1', opts()))
    expect(exemptFrame(APP)).toBe('frame-1')
    release()
    await flush()
    // The earlier writer named the removed value: it writes nothing, and the replacement then restores the authority.
    expect(first.value).toEqual({ result: 'changed' })
    expect(w.value?.result).toBe('written')
    expect(exemptFrame(APP)).toBe('frame-1')

    // A second frame withdrawing while the first replacement waits finds the key absent: it writes nothing.
    const release2 = locks.hold(LOCK)
    const w2 = track(withdrawStop(APP, 'frame-2', opts()))
    const w3 = track(withdrawStop(APP, 'frame-3', opts()))
    expect(exemptFrame(APP)).toBe('frame-2')
    release2()
    await flush()
    expect(w2.value?.result).toBe('written')
    expect(w3.value).toEqual({ result: 'changed' })
    expect(exemptFrame(APP)).toBe('frame-2')
  })

  test('withdrawStop with the key already absent writes nothing', async () => {
    const seen = vi.fn()
    onAppKeysChanged(seen)
    expect(await withdrawStop(APP, 'frame-1', opts())).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
    expect(exemptFrame(APP)).toBeNull()
    expect(locks.requested).toEqual([])
  })

  test('an epoch move during a withdrawal ends the frame\'s exemption', async () => {
    await written(writeAuthority(APP, 'absent', fields(), opts()))
    const moves = vi.fn()
    onEpochMove(moves)
    const release = locks.hold(LOCK)
    const w = track(withdrawStop(APP, 'frame-1', opts()))
    expect(exemptFrame(APP)).toBe('frame-1')
    bumpAuthorityEpoch(APP)
    expect(moves).toHaveBeenCalledWith(APP)
    expect(exemptFrame(APP)).toBeNull()
    release()
    await flush()
    expect(w.value).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
    expect(exemptFrame(APP)).toBeNull()
  })
})

describe('epochs and waiting writers', () => {
  test('authorityTick is monotonic and an epoch move takes a tick', () => {
    const a = authorityTick()
    const b = authorityTick()
    expect(b).toBeGreaterThan(a)
    // The sign-in in beforeEach already moved the issuer epoch.
    const base = authorityEpoch(APP)
    expect(base).toBeLessThan(a)
    const moved = bumpAuthorityEpoch(APP)
    expect(moved).toBeGreaterThan(b)
    expect(authorityEpoch(APP)).toBe(moved)
    expect(authorityEpoch('other')).toBe(base)
    const issuer = bumpIssuerEpoch()
    expect(authorityEpoch(APP)).toBe(issuer)
    expect(authorityEpoch('other')).toBe(issuer)
  })

  test('a write whose epoch moved while it waited for the lock writes nothing', async () => {
    putStop({ ...fields({ approval: '' }), id: 's-1' }, 'materialized')
    putStop({ ...fields(), id: 's-2' }, 'withdrawn')
    const names = [LOCK, 'econumo-app-authority:materialized', 'econumo-app-authority:withdrawn', 'econumo-app-authority:ensured']
    const release = names.map((n) => locks.hold(n))
    const a = track(writeAuthority(APP, 'absent', fields(), opts()))
    const m = track(materializeStop('materialized', 'ap-1', fields({ approval: '' }), opts({}, 'materialized')))
    const w = track(withdrawStop('withdrawn', 'frame-1', opts({}, 'withdrawn')))
    const e = track(ensureAppKeys('ensured', fields(), opts({}, 'ensured')))
    for (const appId of [APP, 'materialized', 'withdrawn', 'ensured']) {
      bumpAuthorityEpoch(appId)
    }
    release.forEach((r) => r())
    await flush()
    expect(a.value).toEqual({ result: 'changed' })
    expect(m.value).toEqual({ result: 'changed' })
    expect(w.value).toEqual({ result: 'changed' })
    expect(e.value).toBe('stale')
    expect(readStop(APP)).toBeNull()
    expect(readStop('materialized')?.id).toBe('s-1')
    expect(readStop('withdrawn')).toBeNull()
    expect(readStop('ensured')).toBeNull()
    expect(readRepair('ensured')).toBeNull()
  })

  test('bumpIssuerEpoch fences a write for an app that had no key', async () => {
    const moves = vi.fn()
    onEpochMove(moves)
    const release = locks.hold('econumo-app-authority:unknown')
    const w = track(writeAuthority('unknown', 'absent', fields(), opts({}, 'unknown')))
    bumpIssuerEpoch()
    expect(moves).toHaveBeenCalledWith(null)
    release()
    await flush()
    expect(w.value).toEqual({ result: 'changed' })
    expect(readStop('unknown')).toBeNull()
  })

  test('bumpIssuerEpoch notifies once with null, also when this tab knows no app', () => {
    const moves = vi.fn()
    onEpochMove(moves)
    bumpIssuerEpoch()
    expect(moves.mock.calls).toEqual([[null]])
  })

  test('pendingAuthority lists the waiting write\'s fields from the call until the lock callback ends', async () => {
    const f = fields({ granted: ['notifications'] })
    const release = locks.hold(LOCK)
    const insideListener: AuthorityFields[][] = []
    onAppKeysChanged((appId) => {
      if (appId === APP) {
        insideListener.push([...pendingAuthority(APP)])
      }
    })
    const w = track(writeAuthority(APP, 'absent', f, opts()))
    expect(pendingAuthority(APP)).toEqual([f])
    expect(pendingAuthority('other')).toEqual([])
    release()
    await flush()
    expect(w.value?.result).toBe('written')
    expect(insideListener).toEqual([[f]])
    expect(pendingAuthority(APP)).toEqual([])
  })

  test('a timed-out writer leaves pendingAuthority', async () => {
    const release = locks.hold(LOCK)
    void writeAuthority(APP, 'absent', fields(), opts())
    expect(pendingAuthority(APP)).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(LOCK_DECISION_MS)
    expect(pendingAuthority(APP)).toEqual([])
    release()
    await flush()
  })

  test('an invalidated writer leaves pendingAuthority before its lock callback runs', async () => {
    const release = locks.hold(LOCK)
    const keep = track(writeAuthority(APP, 'absent', fields({ approval: 'ap-2' }), opts()))
    const drop = track(writeAuthority(APP, 'absent', fields(), opts()))
    expect(invalidateWriters(APP, (f) => f.approval === 'ap-3')).toBe(false)
    expect(invalidateWriters(APP, (f) => f.approval === 'ap-1')).toBe(true)
    expect(pendingAuthority(APP)).toEqual([fields({ approval: 'ap-2' })])
    release()
    await flush()
    expect(drop.value).toEqual({ result: 'changed' })
    expect(keep.value?.result).toBe('written')
    expect(readStop(APP)?.approval).toBe('ap-2')
  })
})

describe('ensureAppKeys', () => {
  test('creates both keys once and returns the current ones after', async () => {
    const first = await ensureAppKeys(APP, fields(), opts())
    if (typeof first === 'string') {
      throw new Error(first)
    }
    expect(first.stop).toEqual({ ...fields(), id: first.stop.id })
    expect(readStop(APP)).toEqual(first.stop)
    expect(readRepair(APP)).toBe(first.repair)
    expect(await ensureAppKeys(APP, fields(), opts())).toEqual(first)
  })

  test('ensureAppKeys with a stale answer or a superseded mount attempt writes nothing', async () => {
    expect(await ensureAppKeys(APP, fields(), opts({ check: () => false }))).toBe('stale')
    expect(readStop(APP)).toBeNull()
    expect(readRepair(APP)).toBeNull()
    expect(savedStoreOff()).toBe(false)
  })

  test('ensureAppKeys after a retirement or a concurrent key move → \'stale\', nothing written', async () => {
    const release = locks.hold(LOCK)
    const e = track(ensureAppKeys(APP, fields(), opts()))
    retireSession()
    setToken('eco_ses_two', 'user-1')
    release()
    await flush()
    expect(e.value).toBe('stale')
    expect(readStop(APP)).toBeNull()
    expect(readRepair(APP)).toBeNull()

    putStop({ ...fields({ granted: ['notifications'] }), id: 's-1' })
    expect(await ensureAppKeys(APP, fields(), opts())).toBe('stale')
    expect(readStop(APP)?.id).toBe('s-1')
    expect(readRepair(APP)).toBeNull()
    expect(savedStoreOff()).toBe(false)
  })

  test('no Web Locks: ensureAppKeys → \'unavailable\', store off, removeStop still works', async () => {
    putStop({ ...fields(), id: 's-1' })
    removeLocks()
    expect(await ensureAppKeys(APP, fields(), opts())).toBe('unavailable')
    expect(savedStoreOff()).toBe(true)
    removeStop(APP)
    expect(readStop(APP)).toBeNull()
  })
})

describe('repair keys', () => {
  test('moveRepair writes a new value; moveAllRepairKeys moves every present key', () => {
    localStorage.setItem(REPAIR, 'r-1')
    localStorage.setItem('econumo-app-repair:b', 'r-2')
    expect(moveRepair(APP)).toBe(true)
    const moved = readRepair(APP)
    expect(moved).not.toBe('r-1')
    expect(moved).toBeTruthy()
    moveAllRepairKeys()
    expect(readRepair(APP)).not.toBe(moved)
    expect(readRepair('b')).not.toBe('r-2')
    expect(readRepair('c')).toBeNull()
  })
})

describe('change notifications', () => {
  test('onAppKeysChanged fires for this tab\'s writes and for storage events of both prefixes', async () => {
    const seen: [string | null, string][] = []
    const off = onAppKeysChanged((appId, kind) => seen.push([appId, kind]))
    await written(writeAuthority(APP, 'absent', fields(), opts()))
    moveRepair(APP)
    removeStop(APP)
    window.dispatchEvent(new StorageEvent('storage', { key: 'econumo-app-stop:b', newValue: null }))
    window.dispatchEvent(new StorageEvent('storage', { key: 'econumo-app-repair:c', newValue: 'x' }))
    window.dispatchEvent(new StorageEvent('storage', { key: 'token', newValue: 'x' }))
    window.dispatchEvent(new StorageEvent('storage', { key: null }))
    expect(seen).toEqual([
      [APP, 'stop'],
      [APP, 'repair'],
      [APP, 'stop'],
      ['b', 'stop'],
      ['c', 'repair'],
      [null, 'stop'],
      [null, 'repair'],
    ])
    off()
    removeStop(APP)
    moveRepair(APP)
    expect(seen).toHaveLength(7)
  })

  test('a throwing listener does not stop the write or the others', async () => {
    const second = vi.fn()
    onAppKeysChanged(() => {
      throw new Error('boom')
    })
    onAppKeysChanged(second)
    await written(writeAuthority(APP, 'absent', fields(), opts()))
    expect(second).toHaveBeenCalled()
  })
})

describe('trusted authority', () => {
  test('trusted authorities and exemptions end with the session: retirement, then another sign-in', async () => {
    await written(writeAuthority(APP, 'absent', fields(), opts()))
    const release = locks.hold(LOCK)
    const w = track(withdrawStop(APP, 'frame-1', opts()))
    setTrustedAuthority('other', fields())
    expect(exemptFrame(APP)).toBe('frame-1')
    const moves = vi.fn()
    onEpochMove(moves)
    const before = authorityEpoch(APP)

    retireSession()
    expect(trustedAuthority('other')).toBeNull()
    expect(exemptFrame(APP)).toBeNull()
    expect(authorityEpoch(APP)).toBeGreaterThan(before)
    expect(moves).toHaveBeenCalledWith(null)

    setToken('eco_ses_two', 'user-2')
    release()
    await flush()
    expect(w.value).toEqual({ result: 'changed' })
    expect(readStop(APP)).toBeNull()
    expect(exemptFrame(APP)).toBeNull()
  })

  test('a sign-in alone ends the previous session\'s trusted authorities and exemptions', async () => {
    const v = await written(writeAuthority(APP, 'absent', fields(), opts()))
    await withdrawStop(APP, 'frame-1', opts())
    expect(exemptFrame(APP)).toBe('frame-1')
    setTrustedAuthority(APP, fields())
    setToken('eco_ses_two', 'user-2')
    expect(trustedAuthority(APP)).toBeNull()
    expect(exemptFrame(APP)).toBeNull()
    expect(v.id).toBeTruthy()
  })

  test('kept per app in memory', () => {
    expect(trustedAuthority(APP)).toBeNull()
    setTrustedAuthority(APP, fields())
    expect(trustedAuthority(APP)).toEqual(fields())
    setTrustedAuthority(APP, null)
    expect(trustedAuthority(APP)).toBeNull()
  })
})
