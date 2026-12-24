import { useEffect, useState, type JSX, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { queryKeys } from '@/app/queryKeys'
import type { AppDto, AppPermission } from '@/api/dto/apps'
import { OfflineNotice } from '@/components/OfflineNotice'
import { Button } from '@/components/ui/button'
import { useLockStore } from '@/features/appLock/lockStore'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { AppFrameHost, type AppFrameHostProps } from './AppFrameHost'
import { AppLoader } from './AppLoader'
import { ApproveAppPanel } from './ApproveAppPanel'
import { resetBeforeOpen } from './codeReset'
import { requestAppsRefetch, useListSettledSince } from './connectivity'
import { answerState, lastAppliedAnswer } from './listAnswer'
import { OfflineSavedLine } from './OfflineSavedLine'
import { isShellOrigin, shellOrigins } from './protocol'
import { useAppInstall } from './queries'
import { allowedHere, keysNow, offlineOpenable, recordAsApp } from './savedEligibility'
import type { SavedRecord } from './savedStore'
import { appFrameKey, type AppView } from './useAppView'

interface HostSlot {
  key: number
  app: AppDto | null
  approval?: string
  mode: 'online' | 'offline'
  record: SavedRecord | null
  page: string | null
  // Opened from the record while this view's own list answer was still pending.
  early: boolean
  // That early frame has since become an offline view: an error answer no longer ends it.
  earlyOffline: boolean
}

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
  frameShownRef?: AppFrameHostProps['frameShownRef']
}

export function AppViewBody({ view, path, onAppRoute, routeSync, onNotNow, offline, frameClassName, withFrame = true, frozenGranted = null, holdFrame, resetRef, frameShownRef }: AppViewBodyProps): ReactNode {
  const { t } = useTranslation()
  const online = useOnline()
  const install = useAppInstall()
  const { available, fresh, listError, listFetching, forcedApproval, notForServer, gone, listOffline, record } = view
  const queryClient = useQueryClient()
  const goneSettled = useListSettledSince(queryClient, gone)
  const locked = useLockStore((st) => st.locked)
  const [since] = useState(() => Date.now())
  const app = view.app && frozenGranted !== null ? { ...view.app, granted: frozenGranted } : view.app
  const framing = withFrame && available && !view.sessionChanged
  // A frame mounted online stays through a connectivity blip, under the
  // notice: unmounting it would lose the app's state.
  const gate = framing && fresh && app !== undefined && app.isInstalled && app.isApproved
    && !forcedApproval && !notForServer && gone === null && !isShellOrigin(app.origin, shellOrigins())
  // A new online frame needs the app applicable in an answer this view's mount requested.
  const mountable = gate && view.liveApp !== null
  const now = Date.now()
  const openable = framing && listOffline && view.recordLoaded && record !== null
    && offlineOpenable(record, { now, locked, keys: keysNow(record.appId) })
  // One early frame per mount, never after an error this view saw (also one left from before it).
  // An owed reset runs only before an online frame, and an early frame would become that frame.
  // A query in error without data reads as pending on the first render: its own state still says error.
  const [earlyUsed, setEarlyUsed] = useState(() => listError || queryClient.getQueryState(queryKeys.apps)?.status === 'error')
  if (listError && !earlyUsed) {
    setEarlyUsed(true)
  }
  const early = framing && online && !listOffline && !fresh && !listError && !earlyUsed && view.recordLoaded && record !== null
    && !resetBeforeOpen(record.origin) && offlineOpenable(record, { now, locked, keys: keysNow(record.appId) })
  // The mounted host keeps its key while the live identity is the one its frame runs with (a
  // reported first-code approval standing in for ''): Try again and resets stay inside the host.
  const [host, setHost] = useState<HostSlot>({ key: 0, app: null, mode: 'online', record: null, page: null, early: false, earlyOffline: false })
  const identity = host.app === null ? null : appFrameKey(host.app, host.approval)
  const liveIdentity = gate ? appFrameKey(app, host.approval) : null
  const removed = (h: HostSlot): HostSlot => ({ key: h.key + 1, app: null, mode: 'online', record: null, page: null, early: false, earlyOffline: false })
  if (host.app === null) {
    if (listOffline) {
      if (openable) {
        setHost({ key: host.key, app: recordAsApp(record), mode: 'offline', record, page: record.launcher.page, early: false, earlyOffline: false })
      }
    } else if (mountable) {
      setHost({ key: host.key, app, mode: 'online', record: null, page: app.page, early: false, earlyOffline: false })
    } else if (early) {
      setEarlyUsed(true)
      setHost({ key: host.key, app: recordAsApp(record), mode: 'offline', record, page: record.launcher.page, early: true, earlyOffline: false })
    }
  } else if (host.mode === 'offline') {
    // Offline the record decides; back online only an answer showing the same identity keeps the frame.
    // An answer started before this view's mount may clear the offline state without being
    // fresh: the frame waits for the view's own answer instead of being torn down.
    if (!framing) {
      setHost(removed(host))
    } else if (!listOffline && fresh) {
      if (mountable && liveIdentity === identity && !(host.early && resetBeforeOpen(app.origin))) {
        setHost({ ...host, app, mode: 'online', record: null })
      } else if (!(host.early && !(listError && !host.earlyOffline) && gate && liveIdentity === identity && undecided(answerState(lastAppliedAnswer(queryClient), app.id).state))) {
        // An early frame waits while the answer's per-app results are still being settled.
        setHost(removed(host))
      }
    } else if (host.early && !host.earlyOffline) {
      if (listOffline) {
        setHost({ ...host, earlyOffline: true })
      } else if (listError) {
        // An HTTP error is an answer, and an answer that is an error never opens offline.
        setHost(removed(host))
      }
    }
  } else if (!gate) {
    setHost(removed(host))
  } else if (liveIdentity !== identity) {
    setHost(mountable ? { key: host.key + 1, app, mode: 'online', record: null, page: app.page, early: false, earlyOffline: false } : removed(host))
  }
  const [frameShown, setFrameShown] = useState(false)
  const pinPage = view.pinPage
  useEffect(() => {
    pinPage(host.page)
  }, [host.page, pinPage])

  const onInstall = (id: string) => {
    view.clearRefusals()
    install.mutate({ id })
  }

  const loader = <AppLoader since={since} className="flex flex-1 items-center justify-center" />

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
  if (host.app !== null) {
    // One place for the host in both modes, so the iframe survives going back online.
    return (
      <>
        {host.mode === 'online' && !online ? offline : null}
        {host.mode === 'offline' && (listOffline || !host.early || host.earlyOffline) && host.record !== null && frameShown ? <OfflineSavedLine savedAt={host.record.savedAt} /> : null}
        <AppFrameHost
          key={host.key}
          app={host.mode === 'offline' ? host.app : (app ?? host.app)}
          liveApp={view.liveApp}
          onMaterialized={(approval) => setHost((h) => ({ ...h, approval }))}
          path={path ?? host.page ?? host.app.page}
          onAppRoute={onAppRoute}
          routeSync={routeSync}
          onRefusal={view.onRefusal}
          className={frameClassName}
          holdFrame={holdFrame}
          resetRef={resetRef}
          frameShownRef={frameShownRef}
          mode={host.mode}
          record={host.record}
          onFrameShown={setFrameShown}
          loaderSince={since}
          early={host.early}
        />
      </>
    )
  }
  if (listOffline) {
    if (!withFrame) {
      return offline
    }
    return view.recordLoaded ? <OfflineNotice force className="m-4" /> : loader
  }
  if (!online) {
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
    return loader
  }
  if (!app) {
    return <AppNotice text={t('apps.page.missing')} />
  }
  if (!app.isInstalled && (notForServer || app.notForServer === true)) {
    return <AppNotice text={t('apps.page.notForServer')} />
  }
  if (!app.isInstalled) {
    return (
      <AppNotice text={t('apps.page.uninstalled')}>
        <>
          <Button variant="outline" disabled={!online || install.isPending} onClick={() => onInstall(app.id)}>
            {t('apps.page.install')}
          </Button>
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
      loader
    )
  }
  if (!withFrame) {
    return null
  }
  // The frame mounts only once an answer since this view's mount shows the app applicable.
  if (listError) {
    return (
      <AppNotice text={t('apps.page.listFailed')}>
        <Button variant="outline" disabled={listFetching} onClick={() => void requestAppsRefetch(queryClient)}>{t('apps.frame.retry')}</Button>
      </AppNotice>
    )
  }
  if (!allowedHere(app)) {
    // The server allows it but this page's config, read at load, does not (a switch turned on since):
    // no answer here ever makes it applicable, and a reload reads the config again.
    return (
      <AppNotice text={t('apps.frame.failed')}>
        <Button variant="outline" onClick={() => window.location.reload()}>{t('apps.frame.reload')}</Button>
      </AppNotice>
    )
  }
  return loader
}

function undecided(state: string): boolean {
  return state === 'pending' || state === 'inconclusive'
}

function AppNotice({ text, children }: { text: string; children?: JSX.Element }): JSX.Element {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
      <p className="text-sm text-muted-foreground">{text}</p>
      {children}
    </div>
  )
}
