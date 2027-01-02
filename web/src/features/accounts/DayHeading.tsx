import { useTranslation } from 'react-i18next'
import type { CurrencyDto } from '@/api/dto/currency'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { isZero, sub } from '@/lib/decimal'
import type { DayTotal } from './dayTotals'

/** A day's name, followed by what its rows spent and received. */
export function DayHeading({ text, total, currency, highlighted }: {
  text: string
  total?: DayTotal
  currency: CurrencyDto
  /** a dragged row would land in this day */
  highlighted: boolean
}) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const figure = (amount: string, name: string) => {
    if (isZero(amount)) return null
    const { sign, number } = money.parts(amount, currency, { extraDigits: true, signed: true, label: false })
    return (
      <span title={name}>
        <span className="sr-only">{name} </span>
        {sign}
        {number}
      </span>
    )
  }
  return (
    <div
      className={`flex flex-wrap items-baseline gap-x-2 rounded-md px-2 pb-1 pt-4 text-xs ${highlighted ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
    >
      <span className="font-medium uppercase">{text}</span>
      {total ? (
        <span data-testid="day-total" className="flex flex-wrap gap-x-2 tabular-nums text-muted-foreground/70">
          {/* spending first: it follows the date on a payday too */}
          {figure(sub('0', total.spent), t('reports.cashflow.spent'))}
          {figure(total.received, t('reports.cashflow.income'))}
        </span>
      ) : null}
    </div>
  )
}
