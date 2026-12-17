import { useState, type JSX, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { AppDto, AppPermission } from '@/api/dto/apps'
import { CoinLoader } from '@/components/CoinLoader'
import { Button } from '@/components/ui/button'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { AppFrameHost, type AppFrameHostProps } from './AppFrameHost'
import { ApproveAppPanel } from './ApproveAppPanel'
import { requestAppsRefetch, useListSettledSince } from './connectivity'
import { isShellOrigin, shellOrigins } from './protocol'
import { useAppInstall } from './queries'
import { appFrameKey, type AppView } from './useAppView'

interface AppViewBodyProps {
  view: AppView
  // `p`, the app's own path; null opens the manifest's page
  path?: string | null
  onAppRoute?: (path: string, replace: boolean) => void
  routeSync?: number
  onNotNow: () => void
  offline: ReactNode
  frameClassName?: string
  // The settings popup shows every state but the app itself and its consent.
  withFrame?: boolean
  // Set while the app's settings popup is open: the grant the frame runs with,
  // so a permission switched there restarts it only once the popup closes.
  frozenGranted?: AppPermission[] | null
  holdFrame?: boolean
  resetRef?: AppFrameHostProps['resetRef']
}

export function AppViewBody({ view, path, onAppRoute, routeSync, onNotNow, offline, frameClassName, withFrame = true, frozenGranted = null, holdFrame, resetRef }: AppViewBodyProps): ReactNode {
  const { t } = useTranslation()
  const online = useOnline()
  const readonly = useAccessState().state === 'readonly'
  const install = useAppInstall()
  const { available, fresh, listError, listFetching, forcedApproval, notForServer, gone } = view
  const queryClient = useQueryClient()
  const goneSettled = useListSettledSince(queryClient, gone)
  const app = view.app && frozenGranted !== null ? { ...view.app, granted: frozenGranted } : view.app
  // A frame mounted online stays through a connectivity blip, under the
  // notice: unmounting it would lose the app's state.
  const gate = withFrame && available && !view.sessionChanged && fresh && app !== undefined && app.isInstalled && app.isApproved
    && !forcedApproval && !notForServer && gone === null && !isShellOrigin(app.origin, shellOrigins())
  // The mounted host keeps its key while the live identity is the one its frame runs with (a
  // reported first-code approval standing in for ''): Try again and resets stay inside the host.
  const [host, setHost] = useState<{ key: number; app: AppDto | null; approval?: string }>({ key: 0, app: null })
  const identity = host.app === null ? null : appFrameKey(host.app, host.approval)
  const liveIdentity = gate ? appFrameKey(app, host.approval) : null
  if (gate && liveIdentity !== identity) {
    setHost({ key: host.app === null ? host.key : host.key + 1, app })
  } else if (!gate && host.app !== null) {
    setHost({ key: host.key + 1, app: null })
  }
  const frameKey = gate ? `${host.key}:${identity ?? liveIdentity}` : null
  const [keptFrame, setKeptFrame] = useState<string | null>(null)
  if (online && keptFrame !== frameKey) {
    setKeptFrame(frameKey)
  }

  const onInstall = (id: string) => {
    view.clearRefusals()
    install.mutate({ id })
  }

  if (view.reloading) {
    return null
  }
  if (view.sessionChanged) {
    return (
      <AppNotice text={t('apps.frame.sessionChanged')}>
        <Button variant="outline" onClick={() => window.location.reload()}>{t('apps.frame.reload')}</Button>
      </AppNotice>
    )
  }
  if (!available) {
    return <AppNotice text={t('apps.page.unavailable')} />
  }
  if (!online && (frameKey === null || frameKey !== keptFrame)) {
    return offline
  }
  if (listError && !fresh) {
    // After this view's own fresh list, a failed background refetch keeps the
    // last good list: a network blip must not close the app in use.
    return (
      <AppNotice text={t('apps.page.listFailed')}>
        <Button variant="outline" disabled={listFetching} onClick={() => void requestAppsRefetch(queryClient)}>{t('apps.frame.retry')}</Button>
      </AppNotice>
    )
  }
  if (!fresh) {
    return <AppLoader />
  }
  if (!app) {
    return <AppNotice text={t('apps.page.missing')} />
  }
  if (!app.isInstalled) {
    return (
      <AppNotice text={t('apps.page.uninstalled')}>
        <>
          <Button variant="outline" disabled={!online || readonly || install.isPending} onClick={() => onInstall(app.id)}>
            {t('apps.page.install')}
          </Button>
          {readonly && <p className="text-sm text-muted-foreground">{t('apps.settings.address.readonly')}</p>}
          {install.error ? <p className="text-sm text-destructive">{apiErrorMessage(install.error)}</p> : null}
        </>
      </AppNotice>
    )
  }
  if (isShellOrigin(app.origin, shellOrigins())) {
    return <AppNotice text={t('apps.frame.sameOrigin')} />
  }
  if (notForServer) {
    return <AppNotice text={t('apps.page.notForServer')} />
  }
  if (!app.isApproved || forcedApproval) {
    if (!withFrame) {
      return null
    }
    return <ApproveAppPanel key={app.id} app={app} onApproved={view.clearRefusals} onGone={view.refetchApps} onNotNow={onNotNow} />
  }
  if (gone !== null) {
    // The server said the app is gone but the refreshed list still shows it:
    // remounting on its own would loop, so the user decides.
    const settled = goneSettled !== null
    return settled ? (
      <AppNotice text={t('apps.frame.failed')}>
        <Button variant="outline" onClick={view.retryGone}>{t('apps.frame.retry')}</Button>
      </AppNotice>
    ) : (
      <AppLoader />
    )
  }
  if (!withFrame) {
    return null
  }
  return (
    <>
      {online ? null : offline}
      <AppFrameHost
        key={host.key}
        app={app}
        liveApp={view.liveApp}
        onMaterialized={(approval) => setHost((h) => ({ ...h, approval }))}
        path={path ?? app.page}
        onAppRoute={onAppRoute}
        routeSync={routeSync}
        onRefusal={view.onRefusal}
        className={frameClassName}
        holdFrame={holdFrame}
        resetRef={resetRef}
      />
    </>
  )
}

function AppLoader(): JSX.Element {
  return (
    <div className="flex flex-1 items-center justify-center">
      <CoinLoader />
    </div>
  )
}

function AppNotice({ text, children }: { text: string; children?: JSX.Element }): JSX.Element {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
      <p className="text-sm text-muted-foreground">{text}</p>
      {children}
    </div>
  )
}
