import { Fragment, useCallback, useEffect, useId, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { CoinLoader } from '@/components/CoinLoader'
import { fullCurrencyLabel } from '@/components/CurrencySelect'
import { EntityIcon } from '@/components/EntityIcon'
import { OfflineNotice } from '@/components/OfflineNotice'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDate } from '@/lib/datetime'
import { pluralPick } from '@/lib/plural'
import { currencyLabel } from '@/lib/numberFormat/recipe'
import { add, cmp, isNegative, sub } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useUiStore } from '@/app/uiStore'
import type { DebtDetailsTab } from '@/app/uiStore'
import type { CurrencyDto } from '@/api/dto/currency'
import type { DebtDetailsDto, DebtDto } from '@/api/dto/debt'
import { useCurrencies } from '@/features/currencies/queries'
import { debtDay, debtMonth } from './debtDates'
import { isNoFixed } from './useDebtForm'
import { DebtBalanceTab } from './DebtBalanceTab'
import { DebtSettingsForm } from './DebtSettingsForm'
import { paymentInForce, ratePercent } from './rateChanges'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useDebt, useDebtForecast, useFetchDebtForEdit } from './queries'
import { useDebtDangerActions } from './useDebtDangerActions'
import { useDebtMoney, usePaymentsLeft } from './useDebtMoney'
import { debtCell, useDebtTableFit } from './useDebtTableFit'
import { FitText } from './FitText'

const HEADLINE_SIZES = ['text-3xl', 'text-2xl', 'text-xl']

function SectionHeading({ id, children }: { id?: string; children: ReactNode }) {
  return (
    <h3 id={id} className="mb-2 text-sm uppercase tracking-wide text-muted-foreground">
      {children}
    </h3>
  )
}

/** A label and its value; a value that cannot sit beside the label moves
 *  under it. `parts` are joined by " · " and break before a separator first
 *  (the "·" stays with the part after it):
 *  their own spaces do not break, and only a part wider than the card breaks
 *  inside it (overflow-wrap) rather than paint past the card */
function Figure({ label, parts, children }: { label: string; parts?: string[]; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-baseline justify-between gap-x-3 py-1.5">
      <dt className="shrink-0 text-sm text-muted-foreground">{label}</dt>
      <dd className="ml-auto min-w-0 text-right text-sm [overflow-wrap:anywhere]">
        {parts
          ? parts.map((part, i) => (
              <Fragment key={i}>
                {i > 0 ? ' ·\u00a0' : null}
                <span data-part="">{part.replace(/ /g, '\u00a0')}</span>
              </Fragment>
            ))
          : children}
      </dd>
    </div>
  )
}

function DangerAction({ description, children }: { description: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-2 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
      <p className="text-sm text-muted-foreground">{description}</p>
      <div className="shrink-0 [&_button]:h-11 [&_button]:w-full sm:[&_button]:w-auto">{children}</div>
    </div>
  )
}

/** the irreversible actions, on a tab of their own; each asks first */
function DangerZone({
  canMarkPaidOff,
  canReopen,
  busy,
  onMarkPaidOff,
  onReopen,
  onDelete,
}: {
  canMarkPaidOff: boolean
  canReopen: boolean
  busy: boolean
  onMarkPaidOff: () => void
  onReopen: () => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  // both need the server: offline they stay listed, greyed out
  const online = useOnline()
  // the tab names the zone: the card needs no heading of its own
  return (
    <div className="rounded-lg border border-destructive/30 bg-destructive/5 px-4 py-1">
      <div className="divide-y divide-destructive/20">
        {canMarkPaidOff ? (
          <DangerAction description={t('debts.review.danger.paid_off')}>
            <Button type="button" variant="secondary" disabled={busy || !online} onClick={onMarkPaidOff}>
              {t('debts.details.mark_paid_off')}
            </Button>
          </DangerAction>
        ) : null}
        {canReopen ? (
          <DangerAction description={t('debts.review.danger.reopen')}>
            <Button type="button" variant="secondary" disabled={busy || !online} onClick={onReopen}>
              {t('debts.details.reopen')}
            </Button>
          </DangerAction>
        ) : null}
        <DangerAction description={t('debts.review.danger.delete')}>
          <Button type="button" variant="destructive" disabled={!online} onClick={onDelete}>
            {t('common.button.delete.label')}
          </Button>
        </DangerAction>
      </div>
    </div>
  )
}

// underlined like the Reports tabs: the selected tab carries a 2px rule as
// wide as its label, overlapping the header block's 1px border (-mb-px)
const tabClass =
  '-mb-px h-auto flex-none rounded-none border-0 border-b-2 border-transparent px-0 py-2.5 text-sm font-normal text-muted-foreground shadow-none after:hidden hover:text-foreground focus-visible:ring-0 focus-visible:outline-none focus-visible:underline data-active:border-foreground data-active:bg-transparent data-active:text-foreground dark:data-active:border-foreground dark:data-active:bg-transparent'

// Balance (reconciling with a statement) needs the loan's facts: a debt not
// set up has no such tab. Settings changes the debt: a reader who cannot plan
// in its budget (a guest, an archived budget) or a paid-off debt gets none. The
// Danger zone needs the right to plan (canEdit, independent of the debt's
// status); on a paid-off debt it offers Reopen and Delete only
const TABS: { value: DebtDetailsTab; label: string; setUpOnly?: boolean; editOnly?: boolean; writable?: boolean }[] = [
  { value: 'overview', label: 'debts.review.tab.overview' },
  { value: 'balance', label: 'debts.review.tab.balance', setUpOnly: true },
  { value: 'settings', label: 'debts.review.tab.settings', editOnly: true, writable: true },
  { value: 'danger', label: 'debts.review.danger.title', editOnly: true },
]

// a rate change sets a new regular payment from its date; Settings keeps the
// contract's own, so it names the one in force when they differ
function paymentChangedSince(details: DebtDetailsDto | undefined, debt: DebtDto): string | undefined {
  if (!details || debt.isSetUp !== 1) {
    return undefined
  }
  const now = paymentInForce(details.rateChanges, formatDate(new Date()), debt.payment)
  return cmp(now, debt.payment) === 0 ? undefined : now
}

function DebtReview({ debtId, initialTab, onClose }: { debtId: string; initialTab: DebtDetailsTab; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const { data, error: loadError } = useDebt(debtId)
  const money = useDebtMoney()
  const fetchDebtForEdit = useFetchDebtForEdit()
  const [tab, setTab] = useState<DebtDetailsTab>(initialTab)
  // the debt the Settings form was built from, loaded afresh: a cached copy
  // could send back facts another device has corrected since
  const [editDebt, setEditDebt] = useState<DebtDto | null>(null)
  const [formKey, setFormKey] = useState(0)
  // a reload on its way replaces the form: Finish setup focuses the new one
  const [reloading, setReloading] = useState(false)
  const dirty = useRef(false)
  const [focusMissing, setFocusMissing] = useState(initialTab === 'settings')
  const [error, setError] = useState<string | null>(null)

  const item = data?.item
  // canEdit: may plan in the unarchived budget; a paid-off debt is read-only until reopened
  const canEdit = item?.canEdit === 1
  const paidOff = item?.status === 'paid_off'
  const canWrite = canEdit && !paidOff
  const tabShown = (entry: (typeof TABS)[number]) =>
    !!item && (!entry.setUpOnly || item.isSetUp === 1) && (!entry.editOnly || (entry.writable ? canWrite : canEdit))
  // a read-only debt opened on Settings (Finish setup from a stale screen) shows its Overview
  const shownTab = item && TABS.some((entry) => entry.value === tab && entry.editOnly && !tabShown(entry)) ? 'overview' : tab

  // Each visit to Settings reloads the debt, unless the form holds edits: those
  // stay across a look at the Overview
  const loadSettings = useCallback(() => {
    if (dirty.current) {
      return
    }
    setError(null)
    setReloading(true)
    fetchDebtForEdit(debtId)
      .then((fresh) => {
        if (!dirty.current) {
          setEditDebt(fresh.item)
          setFormKey((k) => k + 1)
        }
      })
      .catch((err: unknown) => {
        setError(apiErrorMessage(err))
        // the form built from the last load may predate another device's edit:
        // saving it would send those facts back
        if (!dirty.current) {
          setEditDebt(null)
        }
      })
      .finally(() => setReloading(false))
  }, [debtId, fetchDebtForEdit])

  const opened = useRef(false)
  // a reader who cannot edit has no Settings tab: nothing to load for it
  useEffect(() => {
    if (!opened.current && initialTab === 'settings' && item) {
      opened.current = true
      if (canWrite) {
        loadSettings()
      }
    }
  }, [initialTab, item, canWrite, loadSettings])

  const switchTab = (next: DebtDetailsTab) => {
    setTab(next)
    if (next === 'settings') {
      loadSettings()
    }
  }

  // a write from Settings (a save, Mark as paid off) rebuilds the form from the
  // debt as stored now, so a later edit cannot send the terms from before it,
  // and shows its result on the Overview
  const showSaved = (saved: DebtDto) => {
    dirty.current = false
    setEditDebt(saved)
    setFormKey((k) => k + 1)
    setTab('overview')
  }

  const onDirtyChange = useCallback((value: boolean) => {
    dirty.current = value
  }, [])

  const danger = useDebtDangerActions({ onPaidOff: showSaved, onReopened: showSaved, onDeleted: onClose, onError: setError })

  // the tab bar sits in the dialog's header block, outside the scrolling body;
  // the Tabs root wraps the dialog so its context reaches both through the portal
  const tabBar = item ? (
    <div className="w-full">
      <TabsList variant="line" className="h-auto w-full items-end justify-start gap-5 rounded-none bg-transparent p-0">
        {TABS.filter(tabShown).map(({ value, label }) => (
          <TabsTrigger key={value} value={value} className={tabClass}>
            {t(label)}
          </TabsTrigger>
        ))}
      </TabsList>
    </div>
  ) : undefined

  return (
    <Tabs value={shownTab} onValueChange={(v) => switchTab(v as DebtDetailsTab)} className="contents">
      <ResponsiveDialog
        open
        onOpenChange={(o) => !o && onClose()}
        title={item?.name ?? t('debts.form.header')}
        titleIcon={item ? <EntityIcon name={item.icon} className="text-xl text-muted-foreground" /> : undefined}
        subheader={tabBar}
        fullScreen
        size="column"
      >
        <div className="flex w-full flex-col gap-5 pb-2">
          {item && data ? (
            <>
              <TabsContent value="overview" className="flex flex-col gap-5">
                <ReviewContent
                  details={data}
                  lang={i18n.language}
                  onFinishSetup={() => {
                    setFocusMissing(true)
                    switchTab('settings')
                  }}
                />
              </TabsContent>
              {item.isSetUp === 1 ? (
                <TabsContent value="balance" className="flex flex-col gap-5">
                  <DebtBalanceTab details={data} amount={(value) => money(value, item)} lang={i18n.language} readOnly={!canWrite} />
                </TabsContent>
              ) : null}
              {canWrite ? (
                <>
                  {/* kept mounted: edits survive a look at the Overview */}
                  <TabsContent value="settings" forceMount hidden={tab !== 'settings'} className="flex flex-col gap-6">
                    {/* a clean form is replaced by the reload: editing it meanwhile would be lost or send stale facts */}
                    {editDebt && !reloading ? (
                      <DebtSettingsForm
                        key={formKey}
                        debt={editDebt}
                        paymentNow={paymentChangedSince(data, editDebt)}
                        onDirtyChange={onDirtyChange}
                        focusMissing={focusMissing && tab === 'settings' && !reloading}
                        onFocused={() => setFocusMissing(false)}
                        onSaved={showSaved}
                      />
                    ) : error ? null : (
                      <div className="flex justify-center py-12">
                        <CoinLoader />
                      </div>
                    )}
                  </TabsContent>
                </>
              ) : null}
              {canEdit ? (
                <TabsContent value="danger" className="flex flex-col gap-5">
                  <OfflineNotice />
                  <DangerZone
                    canMarkPaidOff={item.isSetUp === 1 && item.status === 'active'}
                    canReopen={paidOff}
                    busy={danger.markingPaidOff || danger.reopening}
                    onMarkPaidOff={() => {
                      setError(null)
                      danger.askMarkPaidOff(debtId)
                    }}
                    onReopen={() => {
                      setError(null)
                      danger.reopen(debtId)
                    }}
                    onDelete={() => {
                      setError(null)
                      danger.askDelete(debtId)
                    }}
                  />
                </TabsContent>
              ) : null}
            </>
          ) : null}
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          {!data && loadError ? (
            <p role="alert" className="text-sm text-destructive">
              {apiErrorMessage(loadError)}
            </p>
          ) : null}
        </div>

        {danger.dialogs}
      </ResponsiveDialog>
    </Tabs>
  )
}

interface PaymentRow {
  key: string
  date: string
  payment: string
  interest: string
  principal: string
  balance: string
}

// a long forecast (a mortgage runs to hundreds of payments) keeps its payoff
// end and the payments nearest today; the middle opens on request
const FORECAST_FOLD_ABOVE = 24
const FORECAST_KEEP_END = 3
const FORECAST_KEEP_NEAR = 12

function PaymentDate({ row, lang, overdue }: { row: PaymentRow; lang: string; overdue?: boolean }) {
  const { t } = useTranslation()
  return (
    <>
      {debtDay(row.date, lang)}
      {overdue ? <span className="ml-1.5 text-xs text-muted-foreground">{t('debts.details.forecast.overdue')}</span> : null}
    </>
  )
}

function PaymentAmounts({ row, splits, fit }: { row: PaymentRow; splits: boolean; fit: ReturnType<typeof useDebtTableFit> }) {
  const amount = 'whitespace-nowrap py-1.5 pl-3 text-right'
  const cell = (value: string, className = amount) => (
    <td className={className} title={fit.title(value)}>
      {fit.cell(value)}
    </td>
  )
  return (
    <>
      {cell(row.payment)}
      {splits ? (
        <>
          {cell(row.interest)}
          {cell(row.principal, `${amount} hidden sm:table-cell`)}
          {row.balance === '' ? <td className={amount}>—</td> : cell(row.balance)}
        </>
      ) : null}
    </>
  )
}

/** One table, newest first: the projected payments (when shown) on top, latest
 *  first down to the next due, muted and italic, then a "Recorded" line and
 *  the booked payments (not "Today": a booked payment may be dated ahead, and
 *  an overdue projected due behind). `splits` adds the interest, principal and balance columns,
 *  which need the terms; Principal (payment less interest) is left out on a
 *  phone, where five amounts do not fit. A narrow table puts each date on a
 *  row of its own above the amounts */
function PaymentsTable({ booked, projected, splits, currency, lang, today }: {
  booked: PaymentRow[]
  /** soonest first, as the server sends them; null while not shown */
  projected: PaymentRow[] | null
  splits: boolean
  currency: CurrencyDto | undefined
  lang: string
  /** "YYYY-MM-DD": a projected due before it is still unpaid */
  today: string
}) {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const [unfolded, setUnfolded] = useState(false)
  const head = 'py-1 pl-3 text-right font-normal'
  const latestFirst = projected ? [...projected].reverse() : []
  const folded = !unfolded && latestFirst.length > FORECAST_FOLD_ABOVE
  const hidden = folded ? latestFirst.length - FORECAST_KEEP_END - FORECAST_KEEP_NEAR : 0
  const projectedEnd = folded ? latestFirst.slice(0, FORECAST_KEEP_END) : latestFirst
  const projectedNear = folded ? latestFirst.slice(latestFirst.length - FORECAST_KEEP_NEAR) : []
  const shownProjected = [...projectedEnd, ...projectedNear]
  const isOverdue = (row: PaymentRow) => row.date.slice(0, 10) < today
  const exact = (value: string) => debtCell(value, currency, 0, money)
  const rowKey = (row: PaymentRow, overdue: boolean) =>
    [debtDay(row.date, lang), overdue ? 'o' : '', exact(row.payment), ...(splits ? [exact(row.interest), exact(row.principal), row.balance === '' ? '—' : exact(row.balance)] : [])].join(' ')
  const contentKey = [splits ? 'splits' : '', ...shownProjected.map((row) => rowKey(row, isOverdue(row))), ...booked.map((row) => rowKey(row, false))].join('|')
  const fit = useDebtTableFit(currency, contentKey)
  const amountColumns = splits ? 4 : 1
  const columns = amountColumns + (fit.stacked ? 0 : 1)

  const entry = (row: PaymentRow, testId: string, className: string, overdue?: boolean) =>
    fit.stacked ? (
      <Fragment key={row.key}>
        <tr data-testid={testId} className={`border-t border-border ${className}`}>
          <th scope="row" colSpan={amountColumns} className="pt-1.5 text-left font-normal">
            <PaymentDate row={row} lang={lang} overdue={overdue} />
          </th>
        </tr>
        <tr data-testid="debt-payment-amounts" className={className}>
          <PaymentAmounts row={row} splits={splits} fit={fit} />
        </tr>
      </Fragment>
    ) : (
      <tr key={row.key} data-testid={testId} className={`border-t border-border ${className}`}>
        <td className="whitespace-nowrap py-1.5 text-left">
          <PaymentDate row={row} lang={lang} overdue={overdue} />
        </td>
        <PaymentAmounts row={row} splits={splits} fit={fit} />
      </tr>
    )
  const projectedRow = (row: PaymentRow) => entry(row, 'debt-forecast-payment', 'text-muted-foreground italic', isOverdue(row))
  return (
    <div className="rounded-lg bg-econumo-card px-4 py-1.5">
      <div ref={fit.ref} data-fit={fit.level} className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-xs text-muted-foreground">
              {fit.stacked ? null : (
                <th scope="col" className="py-1 text-left font-normal">
                  {t('debts.details.column.date')}
                </th>
              )}
              <th scope="col" className={head}>
                {t('debts.details.column.amount')}
              </th>
              {splits ? (
                <>
                  <th scope="col" className={head}>
                    {t('debts.details.column.interest')}
                  </th>
                  <th scope="col" className={`${head} hidden sm:table-cell`}>
                    {t('debts.details.column.principal')}
                  </th>
                  <th scope="col" className={head}>
                    {t('debts.details.column.balance')}
                  </th>
                </>
              ) : null}
            </tr>
          </thead>
          <tbody>
            {projectedEnd.map(projectedRow)}
            {folded ? (
              <>
                <tr className="border-t border-border">
                  <td colSpan={columns} className="py-1 text-center">
                    <button type="button" className="text-xs text-econumo-link hover:underline" onClick={() => setUnfolded(true)}>
                      {pluralPick(t('debts.details.forecast.more'), hidden, i18n.language)}
                    </button>
                  </td>
                </tr>
                {projectedNear.map(projectedRow)}
              </>
            ) : null}
            {projected ? (
              <tr data-testid="debt-payments-recorded" className="border-t border-foreground/30">
                <td colSpan={columns} className="pt-1 pb-0.5 text-xs uppercase tracking-wide text-muted-foreground">
                  {t('debts.details.forecast.recorded')}
                </td>
              </tr>
            ) : null}
            {booked.map((row) => entry(row, 'debt-payment', ''))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

/** The Payments heading with, for a set-up debt that is not paid off, the
 *  future-payments toggle beside it and the note of which plan they follow
 *  under it: the projected rows join the top of the table */
function PaymentsSection({ payments, splits, canForecast, forecast, currency, lang }: {
  payments: DebtDetailsDto['payments']
  splits: boolean
  canForecast: boolean
  /** the Overview's forecast, already loading for its figures: opening the
   *  list fetches nothing more */
  forecast: Pick<ReturnType<typeof useDebtForecast>, 'data' | 'error' | 'isPending'>
  /** undefined until the currency list loads */
  currency: CurrencyDto | undefined
  lang: string
}) {
  const { t } = useTranslation()
  const headingId = useId()
  const [open, setOpen] = useState(false)
  const { data, error, isPending } = forecast
  // a view is the user opening the list, not each (background) load of it
  const toggle = () => {
    if (!open) {
      trackEvent(METRICS.DEBT_FORECAST_VIEW)
    }
    setOpen(!open)
  }
  // after a failed refetch the error shows, not the rows of an earlier answer
  const shown = open && canForecast && data && !error ? data : null
  const booked = payments.map((p) => ({ key: p.transactionId, date: p.date, payment: p.amount, interest: p.interest, principal: p.principal, balance: p.balance }))
  return (
    <section aria-labelledby={headingId}>
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h3 id={headingId} className="text-sm uppercase tracking-wide text-muted-foreground">
          {t('debts.details.payments')}
          {currency ? (
            <>
              {' '}
              <span className="normal-case">· {currencyLabel(currency.symbol, currency.code)}</span>
            </>
          ) : null}
        </h3>
        {canForecast ? (
          <button type="button" className="text-sm text-econumo-link hover:underline" aria-expanded={open} onClick={toggle}>
            {open ? t('debts.details.forecast.hide') : t('debts.details.forecast.show')}
          </button>
        ) : null}
      </div>
      {open && canForecast ? (
        isPending ? (
          <div className="flex justify-center py-3">
            <CoinLoader />
          </div>
        ) : error ? (
          <p role="alert" className="mb-2 text-sm text-destructive">
            {apiErrorMessage(error)}
          </p>
        ) : shown ? (
          <p className="mb-2 text-xs text-muted-foreground">
            {shown.budgetName ? t('debts.details.forecast.with_plan', { budget: shown.budgetName }) : t('debts.details.forecast.regular_only')}
          </p>
        ) : null
      ) : null}
      {booked.length === 0 && !shown ? (
        <p className="text-sm text-muted-foreground">{t('debts.details.payments_empty')}</p>
      ) : (
        <PaymentsTable
          // a fresh opening starts folded again
          key={shown ? 'forecast' : 'booked'}
          booked={booked}
          projected={shown ? shown.items.map((p, i) => ({ key: `f${i}-${p.date}`, ...p })) : null}
          splits={splits}
          currency={currency}
          lang={lang}
          today={formatDate(new Date())}
        />
      )}
    </section>
  )
}

function ReviewContent({ details, lang, onFinishSetup }: { details: DebtDetailsDto; lang: string; onFinishSetup: () => void }) {
  const { t } = useTranslation()
  const money = useDebtMoney()
  const format = useMoneyFormat()
  const paymentsLeft = usePaymentsLeft()
  const { data: currencies } = useCurrencies()
  const loanHeadingId = useId()
  const { item, payments } = details
  const setUp = item.isSetUp === 1
  // the projection needs the terms, and a paid-off debt has nothing to come
  const canForecast = setUp && item.isPaidOff === 0
  // The debt's own figures ignore the budgets' plans; the forecast's follow
  // them (a planned extra pays the loan off sooner). Until it answers, or when
  // it cannot, the debt's own figures stand in. Offline a forecast loaded
  // earlier keeps standing; after a failed refetch it does not, since TanStack
  // keeps that answer and it may predate a plan change.
  const forecast = useDebtForecast(item.id, canForecast)
  const summary = canForecast && !forecast.isError ? forecast.data : undefined
  const left = summary ? summary.paymentsLeft : item.paymentsLeft
  // the last payment the plans lead to; the contract's date until the forecast answers
  const noFixed = isNoFixed(item.schedule)
  // with no fixed payments the date is the contract's return-by date, whatever the plans do
  const lastPayment = noFixed ? item.lastPaymentDate : summary?.payoffDate || item.lastPaymentDate
  const amount = (value: string) => money(value, item)
  const currency = currencies?.find((c) => c.id === item.currencyId)
  const schedule = noFixed ? t('debts.form.schedule.every.none') : t(`recurring.schedule.${item.schedule}`)

  // a debt not set up sends its figures empty: the top shows what was paid
  // instead, up to the caller's today (the list also holds future-dated ones)
  const today = formatDate(new Date())
  const paid = payments.filter((p) => p.date.slice(0, 10) <= today)
  const paidSoFar = paid.reduce((sum, p) => add(sum, p.amount), '0')
  const interestPaid = paid.reduce((sum, p) => add(sum, p.interest), '0')
  const principalPaid = paid.reduce((sum, p) => add(sum, p.principal), '0')
  const total = item.periodsPaid + left
  const progress = t('debts.review.progress', { paid: item.periodsPaid, total })
  // the bar counts payments; the caption adds the principal repaid of the
  // amount borrowed (a balance above it, from a statement, repaid nothing)
  const repaid = sub(item.amountBorrowed || '0', item.currentBalance || '0')
  const headline =
    item.isPaidOff === 1
      ? t('debts.list.paid_off')
      : noFixed
        ? lastPayment
          ? t('debts.review.left_return_by', { amount: amount(item.currentBalance), date: debtMonth(lastPayment, lang) })
          : t('debts.review.left', { amount: amount(item.currentBalance) })
        : paymentsLeft(left)
  const caption =
    item.isPaidOff === 0
      ? t('debts.review.progress_repaid', { paid: item.periodsPaid, total, repaid: amount(isNegative(repaid) ? '0' : repaid), borrowed: amount(item.amountBorrowed) })
      : progress

  return (
    <>
      <section data-testid="debt-review-top" className="flex flex-col gap-3 rounded-lg bg-econumo-card px-4 py-4">
        {setUp ? (
          <>
            <FitText as="p" data-testid="debt-review-payments-left" sizes={HEADLINE_SIZES} contentKey={headline} className="leading-tight">
              {headline}
            </FitText>
            {noFixed && item.isPaidOff === 0 && item.monthlyToFinish ? (
              <p data-testid="debt-review-monthly" className="text-sm text-muted-foreground">
                {t('debts.review.monthly_to_finish', { amount: amount(item.monthlyToFinish) })}
              </p>
            ) : null}
            {!noFixed && total > 0 ? (
              <div className="flex flex-col gap-1.5">
                {/* the track is the whole loan, the filled part what is paid */}
                <Progress value={(item.periodsPaid / total) * 100} aria-label={progress} className="h-2 bg-foreground/15" />
                <span className="text-xs text-muted-foreground">{caption}</span>
              </div>
            ) : null}
            {item.isPaidOff === 1 ? <p className="text-sm text-muted-foreground">{t('debts.review.owed_now', { amount: amount(item.currentBalance) })}</p> : null}
            {item.status === 'paid_off' && item.endedAt ? (
              <p data-testid="debt-review-ended" className="text-sm text-muted-foreground">
                {t('debts.review.paid_off_on', { date: debtDay(item.endedAt, lang) })}
              </p>
            ) : null}
          </>
        ) : (
          <>
            <div className="flex flex-col gap-0.5">
              <span className="text-sm text-muted-foreground">{t('debts.review.paid_so_far')}</span>
              <FitText as="span" nowrap sizes={HEADLINE_SIZES} contentKey={amount(paidSoFar)} className="leading-tight">
                {amount(paidSoFar)}
              </FitText>
            </div>
            <p className="text-sm text-muted-foreground">{t('debts.review.not_set_up')}</p>
            {item.canEdit === 1 && item.status === 'active' ? (
              <Button type="button" className="h-11" onClick={onFinishSetup}>
                {t('debts.terms.finish_setup')}
              </Button>
            ) : null}
          </>
        )}
      </section>

      <section aria-labelledby={loanHeadingId}>
        <SectionHeading id={loanHeadingId}>{t('debts.review.loan')}</SectionHeading>
        <dl className="divide-y divide-border rounded-lg bg-econumo-card px-4 py-1.5">
          {/* a paid-off debt's balance is the top card's "Owed now" */}
          {setUp && item.status === 'active' ? (
            <Figure
              label={t('debts.balance.econumo')}
              parts={noFixed || item.annualRate === '' ? [amount(item.currentBalance)] : [amount(item.currentBalance), ratePercent(format, item.annualRate)]}
            />
          ) : null}
          {setUp ? (
            <Figure label={t('debts.review.borrowed')} parts={[amount(item.amountBorrowed), debtDay(item.startDate, lang)]} />
          ) : null}
          {noFixed ? (
            <Figure label={t('debts.form.schedule.label')}>{schedule}</Figure>
          ) : (
            <Figure label={t('debts.form.payment.label')} parts={[amount(paymentInForce(details.rateChanges, today, item.payment)), schedule]} />
          )}
          {setUp ? (
            <>
              {noFixed ? null : <Figure label={t('debts.review.next_payment')}>{item.nextDueDate ? debtDay(item.nextDueDate, lang) : '—'}</Figure>}
              <Figure label={noFixed ? t('debts.form.return_by.label') : t('debts.review.last_payment')}>
                {lastPayment ? debtDay(lastPayment, lang) : '—'}
                {/* planned extras pay the loan off before the contract's last payment date */}
                {lastPayment && item.lastPaymentDate && lastPayment !== item.lastPaymentDate ? (
                  <span className="ml-1.5 text-xs text-muted-foreground">{t('debts.review.last_payment_contract', { date: debtDay(item.lastPaymentDate, lang) })}</span>
                ) : null}
              </Figure>
            </>
          ) : null}
          {/* a set-up debt's start is in Borrowed */}
          {setUp ? null : (
            <Figure label={t('debts.review.start_date')}>{item.startDate ? debtDay(item.startDate, lang) : t('debts.review.from_first_payment')}</Figure>
          )}
          {/* a set-up debt's amounts name its currency. Planned extra follows the
              plans: until the forecast answers there is no number to show. */}
          {setUp ? (
            <>
              {/* up to today, like the other figures; with no fixed payments there is no interest to split */}
              <Figure label={t('debts.review.paid_total')}>{amount(paidSoFar)}</Figure>
              {noFixed ? null : (
                <>
                  <Figure label={t('debts.review.interest_paid')}>{amount(interestPaid)}</Figure>
                  <Figure label={t('debts.review.principal_paid')}>{amount(principalPaid)}</Figure>
                  <Figure label={t('debts.review.paid_extra')}>{amount(item.extraPaid)}</Figure>
                </>
              )}
              {summary ? <Figure label={t('debts.review.planned_extra')}>{amount(summary.extraPlanned)}</Figure> : null}
            </>
          ) : (
            <Figure label={t('debts.form.currency.label')}>{currency ? fullCurrencyLabel(currency) : '—'}</Figure>
          )}
        </dl>
      </section>

      <PaymentsSection payments={payments} splits={setUp} canForecast={canForecast} forecast={forecast} currency={currency} lang={lang} />

    </>
  )
}

/** The review of one debt, opened with `useUiStore().openDebtDetails(id, tab?)`
 *  for every reader of its budget: a large dialog (full screen on a phone) with
 *  Overview, Balance (set-up debts only), and, for those who plan in the
 *  budget, Settings and Danger zone tabs */
export function DebtReviewScreen() {
  const debtId = useUiStore((s) => s.debtDetailsId)
  const tab = useUiStore((s) => s.debtDetailsTab)
  const close = useUiStore((s) => s.closeDebtDetails)

  if (!debtId) {
    return null
  }

  return <DebtReview key={debtId} debtId={debtId} initialTab={tab} onClose={close} />
}
