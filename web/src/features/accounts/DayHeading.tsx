import { useTranslation } from 'react-i18next'
import type { CurrencyDto } from '@/api/dto/currency'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { isZero, sub } from '@/lib/decimal'
import type { DayTotal } from './dayTotals'

/** A day's name with what its rows spent and received, in the column of their amounts. */
export function DayHeading({ text, total, currency, highlighted, besideMenu }: {
  text: string
  total?: DayTotal
  currency: CurrencyDto
  /** a dragged row would land in this day */
  highlighted: boolean
  /** the rows end in the menu button's column, kept also by a row without a menu */
  besideMenu: boolean
}) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const figure = (amount: string, name: string, className?: string) => {
    if (isZero(amount)) return null
    const { sign, number } = money.parts(amount, currency, { extraDigits: true, signed: true, label: false })
    return (
      <span title={name} className={className}>
        <span className="sr-only">{name} </span>
        {sign}
        {number}
      </span>
    )
  }
  return (
    <div
      className={`flex flex-wrap items-baseline gap-x-3 rounded-md px-2 pb-1 pt-4 text-xs ${highlighted ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
    >
      <span className="font-medium uppercase">{text}</span>
      {total ? (
        <span data-testid="day-total" className={`ml-auto flex flex-wrap justify-end gap-x-3 tabular-nums ${besideMenu ? 'mr-8' : ''}`}>
          {/* spending last: it keeps the right edge, one column down the list, on a payday too */}
          {figure(total.received, t('reports.cashflow.income'))}
          {figure(sub('0', total.spent), t('reports.cashflow.spent'), 'text-foreground/75')}
        </span>
      ) : null}
    </div>
  )
}
