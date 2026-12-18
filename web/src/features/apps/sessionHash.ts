import { getToken, onSignedIn, TOKEN_KEY } from '@/lib/storage'
import { turnSavedStoreOff } from './appKeys'

// Without crypto.subtle (an insecure context) the tab has no session hash, so nothing can be
// saved or delivered from the store; opening online does not need it.
export async function hashToken(token: string): Promise<string | null> {
  const subtle = globalThis.crypto?.subtle
  if (!subtle) {
    turnSavedStoreOff()
    return null
  }
  try {
    const digest = await subtle.digest('SHA-256', new TextEncoder().encode(token))
    return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, '0')).join('')
  } catch {
    turnSavedStoreOff()
    return null
  }
}

let known: { token: string; hash: string } | null = null
let announced: string | null = null
const listeners = new Set<(hash: string) => void>()

export function sessionHashNow(): string | null {
  const token = getToken()
  return known !== null && token !== null && known.token === token ? known.hash : null
}

export async function ensureSessionHash(): Promise<string | null> {
  const token = getToken()
  if (token === null) {
    return null
  }
  if (known?.token === token) {
    return known.hash
  }
  const hash = await hashToken(token)
  // A digest that resolves after the token changed belongs to no session.
  if (hash === null || getToken() !== token) {
    return null
  }
  known = { token, hash }
  if (announced !== token) {
    announced = token
    for (const fn of [...listeners]) {
      try {
        fn(hash)
      } catch {
        // a listener's failure does not undo the hash
      }
    }
  }
  return hash
}

export function onNewSessionHash(fn: (hash: string) => void): () => void {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

function startHashing(): void {
  void ensureSessionHash()
}

onSignedIn(startHashing)
if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key === TOKEN_KEY || e.key === null) {
      startHashing()
    }
  })
}
startHashing()

export function resetSessionHashForTests(): void {
  known = null
  announced = null
  listeners.clear()
}
