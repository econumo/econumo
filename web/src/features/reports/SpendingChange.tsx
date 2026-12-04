import { useTranslation } from 'react-i18next'
import { abs, cmp, isZero, sub } from '@/lib/decimal'
import { signedMoney, percent } from './reportFormat'
import type { ReportParams } from './reportTabs'

export function Change({ row, side, money, headline = false }: {
  row: { change: string; pct?: number | null; total: string; previous?: string }
  side: ReportParams['side']
  money: (amount: string) => string
  headline?: boolean
}) {
  const { t, i18n } = useTranslation()
  const shown = signedMoney(row.change, money)
  // a change below the formatter's precision reads as zero, so it is no change
  const sign = /[1-9]/.test(shown) ? Math.sign(Number(row.change)) : 0
  if (!sign) return <span className="text-muted-foreground">—</span>
  const color = (sign > 0) === (side === 'expense') ? 'text-expense' : 'text-income'
  // Cached reports can still carry a percentage for a sub-unit baseline.
  const previous = row.previous ?? sub(row.total, row.change)
  const detail = isZero(previous) ? t('reports.spending.new_activity')
    : row.pct != null && cmp(abs(previous), 1) >= 0 ? percent(row.pct, i18n.language, true) : null
  return <span className={`inline-flex max-w-full flex-wrap justify-end gap-x-1 tabular-nums ${color}`}>
    <span className="whitespace-nowrap">{shown}</span>
    {detail && <span className="self-baseline text-xs">{headline ? `(${detail})` : detail}</span>}
  </span>
}
