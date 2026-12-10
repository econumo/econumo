import { useState, type JSX } from 'react'
import { ChevronRight, History } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useIsRestoring } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { CoinLoader } from '@/components/CoinLoader'
import { InfoBox } from '@/components/InfoBox'
import { DragGrip, listRowClass } from '@/components/ListRow'
import { orderByPreview, SortableList, type SortableHandleProps } from '@/components/SortableList'
import { Button } from '@/components/ui/button'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { toastWriteError } from '@/lib/apiError'
import { appsAvailable, isAppInstallByAddressEnabled } from '@/lib/config'
import { AppLogo } from './AppLogo'
import { AppSettingsDialog } from './AppSettingsDialog'
import { APP_SETTINGS_PUSHED, useCloseAppSettings } from './settingsHistory'
import { InstallByAddress } from './InstallByAddress'
import { useAppInstall, useAppList, useAppOrder } from './queries'

// Serves /settings/apps and /settings/apps/:appId, the list with that app's
// settings popup open over it.
export function AppsSettingsPage(): JSX.Element {
  const { t } = useTranslation()
  const isCompact = useIsCompact()
  const navigate = useNavigate()
  const { appId } = useParams()
  const available = appsAvailable()
  const toList = () => void navigate(RouterPage.SETTINGS_APPS, { replace: true })
  const closeSettings = useCloseAppSettings(toList)

  const activity = isCompact ? (
    <Button asChild variant="ghost" size="icon">
      <Link to={RouterPage.SETTINGS_APPS_ACTIVITY} aria-label={t('apps.activity.title')} title={t('apps.activity.title')}>
        <History className="size-5" />
      </Link>
    </Button>
  ) : (
    // SettingsShell widens only <button> actions; this one is a link.
    <Button asChild variant="secondary" size="sm" className="min-w-44">
      <Link to={RouterPage.SETTINGS_APPS_ACTIVITY}>
        <History className="size-4" />
        {t('apps.activity.title')}
      </Link>
    </Button>
  )

  return (
    <SettingsShell title={t('apps.settings.title')} backTo={RouterPage.SETTINGS} actions={available ? activity : undefined}>
      {available ? (
        <>
          <AppsSettings />
          {appId !== undefined && <AppSettingsDialog key={appId} appId={appId} onClose={closeSettings} onUninstalled={closeSettings} />}
        </>
      ) : (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('apps.page.unavailable')}</p>
      )}
    </SettingsShell>
  )
}

function AppsSettings() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const online = useOnline()
  const query = useAppList()
  const restoring = useIsRestoring()
  const order = useAppOrder()
  const install = useAppInstall()
  const [preview, setPreview] = useState<string[] | null>(null)
  const { data } = query

  if (restoring) {
    return <ListLoader />
  }
  if (data === undefined) {
    if (query.isError) {
      return (
        <div className="flex flex-col items-start gap-3 px-1 py-2">
          <p className="text-sm text-muted-foreground">{t('apps.page.listFailed')}</p>
          <Button variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>{t('apps.frame.retry')}</Button>
        </div>
      )
    }
    // Offline the query is paused; the shell's offline notice says why nothing loads.
    return query.fetchStatus === 'fetching' ? <ListLoader /> : null
  }

  const installed = orderByPreview(data.filter((app) => app.isInstalled), preview)
  const available = data.filter((app) => app.isGlobal && !app.isInstalled)

  const onReorder = (ids: string[]) => {
    if (!online) {
      return
    }
    setPreview(ids)
    // Settles after the list refetch on success; on failure the rows return to
    // the server's order.
    order.mutate(ids, { onSettled: () => setPreview(null) })
  }

  const openSettings = (app: AppDto) => void navigate(RouterPage.SETTINGS_APP(app.id), { state: APP_SETTINGS_PUSHED })

  const renderRow = (app: AppDto, handle?: SortableHandleProps) => (
    <div className={listRowClass(isCompact, true)} onClick={() => openSettings(app)}>
      <DragGrip label={t('apps.settings.drag')} handle={handle} />
      <AppLogo app={app} className="size-6 rounded" iconClassName="text-xl text-muted-foreground" />
      <AppText app={app} />
      {/* the row's keyboard path; a click on it is the row's own */}
      <Button asChild variant="ghost" size="icon" className="shrink-0 text-muted-foreground">
        <Link
          to={RouterPage.SETTINGS_APP(app.id)}
          state={APP_SETTINGS_PUSHED}
          aria-label={`${t('apps.page.settings')}: ${app.name}`}
          onClick={(e) => e.stopPropagation()}
        >
          <ChevronRight className="size-4" />
        </Link>
      </Button>
    </div>
  )

  // A reorder is built only from a list this view fetched itself, never from a
  // restored snapshot.
  const dragDisabled = !online || order.isPending || !query.isFetchedAfterMount
  return (
    <div className="flex flex-col gap-3">
      <InfoBox>{t('apps.settings.description')}</InfoBox>
      {installed.length === 0 ? (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('apps.settings.empty')}</p>
      ) : (
        <SortableList
          items={installed}
          disabled={dragDisabled}
          onReorder={onReorder}
          renderItem={(app, handle) => renderRow(app, dragDisabled ? undefined : handle)}
        />
      )}
      {available.length > 0 && (
        <section className="flex flex-col">
          <h2 className="px-1 pt-2 pb-1 text-xs uppercase text-muted-foreground">{t('apps.settings.available')}</h2>
          {available.map((app) => (
            <div key={app.id} className={listRowClass(isCompact, false)}>
              {/* keeps the logos in line with the rows above, which start with a grip */}
              <span className="size-4 shrink-0" aria-hidden="true" />
              <AppLogo app={app} className="size-6 rounded" iconClassName="text-xl text-muted-foreground" />
              <AppText app={app} />
              <Button
                type="button"
                variant="secondary"
                size="sm"
                className="shrink-0"
                disabled={!online || install.isPending}
                onClick={() => install.mutate({ id: app.id }, { onError: toastWriteError })}
              >
                {t('apps.settings.install')}
              </Button>
            </div>
          ))}
        </section>
      )}
      {isAppInstallByAddressEnabled() && <InstallByAddress />}
    </div>
  )
}

function AppText({ app }: { app: AppDto }) {
  const { t } = useTranslation()
  return (
    <span className="flex min-w-0 flex-1 flex-col">
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="truncate text-sm" title={app.name}>{app.name}</span>
        {app.isGlobal && <span className="shrink-0 text-xs text-muted-foreground">{t('apps.settings.official')}</span>}
      </span>
      {app.description && <span className="truncate text-xs text-muted-foreground">{app.description}</span>}
      {app.isInstalled && !app.isApproved && <span className="text-xs text-econumo-link">{t('apps.settings.notAllowed')}</span>}
    </span>
  )
}

function ListLoader() {
  return (
    <div className="flex justify-center py-6">
      <CoinLoader />
    </div>
  )
}
