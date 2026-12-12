import type { PersistedClient } from '@tanstack/react-query-persist-client'
import type { AppDto } from '@/api/dto/apps'

// Up to 50 logos of 64 KB each must not crowd the shared localStorage snapshot.
export const PERSISTED_LOGO_MAX_CHARS = 16_384
export const PERSISTED_LOGOS_BUDGET_CHARS = 131_072

const APPS_ROOT = 'apps'

let appsEpoch = 0

// A leaf seam for endAppsSession: a snapshot queued before it was called
// carries an older epoch and is written without the apps query.
export function dropQueuedPersistedApps(): void {
  appsEpoch++
}

export function persistedAppsEpoch(): number {
  return appsEpoch
}

// A restored list never shows the dot: it marks notices only a live answer of
// this session may show.
function trimForStorage(apps: AppDto[]): AppDto[] {
  let total = 0
  return apps.map((app) => {
    // The list comes from the server unchecked; a throw here would stop the
    // persister writing anything at all.
    const logo: unknown = app.logo
    if (typeof logo !== 'string') {
      return { ...app, logo: '', hasNotifications: false }
    }
    const size = logo.length
    if (size <= PERSISTED_LOGO_MAX_CHARS && total + size <= PERSISTED_LOGOS_BUDGET_CHARS) {
      total += size
      return { ...app, hasNotifications: false }
    }
    return { ...app, logo: '', hasNotifications: false }
  })
}

export function trimPersistedApps(
  client: PersistedClient,
  session: { queuedToken: string | null; currentToken: string | null },
): PersistedClient {
  const queries = client.clientState.queries
  if (!queries.some((q) => q.queryKey[0] === APPS_ROOT)) {
    return client
  }
  const sameSession = session.currentToken !== null && session.currentToken === session.queuedToken
  const next = sameSession
    ? queries.map((q) => {
      if (q.queryKey[0] !== APPS_ROOT || !Array.isArray(q.state.data)) {
        return q
      }
      return { ...q, state: { ...q.state, data: trimForStorage(q.state.data as AppDto[]) } }
    })
    : queries.filter((q) => q.queryKey[0] !== APPS_ROOT)
  return { ...client, clientState: { ...client.clientState, queries: next } }
}
