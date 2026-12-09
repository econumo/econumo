import { useEffect, useMemo, useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { isUnavailableOffline, useUnavailableOffline } from '@/lib/offlineQuery'
import { useTranslation } from 'react-i18next'
import { useQueries } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import * as budgetApi from '@/api/budget'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useAccounts } from '@/features/accounts/queries'
import { budgetTransactionView } from '@/features/budgets/budgetTransactionView'
import { addMonths, monthDiff } from '@/features/budgets/planMath'
import { useBudgets } from '@/features/budgets/queries'
import { useCategories, usePayees, useTags } from '@/features/classifications/queries'
import { canWriteToAccount } from '@/features/connections/shared'
import { useCurrencies } from '@/features/currencies/queries'
import { usePendingOps } from '@/features/pendingWrites/hooks'
import { overlayBudgetTransactions } from '@/features/pendingWrites/overlay'
import { canTouchTransaction } from '@/features/transactions/canTouchTransaction'
import { compareTransactions } from '@/features/transactions/order'
import { useDeleteTransaction, useTransactions } from '@/features/transactions/queries'
import { TransactionRow } from '@/features/transactions/TransactionRow'
import { enrichTransaction, groupByDay, separatorText, useTransactionLookups } from '@/features/transactions/useAccountTransactions'
import type { ViewTransaction } from '@/features/transactions/useAccountTransactions'
import { ViewTransactionDialog } from '@/features/transactions/ViewTransactionDialog'
import { useUserData } from '@/features/user/queries'
import { dayKey, formatDate } from '@/lib/datetime'
import { add, cmp, round, sub } from '@/lib/decimal'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { usePeriodLabels } from './usePeriodLabels'
import { budgetSelector, matches } from './reportRows'
import type { DrillRow } from './reportRows'

export interface AccountsDrill {
  /** one account, or `accounts` for every transaction touching accountIds */
  id: Id
  name: string
  /** 'savings': a budget's savings member, listed by the budget, a partner's too */
  kind: 'account' | 'savings' | 'accounts'
  accountIds?: Id[]
  /** kind 'accounts': savings members only the budget can list */
  savingsIds?: Id[]
}

const ACCOUNT_KINDS = ['account', 'savings', 'accounts']
const isAccountsDrill = (row: AccountsDrill | DrillRow): row is AccountsDrill => ACCOUNT_KINDS.includes(row.kind)

type BudgetSelector = Omit<budgetApi.BudgetTransactionsParams, 'budgetId' | 'periodStart'>

export interface Expected {
  /** the report's figure for the row over the range */
  amount: string
  currencyId: Id
}

// My-accounts rows come from the local transaction list, which holds no
// deleted account, while the report still counts them. The two only compare
// when every listed row is in the report's currency.
function missesDeleted(rows: { view: ViewTransaction }[], expected: Expected | undefined): boolean {
  if (!expected) return false
  if (rows.some((r) => r.view.account?.currency.id !== expected.currencyId)) return false
  return cmp(rows.reduce((acc, r) => add(acc, r.view.amount), '0'), expected.amount) !== 0
}

function monthList(from: string, to: string): string[] {
  return Array.from({ length: Math.max(0, monthDiff(from, to) + 1) }, (_, i) => addMonths(from, i))
}

function useBudgetRows(budgetId: Id | null, selectors: BudgetSelector[], from: string, to: string) {
  const online = useOnline()
  const months = monthList(from, to)
  const queries: budgetApi.BudgetTransactionsParams[] = (budgetId ? selectors : []).flatMap((selector) =>
    months.map((periodStart) => ({ budgetId: budgetId!, periodStart, ...selector })),
  )
  const results = useQueries({
    queries: queries.map((params) => ({
      queryKey: [...queryKeys.budgetTransactions, params],
      queryFn: () => budgetApi.getBudgetTransactions(params),
    })),
  })
  const { data: transactions } = useTransactions()
  const { data: accounts } = useAccounts()
  const { data: categories } = useCategories()
  const { data: payees } = usePayees()
  const { data: tags } = useTags()
  const { data: currencies } = useCurrencies()
  const ops = usePendingOps()
  const money = useMoneyFormat()
  // a transfer between two listed accounts comes back once per account
  const fetched = [...new Map(results.flatMap((r) => r.data?.items ?? []).map((w) => [w.id, w])).values()]
  const { data: budgets } = useBudgets()
  const meta = budgets?.find((b) => b.id === budgetId)
  const wire = overlayBudgetTransactions(fetched, ops, { categories, payees, tags }, { params: queries, meta })
  const rows = wire.map((w) => {
    const view = budgetTransactionView(w, { transactions, accounts, categories, payees, tags })
    const currency = currencies?.find((c) => c.id === w.currencyId)
    return {
      view,
      currencyId: w.currencyId,
      // no account on this device to read the sign and the symbol from
      amount: view.account ? undefined : {
        text: money.exact(round(w.direction === 'in' ? w.amount : sub('0', w.amount), currency?.fractionDigits ?? 2), currency, { extraDigits: true }),
        direction: w.direction === 'in' ? 'in' as const : 'out' as const,
      },
    }
  })
  return {
    isLoading: results.some((r) => r.isLoading),
    offline: results.some((r) => isUnavailableOffline(r, online)),
    // one month missing would pass for a complete list, offline as much as after an error
    isError: results.some((r) => !r.data && (r.isError || r.fetchStatus === 'paused')),
    rows,
  }
}

function useLocalRows(enabled: boolean, row: AccountsDrill | DrillRow, from: string, to: string, labelIds: Id[]) {
  const transactionsQuery = useTransactions()
  const { data: transactions, isLoading, isError } = transactionsQuery
  // a device that never downloaded the list: paused offline, not loading and not empty
  const unavailable = useUnavailableOffline(transactionsQuery)
  const { data: user } = useUserData()
  const lookups = useTransactionLookups()
  const today = formatDate(new Date())
  const rows = useMemo(() => {
    if (!enabled) return []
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
      .map((tx) => ({ view: enrichTransaction(tx, lookups), currencyId: undefined as Id | undefined, amount: undefined }))
  }, [enabled, transactions, lookups, user, row, from, to, today, labelIds])
  return { isLoading: enabled && isLoading, isError: enabled && isError && !transactions, offline: enabled && unavailable, rows }
}

const EMPTY_LABELS: Id[] = []

export function ReportTransactionsDialog({ labelIds = EMPTY_LABELS, budgetId, row, from, to, through, expected, onClose, onCloseAutoFocus }: {
  budgetId: Id | null
  labelIds?: Id[]
  /** an account (or a set of them), or a report row: a category, tag, payee or envelope */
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
  const accountsDrill = isAccountsDrill(row)
  // a budget lists a row with the Budget page's selectors; my accounts come from the local list
  const flowSelector = !accountsDrill && budgetId ? budgetSelector(row) : null
  let selectors: BudgetSelector[] = []
  if (accountsDrill) {
    const accounts = row.kind === 'savings' ? [row.id] : row.savingsIds ?? []
    selectors = accounts.map(accountId => ({ accountId }))
  } else if (flowSelector) {
    selectors = labelIds.length ? labelIds.map(labelId => ({ ...flowSelector, labelId, reportRow: true })) : [flowSelector]
  }
  const supported = accountsDrill || budgetId === null || flowSelector !== null
  const local = accountsDrill ? row.kind !== 'savings' : budgetId === null
  const budgetRows = useBudgetRows(budgetId, selectors, from, to)
  const localRows = useLocalRows(local, row, from, to, labelIds)
  const isLoading = budgetRows.isLoading || localRows.isLoading
  const isError = budgetRows.isError || localRows.isError
  const offline = budgetRows.offline || localRows.offline
  // newest first across both sources; a transfer between two listed accounts once
  const rows = useMemo(() => {
    const local = new Set(localRows.rows.map((r) => r.view.id))
    const merged = [...localRows.rows, ...budgetRows.rows.filter((r) => !local.has(r.view.id))].filter((r) => !through || dayKey(r.view.date) <= through)
    return budgetRows.rows.length > 0 ? merged.sort((a, b) => (a.view.date < b.view.date ? 1 : a.view.date > b.view.date ? -1 : 0)) : merged
  }, [localRows.rows, budgetRows.rows, through])
  const { data: accounts } = useAccounts()
  const pageAccount = accountsDrill && row.kind !== 'accounts' ? accounts?.find((a) => a.id === row.id) : undefined
  const { data: user } = useUserData()
  const { data: currencies = [] } = useCurrencies()
  const deleteTransaction = useDeleteTransaction()
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const [preview, setPreview] = useState<ViewTransaction | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ViewTransaction | null>(null)

  useEffect(() => {
    // a transaction deleted from the preview leaves the list
    if (preview && !rows.some((r) => r.view.id === preview.id)) setPreview(null)
  }, [rows, preview])

  const amounts = new Map(rows.map((r) => [r.view.id, r.amount]))
  const entries = groupByDay(rows.map((r) => ({ tx: r.view, groupDay: dayKey(r.view.date) })))
  const canChange = (tx: ViewTransaction) => canTouchTransaction(tx, !!tx.account && canWriteToAccount(tx.account, user?.id))
  const title = `${row.name} · ${labels.range([from, to])}`
  const deletedNote = !accountsDrill && local && !isLoading && missesDeleted(rows, expected)

  return (
    <>
      <ResponsiveDialog open onOpenChange={(o) => !o && onClose()} title={title} onCloseAutoFocus={onCloseAutoFocus} dismissible={!preview && !deleteTarget}>
        {offline ? (
          <div className="py-2"><OfflineUnavailable compact /></div>
        ) : !supported ? (
          <p className="py-2 text-sm text-muted-foreground">{t('reports.drill.unsupported')}</p>
        ) : offline ? (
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
                  <TransactionRow transaction={entry.transaction} pageAccount={pageAccount} amount={amounts.get(entry.transaction.id)} />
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
          fallbackCurrency={currencies.find((c) => c.id === rows.find((r) => r.view.id === preview.id)?.currencyId)}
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
