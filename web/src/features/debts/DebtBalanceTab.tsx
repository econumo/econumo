import { Fragment, useId, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage, apiFieldErrors } from '@/lib/apiError'
import { formatDate } from '@/lib/datetime'
import { add } from '@/lib/decimal'
import type { CurrencyDto } from '@/api/dto/currency'
import type { DebtDetailsDto, DebtSnapshotDto } from '@/api/dto/debt'
import { useCurrencies } from '@/features/currencies/queries'
import { debtDay, shiftDay } from './debtDates'
import { AmountField, DateField } from './debtFields'
import { useDeleteDebtReconciliation, useReconcileDebt } from './queries'
import { FitText } from './FitText'
import { RateChangesCard } from './RateChangesCard'
import { debtCell, useDebtTableFit } from './useDebtTableFit'
import { amountEcho, amountError, isNoFixed, plainAmount } from './useDebtForm'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'

// the card is econumo-card, so its fields take the dialog's own surface
const raisedField = 'bg-background'

const negate = (v: string) => (v.startsWith('-') ? v.slice(1) : `-${v}`)

/** a statement of 0 is the debt marked paid off: no difference to show */
const paidOffMark = (s: DebtSnapshotDto) => s.isOrigin !== 1 && Number(s.balance) === 0

/** what the statement says less what Econumo had worked out for its date */
function statementDifference(snapshot: DebtSnapshotDto): string {
  return add(snapshot.balance, negate(snapshot.computedBalance))
}

const BALANCE_SIZES = ['text-2xl', 'text-xl', 'text-lg']

/** The origin (the amount borrowed) and every statement with how far Econumo
 *  was off. A narrow table puts each date, with its note, on a row of its own
 *  above the amounts; the delete button stays on the amounts row. */
function StatementsTable({ snapshots, currency, lang, readOnly, deleteDisabled, onDelete }: {
  snapshots: DebtSnapshotDto[]
  /** undefined until the currency list loads */
  currency: CurrencyDto | undefined
  lang: string
  readOnly: boolean
  deleteDisabled: boolean
  onDelete: (snapshot: DebtSnapshotDto) => void
}) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const exact = (value: string) => debtCell(value, currency, 0, money)
  const computed = (s: DebtSnapshotDto) => (s.isOrigin === 1 ? null : s.computedBalance)
  const difference = (s: DebtSnapshotDto) => (s.isOrigin === 1 || paidOffMark(s) ? null : statementDifference(s))
  const contentKey = [
    readOnly ? 'readOnly' : '',
    ...snapshots.map((s) =>
      [debtDay(s.asOf, lang), s.isOrigin === 1 ? 'o' : '', paidOffMark(s) ? 'p' : '', exact(s.balance), ...[computed(s), difference(s)].map((v) => (v === null ? '—' : exact(v)))].join(' '),
    ),
  ].join('|')
  const fit = useDebtTableFit(currency, contentKey)
  const amountColumns = 3
  const head = 'py-1 pl-2 text-right font-normal'
  const amount = 'whitespace-nowrap py-1.5 pl-2 text-right'
  const cell = (value: string | null, className = amount) => (
    <td className={className} title={value === null ? undefined : fit.title(value)}>
      {value === null ? '—' : fit.cell(value)}
    </td>
  )

  const date = (s: DebtSnapshotDto) => (
    <>
      <span className="whitespace-nowrap">{debtDay(s.asOf, lang)}</span>
      {s.isOrigin === 1 ? <span className="block whitespace-normal text-xs text-muted-foreground">{t('debts.balance.origin')}</span> : null}
      {paidOffMark(s) ? <span className="block whitespace-normal text-xs text-muted-foreground">{t('debts.balance.paid_off')}</span> : null}
    </>
  )
  const amounts = (s: DebtSnapshotDto) => (
    <>
      {cell(s.balance)}
      {cell(computed(s), `${amount} hidden sm:table-cell`)}
      {cell(difference(s))}
      {readOnly ? null : (
        <td className="w-10 py-1.5 text-right">
          {s.isOrigin === 1 ? null : (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-8"
              disabled={deleteDisabled}
              aria-label={t('debts.balance.delete', { date: debtDay(s.asOf, lang) })}
              onClick={() => onDelete(s)}
            >
              <Trash2 className="size-4" />
            </Button>
          )}
        </td>
      )}
    </>
  )

  return (
    <div ref={fit.ref} data-fit={fit.level} className="overflow-x-auto border-t border-border">
      <table className="w-full text-sm">
        <thead>
          <tr className="text-xs text-muted-foreground">
            {fit.stacked ? null : (
              <th scope="col" className="py-1 text-left font-normal">
                {t('debts.balance.column.date')}
              </th>
            )}
            <th scope="col" className={head}>
              {t('debts.balance.column.statement')}
            </th>
            <th scope="col" className={`${head} hidden sm:table-cell`}>
              {t('debts.balance.column.econumo')}
            </th>
            <th scope="col" className={head}>
              {t('debts.balance.column.difference')}
            </th>
            {readOnly ? null : (
              <th scope="col" className="w-10 py-1">
                <span className="sr-only">{t('common.button.delete.label')}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {snapshots.map((s) =>
            fit.stacked ? (
              <Fragment key={s.id}>
                <tr data-testid="debt-reconciliation" className="border-t border-border">
                  <td colSpan={amountColumns} className="pt-1.5 text-left">
                    {date(s)}
                  </td>
                </tr>
                <tr data-testid="debt-reconciliation-amounts">{amounts(s)}</tr>
              </Fragment>
            ) : (
              <tr key={s.id} data-testid="debt-reconciliation" className="border-t border-border">
                <td className="py-1.5 text-left">{date(s)}</td>
                {amounts(s)}
              </tr>
            ),
          )}
        </tbody>
      </table>
    </div>
  )
}

/**
 * The debt's Balance tab: reconciling it with a lender's statement. It shows
 * what Econumo works out for today, a link under the table opening a form that states a new
 * statement balance as of a date between the start date and today (a second
 * one on the same date replaces the first), and the table of the origin (the
 * amount borrowed, kept) and every statement with how far Econumo was off,
 * each deletable. All in one card. `readOnly` (a guest) keeps the figures and
 * the table, without the button or the deletes.
 */
export function DebtBalanceTab({ details, amount, lang, readOnly = false }: { details: DebtDetailsDto; amount: (value: string) => string; lang: string; readOnly?: boolean }) {
  const { t } = useTranslation()
  const recipe = useNumberRecipe()
  const money = useMoneyFormat()
  const formId = useId()
  const online = useOnline()
  const { item, snapshots } = details
  const { data: currencies } = useCurrencies()
  const currency = currencies?.find((c) => c.id === item.currencyId)
  const reconcile = useReconcileDebt()
  const deleteReconciliation = useDeleteDebtReconciliation()
  const today = formatDate(new Date())
  const balanceText = amount(item.currentBalance)
  const [formOpen, setFormOpen] = useState(false)
  const [balance, setBalance] = useState('')
  const [date, setDate] = useState(today)
  const [errors, setErrors] = useState<{ balance?: string; date?: string }>({})
  const [serverError, setServerError] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<DebtSnapshotDto | null>(null)

  const closeForm = () => {
    setFormOpen(false)
    setBalance('')
    setDate(today)
    setErrors({})
    setServerError(null)
  }

  const submit = async () => {
    setServerError(null)
    const next = {
      balance: amountError(balance, t, false, recipe),
      // the start day's balance is the amount borrowed, corrected in Settings
      date: date <= item.startDate || date > today ? t('debts.balance.form.date_range') : undefined,
    }
    setErrors(next)
    if (next.balance || next.date) {
      return
    }
    try {
      await reconcile.mutateAsync({ id: item.id, balance: plainAmount(balance, recipe) ?? balance.trim(), balanceDate: date })
      closeForm()
    } catch (err) {
      const named = { balance: apiFieldErrors(err, 'balance')?.[0], date: apiFieldErrors(err, 'balanceDate')?.[0] }
      setErrors(named)
      if (!named.balance && !named.date) {
        setServerError(apiErrorMessage(err))
      }
    }
  }

  return (
    <div className="flex flex-col gap-5">
      {readOnly ? null : <OfflineNotice />}
      <div data-testid="debt-balance-card" className="rounded-lg bg-econumo-card px-4 py-1.5">
        <div data-testid="debt-balance-summary" className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 pb-3 pt-1.5">
          <div className="flex min-w-0 flex-1 basis-40 flex-col gap-0.5">
            <span className="text-sm text-muted-foreground">{t('debts.balance.econumo')}</span>
            <p data-testid="debt-balance-hint" className="text-sm text-muted-foreground">
              {t(isNoFixed(item.schedule) ? 'debts.balance.hint_none' : 'debts.balance.hint')}
            </p>
          </div>
          <FitText as="span" nowrap sizes={BALANCE_SIZES} contentKey={balanceText} className="flex-auto text-right tabular-nums">
            {balanceText}
          </FitText>
        </div>
        <StatementsTable snapshots={snapshots} currency={currency} lang={lang} readOnly={readOnly} deleteDisabled={!online || deleteReconciliation.isPending} onDelete={setDeleting} />
        {readOnly ? null : formOpen ? (
          <section aria-label={t('debts.balance.enter')} className="border-t border-border py-3">
            <form
              className="flex flex-col gap-3"
              noValidate
              onSubmit={(e) => {
                e.preventDefault()
                void submit()
              }}
            >
              <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                <div className="min-w-0 flex-1">
                  <AmountField
                    id={`${formId}-balance`}
                    label={t('debts.balance.form.balance')}
                    value={balance}
                    symbol={currency?.symbol ?? ''}
                    code={currency?.code}
                    error={errors.balance}
                    cardClassName={raisedField}
                    echo={amountEcho(balance, currency, money)}
                    onChange={(value) => {
                      setErrors((prev) => ({ ...prev, balance: undefined }))
                      setBalance(value)
                    }}
                  />
                </div>
                <DateField
                  label={t('debts.balance.form.date')}
                  value={date}
                  min={item.startDate ? shiftDay(item.startDate, 1) : undefined}
                  max={today}
                  error={errors.date}
                  cardClassName={raisedField}
                  onChange={(day) => {
                    setErrors((prev) => ({ ...prev, date: undefined }))
                    setDate(day)
                  }}
                />
              </div>
              {serverError ? (
                <p role="alert" className="text-sm text-destructive">
                  {serverError}
                </p>
              ) : null}
              <div className="flex justify-end gap-2">
                <Button type="button" variant="ghost" onClick={closeForm}>
                  {t('common.button.cancel.label')}
                </Button>
                <Button type="submit" disabled={reconcile.isPending || !online}>
                  {t('debts.balance.form.save')}
                </Button>
              </div>
            </form>
          </section>
        ) : (
          <div className="border-t border-border py-1.5">
            <button
              type="button"
              disabled={!online}
              className="inline-flex items-center gap-1 text-sm text-econumo-link disabled:opacity-50"
              onClick={() => setFormOpen(true)}
            >
              <Plus className="size-4" aria-hidden="true" />
              {t('debts.balance.enter')}
            </button>
          </div>
        )}
      </div>

      {isNoFixed(item.schedule) ? null : (
        <RateChangesCard details={details} amount={amount} currency={currency} lang={lang} readOnly={readOnly} />
      )}

      <ConfirmDialog
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        onConfirm={() => {
          const target = deleting
          setDeleting(null)
          if (target) {
            setServerError(null)
            deleteReconciliation.mutate({ id: item.id, reconciliationId: target.id }, { onError: (err) => setServerError(apiErrorMessage(err)) })
          }
        }}
        title={t(deleting && paidOffMark(deleting) ? 'debts.balance.delete_paid_off_confirm.title' : 'debts.balance.delete_confirm.title')}
        question={t(deleting && paidOffMark(deleting) ? 'debts.balance.delete_paid_off_confirm.question' : 'debts.balance.delete_confirm.question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </div>
  )
}
