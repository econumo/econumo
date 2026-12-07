import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { resetLauncherOverrides } from './launcherStore'
import { dropQueuedPersistedApps } from './persist'

export function endAppsSession(client: QueryClient): void {
  void client.cancelQueries({ queryKey: queryKeys.apps })
  client.removeQueries({ queryKey: queryKeys.apps })
  dropQueuedPersistedApps()
  resetLauncherOverrides()
}
