import { useEffect, useRef, type JSX } from 'react'
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useIsCompact } from '@/hooks/useIsCompact'
import { previousPathname } from '@/lib/navigation'
import { cn } from '@/lib/utils'
import { AppHeader } from './AppHeader'
import { AppSettingsDialog } from './AppSettingsDialog'
import { APP_SETTINGS_PUSHED, useCloseAppSettings } from './settingsHistory'
import { AppViewBody } from './AppViewBody'
import { useAppView } from './useAppView'
import { appSearchParams, readAppPath } from './protocol'
import { useLauncherListPath } from './queries'

export function AppPage(): JSX.Element {
  const { appId = '' } = useParams()
  return <AppPageView key={appId} appId={appId} />
}

function AppPageView({ appId }: { appId: string }): JSX.Element {
  const navigate = useNavigate()
  const location = useLocation()
  const isCompact = useIsCompact()
  const launcherList = useLauncherListPath()
  const [searchParams, setSearchParams] = useSearchParams()
  const view = useAppView(appId)
  const { app, available, sessionChanged } = view

  const p = readAppPath(searchParams)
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
  }, { state: { ...APP_SETTINGS_PUSHED, appPath: p } satisfies OpenedAt })
  // A step back would return to the page the popup was opened on and send that
  // route to the live frame; after the app moved on, the entry is replaced.
  const openedAt = location.state as OpenedAt | null
  const appMoved = openedAt !== null && 'appPath' in openedAt && openedAt.appPath !== p
  const closeSettings = useCloseAppSettings(() => setSearchParams((prev) => {
    const next = new URLSearchParams(prev)
    next.delete(SETTINGS_PARAM)
    return next
  }, { replace: true }), !appMoved)
  const pageMounted = useRef(true)
  useEffect(() => {
    pageMounted.current = true
    return () => {
      pageMounted.current = false
    }
  }, [])

  // Not navigate(-1): the app's own route reports push entries for this page.
  const onNotNow = () => {
    const previous = previousPathname()
    void navigate(previous !== null && previous !== RouterPage.APP(appId) ? previous : launcherList)
  }

  const headerApp = available && !sessionChanged ? (app ?? null) : null
  return (
    <div className={cn('flex h-full flex-col', isCompact && 'pb-[env(safe-area-inset-bottom)]')}>
      <AppHeader app={headerApp} onSettings={headerApp !== null && app?.isInstalled === true ? openSettings : undefined} />
      <div className="flex min-h-0 flex-1 flex-col">
        <AppViewBody
          view={view}
          path={p}
          // Under the open popup a route replaces its entry and keeps its state,
          // so closing the popup still steps back over it.
          onAppRoute={(path, replace) => setSearchParams(
            (prev) => withSettings(appSearchParams(path), prev),
            settingsOpen ? { replace: true, state: location.state } : { replace },
          )}
          onNotNow={onNotNow}
          offline={<OfflineNotice className="m-4" />}
        />
      </div>
      {settingsOpen && (
        <AppSettingsDialog
          appId={appId}
          onClose={closeSettings}
          onOpen={closeSettings}
          onApproved={view.clearRefusals}
          onUninstalledAway={() => {
            if (pageMounted.current) {
              void navigate(launcherList, { replace: true })
            }
          }}
          onUninstalled={() => void navigate(launcherList, { replace: true })}
        />
      )}
    </div>
  )
}

const SETTINGS_PARAM = 'settings'

type OpenedAt = typeof APP_SETTINGS_PUSHED & { appPath?: string | null }

function withSettings(next: URLSearchParams, prev: URLSearchParams): URLSearchParams {
  if (prev.get(SETTINGS_PARAM) === '1') {
    next.set(SETTINGS_PARAM, '1')
  }
  return next
}
