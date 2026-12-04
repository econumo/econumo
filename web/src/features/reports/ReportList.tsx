import type { ReactNode } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useTranslation } from 'react-i18next'
import type { CurrencyDto } from '@/api/dto/currency'
import type { Id } from '@/api/types'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useCurrencies } from '@/features/currencies/queries'
import { abs, add, div, isNegative, isZero, mul, sub } from '@/lib/decimal'
import { useUiStore } from '@/app/uiStore'
import { isFeedbackEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { moneyFormat } from '@/lib/money'
import { cashFlow, netWorthInsight, netWorthSeries } from './reportMath'
import { useFlowReport, useNetWorthReport, useReportBudgets } from './queries'
import { REPORT_QUESTION, defaultParams } from './reportTabs'
import type { ReportKind } from './reportTabs'

import { ReportSparkline } from './ReportSparkline'
import { rowDisplayName } from './reportRows'
import { flowQueryArgs, lastReportingMonth } from './reportPeriod'
import type { BudgetMetaDto } from '@/api/dto/budget'

const MINE = 'mine'

function useMoney(currencyId: Id | undefined) {
  const { data: currencies } = useCurrencies()
  const currency: CurrencyDto | undefined = currencies?.find((c) => c.id === currencyId)
  // headline figures are whole units: cents add nothing to "how much this year"
  return (amount: string) =>
    moneyFormat(amount, { symbol: currency?.symbol ?? '', fractionDigits: 0 }, { showCurrency: !!currency })
}

function Card({ question, onClick, children }: { question: string; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex flex-col gap-1.5 rounded-xl bg-econumo-card p-4 text-left transition-colors hover:bg-econumo-hover"
    >
      <span className="text-[15px] leading-snug">{question}</span>
      {children}
    </button>
  )
}

interface FigureProps {
  isPending: boolean
  offline: boolean
  isError: boolean
  empty: boolean
  amount?: string
  caption?: string
  series?: string[]
  seriesClass?: string
  note?: ReactNode
}

function Figure({ isPending, offline, isError, empty, amount, caption, series, seriesClass = '', note }: FigureProps) {
  const { t } = useTranslation()
  if (offline) {
    return <OfflineUnavailable compact />
  }
  if (isPending) {
    return <div className="mt-1 h-[4.5rem] animate-pulse rounded-md bg-econumo-hover" />
  }
  if (isError) {
    return <span className="text-sm text-muted-foreground">{t('common.app.error')}</span>
  }
  if (empty) {
    return <span className="text-sm text-muted-foreground">{t('reports.insight.empty')}</span>
  }
  return (
    <>
      <span className="flex items-baseline gap-2">
        <span className="text-2xl tabular-nums">{amount}</span>
        <span className="text-sm text-muted-foreground">{caption}</span>
      </span>
      {series ? <ReportSparkline values={series} className={seriesClass} /> : null}
      {note ? <span className="text-sm text-muted-foreground">{note}</span> : null}
    </>
  )
}

const sum = (xs: string[]) => xs.reduce((acc, x) => add(acc, x), '0')

function SpendingCard({ budgetId, year, ready, onChoose }: { budgetId: Id | null; year: number; ready: boolean; onChoose: () => void }) {
  const { t } = useTranslation()
  const report = useFlowReport({ budgetId, from: `${year}-01-01`, step: 'month', compareYear: String(year - 1), enabled: ready })
  const unavailable = useUnavailableOffline(report)
  const money = useMoney(report.data?.currencyId)
  const data = report.isPlaceholderData ? undefined : report.data?.spending
  const side = data?.expense
  const top = side?.rows[0]
  return (
    <Card question={t(REPORT_QUESTION.spending)} onClick={onChoose}>
      <Figure
        isPending={report.isPending || report.isPlaceholderData}
        offline={unavailable}
        isError={report.isError && !report.data}
        empty={!side || !top || isZero(side.summary.total)}
        amount={money(side?.summary.total ?? '0')}
        caption={t('reports.list.spent_caption', { year: data?.to.slice(0, 4) ?? year })}
        series={side?.summary.buckets.map((b) => b.total)}
        seriesClass="text-orange-500 dark:text-orange-400"
        note={top && t('reports.insight.spending_top', { name: rowDisplayName(top, t), share: Math.round(top.share), amount: money(top.total) })}
      />
    </Card>
  )
}

function CashFlowCard({ budgetId, budget, year, ready, onChoose }: { budgetId: Id | null; budget?: BudgetMetaDto; year: number; ready: boolean; onChoose: () => void }) {
  const { t } = useTranslation()
  // the request the report makes when the card opens it, so both quote the same months
  const report = useFlowReport({ ...flowQueryArgs({ ...defaultParams(budgetId), period: 'thisYear', step: 'month' }, new Date(), budget), enabled: ready })
  const unavailable = useUnavailableOffline(report)
  const money = useMoney(report.data?.currencyId)
  const months = report.data ? cashFlow(report.data) : []
  const income = sum(months.map((m) => m.income))
  const saved = sum(months.map((m) => m.saved))
  // transfers or savings movement alone are activity too, as the report shows them
  const moved = months.some((m) => !isZero(m.transfersIn) || !isZero(m.transfersOut)) || (report.data?.savings ?? []).some((r) => r.amounts.some((a) => !isZero(a)))
  const empty = isZero(income) && isZero(sum(months.map((m) => m.spent))) && !moved
  const overspent = isNegative(saved)
  const rate = isZero(income) ? null : Math.round(Number(div(mul(saved, 100), income)))
  return (
    <Card question={t(REPORT_QUESTION.cashflow)} onClick={onChoose}>
      <Figure
        isPending={report.isPending && !unavailable}
        offline={unavailable}
        isError={report.isError && !report.data}
        empty={empty}
        amount={money(abs(saved))}
        caption={t(overspent ? 'reports.list.overspent_caption' : 'reports.list.saved_caption', { year })}
        series={months.map((m) => m.saved)}
        seriesClass="text-income"
        note={!overspent && rate !== null ? t('reports.list.saved_rate', { rate }) : null}
      />
    </Card>
  )
}

const NETWORTH_NOTE: Record<string, string> = {
  'reports.insight.networth_up': 'reports.list.networth_up',
  'reports.insight.networth_down': 'reports.list.networth_down',
  'reports.insight.networth_flat': 'reports.list.networth_flat',
}

function NetWorthCard({ budgetId, year, onChoose }: { budgetId: Id | null; year: number; onChoose: () => void }) {
  const { t } = useTranslation()
  // balances are month-end: last December's closing balance is where this year started
  const report = useNetWorthReport({ budgetId, from: `${year - 1}-12-01` })
  // offline with nothing cached for this scope: never the previous scope's figures
  const unavailable = useUnavailableOffline(report)
  const money = useMoney(report.data?.currencyId)
  const total = report.data ? netWorthSeries(report.data, (a) => ({ id: a.id, name: a.name })).total : []
  const insight = netWorthInsight(total)
  const noteKey = NETWORTH_NOTE[insight.key]
  const change = total.length >= 2 ? sub(total[total.length - 1], total[0]) : '0'
  return (
    <Card question={t(REPORT_QUESTION.networth)} onClick={onChoose}>
      <Figure
        isPending={report.isPending && !unavailable}
        offline={unavailable}
        isError={report.isError && !report.data}
        empty={(report.data?.accounts.length ?? 0) === 0}
        amount={money(total[total.length - 1] ?? '0')}
        caption={t('reports.list.networth_caption')}
        series={total}
        seriesClass="text-primary"
        note={noteKey ? (
          <span className={isZero(change) ? '' : isNegative(change) ? 'text-expense' : 'text-income'}>
            {t(noteKey, { amount: money(abs(change)) })}
          </span>
        ) : null}
      />
    </Card>
  )
}

export function ReportList({ budgetId, onScope, onChoose }: {
  budgetId: Id | null
  onScope: (budgetId: Id | null) => void
  onChoose: (kind: Exclude<ReportKind, 'list'>) => void
}) {
  const { t } = useTranslation()
  const openFeedback = useUiStore((s) => s.openFeedback)
  const budgetsQuery = useReportBudgets()
  const budgets = budgetsQuery.data
  const year = new Date().getFullYear()
  // until the list lands a stored budget is trusted; the page repairs one that is gone
  const known = budgetId === null || !budgets || budgets.some((b) => b.id === budgetId)
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm text-muted-foreground">{t('reports.list.choose')}</span>
        {(budgets ?? []).length > 0 ? (
        <Select value={known && budgetId ? budgetId : MINE} onValueChange={(v) => onScope(v === MINE ? null : v)}>
          <SelectTrigger aria-label={t('reports.list.scope')} className="w-auto max-w-64 min-w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent align="end">
            <SelectItem value={MINE}>{t('reports.list.scope_mine')}</SelectItem>
            {(budgets ?? []).map((b) => (
              <SelectItem key={b.id} value={b.id}>{b.name}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        ) : null}
      </div>
      <div className="grid gap-3 md:grid-cols-2">
        <SpendingCard budgetId={known ? budgetId : null} ready={!budgetId || !!budgets || budgetsQuery.isError} year={Number(lastReportingMonth(new Date(), budgets?.find((b) => b.id === budgetId)).slice(0, 4))} onChoose={() => onChoose('spending')} />
        <CashFlowCard budgetId={known ? budgetId : null} budget={budgets?.find((b) => b.id === budgetId)} ready={!budgetId || !!budgets || budgetsQuery.isError} year={Number(lastReportingMonth(new Date(), budgets?.find((b) => b.id === budgetId)).slice(0, 4))} onChoose={() => onChoose('cashflow')} />
        <NetWorthCard budgetId={known ? budgetId : null} year={year} onChoose={() => onChoose('networth')} />
        {isFeedbackEnabled() ? (
          <Card
            question={t('reports.list.suggest_q')}
            onClick={() => {
              trackEvent(METRICS.REPORTS_SUGGEST)
              openFeedback('feature_request', 'reports')
            }}
          >
            <span className="text-sm text-muted-foreground">{t('reports.list.suggest_note')}</span>
          </Card>
        ) : null}
      </div>
    </div>
  )
}
