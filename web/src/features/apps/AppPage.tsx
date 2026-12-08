import { useEffect, useState, type JSX, type ReactNode } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { useIsRestoring, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { CoinLoader } from '@/components/CoinLoader'
import { OfflineNotice } from '@/components/OfflineNotice'
import { Button } from '@/components/ui/button'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { appsAvailable } from '@/lib/config'
import { previousPathname } from '@/lib/navigation'
import { getToken } from '@/lib/storage'
import { cn } from '@/lib/utils'
import { AppFrameHost, type AppFrameHostProps } from './AppFrameHost'
import { AppHeader } from './AppHeader'
import { ApproveAppPanel } from './ApproveAppPanel'
import { appSearchParams, isShellOrigin, readAppPath, shellOrigins } from './protocol'
import { useApp, useAppInstall, useLauncherListPath } from './queries'

type PageRefusal = Parameters<AppFrameHostProps['onRefusal']>[0]

interface ListCounts {
  data: number
  error: number
}

function listCounts(queryClient: QueryClient): ListCounts {
  const state = queryClient.getQueryState(queryKeys.apps)
  return { data: state?.dataUpdateCount ?? 0, error: state?.errorUpdateCount ?? 0 }
}

export function AppPage(): JSX.Element {
  const { appId = '' } = useParams()
  return <AppPageView key={appId} appId={appId} />
}

function AppPageView({ appId }: { appId: string }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const online = useOnline()
  const isCompact = useIsCompact()
  const restoring = useIsRestoring()
  const launcherList = useLauncherListPath()
  const [searchParams, setSearchParams] = useSearchParams()
  const { query, app } = useApp(appId, { fresh: true })
  const install = useAppInstall()
  const [mounted] = useState(() => ({ at: Date.now(), dataCount: listCounts(queryClient).data }))
  const [forcedApproval, setForcedApproval] = useState(false)
  const [gone, setGone] = useState<ListCounts | null>(null)

  const p = readAppPath(searchParams)
  const dropP = p === null && searchParams.has('p')
  useEffect(() => {
    if (dropP) {
      setSearchParams({}, { replace: true })
    }
  }, [dropP, setSearchParams])

  const available = appsAvailable()
  // Read up front so a refetch that returns identical data still re-renders.
  const { dataUpdatedAt, isFetchedAfterMount, isError, isFetching } = query
  const counts = listCounts(queryClient)
  // A cached or restored list carries isApproved from an earlier session state:
  // only a response that landed after this mount may start a frame. A restored
  // snapshot brings its own update counts, so its old timestamp gives it away.
  const fresh = !restoring && isFetchedAfterMount && counts.data > mounted.dataCount && dataUpdatedAt >= mounted.at
  const refetchApps = () => void queryClient.invalidateQueries({ queryKey: queryKeys.apps })

  const onRefusal = (refusal: PageRefusal) => {
    if (refusal === 'not_approved' || refusal === 'manifest_changed') {
      setForcedApproval(true)
    } else {
      setGone(listCounts(queryClient))
    }
    refetchApps()
  }

  const clearRefusals = () => {
    setForcedApproval(false)
    setGone(null)
  }

  const onInstall = (id: string) => {
    clearRefusals()
    install.mutate({ id })
  }

  const onNotNow = () => {
    void (previousPathname() !== null ? navigate(-1) : navigate(launcherList))
  }

  let body: ReactNode
  if (!available) {
    body = <Notice text={t('apps.page.unavailable')} />
  } else if (!online) {
    body = <OfflineNotice className="m-4" />
  } else if (isError && !fresh) {
    // After this view's own fresh list, a failed background refetch keeps the
    // last good list: a network blip must not close the app in use.
    body = (
      <Notice text={t('apps.page.listFailed')}>
        <Button variant="outline" disabled={isFetching} onClick={() => void query.refetch()}>{t('apps.frame.retry')}</Button>
      </Notice>
    )
  } else if (!fresh) {
    body = <Loader />
  } else if (!app) {
    body = <Notice text={t('apps.page.missing')} />
  } else if (!app.isInstalled) {
    body = (
      <Notice text={t('apps.page.uninstalled')}>
        <>
          <Button variant="outline" disabled={!online || install.isPending} onClick={() => onInstall(app.id)}>
            {t('apps.page.install')}
          </Button>
          {install.error ? <p className="text-sm text-destructive">{apiErrorMessage(install.error)}</p> : null}
        </>
      </Notice>
    )
  } else if (isShellOrigin(app.origin, shellOrigins())) {
    body = <Notice text={t('apps.frame.sameOrigin')} />
  } else if (!app.isApproved || forcedApproval) {
    body = <ApproveAppPanel key={app.id} app={app} onApproved={clearRefusals} onGone={refetchApps} onNotNow={onNotNow} />
  } else if (gone !== null) {
    // The server said the app is gone but the refreshed list still shows it:
    // remounting on its own would loop, so the user decides.
    const settled = counts.data > gone.data || counts.error > gone.error
    body = settled ? (
      <Notice text={t('apps.frame.failed')}>
        <Button variant="outline" onClick={() => setGone(null)}>{t('apps.frame.retry')}</Button>
      </Notice>
    ) : (
      <Loader />
    )
  } else {
    body = (
      <AppFrameHost
        key={JSON.stringify([app.id, app.origin, app.access, app.notifications, 'page', app.page, getToken()])}
        app={app}
        surface="page"
        path={p ?? app.page}
        onAppRoute={(path, replace) => setSearchParams(appSearchParams(path), { replace })}
        onRefusal={onRefusal}
      />
    )
  }

  const headerApp = available ? (app ?? null) : null
  return (
    <div className={cn('flex h-full flex-col', isCompact && 'pb-[env(safe-area-inset-bottom)]')}>
      <AppHeader app={headerApp} showSettings={headerApp !== null && app?.isInstalled === true} />
      <div className="flex min-h-0 flex-1 flex-col">{body}</div>
    </div>
  )
}

function Loader() {
  return (
    <div className="flex flex-1 items-center justify-center">
      <CoinLoader />
    </div>
  )
}

function Notice({ text, children }: { text: string; children?: JSX.Element }) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
      <p className="text-sm text-muted-foreground">{text}</p>
      {children}
    </div>
  )
}
