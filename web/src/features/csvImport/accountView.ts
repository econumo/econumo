import { useMemo } from 'react'
import { useAccounts } from '@/features/accounts/queries'
import { useCurrencies } from '@/features/currencies/queries'
import { useUserData } from '@/features/user/queries'
import { applyDecimalText } from '@/lib/numberFormat/apply'
import { currencyLabel } from '@/lib/numberFormat/recipe'
import { placeholderIcon } from '@/lib/icons'
import type { CurrencyLike, MoneyFormatter } from '@/lib/money'
import type { PreparedRow, WizardAnswers } from './prepare'
import { nameKey, writableAccounts } from './wizard'

export interface AccountView {
  name: string | null
  icon: string
  currency: (CurrencyLike & { id: string }) | null
}

/** the account (name, icon, currency) a prepared row lands in under the current answers */
export function useAccountView(answers: WizardAnswers): (row: PreparedRow | null) => AccountView {
  const { data: user } = useUserData()
  const { data: accounts = [] } = useAccounts()
  const { data: currencies = [] } = useCurrencies()
  const writable = useMemo(() => writableAccounts(accounts, user?.id), [accounts, user?.id])
  const { account } = answers

  return (row) => {
    if (row?.accountId) {
      const found = accounts.find((a) => a.id === row.accountId)
      return { name: found?.name ?? null, icon: found?.icon || 'account_balance_wallet', currency: found?.currency ?? null }
    }
    if (account?.kind === 'existing') {
      const found = accounts.find((a) => a.id === account.accountId)
      return { name: found?.name ?? null, icon: found?.icon || 'account_balance_wallet', currency: found?.currency ?? null }
    }
    if (account?.kind === 'new') {
      return { name: account.name, icon: placeholderIcon, currency: currencies.find((c) => c.id === account.currencyId) ?? null }
    }
    if (account?.kind === 'column' && row && row.account !== null) {
      const key = nameKey(row.account)
      const found = writable.find((a) => nameKey(a.name) === key)
      if (found) return { name: found.name, icon: found.icon || 'account_balance_wallet', currency: found.currency }
      const currencyId = Object.hasOwn(account.currencies, key) ? account.currencies[key] : account.currencyId
      return { name: row.account, icon: placeholderIcon, currency: currencies.find((c) => c.id === currencyId) ?? null }
    }
    return { name: null, icon: placeholderIcon, currency: null }
  }
}

const isoParts = (date: string) => date.split('-').map(Number)

// the date as the UI language writes it ("3 Nov 2026"); the stored value stays ISO
export function formatDay(date: string, language: string): string {
  const [y, m, d] = isoParts(date)
  if (!y || !m || !d) return date
  return new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeZone: 'UTC' }).format(new Date(Date.UTC(y, m - 1, d)))
}

/** day and month only ("3 Nov"), for a list whose year is clear from the totals */
export function formatShortDay(date: string, language: string): string {
  const [y, m, d] = isoParts(date)
  if (!y || !m || !d) return date
  return new Intl.DateTimeFormat(language, { day: 'numeric', month: 'short', timeZone: 'UTC' }).format(new Date(Date.UTC(y, m - 1, d)))
}

/** a signed amount as it will be added: "−€4.50", income with a plus */
export function formatSigned(money: MoneyFormatter, amount: string, currency: CurrencyLike | null): { income: boolean; text: string } {
  // the text, not a decimal: a file's amount may carry more digits than the money path keeps
  const label = currency ? currencyLabel(currency.symbol, currency.code) : ''
  const text = applyDecimalText(amount, money.recipe, label, currency?.fractionDigits ?? 0, 20)
  const zero = applyDecimalText('0', money.recipe, label, currency?.fractionDigits ?? 0, 20)
  if (text === zero) return { income: true, text }
  // the sign from the text too: the decimal helper reads a spend below 1e-8 as zero
  return text.startsWith('\u2212') ? { income: false, text } : { income: true, text: `+${text}` }
}
