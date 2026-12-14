import { useEffect, useRef } from 'react'
import { useInfiniteQuery, useQueryClient, type InfiniteData, type UseInfiniteQueryResult } from '@tanstack/react-query'
import * as auditApi from '@/api/audit'
import type { AuditEventListDto } from '@/api/dto/audit'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getToken, hasToken } from '@/lib/storage'
import { SessionChangedError } from '@/lib/sessionSnapshot'
import { isCursorInvalid } from './errors'

// Refusals of a page asked for with a cursor: the list changed under it (a
// new timezone, say), so it starts over. A refusal of the first page, sent
// without a cursor, is an ordinary error; resetting on it would loop.
const refusedCursors = new WeakSet<object>()

async function fetchEventPage(appId: Id | undefined, cursor: string | undefined): Promise<AuditEventListDto> {
  const token = getToken()
  try {
    const page = await auditApi.getAuditEventList({ appId, cursor })
    if (getToken() !== token) {
      throw new SessionChangedError()
    }
    return page
  } catch (err) {
    if (getToken() !== token) {
      throw err instanceof SessionChangedError ? err : new SessionChangedError()
    }
    if (cursor !== undefined && isCursorInvalid(err) && typeof err === 'object' && err !== null) {
      refusedCursors.add(err)
    }
    throw err
  }
}

export function useAuditEvents({ appId }: { appId?: Id }): UseInfiniteQueryResult<InfiniteData<AuditEventListDto, string | undefined>> {
  const queryClient = useQueryClient()
  const queryKey = queryKeys.auditEvents(appId ?? null)
  const query = useInfiniteQuery<AuditEventListDto, Error, InfiniteData<AuditEventListDto, string | undefined>, typeof queryKey, string | undefined>({
    queryKey,
    queryFn: ({ pageParam }) => fetchEventPage(appId, pageParam),
    initialPageParam: undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    enabled: hasToken(),
    // The app-wide policy retries network errors forever, which would hide the error states.
    retry: (n, err) => !isCursorInvalid(err) && !(err instanceof SessionChangedError) && n < 2,
  })

  const { error, isSuccess } = query
  useEffect(() => {
    if (error !== null && refusedCursors.has(error)) {
      refusedCursors.delete(error)
      void queryClient.resetQueries({ queryKey: queryKeys.auditEvents(appId ?? null), exact: true })
    }
  }, [error, queryClient, appId])

  const tracked = useRef(false)
  const filtered = appId !== undefined
  useEffect(() => {
    if (isSuccess && !tracked.current) {
      tracked.current = true
      trackEvent(METRICS.APP_ACTIVITY_VIEW, { filtered })
    }
  }, [isSuccess, filtered])

  return query
}
