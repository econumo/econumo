import { useMemo } from 'react'
import type { AccountDto } from '@/api/dto/account'
import type { CategoryDto } from '@/api/dto/category'
import type { PayeeDto } from '@/api/dto/payee'
import type { RecurringDto } from '@/api/dto/recurring'
import type { LabelDto } from '@/api/dto/label'
import type { TagDto } from '@/api/dto/tag'
import type { TransactionDto, TransactionPrefill } from '@/api/dto/transaction'
import type { UserDto } from '@/api/dto/user'
import type { Id } from '@/api/types'
import { dayKey, formatDate, formatDayHeading, isFuture, isToday, isYesterday } from '@/lib/datetime'
import { sub } from '@/lib/decimal'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import { amountSearchKeys, searchTerms } from '@/lib/search'
import { useLocalDay } from '@/hooks/useLocalDay'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { useAccounts } from '@/features/accounts/queries'
import { useCategories, useLabels, usePayees, useTags } from '@/features/classifications/queries'
import { useActiveRecurring } from '@/features/recurring/queries'
import { compareTransactions } from './order'
import { useTransactions } from './queries'

export interface ViewTransaction extends Omit<TransactionDto, 'author'> {
  author?: UserDto
  account?: AccountDto
  accountRecipient?: AccountDto
  category?: CategoryDto
  payee?: PayeeDto
  tag?: TagDto
  /** resolved from labelIds, in the owner's label order */
  labels?: LabelDto[]
  isInFuture: boolean
  /** set on virtual rows synthesized from a recurring template's next payment */
  recurring?: RecurringDto
}

export type DailyListEntry =
  | { kind: 'separator'; day: string; label: 'today' | 'yesterday' | 'date' }
  | { kind: 'transaction'; transaction: ViewTransaction }

export function separatorText(entry: { day: string; label: 'today' | 'yesterday' | 'date' }, t: (key: string) => string, lang = 'en'): string {
  if (entry.label === 'today') {
    return t('accounts.page.transaction_list.today')
  }
  if (entry.label === 'yesterday') {
    return t('accounts.page.transaction_list.yesterday')
  }
  return formatDayHeading(entry.day, lang)
}

/** an expense signed, as it is shown; a transfer's two sides unsigned, each in its own currency */
export function transactionAmountKeys(tx: ViewTransaction, recipe: NumberRecipe): string[] {
  const keys = tx.amount ? amountSearchKeys(tx.type === 'expense' ? sub('0', tx.amount) : tx.amount, tx.account?.currency, recipe) : []
  if (tx.type === 'transfer' && tx.amountRecipient) keys.push(...amountSearchKeys(tx.amountRecipient, tx.accountRecipient?.currency, recipe))
  return keys
}

// Mirrors the Vue transactions-store search haystack: amounts, @author,
// category, description, payee, tag, sign, type, date — lowercased.
function haystack(tx: ViewTransaction, recipe: NumberRecipe): string {
  const sign = tx.type === 'expense' ? '-' : '+'
  return [
    ...transactionAmountKeys(tx, recipe),
    `@${tx.author?.name ?? ''}`,
    tx.category?.name ?? '',
    tx.description,
    tx.payee?.name ?? '',
    tx.tag?.name ?? '',
    sign,
    tx.type,
    tx.date,
  ]
    .join('|')
    .toLowerCase()
}

/* Ordered by the owner's label list, not by the transaction's id order, so the
   badges read the same everywhere. An id with no match (revoked share, deleted
   row) is skipped rather than rendered blank. */
function resolveLabels(ids: Id[] | undefined | null, labels: LabelDto[] | undefined): LabelDto[] {
  if (!ids?.length || !labels?.length) {
    return []
  }
  return labels.filter((l) => ids.includes(l.id))
}

export interface TransactionLookups {
  accounts?: AccountDto[]
  categories?: CategoryDto[]
  payees?: PayeeDto[]
  tags?: TagDto[]
  labels?: LabelDto[]
}

export function useTransactionLookups(): TransactionLookups {
  const { data: accounts } = useAccounts()
  const { data: categories } = useCategories()
  const { data: payees } = usePayees()
  const { data: tags } = useTags()
  const { data: labels } = useLabels()
  return useMemo(() => ({ accounts, categories, payees, tags, labels }), [accounts, categories, payees, tags, labels])
}

export function enrichTransaction(tx: TransactionPrefill, l: TransactionLookups): ViewTransaction {
  return {
    ...tx,
    account: l.accounts?.find((a) => a.id === tx.accountId),
    accountRecipient: tx.accountRecipientId ? l.accounts?.find((a) => a.id === tx.accountRecipientId) : undefined,
    category: tx.categoryId ? l.categories?.find((c) => c.id === tx.categoryId) : undefined,
    payee: tx.payeeId ? l.payees?.find((p) => p.id === tx.payeeId) : undefined,
    tag: tx.tagId ? l.tags?.find((tg) => tg.id === tx.tagId) : undefined,
    labels: resolveLabels(tx.labelIds, l.labels),
    isInFuture: isFuture(tx.date),
  }
}

/** `placed` must already be ordered by group; one separator is emitted per group */
export function groupByDay(placed: { tx: ViewTransaction; groupDay: string }[]): DailyListEntry[] {
  const entries: DailyListEntry[] = []
  let currentDay: string | null = null
  for (const { tx, groupDay } of placed) {
    if (groupDay !== currentDay) {
      currentDay = groupDay
      entries.push({
        kind: 'separator',
        day: groupDay,
        label: isToday(groupDay) ? 'today' : isYesterday(groupDay) ? 'yesterday' : 'date',
      })
    }
    entries.push({ kind: 'transaction', transaction: tx })
  }
  return entries
}

export function useAccountTransactions(accountId: Id | undefined, search: string): DailyListEntry[] {
  const { data: transactions } = useTransactions()
  const lookups = useTransactionLookups()
  const { accounts, categories, payees, tags, labels } = lookups
  const { data: recurring } = useActiveRecurring()
  const recipe = useNumberRecipe()
  // only reruns the memo at midnight; the day itself is read from the clock, as isToday and isFuture
  // do, so a timer held back by a sleeping device cannot make them disagree
  const today = useLocalDay()

  return useMemo(() => {
    if (!transactions || !accountId) {
      return []
    }
    const enriched: ViewTransaction[] = transactions
      .filter((tx) => tx.accountId === accountId || tx.accountRecipientId === accountId)
      .map((tx) => enrichTransaction(tx, lookups))

    // one virtual row per template due on THIS account — transfers surface
    // only on the source account, matching the real transaction row it will
    // become once posted
    const virtual: ViewTransaction[] = (recurring ?? [])
      .filter((rt) => rt.accountId === accountId)
      .map((rt) => ({
        id: rt.id,
        type: rt.type,
        accountId: rt.accountId,
        accountRecipientId: rt.accountRecipientId,
        amount: rt.amount,
        amountRecipient: null,
        categoryId: rt.categoryId,
        payeeId: rt.payeeId,
        tagId: rt.tagId,
        labelIds: rt.labelIds ?? [],
        description: rt.description,
        date: rt.nextPaymentAt,
        account: accounts?.find((a) => a.id === rt.accountId),
        accountRecipient: rt.accountRecipientId ? accounts?.find((a) => a.id === rt.accountRecipientId) : undefined,
        category: rt.categoryId ? categories?.find((c) => c.id === rt.categoryId) : undefined,
        payee: rt.payeeId ? payees?.find((p) => p.id === rt.payeeId) : undefined,
        tag: rt.tagId ? tags?.find((tg) => tg.id === rt.tagId) : undefined,
        labels: resolveLabels(rt.labelIds, labels),
        isInFuture: isFuture(rt.nextPaymentAt),
        // not posted yet, so there is no originating template on the row itself;
        // `recurring` below is what marks this as a synthesized preview
        recurringId: null,
        isImported: 0,
        isAiAssigned: 0,
        recurring: rt,
      }))
    // A template that is due or overdue is money the user still has to act on,
    // so it leads today's group instead of sitting at its own (possibly long
    // past) date, where it reads as a transaction that already happened. The
    // row keeps its real `date` — only the grouping and ordering move, so the
    // preview and the post action still see when it was actually due.
    const todayKey = formatDate(new Date())
    const placed = [...enriched, ...virtual].map((tx) => {
      const pinned = Boolean(tx.recurring) && !tx.isInFuture
      return { tx, pinned, groupDay: pinned ? todayKey : dayKey(tx.date) }
    })
    placed.sort((a, b) => {
      if (a.groupDay !== b.groupDay) {
        return a.groupDay < b.groupDay ? 1 : -1
      }
      if (a.pinned !== b.pinned) {
        return a.pinned ? -1 : 1
      }
      return compareTransactions(a.tx, b.tx, accountId)
    })

    const terms = searchTerms(search, recipe)
    const filtered = terms.length === 0 ? placed : placed.filter(({ tx }) => {
      const hay = haystack(tx, recipe)
      return terms.every((term) => hay.includes(term))
    })

    return groupByDay(filtered)
  }, [transactions, lookups, accounts, categories, payees, tags, labels, recurring, accountId, search, recipe, today])
}

export interface TitleInfo {
  text: string
  source: 'transfer' | 'category' | 'description' | 'tag' | 'payee' | 'none'
}

export function transactionTitleInfo(
  tx: ViewTransaction,
  pageAccountId: Id,
  t: (key: string, params?: Record<string, string>) => string,
): TitleInfo {
  if (tx.type === 'transfer') {
    const incoming = tx.accountId !== pageAccountId
    const counterparty = incoming ? tx.account : tx.accountRecipient
    const name = counterparty?.name ?? t('accounts.account.name_hidden')
    return {
      text: t(incoming ? 'accounts.page.transaction_list.item.transfer_from' : 'accounts.page.transaction_list.item.transfer_to', {
        account: name,
      }),
      source: 'transfer',
    }
  }
  if (tx.category?.name) {
    return { text: tx.category.name, source: 'category' }
  }
  if (tx.description) {
    return { text: tx.description, source: 'description' }
  }
  if (tx.tag?.name) {
    return { text: tx.tag.name, source: 'tag' }
  }
  if (tx.payee?.name) {
    return { text: tx.payee.name, source: 'payee' }
  }
  return { text: t('common.uncategorized'), source: 'none' }
}

export function isIncomeForAccount(tx: ViewTransaction, pageAccountId: Id): boolean {
  if (tx.type === 'transfer') {
    return tx.accountId !== pageAccountId
  }
  return tx.type !== 'expense'
}
