import type { ReactNode } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useTranslation } from 'react-i18next'
import { abs, add, div, isNegative, isZero, mul, sub } from '@/lib/decimal'
import { useUiStore } from '@/app/uiStore'
import { isFeedbackEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useReportMoney } from './reportFormat'
import { cashFlow, netWorthInsight, netWorthSeries } from './reportMath'
import { useFlowReport, useNetWorthReport } from './queries'
import { REPORT_QUESTION, defaultParams } from './reportTabs'
import type { ReportKind } from './reportTabs'

import { ReportSparkline } from './ReportSparkline'
import { rowDisplayName } from './reportRows'
import { flowQueryArgs } from './reportPeriod'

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

// The cards' headline figures are whole units: cents add nothing to "how much this year".
function SpendingCard({ year, onChoose }: { year: number; onChoose: () => void }) {
  const { t } = useTranslation()
  const report = useFlowReport({ from: `${year}-01-01`, step: 'month', compareYear: String(year - 1) })
  const unavailable = useUnavailableOffline(report)
  const { whole: money, format } = useReportMoney(report.data?.currencyId)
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
        note={top && t('reports.insight.spending_top', { name: rowDisplayName(top, t), share: format.percent(top.share, 'whole', { numberOnly: true }), amount: money(top.total) })}
      />
    </Card>
  )
}

function CashFlowCard({ year, onChoose }: { year: number; onChoose: () => void }) {
  const { t } = useTranslation()
  // the request the report makes when the card opens it, so both quote the same months
  const report = useFlowReport(flowQueryArgs({ ...defaultParams(), period: 'thisYear', step: 'month' }))
  const unavailable = useUnavailableOffline(report)
  const { whole: money, format } = useReportMoney(report.data?.currencyId)
  const months = report.data ? cashFlow(report.data) : []
  const income = sum(months.map((m) => m.income))
  const saved = sum(months.map((m) => m.saved))
  // transfers alone are activity too, as the report shows them
  const moved = months.some((m) => !isZero(m.transfersIn) || !isZero(m.transfersOut))
  const empty = isZero(income) && isZero(sum(months.map((m) => m.spent))) && !moved
  const overspent = isNegative(saved)
  const rate = isZero(income) ? null : format.percent(div(mul(saved, 100), income), 'whole', { numberOnly: true })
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

function NetWorthCard({ year, onChoose }: { year: number; onChoose: () => void }) {
  const { t } = useTranslation()
  // balances are month-end: last December's closing balance is where this year started
  const report = useNetWorthReport({ from: `${year - 1}-12-01` })
  const unavailable = useUnavailableOffline(report)
  const { whole: money } = useReportMoney(report.data?.currencyId)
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

export function ReportList({ onChoose }: { onChoose: (kind: Exclude<ReportKind, 'list'>) => void }) {
  const { t } = useTranslation()
  const openFeedback = useUiStore((s) => s.openFeedback)
  const year = new Date().getFullYear()
  return (
    <div className="flex flex-col gap-3">
      <span className="text-sm text-muted-foreground">{t('reports.list.choose')}</span>
      <div className="grid gap-3 md:grid-cols-2">
        <SpendingCard year={year} onChoose={() => onChoose('spending')} />
        <CashFlowCard year={year} onChoose={() => onChoose('cashflow')} />
        <NetWorthCard year={year} onChoose={() => onChoose('networth')} />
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
