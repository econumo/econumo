import type { TFunction } from 'i18next'
import type { AccountDto } from '@/api/dto/account'
import type { CurrencyDto } from '@/api/dto/currency'
import { abs, add, cmp, div, isNegative, isZero, normalize, round, sub } from '@/lib/decimal'
import type { MoneyFormatter } from '@/lib/money'

export interface AccountCredit {
  kind: 'credit_card' | 'checking'
  limit: string
  available: string
  ratio: number
  over: boolean
  inUse: boolean
}

const NOISE_DIGITS = 6

export function accountCredit(account: AccountDto): AccountCredit | null {
  if (account.kind !== 'credit_card' && account.kind !== 'checking') return null
  if (account.negativeLimit == null || account.negativeLimit === '') return null
  const limit = normalize(account.negativeLimit)
  const balance = normalize(account.balance)
  const available = add(limit, balance)
  const inUse = isNegative(balance)
  const used = inUse ? abs(balance) : '0'
  let ratio = 0
  if (isZero(limit)) ratio = inUse ? 1 : 0
  else ratio = Math.min(1, Number(div(used, limit)))
  // SQLite sums can land a hair past the limit (-1000.00000001): that card is at its limit, not over it
  const over = isNegative(round(available, NOISE_DIGITS))
  return { kind: account.kind, limit, available, ratio, over, inUse }
}

/** card: always when credit exists; checking: only while inUse */
export function hasLeftLine(credit: AccountCredit | null): boolean {
  if (!credit) return false
  return credit.kind === 'credit_card' || credit.inUse
}

/** native: the currency's own digits, like the balance beside it; exact: every stored digit, like the header balance */
type Precision = 'native' | 'exact'

function exactMoney(money: MoneyFormatter, value: string, currency: CurrencyDto, precision: Precision, label = true): string {
  const native = precision === 'native' && (isZero(round(value, NOISE_DIGITS)) || !isZero(round(value, currency.fractionDigits)))
  return money.exact(value, currency, { extraDigits: !native, label })
}

/** the amount in whole units when it is at least 1 either way; null for smaller ones, which keep their exact digits */
export function wholeMoney(money: MoneyFormatter, amount: string, currency: CurrencyDto): string | null {
  if (cmp(abs(amount), 1) < 0) return null
  return money.whole(amount, currency)
}

/** "$1.2M" in the reader's language when the amount is at least 1 either way; null for smaller ones */
export function compactMoney(money: MoneyFormatter, amount: string, currency: CurrencyDto): string | null {
  if (cmp(abs(amount), 1) < 0) return null
  // a short form keeps a decimal under 1000, which is wider than the whole units
  if (cmp(abs(amount), 1000) < 0) return wholeMoney(money, amount, currency)
  return money.short(amount, currency)
}

/** each step narrower than the last: native digits, whole units, compact */
export type AmountFit = 'full' | 'whole' | 'compact'

export function shortMoney(money: MoneyFormatter, amount: string, currency: CurrencyDto, fit: AmountFit): string | null {
  return fit === 'whole' ? wholeMoney(money, amount, currency) : fit === 'compact' ? compactMoney(money, amount, currency) : null
}

export function fitMoney(money: MoneyFormatter, amount: string, currency: CurrencyDto, fit: AmountFit): string {
  return shortMoney(money, amount, currency, fit) ?? exactMoney(money, amount, currency, 'native')
}

export function leftText(money: MoneyFormatter, credit: AccountCredit, account: AccountDto, t: TFunction, fit: AmountFit = 'full'): string {
  const text = fitMoney(money, credit.over ? abs(credit.available) : credit.available, account.currency, fit)
  return credit.over ? t('accounts.credit.over_limit', { amount: text }) : t('accounts.credit.left', { amount: text })
}

/** the balance right above names the currency, so the amount goes without it: the limit, as
 *  Settings words it (short when that loses nothing, "13K"; a whole one without its zero
 *  decimals), or once it is passed, how far over it the account is */
export function headerCreditText(money: MoneyFormatter, credit: AccountCredit, account: AccountDto, t: TFunction): string {
  if (credit.over) return t('accounts.credit.over_limit', { amount: exactMoney(money, abs(credit.available), account.currency, 'exact', false) })
  const whole = isZero(sub(credit.limit, round(credit.limit, 0)))
  const amount = whole
    ? (money.shortIfExact(credit.limit, account.currency, { label: false }) ?? money.whole(credit.limit, account.currency, { label: false }))
    : exactMoney(money, credit.limit, account.currency, 'native', false)
  return credit.kind === 'credit_card' ? t('accounts.credit.limit_short', { amount }) : t('accounts.credit.overdraft_short', { amount })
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

export function settingsParts(money: MoneyFormatter, account: AccountDto, t: TFunction): string[] {
  const label = kindLabel(account, t)
  if (!label) return []
  const parts = [label]
  const limit = account.negativeLimit
  if (limit != null && limit !== '') {
    const amount = exactMoney(money, normalize(limit), account.currency, 'native')
    if (account.kind === 'credit_card') parts.push(t('accounts.credit.limit_short', { amount }))
    else if (account.kind === 'checking') parts.push(t('accounts.credit.overdraft_short', { amount }))
  }
  return parts
}
