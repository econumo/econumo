import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChartBar, ChartColumn, ChevronDown, Columns3, List, X } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { localDate, periodWindow } from '@/features/budgets/period'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useFlowReport, useReportBudgets } from './queries'
import { ReportFilters, PILL, ScopePicker, StepPicker } from './ReportFilters'
import { ReportCard, ReportHeadline, ViewTabs } from './ReportLayout'
import { ReportTransactionsDialog } from './ReportTransactionsDialog'
import { ReportUpdatedAt } from './ReportUpdatedAt'
import { compareYearsOf, flowQueryArgs, lastReportingMonth } from './reportPeriod'
import { usePeriodLabels } from './usePeriodLabels'
import { seriesColors } from './reportColors'
import { findRow, spendingRowName, rowKey } from './reportRows'
import { useMoney } from './reportFormat'
import { useReportFit } from './useReportFit'
import { Breakdown, SpendingTrend } from './SpendingCharts'
import { Change } from './SpendingChange'
import { SpendingTable, SpendingPeriods } from './SpendingTable'
import { useReportTabs } from './reportTabs'
import type { SpendingBucketDto, SpendingRowDto } from '@/api/dto/report'
import type { ReportTab } from './reportTabs'
import type { DrillRow } from './reportRows'

const VIEWS = [
  { value: 'breakdown', icon: ChartBar, label: 'reports.spending.breakdown' },
  { value: 'trend', icon: ChartColumn, label: 'reports.spending.trend' },
  { value: 'compare', icon: Columns3, label: 'reports.spending.mode_compare' },
] as const

function bucketPeriod(bucket: SpendingBucketDto, earlierYear?: string): [string, string] {
  return earlierYear
    ? [earlierYear + bucket.first.slice(4), earlierYear + bucket.last.slice(4)]
    : [bucket.first, bucket.last]
}

export function SpendingReport({ tab }: { tab: ReportTab }) {
  const { t, i18n } = useTranslation()
  const viewerId = useReportTabs((s) => s.userId)
  const stored = tab.params
  const budgetsQuery = useReportBudgets()
  const budgets = budgetsQuery.data
  const budget = budgets?.find((b) => b.id === stored.budgetId)
  const today = new Date()
  const args = flowQueryArgs(stored, today, budget)
  // a budget's end month and start day shape the request, so a budget scope waits for the list
  const report = useFlowReport({ ...args, enabled: !stored.budgetId || !!budgets || budgetsQuery.isError })
  const applied = report.isPlaceholderData ? undefined : report.data?.labelIds
  useEffect(() => {
    if (!applied) return
    const visible = stored.labelIds.filter(id => applied.includes(id))
    if (visible.length !== stored.labelIds.length) useReportTabs.getState().setParams(tab.id, { labelIds: visible })
  }, [applied, stored.labelIds, tab.id])
  const unavailable = useUnavailableOffline(report)
  const data = report.isPlaceholderData ? undefined : report.data?.spending
  const p = { ...stored, step: data?.step ?? (args.step === 'auto' ? stored.step : args.step ?? stored.step) }
  const nameOf = (row: SpendingRowDto) => spendingRowName(row, t, budget, viewerId, report.data?.[p.side])
  const side = data?.[p.side]
  const found = findRow(side?.rows ?? [], p.selectedId)
  const selectedKey = found ? rowKey(found.row, found.parent) : null
  const view = p.mode === 'compare' ? 'compare' : found ? 'trend' : p.spendingView
  const summary = found?.row ?? side?.summary
  const money = useMoney(report.data?.currencyId)
  const whole = useMoney(report.data?.currencyId, { whole: true })
  // the Details amounts step down to whole, then short ones, when they do not fit
  const fit = useReportFit(report.data?.currencyId, `${report.dataUpdatedAt}|${p.budgetId}|${p.side}|${p.groupBy}|${p.selectedId}|${p.mode}|${p.step}`)
  const labels = usePeriodLabels()
  const topColors = seriesColors(side?.rows.slice(0, 5).map((row) => row.id) ?? [])
  const colors: Record<string, string> = {}
  for (const row of side?.rows ?? []) {
    const colorOf = (id: string) => topColors[id] ?? seriesColors([id])[id]
    colors[rowKey(row)] = colorOf(row.id)
    for (const child of row.children) colors[rowKey(child, row)] = colorOf(child.id)
  }
  const card = useRef<HTMLDivElement>(null)
  const setParams = useReportTabs.getState().setParams
  const drillTrigger = useRef<HTMLButtonElement>(null)
  const periodTrigger = useRef<HTMLButtonElement>(null)
  const returnFocus = useRef<HTMLButtonElement | null>(null)
  const [drill, setDrill] = useState<{ row: DrillRow; from: string; to: string; amount: string; through?: string } | null>(null)
  const select = (key: string) => {
    const next = key === selectedKey ? null : key
    setParams(tab.id, { selectedId: next })
    trackEvent(METRICS.REPORTS_SELECT_ROW, { selected: next !== null })
  }
  const openDrill = (from: string, to: string, amount: string, trigger = drillTrigger.current, through = data?.through) => {
    if (!found) return
    returnFocus.current = trigger
    setDrill({ row: { id: found.row.id, kind: found.row.kind, name: nameOf(found.row), side: p.side,
      parent: found.parent ? { id: found.parent.id, kind: found.parent.kind } : undefined }, from, to, amount, through })
    trackEvent(METRICS.REPORTS_DRILL_DOWN, { scope: p.budgetId ? 'budget' : 'mine', mode: p.mode })
  }

  const earlierYear = view === 'compare' && data?.comparable ? data.previousFrom.slice(0, 4) : undefined
  const openBucket = (index: number, earlier: boolean, trigger?: HTMLButtonElement | null) => {
    const bucket = found?.row.buckets[index]
    if (!bucket || (earlier && !earlierYear)) return
    const [from, to] = bucketPeriod(bucket, earlier ? earlierYear : undefined)
    openDrill(from, to, earlier ? bucket.previous : bucket.total, trigger, earlier ? data?.previousThrough : data?.through)
  }

  const partialBuckets = found?.row.buckets
    .map((bucket, index) => ({ bucket, index }))
    .filter(({ bucket }) => bucket.first !== data?.from || bucket.last !== data?.to) ?? []
  const [earlier, later] = compareYearsOf(p, today, budget)
  const endYear = Number(lastReportingMonth(today, budget).slice(0, 4))
  const yearMax = p.period === 'custom' && p.to ? Math.min(endYear, Number(p.to.slice(0, 4))) : endYear
  const years = [...new Set([...Array.from({ length: 20 }, (_, i) => yearMax - i), earlier, later])].sort((a, b) => b - a)
  const yearPicker = (isEarlier: boolean) => <Select value={String(isEarlier ? earlier : later)} onValueChange={(v) => {
    setParams(tab.id, { compare: isEarlier ? [Number(v), later] : [earlier, Number(v)] })
    trackEvent(METRICS.REPORTS_CHANGE_PERIOD, { period: 'compare' })
  }}>
    <SelectTrigger className={PILL} aria-label={t(isEarlier ? 'reports.spending.earlier_year' : 'reports.spending.later_year')}><SelectValue /></SelectTrigger>
    <SelectContent>{years.filter((y) => isEarlier ? y < later : y > earlier).map((y) => <SelectItem key={y} value={String(y)}>{y}</SelectItem>)}</SelectContent>
  </Select>
  const comparisonPeriod = data?.comparable && (data.previousThrough
    ? new Intl.DateTimeFormat(i18n.language, { day: 'numeric', month: 'short', year: 'numeric' }).formatRange(
      localDate(periodWindow(data.previousFrom, budget?.periodStartDay ?? 1).start), localDate(data.previousThrough))
    : labels.range([data.previousFrom, data.previousTo]))
  const selection = found && data && summary && <div className="mb-2 flex flex-wrap items-center gap-2">
    <button type="button" aria-label={t('reports.spending.show_all')} onClick={() => select(selectedKey!)} className="inline-flex items-center gap-1.5 rounded-md bg-primary/10 px-2 py-1 text-sm text-foreground">
      {found.parent && <span className="text-muted-foreground">{nameOf(found.parent)} /</span>}
      {nameOf(found.row)}<X className="size-3.5" />
    </button>
    <div role="group" aria-label={t('reports.spending.show_transactions')} className="inline-flex divide-x rounded-md bg-econumo-card">
      <button ref={drillTrigger} type="button" onClick={() => openDrill(data.from, data.to, summary.total)} className="flex items-center gap-1.5 rounded-l-md px-2 py-1 text-xs hover:bg-accent">
        <List className="size-3.5" />{t('reports.spending.show_transactions')}
      </button>
      {(partialBuckets.length > 0 || earlierYear) && <DropdownMenu>
        <DropdownMenuTrigger ref={periodTrigger} aria-label={t('reports.spending.transaction_period')} className="rounded-r-md px-2 hover:bg-accent">
          <ChevronDown className="size-3.5" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-max max-w-[calc(100vw-1rem)]" onCloseAutoFocus={(event) => {
          if (returnFocus.current === periodTrigger.current) event.preventDefault()
        }}>
          {earlierYear && <DropdownMenuItem onSelect={() => openDrill(data.previousFrom, data.previousTo, summary.previous, periodTrigger.current, data.previousThrough)}>
            {labels.range([data.previousFrom, data.previousTo])}
          </DropdownMenuItem>}
          {partialBuckets.flatMap(({ bucket, index }) => [undefined, ...(earlierYear ? [earlierYear] : [])].map((year) => (
            <DropdownMenuItem key={`${bucket.first}-${year ?? 'current'}`} onSelect={() => openBucket(index, !!year, periodTrigger.current)}>
              {labels.range(bucketPeriod(bucket, year))}
            </DropdownMenuItem>
          )))}
        </DropdownMenuContent>
      </DropdownMenu>}
    </div>
  </div>
  const scope = <ScopePicker tab={tab} />
  return <div className="flex min-w-0 flex-col gap-4">
    <ReportCard>
    <div ref={card} className="scroll-mt-3">{data && summary && side && side.rows.length > 0 ? <ReportHeadline
      label={t('reports.spending.headline')}
      scope={scope}
      top={selection}
      caption={t(p.side === 'expense' ? 'reports.spending.spent_in' : 'reports.spending.earned_in', { period: labels.range([data.from, data.to]) })}
      amount={[money(summary.total), whole(summary.total), fit.compact(summary.total)]}
      aside={<>{t('reports.spending.col_avg')} <span className="tabular-nums text-foreground">{money(summary.monthlyAvg)}</span></>}
      context={data.comparisonKind === 'inRangeYears' && data.laterFrom ? <>
        {t('reports.tabs.versus', { later: data.laterFrom.slice(0, 4), earlier: data.previousFrom.slice(0, 4) })}{' · '}
        <Change row={summary} side={p.side} money={money} headline />
      </> : comparisonPeriod ? <><Change row={summary} side={p.side} money={money} headline /> {t('reports.spending.vs', { period: comparisonPeriod })}</>
        : t('reports.spending.incomplete_history')}
    /> : <div className="flex justify-end">{scope}</div>}</div>
    <div className="flex flex-col gap-1">
      <ReportFilters tab={tab} showSide showGroupBy showPeriod={view !== 'compare'} />
      {!!p.budgetId && p.labelIds.length > 0 && <p className="text-xs text-muted-foreground">{t('reports.spending.label_plan_note')}</p>}
      <ReportUpdatedAt query={report} />
    </div>
    <div className="min-w-0">
      <div>
        <ViewTabs label={t('reports.spending.mode')} value={view} options={VIEWS.map((v) => ({ ...v, label: t(v.label) }))}
          onChange={(value) => {
            const mode = value === 'compare' ? 'compare' : 'overTime'
            setParams(tab.id, { mode, ...(value === 'compare' ? {} : { spendingView: value }), ...(value === 'breakdown' ? { selectedId: null } : {}) })
            if (mode !== p.mode) trackEvent(METRICS.REPORTS_SPENDING_MODE, { mode })
            trackEvent(METRICS.REPORTS_SPENDING_VIEW, { view: value })
          }} />
        {view !== 'breakdown' && <div className="mt-2 flex min-h-6 items-center justify-end gap-1 text-xs text-muted-foreground">
          {view === 'compare' ? <>{yearPicker(false)}{t('reports.spending.versus')}{yearPicker(true)}</> : <StepPicker tab={tab} value={p.step} />}
        </div>}
        {unavailable ? <OfflineUnavailable /> : report.isPending || report.isPlaceholderData ? <div className="my-3 h-52 animate-pulse rounded-lg bg-econumo-hover" />
          : !data || !side ? <p className="py-6 text-sm text-muted-foreground">{t('common.app.error')}</p>
          : !side.rows.length ? <p className="py-6 text-sm text-muted-foreground">{t('reports.insight.empty')}</p>
          : <div className="py-3">
            {view === 'breakdown' ? <Breakdown key={`${p.budgetId}|${p.groupBy}|${p.side}`} side={side} colors={colors} amount={whole} compact={fit.compact} nameOf={nameOf} direction={p.side} comparable={data.comparable} onSelect={select} />
              : <>
                <SpendingTrend data={data} side={side} found={found} colors={colors} params={p} money={money} nameOf={nameOf} onSelect={select} onDrillBucket={openBucket} />
              </>}
          </div>}
      </div>
    </div>
    </ReportCard>
    {data && side && !!side.rows.length && (found ? <SpendingPeriods row={found.row} params={p} name={nameOf(found.row)} fit={fit} onOpen={openBucket} />
      : <SpendingTable key={`${p.budgetId}|${p.side}|${p.groupBy}`} data={data} params={p} colors={colors} nameOf={nameOf} fit={fit} onSelect={(key) => {
      select(key)
      if (card.current && card.current.getBoundingClientRect().top < 0) card.current.scrollIntoView({ block: 'start' })
    }} />)}
    {drill && report.data && <ReportTransactionsDialog labelIds={p.labelIds} budgetId={p.budgetId} row={drill.row} through={drill.through} from={drill.from} to={drill.to}
      expected={{ amount: drill.amount, currencyId: report.data.currencyId }} onClose={() => setDrill(null)} onCloseAutoFocus={(event) => {
        if (!returnFocus.current?.isConnected) return
        event.preventDefault()
        returnFocus.current.focus()
        returnFocus.current = null
      }} />}
  </div>
}
