import { useTranslation } from 'react-i18next'
import type { Id } from '@/api/types'
import { useFitLevel } from '@/hooks/useFitLevel'
import { useIsPhone } from '@/hooks/useIsPhone'
import { signedMoney, useCompactMoney, useMoney } from './reportFormat'

/** exact amounts, whole units, then short ones ("371.4B IRR") */
export const FIT_LEVELS = 3

// a fixed-layout table lets a cell's amount spill into its neighbour without
// widening the table, so the cells holding amounts are checked one by one
export const fitOverflows = (el: HTMLElement) =>
  el.scrollWidth > el.clientWidth + 1 ||
  [...el.querySelectorAll<HTMLElement>('[data-fit]')].some((cell) => cell.scrollWidth > cell.clientWidth + 1)

/**
 * The amounts of a report's table at the first level that fits its width: a
 * phone starts at whole units, and a shortened amount keeps the exact one on
 * hover. Attach `ref` to the table's box and mark the cells holding amounts
 * with `data-fit`.
 */
export function useReportFit(currencyId: Id | undefined, contentKey: string, { phoneWhole = true }: { phoneWhole?: boolean } = {}) {
  const { i18n } = useTranslation()
  const isPhone = useIsPhone()
  const exact = useMoney(currencyId)
  const whole = useMoney(currencyId, { whole: true })
  const compact = useCompactMoney(currencyId, i18n.language)
  // exact('1') stands for the currency's symbol and decimals, which may load later
  const [fit, ref] = useFitLevel(FIT_LEVELS, phoneWhole && isPhone ? 1 : 0, `${i18n.language}|${exact('1')}|${contentKey}`, undefined, fitOverflows)
  const money = fit === 2 ? compact : fit === 1 ? whole : exact
  const cell = (amount: string, signed = false) => ({
    children: signed ? signedMoney(amount, money) : money(amount),
    title: fit === 0 ? undefined : signed ? signedMoney(amount, exact) : exact(amount),
  })
  return { fit, ref, money, exact, whole, compact, cell }
}
