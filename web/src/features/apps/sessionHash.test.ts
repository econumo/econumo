import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { removeToken, setToken } from '@/lib/storage'
import { resetAppKeysForTests, savedStoreOff } from './appKeys'
import { ensureSessionHash, hashToken, onNewSessionHash, resetSessionHashForTests, sessionHashNow } from './sessionHash'

async function sha256Hex(text: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, '0')).join('')
}

beforeEach(() => {
  localStorage.clear()
  resetAppKeysForTests()
  resetSessionHashForTests()
})

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

describe('session hash', () => {
  test('hash is known only for the token it was computed for', async () => {
    expect(sessionHashNow()).toBeNull()
    setToken('eco_ses_one', 'u1')
    const one = await ensureSessionHash()
    expect(one).toBe(await sha256Hex('eco_ses_one'))
    expect(sessionHashNow()).toBe(one)

    localStorage.setItem('token', 'eco_ses_two')
    expect(sessionHashNow()).toBeNull()
    const two = await ensureSessionHash()
    expect(two).toBe(await sha256Hex('eco_ses_two'))
    expect(sessionHashNow()).toBe(two)

    removeToken()
    expect(sessionHashNow()).toBeNull()
    expect(await ensureSessionHash()).toBeNull()
  })

  test('a digest that resolves after the token changed is not the session hash', async () => {
    setToken('eco_ses_one', 'u1')
    const late = ensureSessionHash()
    localStorage.setItem('token', 'eco_ses_two')
    expect(await late).toBeNull()
    expect(sessionHashNow()).toBeNull()
  })

  test('onNewSessionHash fires once per token, also for a same-tab setToken (password and OAuth sign-in both go through setToken)', async () => {
    const seen: string[] = []
    onNewSessionHash((h) => seen.push(h))
    setToken('eco_ses_one', 'u1')
    await vi.waitFor(() => expect(seen).toHaveLength(1))
    expect(seen[0]).toBe(await sha256Hex('eco_ses_one'))
    await ensureSessionHash()
    setToken('eco_ses_one', 'u1')
    await ensureSessionHash()
    expect(seen).toHaveLength(1)

    setToken('eco_ses_two')
    await vi.waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1]).toBe(await sha256Hex('eco_ses_two'))
  })

  test('a token storage event from another tab starts hashing', async () => {
    const seen: string[] = []
    onNewSessionHash((h) => seen.push(h))
    localStorage.setItem('token', 'eco_ses_other')
    window.dispatchEvent(new StorageEvent('storage', { key: 'token', newValue: 'eco_ses_other' }))
    await vi.waitFor(() => expect(seen).toEqual([expect.any(String)]))
    expect(sessionHashNow()).toBe(seen[0])
  })

  test('hashToken without crypto.subtle → null, store off', async () => {
    const original = globalThis.crypto
    Object.defineProperty(globalThis, 'crypto', {
      value: { getRandomValues: original.getRandomValues.bind(original) },
      configurable: true,
      writable: true,
    })
    try {
      expect(savedStoreOff()).toBe(false)
      expect(await hashToken('eco_ses_one')).toBeNull()
      expect(savedStoreOff()).toBe(true)
    } finally {
      Object.defineProperty(globalThis, 'crypto', { value: original, configurable: true, writable: true })
    }
  })
})
