import { useEffect, useMemo, useState } from 'react'
import { onlineManager, useQueryClient } from '@tanstack/react-query'
import { formatDate } from '@/lib/datetime'
import { ChevronLeft, GripVertical, MoreVertical, Plus, Settings2 } from 'lucide-react'
import { toast } from 'sonner'
import { useTranslation } from 'react-i18next'
import { useLocation, useNavigate, useParams } from 'react-router'
import type { RecurringDto } from '@/api/dto/recurring'
import { Button } from '@/components/ui/button'
import { SearchInput } from '@/components/SearchInput'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { usePendingOps } from '@/features/pendingWrites/hooks'
import { useUiStore } from '@/app/uiStore'
import { RouterPage } from '@/app/router-pages'
import { queryKeys } from '@/app/queryKeys'
import { useAccounts } from './queries'
import { accountCredit, headerCreditText, kindLabel } from './accountCredit'
import { TransactionHistory } from './TransactionHistory'
import { HeaderBalance } from './HeaderBalance'
import { DayHeading } from './DayHeading'
import { dayTotals } from './dayTotals'
import { HistoryDragProvider, SortableHistoryEntry } from './HistoryDrag'
import { entryKey } from './historyDrop'
import type { HistoryDrop } from './historyDrop'
import { useUserData } from '@/features/user/queries'
import { useDeleteTransaction, useMoveTransaction } from '@/features/transactions/queries'
import { closeWhenHandled, isCompletedRecurring, useDeleteRecurring, usePostRecurring, useRecurring, useSkipRecurring } from '@/features/recurring/queries'
import { ViewRecurringDialog } from '@/features/recurring/ViewRecurringDialog'
import { recurringPostPayload } from '@/features/recurring/postPayload'
import { useExchange } from '@/features/currencies/useExchange'
import { separatorText, useAccountTransactions } from '@/features/transactions/useAccountTransactions'
import type { DailyListEntry, ViewTransaction } from '@/features/transactions/useAccountTransactions'
import { TransactionRow } from '@/features/transactions/TransactionRow'
import { ViewTransactionDialog } from '@/features/transactions/ViewTransactionDialog'
import { canTouchTransaction } from '@/features/transactions/canTouchTransaction'
import { canWriteToAccount } from '@/features/connections/shared'
import { usePendingBankTransactions } from '@/features/imports/queries'
import { PendingBankCard } from './PendingBankCard'
import { pendingForAccount, pendingHint } from './pendingBank'

export interface AccountPageState {
  /** a day (Y-m-d) the page first scrolls to instead of today */
  date?: string
}

export function AccountPage() {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const online = useOnline()
  const pendingOps = usePendingOps()
  const { id } = useParams()
  const targetDate = (useLocation().state as AccountPageState | null)?.date
  const queryClient = useQueryClient()
  const { data: accounts } = useAccounts()
  const { data: user } = useUserData()
  const { data: pendingItems } = usePendingBankTransactions()
  const deleteTransaction = useDeleteTransaction()
  const moveTransaction = useMoveTransaction()
  const skipRecurring = useSkipRecurring()
  const postRecurring = usePostRecurring()
  const deleteRecurring = useDeleteRecurring()
  const exchangeFn = useExchange()
  // already cached by useAccountTransactions, so resolving a posted
  // transaction's template costs no extra request
  const { data: recurringList } = useRecurring()
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  const openRecurringModal = useUiStore((s) => s.openRecurringModal)

  const [search, setSearch] = useState('')
  const [historyNavigationTarget, setHistoryNavigationTarget] = useState<HTMLDivElement | null>(null)
  // still reachable from the desktop kebab on an unposted recurring row, even
  // though the preview dialog itself no longer offers delete
  const [recurringDeleteTarget, setRecurringDeleteTarget] = useState<RecurringDto | null>(null)
  const [preview, setPreview] = useState<ViewTransaction | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ViewTransaction | null>(null)
  // the template being previewed from its own (unposted) list row, read from
  // the live list: one completed or deleted elsewhere (a refused post or skip
  // refetches the list) closes the preview instead of offering Post again
  const [recurringPreviewId, setRecurringPreviewId] = useState<string | null>(null)
  const recurringPreview = recurringPreviewId
    ? (recurringList?.find((rt) => rt.id === recurringPreviewId && !isCompletedRecurring(rt)) ?? null)
    : null
  const [openMenuId, setOpenMenuId] = useState<string | null>(null)
  const liveEntries = useAccountTransactions(id, search)
  // A drop shows at once: the list keeps the dropped arrangement until the
  // server answers, then follows the cache again (the new keys, or the old
  // order after a refusal).
  const [droppedEntries, setDroppedEntries] = useState<DailyListEntry[] | null>(null)
  const entries = droppedEntries ?? liveEntries
  const totals = useMemo(() => dayTotals(entries), [entries])

  // the template behind the previewed transaction. Stays undefined when it was
  // deleted or lives on an account the caller can't see (the list is scoped to
  // visible accounts), in which case the preview shows no provenance row.
  const previewRecurring = preview?.recurringId
    ? recurringList?.find((rt) => rt.id === preview.recurringId)
    : undefined

  // The first entry at or before today; everything above it is the future
  // block (upcoming templates, post-dated transactions) that the initial
  // scroll hides above the fold. Day separators lead every group, so matching
  // on them finds the boundary.
  const todayKey = formatDate(new Date())
  const anchorIndex = entries.findIndex((e) => e.kind === 'separator' && e.day <= todayKey)
  // a day asked for by the link that opened the page (an Inbox warning about a
  // post-dated payment), which the today anchor would leave above the fold
  const targetIndex = targetDate && search === '' ? entries.findIndex((e) => e.kind === 'separator' && e.day <= targetDate) : -1
  // the first scroll happens once: aiming at a day must wait for a sync made
  // after the link was followed, since a still-fresh cache can predate the
  // payment it points at
  const targetKey = targetDate ? `${id}|${targetDate}` : null
  const [syncedFor, setSyncedFor] = useState<string | null>(null)
  useEffect(() => {
    if (!targetKey) return
    let live = true
    const synced = () => {
      if (live) setSyncedFor(targetKey)
    }
    // the sync compares stored revisions with the account list's, so that list
    // must be reread too, not taken from a still-fresh cache
    void queryClient.invalidateQueries({ queryKey: queryKeys.accounts, exact: true, refetchType: 'none' })
    void queryClient.refetchQueries({ queryKey: queryKeys.transactions, exact: true }).finally(synced)
    // offline the refetch is paused and settles only once back online, so the
    // cached rows are all there is to aim at
    if (!onlineManager.isOnline() || queryClient.getQueryState(queryKeys.transactions)?.fetchStatus === 'paused') synced()
    const unsubscribe = onlineManager.subscribe((online) => {
      if (!online) synced()
    })
    return () => {
      live = false
      unsubscribe()
    }
  }, [targetKey, queryClient])
  const historyReady = recurringList !== undefined && (!targetKey || syncedFor === targetKey)

  // The interval trailing a recurring row's title, as on the settings list. A
  // virtual row carries its template; a posted one resolves it by recurringId,
  // and shows nothing when the template is gone or not visible.
  const scheduleNote = (tx: ViewTransaction): string | undefined => {
    const schedule =
      tx.recurring?.schedule ?? (tx.recurringId ? recurringList?.find((rt) => rt.id === tx.recurringId)?.schedule : undefined)
    return schedule ? t(`recurring.schedule.${schedule}`) : undefined
  }

  const account = accounts?.find((a) => a.id === id)
  if (!account) {
    return null
  }

  const myRole = account.sharedAccess.find((access) => access.user.id === user?.id)?.role
  const isOwner = account.owner.id === user?.id
  const canUpdateSettings = isOwner || myRole === 'admin'
  // Read-only access does NOT hide write controls: the backend rejects the
  // write with 402 and the global handler explains why. Only sharing roles
  // gate the UI.
  const canChangeTransaction = canWriteToAccount(account, user?.id)

  const canTouchRow = (tx: ViewTransaction): boolean => canTouchTransaction(tx, canChangeTransaction, user?.id)
  // reordering writes only this account's order, so write access to it is
  // enough; moving to another day edits the transaction (canTouchRow)
  // a row waiting or refused in the queue has no server row to move yet
  const canDrag = (tx: ViewTransaction): boolean =>
    online &&
    canChangeTransaction &&
    !tx.recurring &&
    search.trim() === '' &&
    !pendingOps.some((op) => op.kind !== 'limit' && op.txId === tx.id)

  const dropTransaction = (tx: ViewTransaction, drop: HistoryDrop, dayChanged: boolean) => {
    if (dayChanged && !canTouchRow(tx)) {
      toast.error(t('errors.transaction.cannot_move'))
      return
    }
    setDroppedEntries(drop.entries)
    moveTransaction.mutate(
      { id: tx.id, accountId: account.id, fromDate: drop.fromDate, date: drop.date, aboveId: drop.aboveId },
      { onSettled: () => setDroppedEntries(null) },
    )
  }

  const editTransaction = (tx: ViewTransaction) => {
    setPreview(null)
    openTransactionModal({ transaction: tx })
  }

  const credit = accountCredit(account)
  const creditText = credit ? headerCreditText(money, credit, account, t) : null
  const kindText = kindLabel(account, t)
  // one muted line under the balance, only next to a limit: the type alone repeats what the balance shows
  const detail = creditText ? [kindText, creditText].filter(Boolean).join(' · ') : ''

  const pendingRows = pendingForAccount(pendingItems, account.id)
  const hint = pendingHint(pendingRows, account.currency.code)
  const hintText =
    hint === null
      ? null
      : hint.kind === 'sum'
        ? t('accounts.pending.balance_sum', {
            amount: money.signed(hint.amount, (a) => money.exact(a, account.currency, { extraDigits: true })),
          })
        : t('accounts.pending.balance_count', { count: hint.count })

  const sharedAvatars =
    account.sharedAccess.length > 0 ? (
      <span className="flex items-center gap-0.5">
        <span title={account.owner.name}>
          <UserAvatar avatar={account.owner.avatar} size="xs" />
        </span>
        {account.sharedAccess.map((access) => (
          <span key={access.user.id} title={access.user.name}>
            <UserAvatar avatar={access.user.avatar} size="xs" />
          </span>
        ))}
      </span>
    ) : null

  return (
    <div className="flex h-full min-h-0 flex-col gap-3 p-4">
      {isCompact ? (
        <>
          <header className="flex flex-col gap-2">
            <div className="flex items-center gap-3">
              <Button type="button" variant="ghost" size="icon" aria-label="back" title={t('common.button.back.label')} onClick={() => navigate(RouterPage.HOME)}>
                <ChevronLeft className="size-5" />
              </Button>
              <EntityIcon name={account.icon} className="text-2xl text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <div className="flex min-w-0 items-center gap-2">
                  <h1 className="truncate text-base uppercase leading-5" title={account.name}>
                    {account.name}
                  </h1>
                  {sharedAvatars}
                </div>
                <HeaderBalance compact text={money.exact(account.balance, account.currency, { extraDigits: true })} />
                {detail ? (
                  <p className="text-xs text-muted-foreground tabular-nums" data-testid="account-detail">
                    {detail}
                  </p>
                ) : null}
                {hintText ? (
                  <p className="text-xs text-muted-foreground tabular-nums" data-testid="account-pending-hint">
                    {hintText}
                  </p>
                ) : null}
              </div>
              {canUpdateSettings ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={t('accounts.page.toolbar.settings')}
                  title={t('accounts.page.toolbar.settings')}
                  onClick={() => openAccountModal({ account })}
                >
                  <Settings2 className="size-5" />
                </Button>
              ) : null}
            </div>
            <div ref={setHistoryNavigationTarget} className="relative h-3 border-b" />
          </header>
          <SearchInput
            aria-label={t('accounts.page.toolbar.search')}
            placeholder={t('accounts.page.toolbar.search')}
            className="border-0 bg-econumo-card shadow-none"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onClear={() => setSearch('')}
          />
        </>
      ) : (
        <>
          {/* Vue workspace header: uppercase name + icon, bold balance, hairline */}
          <header className="flex flex-col gap-1">
            <div className="flex items-center gap-3">
              <h1 className="truncate text-lg uppercase tracking-wide" title={account.name}>
                {account.name}
              </h1>
              <span className="grid size-8 place-items-center rounded-lg bg-econumo-card">
                <EntityIcon name={account.icon} className="text-lg text-entity-icon" />
              </span>
              {sharedAvatars}
            </div>
            <div className="flex items-end justify-between gap-3">
              <div className="flex min-w-0 flex-1 flex-col">
                <HeaderBalance compact={false} text={money.exact(account.balance, account.currency, { extraDigits: true })} />
                {detail ? (
                  <p className="text-[13px] text-muted-foreground tabular-nums" data-testid="account-detail">
                    {detail}
                  </p>
                ) : null}
              </div>
              {canUpdateSettings ? (
                // the budget page's Configure button, minus the dropdown
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="uppercase tracking-wide text-muted-foreground"
                  aria-label={t('accounts.page.toolbar.settings')}
                  title={t('accounts.page.toolbar.settings')}
                  onClick={() => openAccountModal({ account })}
                >
                  <Settings2 className="size-4" />
                  <span className="hidden sm:inline">{t('accounts.page.toolbar.settings')}</span>
                </Button>
              ) : null}
            </div>
            {hintText ? (
              <p className="text-[13px] text-muted-foreground tabular-nums" data-testid="account-pending-hint">
                {hintText}
              </p>
            ) : null}
            <div ref={setHistoryNavigationTarget} className="relative h-3 border-b" />
          </header>
          <div className="flex items-center justify-between gap-3">
            {canChangeTransaction ? (
              <Button
                type="button"
                aria-label={t('accounts.page.transaction_list.action.add_transaction')}
                onClick={() => openTransactionModal({ type: 'expense' })}
              >
                {t('accounts.page.transaction_list.action.add_transaction')}
              </Button>
            ) : (
              <span />
            )}
            <SearchInput
              aria-label={t('accounts.page.toolbar.search')}
              placeholder={t('accounts.page.toolbar.search')}
              wrapperClassName="w-60"
              className="border-0 bg-econumo-card shadow-none"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onClear={() => setSearch('')}
            />
          </div>
        </>
      )}

      <PendingBankCard account={account} rows={pendingRows} />

      <HistoryDragProvider
        accountId={account.id}
        entries={entries}
        onDrop={dropTransaction}
        renderOverlay={(tx) => <TransactionRow transaction={tx} pageAccount={account} omitCurrency />}
      >
      <TransactionHistory
        key={`${account.id}:${search}`}
        entries={entries}
        anchorIndex={anchorIndex}
        initialIndex={targetIndex >= 0 ? targetIndex : undefined}
        ready={historyReady}
        navigationTarget={historyNavigationTarget}
      >
          {(entry) =>
            entry.kind === 'separator' ? (
            <SortableHistoryEntry key={`sep-${entry.day}`} id={entryKey(entry)} draggable={false} compact={isCompact}>
              {({ targetDay }) => (
                <DayHeading
                  text={separatorText(entry, t, i18n.language)}
                  total={totals.get(entry.day)}
                  currency={account.currency}
                  highlighted={targetDay === entry.day}
                  besideMenu={!isCompact && canChangeTransaction}
                />
              )}
            </SortableHistoryEntry>
          ) : (
            // The whole row is one hover/tap surface (like the settings lists):
            // click opens the transaction preview; desktop keeps the kebab menu
            // as an edit/delete shortcut.
            // A virtual row is one occurrence, not the template: posting or
            // skipping advances nextPaymentAt, and a template-id key would MOVE
            // the just-tapped node to the next (later) date — browser scroll
            // anchoring then follows it to the top of the future block.
            <SortableHistoryEntry
              key={entryKey(entry)}
              id={entryKey(entry)}
              draggable={canDrag(entry.transaction)}
              compact={isCompact}
            >
              {({ row, handle, justDragged }) => (
            <div
              {...row}
              className={`group relative flex items-start rounded-md ${isCompact ? 'active:bg-accent' : 'hover:bg-accent cursor-pointer'} ${canDrag(entry.transaction) ? '[@media(hover:none)]:select-none [@media(hover:none)]:[-webkit-touch-callout:none]' : ''}`}
              onClick={() => {
                if (justDragged()) {
                  return
                }
                const rt = entry.transaction.recurring
                if (rt) {
                  setRecurringPreviewId(rt.id)
                } else {
                  setPreview(entry.transaction)
                }
              }}
            >
              {!isCompact ? <span className="-mr-2 w-8 shrink-0" aria-hidden="true" /> : null}
              {handle ? (
                // An invisible target over the whole grip column, wider than
                // the glyph so it is easy to catch; it stops where the icon
                // starts. A plain click still reaches the row (the preview).
                <button
                  type="button"
                  aria-label={t('accounts.page.transaction_list.drag_handle')}
                  title={t('accounts.page.transaction_list.drag_handle')}
                  className="group/grip absolute left-0 top-0 z-10 h-14 w-8 cursor-grab touch-none rounded-md outline-none"
                  {...handle}
                >
                  {/* level with the icon's middle: 8px row padding + half its 40px */}
                  <span className="absolute left-2 top-5 flex size-4 items-center justify-center text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible/grip:opacity-100">
                    <GripVertical className="size-4" />
                  </span>
                </button>
              ) : null}
              <div className="min-w-0 flex-1">
                <TransactionRow
                  transaction={entry.transaction}
                  pageAccount={account}
                  omitCurrency
                  titleNote={scheduleNote(entry.transaction)}
                  /* the dimming says "not real yet" at a glance; this says why.
                     Red when due — those rows sit interleaved among past days
                     (the future block is above the fold) and need to pop */
                  amountNote={
                    entry.transaction.recurring ? (
                      <span className={entry.transaction.isInFuture ? undefined : 'text-destructive'}>
                        {t('recurring.not_posted')}
                      </span>
                    ) : undefined
                  }
                />
              </div>
              {!isCompact && canTouchRow(entry.transaction) ? (
                <DropdownMenu
                  open={openMenuId === entry.transaction.id}
                  onOpenChange={(open) => setOpenMenuId(open ? entry.transaction.id : null)}
                >
                  <DropdownMenuTrigger asChild>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="mt-0.5"
                      aria-label={`actions ${entry.transaction.id}`}
                      onClick={(e) => e.stopPropagation()}
                    >
                      <MoreVertical className="size-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  {/* portaled content still bubbles React clicks to the row — don't reopen the menu */}
                  <DropdownMenuContent align="end" onClick={(e) => e.stopPropagation()}>
                    {entry.transaction.recurring ? (
                      <>
                        <DropdownMenuItem onSelect={() => openRecurringModal({ recurring: entry.transaction.recurring })}>
                          {t('common.button.edit.label')}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          variant="destructive"
                          disabled={!online}
                          onSelect={() => setRecurringDeleteTarget(entry.transaction.recurring ?? null)}
                        >
                          {t('common.button.delete.label')}
                        </DropdownMenuItem>
                      </>
                    ) : (
                      <>
                        <DropdownMenuItem onSelect={() => editTransaction(entry.transaction)}>
                          {t('common.button.edit.label')}
                        </DropdownMenuItem>
                        <DropdownMenuItem variant="destructive" onSelect={() => setDeleteTarget(entry.transaction)}>
                          {t('common.button.delete.label')}
                        </DropdownMenuItem>
                      </>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : !isCompact ? (
                // keeps the kebab's column so this row's amount lines up with the others
                <span data-testid={`actions-placeholder-${entry.transaction.id}`} className="mt-0.5 size-8 shrink-0" aria-hidden="true" />
              ) : null}
            </div>
              )}
            </SortableHistoryEntry>
          )
          }
      </TransactionHistory>
      </HistoryDragProvider>

      {isCompact && canChangeTransaction ? (
        <footer className="shrink-0 pb-[env(safe-area-inset-bottom)]">
          <Button
            type="button"
            className="h-11 w-full"
            title={t('accounts.page.transaction_list.action.add_transaction')}
            onClick={() => openTransactionModal({ type: 'expense' })}
          >
            <Plus className="size-4" />
            {t('accounts.page.transaction_list.action.add_transaction')}
          </Button>
        </footer>
      ) : null}

      {preview ? (
        <ViewTransactionDialog
          transaction={preview}
          onClose={() => setPreview(null)}
          onEdit={() => editTransaction(preview)}
          onDelete={() => {
            setDeleteTarget(preview)
            setPreview(null)
          }}
          onMakeRecurring={() => {
            const txToMakeRecurring = preview
            setPreview(null)
            openRecurringModal({ fromTransaction: txToMakeRecurring })
          }}
          recurringSchedule={previewRecurring?.schedule}
          recurringEndedAt={previewRecurring?.completedAt ?? undefined}
          onOpenRecurring={
            previewRecurring
              ? () => {
                  // straight to the template editor: the template PREVIEW renders
                  // the same body as this dialog, so hopping through it reads as
                  // the preview merely refreshing
                  setPreview(null)
                  openRecurringModal({ recurring: previewRecurring })
                }
              : undefined
          }
          canChange={canTouchRow(preview)}
          isShared={account.sharedAccess.length > 0}
        />
      ) : null}

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) {
            deleteTransaction.mutate(deleteTarget.id, { onSettled: () => setDeleteTarget(null) })
          }
        }}
        question={t('accounts.page.delete_transaction_modal.question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
        offlineOk
      />

      {recurringPreview ? (
        <ViewRecurringDialog
          recurring={recurringPreview}
          onClose={() => setRecurringPreviewId(null)}
          onPost={() => {
            postRecurring.mutate(
              { payload: recurringPostPayload(recurringPreview, accounts ?? [], exchangeFn) },
              closeWhenHandled(() => setRecurringPreviewId(null)),
            )
          }}
          onSkip={() => {
            skipRecurring.mutate(
              { payload: { id: recurringPreview.id, expectedNextPaymentAt: recurringPreview.nextPaymentAt } },
              closeWhenHandled(() => setRecurringPreviewId(null)),
            )
          }}
          onEdit={() => {
            setRecurringPreviewId(null)
            openRecurringModal({ recurring: recurringPreview })
          }}
          canChange={canChangeTransaction}
          skipPending={skipRecurring.isPending}
          postPending={postRecurring.isPending}
        />
      ) : null}

      <ConfirmDialog
        open={recurringDeleteTarget !== null}
        onClose={() => setRecurringDeleteTarget(null)}
        onConfirm={() => {
          if (recurringDeleteTarget) {
            deleteRecurring.mutate(recurringDeleteTarget.id, { onSettled: () => setRecurringDeleteTarget(null) })
          }
        }}
        question={t('settings.recurring.delete_question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </div>
  )
}
