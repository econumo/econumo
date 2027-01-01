import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { Label } from '@/components/ui/label'
import { EntitySelect } from '@/features/transactions/EntitySelect'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { dialogActionsClass } from '@/components/ResponsiveDialog'
import { UserAvatar } from '@/components/UserAvatar'
import type { Id } from '@/api/types'
import { RouterPage } from '@/app/router-pages'
import { useAcceptAccountAccess, useAccounts, useDeclineAccountAccess, useFolders } from '@/features/accounts/queries'
import { useAppList, useAppListReady } from '@/features/apps/queries'
import { useAcceptBudgetAccess, useDeclineBudgetAccess } from '@/features/budgets/queries'
import { folderForNewAccount } from '@/features/sidebar/sidebarTree'
import { useUpdateDefaultBudget } from '@/features/user/queries'
import type { PendingInvite } from '@/features/connections/pendingInvites'

const NO_FOLDER_OPTION = '__general__'

export function SharingSection({ invites }: { invites: PendingInvite[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const { data: folders } = useFolders()
  const { data: accounts } = useAccounts()
  const appList = useAppList()
  // the default skips a folder that holds only apps, so none is shown before the apps are known
  const defaultKnown = useAppListReady(appList)
  const acceptAccount = useAcceptAccountAccess()
  const declineAccount = useDeclineAccountAccess()
  const acceptBudget = useAcceptBudgetAccess()
  const declineBudget = useDeclineBudgetAccess()
  const updateDefaultBudget = useUpdateDefaultBudget()

  const [folderChoices, setFolderChoices] = useState<Record<Id, string>>({})
  const [declineTarget, setDeclineTarget] = useState<PendingInvite | null>(null)

  const defaultFolderId = defaultKnown ? (folderForNewAccount(folders, accounts, appList.data) ?? '') : ''
  const chosenFolder = (invite: PendingInvite) => folderChoices[invite.id] ?? defaultFolderId

  const accept = (invite: PendingInvite) => {
    if (invite.kind === 'budget') {
      acceptBudget.mutate(invite.id, {
        onSuccess: () => {
          updateDefaultBudget.mutate(invite.id)
          navigate(RouterPage.BUDGET)
        },
      })
      return
    }
    acceptAccount.mutate(
      { accountId: invite.id, folderId: chosenFolder(invite) || undefined },
      {
        onSuccess: () => {
          navigate(RouterPage.ACCOUNT(invite.id))
        },
      },
    )
  }

  const confirmDecline = () => {
    if (!declineTarget) return
    const target = declineTarget
    if (target.kind === 'account') {
      declineAccount.mutate(target.id, { onSettled: () => setDeclineTarget(null) })
    } else {
      declineBudget.mutate(target.id, { onSettled: () => setDeclineTarget(null) })
    }
  }

  return (
    <div className="flex flex-col gap-2">
      {invites.map((invite) => (
        <div key={`${invite.kind}-${invite.id}`} className="flex flex-col gap-3 rounded-lg bg-econumo-card p-3">
          <div className="flex items-center gap-3">
            <UserAvatar avatar={invite.owner.avatar} size="md" />
            <div className="flex min-w-0 flex-col">
              <span className="truncate text-sm font-medium">
                {t('inbox.sharing.invited_you', { name: invite.owner.name })}
              </span>
              <span className="flex flex-wrap items-center gap-x-1 text-xs text-muted-foreground">
                <span>{t(`inbox.sharing.${invite.kind}`)}</span>
                <span>·</span>
                <span className="truncate">{invite.name}</span>
                <span>·</span>
                <span>{t(`connections.${invite.kind}s.roles.${invite.role}`)}</span>
              </span>
            </div>
          </div>

          {invite.kind === 'account' ? (
            <div className="flex flex-col gap-2">
              <Label htmlFor={`sharing-request-folder-${invite.id}`}>
                {t('inbox.sharing.choose_folder')}
              </Label>
              {/* the app's picker, as on a transaction: searchable, a sheet on a phone */}
              <EntitySelect
                id={`sharing-request-folder-${invite.id}`}
                aria-label={t('inbox.sharing.choose_folder')}
                value={chosenFolder(invite) || null}
                onChange={(id) => id && setFolderChoices((prev) => ({ ...prev, [invite.id]: id }))}
                placeholder={defaultKnown ? t('inbox.sharing.general_folder_hint') : undefined}
                options={
                  folders && folders.length > 0
                    ? folders.map((folder) => ({
                        value: folder.id,
                        label: folder.name,
                        // a hidden folder is marked, as on the accounts page, and
                        // says so to a screen reader (the icon is decorative)
                        icon: folder.isVisible === 0 ? 'visibility_off' : undefined,
                        ariaLabel: folder.isVisible === 0 ? `${folder.name}, ${t('search.hidden_folder')}` : undefined,
                      }))
                    : [{ value: NO_FOLDER_OPTION, label: t('inbox.sharing.general_folder_hint'), disabled: true }]
                }
              />
            </div>
          ) : null}

          <div className={dialogActionsClass}>
            <Button type="button" variant="destructive" disabled={!online} onClick={() => setDeclineTarget(invite)}>
              {t('common.button.decline.label')}
            </Button>
            <Button
              type="button"
              disabled={!online || (invite.kind === 'account' && !defaultKnown && !folderChoices[invite.id])}
              onClick={() => accept(invite)}
            >
              {t('common.button.accept.label')}
            </Button>
          </div>
        </div>
      ))}

      <ConfirmDialog
        open={declineTarget !== null}
        onClose={() => setDeclineTarget(null)}
        onConfirm={confirmDecline}
        question={t('inbox.sharing.decline_question', { name: declineTarget?.name ?? '' })}
        confirmLabel={t('common.button.decline.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </div>
  )
}
