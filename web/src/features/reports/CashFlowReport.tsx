import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { Bar, CartesianGrid, ComposedChart, Line, ReferenceLine, XAxis, YAxis } from 'recharts'
import { ChartContainer, ChartTooltip } from '@/components/ui/chart'
import type { ChartConfig } from '@/components/ui/chart'
import { calendarMonth } from './reportPeriod'
import { useIsMobile } from '@/hooks/useIsMobile'
import { abs, add, cmp, div, isNegative, isZero, mul, sub } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cashFlow, rollUp } from './reportMath'
import type { Bucket } from './reportMath'
import { ReportFilters, ScopePicker, Segmented } from './ReportFilters'
import { flowQueryArgs, lastMonthOf } from './reportPeriod'
import type { MonthRange } from './reportPeriod'
import { usePeriodLabels } from './usePeriodLabels'
import { useFlowReport } from './queries'
import { compactNumber, signedMoney, useMoney } from './reportFormat'
import { TooltipBox } from './ReportTooltip'
import type { TooltipEntry } from './ReportTooltip'
import { SankeyFlow } from './SankeyFlow'
import { ReportUpdatedAt } from './ReportUpdatedAt'
import { useReportTabs } from './reportTabs'
import type { ReportParams, ReportTab } from './reportTabs'

const TABLE_ROWS = 12
const INCOME = 'var(--income)'
const SPENDING = 'var(--chart-2)'
const SAVED_LINE = 'var(--foreground)'

const sum = (xs: string[]) => xs.reduce((acc, x) => add(acc, x), '0')
const savedClass = (v: string) => (isZero(v) ? 'text-muted-foreground' : isNegative(v) ? 'text-expense' : 'text-income')

interface CashFlowBucket {
  bucket: Bucket
  income: string
  spent: string
  saved: string
  transfersIn: string
  transfersOut: string
  running: boolean
}

export function CashFlowReport({ tab }: { tab: ReportTab }) {
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const isPhone = useIsMobile()
  const p = tab.params
  const setParams = (patch: Partial<ReportParams>) => useReportTabs.getState().setParams(tab.id, patch)
  const today = new Date()
  // Cash flow has no Compare mode: a tab carrying one still reads its period
  const report = useFlowReport(flowQueryArgs({ ...p, mode: 'overTime' }, today))
  // offline, a period or scope with nothing cached: never the previous report's figures
  const unavailable = useUnavailableOffline(report)
  const money = useMoney(report.data?.currencyId)
  const compact = useMemo(() => compactNumber(i18n.language), [i18n.language])
  const [showAll, setShowAll] = useState(false)
  const flowView = !isPhone && p.view === 'flow'

  const controls = (
    <div className="flex flex-col gap-1">
      <ReportFilters tab={tab} showScope={false} showGroupBy={flowView} showStep={!flowView}>
        {isPhone ? null : (
          <Segmented
            label={t('reports.cashflow.view')}
            value={p.view}
            options={[
              { value: 'bars', label: t('reports.cashflow.view_bars') },
              { value: 'flow', label: t('reports.cashflow.view_flow') },
            ]}
            onChange={(view) => {
              setParams({ view })
              trackEvent(METRICS.REPORTS_CASHFLOW_VIEW, { view })
            }}
          />
        )}
      </ReportFilters>
      <ReportUpdatedAt query={report} />
    </div>
  )
  const scope = <ScopePicker tab={tab} />

  if (unavailable || report.isPending || (report.isError && !report.data)) {
    return (
      <div className="flex flex-col gap-4">
        <div className="flex justify-end">{scope}</div>
        {controls}
        {unavailable ? (
          <OfflineUnavailable />
        ) : report.isPending ? (
          <div className="h-72 animate-pulse rounded-xl bg-econumo-hover" />
        ) : (
          <p className="text-sm text-muted-foreground">{t('common.app.error')}</p>
        )}
      </div>
    )
  }

  const data = report.data
  const months = data.months
  const flow = cashFlow(data)
  const income = sum(flow.map((m) => m.income))
  const spent = sum(flow.map((m) => m.spent))
  const saved = sub(income, spent)
  // transfers across the boundary and savings activity count as activity too
  const moved = flow.some((m) => !isZero(m.transfersIn) || !isZero(m.transfersOut)) || data.savings.some((r) => r.amounts.some((a) => !isZero(a)))
  if (months.length === 0 || (isZero(income) && isZero(spent) && !moved)) {
    return (
      <div className="flex flex-col gap-4">
        <div className="flex justify-end">{scope}</div>
        {controls}
        <p className="py-6 text-sm text-muted-foreground">{t('reports.insight.empty')}</p>
      </div>
    )
  }

  const dim = report.isPlaceholderData ? 'opacity-60 transition-opacity' : ''
  const cur = calendarMonth(today)
  const roll = (pick: (m: (typeof flow)[number]) => string) => rollUp(months, flow.map(pick), p.step, today)
  const incomeB = roll((m) => m.income)
  const spentB = roll((m) => m.spent)
  const inB = roll((m) => m.transfersIn)
  const outB = roll((m) => m.transfersOut)
  const buckets: CashFlowBucket[] = incomeB.map((b, i) => ({
    bucket: b,
    income: b.total,
    spent: spentB[i].total,
    saved: sub(b.total, spentB[i].total),
    transfersIn: inB[i].total,
    transfersOut: outB[i].total,
    running: b.first <= cur && lastMonthOf(b) >= cur,
  }))
  const running = buckets.find((b) => b.running) ?? null
  // a quarter or year the window cuts is named by the months it covers, never as a whole one
  const clipped = (b: Bucket) => p.step !== 'month' && (b.first !== b.start || (b.last < cur && b.months < (p.step === 'quarter' ? 3 : 12)))
  const bucketLabel = (b: Bucket) => (clipped(b) ? labels.range([b.first, lastMonthOf(b)]) : labels.bucket(b.start, p.step))
  const bucketName = (b: CashFlowBucket) => `${bucketLabel(b.bucket)}${b.running ? '*' : ''}`
  const showTransfers = buckets.some((b) => !isZero(b.transfersIn) || !isZero(b.transfersOut))

  const windowRange: MonthRange = [months[0], months[months.length - 1]]
  const overspent = isNegative(saved)
  // no income (or refunds outweighing it), no share of it to quote
  const rate = overspent || cmp(income, 0) <= 0 ? null : Math.round(Number(div(mul(saved, 100), income)))
  // savings activity alone is not a transfer across the scope
  const transfersOnly = isZero(income) && isZero(spent) && flow.some((m) => !isZero(m.transfersIn) || !isZero(m.transfersOut))

  const chartData = buckets.map((b) => {
    const range = labels.range([b.bucket.first, lastMonthOf(b.bucket)])
    return {
      label: bucketName(b),
      title: b.running ? t('reports.cashflow.so_far', { period: range }) : range,
      income: Number(b.income),
      spentBar: -Number(b.spent),
      savedLine: Number(b.saved),
      incomeExact: b.income,
      spent: b.spent,
      saved: b.saved,
    }
  })
  const config: ChartConfig = {
    income: { label: t('reports.cashflow.income'), color: INCOME },
    spentBar: { label: t('reports.cashflow.spending'), color: SPENDING },
  }
  const newestFirst = [...buckets].reverse()
  const visible = showAll ? newestFirst : newestFirst.slice(0, TABLE_ROWS)
  const num = 'py-1.5 pl-2 text-right tabular-nums'
  const transferCol = `hidden ${num} text-muted-foreground sm:table-cell`

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-start justify-between gap-3">
        <section aria-label={t('reports.spending.headline')} className={`flex min-w-0 flex-col gap-0.5 ${dim}`}>
          <span className="text-sm text-muted-foreground">{labels.range(windowRange)}</span>
          <span className="flex flex-wrap items-baseline gap-x-2">
            <span className={`text-2xl tabular-nums sm:text-3xl ${overspent ? 'text-expense' : ''}`}>{money(abs(saved))}</span>
            <span className="text-sm text-muted-foreground">{t(overspent ? 'reports.cashflow.caption_overspent' : 'reports.cashflow.caption_saved')}</span>
            {rate !== null ? <span className="text-sm text-muted-foreground">· {t('reports.list.saved_rate', { rate })}</span> : null}
          </span>
          <span className="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
            {transfersOnly ? <span>{t('reports.cashflow.only_transfers')}</span> : null}
            {transfersOnly ? null : (
              <>
                <span>{t('reports.cashflow.income')} <span className="tabular-nums text-foreground">{money(income)}</span></span>
                <span>{t('reports.cashflow.spent')} <span className="tabular-nums text-foreground">{money(spent)}</span></span>
              </>
            )}
          </span>
        </section>
        {scope}
      </div>
      {controls}
      {flowView ? (
        <div className={dim}>
          <SankeyFlow report={data} budget={p.budgetId !== null} money={money} />
        </div>
      ) : (
        <figure aria-label={t('reports.cashflow.chart')} className={`flex flex-col gap-2 ${dim}`}>
          <ChartContainer config={config} className="aspect-auto h-60 w-full sm:h-72">
            <ComposedChart data={chartData} margin={{ top: 8, right: 4, left: 0, bottom: 0 }} stackOffset="sign" barCategoryGap="28%">
              <CartesianGrid vertical={false} strokeOpacity={0.5} />
              <XAxis dataKey="label" tickLine={false} axisLine={false} interval="preserveStartEnd" minTickGap={isPhone ? 24 : 12} />
              <YAxis width={44} tickLine={false} axisLine={false} tickFormatter={compact} />
              <ReferenceLine y={0} stroke="var(--muted-foreground)" strokeOpacity={0.6} />
              <ChartTooltip
                cursor={{ fillOpacity: 0.4 }}
                content={(props) => (
                  <TooltipBox
                    {...(props as { active?: boolean; payload?: readonly TooltipEntry[] })}
                    money={money}
                    series={[
                      { id: 'incomeExact', name: t('reports.cashflow.income'), color: INCOME },
                      { id: 'spent', name: t('reports.cashflow.spent'), color: SPENDING },
                    ]}
                    extra={(d) => [{ label: t('reports.cashflow.saved'), value: signedMoney(String(d.saved ?? '0'), money) }]}
                  />
                )}
              />
              <Bar dataKey="income" stackId="cf" fill={INCOME} fillOpacity={0.85} radius={[3, 3, 0, 0]} isAnimationActive={false} />
              <Bar dataKey="spentBar" stackId="cf" fill={SPENDING} fillOpacity={0.85} radius={[3, 3, 0, 0]} isAnimationActive={false} />
              <Line
                dataKey="savedLine"
                type="linear"
                stroke={SAVED_LINE}
                strokeWidth={1.5}
                strokeDasharray="5 4"
                dot={false}
                activeDot={{ r: 3.5, fill: SAVED_LINE, strokeWidth: 0 }}
                isAnimationActive={false}
              />
            </ComposedChart>
          </ChartContainer>
          <ul aria-label={t('reports.spending.legend')} className="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
            <li className="flex items-center gap-1.5">
              <span className="size-2.5 shrink-0 rounded-sm" style={{ background: INCOME }} />
              {t('reports.cashflow.income')}
            </li>
            <li className="flex items-center gap-1.5">
              <span className="size-2.5 shrink-0 rounded-sm" style={{ background: SPENDING }} />
              {t('reports.cashflow.spending')}
            </li>
            <li className="flex items-center gap-1.5">
              <span className="h-0 w-4 border-t-[1.5px] border-dashed border-foreground" />
              {t('reports.cashflow.net_saved')}
            </li>
          </ul>
        </figure>
      )}
      <div className={`flex flex-col gap-1 ${dim}`}>
        {flowView ? (
          // the diagram covers the whole period; the step only sets the table's rows
          <div className="pt-2">
            <Segmented
              label={t('reports.filters.step')}
              value={p.step}
              options={(['month', 'quarter', 'year'] as const).map((s) => ({ value: s, label: t(`reports.filters.step_${s}`) }))}
              onChange={(step) => {
                setParams({ step })
                trackEvent(METRICS.REPORTS_CHANGE_STEP, { step })
              }}
            />
          </div>
        ) : null}
        <table className="w-full table-fixed text-sm">
          <thead>
            <tr className="border-b text-xs text-muted-foreground">
              <th className="py-1.5 pr-2 text-left font-normal">{t('reports.cashflow.col_period')}</th>
              <th className="w-24 py-1.5 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.income')}</th>
              <th className="w-24 py-1.5 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.spent')}</th>
              <th className="w-24 py-1.5 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.saved')}</th>
              {showTransfers ? (
                <>
                  <th className="hidden w-28 py-1.5 pl-2 text-right font-normal sm:table-cell">{t('reports.cashflow.transfers_in')}</th>
                  <th className="hidden w-28 py-1.5 pl-2 text-right font-normal sm:table-cell">{t('reports.cashflow.transfers_out')}</th>
                </>
              ) : null}
            </tr>
          </thead>
          <tbody>
            {visible.map((b) => (
              <tr key={b.bucket.start} className="border-b border-border/60">
                <td className="truncate py-1.5 pr-2">{bucketName(b)}</td>
                <td className={num}>{money(b.income)}</td>
                <td className={num}>{money(b.spent)}</td>
                <td className={`${num} ${savedClass(b.saved)}`}>{signedMoney(b.saved, money)}</td>
                {showTransfers ? (
                  <>
                    <td className={transferCol}>{money(b.transfersIn)}</td>
                    <td className={transferCol}>{money(b.transfersOut)}</td>
                  </>
                ) : null}
              </tr>
            ))}
          </tbody>
        </table>
        {buckets.length > TABLE_ROWS ? (
          <button type="button" className="self-start px-1 py-1 text-sm text-muted-foreground hover:text-foreground" onClick={() => setShowAll((v) => !v)}>
            {showAll ? t('reports.spending.show_less') : t('reports.spending.show_more', { count: buckets.length - TABLE_ROWS })}
          </button>
        ) : null}
      </div>
      <p className="text-xs text-muted-foreground">
        {running ? `${t('reports.cashflow.running_note', { period: bucketLabel(running.bucket) })} ` : null}
        {flowView ? t('reports.cashflow.flow_note') : null}
      </p>
    </div>
  )
}
