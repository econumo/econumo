import { useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { create } from 'zustand'
import { useMoveAccount } from '@/features/accounts/queries'
import { refetchAppsAndAccounts } from '@/features/apps/connectivity'
import { type AppSession, currentSession, isSameSession, useMoveApp } from '@/features/apps/queries'
import { toastWriteError } from '@/lib/apiError'
import type { RowMove } from './sidebarDrop'
import { LOOSE_APPS_ID } from './sidebarTree'

interface MoveUnderWay {
  move: RowMove
  /** a move that outlives its session neither shows nor blocks in the next one */
  session: AppSession
}

/** Shared: the sidebar and Settings > Accounts can both be on screen. */
export const useMoveRowStore = create<{ current: MoveUnderWay | null }>()(() => ({ current: null }))

const ofThisSession = (current: MoveUnderWay | null) => (isSameSession(current?.session) ? current : null)

/**
 * Moves one row of the combined list. `pending` is the arrangement to show until both lists were
 * fetched again (or gave up): a move may rewrite other rows' keys, so one fresh list alone could
 * put rows in the wrong order. One move at a time over all lists; another one meanwhile is ignored.
 */
export function useMoveRow(): { move: (m: RowMove) => void; pending: RowMove | null } {
  const queryClient = useQueryClient()
  const moveAccount = useMoveAccount()
  const moveApp = useMoveApp()
  const pending = ofThisSession(useMoveRowStore((s) => s.current))?.move ?? null

  const move = (m: RowMove) => {
    if (ofThisSession(useMoveRowStore.getState().current)) {
      return
    }
    const started = currentSession()
    const current: MoveUnderWay = { move: m, session: started }
    useMoveRowStore.setState({ current })

    const { id } = m.row
    const { folderId, afterId, localAfterId } = m
    const sent =
      m.row.kind === 'app'
        ? // it refetches both lists and toasts its own failure
          moveApp.mutateAsync(folderId === LOOSE_APPS_ID ? { id, afterId: null, folderId: null } : { id, afterId, folderId })
        : moveAccount.mutateAsync({ id, afterId, folderId, localAfterId }).then(
            () => refetchAppsAndAccounts(queryClient),
            (err: unknown) => {
              if (isSameSession(started)) {
                toastWriteError(err)
              }
              throw err
            },
          )
    void sent
      .catch((err: unknown) => {
        // without an answer the server may have moved the row all the same
        if (isAxiosError(err) && !err.response && isSameSession(started)) {
          void refetchAppsAndAccounts(queryClient)
        }
      })
      .finally(() => {
        if (useMoveRowStore.getState().current === current) {
          useMoveRowStore.setState({ current: null })
        }
      })
  }

  return { move, pending }
}
