import type { ConnectedAppDto } from '@/api/dto/authserver'
import type { Id } from '@/api/types'

export type ConnectedEntry =
  | { kind: 'app'; clientId: Id; clientName: string; isGlobal: boolean; grants: ConnectedAppDto[]; createdAt: string; lastUsedAt: string }
  | { kind: 'grant'; grant: ConnectedAppDto }

// Every open of an embedded app signs in again and so adds a connection: its
// card sums them up as connected since the earliest, last used at the latest.
export function groupConnectedApps(apps: ConnectedAppDto[]): ConnectedEntry[] {
  const entries: ConnectedEntry[] = []
  const groups = new Map<Id, Extract<ConnectedEntry, { kind: 'app' }>>()
  for (const grant of apps) {
    if (!grant.isEmbeddable) {
      entries.push({ kind: 'grant', grant })
      continue
    }
    const group = groups.get(grant.clientId)
    if (group) {
      group.grants.push(grant)
      if (grant.createdAt < group.createdAt) {
        group.createdAt = grant.createdAt
      }
      if (grant.lastUsedAt > group.lastUsedAt) {
        group.lastUsedAt = grant.lastUsedAt
      }
      continue
    }
    const entry: Extract<ConnectedEntry, { kind: 'app' }> = {
      kind: 'app', clientId: grant.clientId, clientName: grant.clientName, isGlobal: grant.isGlobal, grants: [grant],
      createdAt: grant.createdAt, lastUsedAt: grant.lastUsedAt,
    }
    groups.set(grant.clientId, entry)
    entries.push(entry)
  }
  return entries
}
