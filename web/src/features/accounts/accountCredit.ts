import type { TFunction } from 'i18next'
import type { AccountDto } from '@/api/dto/account'
import type { CurrencyDto } from '@/api/dto/currency'
import i18n from '@/app/i18n'
import { abs, add, cmp, div, isNegative, isZero, normalize, round } from '@/lib/decimal'
import { compactAmount, moneyFormat } from '@/lib/money'

export interface AccountCredit {
  kind: 'credit_card' | 'checking'
  limit: string
  available: string
  ratio: number
  over: boolean
  inUse: boolean
}

export function accountCredit(account: AccountDto): AccountCredit | null {
  if (account.kind !== 'credit_card' && account.kind !== 'checking') return null
  if (account.negativeLimit == null || account.negativeLimit === '') return null
  const limit = normalize(account.negativeLimit)
  // SQLite sums leave noise past the 8th decimal (-1000.0000000001): a card exactly at its limit is not over it,
  // stored amounts carry 8 real decimals, and a currency may have up to 18
  const balance = normalize(round(account.balance, Math.max(8, account.currency.fractionDigits)))
  const available = add(limit, balance)
  const inUse = isNegative(balance)
  const used = inUse ? abs(balance) : '0'
  let ratio = 0
  if (isZero(limit)) ratio = inUse ? 1 : 0
  else ratio = Math.min(1, Number(div(used, limit)))
  return { kind: account.kind, limit, available, ratio, over: isNegative(available), inUse }
}

/** card: always when credit exists; checking: only while inUse */
export function hasLeftLine(credit: AccountCredit | null): boolean {
  if (!credit) return false
  return credit.kind === 'credit_card' || credit.inUse
}

/** native: the currency's own digits, like the balance beside it; exact: every stored digit, like the header balance */
type Precision = 'native' | 'exact'

/** every amount this module prints keeps its symbol on the number's line */
function withSymbol(number: string, currency: CurrencyDto): string {
  return `${number}\u00a0${currency.symbol}`
}

function money(value: string, currency: CurrencyDto, precision: Precision): string {
  const native = precision === 'native' && (isZero(value) || !isZero(round(value, currency.fractionDigits)))
  return withSymbol(moneyFormat(value, currency, { showCurrency: false, useNativePrecision: native }), currency)
}

/** the amount in whole units when it is at least 1 either way; null for smaller ones, which keep their exact digits */
export function wholeMoney(amount: string, currency: CurrencyDto): string | null {
  if (cmp(abs(amount), 1) < 0) return null
  return withSymbol(moneyFormat(amount, { ...currency, fractionDigits: 0 }, { showCurrency: false }), currency)
}

/** "1.2M $" in the reader's language when the amount is at least 1 either way; null for smaller ones */
export function compactMoney(amount: string, currency: CurrencyDto): string | null {
  if (cmp(abs(amount), 1) < 0) return null
  // compactAmount keeps a decimal under 1000, which is wider than the whole units
  if (cmp(abs(amount), 1000) < 0) return wholeMoney(amount, currency)
  return withSymbol(compactAmount(amount, i18n.language), currency)
}

/** each step narrower than the last: native digits, whole units, compact */
export type AmountFit = 'full' | 'whole' | 'compact'

export function shortMoney(amount: string, currency: CurrencyDto, fit: AmountFit): string | null {
  return fit === 'whole' ? wholeMoney(amount, currency) : fit === 'compact' ? compactMoney(amount, currency) : null
}

export function fitMoney(amount: string, currency: CurrencyDto, fit: AmountFit): string {
  return shortMoney(amount, currency, fit) ?? money(amount, currency, 'native')
}

export function leftText(credit: AccountCredit, account: AccountDto, t: TFunction, fit: AmountFit = 'full'): string {
  const text = fitMoney(credit.over ? abs(credit.available) : credit.available, account.currency, fit)
  return credit.over ? t('accounts.credit.over_limit', { amount: text }) : t('accounts.credit.left', { amount: text })
}

export function headerCreditText(credit: AccountCredit, account: AccountDto, t: TFunction): string {
  const exact = (value: string) => money(value, account.currency, 'exact')
  const limit = exact(credit.limit)
  if (credit.kind === 'checking' && !credit.inUse) return t('accounts.credit.overdraft', { amount: limit })
  const amount = exact(credit.over ? abs(credit.available) : credit.available)
  if (!credit.over) return t('accounts.credit.left_of', { amount, limit })
  return credit.kind === 'checking'
    ? t('accounts.credit.over_the_overdraft', { amount, limit })
    : t('accounts.credit.over_the_limit', { amount, limit })
}

export function kindLabel(account: AccountDto, t: TFunction): string | null {
  switch (account.kind) {
    case 'checking':
      return t('accounts.kind.checking')
    case 'savings':
      return t('accounts.kind.savings')
    case 'credit_card':
      return t('accounts.kind.credit_card')
    default:
      return null
  }
}

export function settingsParts(account: AccountDto, t: TFunction): string[] {
  const label = kindLabel(account, t)
  if (!label) return []
  const parts = [label]
  const limit = account.negativeLimit
  if (limit != null && limit !== '') {
    const amount = money(normalize(limit), account.currency, 'native')
    if (account.kind === 'credit_card') parts.push(t('accounts.credit.limit_short', { amount }))
    else if (account.kind === 'checking') parts.push(t('accounts.credit.overdraft_short', { amount }))
  }
  return parts
}
