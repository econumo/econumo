import { useCallback, useState, useSyncExternalStore } from 'react'
import { hashKey, notifyManager, useQueryClient, type Query, type QueryClient, type QueryKey, type UseQueryResult } from '@tanstack/react-query'

// A query's last applied server answer, as a serial. Only a fetch's own success
// sets it: setQueryData (a manual success), a restored snapshot and the answer
// of a fetch cancelled by an invalidation never do, so none of them can make
// kept entries pass for a live answer. A failed fetch clears it; an attempt
// about to be retried does not, so one dropped poll does not blink the dots.
// Keyed by the Query, so removing the query (endAppsSession) drops it.
let serial = 0
const answered = new WeakMap<Query, number>()
const watched = new WeakSet<QueryClient>()

function watchAnswers(client: QueryClient): void {
  if (watched.has(client)) {
    return
  }
  watched.add(client)
  client.getQueryCache().subscribe((event) => {
    if (event.type !== 'updated') {
      return
    }
    const { action } = event
    if (action.type === 'success' && !action.manual) {
      answered.set(event.query, ++serial)
    } else if (action.type === 'error') {
      answered.delete(event.query)
    }
  })
}

export type AnsweredQueryResult<T> = UseQueryResult<T> & {
  // A server answer landed after this observer mounted and no fetch has failed since.
  isAnsweredAfterMount: boolean
}

export function useAnsweredQuery<T>(result: UseQueryResult<T>, queryKey: QueryKey): AnsweredQueryResult<T> {
  const client = useQueryClient()
  const [mountedAt] = useState(() => {
    watchAnswers(client)
    return serial
  })
  const cache = client.getQueryCache()
  const hash = hashKey(queryKey)
  // Removing the query (endAppsSession) notifies no observer, so the cache is
  // watched too: the answer must stop counting the moment the session ends.
  const subscribe = useCallback(
    (onChange: () => void) => {
      const notify = notifyManager.batchCalls(onChange)
      return cache.subscribe((event) => {
        if (event.query.queryHash === hash) {
          notify()
        }
      })
    },
    [cache, hash],
  )
  const read = () => {
    const query = cache.get(hash)
    return query === undefined ? undefined : answered.get(query)
  }
  const at = useSyncExternalStore(subscribe, read, read)
  // The spread reads every field, so an answer equal to the cached data, which
  // moves only dataUpdatedAt, still re-renders this observer.
  return { ...result, isAnsweredAfterMount: at !== undefined && at > mountedAt }
}
