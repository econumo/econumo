import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { isSessionChange } from '@/lib/sessionSnapshot'

// Another account's entries and app names never outlive the session.
export function endAuditSession(client: QueryClient): void {
  void client.cancelQueries({ queryKey: queryKeys.auditEventsAll })
  client.removeQueries({ queryKey: queryKeys.auditEventsAll })
}

let removeListener: (() => void) | null = null

// A session started or ended in another tab ends it here too.
export function installAuditSessionListener(client: QueryClient): void {
  if (removeListener !== null) {
    return
  }
  const onStorage = (event: StorageEvent) => {
    if (isSessionChange(event)) {
      endAuditSession(client)
    }
  }
  window.addEventListener('storage', onStorage)
  removeListener = () => window.removeEventListener('storage', onStorage)
}

export function uninstallAuditSessionListenerForTests(): void {
  removeListener?.()
  removeListener = null
}
