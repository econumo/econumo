import { useMemo } from 'react'
import type { Id } from '@/api/types'
import { useCurrencies } from '@/features/currencies/queries'
import { abs, cmp, isNegative, isZero, round } from '@/lib/decimal'
import { compactAmount, moneyFormat } from '@/lib/money'

// the minus sign signedMoney uses, so a balance and its change read alike
const minus = (amount: string, format: (a: string) => string) => (isNegative(amount) ? `−${format(abs(amount))}` : format(amount))

/** `whole` rounds to whole units, for narrow columns */
export function useMoney(currencyId: Id | undefined, { whole = false }: { whole?: boolean } = {}) {
  const { data: currencies } = useCurrencies()
  const currency = currencies?.find((c) => c.id === currencyId)
  const shape = { symbol: currency?.symbol ?? '', fractionDigits: whole ? 0 : (currency?.fractionDigits ?? 2) }
  // rounded before the sign is chosen, so an amount that shows as zero has none
  return (amount: string) => minus(round(amount, shape.fractionDigits), (a) => moneyFormat(a, shape, { showCurrency: !!currency }))
}

/** "371.4B IRR": a short form for columns too narrow for the whole amount */
export function useCompactMoney(currencyId: Id | undefined, lang: string) {
  const { data: currencies } = useCurrencies()
  const currency = currencies?.find((c) => c.id === currencyId)
  const symbol = currency?.symbol
  const short = useMemo(() => compactNumber(lang), [lang])
  const exact = useMoney(currencyId)
  // below one unit "0" would hide a nonzero amount (and its sign); above it, the
  // amount is first rounded like the exact one, so "1.5 IRR" never stands for 1 IRR
  return (amount: string) => {
    const v = round(amount, currency?.fractionDigits ?? 2)
    if (cmp(abs(v), '1') < 0) return exact(amount)
    return minus(v, (a) => (symbol ? `${short(Number(a))} ${symbol}` : short(Number(a))))
  }
}

export function compactNumber(lang: string) {
  return (v: number) => compactAmount(v, lang)
}

export function percent(value: number, language: string, signed = false): string {
  const precision = value !== 0 && Math.abs(value) < 1 ? { maximumSignificantDigits: 1 } : { maximumFractionDigits: 0 }
  return new Intl.NumberFormat(language, { style: 'percent', signDisplay: signed ? 'exceptZero' : 'auto', ...precision }).format(value / 100)
}

export function signedMoney(diff: string, money: (a: string) => string): string {
  const zero = money('0')
  if (isZero(diff) || money(abs(diff)) === zero) return zero
  return `${isNegative(diff) ? '−' : '+'}${money(abs(diff))}`
}
