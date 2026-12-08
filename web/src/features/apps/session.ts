import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { resetLauncherOverrides } from './launcherStore'
import { dropQueuedPersistedApps } from './persist'

export function endAppsSession(client: QueryClient): void {
  void client.cancelQueries({ queryKey: queryKeys.apps })
  client.removeQueries({ queryKey: queryKeys.apps })
  void client.cancelQueries({ queryKey: queryKeys.appActivityAll })
  client.removeQueries({ queryKey: queryKeys.appActivityAll })
  dropQueuedPersistedApps()
  resetLauncherOverrides()
}

function isSessionChange(event: StorageEvent): boolean {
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
  removeListener = () => window.removeEventListener('storage', onStorage)
}

export function uninstallAppsSessionListenerForTests(): void {
  removeListener?.()
  removeListener = null
}
