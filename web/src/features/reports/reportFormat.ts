import { useMemo } from 'react'
import type { Id } from '@/api/types'
import { useCurrencies } from '@/features/currencies/queries'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { abs, cmp, round } from '@/lib/decimal'
import type { MoneyCurrency, MoneyFormatter } from '@/lib/money'
import { currencyLabel, recipeKey } from '@/lib/numberFormat/recipe'

export interface ReportMoney {
  format: MoneyFormatter
  exact: (amount: string) => string
  /** whole units, for narrow columns and the report cards */
  whole: (amount: string) => string
  /** "371.4B IRR": a short form for columns too narrow for the whole amount */
  compact: (amount: string) => string
  /** a chart's axis: short forms with no label */
  axis: (value: number) => string
  /** what changes every figure's width: the number format, the language, the label and the decimals */
  key: string
}

/** The amounts of a report in its currency; until the currency loads, two decimals and no label. */
export function useReportMoney(currencyId: Id | undefined): ReportMoney {
  const format = useMoneyFormat()
  const { data: currencies } = useCurrencies()
  const found = currencies?.find((c) => c.id === currencyId)
  const symbol = found?.symbol
  const code = found?.code
  const fractionDigits = found?.fractionDigits
  // stable between renders: a chart re-renders on every pointer move
  return useMemo(() => {
    const currency: MoneyCurrency | null =
      code !== undefined ? { symbol: symbol ?? '', code, fractionDigits: fractionDigits ?? 2 } : null
    const digits = currency?.fractionDigits ?? 2
    const exact = (amount: string) => format.exact(amount, currency, { decimals: digits })
    const label = currency ? currencyLabel(currency.symbol, currency.code) : ''
    return {
      format,
      exact,
      whole: (amount: string) => format.whole(amount, currency),
      // below one unit a short form would only round, and could hide a nonzero amount (and its sign);
      // above it the amount is rounded like the exact one first, so "1.5 IRR" never stands for 1 IRR
      compact: (amount: string) => {
        const v = round(amount, digits)
        return cmp(abs(v), '1') < 0 ? exact(amount) : format.short(v, currency)
      },
      axis: (value: number) => {
        const v = String(value)
        return cmp(abs(v), '1') < 0 ? format.exact(v, null, { extraDigits: true }) : format.short(v, null)
      },
      key: [recipeKey(format.recipe), format.lang, label, digits].join('|'),
    }
  }, [format, symbol, code, fractionDigits])
}
