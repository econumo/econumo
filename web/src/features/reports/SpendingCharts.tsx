import { ChevronDown } from 'lucide-react'
import { Change } from './SpendingChange'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Bar, Rectangle, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from 'recharts'
import type { SpendingRowDto, SpendingSideDto, SpendingDto } from '@/api/dto/report'
import { ChartContainer, ChartTooltip } from '@/components/ui/chart'
import { CHART_OTHER } from '@/components/ui/chartPalette'
import { METRICS, trackEvent } from '@/lib/metrics'
import { EntityIcon } from '@/components/EntityIcon'
import { compactNumber, percent } from './reportFormat'
import { OTHER_ID } from './reportColors'
import { rowKey, rowDisplayName } from './reportRows'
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

export function SpendingLabel({ row, name }: { row: SpendingRowDto; name: string }) {
  const { t } = useTranslation()
  const base = rowDisplayName(row, t)
  return <span className="inline-flex max-w-full items-baseline gap-1.5" title={name}>
    <span className="truncate">{base}</span>
    {base !== name && <span className="shrink-0 text-xs text-muted-foreground">{name.slice(base.length)}</span>}
  </span>
}

export function Breakdown({ side, colors, money, amount, nameOf, comparable, direction, onSelect }: {
  side: SpendingSideDto
  colors: Record<string, string>
  money: (value: string) => string
  nameOf: (row: SpendingRowDto) => string
  comparable: boolean
  amount: (value: string) => string
  direction: ReportParams['side']
  onSelect: (key: string) => void
}) {
  const { t, i18n } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const tail = side.rows.slice(5)
  const line = (row: SpendingRowDto, other = false) => {
    const key = rowKey(row)
    const color = other ? CHART_OTHER : colors[key]
    const name = other ? t('reports.spending.other') : nameOf(row)
    return <li key={key}>
      <button type="button" aria-expanded={other ? expanded : undefined}
        onClick={() => {
          if (!other) return onSelect(key)
          setExpanded(!expanded)
          trackEvent(METRICS.REPORTS_SPENDING_EXPAND, { kind: 'breakdown', expanded: !expanded })
        }}
        className="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left hover:bg-accent/60">
        {other ? <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted"><ChevronDown className={`size-4 ${expanded ? 'rotate-180' : ''}`} /></span>
          : <SpendingIcon row={row} color={color} />}
        <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)_6.75rem] items-baseline sm:grid-cols-[minmax(0,1fr)_9rem] gap-x-3 gap-y-1">
          <span className="truncate text-sm">{other ? name : <SpendingLabel row={row} name={name} />}</span>
          <span className="text-right text-sm tabular-nums">{amount(row.total)}</span>
          <span className="flex items-center gap-2 sm:pr-2">
            <span className="h-1.5 min-w-6 flex-1 overflow-hidden rounded-full bg-foreground/10 dark:bg-foreground/20">
              <span className="block h-full rounded-full" style={{ width: `${Math.min(100, Math.abs(row.share))}%`, backgroundColor: color }} />
            </span>
            <span className="w-8 shrink-0 text-right text-xs tabular-nums text-muted-foreground">{percent(row.share, i18n.language)}</span>
          </span>
          {comparable && <span className="text-right text-xs"><Change row={row} side={direction} money={money} /></span>}
        </span>
      </button>
    </li>
  }
  return <ol aria-label={t('reports.spending.breakdown')} className="space-y-0.5">
    {side.rows.slice(0, 5).map((row) => line(row))}
    {tail.length > 0 && line(side.other, true)}
    {expanded && tail.length > 0 && <li><ol className="ml-5 border-l pl-2">{tail.map((row) => line(row))}</ol></li>}
  </ol>
}

interface ChartSeries {
  id: string
  name: string
  color: string
  row: SpendingRowDto
}

export function SpendingTrend({ data, side, found, colors, params, money, nameOf, onSelect, onDrillBucket }: {
  nameOf: (row: SpendingRowDto) => string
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
    return { id, name: nameOf(row), color: colors[id], row }
  }
  let series: ChartSeries[]
  if (compare) {
    series = [
      ...(data.comparable ? [{ id: 'earlier', name: data.previousFrom.slice(0, 4), color: 'color-mix(in srgb, var(--chart-other) 68%, var(--foreground))', row: current }] : []),
      { id: 'later', name: data.from.slice(0, 4), color: colors[key] ?? (params.side === 'income' ? 'var(--income)' : 'var(--primary)'), row: current },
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
  const currentIncomplete = !!data.through || current.buckets.some((b) => b.projected != null)
  const partial = (last: string) => currentIncomplete && last === data.to
  const points = current.buckets.map((b, i) => ({
    label: compare ? labels.monthShort(Number(b.first.slice(5, 7))) + (partial(b.last) ? '*' : '') : labels.bucket(b.first, params.step) + (b.projected !== null ? '*' : ''),
    title: [compare && found && nameOf(found.row), labels.range([b.first, b.last]), partial(b.last) && t('reports.spending.to_date')].filter(Boolean).join(' · '),
    partial: partial(b.last),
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
      <ComposedChart data={points} margin={{ top: 8, right: 8, left: 0, bottom: 0 }} stackOffset="sign" barCategoryGap={compare ? '14%' : '22%'} barGap={2}>
        <CartesianGrid vertical={false} strokeDasharray="2 5" strokeOpacity={0.65} />
        <XAxis dataKey="label" tick={{ fill: 'var(--muted-foreground)' }} tickLine={false} axisLine={false} minTickGap={15} interval="preserveStartEnd" />
        <YAxis width={41} tick={{ fill: 'var(--muted-foreground)' }} tickLine={false} axisLine={false} tickCount={4} tickFormatter={compactNumber(i18n.language)} />
        <ChartTooltip cursor={{ fill: 'var(--accent)', opacity: 0.4 }} content={(props) => (
          <TooltipBox {...(props as { active?: boolean; payload?: readonly TooltipEntry[] })} series={chartSeries} money={money} extra={(d) => [
            ...(!compare && series.length > 1 ? [{ label: t('reports.spending.total'), value: money(String(d.actual)) }] : []),
            ...(projected && d.projected != null ? [{ label: t('reports.spending.projected'), value: money(String(d.projected)) }] : []),
            ...(planned && d.planned != null ? [{ label: t('reports.spending.planned'), value: money(String(d.planned)) }] : []),
          ]} />
        )} />
        {outline && <XAxis xAxisId="outline" dataKey="label" hide />}
        {outline && <Bar xAxisId="outline" dataKey="projected" fill="transparent" stroke="var(--muted-foreground)" strokeDasharray="4 3" maxBarSize={32} isAnimationActive={false} />}
        {series.map((s, j) => <Bar key={s.id} dataKey={`v${j}`} stackId={compare ? undefined : 'flow'} fill={s.color}
          maxBarSize={32} shape={(props) => {
            const mark = compare && props.payload.partial && (s.id === 'later' || !!data.previousThrough)
            return <Rectangle {...props} radius={compare || j === series.length - 1 ? [3, 3, 0, 0] : 0}
              fillOpacity={mark ? 0.4 : 1} stroke={mark ? s.color : 'none'} strokeDasharray={mark ? '3 2' : undefined} />
          }} className={found || !compare && s.id !== OTHER_ID ? 'cursor-pointer' : ''}
          onClick={(_, i) => chooseBar(s.id, i)} isAnimationActive={false} />)}
        {planned && <Line dataKey="planned" stroke="var(--foreground)" strokeWidth={2} strokeDasharray="5 4" dot={{ r: 1.5, fill: 'var(--foreground)', strokeWidth: 0 }} connectNulls={false} isAnimationActive={false} />}
      </ComposedChart>
    </ChartContainer>
    <ul aria-label={t('reports.spending.legend')} className="flex flex-wrap gap-1.5 text-xs">
      {series.map((s) => {
        const chip = <><span className="size-2 rounded-full" style={{ backgroundColor: s.color }} />{s.name}</>
        const style = 'inline-flex items-center gap-1.5 rounded-full bg-muted px-2.5 py-1'
        return <li key={s.id}>{compare || s.id === OTHER_ID ? <span className={style}>{chip}</span>
          : <button type="button" className={`${style} hover:bg-accent`} onClick={() => onSelect(s.id)}>{chip}</button>}</li>
      })}
      {planned && <li className="flex items-center gap-1"><span className="w-4 border-t-2 border-dashed" />{t('reports.spending.planned')}</li>}
    </ul>
    {compare && currentIncomplete && <figcaption className="text-xs text-muted-foreground">* {t('reports.spending.to_date')}</figcaption>}
    {projected && <figcaption className="text-xs text-muted-foreground">{params.step === 'month'
      ? `* ${t('reports.spending.on_pace', { amount: money(projected.projected!), period: labels.bucket(projected.first, params.step) })}`
      : t('reports.spending.projected_note', { period: labels.bucket(projected.first, params.step) })}</figcaption>}
  </figure>
}
