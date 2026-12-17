import type { PersistedClient } from '@tanstack/react-query-persist-client'
import type { AppDto } from '@/api/dto/apps'
import { registerRestoredStamp } from './listAnswer'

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

// A restored list never shows the dot, nor the launcher text: both are shown only from
// a live answer of this session.
function trimForStorage(apps: AppDto[]): AppDto[] {
  let total = 0
  return apps.map(({ launcherText: _text, ...app }) => {
    // The list comes from the server unchecked; a throw here would stop the
    // persister writing anything at all.
    const logo: unknown = app.logo
    if (typeof logo !== 'string') {
      return { ...app, logo: '', hasNotifications: false } as AppDto
    }
    const size = logo.length
    if (size <= PERSISTED_LOGO_MAX_CHARS && total + size <= PERSISTED_LOGOS_BUDGET_CHARS) {
      total += size
      return { ...app, hasNotifications: false } as AppDto
    }
    return { ...app, logo: '', hasNotifications: false } as AppDto
  })
}

// Without crypto.subtle (a server on plain HTTP) no session has a hash: the launcher list is
// still kept, under the user the snapshot is stamped with. It fills the launcher only and
// authorizes nothing; saved data stays off there.
const UNHASHED = 'unhashed'

function hashingAvailable(): boolean {
  return globalThis.crypto?.subtle !== undefined
}

type StampedQuery = PersistedClient['clientState']['queries'][number] & { econumoSession?: unknown }

export function trimPersistedApps(
  client: PersistedClient,
  session: { queuedToken: string | null; currentToken: string | null; listSession: string | null },
): PersistedClient {
  const queries = client.clientState.queries
  if (!queries.some((q) => q.queryKey[0] === APPS_ROOT)) {
    return client
  }
  const stamp = session.listSession ?? (hashingAvailable() ? null : UNHASHED)
  const sameSession = session.currentToken !== null && session.currentToken === session.queuedToken && stamp !== null
  const next = sameSession
    ? queries.map((q): StampedQuery => {
      if (q.queryKey[0] !== APPS_ROOT || !Array.isArray(q.state.data)) {
        return q
      }
      return { ...q, econumoSession: stamp, state: { ...q.state, data: trimForStorage(q.state.data as AppDto[]) } }
    })
    : queries.filter((q) => q.queryKey[0] !== APPS_ROOT)
  return { ...client, clientState: { ...client.clientState, queries: next } }
}

// After the restore chose its snapshot: an apps list stamped with another session, or with
// none, is left out; a kept one carries its stamp on the very array the cache hydrates.
export function restorePersistedApps(client: PersistedClient, session: string | null): PersistedClient {
  const queries = client.clientState.queries as StampedQuery[]
  if (!queries.some((q) => q.queryKey[0] === APPS_ROOT)) {
    return client
  }
  const stamp = session ?? (hashingAvailable() ? null : UNHASHED)
  const kept = queries.filter((q) => q.queryKey[0] !== APPS_ROOT || (stamp !== null && q.econumoSession === stamp && Array.isArray(q.state.data)))
  for (const q of kept) {
    if (q.queryKey[0] === APPS_ROOT && session !== null) {
      registerRestoredStamp(q.state.data as AppDto[], session)
    }
  }
  return { ...client, clientState: { ...client.clientState, queries: kept } }
}
