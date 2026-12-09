import { useContext, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { CalculatorInput } from '@/components/CalculatorInput'
import { amountCardInputClass, CardField } from '@/components/CardField'
import { Button } from '@/components/ui/button'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { editable } from '@/lib/money'
import type { CurrencyDto } from '@/api/dto/currency'
import { limitAmountFromInput } from './limitAmount'
import { PlanDash } from './monthLines'
import { CellFitContext, useCellMoney } from './cellMoney'
import type { PlanHint } from './planHint'
import { planHintClass } from './planHint'
import { UpcomingPaymentsPanel, type UpcomingQuery } from './UpcomingPaymentsPanel'
import { currencyLabels } from '@/lib/numberFormat/parseAmountInput'

interface LimitEditorProps {
  id: string
  name: string
  value: string
  currency: CurrencyDto | undefined
  onCommit: (amount: string | null) => void
  hint?: PlanHint
  /** set only for a cell that can have money still to come, so other cells fetch nothing */
  upcoming?: UpcomingQuery | null
  /** a line under the amount: what the plan buys (a debt's earlier payoff) */
  note?: ReactNode
}

// Desktop inline budget-cell editor (Vue's q-popup-edit).
export function LimitEditor({ id, name, value: currentValue, currency, onCommit, hint = null, upcoming = null, note = null }: LimitEditorProps) {
  const { t } = useTranslation()
  // the table's fit level: exact keeps the plan as entered, the narrower levels shorten it with the rest
  const fit = useContext(CellFitContext)
  const cell = useCellMoney()
  const money = useMoneyFormat()
  const [open, setOpen] = useState(false)
  const [value, setValue] = useState('')
  const [error, setError] = useState<string | null>(null)

  const commit = () => {
    const result = limitAmountFromInput(value)
    if (!result.ok) {
      setError(t('common.validation.invalid_formula'))
      return
    }
    onCommit(result.amount)
    setOpen(false)
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (next) {
          setValue(currentValue === '' ? '' : editable(currentValue))
          setError(null)
        }
      }}
    >
      <PopoverTrigger asChild>
        <button
          type="button"
          data-limit-trigger=""
          // min width: an unset plan is a lone dash, too small to hit beside the comment marker
          className={`w-full min-w-12 text-right underline-offset-2 hover:underline ${planHintClass(hint)}`}
          aria-label={`limit ${name}`}
        >
          {currentValue === '' ? <PlanDash /> : fit === 0 ? money.exact(currentValue, currency, { label: false, extraDigits: true }) : cell(currentValue, currency)}
        </button>
      </PopoverTrigger>
      <PopoverContent
        className="w-64 p-2"
        align="end"
        // focus handed back to the trigger draws its focus ring over the figure after every edit
        onCloseAutoFocus={(e) => e.preventDefault()}
      >
        <form
          className="flex flex-col gap-2"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            commit()
          }}
        >
          {/* the transaction dialog's amount card: label inside, borderless oversized input */}
          <CardField label={t('budgets.form.budget_limit.limit.label')} htmlFor={`limit-${id}`} error={error}>
            <div className={amountCardInputClass}>
              <CalculatorInput id={`limit-${id}`} autoFocus value={value} onChange={setValue} labels={currencyLabels(currency)} />
            </div>
          </CardField>
          {note}
          {upcoming ? (
            <UpcomingPaymentsPanel
              query={upcoming}
              onUse={(amount) => {
                setValue(amount)
                setError(null)
                document.getElementById(`limit-${id}`)?.focus()
              }}
            />
          ) : null}
          <Button type="submit" size="sm">
            {t('common.button.save.label')}
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}
