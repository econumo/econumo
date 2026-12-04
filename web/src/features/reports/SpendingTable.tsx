import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowDown, ArrowDownUp, ArrowUp, ChevronRight, Folder } from 'lucide-react'
import type { SpendingDto, SpendingRowDto } from '@/api/dto/report'
import { abs, cmp } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ReportSparkline } from './ReportSparkline'
import { SpendingIcon, SpendingLabel } from './SpendingCharts'
import { rowKey } from './reportRows'
import { Change } from './SpendingChange'
import { DetailsHeading } from './ReportLayout'
import { usePeriodLabels } from './usePeriodLabels'
import type { ReportParams } from './reportTabs'
import type { useReportFit } from './useReportFit'

type Money = (value: string) => string
type Fit = Pick<ReturnType<typeof useReportFit>, 'fit' | 'ref' | 'money' | 'exact'>

type SortKey = 'name' | 'previous' | 'total' | 'change' | 'monthlyAvg'

function sortAmount(row: SpendingRowDto, key: Exclude<SortKey, 'name'>) {
  if (key === 'change') return abs(row.change)
  if (key === 'total') return row.comparisonTotal ?? row.total
  return row[key]
}

export function SpendingTable({ data, params, colors, nameOf, fit, onSelect }: {
  data: SpendingDto
  params: ReportParams
  colors: Record<string, string>
  nameOf: (row: SpendingRowDto) => string
  fit: Fit
  onSelect: (key: string) => void
}) {
  const money: Money = fit.money
  // a shortened amount keeps the exact one on hover
  const exact = (v: string) => (fit.fit === 0 ? undefined : fit.exact(v))
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const [expanded, setExpanded] = useState(new Set<string>())
  const [sort, setSort] = useState<{ key: SortKey; asc: boolean } | null>(null)
  const { key: sortKey, asc } = sort ?? { key: data.comparable ? 'change' : 'total', asc: false }
  const sortHeader = (key: SortKey, label: string, style: string) => {
    const active = key === sortKey
    const Icon = active ? asc ? ArrowUp : ArrowDown : ArrowDownUp
    return <th className={style} aria-sort={active ? asc ? 'ascending' : 'descending' : undefined}>
      <button type="button" className="group inline-flex items-center gap-1 hover:text-foreground" onClick={() => {
        const nextAsc = active ? !asc : key === 'name'
        setSort({ key, asc: nextAsc })
        trackEvent(METRICS.REPORTS_SPENDING_SORT, { column: key, ascending: nextAsc })
      }}>{label}<Icon aria-hidden className={`size-3 shrink-0 ${active ? '' : 'opacity-0 group-hover:opacity-60 group-focus-visible:opacity-100'}`} /></button>
    </th>
  }
  const toggle = (key: string, kind: string) => {
    const next = new Set(expanded)
    if (next.has(key)) next.delete(key)
    else next.add(key)
    setExpanded(next)
    trackEvent(METRICS.REPORTS_SPENDING_EXPAND, { kind, expanded: next.has(key) })
  }
  const orderSiblings = (rows: SpendingRowDto[]) => [...rows].sort((a, b) => {
    const byName = nameOf(a).localeCompare(nameOf(b), i18n.language)
    const result = sortKey === 'name' ? byName : cmp(sortAmount(a, sortKey), sortAmount(b, sortKey))
    return (asc ? result : -result) || byName
  })
  const rows = orderSiblings(data[params.side].rows)
  const grouped = new Map<string, SpendingRowDto[]>()
  const hasFolders = !!params.budgetId && rows.some((r) => r.folderId)
  for (const row of rows) {
    const folder = row.folderId ?? ''
    if (!grouped.has(folder)) grouped.set(folder, [])
    grouped.get(folder)!.push(row)
  }
  const period = labels.range([data.laterFrom ?? data.from, data.laterTo ?? data.to])
  const cell = 'px-1 sm:px-2 py-2 text-right whitespace-nowrap'
  const line = (row: SpendingRowDto, parent?: SpendingRowDto) => {
    const key = rowKey(row, parent)
    const name = nameOf(row)
    const open = expanded.has(key)
    const color = colors[key]
    return <Fragment key={key}>
      <tr className="cursor-pointer border-b border-border/50 hover:bg-accent/50" onClick={() => onSelect(key)}>
        <td className={`py-1.5 pr-1 ${parent ? 'pl-7' : 'pl-1'}`}>
          <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
            {row.children.length > 0 ? <button type="button" aria-expanded={open} aria-label={t(open ? 'reports.spending.collapse' : 'reports.spending.expand', { name })}
              className="grid size-6 shrink-0 place-items-center rounded hover:bg-accent" onClick={(e) => { e.stopPropagation(); toggle(key, row.kind) }}>
              <ChevronRight className={`size-4 text-muted-foreground ${open ? 'rotate-90' : ''}`} />
            </button> : params.budgetId && <span className="hidden w-6 shrink-0 sm:block" />}
            <SpendingIcon row={row} color={color} />
            <button type="button" title={name} className="min-w-0 truncate text-left"><SpendingLabel row={row} name={name} /></button>
          </div>
        </td>
        <td className="hidden w-20 px-3 lg:table-cell" style={{ color }}><ReportSparkline values={row.buckets.map((b) => b.total)} className="!h-4 opacity-80" /></td>
        <td className={`${cell} hidden text-muted-foreground md:table-cell`} data-fit title={data.comparable ? exact(row.previous) : undefined}>{data.comparable ? money(row.previous) : '—'}</td>
        <td data-fit className={cell} title={exact(row.comparisonTotal ?? row.total)}>{money(row.comparisonTotal ?? row.total)}</td>
        <td className={`${cell} text-xs sm:text-sm`}>{data.comparable ? <Change row={row} money={money} side={params.side} /> : '—'}</td>
        <td className={`${cell} hidden text-muted-foreground sm:table-cell`} data-fit title={exact(row.monthlyAvg)}>{money(row.monthlyAvg)}</td>
      </tr>
      {open && orderSiblings(row.children).map((child) => line(child, row))}
    </Fragment>
  }
  const header = 'px-2 pb-2 text-right align-bottom font-normal'
  return <section className="min-w-0">
    <DetailsHeading>{t('reports.spending.details')}</DetailsHeading>
    <div ref={fit.ref} className={fit.fit === 2 ? 'overflow-x-auto' : ''}>
    <table className="w-full table-fixed text-sm tabular-nums sm:table-auto" aria-label={t('reports.spending.details')}>
      <thead className="border-b text-xs text-muted-foreground"><tr>
        {sortHeader('name', t('reports.spending.col_name'), 'px-1 pb-2 text-left align-bottom font-normal')}
        <th className="hidden pb-2 text-left align-bottom font-normal lg:table-cell">{t('reports.spending.trend')}</th>
        {sortHeader('previous', data.previousFrom ? labels.range([data.previousFrom, data.previousTo]) : t('reports.spending.earlier'), `${header} hidden md:table-cell`)}
        {sortHeader('total', period, `${header} w-[28%] sm:w-auto`)}
        {sortHeader('change', t('reports.spending.col_change'), `${header} w-[30%] sm:w-auto`)}
        {sortHeader('monthlyAvg', t('reports.spending.col_avg'), `${header} hidden sm:table-cell`)}
      </tr></thead>
      <tbody>{Array.from(grouped, ([id, members]) => <Fragment key={id}>
        {hasFolders && <tr><td colSpan={6} className="bg-econumo-card/70">
          <button type="button" aria-expanded={!expanded.has(id)} onClick={() => toggle(id, 'folder')} className="flex w-full items-center gap-2 px-2 py-2 text-left text-sm">
            <ChevronRight className={`size-4 ${expanded.has(id) ? '' : 'rotate-90'}`} /><Folder className="size-4 text-muted-foreground" />
            {members[0].folderName || t('reports.networth.no_folder')}
          </button>
        </td></tr>}
        {(!hasFolders || !expanded.has(id)) && members.map((row) => line(row))}
      </Fragment>)}</tbody>
    </table>
    </div>
  </section>
}

export function SpendingPeriods({ row, params, fit, name, onOpen }: {
  row: SpendingRowDto
  params: ReportParams
  fit: Fit
  name: string
  onOpen: (index: number, earlier: boolean, trigger: HTMLButtonElement | null) => void
}) {
  const { t } = useTranslation()
  const labels = usePeriodLabels()
  const plan = !params.labelIds?.length && !!params.budgetId && (params.mode === 'compare' || params.step === 'month') && row.buckets.some((b) => b.planned != null)
  const heading = 'px-1 pb-2 text-right align-bottom font-normal sm:px-2'
  const money: Money = fit.money
  const exact = (v: string) => (fit.fit === 0 ? undefined : fit.exact(v))
  return <section className="min-w-0">
    <DetailsHeading>{t('reports.spending.details')} <span className="text-muted-foreground">· {name}</span></DetailsHeading>
    <div ref={fit.ref} className={fit.fit === 2 ? 'overflow-x-auto' : ''}>
    <table aria-label={name} className="w-full text-right text-sm tabular-nums">
      <thead className="border-b text-xs text-muted-foreground"><tr>
        <th className="pb-2 pl-1 text-left font-normal">{t('reports.filters.period')}</th>
        {plan && <th className={heading}>{t('reports.spending.planned')}</th>}
        <th className={heading}>{t('reports.spending.total')}</th>
        <th className={heading}>{t('reports.spending.annual_change')}</th>
      </tr></thead>
      <tbody>{row.buckets.map((bucket, index) => <tr key={bucket.first}
        className="cursor-pointer border-b border-border/50 hover:bg-accent/50"
        onClick={(event) => onOpen(index, false, event.currentTarget.querySelector('button'))}>
        <td className="py-2.5 pl-1 text-left"><button type="button" className="text-left">{labels.range([bucket.first, bucket.last])}</button></td>
        {plan && <td data-fit className="px-1 whitespace-nowrap text-muted-foreground sm:px-2" title={bucket.planned == null ? undefined : exact(bucket.planned)}>{bucket.planned == null ? '—' : money(bucket.planned)}</td>}
        <td data-fit className="px-1 whitespace-nowrap sm:px-2" title={exact(bucket.total)}>{money(bucket.total)}</td>
        <td className="max-w-28 px-1 text-xs sm:max-w-none sm:px-2 sm:text-sm">{bucket.yearChange == null ? '—'
          : <Change row={{ change: bucket.yearChange, pct: bucket.yearPct, total: bucket.total }} side={params.side} money={money} />}</td>
      </tr>)}</tbody>
    </table>
    </div>
  </section>
}
