import { useEffect, useId, useRef, useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { OfflineNotice } from '@/components/OfflineNotice'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { isAnsweredByApiClient } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { AppAccessList } from './AppAccessList'
import { AppLogo } from './AppLogo'
import { AppViewBody } from './AppViewBody'
import { originHost } from './protocol'
import { showsApproval, useAppView } from './useAppView'
import { appNotificationSettings, isUsableNow, useAppUninstall, useAppUpdate, useSetAppNotifications } from './queries'

interface AppSettingsDialogProps {
  appId: string
  onClose: () => void
  onUninstalled: () => void
  // Inside the app Open only closes the popup.
  onOpen?: () => void
  // Inside the app: an Allow here must also clear the page's own refusal.
  onApproved?: () => void
  // An uninstall that succeeds after the popup was left by a history step.
  onUninstalledAway?: () => void
}

export function AppSettingsDialog({ appId, onClose, onUninstalled, onOpen, onApproved, onUninstalledAway }: AppSettingsDialogProps): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const online = useOnline()
  const view = useAppView(appId)
  const app = view.available && !view.sessionChanged ? view.app : undefined
  // Owned here, not by the header: the refetch the uninstall waits for drops
  // the app from the list and unmounts the header before the mutation settles.
  const uninstall = useAppUninstall()
  // A step back must happen once: the dialog's close and an uninstall can both ask.
  const closed = useRef(false)
  const once = (leave: () => void) => () => {
    if (!closed.current) {
      closed.current = true
      leave()
    }
  }
  // While an uninstall is in flight the popup stays: leaving would spend the
  // latch, and its success could no longer move off the uninstalled app.
  const closeOnce = once(onClose)
  const close = () => {
    if (!uninstall.isPending) {
      closeOnce()
    }
  }
  const tracked = useRef(false)
  const shown = app !== undefined
  const inApp = onOpen !== undefined
  useEffect(() => {
    if (shown && !tracked.current) {
      tracked.current = true
      trackEvent(METRICS.APP_SETTINGS_VIEW, { inApp })
    }
  }, [shown, inApp])

  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const approving = app !== undefined && showsApproval(view, online)
  // Open and the settings only for an app approved now: before the fresh list
  // (or after it failed) an unapproved one shows the body's loader or notice.
  const approved = app !== undefined && app.isInstalled && app.isApproved && !view.forcedApproval
  const showSettings = app !== undefined && !approving && (approved || !app.isInstalled)
  // An installed app that is neither approved nor offered for approval (its
  // origin is the shell's, or the popup is offline) must still be removable.
  const uninstallRow = app !== undefined && app.isInstalled && !approved
    && (approving || (view.fresh && view.available && !view.sessionChanged && !view.reloading))
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const [confirming, setConfirming] = useState(false)
  const uninstallDisabled = !online || uninstall.isPending

  const onUninstall = (target: AppDto) => {
    // mutateAsync, not mutate's callbacks: a history Back can unmount the popup
    // while the request runs, and where the user is then decides what follows.
    uninstall.mutateAsync({ id: target.id, isGlobal: target.isGlobal, access: target.access }).then(
      () => (mounted.current ? once(onUninstalled)() : onUninstalledAway?.()),
      () => {},
    )
  }

  let footer: JSX.Element | undefined
  if (approving) {
    // The consent's own Not now / Allow land here, so it keeps its state and arming.
    footer = <div ref={setActions} className={dialogActionsClass} />
  } else if (app && approved) {
    footer = (
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" disabled={uninstallDisabled} onClick={() => setConfirming(true)}>
          {t('apps.app.uninstall')}
        </Button>
        <Button type="button" disabled={uninstall.isPending} onClick={onOpen === undefined ? () => void navigate(RouterPage.APP(app.id)) : once(onOpen)}>
          {t('apps.app.open')}
        </Button>
      </div>
    )
  }

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      scrollBody
      noFieldFocus
      dismissible={!uninstall.isPending}
      onOpenChange={(open) => !open && close()}
      title={t('apps.page.settings')}
      footer={footer}
    >
      <div className="flex flex-col gap-4">
        <OfflineNotice />
        {app && <AppIdentity app={app} />}
        {app && showSettings && <AppSettingsBody key={app.id} app={app} listUsable={isUsableNow(view.query, online)} />}
        <AppViewBody view={view} onNotNow={close} offline={null} withFrame={false} approvalActions={actions} onApproved={onApproved} />
        {uninstallRow && (
          <button type="button" className={cardRowClass} disabled={uninstallDisabled} onClick={() => setConfirming(true)}>
            <span className="text-sm text-destructive">{t('apps.app.uninstall')}</span>
          </button>
        )}
      </div>
      {app && (
        <ConfirmDialog
          open={confirming}
          onClose={() => setConfirming(false)}
          onConfirm={() => {
            setConfirming(false)
            onUninstall(app)
          }}
          question={t('apps.app.uninstallConfirm', { name: app.name })}
          title={t('apps.app.uninstall')}
          confirmLabel={t('apps.app.uninstall')}
          cancelLabel={t('common.button.cancel.label')}
          destructive
        />
      )}
    </ResponsiveDialog>
  )
}

// The edit-account popup's Access control row.
const cardRowClass = 'flex w-full items-center justify-between gap-3 rounded-lg bg-econumo-card px-4 py-2.5 text-left hover:bg-econumo-hover disabled:opacity-50'

function AppIdentity({ app }: { app: AppDto }) {
  const { t } = useTranslation()
  return (
    <div className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-2.5">
      <AppLogo app={app} className="size-8 shrink-0 rounded-md" iconClassName="text-2xl text-muted-foreground" />
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate text-sm">{app.name}</span>
        <span className="truncate text-[11px] text-muted-foreground">
          {app.isGlobal ? t('apps.settings.official') : t('apps.approval.from', { host: originHost(app.origin) })}
        </span>
      </div>
    </div>
  )
}

function AppSettingsBody({ app, listUsable }: { app: AppDto; listUsable: boolean }) {
  const { t } = useTranslation()
  const online = useOnline()
  const update = useAppUpdate()

  return (
    <>
      {app.description && <p className="px-1 text-sm [overflow-wrap:anywhere]">{app.description}</p>}
      {/* An approved app's access and notifications equal its approved snapshot: the server calls it approved only then. */}
      {app.isApproved && <AppAccessList access={app.access} notifications={app.notifications} />}
      {app.isApproved && app.notifications && <AppNotificationSwitches app={app} listUsable={listUsable} />}
      {app.isInstalled && !app.isGlobal && (
        <button
          type="button"
          className={cardRowClass}
          disabled={!online || update.isPending}
          onClick={() => update.mutate(app.id, { onSuccess: () => toast.success(t('apps.app.updated')) })}
        >
          <span className="text-sm">{t('apps.app.checkUpdates')}</span>
        </button>
      )}
    </>
  )
}

function AppNotificationSwitches({ app, listUsable }: { app: AppDto; listUsable: boolean }) {
  const { t } = useTranslation()
  const labelId = useId()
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
    <div role="group" aria-labelledby={labelId} className="flex flex-col gap-2">
      <Label asChild>
        <h3 id={labelId}>{t('apps.app.notifications')}</h3>
      </Label>
      {rows.map((row) => (
        <div key={row.id} className="flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5">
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
      {save.isError && !isAnsweredByApiClient(save.error) && <p role="alert" className="px-1 text-xs text-destructive">{t('apps.app.notifyFailed')}</p>}
    </div>
  )
}
