import { useState } from 'react'
import { queryOptions, useQuery, type UseQueryResult } from '@tanstack/react-query'
import axios from 'axios'
import { getBridgeList } from '@/api/imports'
import type { ImportBridgeDto } from '@/api/dto/imports'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { backendHost } from '@/lib/config'

// The app default retries an unreachable server forever, which would hide the error and its
// Retry while the browser is online; a read that has an error state with Retry gives up after
// two retries.
export function boundedRetry(failureCount: number, error: Error): boolean {
  if (axios.isCancel(error)) {
    return false
  }
  if (axios.isAxiosError(error) && !error.response) {
    return failureCount < 2
  }
  return failureCount < 3
}

// The address is read once and serves both the key and the request, so a list is only ever
// cached under the server that sent it.
export function bridgesQueryOptions(apiBase: string = backendHost()) {
  const queryKey = queryKeys.importBridges(apiBase)
  return queryOptions({
    queryKey,
    queryFn: async ({ client, signal }) => {
      try {
        return await getBridgeList(apiBase, { signal })
      } catch (err) {
        // A cancel restores the state from before this fetch: a held list stays, and no
        // error is recorded for a server the app no longer talks to.
        if (axios.isCancel(err) && backendHost() !== apiBase) {
          void client.cancelQueries({ queryKey, exact: true })
        }
        throw err
      }
    },
    staleTime: TEN_MINUTES,
    retry: boundedRetry,
  })
}

export function useBridges(): {
  bridges: ImportBridgeDto[]
  loaded: boolean
  confirmed: boolean
  isPending: boolean
  isError: boolean
  refetch: () => void
  query: UseQueryResult<ImportBridgeDto[]>
} {
  const query = useQuery(bridgesQueryOptions())
  // A restore of the persisted cache lands after the observer mounted, which isFetchedAfterMount
  // alone counts as this mount's own answer; restored data is older than the mount.
  const [mountedAt] = useState(() => Date.now())
  return {
    bridges: query.data ?? [],
    loaded: query.data !== undefined,
    confirmed: query.isSuccess && query.isFetchedAfterMount && query.dataUpdatedAt >= mountedAt,
    isPending: query.isPending,
    isError: query.isError,
    refetch: () => void query.refetch(),
    query,
  }
}
