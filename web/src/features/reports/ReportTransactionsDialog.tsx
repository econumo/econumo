import { useEffect, useMemo, useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useTranslation } from 'react-i18next'
import { Loader2 } from 'lucide-react'
import type { Id } from '@/api/types'
import { useUiStore } from '@/app/uiStore'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useAccounts } from '@/features/accounts/queries'
import { canWriteToAccount } from '@/features/connections/shared'
import { canTouchTransaction } from '@/features/transactions/canTouchTransaction'
import { compareTransactions } from '@/features/transactions/order'
import { useDeleteTransaction, useTransactions } from '@/features/transactions/queries'
import { TransactionRow } from '@/features/transactions/TransactionRow'
import { enrichTransaction, groupByDay, separatorText, useTransactionLookups } from '@/features/transactions/useAccountTransactions'
import type { ViewTransaction } from '@/features/transactions/useAccountTransactions'
import { ViewTransactionDialog } from '@/features/transactions/ViewTransactionDialog'
import { useUserData } from '@/features/user/queries'
import { dayKey, formatDate } from '@/lib/datetime'
import { add, cmp } from '@/lib/decimal'
import { usePeriodLabels } from './usePeriodLabels'
import { matches } from './reportRows'
import type { DrillRow } from './reportRows'

export interface AccountsDrill {
  /** one account, or `accounts` for every transaction touching accountIds */
  id: Id
  name: string
  kind: 'account' | 'accounts'
  accountIds?: Id[]
}

const ACCOUNT_KINDS = ['account', 'accounts']
const isAccountsDrill = (row: AccountsDrill | DrillRow): row is AccountsDrill => ACCOUNT_KINDS.includes(row.kind)

export interface Expected {
  /** the report's figure for the row over the range */
  amount: string
  currencyId: Id
}

// Rows come from the local transaction list, which holds no
// deleted account, while the report still counts them. The two only compare
// when every listed row is in the report's currency.
function missesDeleted(rows: ViewTransaction[], expected: Expected | undefined): boolean {
  if (!expected) return false
  if (rows.some((tx) => tx.account?.currency.id !== expected.currencyId)) return false
  return cmp(rows.reduce((acc, tx) => add(acc, tx.amount), '0'), expected.amount) !== 0
}

function useLocalRows(row: AccountsDrill | DrillRow, from: string, to: string, labelIds: Id[]) {
  const transactionsQuery = useTransactions()
  const { data: transactions, isLoading, isError } = transactionsQuery
  // a device that never downloaded the list: paused offline, not loading and not empty
  const unavailable = useUnavailableOffline(transactionsQuery)
  const { data: user } = useUserData()
  const lookups = useTransactionLookups()
  const today = formatDate(new Date())
  const rows = useMemo(() => {
    const first = from.slice(0, 7)
    const last = to.slice(0, 7)
    const owned = new Set((lookups.accounts ?? []).filter((a) => a.owner.id === user?.id).map((a) => a.id))
    const ids = isAccountsDrill(row) ? (row.kind === 'accounts' ? (row.accountIds ?? []) : [row.id]) : []
    return (transactions ?? [])
      .filter((tx) => {
        if (labelIds.length && !tx.labelIds?.some(id => labelIds.includes(id))) return false
        const month = tx.date.slice(0, 7)
        if (month < first || month > last) return false
        // a balance counts nothing dated after today, so neither does its list
        if (dayKey(tx.date) > today) return false
        // an account's own list: either side, whoever owns the account
        if (isAccountsDrill(row)) return ids.includes(tx.accountId) || (tx.accountRecipientId !== null && ids.includes(tx.accountRecipientId))
        // a report row: my own accounts' transactions of that row
        if (tx.type !== row.side || !owned.has(tx.accountId)) return false
        switch (row.kind) {
          case 'category':
          case 'income_category':
            return matches(tx.categoryId, row.id)
          case 'tag':
            return matches(tx.tagId, row.id)
          case 'payee':
            return matches(tx.payeeId, row.id)
          default:
            return false
        }
      })
      // the account page's order: day, then the account's own position within the day
      .sort((a, b) => compareTransactions(a, b, row.kind === 'account' ? row.id : undefined))
      .map((tx) => enrichTransaction(tx, lookups))
  }, [transactions, lookups, user, row, from, to, today, labelIds])
  return { isLoading, isError: isError && !transactions, offline: unavailable, rows }
}

const EMPTY_LABELS: Id[] = []

export function ReportTransactionsDialog({ labelIds = EMPTY_LABELS, row, from, to, through, expected, onClose, onCloseAutoFocus }: {
  labelIds?: Id[]
  /** an account (or a set of them), or a report row: a category, tag or payee */
  row: AccountsDrill | DrillRow
  from: string
  to: string
  /** a report row's figure, to note what the local list cannot show */
  through?: string
  expected?: Expected
  onClose: () => void
  onCloseAutoFocus?: (event: Event) => void
}) {
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const local = useLocalRows(row, from, to, labelIds)
  const { isLoading, isError, offline } = local
  const rows = useMemo(() => local.rows.filter((tx) => !through || dayKey(tx.date) <= through), [local.rows, through])
  const { data: accounts } = useAccounts()
  const pageAccount = isAccountsDrill(row) && row.kind !== 'accounts' ? accounts?.find((a) => a.id === row.id) : undefined
  const { data: user } = useUserData()
  const deleteTransaction = useDeleteTransaction()
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const [preview, setPreview] = useState<ViewTransaction | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ViewTransaction | null>(null)

  useEffect(() => {
    // a transaction deleted from the preview leaves the list
    if (preview && !rows.some((tx) => tx.id === preview.id)) setPreview(null)
  }, [rows, preview])

  const entries = groupByDay(rows.map((tx) => ({ tx, groupDay: dayKey(tx.date) })))
  const canChange = (tx: ViewTransaction) => canTouchTransaction(tx, !!tx.account && canWriteToAccount(tx.account, user?.id), user?.id)
  const title = `${row.name} · ${labels.range([from, to])}`
  const deletedNote = !isAccountsDrill(row) && !isLoading && missesDeleted(rows, expected)

  return (
    <>
      <ResponsiveDialog open onOpenChange={(o) => !o && onClose()} title={title} onCloseAutoFocus={onCloseAutoFocus} dismissible={!preview && !deleteTarget}>
        {offline ? (
          <div className="py-2"><OfflineUnavailable compact /></div>
        ) : isError ? (
          <p className="py-2 text-sm text-muted-foreground">{t('common.app.error')}</p>
        ) : isLoading ? (
          <div className="flex justify-center py-6">
            <Loader2 className="size-6 animate-spin text-muted-foreground" aria-label="loading" />
          </div>
        ) : entries.length === 0 ? (
          <p className="py-2 text-sm text-muted-foreground">{t('common.list.list_empty')}</p>
        ) : (
          <div className="max-h-[60vh] overflow-y-auto scrollbar-slim">
            {entries.map((entry) =>
              entry.kind === 'separator' ? (
                <p key={`sep-${entry.day}`} className="px-2 pb-1 pt-3 text-xs uppercase text-muted-foreground">
                  {separatorText(entry, t, i18n.language)}
                </p>
              ) : (
                <button
                  key={entry.transaction.id}
                  type="button"
                  className="block w-full rounded-md text-left hover:bg-econumo-hover"
                  onClick={() => setPreview(entry.transaction)}
                >
                  <TransactionRow transaction={entry.transaction} pageAccount={pageAccount} />
                </button>
              ),
            )}
          </div>
        )}
        {deletedNote ? <p className="pt-2 text-xs text-muted-foreground">{t('reports.drill.deleted_accounts')}</p> : null}
      </ResponsiveDialog>

      {preview ? (
        <ViewTransactionDialog
          transaction={preview}
          onClose={() => setPreview(null)}
          onEdit={() => {
            openTransactionModal({ transaction: preview })
            setPreview(null)
          }}
          onDelete={() => setDeleteTarget(preview)}
          canChange={canChange(preview)}
          isShared={(preview.account?.sharedAccess.length ?? 0) > 0 || !preview.account}
          dismissible={deleteTarget === null}
        />
      ) : null}

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => {
          if (deleteTarget) {
            deleteTransaction.mutate(deleteTarget.id, {
              onSuccess: () => setPreview(null),
              onSettled: () => setDeleteTarget(null),
            })
          }
        }}
        question={t('accounts.page.delete_transaction_modal.question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
        offlineOk
      />
    </>
  )
}
