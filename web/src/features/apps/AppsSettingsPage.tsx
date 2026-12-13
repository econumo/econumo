import { useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { useIsRestoring } from '@tanstack/react-query'
import { useNavigate, useParams } from 'react-router'
import { Plus } from 'lucide-react'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { CoinLoader } from '@/components/CoinLoader'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InfoBox } from '@/components/InfoBox'
import { DragGrip, listRowClass } from '@/components/ListRow'
import { RowActionsMenu, RowActionsSheet, type RowAction } from '@/components/RowActions'
import { rowSheetTrigger } from '@/components/rowSheetTrigger'
import { orderByPreview, SortableList, type SortableHandleProps } from '@/components/SortableList'
import { Button } from '@/components/ui/button'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useAccessState } from '@/features/user/queries'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { toastWriteError } from '@/lib/apiError'
import { appsAvailable, isAppInstallByAddressEnabled } from '@/lib/config'
import { AppLogo } from './AppLogo'
import { AppSettingsDialog } from './AppSettingsDialog'
import { APP_SETTINGS_PUSHED, useCloseAppSettings } from './settingsHistory'
import { InstallByAddressDialog } from './InstallByAddress'
import { isShellOrigin, shellOrigins } from './protocol'
import { useAppInstall, useAppList, useAppOrder, useAppUninstall, useAppUpdate } from './queries'

// Serves /settings/apps and /settings/apps/:appId, the list with that app's
// settings popup open over it.
export function AppsSettingsPage(): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { appId } = useParams()
  const available = appsAvailable()
  const toList = () => void navigate(RouterPage.SETTINGS_APPS, { replace: true })
  const closeSettings = useCloseAppSettings(toList)
  const byAddress = available && isAppInstallByAddressEnabled()
  const [installing, setInstalling] = useState(false)

  return (
    <SettingsShell
      title={t('apps.settings.title')}
      backTo={RouterPage.SETTINGS}
      actions={byAddress ? <InstallCustomAppButton onClick={() => setInstalling(true)} /> : undefined}
    >
      {available ? (
        <>
          <AppsSettings byAddress={byAddress} />
          {appId !== undefined && <AppSettingsDialog key={appId} appId={appId} onClose={closeSettings} />}
          {installing && <InstallByAddressDialog onClose={() => setInstalling(false)} />}
        </>
      ) : (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('apps.page.unavailable')}</p>
      )}
    </SettingsShell>
  )
}

// Placed like the Create action of Settings > Categories: an icon in the phone
// header, a labelled button under the desktop title.
function InstallCustomAppButton({ onClick }: { onClick: () => void }) {
  const { t } = useTranslation()
  const isCompact = useIsCompact()
  const online = useOnline()
  const readonly = useAccessState().state === 'readonly'
  const label = t('apps.settings.address.installCustom')
  const disabled = !online || readonly
  return isCompact ? (
    <Button type="button" size="icon" aria-label={label} title={label} disabled={disabled} onClick={onClick}>
      <Plus className="size-4" />
    </Button>
  ) : (
    <Button type="button" size="sm" disabled={disabled} onClick={onClick}>
      <Plus className="size-4" />
      {label}
    </Button>
  )
}

function AppsSettings({ byAddress }: { byAddress: boolean }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const online = useOnline()
  const readonly = useAccessState().state === 'readonly'
  const query = useAppList()
  const restoring = useIsRestoring()
  const order = useAppOrder()
  const install = useAppInstall()
  const update = useAppUpdate()
  const uninstall = useAppUninstall()
  const [preview, setPreview] = useState<string[] | null>(null)
  const [openMenuId, setOpenMenuId] = useState<string | null>(null)
  // compact rows open a bottom-sheet action menu instead of the tiny kebab
  const [sheetApp, setSheetApp] = useState<AppDto | null>(null)
  const [uninstalling, setUninstalling] = useState<AppDto | null>(null)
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

  const actionsFor = (app: AppDto): RowAction[] => {
    const actions: RowAction[] = []
    // Allow only opens the consent: approving needs the facts on screen.
    if (!app.isApproved && !isShellOrigin(app.origin, shellOrigins())) {
      actions.push({ label: t('apps.approval.allow'), onSelect: () => openSettings(app) })
    }
    actions.push({ label: t('settings.page.menu_item'), onSelect: () => openSettings(app) })
    if (!app.isGlobal) {
      actions.push({
        label: t('apps.app.checkUpdates'),
        disabled: !online || update.isPending,
        onSelect: () => update.mutate(app.id, { onSuccess: () => toast.success(t('apps.app.updated')) }),
      })
    }
    actions.push({ label: t('apps.app.uninstall'), destructive: true, disabled: !online || uninstall.isPending, onSelect: () => setUninstalling(app) })
    return actions
  }

  const renderRow = (app: AppDto, handle?: SortableHandleProps) => (
    <div
      className={listRowClass(isCompact, true)}
      onClick={() => (isCompact ? setSheetApp(app) : setOpenMenuId(app.id))}
      {...(isCompact ? rowSheetTrigger(`actions ${app.name}`, () => setSheetApp(app)) : {})}
    >
      <DragGrip label={t('apps.settings.drag')} handle={handle} />
      <AppLogo app={app} className="size-6 rounded" iconClassName="text-xl text-muted-foreground" />
      <AppText app={app} />
      {!isCompact && (
        <RowActionsMenu
          label={`actions ${app.name}`}
          open={openMenuId === app.id}
          onOpenChange={(open) => setOpenMenuId(open ? app.id : null)}
          actions={actionsFor(app)}
        />
      )}
    </div>
  )

  // A reorder is built only from a list this view fetched itself, never from a
  // restored snapshot.
  const dragDisabled = !online || order.isPending || !query.isFetchedAfterMount
  return (
    <div className="flex flex-col gap-3">
      <InfoBox>{t('apps.settings.description')}</InfoBox>
      {/* once for both ways in: the custom app button and the official apps' Install */}
      {readonly && (byAddress || available.length > 0) && <p className="px-1 text-xs text-muted-foreground">{t('apps.settings.address.readonly')}</p>}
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
                disabled={!online || readonly || install.isPending}
                onClick={() => install.mutate({ id: app.id }, { onError: toastWriteError })}
              >
                {t('apps.settings.install')}
              </Button>
            </div>
          ))}
        </section>
      )}
      <RowActionsSheet title={sheetApp?.name ?? ''} actions={sheetApp ? actionsFor(sheetApp) : null} onClose={() => setSheetApp(null)} />
      {uninstalling && (
        <ConfirmDialog
          open
          onClose={() => setUninstalling(null)}
          onConfirm={() => {
            const target = uninstalling
            setUninstalling(null)
            if (!uninstall.isPending) {
              uninstall.mutate({ id: target.id, isGlobal: target.isGlobal, access: target.access })
            }
          }}
          title={t('apps.app.uninstall')}
          question={t('apps.app.uninstallConfirm', { name: uninstalling.name })}
          confirmLabel={t('apps.app.uninstall')}
          cancelLabel={t('common.button.cancel.label')}
          confirmDisabled={!online || uninstall.isPending}
          destructive
        />
      )}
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
