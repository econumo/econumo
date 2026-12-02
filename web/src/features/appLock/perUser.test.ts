import { act } from '@testing-library/react'
import { rememberSessionUser, removeToken, setToken } from '@/lib/storage'
import { activeConfig, readAttempts, recordFailedAttempt, writeConfig } from './config'
import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_CONFIG_KEY, APP_LOCK_FRESH_KEY, APP_LOCK_SEEN_KEY, appLockAttemptsKey, appLockConfigKey } from './keys'
import { migrateLegacyLock } from './legacy'
import { initAppLock, resetAppLockForTests, unlock, useLockStore } from './lockStore'
import { signIn, testConfig } from './testUtils'

const reload = vi.fn()

function locked(): boolean {
  return useLockStore.getState().locked
}

function reboot(): void {
  resetAppLockForTests({ reload })
  initAppLock()
}

function legacyConfig(userId?: string): string {
  const { userId: _ignored, ...rest } = testConfig()
  return JSON.stringify(userId === undefined ? rest : { ...rest, userId })
}

beforeEach(() => {
  vi.useFakeTimers({ now: 1_000_000 })
  localStorage.clear()
  sessionStorage.clear()
  reload.mockReset()
  resetAppLockForTests({ reload })
})

afterEach(() => {
  resetAppLockForTests()
  vi.useRealTimers()
})

describe('per-user keys', () => {
  it('stores the lock and its attempts under the user', () => {
    signIn('u1')
    writeConfig(testConfig())
    recordFailedAttempt()
    expect(localStorage.getItem(appLockConfigKey('u1'))).not.toBeNull()
    expect(JSON.parse(localStorage.getItem(appLockAttemptsKey('u1'))!).failedAttempts).toBe(1)
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(localStorage.getItem(APP_LOCK_ATTEMPTS_KEY)).toBeNull()
    expect(appLockConfigKey('u1')).toBe('econumo.appLock.u1')
    expect(appLockAttemptsKey('u1')).toBe('econumo.appLock.attempts.u1')
  })

  it('user A lock does not apply to user B', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    recordFailedAttempt()
    setToken('tok-b', 'b')
    expect(activeConfig()).toBeNull()
    expect(readAttempts().failedAttempts).toBe(0)
    reboot()
    expect(locked()).toBe(false)
    expect(localStorage.getItem(appLockConfigKey('a'))).not.toBeNull()
    expect(JSON.parse(localStorage.getItem(appLockAttemptsKey('a'))!).failedAttempts).toBe(1)
  })

  it('switching back to A shows A\'s lock', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    signIn('b')
    reboot()
    expect(locked()).toBe(false)
    signIn('a')
    reboot()
    expect(locked()).toBe(true)
    expect(activeConfig()?.userId).toBe('a')
  })

  it('an open that proves nothing locks the tab for a user with a lock and keeps the attempts', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    recordFailedAttempt()
    setToken('tok-b', 'b')
    reboot()
    expect(locked()).toBe(false)
    act(() => setToken('tok-a', 'a', { proven: false }))
    expect(locked()).toBe(true)
    expect(readAttempts().failedAttempts).toBe(1)
    expect(sessionStorage.getItem(APP_LOCK_FRESH_KEY)).toBeNull()
    reboot()
    expect(locked()).toBe(true)
    act(() => unlock())
    act(() => setToken('tok-b', 'b', { proven: false }))
    expect(locked()).toBe(false)
  })

  it('sign-out keeps the lock', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    removeToken()
    expect(activeConfig()).toBeNull()
    setToken('tok-a', 'a')
    expect(activeConfig()?.userId).toBe('a')
  })

  it('a sign-in marker or a seen record of another user does not skip the lock', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    setToken('tok-b', 'b')
    expect(JSON.parse(sessionStorage.getItem(APP_LOCK_FRESH_KEY)!).userId).toBe('b')
    signIn('a')
    reboot()
    expect(locked()).toBe(true)

    sessionStorage.setItem(APP_LOCK_SEEN_KEY, JSON.stringify({ userId: 'b', at: Date.now() }))
    reboot()
    expect(locked()).toBe(true)
    sessionStorage.setItem(APP_LOCK_SEEN_KEY, JSON.stringify({ userId: 'a', at: Date.now() }))
    reboot()
    expect(locked()).toBe(false)
  })

  it('a bare-number marker from before the update counts as none', () => {
    signIn('a')
    writeConfig(testConfig({ userId: 'a' }))
    sessionStorage.setItem(APP_LOCK_FRESH_KEY, String(Date.now()))
    sessionStorage.setItem(APP_LOCK_SEEN_KEY, String(Date.now()))
    reboot()
    expect(locked()).toBe(true)
  })
})

describe('legacy device lock', () => {
  it('legacy lock migrates to the signed-in user', () => {
    localStorage.setItem(APP_LOCK_CONFIG_KEY, legacyConfig('u1'))
    localStorage.setItem(APP_LOCK_ATTEMPTS_KEY, '{"failedAttempts":3,"lockedUntil":null}')
    signIn('u1')
    reboot()
    expect(locked()).toBe(true)
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(localStorage.getItem(APP_LOCK_ATTEMPTS_KEY)).toBeNull()
    expect(activeConfig()).toEqual(testConfig())
    expect(readAttempts().failedAttempts).toBe(3)
  })

  it('migrates at sign-in, a lock with no owner too', () => {
    localStorage.setItem(APP_LOCK_CONFIG_KEY, legacyConfig())
    setToken('tok', 'u1')
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(activeConfig()).toEqual(testConfig())
  })

  it('stays for its owner when another user signs in', () => {
    localStorage.setItem(APP_LOCK_CONFIG_KEY, legacyConfig('u1'))
    setToken('tok', 'u2')
    expect(activeConfig()).toBeNull()
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBe(legacyConfig('u1'))
    migrateLegacyLock('u2')
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBe(legacyConfig('u1'))
    setToken('tok', 'u1')
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(activeConfig()?.userId).toBe('u1')
  })

  it('legacy lock with no session user stays locked until the id is known', () => {
    localStorage.setItem(APP_LOCK_CONFIG_KEY, legacyConfig('u1'))
    localStorage.setItem(APP_LOCK_ATTEMPTS_KEY, '{"failedAttempts":2,"lockedUntil":null}')
    signIn(null)
    reboot()
    expect(locked()).toBe(true)
    expect(activeConfig()?.userId).toBe('u1')
    expect(readAttempts().failedAttempts).toBe(2)
    rememberSessionUser('u1')
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBeNull()
    expect(activeConfig()?.userId).toBe('u1')
    expect(readAttempts().failedAttempts).toBe(2)
    expect(locked()).toBe(true)
  })

  it('an unknown session fails closed against another user\'s legacy lock, which it never takes', () => {
    localStorage.setItem(APP_LOCK_CONFIG_KEY, legacyConfig('u2'))
    signIn(null)
    reboot()
    expect(locked()).toBe(true)
    rememberSessionUser('u1')
    expect(activeConfig()).toBeNull()
    expect(localStorage.getItem(APP_LOCK_CONFIG_KEY)).toBe(legacyConfig('u2'))
  })
})
