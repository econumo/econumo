import { useEffect, useId, useRef, useState, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { OPTIONAL_APP_PERMISSIONS, orderedPermissions, type AppDto, type AppNotificationSettingsDto, type AppPermission } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { OfflineNotice } from '@/components/OfflineNotice'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { isAnsweredByApiClient } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { AppAccessList } from './AppAccessList'
import { AppAddress, AppIdentity } from './AppIdentity'
import { AppViewBody } from './AppViewBody'
import { awaitsApproval, useAppView } from './useAppView'
import { appGranted, appNotificationSettings, appPermissions, isUsableNow, useSetAppNotifications, useSetAppPermissions } from './queries'

interface AppSettingsDialogProps {
  appId: string
  onClose: () => void
  // Opened from the app's own header.
  inApp?: boolean
}

export function AppSettingsDialog({ appId, onClose, inApp = false }: AppSettingsDialogProps): JSX.Element {
  const { t } = useTranslation()
  const online = useOnline()
  const view = useAppView(appId)
  const app = view.available && !view.sessionChanged ? view.app : undefined
  // A close steps back in history, so it must happen once: a Save that
  // succeeds can land after the X, Escape or Cancel already closed.
  const closed = useRef(false)
  const close = () => {
    if (!closed.current) {
      closed.current = true
      onClose()
    }
  }
  const tracked = useRef(false)
  const shown = app !== undefined
  useEffect(() => {
    if (shown && !tracked.current) {
      tracked.current = true
      trackEvent(METRICS.APP_SETTINGS_VIEW, { inApp })
    }
  }, [shown, inApp])

  // The consent shows only on the app's own page: here an app waiting for it
  // has its card and description, and nothing to change.
  const unapproved = app !== undefined && awaitsApproval(view, online)
  // The settings only for an app approved now: before the fresh list (or after
  // it failed) an unapproved one shows the body's loader or notice.
  const approved = app !== undefined && app.isInstalled && app.isApproved && !view.forcedApproval
  const showSettings = app !== undefined && (unapproved || approved || !app.isInstalled)
  // Opened from a row menu, the first footer button would take focus and show
  // its keyboard ring; the body takes it instead, as no field is waiting.
  const body = useRef<HTMLDivElement>(null)

  // The switches are a draft until Save; only the changed ones are kept, so a
  // poll that brings another device's change shows through the rest.
  const save = useSetAppNotifications()
  const [draft, setDraft] = useState<Partial<AppNotificationSettingsDto>>({})
  const listUsable = isUsableNow(view.query, online)
  const editsNotifications = app !== undefined && approved && appGranted(app).includes('notifications')
  const switches = app === undefined ? null : { ...appNotificationSettings(app), ...draft }

  const onSave = () => {
    if (app === undefined || switches === null) {
      return
    }
    const server = appNotificationSettings(app)
    if (switches.send === server.send && switches.dot === server.dot) {
      close()
      return
    }
    // Both values are posted: the one left alone is the server's, not a copy
    // another device has changed since.
    save.mutate({ id: app.id, send: switches.send, dot: switches.dot }, { onSuccess: close })
  }

  let footer: JSX.Element | undefined
  if (editsNotifications) {
    footer = (
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" onClick={close}>
          {t('common.button.cancel.label')}
        </Button>
        <Button type="button" disabled={!online || !listUsable || save.isPending} onClick={onSave}>
          {t('common.button.save.label')}
        </Button>
      </div>
    )
  } else if (approved || unapproved) {
    footer = (
      <Button type="button" variant="secondary" className="h-11 w-full" onClick={close}>
        {t('common.button.close.label')}
      </Button>
    )
  }

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      scrollBody
      noFieldFocus
      initialFocus={body}
      onOpenChange={(open) => !open && close()}
      title={t('apps.page.settings')}
      footer={footer}
    >
      <div ref={body} tabIndex={-1} className="flex flex-col gap-4 outline-none">
        <OfflineNotice />
        {app && <AppIdentity app={app} />}
        {app && !app.isGlobal && <AppAddress origin={app.origin} />}
        {app && showSettings && <AppSettingsBody app={app} approved={approved} usable={listUsable} />}
        {editsNotifications && switches !== null && (
          <AppNotificationSwitches
            values={switches}
            disabled={!listUsable || save.isPending}
            failed={save.isError && !isAnsweredByApiClient(save.error)}
            onChange={(change) => setDraft((prev) => ({ ...prev, ...change }))}
          />
        )}
        <AppViewBody view={view} onNotNow={close} offline={null} withFrame={false} />
      </div>
    </ResponsiveDialog>
  )
}

function AppSettingsBody({ app, approved, usable }: { app: AppDto; approved: boolean; usable: boolean }) {
  const { t } = useTranslation()
  const online = useOnline()
  const save = useSetAppPermissions()
  // The list as rendered: a name this build does not know is neither shown nor sent.
  const permissions = orderedPermissions(appPermissions(app))
  // While a change is on its way the switch shows it; a failure turns it back.
  const granted = save.isPending && save.variables.id === app.id ? save.variables.grant : appGranted(app)
  const onToggle = (permission: AppPermission, on: boolean) => {
    if (!online || save.isPending) {
      return
    }
    const grant = OPTIONAL_APP_PERMISSIONS.filter((p) => permissions.includes(p) && (p === permission ? on : granted.includes(p)))
    save.mutate({ id: app.id, permissions, grant })
  }
  return (
    <>
      {app.description && <p className="px-1 text-sm [overflow-wrap:anywhere]">{app.description}</p>}
      {/* An approved app's permissions equal its approved snapshot: the server calls it approved only then. */}
      {approved && (
        <AppAccessList
          permissions={permissions}
          granted={granted}
          onToggle={onToggle}
          switchesDisabled={!online || !usable || save.isPending}
        />
      )}
      {approved && save.isError && !isAnsweredByApiClient(save.error) && (
        <p role="alert" className="px-1 text-xs text-destructive">{t('apps.permission.saveFailed')}</p>
      )}
      {approved && app.approvedByOperator && (
        <p data-testid="app-approved-by-operator" className="px-1 text-xs text-muted-foreground">{t('apps.settings.approvedByOperator')}</p>
      )}
    </>
  )
}

function AppNotificationSwitches({ values, disabled, failed, onChange }: {
  values: AppNotificationSettingsDto
  disabled: boolean
  failed: boolean
  onChange: (change: Partial<AppNotificationSettingsDto>) => void
}) {
  const { t } = useTranslation()
  const labelId = useId()
  const rows = [
    { id: 'app-notify-send', label: t('apps.app.notifySend'), hint: t('apps.app.notifySendHint'), checked: values.send, change: (next: boolean) => ({ send: next }) },
    { id: 'app-notify-dot', label: t('apps.app.notifyDot'), hint: t('apps.app.notifyDotHint'), checked: values.dot, change: (next: boolean) => ({ dot: next }) },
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
            onCheckedChange={(next) => onChange(row.change(next))}
          />
        </div>
      ))}
      {failed && <p role="alert" className="px-1 text-xs text-destructive">{t('apps.app.notifyFailed')}</p>}
    </div>
  )
}
