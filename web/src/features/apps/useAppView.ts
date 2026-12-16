import { useEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { useIsRestoring, useQueryClient, type QueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { appsAvailable } from '@/lib/config'
import { onBeforeAppLockReload } from '@/features/appLock/lockStore'
import { getSessionUserId, getToken } from '@/lib/storage'
import type { AnsweredQueryResult } from './answers'
import type { AppFrameHostProps } from './AppFrameHost'
import { isShellOrigin, shellOrigins } from './protocol'
import { appGranted, appPermissions, useApp } from './queries'
import { useSessionSnapshot } from '@/lib/sessionSnapshot'

type PageRefusal = Parameters<AppFrameHostProps['onRefusal']>[0]

interface ListCounts {
  data: number
  error: number
}

function listCounts(queryClient: QueryClient): ListCounts {
  const state = queryClient.getQueryState(queryKeys.apps)
  return { data: state?.dataUpdateCount ?? 0, error: state?.errorUpdateCount ?? 0 }
}

export interface AppView {
  query: AnsweredQueryResult<AppDto[]>
  app: AppDto | undefined
  available: boolean
  fresh: boolean
  // Another tab changed who is signed in since this view mounted; only a
  // reload or leaving the page ends it.
  sessionChanged: boolean
  // The app lock reloads the tab after a session change; nothing shows meanwhile.
  reloading: boolean
  listError: boolean
  listFetching: boolean
  forcedApproval: boolean
  // The server refused the app here: its manifest lists other Econumo servers.
  notForServer: boolean
  gone: ListCounts | null
  counts: ListCounts
  onRefusal: (refusal: PageRefusal) => void
  clearRefusals: () => void
  refetchApps: () => void
  retryGone: () => void
}

// The state of an app view (the page, its settings popup): a frame mounts only from a list this view
// fetched itself, and a host refusal swaps the frame for the state it maps to.
export function useAppView(appId: string): AppView {
  const queryClient = useQueryClient()
  const restoring = useIsRestoring()
  const { query, app } = useApp(appId, { fresh: true })
  const [mounted] = useState(() => ({
    at: Date.now(),
    dataCount: listCounts(queryClient).data,
    token: getToken(),
    userId: getSessionUserId(),
  }))
  const session = useSessionSnapshot()
  const [sessionChanged, setSessionChanged] = useState(false)
  const differs = session.token !== mounted.token
    || (session.userId !== null && mounted.userId !== null && session.userId !== mounted.userId)
  if (differs && !sessionChanged) {
    setSessionChanged(true)
  }
  const [reloading, setReloading] = useState(false)
  useEffect(() => onBeforeAppLockReload(() => flushSync(() => setReloading(true))), [])
  const [forcedApproval, setForcedApproval] = useState(false)
  const [gone, setGone] = useState<ListCounts | null>(null)
  const [notForServer, setNotForServer] = useState(false)

  // Read up front, on every render, so the query tracks them: a refetch that
  // returns identical data, or one that fails while the list is already in
  // error (only isFetching moves), must still re-render the page.
  const { dataUpdatedAt, isFetchedAfterMount, isError, isFetching } = query
  const counts = listCounts(queryClient)
  // A cached or restored list carries isApproved from an earlier session state:
  // only a response that landed after this mount may start a frame. A restored
  // snapshot brings its own update counts, so its old timestamp gives it away.
  const fresh = !restoring && isFetchedAfterMount && counts.data > mounted.dataCount && dataUpdatedAt >= mounted.at
  const refetchApps = () => void queryClient.invalidateQueries({ queryKey: queryKeys.apps })

  return {
    query,
    app,
    available: appsAvailable(),
    fresh,
    sessionChanged: sessionChanged || differs,
    reloading,
    listError: isError,
    listFetching: isFetching,
    forcedApproval,
    notForServer,
    gone,
    counts,
    onRefusal: (refusal) => {
      if (refusal === 'not_approved' || refusal === 'manifest_changed') {
        setForcedApproval(true)
      } else if (refusal === 'not_for_server') {
        setNotForServer(true)
      } else {
        setGone(listCounts(queryClient))
      }
      refetchApps()
    },
    clearRefusals: () => {
      setForcedApproval(false)
      setNotForServer(false)
      setGone(null)
    },
    refetchApps,
    retryGone: () => setGone(null),
  }
}

export function appFrameKey(app: AppDto): string {
  return JSON.stringify([app.id, app.origin, appPermissions(app), appGranted(app), app.page, getToken()])
}

// Whether the app's page shows the consent: the settings popup then has no
// settings to show, only the app's card and Close.
export function awaitsApproval(view: AppView, online: boolean): boolean {
  const { app } = view
  return !view.reloading && !view.sessionChanged && view.available && online && view.fresh
    && app !== undefined && app.isInstalled && !isShellOrigin(app.origin, shellOrigins())
    && (!app.isApproved || view.forcedApproval)
}
