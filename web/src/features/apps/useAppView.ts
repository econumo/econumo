import { useEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { useIsRestoring, useQueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { appsAvailable } from '@/lib/config'
import { onBeforeAppLockReload } from '@/features/appLock/lockStore'
import { getSessionUserId, getToken } from '@/lib/storage'
import type { AnsweredQueryResult } from './answers'
import type { AppFrameHostProps } from './AppFrameHost'
import { authorityTick } from './appKeys'
import { requestAppsRefetch, requestFreshAnswer, useListOffline, useListRecovery } from './connectivity'
import { applicableEntry, freshSince, lastAppliedAnswer, useAnswerSerial } from './listAnswer'
import { isShellOrigin, shellOrigins } from './protocol'
import { appApproval, appGranted, appOffline, appPermissions, useApp } from './queries'
import type { SavedRecord } from './savedStore'
import { useOfflineRecord } from './useOfflineRecord'
import { useSessionSnapshot } from '@/lib/sessionSnapshot'

type PageRefusal = Parameters<AppFrameHostProps['onRefusal']>[0]

export interface AppView {
  query: AnsweredQueryResult<AppDto[]>
  app: AppDto | undefined
  // The entry of the applied answer while the app is applicable there: what saved data and
  // authority checks read, never a frozen copy.
  liveApp: AppDto | null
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
  // The tick of the server's "gone": the list fetches settled after it decide.
  gone: number | null
  // The list is unreachable for this app: the browser is offline, an attempt ended without a
  // response, or none came within 4 s; cleared by an answer after that showing the app or its absence.
  listOffline: boolean
  // The saved record an offline open reads, and whether its read finished (or gave up).
  record: SavedRecord | null
  recordLoaded: boolean
  // The manifest page the running frame was opened at: a later page change applies on the next open.
  pinnedPage: string
  pinPage: (page: string | null) => void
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
  const [mounted] = useState(() => ({
    tick: authorityTick(),
    token: getToken(),
    userId: getSessionUserId(),
  }))
  const { query, app } = useApp(appId, { freshAfter: mounted.tick })
  useAnswerSerial(queryClient)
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
  const [gone, setGone] = useState<number | null>(null)
  const [notForServer, setNotForServer] = useState(false)
  const [pinned, setPinned] = useState<string | null>(null)
  const available = appsAvailable()
  useListRecovery(queryClient, appId, available)
  const listOffline = useListOffline(queryClient, appId)
  const { record, loaded: recordLoaded } = useOfflineRecord(appId)

  // Read up front, on every render, so the query tracks them: a refetch that
  // fails while the list is already in error (only isFetching moves) must still
  // re-render the page.
  const { isError, isFetching } = query
  // A cached or restored list carries isApproved from an earlier session state:
  // only an answer to a request started after this mount may start a frame;
  // setQueryData and a restored list carry none.
  const fresh = !restoring && freshSince(queryClient, mounted.tick)
  const applied = lastAppliedAnswer(queryClient)
  const liveApp = applicableEntry(applied, appId)
  // The server lists it as left out by its manifest: whatever its answer state, no code is asked for.
  const excluded = fresh && applied?.entries.get(appId)?.notForServer === true
  const refetchApps = () => void requestAppsRefetch(queryClient)

  return {
    query,
    app,
    liveApp,
    available,
    fresh,
    sessionChanged: sessionChanged || differs,
    reloading,
    listError: isError,
    listFetching: isFetching,
    forcedApproval,
    notForServer: notForServer || excluded,
    gone,
    listOffline,
    record,
    recordLoaded,
    pinnedPage: pinned ?? app?.page ?? '',
    pinPage: setPinned,
    onRefusal: (refusal) => {
      const tick = authorityTick()
      if (refusal === 'not_approved' || refusal === 'manifest_changed') {
        setForcedApproval(true)
      } else if (refusal === 'not_for_server') {
        setNotForServer(true)
      } else {
        setGone(tick)
      }
      refetchApps()
      // The refusal's own loss may already have started a request, before this tick; during
      // recovery the refetch above only marks the list stale. One started after must follow.
      requestFreshAnswer(queryClient, tick)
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

// `approval` substitutes the one a frame opened under '' reported after its first code. Not the
// page: a running frame keeps the page it was opened at. Sorted: a record keeps its sets sorted.
export function appFrameKey(app: AppDto, approval?: string): string {
  const own = approval !== undefined && appApproval(app) === '' ? approval : appApproval(app)
  return JSON.stringify([app.id, app.origin, [...appPermissions(app)].sort(), [...appGranted(app)].sort(), own, appOffline(app), getToken()])
}

// Whether the app's page shows the consent: the settings popup then has no
// settings to show, only the app's card and Close.
export function awaitsApproval(view: AppView, online: boolean): boolean {
  const { app } = view
  return !view.reloading && !view.sessionChanged && view.available && online && view.fresh
    && app !== undefined && app.isInstalled && !isShellOrigin(app.origin, shellOrigins())
    && (!app.isApproved || view.forcedApproval)
}
