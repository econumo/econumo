import type { FlowParams } from '@/api/report'
import type { BudgetMetaDto } from '@/api/dto/budget'
import { currentPeriod } from '@/features/budgets/period'
import type { Id } from '@/api/types'
import { addMonths, monthDiff } from '@/features/budgets/planMath'
import type { Bucket, Step } from './reportMath'
import type { ReportParams } from './reportTabs'

type BudgetDates = Pick<BudgetMetaDto, 'endedAt' | 'periodStartDay'>

export function lastReportingMonth(today: Date, budget?: BudgetDates) {
  const current = currentPeriod(budget?.periodStartDay ?? 1, today)
  const end = budget?.endedAt?.slice(0, 10)
  return end && end < current ? end : current
}

export function compareYearsOf(p: ReportParams, today = new Date(), budget?: BudgetDates): [number, number] {
  const end = lastReportingMonth(today, budget)
  const last = p.period === 'custom' && p.to && p.to < end ? p.to : end
  const year = Number(last.slice(0, 4))
  return p.compare && p.compare[1] <= year ? p.compare : [year - 1, year]
}

// reports run on calendar months, whatever day a budget's months start on
export function calendarMonth(today: Date = new Date()): string {
  return `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-01`
}

export function periodFrom(p: ReportParams, today: Date = new Date()): string | undefined {
  const y = today.getFullYear()
  switch (p.period) {
    case 'thisYear':
      return `${y}-01-01`
    case 'last12':
      return addMonths(calendarMonth(today), -11)
    case 'last3y':
      return `${y - 2}-01-01`
    case 'all':
      return undefined
    case 'custom':
      return p.from
  }
}

export function flowQueryArgs(p: ReportParams, today = new Date(), budget?: BudgetDates): FlowParams {
  const groupBy = p.budgetId === null && p.groupBy !== 'category' ? p.groupBy : undefined
  const end = lastReportingMonth(today, budget)
  const last = p.period === 'custom' && p.to && p.to < end ? p.to : end
  const args: FlowParams = { budgetId: p.budgetId, groupBy, step: p.step }
  if (p.labelIds?.length) args.labelIds = [...p.labelIds].sort().join(',')
  if (p.mode === 'compare') {
    const [earlier, later] = compareYearsOf(p, today, budget)
    const firstMonth = p.period === 'custom' && p.from?.slice(0, 4) === last.slice(0, 4) ? p.from.slice(5) : '01-01'
    const lastMonth = later === Number(last.slice(0, 4)) || p.period === 'custom' ? last.slice(5) : '12-01'
    return { ...args, step: 'month', from: `${later}-${firstMonth}`, to: `${later}-${lastMonth}`, compareYear: String(earlier) }
  }
  const [y, m] = end.split('-').map(Number)
  if (p.autoStep) args.step = p.period === 'all' || p.period === 'custom' ? 'auto' : 'month'
  if (p.period === 'thisYear') args.compareYear = String(y - 1)
  args.from = periodFrom(p, new Date(y, m - 1, 1))
  if (p.period === 'custom' || budget?.endedAt || budget?.periodStartDay && budget.periodStartDay > 1) args.to = last
  return args
}

export interface NetWorthQueryArgs {
  budgetId: Id | null
  from?: string
  to?: string
}

// Balances are month-end, so a period's starting balance is the close of the
// month before it: "this year" starts from December's close, like the report
// list's card.
export function netWorthQueryArgs(p: ReportParams, today: Date = new Date()): NetWorthQueryArgs {
  const from = periodFrom(p, today)
  const args: NetWorthQueryArgs = { budgetId: p.budgetId, from: from ? addMonths(from, -1) : undefined }
  if (p.period === 'custom' && p.to) args.to = p.to
  return args
}

export type MonthRange = [string, string]

export function lastMonthOf(b: Bucket): string {
  return b.last
}

/** the months a preset or custom period covers; null for all time, which has no fixed start */
export function periodRange(p: ReportParams, today: Date = new Date()): MonthRange | null {
  const from = periodFrom(p, today)
  if (!from) return null
  return [from, p.period === 'custom' && p.to ? p.to : calendarMonth(today)]
}

/** the equal-length period just before `range` */
export function previousRange([from, to]: MonthRange): MonthRange {
  const n = monthDiff(from, to) + 1
  return [addMonths(from, -n), addMonths(from, -1)]
}

export function monthsInRange([from, to]: MonthRange): number {
  return monthDiff(from, to) + 1
}

const utc = (m: string) => new Date(Date.UTC(Number(m.slice(0, 4)), Number(m.slice(5, 7)) - 1, 15))

export interface PeriodLabels {
  /** "Oct 2026" */
  month: (m: string) => string
  /** "Jan" */
  monthShort: (month: number) => string
  /** a step bucket: "2026", "Q4 2026", "Oct 2026" */
  bucket: (start: string, step: Step) => string
  /** a month range: "2025", "Q3 2026", "Oct 2026", "Jan – Oct 2026", "Nov 2025 – Feb 2026" */
  range: (range: MonthRange) => string
  /** a range of months within one year, without the year: "Jan – Oct" */
  monthsOfYear: (from: number, to: number) => string
}

// Everything goes through Intl in the UI language, so word order and month
// names follow the language; only the quarter has no Intl form and comes from
// the catalogue.
export function periodLabels(lang: string, quarter: (q: number, year: string) => string): PeriodLabels {
  const monthYear = new Intl.DateTimeFormat(lang, { month: 'short', year: 'numeric', timeZone: 'UTC' })
  const monthOnly = new Intl.DateTimeFormat(lang, { month: 'short', timeZone: 'UTC' })
  const yearOnly = new Intl.DateTimeFormat(lang, { year: 'numeric', timeZone: 'UTC' })
  const quarterOf = (m: string) => Math.floor((Number(m.slice(5, 7)) - 1) / 3) + 1
  const bucket = (start: string, step: Step) => {
    if (step === 'year') return yearOnly.format(utc(start))
    if (step === 'quarter') return quarter(quarterOf(start), yearOnly.format(utc(start)))
    return monthYear.format(utc(start))
  }
  const range = ([from, to]: MonthRange) => {
    if (from === to) return monthYear.format(utc(from))
    const fm = Number(from.slice(5, 7))
    const tm = Number(to.slice(5, 7))
    if (from.slice(0, 4) === to.slice(0, 4)) {
      if (fm === 1 && tm === 12) return bucket(from, 'year')
      if ((fm - 1) % 3 === 0 && tm === fm + 2) return bucket(from, 'quarter')
    }
    return monthYear.formatRange(utc(from), utc(to))
  }
  const monthOf = (month: number) => utc(`2000-${String(month).padStart(2, '0')}-01`)
  return {
    month: (m) => monthYear.format(utc(m)),
    monthShort: (month) => monthOnly.format(monthOf(month)),
    bucket,
    range,
    monthsOfYear: (from, to) => (from === to ? monthOnly.format(monthOf(from)) : monthOnly.formatRange(monthOf(from), monthOf(to))),
  }
}
