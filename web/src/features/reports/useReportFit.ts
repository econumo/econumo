import type { Id } from '@/api/types'
import { useFitLevel } from '@/hooks/useFitLevel'
import { useIsPhone } from '@/hooks/useIsPhone'
import { useReportMoney } from './reportFormat'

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
  const isPhone = useIsPhone()
  const report = useReportMoney(currencyId)
  const { exact, whole, compact, format } = report
  const [fit, ref] = useFitLevel(FIT_LEVELS, phoneWhole && isPhone ? 1 : 0, `${report.key}|${contentKey}`, undefined, fitOverflows)
  const money = fit === 2 ? compact : fit === 1 ? whole : exact
  const cell = (amount: string, signed = false) => ({
    children: signed ? format.signed(amount, money) : money(amount),
    title: fit === 0 ? undefined : signed ? format.signed(amount, exact) : exact(amount),
  })
  return { ...report, fit, ref, money, cell }
}
