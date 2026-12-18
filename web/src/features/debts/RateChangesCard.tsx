import { Fragment, useId, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage, apiFieldErrors } from '@/lib/apiError'
import { formatDate } from '@/lib/datetime'
import type { CurrencyDto } from '@/api/dto/currency'
import type { DebtDetailsDto, DebtRateChangeDto } from '@/api/dto/debt'
import { debtDay } from './debtDates'
import { AmountField, DateField } from './debtFields'
import { paymentInForce, ratePercent } from './rateChanges'
import { useAddDebtRateChange, useDeleteDebtRateChange } from './queries'
import { debtCell, useDebtTableFit } from './useDebtTableFit'
import { amountEcho, amountError, plainAmount } from './useDebtForm'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'

const raisedField = 'bg-background'

function RateForm({ details, currency, amountEchoOf, rate: initialRate, payment: initialPayment, onClose }: { details: DebtDetailsDto; currency: Parameters<typeof amountEcho>[1]; amountEchoOf: (raw: string) => string | null; rate: string; payment: string; onClose: () => void }) {
  const { t } = useTranslation()
  const recipe = useNumberRecipe()
  const formId = useId()
  const online = useOnline()
  const add = useAddDebtRateChange()
  const today = formatDate(new Date())
  const [rate, setRate] = useState(initialRate)
  const [payment, setPayment] = useState(initialPayment)
  const [date, setDate] = useState(today)
  const [errors, setErrors] = useState<{ rate?: string; payment?: string; date?: string }>({})
  const [serverError, setServerError] = useState<string | null>(null)

  const submit = async () => {
    setServerError(null)
    const next = { rate: amountError(rate, t, false, recipe), payment: amountError(payment, t, true, recipe), date: undefined }
    setErrors(next)
    if (next.rate || next.payment) {
      return
    }
    try {
      await add.mutateAsync({ id: details.item.id, date, annualRate: plainAmount(rate, recipe) ?? rate.trim(), payment: plainAmount(payment, recipe) ?? payment.trim() })
      onClose()
    } catch (err) {
      const named = { rate: apiFieldErrors(err, 'annualRate')?.[0], payment: apiFieldErrors(err, 'payment')?.[0], date: apiFieldErrors(err, 'date')?.[0] }
      setErrors(named)
      if (!named.rate && !named.payment && !named.date) {
        setServerError(apiErrorMessage(err))
      }
    }
  }

  return (
    <form
      className="flex flex-col gap-3"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
        <DateField
          label={t('debts.rates.form.date')}
          value={date}
          min={details.item.startDate || undefined}
          error={errors.date}
          cardClassName={raisedField}
          onChange={(day) => {
            setErrors((prev) => ({ ...prev, date: undefined }))
            setDate(day)
          }}
        />
        <div className="min-w-0 flex-1">
          <AmountField
            id={`${formId}-rate`}
            label={t('debts.rates.form.rate')}
            value={rate}
            symbol="%"
            error={errors.rate}
            cardClassName={raisedField}
            onChange={(value) => {
              setErrors((prev) => ({ ...prev, rate: undefined }))
              setRate(value)
            }}
          />
        </div>
        <div className="min-w-0 flex-1">
          <AmountField
            id={`${formId}-payment`}
            label={t('debts.rates.form.payment')}
            value={payment}
            symbol={currency?.symbol ?? ''}
            code={currency?.code}
            error={errors.payment}
            cardClassName={raisedField}
            echo={amountEchoOf(payment)}
            onChange={(value) => {
              setErrors((prev) => ({ ...prev, payment: undefined }))
              setPayment(value)
            }}
          />
        </div>
      </div>
      {serverError ? (
        <p role="alert" className="text-sm text-destructive">
          {serverError}
        </p>
      ) : null}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onClose}>
          {t('common.button.cancel.label')}
        </Button>
        <Button type="submit" disabled={add.isPending || !online}>
          {t('debts.rates.form.save')}
        </Button>
      </div>
    </form>
  )
}

/** The rate changes, the derived start row first. A narrow table puts each
 *  date (or "From the start" with its note) on a row of its own above the
 *  rate and payment; the delete button stays on the amounts row. The rate
 *  keeps its percent form: only the payment is fitted. */
function RatesTable({ details, originPayment, derived, currency, lang, readOnly, deleteDisabled, onDelete }: {
  details: DebtDetailsDto
  originPayment: string
  derived: boolean
  /** undefined until the currency list loads */
  currency: CurrencyDto | undefined
  lang: string
  readOnly: boolean
  deleteDisabled: boolean
  onDelete: (change: DebtRateChangeDto) => void
}) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const { item, rateChanges } = details
  const rows = [
    ...(derived ? [{ key: 'derived', date: null, rate: ratePercent(money, item.impliedAnnualRate), payment: originPayment, change: null }] : []),
    ...rateChanges.map((r) => ({ key: r.id, date: debtDay(r.date, lang), rate: ratePercent(money, r.annualRate), payment: r.payment, change: r })),
  ]
  const contentKey = [readOnly ? 'readOnly' : '', ...rows.map((r) => [r.date ?? t('debts.rates.from_start'), r.rate, debtCell(r.payment, currency, 0, money)].join(' '))].join('|')
  const fit = useDebtTableFit(currency, contentKey)
  const amountColumns = 2
  const head = 'py-1 pl-2 text-right font-normal'
  const amount = 'whitespace-nowrap py-1.5 pl-2 text-right'

  const date = (row: (typeof rows)[number]) =>
    row.date === null ? (
      <>
        {t('debts.rates.from_start')}
        <span className="block whitespace-normal text-xs text-muted-foreground">{t('debts.rates.from_terms')}</span>
      </>
    ) : (
      <span className="whitespace-nowrap">{row.date}</span>
    )
  const amounts = (row: (typeof rows)[number]) => (
    <>
      <td className={amount}>{row.rate}</td>
      <td className={amount} title={fit.title(row.payment)}>
        {fit.cell(row.payment)}
      </td>
      {readOnly ? null : (
        <td className="w-10 py-1.5 text-right">
          {row.change === null ? null : (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-8"
              disabled={deleteDisabled}
              aria-label={t('debts.rates.delete', { date: row.date })}
              onClick={() => row.change && onDelete(row.change)}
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
                {t('debts.rates.column.date')}
              </th>
            )}
            <th scope="col" className={head}>
              {t('debts.rates.column.rate')}
            </th>
            <th scope="col" className={head}>
              {t('debts.rates.column.payment')}
            </th>
            {readOnly ? null : (
              <th scope="col" className="w-10 py-1">
                <span className="sr-only">{t('common.button.delete.label')}</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) =>
            fit.stacked ? (
              <Fragment key={row.key}>
                <tr data-testid="debt-rate-change" className="border-t border-border">
                  <td colSpan={amountColumns} className="pt-1.5 text-left">
                    {date(row)}
                  </td>
                </tr>
                <tr data-testid="debt-rate-change-amounts">{amounts(row)}</tr>
              </Fragment>
            ) : (
              <tr key={row.key} data-testid="debt-rate-change" className="border-t border-border">
                <td className="py-1.5 text-left">{date(row)}</td>
                {amounts(row)}
              </tr>
            ),
          )}
        </tbody>
      </table>
    </div>
  )
}

/**
 * The Balance tab's rate changes: the yearly rate and regular payment from a
 * date on. With no stored row on the start date the first line is derived from
 * the loan's own terms (the implied rate and the origin's payment) and cannot
 * be deleted; every stored row can. `readOnly` keeps the table only.
 */
export function RateChangesCard({ details, amount, currency, lang, readOnly }: { details: DebtDetailsDto; amount: (value: string) => string; currency: CurrencyDto | undefined; lang: string; readOnly: boolean }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const online = useOnline()
  const remove = useDeleteDebtRateChange()
  const [deleting, setDeleting] = useState<DebtRateChangeDto | null>(null)
  const [serverError, setServerError] = useState<string | null>(null)
  const [formOpen, setFormOpen] = useState(false)
  const { item, snapshots, rateChanges } = details
  const today = formatDate(new Date())
  const originPayment = snapshots.find((s) => s.isOrigin === 1)?.payment ?? item.payment
  const derived = !rateChanges.some((r) => r.date === item.startDate)
  const prefillRate = item.annualRate
  const prefillPayment = paymentInForce(rateChanges, today, originPayment)

  return (
    <section data-testid="debt-rates-card" aria-label={t('debts.rates.title')} className="flex flex-col gap-3">
      <div className="rounded-lg bg-econumo-card px-4 py-1.5">
        <div data-testid="debt-rate-summary" className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 pb-3 pt-1.5">
          <span className="min-w-0 flex-1 basis-40 text-sm text-muted-foreground">{t('debts.rates.title')}</span>
          <span className="ml-auto flex flex-col items-end gap-0.5 text-right">
            <span className="text-2xl tabular-nums">{ratePercent(money, prefillRate)}</span>
            <span className="text-sm text-muted-foreground">{t('debts.rates.per_month', { amount: amount(prefillPayment) })}</span>
          </span>
        </div>
        <RatesTable details={details} originPayment={originPayment} derived={derived} currency={currency} lang={lang} readOnly={readOnly} deleteDisabled={!online || remove.isPending} onDelete={setDeleting} />
        {readOnly ? null : formOpen ? (
          <section aria-label={t('debts.rates.add')} className="border-t border-border py-3">
            <RateForm key={prefillRate + '|' + prefillPayment} details={details} currency={currency} amountEchoOf={(raw) => amountEcho(raw, currency, money)} rate={prefillRate} payment={prefillPayment} onClose={() => setFormOpen(false)} />
          </section>
        ) : (
          <div className="border-t border-border py-1.5">
            <button type="button" disabled={!online} className="inline-flex items-center gap-1 text-sm text-econumo-link disabled:opacity-50" onClick={() => setFormOpen(true)}>
              <Plus className="size-4" aria-hidden="true" />
              {t('debts.rates.add')}
            </button>
          </div>
        )}
      </div>
      {serverError ? (
        <p role="alert" className="text-sm text-destructive">
          {serverError}
        </p>
      ) : null}
      <ConfirmDialog
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        onConfirm={() => {
          const target = deleting
          setDeleting(null)
          if (target) {
            setServerError(null)
            remove.mutate({ id: item.id, rateChangeId: target.id }, { onError: (err) => setServerError(apiErrorMessage(err)) })
          }
        }}
        title={t('debts.rates.delete_confirm.title')}
        question={t('debts.rates.delete_confirm.question')}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </section>
  )
}
