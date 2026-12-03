import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Bar, BarChart, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from 'recharts'
import type { SpendingRowDto, SpendingSideDto, SpendingDto } from '@/api/dto/report'
import { ChartContainer, ChartTooltip } from '@/components/ui/chart'
import { CHART_OTHER } from '@/components/ui/chartPalette'
import { METRICS, trackEvent } from '@/lib/metrics'
import { EntityIcon } from '@/components/EntityIcon'
import { compactNumber, percent } from './reportFormat'
import { OTHER_ID } from './reportColors'
import { rowDisplayName, rowKey } from './reportRows'
import type { Found } from './reportRows'
import { TooltipBox } from './ReportTooltip'
import type { TooltipEntry } from './ReportTooltip'
import type { ReportParams } from './reportTabs'
import { usePeriodLabels } from './usePeriodLabels'

export function SpendingIcon({ row, color }: { row: SpendingRowDto; color: string }) {
  const fallback = row.kind === 'tag' ? 'sell' : row.kind === 'payee' ? 'storefront' : row.kind.includes('envelope') ? 'mail' : 'category'
  return <span className="grid size-8 shrink-0 place-items-center rounded-lg" style={{ color: `color-mix(in srgb, ${color} 72%, var(--foreground))`, backgroundColor: `color-mix(in srgb, ${color} 12%, transparent)` }}>
    <EntityIcon name={row.icon || fallback} className="text-[18px]" />
  </span>
}

export function Breakdown({ side, colors, money, onSelect }: {
  side: SpendingSideDto
  colors: Record<string, string>
  money: (value: string) => string
  onSelect: (key: string) => void
}) {
  const { t, i18n } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const ranked = side.rows.filter((row) => Number(row.total) !== 0)
  const rows = expanded ? ranked : ranked.slice(0, 5)
  if (!rows.length) return <p className="py-5 text-sm text-muted-foreground">{t('reports.insight.empty')}</p>
  return <ol aria-label={t('reports.spending.breakdown')} className="grid gap-1">
    {rows.map((row) => {
      const key = rowKey(row)
      const name = rowDisplayName(row, t)
      return <li key={key}>
        <button type="button" onClick={() => onSelect(key)} className="group flex w-full items-center gap-3 rounded-lg px-1.5 py-2 text-left hover:bg-accent/60">
          <SpendingIcon row={row} color={colors[key]} />
          <span className="min-w-0 flex-1">
            <span className="mb-1.5 flex items-baseline justify-between gap-2 text-sm">
              <span className="truncate">{name}</span>
              <span className="flex shrink-0 items-baseline gap-2 tabular-nums">
                {money(row.total)}
                <span className="w-9 text-right text-xs text-muted-foreground">{percent(row.share, i18n.language)}</span>
              </span>
            </span>
            <ChartContainer aria-hidden config={{}} className="h-1.5 w-full overflow-hidden rounded-full bg-econumo-hover">
              <BarChart layout="vertical" data={[{ value: Math.abs(row.share) }]} margin={{ top: 0, bottom: 0, left: 0, right: 0 }} accessibilityLayer={false}>
                <XAxis type="number" domain={[0, 100]} hide />
                <YAxis type="category" hide />
                <Bar dataKey="value" fill={colors[key]} barSize={6} radius={3} isAnimationActive={false} />
              </BarChart>
            </ChartContainer>
          </span>
        </button>
      </li>
    })}
    {ranked.length > 5 && <li className="pl-1.5 pt-1">
      <button type="button" aria-expanded={expanded}
        className="rounded-md px-1 py-1 text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
        onClick={() => {
          setExpanded(!expanded)
          trackEvent(METRICS.REPORTS_SPENDING_EXPAND, { kind: 'breakdown', expanded: !expanded })
        }}>{expanded ? t('reports.spending.show_less') : t('reports.spending.show_more', { count: ranked.length - 5 })}</button>
    </li>}
  </ol>
}

interface ChartSeries {
  id: string
  name: string
  color: string
  row: SpendingRowDto
}

export function SpendingTrend({ data, side, found, colors, params, money, onSelect, onDrillBucket }: {
  data: SpendingDto
  side: SpendingSideDto
  found: Found | null
  colors: Record<string, string>
  params: ReportParams
  money: (value: string) => string
  onSelect: (key: string) => void
  onDrillBucket: (index: number, earlier: boolean) => void
}) {
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const compare = params.mode === 'compare'
  const current = found?.row ?? side.summary
  const key = found ? rowKey(found.row, found.parent) : ''
  const makeSeries = (row: SpendingRowDto, parent?: SpendingRowDto | null): ChartSeries => {
    const id = rowKey(row, parent)
    return { id, name: rowDisplayName(row, t), color: colors[id], row }
  }
  let series: ChartSeries[]
  if (compare) {
    series = [
      ...(data.comparable ? [{ id: 'earlier', name: data.previousFrom.slice(0, 4), color: CHART_OTHER, row: current }] : []),
      { id: 'later', name: data.from.slice(0, 4), color: colors[key] ?? 'var(--primary)', row: current },
    ]
  } else if (found) {
    series = [makeSeries(found.row, found.parent)]
  } else {
    series = side.rows.slice(0, 5).map((row) => makeSeries(row))
    if (side.rows.length > 5) series.push({ id: OTHER_ID, name: t('reports.spending.other'), color: CHART_OTHER, row: side.other })
  }
  const planned = !compare && params.budgetId && found && !found.parent && params.step === 'month' && current.buckets.some((b) => b.planned !== null)
  const projected = !compare && current.buckets.find((b) => b.projected !== null)
  // An early rent payment can make a monthly pace estimate dwarf every actual and plan.
  const outline = projected && params.step !== 'month'
  const points = current.buckets.map((b, i) => ({
    label: compare ? labels.monthShort(Number(b.first.slice(5, 7))) : labels.bucket(b.first, params.step) + (b.projected !== null ? '*' : ''),
    title: compare ? labels.monthShort(Number(b.first.slice(5, 7))) : labels.range([b.first, b.last]),
    projected: b.projected === null ? null : Number(b.projected),
    planned: b.planned === null ? null : Number(b.planned),
    actual: b.total,
    ...Object.fromEntries(series.map((s, j) => [`v${j}`, Number(s.id === 'earlier' ? b.previous : s.row.buckets[i].total)])),
  }))
  const chartSeries = series.map((s, j) => ({ ...s, id: `v${j}` }))
  const chooseBar = (id: string, index: number) => {
    if (!found) {
      if (!compare && id !== OTHER_ID) onSelect(id)
      return
    }
    onDrillBucket(index, id === 'earlier')
  }
  return <figure aria-label={t('reports.spending.chart')} className="space-y-2">
    <ChartContainer config={{}} className="aspect-auto h-48 w-full sm:h-60">
      <ComposedChart data={points} margin={{ top: 8, right: 8, left: 0, bottom: 0 }} stackOffset="sign" barCategoryGap="24%">
        <CartesianGrid vertical={false} strokeDasharray="3 4" />
        <XAxis dataKey="label" tickLine={false} axisLine={false} minTickGap={15} interval="preserveStartEnd" />
        <YAxis width={41} tickLine={false} axisLine={false} tickCount={4} tickFormatter={compactNumber(i18n.language)} />
        <ChartTooltip cursor={{ fill: 'var(--accent)', opacity: 0.4 }} content={(props) => (
          <TooltipBox {...(props as { active?: boolean; payload?: readonly TooltipEntry[] })} series={chartSeries} money={money} extra={(d) => [
            ...(!compare && series.length > 1 ? [{ label: t('reports.spending.total'), value: money(String(d.actual)) }] : []),
            ...(projected && d.projected != null ? [{ label: t('reports.spending.projected'), value: money(String(d.projected)) }] : []),
            ...(planned && d.planned != null ? [{ label: t('reports.spending.planned'), value: money(String(d.planned)) }] : []),
          ]} />
        )} />
        {outline && <XAxis xAxisId="outline" dataKey="label" hide />}
        {outline && <Bar xAxisId="outline" dataKey="projected" fill="transparent" stroke="var(--muted-foreground)" strokeDasharray="4 3" maxBarSize={86} isAnimationActive={false} />}
        {series.map((s, j) => <Bar key={s.id} dataKey={`v${j}`} stackId={compare ? undefined : 'flow'} fill={s.color}
          maxBarSize={86} className={found || !compare && s.id !== OTHER_ID ? 'cursor-pointer' : ''}
          onClick={(_, i) => chooseBar(s.id, i)} isAnimationActive={false} />)}
        {planned && <Line dataKey="planned" stroke="var(--foreground)" strokeWidth={2} strokeDasharray="5 4" dot={{ r: 1.5, fill: 'var(--foreground)', strokeWidth: 0 }} connectNulls={false} isAnimationActive={false} />}
      </ComposedChart>
    </ChartContainer>
    <ul aria-label={t('reports.spending.legend')} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
      {series.map((s) => <li key={s.id} className="flex items-center gap-1.5">
        <span className="size-2 rounded-full" style={{ backgroundColor: s.color }} />
        {compare || s.id === OTHER_ID ? s.name : <button type="button" className="py-1 hover:text-foreground" onClick={() => onSelect(s.id)}>{s.name}</button>}
      </li>)}
      {planned && <li className="flex items-center gap-1"><span className="w-4 border-t-2 border-dashed" />{t('reports.spending.planned')}</li>}
    </ul>
    {projected && <figcaption className="text-xs text-muted-foreground">{params.step === 'month'
      ? `* ${t('reports.spending.on_pace', { amount: money(projected.projected!), period: labels.bucket(projected.first, params.step) })}`
      : t('reports.spending.projected_note', { period: labels.bucket(projected.first, params.step) })}</figcaption>}
  </figure>
}
