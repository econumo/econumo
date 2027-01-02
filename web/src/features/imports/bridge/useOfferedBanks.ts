import { useIsRestoring } from '@tanstack/react-query'
import { useBridges } from '../useBridges'
import { useBridgeServices } from './useBankSearch'

interface FirstRead { isPending: boolean; fetchStatus: string; failureCount: number; errorUpdateCount: number }

/** The first try of a list is still running: what it holds is not known yet. */
export const firstTry = (q: FirstRead) => q.isPending && stillAsking(q)

// also true over a stale list restored from the last visit: the bridges may have changed since
const stillAsking = (q: FirstRead) => q.fetchStatus === 'fetching' && q.failureCount === 0 && q.errorUpdateCount === 0

/** What a new user could connect through the bridges of this server; `pending` until that is known. */
export function useOfferedBanks(): { names: string[]; pending: boolean } {
  const { bridges, query } = useBridges()
  const services = useBridgeServices()
  const restoring = useIsRestoring()
  const usable = (services.data?.items ?? []).filter((i) => !i.needsNewerVersion)
  return {
    // banks first: they tell a new user more than the name of a service
    names: [...new Set([...usable.filter((i) => !i.hub), ...usable.filter((i) => i.hub), ...bridges].map((i) => i.name))],
    pending: restoring || stillAsking(query) || stillAsking(services),
  }
}
