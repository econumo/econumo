import { useTranslation } from 'react-i18next'
import type { CurrencyDto } from '@/api/dto/currency'
import { cellMoney } from '@/features/budgets/cellMoney'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useFitLevel } from '@/hooks/useFitLevel'
import type { MoneyFormatter } from '@/lib/money'
import { recipeKey } from '@/lib/numberFormat/recipe'

/** 0 one line exact, 1 one line whole, 2 two lines whole, 3 two lines short */
export type DebtFitLevel = 0 | 1 | 2 | 3
export const DEBT_FIT_LEVELS = 4

// stacking comes before short amounts: a mortgage's consecutive balances differ by
// fractions of a percent, and a one-decimal short form would make them read the same
const FIT: Record<DebtFitLevel, 0 | 1 | 2> = { 0: 0, 1: 1, 2: 1, 3: 2 }

// the currency list may not have answered yet: amounts keep two decimals meanwhile,
// rather than "100" turning into "100.00" when it does
const UNKNOWN_CURRENCY: CurrencyDto = { id: '', code: '', name: '', symbol: '', fractionDigits: 2 }

export function debtCell(amount: string, currency: CurrencyDto | undefined, level: DebtFitLevel, money: MoneyFormatter): string {
  return cellMoney(amount, currency ?? UNKNOWN_CURRENCY, FIT[level], money)
}

export function useDebtTableFit(currency: CurrencyDto | undefined, contentKey: string) {
  const money = useMoneyFormat()
  const { i18n } = useTranslation()
  const [n, ref] = useFitLevel(DEBT_FIT_LEVELS, 0, `${i18n.language}|${recipeKey(money.recipe)}|${currency?.id ?? ''}|${contentKey}`)
  const level = Math.min(Math.max(n, 0), 3) as DebtFitLevel
  const cell = (amount: string) => debtCell(amount, currency, level, money)
  const title = (amount: string) => {
    const exact = debtCell(amount, currency, 0, money)
    return exact === cell(amount) ? undefined : exact
  }
  return { level, stacked: level >= 2, ref, cell, title }
}
