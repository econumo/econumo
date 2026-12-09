import { useEffect, useRef } from 'react'
import { useInfiniteQuery, useQueryClient, type InfiniteData, type UseInfiniteQueryResult } from '@tanstack/react-query'
import * as appsApi from '@/api/apps'
import type { AppActivityListDto } from '@/api/dto/apps'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { appActivityAvailable } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getToken, hasToken } from '@/lib/storage'
import { SessionChangedError, isActivityCursorInvalid } from '../errors'

// Refusals of a page asked for with a cursor: the list changed under it (a
// new timezone, say), so it starts over. A refusal of the first page, sent
// without a cursor, is an ordinary error; resetting on it would loop.
const refusedCursors = new WeakSet<object>()

async function fetchActivityPage(appId: Id | undefined, cursor: string | undefined): Promise<AppActivityListDto> {
  const token = getToken()
  try {
    const page = await appsApi.getAppActivityList({ appId, cursor })
    if (getToken() !== token) {
      throw new SessionChangedError()
    }
    return page
  } catch (err) {
    if (getToken() !== token) {
      throw err instanceof SessionChangedError ? err : new SessionChangedError()
    }
    if (cursor !== undefined && isActivityCursorInvalid(err) && typeof err === 'object' && err !== null) {
      refusedCursors.add(err)
    }
    throw err
  }
}

export function useAppActivity({ appId, surface }: { appId?: Id; surface: 'page' | 'settings' }): UseInfiniteQueryResult<InfiniteData<AppActivityListDto, string | undefined>> {
  const queryClient = useQueryClient()
  const queryKey = queryKeys.appActivity(appId ?? null)
  const query = useInfiniteQuery<AppActivityListDto, Error, InfiniteData<AppActivityListDto, string | undefined>, typeof queryKey, string | undefined>({
    queryKey,
    queryFn: ({ pageParam }) => fetchActivityPage(appId, pageParam),
    initialPageParam: undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    enabled: appActivityAvailable() && hasToken(),
    // The app-wide policy retries network errors forever, which would hide the error states.
    retry: (n, err) => !isActivityCursorInvalid(err) && !(err instanceof SessionChangedError) && n < 2,
  })

  const { error, isSuccess } = query
  useEffect(() => {
    if (error !== null && refusedCursors.has(error)) {
      refusedCursors.delete(error)
      void queryClient.resetQueries({ queryKey: queryKeys.appActivity(appId ?? null), exact: true })
    }
  }, [error, queryClient, appId])

  const tracked = useRef(false)
  const filtered = appId !== undefined
  useEffect(() => {
    if (isSuccess && !tracked.current) {
      tracked.current = true
      trackEvent(METRICS.APP_ACTIVITY_VIEW, { surface, filtered })
    }
  }, [isSuccess, surface, filtered])

  return query
}
