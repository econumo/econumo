import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { isSessionChange } from '@/lib/sessionSnapshot'
import { getSessionUserId, getToken } from '@/lib/storage'
import { resetLauncherOverrides } from './launcherStore'
import { clearAppliedAnswer } from './listAnswer'
import { dropQueuedPersistedApps } from './persist'
import { eraseUnusable } from './savedStore'
import { ensureSessionHash, onNewSessionHash } from './sessionHash'
import { LOCK_DECISION_MS } from './webLocks'

export interface AppSession {
  token: string | null
  userId: string | null
}

export function currentSession(): AppSession {
  return { token: getToken(), userId: getSessionUserId() }
}

export function isSameSession(started: AppSession | undefined): boolean {
  return started !== undefined && started.token === getToken() && started.userId === getSessionUserId()
}

export function endAppsSession(client: QueryClient): void {
  void client.cancelQueries({ queryKey: queryKeys.apps })
  client.removeQueries({ queryKey: queryKeys.apps })
  void client.cancelQueries({ queryKey: queryKeys.appNotifications })
  client.removeQueries({ queryKey: queryKeys.appNotifications })
  dropQueuedPersistedApps()
  clearAppliedAnswer(client)
  resetLauncherOverrides()
}

// Rows of another user or session, or no longer usable, go; signed out, every row goes. A token
// whose hash is unknown erases nothing: its own rows could not be told apart.
async function eraseForThisSession(): Promise<void> {
  const token = getToken()
  const sessionHash = token === null ? null : await ensureSessionHash()
  if (getToken() !== token || (token !== null && sessionHash === null)) {
    return
  }
  await eraseUnusable({ token, userId: getSessionUserId(), sessionHash, now: Date.now() })
}

// Before the router, never holding it longer than one IndexedDB decision.
export function eraseAtStart(): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, LOCK_DECISION_MS)
    void eraseForThisSession().catch(() => undefined).finally(() => {
      clearTimeout(timer)
      resolve()
    })
  })
}

let removeListener: (() => void) | null = null

// Installed in main.tsx before the app lock, so the previous user's apps are
// gone, and dropped from any queued persist, before the lock reloads the tab.
export function installAppsSessionListener(client: QueryClient): void {
  if (removeListener !== null) {
    return
  }
  const onStorage = (event: StorageEvent) => {
    if (isSessionChange(event)) {
      endAppsSession(client)
    }
  }
  window.addEventListener('storage', onStorage)
  const offHash = onNewSessionHash(() => {
    void eraseForThisSession().catch(() => undefined)
  })
  removeListener = () => {
    window.removeEventListener('storage', onStorage)
    offHash()
  }
}

export function uninstallAppsSessionListenerForTests(): void {
  removeListener?.()
  removeListener = null
}
