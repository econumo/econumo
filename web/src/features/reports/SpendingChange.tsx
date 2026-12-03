import { useTranslation } from 'react-i18next'
import { signedMoney, percent } from './reportFormat'
import type { ReportParams } from './reportTabs'

export function Change({ row, side, money }: { row: { change: string; pct?: number | null }; side: ReportParams['side']; money: (amount: string) => string }) {
  const { i18n } = useTranslation()
  const sign = Math.sign(Number(row.change))
  const color = sign === 0 ? 'text-muted-foreground' : (sign > 0) === (side === 'expense') ? 'text-expense' : 'text-income'
  return <span className={`inline-flex flex-wrap justify-end gap-x-1 tabular-nums ${color}`}>{signedMoney(row.change, money)}{row.pct != null && <span className="text-xs self-baseline">{percent(row.pct, i18n.language, true)}</span>}</span>
}

