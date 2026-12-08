import { useEffect, type JSX } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useIsCompact } from '@/hooks/useIsCompact'
import { previousPathname } from '@/lib/navigation'
import { cn } from '@/lib/utils'
import { AppHeader } from './AppHeader'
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
  const isCompact = useIsCompact()
  const launcherList = useLauncherListPath()
  const [searchParams, setSearchParams] = useSearchParams()
  const view = useAppView(appId)
  const { app, available, sessionChanged } = view

  const p = readAppPath(searchParams)
  const dropP = p === null && searchParams.has('p')
  useEffect(() => {
    if (dropP) {
      setSearchParams({}, { replace: true })
    }
  }, [dropP, setSearchParams])

  // Not navigate(-1): the app's own route reports push entries for this page.
  const onNotNow = () => {
    const previous = previousPathname()
    void navigate(previous !== null && previous !== RouterPage.APP(appId) ? previous : launcherList)
  }

  const headerApp = available && !sessionChanged ? (app ?? null) : null
  return (
    <div className={cn('flex h-full flex-col', isCompact && 'pb-[env(safe-area-inset-bottom)]')}>
      <AppHeader app={headerApp} showSettings={headerApp !== null && app?.isInstalled === true} />
      <div className="flex min-h-0 flex-1 flex-col">
        <AppViewBody
          view={view}
          surface="page"
          path={p}
          onAppRoute={(path, replace) => setSearchParams(appSearchParams(path), { replace })}
          onNotNow={onNotNow}
          offline={<OfflineNotice className="m-4" />}
        />
      </div>
    </div>
  )
}
