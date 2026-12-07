import { useSyncExternalStore } from 'react'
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
