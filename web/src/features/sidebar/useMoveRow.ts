import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { useMoveAccount } from '@/features/accounts/queries'
import { bounded, boundedInvalidate, requestAppsRefetch } from '@/features/apps/connectivity'
import { currentSession, isSameSession, useMoveApp } from '@/features/apps/queries'
import { toastWriteError } from '@/lib/apiError'
import type { RowMove } from './sidebarDrop'

/**
 * Moves one row of the combined list. `pending` is the arrangement to show until both lists were
 * fetched again (or gave up): a move may rewrite other rows' keys, so one fresh list alone could
 * put rows in the wrong order. One move at a time; another one meanwhile is ignored.
 */
export function useMoveRow(): { move: (m: RowMove) => void; pending: RowMove | null } {
  const queryClient = useQueryClient()
  const moveAccount = useMoveAccount()
  const moveApp = useMoveApp()
  const [pending, setPending] = useState<RowMove | null>(null)
  const running = useRef(false)

  const move = (m: RowMove) => {
    if (running.current) {
      return
    }
    running.current = true
    setPending(m)

    const started = currentSession()
    const { id } = m.row
    const { folderId, afterId, localAfterId } = m
    const sent =
      m.row.kind === 'app'
        ? // it refetches both lists and toasts its own failure
          moveApp.mutateAsync({ id, afterId, folderId }).catch(() => undefined)
        : moveAccount.mutateAsync({ id, afterId, folderId, localAfterId }).then(
            () => Promise.all([bounded(requestAppsRefetch(queryClient)), boundedInvalidate(queryClient, { queryKey: queryKeys.accounts })]),
            (err: unknown) => {
              if (isSameSession(started)) {
                toastWriteError(err)
              }
            },
          )
    void sent.finally(() => {
      running.current = false
      setPending(null)
    })
  }

  return { move, pending }
}
