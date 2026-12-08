import { useState, type JSX } from 'react'
import { ChevronRight, GripVertical, History } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useIsRestoring } from '@tanstack/react-query'
import { Link } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { CoinLoader } from '@/components/CoinLoader'
import { InfoBox } from '@/components/InfoBox'
import { orderByPreview, SortableList, type SortableHandleProps } from '@/components/SortableList'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useOnline } from '@/hooks/useOnline'
import { toastWriteError } from '@/lib/apiError'
import { appsAvailable, isAppInstallByAddressEnabled } from '@/lib/config'
import { AppLogo } from './AppLogo'
import { InstallByAddress } from './InstallByAddress'
import { useAppInstall, useAppList, useAppOrder } from './queries'

export function AppsSettingsPage(): JSX.Element {
  const { t } = useTranslation()
  return (
    <SettingsShell title={t('apps.settings.title')} backTo={RouterPage.SETTINGS}>
      {appsAvailable() ? (
        <div className="flex flex-col gap-4 pb-4">
          <AppsSettings />
          <Link to={RouterPage.SETTINGS_APPS_ACTIVITY} className="flex items-center gap-3 rounded-lg bg-econumo-card px-3 py-2.5 hover:bg-econumo-hover">
            <History className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span className="min-w-0 flex-1 truncate text-sm">{t('apps.activity.title')}</span>
            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          </Link>
        </div>
      ) : (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('apps.page.unavailable')}</p>
      )}
    </SettingsShell>
  )
}

function AppsSettings() {
  const { t } = useTranslation()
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

  const renderRow = (app: AppDto, handle?: SortableHandleProps) => (
    <div className="flex items-center gap-3 rounded-lg bg-econumo-card px-3 py-2.5">
      <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
      <Link to={RouterPage.SETTINGS_APP(app.id)} className="flex min-w-0 flex-1 items-center gap-2">
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 items-center gap-2">
            <span className="truncate text-sm">{app.name}</span>
            {app.isGlobal && (
              <Badge variant="secondary" className="shrink-0">
                {t('apps.settings.official')}
              </Badge>
            )}
          </span>
          {app.description && <span className="truncate text-xs text-muted-foreground">{app.description}</span>}
          {!app.isApproved && <span className="text-xs text-econumo-link">{t('apps.settings.notAllowed')}</span>}
        </span>
        <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      </Link>
      <button
        type="button"
        aria-label={t('apps.settings.drag')}
        title={t('apps.settings.drag')}
        disabled={handle === undefined}
        className="cursor-grab touch-none text-muted-foreground disabled:cursor-default disabled:opacity-40"
        {...(handle?.attributes ?? {})}
        {...(handle?.listeners ?? {})}
      >
        <GripVertical className="size-4" />
      </button>
    </div>
  )

  // A reorder is built only from a list this view fetched itself, never from a
  // restored snapshot.
  const dragDisabled = !online || order.isPending || !query.isFetchedAfterMount
  return (
    <div className="flex flex-col gap-4">
      <InfoBox>{t('apps.settings.description')}</InfoBox>
      {installed.length === 0 ? (
        <p className="px-1 text-sm text-muted-foreground">{t('apps.settings.empty')}</p>
      ) : (
        <SortableList
          items={installed}
          className="flex flex-col gap-2"
          disabled={dragDisabled}
          onReorder={onReorder}
          renderItem={(app, handle) => renderRow(app, dragDisabled ? undefined : handle)}
        />
      )}
      {available.length > 0 && (
        <section className="flex flex-col gap-2">
          <h2 className="px-1 text-xs uppercase text-muted-foreground">{t('apps.settings.available')}</h2>
          {available.map((app) => (
            <div key={app.id} className="flex items-center gap-3 rounded-lg bg-econumo-card px-3 py-2.5">
              <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
              <span className="flex min-w-0 flex-1 flex-col">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate text-sm">{app.name}</span>
                  <Badge variant="secondary" className="shrink-0">
                    {t('apps.settings.official')}
                  </Badge>
                </span>
                {app.description && <span className="truncate text-xs text-muted-foreground">{app.description}</span>}
              </span>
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

function ListLoader() {
  return (
    <div className="flex justify-center py-6">
      <CoinLoader />
    </div>
  )
}
