import { ChevronDown, EyeOff, MoreVertical, Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { AccountDto } from '@/api/dto/account'
import type { RecurringDto } from '@/api/dto/recurring'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InfoBox } from '@/components/InfoBox'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { useOnline } from '@/hooks/useOnline'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useIsCompact } from '@/hooks/useIsCompact'
import { RouterPage } from '@/app/router-pages'
import { useUiStore } from '@/app/uiStore'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useCategories, useLabels, usePayees, useTags } from '@/features/classifications/queries'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { TransactionRow } from '@/features/transactions/TransactionRow'
import { hiddenFolderAccountIds } from '@/features/transactions/useTransactionForm'
import { useUserData } from '@/features/user/queries'
import { dayKey, formatShortDay, formatShortInstantDay, isFuture } from '@/lib/datetime'
import { pluralPick } from '@/lib/plural'
import { cn } from '@/lib/utils'
import { recurringAsTransaction } from './asTransaction'
import { isCompletedRecurring, useCompleteRecurring, useDeleteRecurring, useRecurring, useUncompleteRecurring } from './queries'

export function RecurringSettingsPage() {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const isCompact = useIsCompact()
  const { data: recurring = [] } = useRecurring()
  const { data: accounts } = useAccounts()
  const { data: folders } = useFolders()
  const { data: categories } = useCategories()
  const { data: payees } = usePayees()
  const { data: tags } = useTags()
  const { data: labels } = useLabels()
  const { data: user } = useUserData()
  const openRecurringModal = useUiStore((s) => s.openRecurringModal)
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const deleteRecurring = useDeleteRecurring()
  const completeRecurring = useCompleteRecurring()
  const uncompleteRecurring = useUncompleteRecurring()
  const [deleteTarget, setDeleteTarget] = useState<RecurringDto | null>(null)
  const [completeTarget, setCompleteTarget] = useState<RecurringDto | null>(null)
  const [openMenuId, setOpenMenuId] = useState<string | null>(null)
  const [completedOpen, setCompletedOpen] = useState(false)
  // compact rows open a bottom-sheet action menu instead of the tiny kebab
  const [sheetItem, setSheetItem] = useState<RecurringDto | null>(null)

  const scheduleLabel = (rt: RecurringDto) => t(`recurring.schedule.${rt.schedule}`)
  const accountOf = (rt: RecurringDto) => accounts?.find((a) => a.id === rt.accountId)
  const asTransaction = (rt: RecurringDto) => recurringAsTransaction(rt, { accounts, categories, payees, tags, labels })
  // menu/sheet headings and aria labels still need a plain-text name; the row
  // itself derives its own title from the shaped transaction
  const title = (rt: RecurringDto) =>
    rt.description ||
    payees?.find((p) => p.id === rt.payeeId)?.name ||
    categories?.find((c) => c.id === rt.categoryId)?.name ||
    scheduleLabel(rt)
  const canChangeRecurring = (rt: RecurringDto): boolean => {
    const account = accountOf(rt)
    if (!account) {
      return false
    }
    const myRole = account.sharedAccess.find((access) => access.user.id === user?.id)?.role
    return account.owner.id === user?.id || myRole === 'admin' || myRole === 'user'
  }

  const post = (rt: RecurringDto) => openTransactionModal({ postRecurring: rt })
  const edit = (rt: RecurringDto) => openRecurringModal({ recurring: rt })
  const uncomplete = (rt: RecurringDto) => uncompleteRecurring.mutate(rt.id)

  const active = recurring.filter((rt) => !isCompletedRecurring(rt))
  // newest completion first (the wire datetime format sorts lexicographically)
  const completed = recurring
    .filter(isCompletedRecurring)
    .sort((a, b) => (b.completedAt as string).localeCompare(a.completedAt as string) || a.id.localeCompare(b.id))

  // Within a group, soonest next payment first.
  const sortGroup = (items: RecurringDto[]) =>
    [...items].sort((a, b) => a.nextPaymentAt.localeCompare(b.nextPaymentAt) || a.id.localeCompare(b.id))
  // Grouped by account, in the account list's own order; templates on an
  // account the caller can't see trail behind under the hidden-name label.
  const byAccount = new Map<string, RecurringDto[]>()
  for (const rt of active) {
    byAccount.set(rt.accountId, [...(byAccount.get(rt.accountId) ?? []), rt])
  }
  const knownIds = new Set((accounts ?? []).map((a) => a.id))
  const hiddenAccountIds = hiddenFolderAccountIds(accounts ?? [], folders ?? [])
  const groups = [
    ...(accounts ?? [])
      .filter((a) => byAccount.has(a.id))
      .map((a) => ({ key: a.id, label: a.name, hidden: hiddenAccountIds.has(a.id), items: sortGroup(byAccount.get(a.id) as RecurringDto[]) })),
    ...[...byAccount.entries()]
      .filter(([id]) => !knownIds.has(id))
      .map(([id, items]) => ({ key: id, label: t('accounts.account.name_hidden'), hidden: false, items: sortGroup(items) })),
  ]

  const createLabel = t('settings.recurring.create')

  const renderRow = (rt: RecurringDto) => {
    const canChange = canChangeRecurring(rt)
    const isCompleted = isCompletedRecurring(rt)
    return (
      <div
        key={rt.id}
        data-testid={`recurring-${rt.id}`}
        /* padding comes from TransactionRow, exactly as on the account page,
           so the two lists sit on the same grid */
        className={`flex items-start rounded-md ${isCompact ? 'active:bg-accent' : 'cursor-pointer hover:bg-accent'}`}
        onClick={() => (isCompact ? setSheetItem(rt) : setOpenMenuId(rt.id))}
      >
        {/* the same row the account list renders, so a template looks like
            the transaction it will become. The schedule and next-payment
            date are deliberately not repeated here — they live in the
            preview and the edit form. */}
        <div className="min-w-0 flex-1">
          {accountOf(rt) ? (
            <TransactionRow
              transaction={asTransaction(rt)}
              pageAccount={accountOf(rt) as AccountDto}
              dimmed={false}
              titleNote={
                rt.endsAt && !isCompleted
                  ? `${scheduleLabel(rt)} · ${t('recurring.until', { date: formatShortDay(rt.endsAt, i18n.language) })}`
                  : scheduleLabel(rt)
              }
              amountNote={
                isCompleted ? (
                  <span data-testid={`recurring-ended-${rt.id}`}>
                    {t('recurring.ended', { date: formatShortInstantDay(rt.completedAt as string, i18n.language) })}
                  </span>
                ) : (
                  /* a past next payment means the template is due — post or skip it */
                  <span data-testid={`recurring-next-${rt.id}`} className={isFuture(rt.nextPaymentAt) ? undefined : 'text-destructive'}>
                    {dayKey(rt.nextPaymentAt)}
                  </span>
                )
              }
            />
          ) : null}
        </div>
        {!isCompact ? (
          <DropdownMenu open={openMenuId === rt.id} onOpenChange={(open) => setOpenMenuId(open ? rt.id : null)}>
            <DropdownMenuTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="mt-0.5"
                aria-label={`actions ${title(rt)}`}
                onClick={(e) => e.stopPropagation()}
              >
                <MoreVertical className="size-4" />
              </Button>
            </DropdownMenuTrigger>
            {/* portaled content still bubbles React clicks to the row — don't reopen the menu */}
            <DropdownMenuContent align="end" onClick={(e) => e.stopPropagation()}>
              {isCompleted ? null : (
                <DropdownMenuItem disabled={!canChange || !online} onSelect={() => post(rt)}>
                  {t('recurring.preview.post')}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem disabled={!canChange || !online} onSelect={() => edit(rt)}>
                {t('common.button.edit.label')}
              </DropdownMenuItem>
              {isCompleted ? (
                <DropdownMenuItem disabled={!canChange || !online} onSelect={() => uncomplete(rt)}>
                  {t('recurring.uncomplete')}
                </DropdownMenuItem>
              ) : (
                <DropdownMenuItem disabled={!canChange || !online} onSelect={() => setCompleteTarget(rt)}>
                  {t('recurring.complete')}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem variant="destructive" disabled={!canChange || !online} onSelect={() => setDeleteTarget(rt)}>
                {t('common.button.delete.label')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null}
      </div>
    )
  }

  const sheetDisabled = !online || !sheetItem || !canChangeRecurring(sheetItem)
  const sheetCompleted = sheetItem !== null && isCompletedRecurring(sheetItem)

  return (
    <SettingsShell
      title={t('settings.recurring.header')}
      backTo={RouterPage.SETTINGS}
      actions={
        isCompact ? (
          <Button type="button" size="icon" aria-label={createLabel} title={createLabel} data-testid="recurring-create" disabled={!online} onClick={() => openRecurringModal({})}>
            <Plus className="size-4" />
          </Button>
        ) : (
          <Button type="button" size="sm" data-testid="recurring-create" disabled={!online} onClick={() => openRecurringModal({})}>
            <Plus className="size-4" />
            {createLabel}
          </Button>
        )
      }
    >
      <InfoBox>{t('settings.recurring.info')}</InfoBox>
      {recurring.length === 0 ? (
        <p className="px-1 py-2 text-sm text-muted-foreground">{t('settings.recurring.empty')}</p>
      ) : (
        groups.map((group) => (
          <div key={group.key}>
            {/* the rows themselves never name the account, so the caption is
                informative even when a single group is visible */}
            <div className="mt-2 mb-1 flex items-center gap-3 px-1 pt-3 first:mt-0">
              <span className="text-sm font-semibold uppercase tracking-wide">{group.label}</span>
              {group.hidden ? (
                <span className="flex shrink-0 items-center gap-1 text-xs text-muted-foreground">
                  <EyeOff className="size-3.5" aria-hidden />
                  {t('search.hidden_folder')}
                </span>
              ) : null}
              <span className="h-px flex-1 bg-border" aria-hidden="true" />
            </div>
            {group.items.map(renderRow)}
          </div>
        ))
      )}

      {completed.length > 0 ? (
        <Collapsible open={completedOpen} onOpenChange={setCompletedOpen} className="mt-4">
          <CollapsibleTrigger className="flex items-center gap-1.5 px-1 py-2 text-sm text-muted-foreground hover:text-foreground">
            {pluralPick(t('settings.recurring.completed_block'), completed.length, i18n.language)}
            <ChevronDown className={cn('size-4 transition-transform', completedOpen && 'rotate-180')} aria-hidden="true" />
          </CollapsibleTrigger>
          <CollapsibleContent>{completed.map(renderRow)}</CollapsibleContent>
        </Collapsible>
      ) : null}

      {/* compact tap-on-row action sheet */}
      <ResponsiveDialog open={sheetItem !== null} onOpenChange={(open) => !open && setSheetItem(null)} title={sheetItem ? title(sheetItem) : ''}>
        <div className="flex flex-col gap-2 [&_button]:h-11">
          {sheetCompleted ? null : (
            <Button
              type="button"
              disabled={sheetDisabled}
              onClick={() => {
                if (sheetItem) {
                  post(sheetItem)
                }
                setSheetItem(null)
              }}
            >
              {t('recurring.preview.post')}
            </Button>
          )}
          <Button
            type="button"
            variant="outline"
            disabled={sheetDisabled}
            onClick={() => {
              if (sheetItem) {
                edit(sheetItem)
              }
              setSheetItem(null)
            }}
          >
            {t('common.button.edit.label')}
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={sheetDisabled}
            onClick={() => {
              if (sheetItem) {
                if (sheetCompleted) {
                  uncomplete(sheetItem)
                } else {
                  setCompleteTarget(sheetItem)
                }
              }
              setSheetItem(null)
            }}
          >
            {sheetCompleted ? t('recurring.uncomplete') : t('recurring.complete')}
          </Button>
          <Button
            type="button"
            variant="outline"
            className="text-destructive hover:text-destructive"
            disabled={sheetDisabled}
            onClick={() => {
              setDeleteTarget(sheetItem)
              setSheetItem(null)
            }}
          >
            {t('common.button.delete.label')}
          </Button>
        </div>
      </ResponsiveDialog>

      <ConfirmDialog
        open={completeTarget !== null}
        onClose={() => setCompleteTarget(null)}
        onConfirm={() => {
          if (completeTarget) {
            completeRecurring.mutate(completeTarget.id, { onSettled: () => setCompleteTarget(null) })
          }
        }}
        title={t('recurring.complete_confirm.title')}
        question={t('recurring.complete_confirm.body')}
        confirmLabel={t('recurring.complete_confirm.confirm')}
        cancelLabel={t('common.button.cancel.label')}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) {
            deleteRecurring.mutate(deleteTarget.id, { onSettled: () => setDeleteTarget(null) })
          }
        }}
        question={t('settings.recurring.delete_question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}
