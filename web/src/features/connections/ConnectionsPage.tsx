import { useState } from 'react'
import { MoreVertical, UserPlus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InfoBox } from '@/components/InfoBox'
import { UserAvatar } from '@/components/UserAvatar'
import type { ConnectionDto, InviteDto } from '@/api/dto/connection'
import { RouterPage } from '@/app/router-pages'
import { apiErrorMessage } from '@/lib/apiError'
import { desktopChannel } from '@/lib/config'
import { accessDaysLeft, deriveAccessState } from '@/lib/access'
import { pluralPick } from '@/lib/plural'
import { useAccessState, useRenewingConnectionIds } from '@/features/user/queries'
import { useOpenBillingPortal } from '@/features/access/useOpenBillingPortal'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { GenerateInviteDialog } from './GenerateInviteDialog'
import { AcceptInviteDialog } from './AcceptInviteDialog'
import { PreviewConnectionDialog } from './PreviewConnectionDialog'
import { useAcceptInvite, useConnections, useDeleteConnection, useGenerateInvite } from './queries'

export function ConnectionsPage() {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const isCompact = useIsCompact()
  const { data: connections = [] } = useConnections({ poll: true })
  const generateInvite = useGenerateInvite()
  const acceptInvite = useAcceptInvite()
  const deleteConnection = useDeleteConnection()
  const { billingEnabled, billingSettled } = useAccessState()
  const renewingIds = useRenewingConnectionIds()
  const portal = useOpenBillingPortal()
  // the Mac App Store window names no subscription; a partner's read-only state is access, not a sale
  const subscriptionTermShown = desktopChannel() !== 'mas'

  const [invite, setInvite] = useState<InviteDto | null>(null)
  const [acceptOpen, setAcceptOpen] = useState(false)
  const [acceptError, setAcceptError] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ConnectionDto | null>(null)
  const [preview, setPreview] = useState<ConnectionDto | null>(null)

  const openAccept = () => {
    setAcceptError(null)
    setAcceptOpen(true)
  }

  const inviteButtons = (
    <>
      <Button type="button" size="sm" disabled={!online} onClick={() => generateInvite.mutate(undefined, { onSuccess: setInvite })}>
        <UserPlus className="size-4" />
        {t('connections.pages.settings.generate_invite')}
      </Button>
      <Button type="button" size="sm" variant="secondary" disabled={!online} onClick={openAccept}>
        {t('connections.pages.settings.accept_invite')}
      </Button>
    </>
  )

  return (
    <SettingsShell
      title={t('connections.pages.settings.header')}
      backTo={RouterPage.SETTINGS}
      actions={isCompact ? undefined : inviteButtons}
    >
      {isCompact ? <div className="mb-3 flex max-w-md flex-wrap gap-2 *:flex-1">{inviteButtons}</div> : null}
      <InfoBox>{t('connections.pages.settings.info')}</InfoBox>
      {connections.length === 0 ? (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('common.list.list_empty')}</p>
      ) : (
        <ul className="flex max-w-md flex-col gap-2">
          {connections.map((connection) => {
            // billing's renewing subscriber reads as full access: nothing is
            // ending; until billing answers, no ending is shown at all
            const derived = deriveAccessState(connection.accessLevel, connection.accessUntil)
            const connState = derived === 'trial' && (!billingSettled || renewingIds.has(connection.user.id)) ? 'full_access' : derived
            const connDays = connState === 'trial' ? accessDaysLeft(connection.accessUntil) : null
            const needsAttention = connState === 'readonly' || (connDays !== null && connDays <= 3)
            return (
              <li key={connection.user.id} className="flex items-start gap-3 rounded-lg bg-econumo-card px-3 py-2 hover:bg-econumo-hover">
                {/* the pay button goes under the person once the two do not fit side by side; the
                    padding lines its text up with the name there, and the person takes it back */}
                <div className="flex min-h-10 min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-2 pl-10.5">
                <button
                  type="button"
                  className="-ml-10.5 flex min-w-0 grow items-center gap-3 text-left"
                  onClick={() => setPreview(connection)}
                >
                  <UserAvatar avatar={connection.user.avatar} size="md" />
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="text-sm wrap-anywhere">
                      {connection.user.name}
                    </span>
                    {connState === 'readonly' || (connState === 'trial' && subscriptionTermShown) ? (
                      <span className={`text-xs ${connState === 'readonly' ? 'text-destructive' : 'text-muted-foreground'}`}>
                        {connState === 'readonly'
                          ? t('subscription.connections.status.readonly')
                          : pluralPick(t('subscription.connections.status.ends'), Math.max(connDays ?? 0, 0), i18n.language)}
                      </span>
                    ) : null}
                  </span>
                </button>
                {billingEnabled && needsAttention ? (
                  <Button type="button" size="sm" variant="secondary" className="h-auto min-h-7 max-w-full shrink py-0.5 text-left whitespace-normal wrap-anywhere" disabled={portal.disabled} onClick={() => portal.open(connection.user.id)}>
                    {t('subscription.connections.pay_for', { name: connection.user.name })}
                  </Button>
                ) : null}
                </div>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button type="button" variant="ghost" size="icon" className="mt-1" aria-label={`connection actions ${connection.user.name}`}>
                      <MoreVertical className="size-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onSelect={() => setPreview(connection)}>{t('common.button.view.label')}</DropdownMenuItem>
                    <DropdownMenuItem variant="destructive" disabled={!online} onSelect={() => setDeleteTarget(connection)}>
                      {t('common.button.delete.label')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </li>
            )
          })}
        </ul>
      )}

      <PreviewConnectionDialog
        open={preview !== null}
        connection={preview}
        onDelete={(userId) => {
          const target = connections.find((c) => c.user.id === userId) ?? null
          setPreview(null)
          setDeleteTarget(target)
        }}
        onClose={() => setPreview(null)}
      />

      <GenerateInviteDialog open={invite !== null} code={invite?.code ?? ''} onClose={() => setInvite(null)} />

      <AcceptInviteDialog
        open={acceptOpen}
        pending={acceptInvite.isPending}
        error={acceptError}
        onSubmit={(code) =>
          acceptInvite.mutate(code, {
            onSuccess: () => {
              setAcceptOpen(false)
              setAcceptError(null)
            },
            onError: (error) => setAcceptError(apiErrorMessage(error)),
          })
        }
        onClose={() => setAcceptOpen(false)}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) {
            deleteConnection.mutate(deleteTarget.user.id, { onSettled: () => setDeleteTarget(null) })
          }
        }}
        question={t('connections.modals.delete_connection.question', { name: deleteTarget?.user.name ?? '' })}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}
