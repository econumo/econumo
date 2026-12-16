import { useState } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { isOptionalPermission, orderedPermissions, type AppNotificationSettingsDto, type AppPermission, type AppPermissionChoice } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { useInteractionArmed } from '@/features/authserver/useInteractionArmed'
import { AppAccessList } from './AppAccessList'
import { AppLogo } from './AppLogo'
import { originHost } from './protocol'

export interface AppApprovalFacts {
  name: string
  description: string
  logo: string
  icon: string
  origin: string
  permissions: AppPermission[]
  isGlobal: boolean
}

export interface AppApprovalProps {
  facts: AppApprovalFacts
  allowLabel: string
  pending: boolean
  error?: string | null
  changed?: boolean
  awaitingFacts?: boolean
  readonlyNote?: boolean
  // Inside the install popup, which shows the logo, name and address itself.
  embedded?: boolean
  // The popup's footer: an embedded consent renders Not now and Allow there.
  actionsTarget?: HTMLElement | null
  // The permissions as the screen listed them (names this build does not know
  // are not shown, so never sent) and the optional ones the user switched on;
  // notify, the two notification switches when the app asks to notify.
  onAllow: (facts: AppApprovalFacts, choice: AppPermissionChoice, notify?: AppNotificationSettingsDto) => void
  onNotNow: () => void
}

const primaryButton = 'h-11 w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85'
const secondaryButton = 'h-11 w-full'

export function approvalIdentity(f: AppApprovalFacts, language: string): string {
  return JSON.stringify([f.name, f.description, f.logo, f.icon, f.isGlobal, f.origin, orderedPermissions(f.permissions), language])
}

export function AppApproval({
  facts,
  allowLabel,
  pending,
  error,
  changed,
  awaitingFacts,
  readonlyNote,
  embedded,
  actionsTarget,
  onAllow,
  onNotNow,
}: AppApprovalProps) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const shown = orderedPermissions(facts.permissions)
  const identity = approvalIdentity(facts, i18n.language)
  const armed = useInteractionArmed(identity)
  // On until the user turns them off. A switch turned off stays off when the
  // facts change, so a refetch never re-grants what the user declined.
  const [off, setOff] = useState<AppPermission[]>([])
  const [notify, setNotify] = useState<AppNotificationSettingsDto>({ send: true, dot: true })
  const asksNotify = shown.includes('notifications')
  const grant = shown.filter((p) => isOptionalPermission(p) && (p === 'notifications' ? notify.send || notify.dot : !off.includes(p)))
  const onToggle = (permission: AppPermission, on: boolean) => {
    const rest = off.filter((p) => p !== permission)
    setOff(on ? rest : [...rest, permission])
  }
  const allow = () => onAllow(facts, { permissions: shown, grant }, asksNotify ? notify : undefined)

  const source = facts.isGlobal ? t('apps.approval.official') : t('apps.approval.from', { host: originHost(facts.origin) })
  const allowDisabled = pending || !!awaitingFacts || !online || !armed
  const notes = !facts.isGlobal || readonlyNote
  const details = (
    <>
      {facts.description && <p className={embedded ? 'px-1 text-sm [overflow-wrap:anywhere]' : '[overflow-wrap:anywhere]'}>{facts.description}</p>}
      <AppAccessList
        permissions={shown}
        granted={grant}
        onToggle={onToggle}
        notify={notify}
        onNotifyToggle={(change) => setNotify((prev) => ({ ...prev, ...change }))}
        switchesDisabled={pending}
      />
      {notes && (
        <div className={embedded ? 'flex flex-col gap-1 px-1 text-xs text-muted-foreground' : 'flex flex-col gap-2 text-sm text-muted-foreground'}>
          {!facts.isGlobal && <p className="text-xs">{t('apps.approval.unverified')}</p>}
          {readonlyNote && <p>{t('apps.approval.readonly')}</p>}
        </div>
      )}
      {changed && <p className="rounded-md bg-amber-500/15 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">{t('apps.approval.changed')}</p>}
      {error && <p className="text-sm text-destructive">{error}</p>}
    </>
  )

  if (embedded) {
    return (
      <div className="flex flex-col gap-4">
        {details}
        {actionsTarget && createPortal(
          <>
            <Button type="button" variant="secondary" onClick={onNotNow}>
              {t('apps.approval.notNow')}
            </Button>
            <Button type="button" disabled={allowDisabled} onClick={allow}>
              {allowLabel}
            </Button>
          </>,
          actionsTarget,
        )}
      </div>
    )
  }

  return (
    <div className="flex flex-1 items-center justify-center p-4">
      <div className="flex w-full max-w-md flex-col gap-5 rounded-xl border bg-card p-6 text-card-foreground">
        <h1 className="text-sm text-muted-foreground">{t('apps.approval.title')}</h1>
        <div className="flex items-center gap-3">
          <AppLogo app={facts} className="size-12 rounded-lg" iconClassName="text-3xl text-muted-foreground" />
          <div className="flex min-w-0 flex-col gap-1">
            <p className="min-w-0 text-xl font-medium [overflow-wrap:anywhere]">{facts.name}</p>
            <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">{source}</p>
          </div>
        </div>
        {details}
        <div className="flex flex-col gap-3">
          <Button className={primaryButton} disabled={allowDisabled} onClick={allow}>
            {allowLabel}
          </Button>
          <Button variant="secondary" className={secondaryButton} onClick={onNotNow}>
            {t('apps.approval.notNow')}
          </Button>
        </div>
      </div>
    </div>
  )
}
