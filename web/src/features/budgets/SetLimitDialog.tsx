import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CalculatorInput } from '@/components/CalculatorInput'
import { amountCardInputClass, CardField } from '@/components/CardField'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { normalizeNumber } from '@/lib/money'
import { limitAmountFromInput } from './limitAmount'
import { UpcomingPaymentsPanel, type UpcomingQuery } from './UpcomingPaymentsPanel'

interface SetLimitDialogProps {
  target: { id: string; name: string; value: string } | null
  onClose: () => void
  onCommit: (elementId: string, amount: string | null) => void
  /** an income or savings amount: a plan to meet, not a spending limit */
  plan?: boolean
  /** set only for a cell that can have money still to come, so other cells fetch nothing */
  upcoming?: UpcomingQuery | null
  /** a line under the amount: what the plan buys (a debt's earlier payoff) */
  note?: ReactNode
  /** currency labels pasted text may carry (the element's symbol and code) */
  labels?: string[]
}

// Compact viewports' amount dialog (Vue's BudgetSetLimitModal), same unified amount rule.
export function SetLimitDialog({ target, onClose, onCommit, plan = false, upcoming = null, note = null, labels }: SetLimitDialogProps) {
  const { t } = useTranslation()
  const [value, setValue] = useState('')
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (target) {
      setValue(target.value === '' ? '' : normalizeNumber(target.value))
      setError(null)
    }
    // id/value only: both call sites build `target` as a fresh object literal every
    // render, so keying on the object itself would reset a mid-edit value on any
    // unrelated parent re-render (e.g. a background refetch while the dialog is open)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target?.id, target?.value])

  if (!target) {
    return null
  }

  const submit = () => {
    const result = limitAmountFromInput(value)
    if (!result.ok) {
      setError(t('common.validation.invalid_number'))
      return
    }
    onCommit(target.id, result.amount)
    onClose()
  }

  return (
    <ResponsiveDialog open onOpenChange={(o) => !o && onClose()} title={plan ? t('budgets.page.sheet.set_plan') : t('budgets.modal.set_limit_form.header')} description={target.name}>
      <form
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        {/* above the amount: the drawer grows upward, so the field and buttons keep their place */}
        {upcoming ? (
          <UpcomingPaymentsPanel
            query={upcoming}
            onUse={(amount) => {
              setValue(amount)
              setError(null)
              document.getElementById('set-limit-amount')?.focus()
            }}
          />
        ) : null}
        {/* the transaction dialog's amount card: label inside, borderless oversized input */}
        <CardField label={plan ? t('budgets.form.budget_limit.plan.label') : t('budgets.form.budget_limit.limit.label')} htmlFor="set-limit-amount" error={error}>
          <div className={amountCardInputClass}>
            <CalculatorInput id="set-limit-amount" autoFocus value={value} onChange={setValue} labels={labels} />
          </div>
        </CardField>
        {note}
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit">{t('common.button.save.label')}</Button>
        </div>
      </form>
    </ResponsiveDialog>
  )
}
