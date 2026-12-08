import { useTranslation } from 'react-i18next'
import type { AppAccess } from '@/api/dto/apps'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { useInteractionArmed } from '@/features/authserver/useInteractionArmed'
import { AppLogo } from './AppLogo'
import { originHost } from './protocol'

export interface AppApprovalFacts {
  name: string
  description: string
  logo: string
  icon: string
  origin: string
  access: AppAccess
  notifications: boolean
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
  onAllow: (facts: AppApprovalFacts) => void
  onNotNow: () => void
}

const primaryButton = 'h-11 w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85'
const secondaryButton = 'h-11 w-full'

function showsNotificationsLine(f: AppApprovalFacts): boolean {
  return f.notifications
}

// The server grants notifications only with this acknowledgement: it must come
// from the facts the screen rendered and the user allowed, never from the DTO.
export function notificationsAcknowledgement(shown: AppApprovalFacts): { notificationsAcknowledged?: true } {
  return showsNotificationsLine(shown) ? { notificationsAcknowledged: true } : {}
}

export function approvalIdentity(f: AppApprovalFacts, language: string): string {
  return JSON.stringify([f.name, f.description, f.logo, f.icon, f.isGlobal, f.origin, f.access, f.notifications, language])
}

export function AppApproval({
  facts,
  allowLabel,
  pending,
  error,
  changed,
  awaitingFacts,
  readonlyNote,
  onAllow,
  onNotNow,
}: AppApprovalProps) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const armed = useInteractionArmed(approvalIdentity(facts, i18n.language))

  return (
    <div className="flex flex-1 items-center justify-center p-4">
      <div className="flex w-full max-w-md flex-col gap-5 rounded-xl border bg-card p-6 text-card-foreground">
        <h1 className="text-sm text-muted-foreground">{t('apps.approval.title')}</h1>
        <div className="flex items-center gap-3">
          <AppLogo app={facts} className="size-12 rounded-lg" iconClassName="text-3xl text-muted-foreground" />
          <div className="flex min-w-0 flex-col gap-1">
            <p className="min-w-0 text-xl font-medium [overflow-wrap:anywhere]">{facts.name}</p>
            {facts.isGlobal ? (
              <Badge variant="secondary" className="w-fit">
                {t('apps.approval.official')}
              </Badge>
            ) : (
              <p className="text-sm text-muted-foreground [overflow-wrap:anywhere]">
                {t('apps.approval.from', { host: originHost(facts.origin) })}
              </p>
            )}
          </div>
        </div>
        {facts.description && <p className="[overflow-wrap:anywhere]">{facts.description}</p>}
        <div className="flex flex-col gap-2 text-sm text-muted-foreground">
          <p>{t(facts.access === 'write' ? 'apps.approval.writeAccess' : 'apps.approval.readAccess')}</p>
          {showsNotificationsLine(facts) && <p data-testid="app-approval-notifications">{t('apps.approval.notifications')}</p>}
          {!facts.isGlobal && <p className="text-xs">{t('apps.approval.unverified')}</p>}
          {readonlyNote && <p>{t('apps.approval.readonly')}</p>}
        </div>
        {changed && <p className="rounded-md bg-amber-500/15 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">{t('apps.approval.changed')}</p>}
        {error && <p className="text-sm text-destructive">{error}</p>}
        <div className="flex flex-col gap-3">
          <Button
            className={primaryButton}
            disabled={pending || !!awaitingFacts || !online || !armed}
            onClick={() => onAllow(facts)}
          >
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
