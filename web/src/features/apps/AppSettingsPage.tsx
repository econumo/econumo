import { useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useOnline } from '@/hooks/useOnline'
import { isAnsweredByApiClient } from '@/lib/apiError'
import { AppActivitySection } from './activity/AppActivitySection'
import { AppLogo } from './AppLogo'
import { AppViewBody } from './AppViewBody'
import { originHost } from './protocol'
import { useAppView } from './useAppView'
import { appNotificationSettings, isUsableNow, useAppUninstall, useAppUpdate, useSetAppNotifications } from './queries'

export function AppSettingsPage(): JSX.Element {
  const { appId = '' } = useParams()
  return <AppSettingsView key={appId} appId={appId} />
}

function AppSettingsView({ appId }: { appId: string }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const online = useOnline()
  const view = useAppView(appId)
  const app = view.available && !view.sessionChanged ? view.app : undefined
  // Owned here, not by the header: the refetch the uninstall waits for drops
  // the app from the list and unmounts the header before the mutation settles.
  const uninstall = useAppUninstall()

  const onUninstall = (target: AppDto) => {
    uninstall.mutate(
      { id: target.id, isGlobal: target.isGlobal, access: target.access },
      { onSuccess: () => void navigate(RouterPage.SETTINGS_APPS) },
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
        {app && <AppSettingsHeader key={app.id} app={app} listUsable={isUsableNow(view.query, online)} uninstalling={uninstall.isPending} onUninstall={() => onUninstall(app)} />}
        <AppViewBody
          view={view}
          surface="settings"
          onNotNow={() => void navigate(RouterPage.SETTINGS_APPS)}
          offline={null}
          frameClassName="min-h-[480px] flex-1 overflow-hidden rounded-lg border"
        />
        {view.reloading || view.sessionChanged ? null : <AppActivitySection appId={appId} />}
      </div>
    </SettingsShell>
  )
}

function AppSettingsHeader({ app, listUsable, uninstalling, onUninstall }: { app: AppDto; listUsable: boolean; uninstalling: boolean; onUninstall: () => void }) {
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
      {app.isApproved && app.notifications && <AppNotificationSwitches app={app} listUsable={listUsable} />}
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

function AppNotificationSwitches({ app, listUsable }: { app: AppDto; listUsable: boolean }) {
  const { t } = useTranslation()
  const save = useSetAppNotifications()
  const { send, dot } = appNotificationSettings(app)
  // A change posts both values, so the other one must be the server's, not a
  // kept copy another device has changed since. One save at a time: two in
  // flight would both start from the same values.
  const disabled = !listUsable || save.isPending

  const rows = [
    { id: 'app-notify-send', label: t('apps.app.notifySend'), hint: t('apps.app.notifySendHint'), checked: send, change: (next: boolean) => ({ send: next, dot }) },
    { id: 'app-notify-dot', label: t('apps.app.notifyDot'), hint: t('apps.app.notifyDotHint'), checked: dot, change: (next: boolean) => ({ send, dot: next }) },
  ]

  return (
    <section className="flex flex-col gap-3 rounded-lg border p-3">
      <h2 className="text-xs uppercase text-muted-foreground">{t('apps.app.notifications')}</h2>
      {rows.map((row) => (
        <div key={row.id} className="flex items-center justify-between gap-4">
          <div className="flex min-w-0 flex-col gap-0.5">
            <label htmlFor={row.id} className="text-sm">
              {row.label}
            </label>
            <span id={`${row.id}-hint`} className="text-xs text-muted-foreground">
              {row.hint}
            </span>
          </div>
          <Switch
            id={row.id}
            aria-describedby={`${row.id}-hint`}
            checked={row.checked}
            disabled={disabled}
            onCheckedChange={(next) => save.mutate({ id: app.id, ...row.change(next) })}
          />
        </div>
      ))}
      {save.isError && !isAnsweredByApiClient(save.error) && <p role="alert" className="text-xs text-destructive">{t('apps.app.notifyFailed')}</p>}
    </section>
  )
}
