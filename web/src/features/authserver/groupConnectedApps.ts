import type { ConnectedAppDto } from '@/api/dto/authserver'
import type { Id } from '@/api/types'

export type ConnectedEntry =
  | { kind: 'app'; clientId: Id; clientName: string; isGlobal: boolean; grants: ConnectedAppDto[] }
  | { kind: 'grant'; grant: ConnectedAppDto }

export function groupConnectedApps(apps: ConnectedAppDto[]): ConnectedEntry[] {
  const entries: ConnectedEntry[] = []
  const groups = new Map<Id, ConnectedAppDto[]>()
  for (const grant of apps) {
    if (!grant.isEmbeddable) {
      entries.push({ kind: 'grant', grant })
      continue
    }
    const group = groups.get(grant.clientId)
    if (group) {
      group.push(grant)
      continue
    }
    const grants = [grant]
    groups.set(grant.clientId, grants)
    entries.push({ kind: 'app', clientId: grant.clientId, clientName: grant.clientName, isGlobal: grant.isGlobal, grants })
  }
  return entries
}
