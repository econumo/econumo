import { useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { Check, Copy, Plug } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InfoBox } from '@/components/InfoBox'
import { RouterPage } from '@/app/router-pages'
import { useOnline } from '@/hooks/useOnline'
import type { ConnectedAppDto } from '@/api/dto/authserver'
import { DesktopAiConnect } from '@/features/desktop/DesktopAiConnect'
import { appsAvailable, isDesktop, mcpUrl } from '@/lib/config'
import { copyText } from '@/lib/clipboard'
import { formatDate } from '@/lib/datetime'
import { parseUtcDateTime, relativeTime } from '@/features/settings/securityFormat'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useAppList, useAppUninstall } from '@/features/apps/queries'
import { appActivityHref } from '@/features/apps/activity/links'
import { groupConnectedApps, type ConnectedEntry } from './groupConnectedApps'
import { useConnectedApps, useRevokeConnectedApp } from './queries'

type AppEntry = Extract<ConnectedEntry, { kind: 'app' }>

export function ConnectedAppsPage() {
  return isDesktop() ? <DesktopConnectedAppsPage /> : <ServerConnectedAppsPage />
}

function DesktopConnectedAppsPage() {
  const { t } = useTranslation()
  return (
    <SettingsShell
      title={t('authserver.apps.title')}
      backTo={RouterPage.SETTINGS_PROFILE}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE },
      ]}
    >
      <div className="max-w-md py-2">
        <DesktopAiConnect />
      </div>
    </SettingsShell>
  )
}

function ServerConnectedAppsPage() {
  const { t } = useTranslation()
  const appsQuery = useConnectedApps()
  const { data: apps } = appsQuery
  const offline = useUnavailableOffline(appsQuery)
  const revoke = useRevokeConnectedApp()
  const online = useOnline()
  const [confirmRevoke, setConfirmRevoke] = useState<ConnectedAppDto | null>(null)
  const { data: appList } = useAppList()
  const uninstall = useAppUninstall()
  const [confirmUninstall, setConfirmUninstall] = useState<AppEntry | null>(null)
  const [copied, setCopied] = useState(false)

  const address = mcpUrl()

  const copy = () => {
    void copyText(address).then(setCopied)
  }

  return (
    <SettingsShell
      title={t('authserver.apps.title')}
      backTo={RouterPage.SETTINGS_PROFILE}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE },
      ]}
    >
      <InfoBox>{t('authserver.apps.description')}</InfoBox>

      <div className="flex max-w-md flex-col gap-2 py-2">
        {offline ? <OfflineUnavailable /> : null}
        {apps && apps.length === 0 ? (
          <div className="flex flex-col gap-3 px-1">
            <p className="text-sm text-muted-foreground">{t('authserver.apps.empty')}</p>
            {address ? (
              <>
                <div className="flex items-center gap-2 rounded-lg bg-econumo-card px-3 py-2">
                  <code className="min-w-0 flex-1 break-all text-xs">{address}</code>
                  <Button type="button" size="sm" variant="secondary" onClick={copy}>
                    {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
                    {copied ? t('authserver.apps.copied') : t('authserver.apps.copy')}
                  </Button>
                </div>
                <p className="text-xs text-muted-foreground">{t('authserver.apps.howTo')}</p>
              </>
            ) : (
              <p className="text-xs text-muted-foreground">{t('authserver.apps.unavailable')}</p>
            )}
          </div>
        ) : null}
        {groupConnectedApps(apps ?? []).map((entry) =>
          entry.kind === 'app' ? (
            <div
              key={`client-${entry.clientId}`}
              data-testid={`connected-app-client-${entry.clientId}`}
              className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-3"
            >
              <Plug className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <ClientName name={entry.clientName} isGlobal={entry.isGlobal} />
                <span className="truncate text-xs text-muted-foreground">{t('apps.connected.embedded')}</span>
                <GrantDates createdAt={entry.createdAt} lastUsedAt={entry.lastUsedAt} />
                <ActivityLink clientId={entry.clientId} />
              </div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="shrink-0 text-destructive hover:text-destructive"
                disabled={!online || uninstall.isPending}
                onClick={() => setConfirmUninstall(entry)}
              >
                {t('apps.app.uninstall')}
              </Button>
            </div>
          ) : (
            <div
              key={entry.grant.id}
              data-testid={`connected-app-${entry.grant.id}`}
              className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-3"
            >
              <Plug className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <ClientName name={entry.grant.clientName} isGlobal={entry.grant.isGlobal} />
                <span className="truncate text-xs text-muted-foreground">
                  {entry.grant.isLoopback
                    ? t('authserver.apps.loopback')
                    : t('authserver.apps.returnsTo', { host: entry.grant.redirectHost })}
                </span>
                <GrantDates createdAt={entry.grant.createdAt} lastUsedAt={entry.grant.lastUsedAt} />
                <ActivityLink clientId={entry.grant.clientId} />
              </div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="shrink-0 text-econumo-link"
                disabled={!online}
                onClick={() => setConfirmRevoke(entry.grant)}
              >
                {t('authserver.apps.revoke')}
              </Button>
            </div>
          ),
        )}
      </div>

      <ConfirmDialog
        open={confirmRevoke !== null}
        onClose={() => setConfirmRevoke(null)}
        onConfirm={() => {
          if (confirmRevoke) {
            revoke.mutate(confirmRevoke.id)
          }
          setConfirmRevoke(null)
        }}
        question={t('authserver.apps.revokeConfirm', { name: confirmRevoke?.clientName ?? '' })}
        confirmLabel={t('authserver.apps.revoke')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
      <ConfirmDialog
        open={confirmUninstall !== null}
        onClose={() => setConfirmUninstall(null)}
        onConfirm={() => {
          if (confirmUninstall) {
            const access = appList?.find((a) => a.id === confirmUninstall.clientId)?.access
            uninstall.mutate(
              access
                ? { id: confirmUninstall.clientId, isGlobal: confirmUninstall.isGlobal, access }
                : { id: confirmUninstall.clientId, isGlobal: confirmUninstall.isGlobal },
            )
          }
          setConfirmUninstall(null)
        }}
        question={t('apps.app.uninstallConfirm', { name: confirmUninstall?.clientName ?? '' })}
        title={t('apps.app.uninstall')}
        confirmLabel={t('apps.app.uninstall')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}

function ClientName({ name, isGlobal }: { name: string; isGlobal: boolean }) {
  const { t } = useTranslation()
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="truncate text-sm">{name}</span>
      {isGlobal && (
        <Badge variant="secondary" className="shrink-0">
          {t('authserver.apps.official')}
        </Badge>
      )}
    </div>
  )
}

function GrantDates({ createdAt, lastUsedAt }: { createdAt: string; lastUsedAt: string }) {
  const { t, i18n } = useTranslation()
  return (
    <span className="text-xs text-muted-foreground">
      {t('authserver.apps.connected', { date: formatDate(parseUtcDateTime(createdAt)) })}
      {' · '}
      {t('authserver.apps.lastUsed', {
        when: relativeTime(lastUsedAt, { lang: i18n.language, justNow: t('common.date.just_now') }),
      })}
    </span>
  )
}

// The activity page is part of the apps feature, so with apps off (or the OAuth server off) there is nothing to link to.
function ActivityLink({ clientId }: { clientId: string }) {
  const { t } = useTranslation()
  if (!appsAvailable()) {
    return null
  }
  return (
    <Link to={appActivityHref(clientId)} className="w-fit text-xs text-econumo-link hover:underline">
      {t('apps.activity.link')}
    </Link>
  )
}
