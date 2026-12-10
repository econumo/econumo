import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { moneyFormatter, type MoneyFormatter } from '@/lib/money'
import { useNumberRecipe } from './useNumberFormat'

export function useMoneyFormat(): MoneyFormatter {
  const recipe = useNumberRecipe()
  const { i18n } = useTranslation()
  const lang = i18n.language
  return useMemo(() => moneyFormatter({ recipe, lang }), [recipe, lang])
}
