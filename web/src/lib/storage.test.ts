import { getSessionUserId, getToken, hasToken, rememberSessionUser, setSignInListener, setToken, removeToken, getItem, setItem } from './storage'

beforeEach(() => localStorage.clear())

describe('token storage', () => {
  it('round-trips the token through localStorage', () => {
    expect(hasToken()).toBe(false)
    setToken('abc')
    expect(getToken()).toBe('abc')
    expect(hasToken()).toBe(true)
    removeToken()
    expect(getToken()).toBeNull()
  })
})

describe('session user', () => {
  it('is stored with the token and removed with it', () => {
    setToken('abc', 'u1')
    expect(getSessionUserId()).toBe('u1')
    removeToken()
    expect(getSessionUserId()).toBeNull()
  })

  it('a token stored without a user forgets the previous session\'s user', () => {
    setToken('abc', 'u1')
    setToken('def')
    expect(getSessionUserId()).toBeNull()
  })

  it('is filled in for a session that has none, never replaced, never without a token', () => {
    rememberSessionUser('u1')
    expect(getSessionUserId()).toBeNull()
    setToken('abc')
    rememberSessionUser('u1')
    expect(getSessionUserId()).toBe('u1')
    rememberSessionUser('u2')
    expect(getSessionUserId()).toBe('u1')
  })
})

describe('JSON item storage', () => {
  it('serializes values and parses them back', () => {
    setItem('k', { a: 1 })
    expect(getItem('k')).toEqual({ a: 1 })
  })

  it('returns null for missing keys and unparseable values', () => {
    expect(getItem('missing')).toBeNull()
    localStorage.setItem('bad', '{oops')
    expect(getItem('bad')).toBeNull()
  })
})

describe('app lock at sign-in', () => {
  const lockConfig = (userId: string) => JSON.stringify({ v: 1, userId })

  beforeEach(() => {
    sessionStorage.clear()
    setSignInListener(null)
  })

  it('keeps every user\'s lock and resets only the signed-in user\'s attempts', () => {
    localStorage.setItem('econumo.appLock.u1', lockConfig('u1'))
    localStorage.setItem('econumo.appLock.attempts.u1', '{"failedAttempts":3,"lockedUntil":null}')
    localStorage.setItem('econumo.appLock.attempts.u2', '{"failedAttempts":2,"lockedUntil":null}')
    setToken('abc', 'u1')
    expect(localStorage.getItem('econumo.appLock.u1')).toBe(lockConfig('u1'))
    expect(localStorage.getItem('econumo.appLock.attempts.u1')).toBeNull()
    localStorage.setItem('econumo.appLock.attempts.u1', '{"failedAttempts":3,"lockedUntil":null}')
    setToken('def', 'u2')
    expect(localStorage.getItem('econumo.appLock.u1')).toBe(lockConfig('u1'))
    expect(localStorage.getItem('econumo.appLock.attempts.u1')).not.toBeNull()
    expect(localStorage.getItem('econumo.appLock.attempts.u2')).toBeNull()
  })

  it('keeps the device lock when the new session\'s user is unknown', () => {
    localStorage.setItem('econumo.appLock', lockConfig('u1'))
    setToken('abc')
    expect(localStorage.getItem('econumo.appLock')).toBe(lockConfig('u1'))
  })

  it('moves the device lock to its owner when the owner signs in or is recognised', () => {
    localStorage.setItem('econumo.appLock', lockConfig('u1'))
    setToken('abc', 'u2')
    expect(localStorage.getItem('econumo.appLock')).toBe(lockConfig('u1'))
    setToken('abc')
    rememberSessionUser('u1')
    expect(localStorage.getItem('econumo.appLock')).toBeNull()
    expect(localStorage.getItem('econumo.appLock.u1')).toBe(lockConfig('u1'))
  })

  it('marks the tab as freshly signed in and tells the lock', () => {
    const listener = vi.fn()
    setSignInListener(listener)
    setToken('abc', 'u1')
    expect(JSON.parse(sessionStorage.getItem('econumo.appLock.fresh')!)).toEqual({ userId: 'u1', at: expect.any(Number) })
    expect(listener).toHaveBeenCalledExactlyOnceWith(true)
  })
})
