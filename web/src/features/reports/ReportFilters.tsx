import type { KeyboardEvent, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { GroupBy } from '@/api/dto/report'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { addMonths } from '@/features/budgets/planMath'
import { calendarMonth, lastReportingMonth } from './reportPeriod'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { Step } from './reportMath'
import { periodFrom } from './reportPeriod'
import { useReportBudgets } from './queries'
import { useReportTabs } from './reportTabs'
import type { ReportParams, ReportTab } from './reportTabs'

const MINE = 'mine'
const PERIODS: ReportParams['period'][] = ['thisYear', 'last12', 'last3y', 'all', 'custom']
const STEPS: Step[] = ['month', 'quarter', 'year']
const GROUP_BYS: GroupBy[] = ['category', 'payee', 'tag']

export const PILL = 'h-8 w-auto gap-1 rounded-md border-0 bg-transparent px-2 text-sm max-md:text-sm max-md:px-1 shadow-none hover:bg-accent dark:bg-transparent'

export function Segmented<T extends string>({ label, value, options, onChange }: {
  label: string
  value: T
  options: { value: T; label: string }[]
  onChange: (value: T) => void
}) {
  const index = Math.max(0, options.findIndex((o) => o.value === value))
  // a radio group: one tab stop, arrows move the choice
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const delta = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (delta === 0) return
    e.preventDefault()
    const next = (index + delta + options.length) % options.length
    onChange(options[next].value)
    const buttons = e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')
    buttons[next]?.focus()
  }
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={onKeyDown} className="inline-flex shrink-0 gap-0.5 text-xs">
      {options.map((o, i) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          tabIndex={i === index ? 0 : -1}
          onClick={() => value !== o.value && onChange(o.value)}
          className={`rounded-md px-2 py-1 transition-colors ${value === o.value ? 'bg-primary/15 text-foreground' : 'text-muted-foreground hover:text-foreground'}`}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}

/** The scope as a quiet control, as Net worth shows it at the top right. */
export function ScopePicker({ tab, onChange }: { tab: ReportTab; onChange?: () => void }) {
  const { t } = useTranslation()
  const { data: budgets } = useReportBudgets()
  const p = tab.params
  if ((budgets ?? []).length === 0) return null
  const known = p.budgetId === null || !budgets || budgets.some((b) => b.id === p.budgetId)
  return (
    <Select
      value={known && p.budgetId ? p.budgetId : MINE}
      onValueChange={(v) => {
        const budgetId = v === MINE ? null : v
        onChange?.()
        // a selected row belongs to the scope it was picked in;
        // a custom range may fall outside the new scope's months (an ended budget)
        useReportTabs.getState().setParams(tab.id, { budgetId, selectedId: null, ...(p.period === 'custom' && { period: 'thisYear', from: undefined, to: undefined }) })
        trackEvent(METRICS.REPORTS_CHANGE_SCOPE, { scope: budgetId ? 'budget' : 'mine' })
      }}
    >
      <SelectTrigger
        aria-label={t('reports.list.scope')}
        className="h-7 w-auto max-w-56 gap-1 border-0 bg-transparent px-1.5 text-sm text-muted-foreground shadow-none hover:text-foreground dark:bg-transparent"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        <SelectItem value={MINE}>{t('reports.list.scope_mine')}</SelectItem>
        {(budgets ?? []).map((b) => (
          <SelectItem key={b.id} value={b.id}>{b.name}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

const toMonthInput = (m: string | undefined) => (m ? m.slice(0, 7) : '')
const fromMonthInput = (v: string) => (/^\d{4}-\d{2}$/.test(v) ? `${v}-01` : null)

/** Month, Quarter or Year: one control for every report, at the top right of what it steps. */
export function StepPicker({ tab, value = tab.params.step }: {
  tab: ReportTab
  /** the step on screen, when the report picked it itself (Spending's automatic step) */
  value?: Step
}) {
  const { t } = useTranslation()
  return (
    <Segmented
      label={t('reports.filters.step')}
      value={value}
      options={STEPS.map((s) => ({ value: s, label: t(`reports.filters.step_${s}`) }))}
      onChange={(step) => {
        // a chosen step is kept over the one a period would pick
        useReportTabs.getState().setParams(tab.id, { step, autoStep: false })
        trackEvent(METRICS.REPORTS_CHANGE_STEP, { step })
      }}
    />
  )
}

export function ReportFilters({ tab, showSide = false, showGroupBy = false, showPeriod = true, calendar = false, children }: {
  tab: ReportTab
  showSide?: boolean
  /** a Custom range in calendar months (balances), not the budget's own months */
  calendar?: boolean
  /** controls of the report's own, last in the row */
  children?: ReactNode
  showGroupBy?: boolean
  showPeriod?: boolean
}) {
  const { t } = useTranslation()
  const { data: budgets } = useReportBudgets()
  const setParams = (patch: Partial<ReportParams>) => useReportTabs.getState().setParams(tab.id, patch)
  const p = tab.params
  const thisMonth = calendar ? calendarMonth(new Date()) : lastReportingMonth(new Date(), budgets?.find((b) => b.id === p.budgetId))
  const customTo = p.to && p.to < thisMonth ? p.to : thisMonth

  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="-ml-2 flex items-center gap-1 overflow-x-auto [scrollbar-width:none] [&>*]:shrink-0 max-md:-ml-1">
        {showSide && <Select value={p.side} onValueChange={(value) => {
          const side = value as ReportParams['side']
          setParams({ side, selectedId: null })
          trackEvent(METRICS.REPORTS_CHANGE_SIDE, { side })
        }}>
          <SelectTrigger aria-label={t('reports.spending.side')} className={PILL}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="expense">{t('reports.spending.side_expense')}</SelectItem>
            <SelectItem value="income">{t('reports.spending.side_income')}</SelectItem>
          </SelectContent>
        </Select>}
        {showPeriod ? (
          <Select
            value={p.period}
            onValueChange={(v) => {
              const period = v as ReportParams['period']
              if (period === 'custom') {
                // the custom range opens on what was on screen
                setParams({ period, from: periodFrom(p, new Date(thisMonth + 'T12:00:00')) ?? addMonths(thisMonth, -35), to: undefined })
              } else {
                setParams({ period })
              }
              trackEvent(METRICS.REPORTS_CHANGE_PERIOD, { period })
            }}
          >
            <SelectTrigger aria-label={t('reports.filters.period')} className={PILL}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {PERIODS.map((period) => (
                <SelectItem key={period} value={period}>{t(`reports.filters.period_${period}`)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        {showGroupBy && p.budgetId === null ? (
          <Select
            value={p.groupBy}
            onValueChange={(v) => {
              setParams({ groupBy: v as GroupBy, selectedId: null })
              trackEvent(METRICS.REPORTS_CHANGE_GROUP_BY, { groupBy: v })
            }}
          >
            <SelectTrigger aria-label={t('reports.filters.group_by')} className={PILL}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {GROUP_BYS.map((g) => (
                <SelectItem key={g} value={g}>{t(`reports.filters.group_${g}`)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        {children}
      </div>
      {showPeriod && p.period === 'custom' ? (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <label className="flex items-center gap-1.5">
            <span className="text-muted-foreground">{t('reports.filters.from')}</span>
            <input
              type="month"
              className="h-8 rounded-full border bg-transparent px-3"
              value={toMonthInput(p.from)}
              max={toMonthInput(customTo)}
              onChange={(e) => {
                const from = fromMonthInput(e.target.value)
                if (from && from <= customTo) {
                  setParams({ from })
                  trackEvent(METRICS.REPORTS_CHANGE_PERIOD, { period: 'custom' })
                }
              }}
            />
          </label>
          <label className="flex items-center gap-1.5">
            <span className="text-muted-foreground">{t('reports.filters.to')}</span>
            <input
              type="month"
              className="h-8 rounded-full border bg-transparent px-3"
              value={toMonthInput(customTo)}
              min={toMonthInput(p.from)}
              max={toMonthInput(thisMonth)}
              onChange={(e) => {
                const to = fromMonthInput(e.target.value)
                if (to && (!p.from || to >= p.from) && to <= thisMonth) {
                  setParams({ to: to === thisMonth ? undefined : to })
                  trackEvent(METRICS.REPORTS_CHANGE_PERIOD, { period: 'custom' })
                }
              }}
            />
          </label>
        </div>
      ) : null}
    </div>
  )
}
