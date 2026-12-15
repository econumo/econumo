import { ChevronRight, Download, MessageSquare, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { ChevronLeft } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { SignOutDialog } from './SignOutDialog'
import { UserAvatar } from '@/components/UserAvatar'
import { appsAvailable, getVersionLabel, backendHost, isAppleWalletImportEnabled, isDesktop, isFeedbackEnabled, isSimpleFINImportEnabled } from '@/lib/config'
import { useAvailableUpdate } from '@/hooks/useAvailableUpdate'
import { websiteLink } from '@/lib/websiteLink'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useNavigate } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { SEMVER } from '@/lib/version'
import { formatAccessDate } from '@/lib/access'
import { useUserData, useAccessState } from '@/features/user/queries'
import { useOpenBillingPortal } from '@/features/access/useOpenBillingPortal'
import { useFullReload, useFullReloadPending } from '@/features/transactions/useFullReload'
import { useInstallApp } from '@/features/install/useInstallApp'
import { InstallInstructionsDialog } from '@/features/install/InstallInstructionsDialog'
import { useUiStore } from '@/app/uiStore'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useOnline } from '@/hooks/useOnline'
import { useBridgeListFailed } from '@/features/imports/bridgeGate'
import { BridgeListError } from '@/features/imports/BridgeListStatus'
import { bridgeDescriptor, simplefinDescriptor } from '@/features/imports/providers'
import { useBridges } from '@/features/imports/useBridges'

function MenuGroup({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <>
      <p className="px-1 pt-2 text-xs uppercase text-muted-foreground">{label}</p>
      <nav className="flex flex-col gap-2">{children}</nav>
    </>
  )
}

// Vue renders the hub as light-gray card rows in a narrow column
function MenuRow({
  label,
  to,
  onClick,
  disabled,
  trailing,
  accent,
}: {
  label: string
  to?: string
  onClick?: () => void
  disabled?: boolean
  trailing?: React.ReactNode
  // 'hover' tints the row on hover only; 'rest' keeps the accent visible at rest
  accent?: 'hover' | 'rest'
}) {
  const inner = (
    <span
      className={`flex w-full items-center justify-between gap-2 rounded-lg px-4 py-3.5 text-sm ${
        accent === 'rest'
          ? 'bg-primary/10 text-econumo-link hover:bg-primary/15'
          : accent === 'hover'
            ? 'bg-econumo-card hover:bg-primary/10 hover:text-econumo-link'
            : 'bg-econumo-card hover:bg-econumo-hover'
      }`}
    >
      <span>{label}</span>
      {trailing ?? <ChevronRight className="size-4 shrink-0 text-muted-foreground" />}
    </span>
  )
  if (to) {
    return <Link to={to}>{inner}</Link>
  }
  return (
    <button type="button" className="w-full text-left disabled:opacity-60" onClick={onClick} disabled={disabled}>
      {inner}
    </button>
  )
}

export function SettingsPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const { data: user } = useUserData()
  const version = getVersionLabel()
  const update = useAvailableUpdate()
  const access = useAccessState()
  const portal = useOpenBillingPortal()
  const [logoutOpen, setLogoutOpen] = useState(false)
  const fullReload = useFullReload()
  const reloading = useFullReloadPending()
  const install = useInstallApp()
  const openFeedback = useUiStore((s) => s.openFeedback)
  const online = useOnline()
  const bridgeList = useBridges()
  const bridgeListFailed = useBridgeListFailed(bridgeList.query)

  return (
    <div className="flex h-full flex-col gap-3 p-4">
      {isCompact ? (
        <header className="flex items-center gap-2">
          <Button type="button" variant="ghost" size="icon" aria-label="back" onClick={() => navigate(RouterPage.HOME)}>
            <ChevronLeft className="size-5" />
          </Button>
          <h1 className="flex-1 truncate text-lg font-semibold">{t('settings.page.header')}</h1>
        </header>
      ) : (
        <h1 className="text-xl font-semibold">{t('settings.page.header_desktop')}</h1>
      )}
      <OfflineNotice className="max-w-md" />

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="flex max-w-md flex-col gap-2">
          {user ? (
            <div className="flex flex-col gap-2">
              <Link
                to={RouterPage.SETTINGS_PROFILE}
                className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-3 hover:bg-econumo-hover"
              >
                <UserAvatar avatar={user.avatar} size="card" />
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-sm font-medium">{user.name}</span>
                  <span className="truncate text-xs text-muted-foreground">{user.email}</span>
                  <span className="truncate text-xs font-medium text-muted-foreground">{t('user.page.settings.profile.header')}</span>
                </span>
                <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
              </Link>
              <Button type="button" variant="ghost" size="sm" className="self-end" onClick={() => setLogoutOpen(true)}>
                {t('settings.page.logout')}
              </Button>
            </div>
          ) : null}

          {update ? (
            <a
              href={websiteLink(update.url, 'settings-update')}
              target="_blank"
              rel="noreferrer"
              className="flex items-center justify-between gap-2 rounded-lg bg-primary/10 px-4 py-3.5 text-sm font-medium text-econumo-link hover:bg-primary/15"
            >
              <span>{t('settings.update.available', { version: update.version })}</span>
              <ChevronRight className="size-4" />
            </a>
          ) : null}

          {access.billingEnabled ? (
            <MenuGroup label={t('subscription.settings.group')}>
              <MenuRow
                accent={access.state === 'full_access' ? 'hover' : 'rest'}
                label={t('subscription.settings.portal')}
                disabled={portal.disabled}
                onClick={() => {
                  if (!portal.disabled) portal.open()
                }}
                trailing={
                  access.renewing ? (
                    <span className="shrink-0 text-xs text-muted-foreground">
                      {access.renewsAt
                        ? t('subscription.settings.status.renews', { date: formatAccessDate(access.renewsAt, i18n.language) })
                        : t('subscription.settings.status.active')}
                    </span>
                  ) : access.endsAt ? (
                    <span className="shrink-0 text-xs text-econumo-link/80">
                      {t('subscription.settings.status.trial', { date: formatAccessDate(access.endsAt, i18n.language) })}
                    </span>
                  ) : access.state === 'trial' && access.billingSettled ? (
                    <span className="shrink-0 text-xs text-econumo-link/80">
                      {t(access.onTrial ? 'subscription.settings.status.trial_ends' : 'subscription.settings.status.trial', {
                        date: formatAccessDate(access.accessUntil, i18n.language),
                      })}
                    </span>
                  ) : access.state === 'readonly' ? (
                    <span className="shrink-0 text-xs text-destructive">{t('subscription.settings.status.readonly')}</span>
                  ) : undefined
                }
              />
            </MenuGroup>
          ) : null}

          {install.mode ? (
            <MenuRow
              accent="hover"
              label={t('install.menu_item')}
              trailing={<Download className="size-4 shrink-0 text-muted-foreground" />}
              onClick={() => void install.start('settings')}
            />
          ) : null}

          <MenuGroup label={t('settings.page.groups.service')}>
            <MenuRow label={t('settings.accounts.menu_item')} to={RouterPage.SETTINGS_ACCOUNTS} />
            {isDesktop() ? null : <MenuRow label={t('connections.pages.settings.menu_item')} to={RouterPage.SETTINGS_CONNECTIONS} />}
            <MenuRow label={t('budgets.page.settings.menu_item')} to={RouterPage.SETTINGS_BUDGETS} />
            <MenuRow label={t('settings.recurring.menu_item')} to={RouterPage.SETTINGS_RECURRING} />
            {appsAvailable() ? <MenuRow label={t('apps.settings.menuItem')} to={RouterPage.SETTINGS_APPS} /> : null}
          </MenuGroup>

          <MenuGroup label={t('settings.page.groups.classification')}>
            <MenuRow label={t('classifications.categories.pages.settings.menu_item')} to={RouterPage.SETTINGS_CATEGORIES} />
            <MenuRow label={t('classifications.tags.pages.settings.menu_item')} to={RouterPage.SETTINGS_TAGS} />
            <MenuRow label={t('classifications.payees.pages.settings.menu_item')} to={RouterPage.SETTINGS_PAYEES} />
            <MenuRow label={t('classifications.currencies.pages.settings.menu_item')} to={RouterPage.SETTINGS_CURRENCIES} />
          </MenuGroup>

          <MenuGroup label={t('settings.page.groups.data')}>
            <MenuRow label={t('imports.data_page.menu_item')} to={RouterPage.SETTINGS_DATA} />
            {isAppleWalletImportEnabled() ? <MenuRow label={t('imports.apple_wallet.menu_item')} to={RouterPage.SETTINGS_APPLE_WALLET} /> : null}
            {isSimpleFINImportEnabled() ? <MenuRow label={t('imports.simplefin.menu_item', { name: simplefinDescriptor.name })} to={RouterPage.SETTINGS_SIMPLEFIN} /> : null}
            {bridgeList.bridges.map((bridge) => (
              <MenuRow key={bridge.provider} label={t('imports.simplefin.menu_item', { name: bridge.name })} to={bridgeDescriptor(bridge).page} />
            ))}
            {/* rows restored from an earlier visit stay; a failed read must not pass for "no bridges" */}
            {online && bridgeListFailed ? <BridgeListError retry={bridgeList.refetch} /> : null}
            <MenuRow label={t('imports.rules.page.menu_item')} to={RouterPage.SETTINGS_IMPORT_RULES} />
            <MenuRow
              label={t('settings.data.reload_all')}
              trailing={<RefreshCw className={`size-4 shrink-0 text-muted-foreground ${reloading ? 'animate-spin' : ''}`} />}
              onClick={() => void fullReload('settings')}
              disabled={reloading}
            />
          </MenuGroup>

          {isFeedbackEnabled() ? (
            <MenuGroup label={t('feedback.settings.group')}>
              <MenuRow
                label={t('feedback.menu_item')}
                trailing={<MessageSquare className="size-4 shrink-0 text-muted-foreground" />}
                onClick={() => openFeedback('feedback', 'general')}
              />
            </MenuGroup>
          ) : null}
        </div>
      </div>

      <footer className="flex items-center justify-center gap-2 py-1 text-xs text-muted-foreground/60">
        <a
          href={websiteLink('https://econumo.com/', 'settings')}
          target="_blank"
          rel="noreferrer"
          className="transition-colors hover:text-muted-foreground"
        >
          Econumo{SEMVER.test(version) ? ` ${version}` : ''}
        </a>
        <span aria-hidden="true">·</span>
        <a
          href={`${backendHost()}/api/doc`}
          target="_blank"
          rel="noreferrer"
          className="transition-colors hover:text-muted-foreground"
        >
          {t('settings.page.footer.api')}
        </a>
      </footer>

      {install.instructions ? <InstallInstructionsDialog mode={install.instructions} open onClose={install.closeInstructions} /> : null}

      <SignOutDialog open={logoutOpen} onClose={() => setLogoutOpen(false)} />
    </div>
  )
}
