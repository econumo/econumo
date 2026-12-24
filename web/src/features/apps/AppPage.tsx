import { useEffect, useRef, useState, type JSX } from 'react'
import type { AppPermission } from '@/api/dto/apps'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useIsCompact } from '@/hooks/useIsCompact'
import { previousPathname } from '@/lib/navigation'
import { cn } from '@/lib/utils'
import { AppHeader } from './AppHeader'
import { useAppHistory } from './appHistory'
import { AppSettingsDialog } from './AppSettingsDialog'
import { APP_SETTINGS_PUSHED, useCloseAppSettings } from './settingsHistory'
import { AppViewBody } from './AppViewBody'
import { useAppView } from './useAppView'
import { appSearchParams, readAppPath } from './protocol'
import type { ResetResult } from './codeReset'
import { appGranted, resetAppAndRows, resetAppReported, useLauncherListPath } from './queries'
import { recordAsApp } from './savedEligibility'

export function AppPage(): JSX.Element {
  const { appId = '' } = useParams()
  return <AppPageView key={appId} appId={appId} />
}

function AppPageView({ appId }: { appId: string }): JSX.Element {
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const launcherList = useLauncherListPath()
  const [searchParams, setSearchParams] = useSearchParams()
  const view = useAppView(appId)
  const { app, available, sessionChanged, pinnedPage } = view

  const p = readAppPath(searchParams)
  const history = useAppHistory(appId, p, pinnedPage)
  const dropP = p === null && searchParams.has('p')
  useEffect(() => {
    if (dropP) {
      setSearchParams((prev) => withSettings(new URLSearchParams(), prev), { replace: true })
    }
  }, [dropP, setSearchParams])

  // The settings popup is an entry of this page's history, so Back closes it
  // and the app's frame stays as it was.
  const settingsOpen = searchParams.get(SETTINGS_PARAM) === '1'
  const openSettings = () => setSearchParams((prev) => {
    const next = new URLSearchParams(prev)
    next.set(SETTINGS_PARAM, '1')
    return next
  }, { state: APP_SETTINGS_PUSHED })
  // One snapshot of the grant, taken from this page's fresh list once the popup
  // is open and released when it closes, feeds the frame's key and its live
  // checks alike: a switch turned there restarts the app only after the popup.
  const [frozenGranted, setFrozenGranted] = useState<AppPermission[] | null>(null)
  if (settingsOpen && frozenGranted === null && app !== undefined && app.isApproved && view.fresh) {
    setFrozenGranted(appGranted(app))
  } else if (!settingsOpen && frozenGranted !== null) {
    setFrozenGranted(null)
  }
  const closeSettings = useCloseAppSettings(() => setSearchParams((prev) => {
    const next = new URLSearchParams(prev)
    next.delete(SETTINGS_PARAM)
    return next
  }, { replace: true }))

  // Routes the app reports under the open popup stay out of the address until
  // the popup is gone, however it closed (X, Escape, Cancel, Save, Back): written into
  // the popup's entry, a Back would land on the stale `p` and send it to the
  // frame. The frame host knows these paths as the app's own, so applying one
  // sends nothing back. Leaving the page drops it with the component.
  const pendingRoute = useRef<{ path: string; replace: boolean } | null>(null)
  const [routeSync, setRouteSync] = useState(0)
  useEffect(() => {
    const pending = pendingRoute.current
    if (settingsOpen || pending === null) {
      return
    }
    pendingRoute.current = null
    // The running frame's default is the page it was opened at, not a page changed since.
    if (pending.path !== (p ?? pinnedPage)) {
      setSearchParams(appSearchParams(pending.path), { replace: pending.replace, state: history.entryState(pending.path, pending.replace) })
    } else {
      setRouteSync((n) => n + 1)
    }
  }, [settingsOpen, p, pinnedPage, setSearchParams, history])
  const onAppRoute = (path: string, replace: boolean) => {
    if (settingsOpen) {
      const prior = pendingRoute.current
      pendingRoute.current = { path, replace: (prior?.replace ?? true) && replace }
      return
    }
    setSearchParams((prev) => withSettings(appSearchParams(path), prev), { replace, state: history.entryState(path, replace) })
  }

  // Set by the frame host while it can take the app away for a reset; read at
  // the click, since the host comes and goes. Without it the popup resets alone.
  const resetRef = useRef<(() => Promise<ResetResult>) | null>(null)
  const onReset = (): Promise<ResetResult> => {
    const host = resetRef.current
    if (host !== null) {
      return host()
    }
    return app === undefined ? Promise.resolve('failed') : resetAppAndRows(app).then(resetAppReported)
  }

  // Steps through the app's pages only while the app shows: a notice, the
  // approval screen or the loader in its place is the same on every one of them.
  const frameShownRef = useRef(false)
  const onBack = () => {
    if (!frameShownRef.current || !history.stepBack()) {
      void navigate(launcherList)
    }
  }

  // Not navigate(-1): the app's own route reports push entries for this page.
  const onNotNow = () => {
    const previous = previousPathname()
    void navigate(previous !== null && previous !== RouterPage.APP(appId) ? previous : launcherList)
  }

  // Offline the saved record names the app the list may not have.
  const offlineApp = view.listOffline && view.record !== null ? recordAsApp(view.record) : null
  const headerApp = available && !sessionChanged ? (app ?? offlineApp) : null
  return (
    <div className={cn('flex h-full flex-col', isCompact && 'pb-[env(safe-area-inset-bottom)]')}>
      <AppHeader app={headerApp} onBack={onBack} onSettings={headerApp !== null && app?.isInstalled === true ? openSettings : undefined} />
      <div className="flex min-h-0 flex-1 flex-col">
        <AppViewBody
          view={view}
          path={p}
          onAppRoute={onAppRoute}
          routeSync={routeSync}
          onNotNow={onNotNow}
          offline={<OfflineNotice className="m-4" />}
          frozenGranted={frozenGranted}
          holdFrame={settingsOpen}
          resetRef={resetRef}
          frameShownRef={frameShownRef}
        />
      </div>
      {settingsOpen && (
        <AppSettingsDialog
          appId={appId}
          onClose={closeSettings}
          inApp
          onReset={onReset}
        />
      )}
    </div>
  )
}

const SETTINGS_PARAM = 'settings'

function withSettings(next: URLSearchParams, prev: URLSearchParams): URLSearchParams {
  if (prev.get(SETTINGS_PARAM) === '1') {
    next.set(SETTINGS_PARAM, '1')
  }
  return next
}
