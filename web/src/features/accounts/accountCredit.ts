import type { TFunction } from 'i18next'
import type { AccountDto } from '@/api/dto/account'
import type { CurrencyDto } from '@/api/dto/currency'
import { abs, add, cmp, div, isNegative, isZero, normalize } from '@/lib/decimal'
import { moneyFormat } from '@/lib/money'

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
  const available = add(limit, account.balance)
  const inUse = isNegative(account.balance)
  const used = inUse ? abs(account.balance) : '0'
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

function money(value: string, account: AccountDto): string {
  return moneyFormat(value, account.currency, { useNativePrecision: false })
}

/** the amount in whole units when it is at least 1 either way; null for smaller ones, which keep their exact digits */
export function wholeMoney(amount: string, currency: CurrencyDto): string | null {
  return cmp(abs(amount), 1) >= 0 ? moneyFormat(amount, { ...currency, fractionDigits: 0 }) : null
}

/** whole: amounts of at least 1 in whole units; smaller ones keep their exact digits */
export function leftText(credit: AccountCredit, account: AccountDto, t: TFunction, whole = false): string {
  const amount = credit.over ? abs(credit.available) : credit.available
  const text = (whole && wholeMoney(amount, account.currency)) || money(amount, account)
  return credit.over ? t('accounts.credit.over_limit', { amount: text }) : t('accounts.credit.left', { amount: text })
}

export function headerCreditText(credit: AccountCredit, account: AccountDto, t: TFunction): string {
  const limit = money(credit.limit, account)
  if (credit.kind === 'checking' && !credit.inUse) return t('accounts.credit.overdraft', { amount: limit })
  const amount = money(credit.over ? abs(credit.available) : credit.available, account)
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
    if (account.kind === 'credit_card') parts.push(t('accounts.credit.limit_short', { amount: money(normalize(limit), account) }))
    else if (account.kind === 'checking') parts.push(t('accounts.credit.overdraft_short', { amount: money(normalize(limit), account) }))
  }
  return parts
}
