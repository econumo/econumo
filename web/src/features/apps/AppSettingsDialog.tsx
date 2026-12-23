import { useEffect, useRef, type JSX } from 'react'
import { RotateCcw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { orderedPermissions, type AppDto, type AppNotificationSettingsDto, type AppPermission } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { OfflineNotice } from '@/components/OfflineNotice'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { isAnsweredByApiClient } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { AppAccessList } from './AppAccessList'
import { AppMcpSection } from './AppMcpSection'
import { AppNotificationsSection } from './AppNotificationsSection'
import { AppAddress, AppIdentity } from './AppIdentity'
import { AppViewBody } from './AppViewBody'
import type { ResetResult } from './codeReset'
import { awaitsApproval, useAppView } from './useAppView'
import {
  appCodeResettable, appGranted, appNotificationSettings, appPermissions, isUsableNow, useResetApp, useSetAppNotify, useSetAppPermissions,
} from './queries'

interface AppSettingsDialogProps {
  appId: string
  onClose: () => void
  // Opened from the app's own header.
  inApp?: boolean
  // The frame host's reset, which takes the running app away first.
  onReset?: () => Promise<ResetResult>
}

export function AppSettingsDialog({ appId, onClose, inApp = false, onReset }: AppSettingsDialogProps): JSX.Element {
  const { t } = useTranslation()
  const online = useOnline()
  const view = useAppView(appId)
  const app = view.available && !view.sessionChanged ? view.app : undefined
  // A close steps back in history, so it must happen once.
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

  const listUsable = isUsableNow(view.query, online)
  const permissionSave = useSetAppPermissions()
  const notifySave = useSetAppNotify()
  const reset = useResetApp(onReset)
  const resettable = app !== undefined && approved && appCodeResettable(app) && !app.notForServer && !view.notForServer

  const footer = approved || unapproved
    ? (
        <Button type="button" variant="secondary" className="h-11 w-full" onClick={close}>
          {t('common.button.close.label')}
        </Button>
      )
    : undefined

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
        {app && showSettings && <AppSettingsBody app={app} approved={approved} usable={listUsable} save={permissionSave} notifySave={notifySave} />}
        {resettable && (
          <div className="flex flex-col gap-2">
            <button
              type="button"
              className="flex w-full items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5 text-left outline-none transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50"
              aria-labelledby="app-reset-title"
              aria-describedby={view.record !== null ? 'app-reset-hint app-reset-saved-hint' : 'app-reset-hint'}
              disabled={!online || view.listOffline || !listUsable || reset.pending || permissionSave.isPending || notifySave.isPending}
              onClick={() => reset.reset(app)}
            >
              <span className="flex min-w-0 flex-col gap-0.5">
                <span id="app-reset-title" className="text-sm">{t('apps.app.reset')}</span>
                <span className="text-xs text-muted-foreground">
                  <span id="app-reset-hint">{t('apps.app.resetHint')}</span>
                  {view.record !== null && <>{' '}<span id="app-reset-saved-hint">{t('apps.app.resetSavedHint')}</span></>}
                </span>
              </span>
              <RotateCcw className="size-5 shrink-0" aria-hidden="true" />
            </button>
            {reset.failed && <p role="alert" className="px-1 text-xs text-destructive">{t('apps.frame.resetFailed')}</p>}
          </div>
        )}
        <AppViewBody view={view} onNotNow={close} offline={null} withFrame={false} />
      </div>
    </ResponsiveDialog>
  )
}

function AppSettingsBody({ app, approved, usable, save, notifySave }: {
  app: AppDto
  approved: boolean
  usable: boolean
  save: ReturnType<typeof useSetAppPermissions>
  notifySave: ReturnType<typeof useSetAppNotify>
}) {
  const { t } = useTranslation()
  const online = useOnline()
  // The list as rendered: a name this build does not know is neither shown nor sent.
  const permissions = orderedPermissions(appPermissions(app))
  // While a change is on its way its switch shows it; a failure turns it back.
  const saved = appGranted(app)
  const changing = save.isPending && save.variables.id === app.id ? save.variables : undefined
  const granted = changing === undefined
    ? saved
    : [...saved.filter((p) => p !== changing.permission), ...(changing.on ? [changing.permission] : [])]
  const notifyChanging = notifySave.isPending && notifySave.variables.id === app.id ? notifySave.variables : undefined
  const notify: AppNotificationSettingsDto = notifyChanging !== undefined
    ? { send: notifyChanging.send, dot: notifyChanging.dot, status: notifyChanging.status }
    : saved.includes('notifications') ? appNotificationSettings(app) : { send: false, dot: false, status: false }
  const notifyAllowed = notify.send || notify.dot || notify.status
  const busy = save.isPending || notifySave.isPending
  const onToggle = (permission: AppPermission, on: boolean) => {
    if (!online || busy) {
      return
    }
    // One message under the list: the latest attempt's.
    notifySave.reset()
    save.mutate({ id: app.id, permissions, permission, on })
  }
  const onNotifyChange = (next: AppNotificationSettingsDto) => {
    if (!online || busy) {
      return
    }
    save.reset()
    notifySave.mutate({ id: app.id, permissions, ...next })
  }
  const disabled = !online || !usable || busy
  const failed = (save.isError && !isAnsweredByApiClient(save.error)) || (notifySave.isError && !isAnsweredByApiClient(notifySave.error))
  return (
    <>
      {app.description && <p className="px-1 text-sm [overflow-wrap:anywhere]">{app.description}</p>}
      {/* An approved app's permissions equal its approved snapshot: the server calls it approved only then. */}
      {approved && (
        <AppAccessList
          permissions={permissions.filter((p) => p !== 'notifications')}
          granted={granted}
          onToggle={onToggle}
          switchesDisabled={disabled}
        />
      )}
      {approved && permissions.includes('notifications') && (
        <AppNotificationsSection allowed={notifyAllowed} notify={notify} onChange={onNotifyChange} disabled={disabled} />
      )}
      {approved && failed && (
        <p role="alert" className="px-1 text-xs text-destructive">{t('apps.permission.saveFailed')}</p>
      )}
      {approved && app.mcpUrl && <AppMcpSection address={app.mcpUrl} />}
    </>
  )
}
