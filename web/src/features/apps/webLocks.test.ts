import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { holdLockIfAvailable, LOCK_DECISION_MS, runUnderLock } from './webLocks'

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  removeLocks()
})

// A lock manager that calls back only when the test says so, as a busy browser might.
function slowLocks() {
  const pending: { cb: (lock: object | null) => unknown; resolve: (v: unknown) => void }[] = []
  return {
    pending,
    request(_name: string, a: unknown, b?: unknown) {
      const cb = (typeof a === 'function' ? a : b) as (lock: object | null) => unknown
      return new Promise((resolve) => pending.push({ cb, resolve }))
    },
    async callBack(lock: object | null) {
      const p = pending.shift()!
      const result = await p.cb(lock)
      p.resolve(result)
      return result
    },
  }
}

describe('holdLockIfAvailable', () => {
  test('ifAvailable decides in the callback', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    const first = holdLockIfAvailable('econumo-app-save:a')
    await vi.advanceTimersByTimeAsync(0)
    const held = await first
    expect(held).not.toBeNull()
    expect(locks.requested[0]).toEqual({ name: 'econumo-app-save:a', ifAvailable: true })
    expect(locks.held.has('econumo-app-save:a')).toBe(true)

    const second = holdLockIfAvailable('econumo-app-save:a')
    await vi.advanceTimersByTimeAsync(0)
    expect(await second).toBeNull()

    held!.release()
    await vi.advanceTimersByTimeAsync(0)
    expect(locks.held.has('econumo-app-save:a')).toBe(false)
    const third = holdLockIfAvailable('econumo-app-save:a')
    await vi.advanceTimersByTimeAsync(0)
    expect(await third).not.toBeNull()
  })

  test('no callback in 1.5 s → null and a late grant is released', async () => {
    const locks = slowLocks()
    installLocks(locks)
    let result: unknown = 'pending'
    void holdLockIfAvailable('econumo-app-save:a').then((r) => {
      result = r
    })
    await vi.advanceTimersByTimeAsync(LOCK_DECISION_MS - 1)
    expect(result).toBe('pending')
    await vi.advanceTimersByTimeAsync(1)
    expect(result).toBeNull()
    // The callback's return settles at once, which is what lets the browser release the lock.
    await expect(locks.callBack({})).resolves.toBeUndefined()
  })

  test('rejection → null', async () => {
    installLocks(fakeLocks('reject'))
    expect(await holdLockIfAvailable('econumo-app-save:a')).toBeNull()
  })

  test('no navigator.locks → null', async () => {
    removeLocks()
    expect(await holdLockIfAvailable('econumo-app-save:a')).toBeNull()
  })
})

describe('runUnderLock', () => {
  test('runs the function inside the lock', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    let inside = false
    const p = runUnderLock('econumo-app-authority:a', () => {
      inside = locks.held.has('econumo-app-authority:a')
      return 7
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(await p).toEqual({ ran: true, value: 7 })
    expect(inside).toBe(true)
  })

  test('runUnderLock gives up after 1.5 s', async () => {
    const locks = fakeLocks()
    installLocks(locks)
    const release = locks.hold('econumo-app-authority:a')
    const fn = vi.fn(() => 1)
    let result: unknown = 'pending'
    void runUnderLock('econumo-app-authority:a', fn).then((r) => {
      result = r
    })
    await vi.advanceTimersByTimeAsync(LOCK_DECISION_MS - 1)
    expect(result).toBe('pending')
    await vi.advanceTimersByTimeAsync(1)
    expect(result).toEqual({ ran: false })
    release()
    await vi.advanceTimersByTimeAsync(0)
    expect(fn).not.toHaveBeenCalled()
  })

  test('a late callback does nothing', async () => {
    const locks = slowLocks()
    installLocks(locks)
    const fn = vi.fn(() => 1)
    const p = runUnderLock('econumo-app-authority:a', fn)
    await vi.advanceTimersByTimeAsync(LOCK_DECISION_MS)
    expect(await p).toEqual({ ran: false })
    await locks.callBack({})
    expect(fn).not.toHaveBeenCalled()
  })

  test('rejection or no navigator.locks → not run', async () => {
    installLocks(fakeLocks('reject'))
    expect(await runUnderLock('x', () => 1)).toEqual({ ran: false })
    removeLocks()
    expect(await runUnderLock('x', () => 1)).toEqual({ ran: false })
  })
})
