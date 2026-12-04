import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { Bar, CartesianGrid, ComposedChart, Line, Rectangle, ReferenceLine, XAxis, YAxis } from 'recharts'
import { ChartColumn, Waypoints } from 'lucide-react'
import { ChartContainer, ChartTooltip } from '@/components/ui/chart'
import type { ChartConfig } from '@/components/ui/chart'
import { currentPeriod } from '@/features/budgets/period'
import { useIsMobile } from '@/hooks/useIsMobile'
import { abs, add, cmp, div, isNegative, isZero, mul, round, sub } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cashFlow, rollUp } from './reportMath'
import type { Bucket } from './reportMath'
import { ReportFilters, ScopePicker, StepPicker } from './ReportFilters'
import { AXIS_TICK, GRID } from './chartTheme'
import { DetailsHeading, ReportCard, ReportHeadline, ViewTabs } from './ReportLayout'
import { flowQueryArgs, lastMonthOf } from './reportPeriod'
import type { MonthRange } from './reportPeriod'
import { usePeriodLabels } from './usePeriodLabels'
import { useFlowReport, useReportBudgets } from './queries'
import { compactNumber, signedMoney, useMoney } from './reportFormat'
import { useReportFit } from './useReportFit'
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
  const viewerId = useReportTabs((s) => s.userId)
  const today = new Date()
  const budgetsQuery = useReportBudgets()
  const budget = budgetsQuery.data?.find((b) => b.id === p.budgetId)
  // Cash flow has no Compare mode: a tab carrying one still reads its period;
  // a budget's end month and start day shape the request, so a budget scope waits for the list
  const report = useFlowReport({
    ...flowQueryArgs({ ...p, mode: 'overTime' }, today, budget),
    enabled: !p.budgetId || !!budgetsQuery.data || budgetsQuery.isError,
  })
  // offline, a period or scope with nothing cached: never the previous report's figures
  const unavailable = useUnavailableOffline(report)
  const money = useMoney(report.data?.currencyId)
  const [showAll, setShowAll] = useState(false)
  // the table's amounts step down to whole, then short ones, when they do not fit
  const fit = useReportFit(report.data?.currencyId, `${report.dataUpdatedAt}|${p.budgetId}|${p.step}|${p.period}|${showAll}`)
  const compact = useMemo(() => compactNumber(i18n.language), [i18n.language])
  const flowView = !isPhone && p.view === 'flow'

  const controls = (
    <div className="flex flex-col gap-1">
      <ReportFilters tab={tab} showGroupBy={flowView} />
      <ReportUpdatedAt query={report} />
    </div>
  )
  const views = isPhone ? null : (
    <ViewTabs
      label={t('reports.cashflow.view')}
      value={p.view}
      options={[
        { value: 'bars', label: t('reports.cashflow.view_bars'), icon: ChartColumn },
        { value: 'flow', label: t('reports.cashflow.view_flow'), icon: Waypoints },
      ]}
      onChange={(view) => {
        setParams({ view })
        trackEvent(METRICS.REPORTS_CASHFLOW_VIEW, { view })
      }}
    />
  )
  const scope = <ScopePicker tab={tab} />

  if (unavailable || report.isPending || (report.isError && !report.data)) {
    return (
      <ReportCard>
        <div className="flex justify-end">{scope}</div>
        {controls}
        {views}
        {/* the step stays reachable, so an uncached step can be switched back to a cached one */}
        {flowView ? null : <div className="flex min-h-6 items-center justify-end"><StepPicker tab={tab} /></div>}
        {unavailable ? (
          <OfflineUnavailable />
        ) : report.isPending ? (
          <div className="h-72 animate-pulse rounded-xl bg-econumo-hover" />
        ) : (
          <p className="text-sm text-muted-foreground">{t('common.app.error')}</p>
        )}
      </ReportCard>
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
      <ReportCard>
        <div className="flex justify-end">{scope}</div>
        {controls}
        {views}
        <p className="py-6 text-sm text-muted-foreground">{t('reports.insight.empty')}</p>
      </ReportCard>
    )
  }

  const dim = report.isPlaceholderData ? 'opacity-60 transition-opacity' : ''
  // the open month is the budget's own (a start day after the 1st shifts it), as the request's window is
  const cur = currentPeriod(budget?.periodStartDay ?? 1, today)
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
  const running = buckets.some((b) => b.running)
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
      running: b.running,
    }
  })
  const config: ChartConfig = {
    income: { label: t('reports.cashflow.income'), color: INCOME },
    spentBar: { label: t('reports.cashflow.spending'), color: SPENDING },
  }
  const newestFirst = [...buckets].reverse()
  const visible = showAll ? newestFirst : newestFirst.slice(0, TABLE_ROWS)
  const num = 'py-2.5 pl-2 text-right whitespace-nowrap tabular-nums'
  const transferCol = `hidden ${num} text-muted-foreground sm:table-cell`

  return (
    <div className="flex flex-col gap-4">
      <ReportCard>
      <ReportHeadline
        label={t('reports.spending.headline')}
        className={dim}
        scope={scope}
        caption={labels.range(windowRange)}
        amount={[money(abs(saved)), fit.whole(abs(saved)), fit.compact(abs(saved))]}
        amountClass={overspent ? 'text-expense' : ''}
        aside={<>{t(overspent ? 'reports.cashflow.caption_overspent' : 'reports.cashflow.caption_saved')}{rate !== null ? ` · ${t('reports.list.saved_rate', { rate })}` : null}</>}
        context={transfersOnly ? t('reports.cashflow.only_transfers') : (
          <span className="flex flex-wrap gap-x-3">
            <span>{t('reports.cashflow.income')} <span className="tabular-nums text-foreground">{money(income)}</span></span>
            <span>{t('reports.cashflow.spent')} <span className="tabular-nums text-foreground">{money(spent)}</span></span>
          </span>
        )}
      />
      {controls}
      <div className="min-w-0">
      {views}
      {flowView ? (
        <div className={`flex flex-col gap-2 pt-3 ${dim}`}>
          <SankeyFlow report={data} budget={p.budgetId !== null} budgetMeta={budget} viewerId={viewerId} money={money} />
          <p className="text-xs text-muted-foreground">{t('reports.cashflow.flow_note')}</p>
        </div>
      ) : (
        <figure aria-label={t('reports.cashflow.chart')} className={`flex flex-col gap-2 ${views ? 'pt-2' : ''} ${dim}`}>
          <div className="flex min-h-6 items-center justify-end"><StepPicker tab={tab} /></div>
          <ChartContainer config={config} className="aspect-auto h-60 w-full sm:h-72">
            <ComposedChart data={chartData} margin={{ top: 8, right: 4, left: 0, bottom: 0 }} stackOffset="sign" barCategoryGap="28%">
              <CartesianGrid {...GRID} />
              <XAxis dataKey="label" tick={AXIS_TICK} tickLine={false} axisLine={false} interval="preserveStartEnd" minTickGap={isPhone ? 24 : 12} />
              <YAxis width={44} tick={AXIS_TICK} tickLine={false} axisLine={false} tickFormatter={compact} />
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
              {([['income', INCOME], ['spentBar', SPENDING]] as const).map(([key, color]) => (
                <Bar
                  key={key}
                  dataKey={key}
                  stackId="cf"
                  fill={color}
                  radius={[3, 3, 0, 0]}
                  // an unfinished period is drawn as Spending draws it: faded, with a dashed outline
                  shape={(props) => (
                    <Rectangle {...props} fillOpacity={props.payload.running ? 0.4 : 0.85} stroke={props.payload.running ? color : 'none'} strokeDasharray={props.payload.running ? '3 2' : undefined} />
                  )}
                  isAnimationActive={false}
                />
              ))}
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
          {/* plain keys: pills are what Spending's legend uses for chips that select */}
          <ul aria-label={t('reports.spending.legend')} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
            {([[INCOME, 'reports.cashflow.income'], [SPENDING, 'reports.cashflow.spending']] as const).map(([color, key]) => (
              <li key={key} className="flex items-center gap-1.5">
                <span className="size-2 rounded-full" style={{ backgroundColor: color }} />
                {t(key)}
              </li>
            ))}
            <li className="flex items-center gap-1">
              <span className="w-4 border-t-2 border-dashed border-foreground" />
              {t('reports.cashflow.net_saved')}
            </li>
          </ul>
          {running ? <figcaption className="text-xs text-muted-foreground">* {t('reports.spending.to_date')}</figcaption> : null}
        </figure>
      )}
      </div>
      </ReportCard>
      <section className={`flex min-w-0 flex-col gap-1 ${dim}`}>
        {/* the diagram covers the whole period; there the step only sets the table's rows */}
        <DetailsHeading aside={flowView ? <StepPicker tab={tab} /> : undefined}>{t('reports.spending.details')}</DetailsHeading>
        {flowView && running ? <p className="-mt-2 mb-1 text-xs text-muted-foreground">* {t('reports.spending.to_date')}</p> : null}
        <div ref={fit.ref} className={fit.fit === 2 ? 'overflow-x-auto' : ''}>
        <table aria-label={t('reports.spending.details')} className="w-full table-fixed text-sm">
          <thead>
            <tr className="border-b text-xs text-muted-foreground">
              <th className="pb-2 pl-1 text-left font-normal">{t('reports.cashflow.col_period')}</th>
              <th className="w-24 pb-2 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.income')}</th>
              <th className="w-24 pb-2 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.spent')}</th>
              <th className="w-24 pb-2 pl-2 text-right font-normal sm:w-28">{t('reports.cashflow.saved')}</th>
              {showTransfers ? (
                <>
                  <th className="hidden w-28 pb-2 pl-2 text-right font-normal sm:table-cell">{t('reports.cashflow.transfers_in')}</th>
                  <th className="hidden w-28 pb-2 pl-2 text-right font-normal sm:table-cell">{t('reports.cashflow.transfers_out')}</th>
                </>
              ) : null}
            </tr>
          </thead>
          <tbody>
            {visible.map((b) => (
              <tr key={b.bucket.start} className="border-b border-border/50">
                <td className="truncate py-2.5 pr-2 pl-1">{bucketName(b)}</td>
                <td data-fit className={num} {...fit.cell(b.income)} />
                <td data-fit className={num} {...fit.cell(b.spent)} />
                {/* whole amounts: saved is taken from the rounded figures, so the row adds up */}
                <td data-fit className={`${num} ${savedClass(b.saved)}`} {...fit.cell(fit.fit === 1 ? sub(round(b.income, 0), round(b.spent, 0)) : b.saved, true)} />
                {showTransfers ? (
                  <>
                    <td data-fit className={transferCol} {...fit.cell(b.transfersIn)} />
                    <td data-fit className={transferCol} {...fit.cell(b.transfersOut)} />
                  </>
                ) : null}
              </tr>
            ))}
          </tbody>
        </table>
        </div>
        {buckets.length > TABLE_ROWS ? (
          <button type="button" className="self-start px-1 py-1 text-sm text-muted-foreground hover:text-foreground" onClick={() => setShowAll((v) => !v)}>
            {showAll ? t('reports.spending.show_less') : t('reports.spending.show_more', { count: buckets.length - TABLE_ROWS })}
          </button>
        ) : null}
      </section>
    </div>
  )
}
