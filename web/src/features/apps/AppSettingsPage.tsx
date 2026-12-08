import { useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useOnline } from '@/hooks/useOnline'
import { AppLogo } from './AppLogo'
import { AppViewBody } from './AppViewBody'
import { originHost } from './protocol'
import { useAppView } from './useAppView'
import { useAppUninstall, useAppUpdate } from './queries'

export function AppSettingsPage(): JSX.Element {
  const { appId = '' } = useParams()
  return <AppSettingsView key={appId} appId={appId} />
}

function AppSettingsView({ appId }: { appId: string }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const view = useAppView(appId)
  const app = view.available && !view.sessionChanged ? view.app : undefined
  // Owned here, not by the header: the refetch the uninstall waits for drops
  // the app from the list and unmounts the header before the mutation settles.
  const uninstall = useAppUninstall()
  const queryClient = useQueryClient()

  const onUninstall = (target: AppDto) => {
    uninstall.mutate(
      { id: target.id, isGlobal: target.isGlobal, access: target.access },
      {
        onSuccess: () => {
          // If the list refetch failed, the cache still lists the app as
          // installed; Settings > Apps must not show it that way.
          queryClient.setQueryData<AppDto[]>(queryKeys.apps, (apps) => apps && withoutInstalled(apps, target))
          void navigate(RouterPage.SETTINGS_APPS)
        },
      },
    )
  }

  return (
    <SettingsShell
      wide
      title={app?.name ?? t('apps.settings.title')}
      backTo={RouterPage.SETTINGS_APPS}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('apps.settings.title'), to: RouterPage.SETTINGS_APPS },
      ]}
    >
      <div className="flex min-h-0 flex-1 flex-col gap-3">
        {app && <AppSettingsHeader app={app} uninstalling={uninstall.isPending} onUninstall={() => onUninstall(app)} />}
        <AppViewBody
          view={view}
          surface="settings"
          onNotNow={() => void navigate(RouterPage.SETTINGS_APPS)}
          offline={null}
          frameClassName="min-h-[480px] flex-1 overflow-hidden rounded-lg border"
        />
      </div>
    </SettingsShell>
  )
}

function withoutInstalled(apps: AppDto[], target: AppDto): AppDto[] {
  if (!target.isGlobal) {
    return apps.filter((a) => a.id !== target.id)
  }
  return apps.map((a) => (a.id === target.id ? { ...a, isInstalled: false, isApproved: false } : a))
}

function AppSettingsHeader({ app, uninstalling, onUninstall }: { app: AppDto; uninstalling: boolean; onUninstall: () => void }) {
  const { t } = useTranslation()
  const online = useOnline()
  const update = useAppUpdate()
  const [confirming, setConfirming] = useState(false)

  return (
    <div className="flex flex-col gap-3 rounded-lg bg-econumo-card p-4 lg:max-w-xl">
      <div className="flex items-center gap-3">
        <AppLogo app={app} className="size-12 rounded-lg" iconClassName="text-3xl text-muted-foreground" />
        <div className="flex min-w-0 flex-col gap-1">
          <p className="truncate text-base">{app.name}</p>
          {app.isGlobal ? (
            <Badge variant="secondary" className="w-fit">
              {t('apps.settings.official')}
            </Badge>
          ) : (
            <p className="truncate text-xs text-muted-foreground">{t('apps.approval.from', { host: originHost(app.origin) })}</p>
          )}
        </div>
      </div>
      {app.description && <p className="text-sm [overflow-wrap:anywhere]">{app.description}</p>}
      <p className="text-sm text-muted-foreground">{t(app.access === 'write' ? 'apps.app.writeAccess' : 'apps.app.readAccess')}</p>
      {app.isInstalled && (
        <div className="flex flex-wrap gap-2">
          <Button asChild variant="secondary" size="sm">
            <Link to={RouterPage.APP(app.id)}>{t('apps.app.open')}</Link>
          </Button>
          {!app.isGlobal && (
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={!online || update.isPending}
              onClick={() => update.mutate(app.id, { onSuccess: () => toast.success(t('apps.app.updated')) })}
            >
              {t('apps.app.checkUpdates')}
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="text-destructive hover:text-destructive"
            disabled={!online || uninstalling}
            onClick={() => setConfirming(true)}
          >
            {t('apps.app.uninstall')}
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false)
          onUninstall()
        }}
        question={t('apps.app.uninstallConfirm', { name: app.name })}
        title={t('apps.app.uninstall')}
        confirmLabel={t('apps.app.uninstall')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </div>
  )
}
