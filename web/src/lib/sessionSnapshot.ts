import { useState, useSyncExternalStore } from 'react'
import { getSessionUserId, getToken } from '@/lib/storage'

export interface SessionSnapshot {
  token: string | null
  userId: string | null
}

let cached: SessionSnapshot = { token: null, userId: null }

function readSnapshot(): SessionSnapshot {
  const token = getToken()
  const userId = getSessionUserId()
  if (cached.token !== token || cached.userId !== userId) {
    cached = { token, userId }
  }
  return cached
}

function subscribe(onChange: () => void): () => void {
  const handler = (event: StorageEvent) => {
    if (event.storageArea !== null && event.storageArea !== localStorage) {
      return
    }
    if (event.key === null || event.key === 'token' || event.key === 'sessionUserId') {
      onChange()
    }
  }
  window.addEventListener('storage', handler)
  return () => window.removeEventListener('storage', handler)
}

export function useSessionSnapshot(): SessionSnapshot {
  return useSyncExternalStore(subscribe, readSnapshot)
}

// Sticky: once another tab signed in or out, this view keeps saying so until a
// reload, even if the session later comes back.
export function useSessionChangedSinceMount(): boolean {
  const [mounted] = useState(readSnapshot)
  const session = useSessionSnapshot()
  const [changed, setChanged] = useState(false)
  const differs = session.token !== mounted.token
    || (session.userId !== null && mounted.userId !== null && session.userId !== mounted.userId)
  if (differs && !changed) {
    setChanged(true)
  }
  return changed || differs
}

export class SessionChangedError extends Error {}

// A storage event of another tab that starts or ends a session here.
export function isSessionChange(event: StorageEvent): boolean {
  if (event.storageArea !== null && event.storageArea !== localStorage) {
    return false
  }
  if (event.key === null) {
    return true
  }
  if (event.key === 'token') {
    return event.oldValue !== event.newValue
  }
  // Recording the user of a session signed in before it was kept is no new session.
  return event.key === 'sessionUserId' && event.oldValue !== null && event.oldValue !== event.newValue
}
