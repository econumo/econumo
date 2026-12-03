import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Folder } from 'lucide-react'
import type { SpendingDto, SpendingRowDto } from '@/api/dto/report'
import { abs, cmp } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ReportSparkline } from './ReportSparkline'
import { SpendingIcon } from './SpendingCharts'
import { rowKey, rowDisplayName } from './reportRows'
import { signedMoney, percent } from './reportFormat'
import { usePeriodLabels } from './usePeriodLabels'
import type { ReportParams } from './reportTabs'

type Money = (value: string) => string

export function Change({ row, side, money }: { row: SpendingRowDto; side: ReportParams['side']; money: Money }) {
  const { i18n } = useTranslation()
  const sign = Math.sign(Number(row.change))
  const color = sign === 0 ? 'text-muted-foreground' : (sign > 0) === (side === 'expense') ? 'text-expense' : 'text-income'
  return <span className={color}>{signedMoney(row.change, money)}{row.pct !== null && <span className="ml-1.5 text-xs">{percent(row.pct, i18n.language, true)}</span>}</span>
}

export function SpendingTable({ data, params, colors, selectedKey, money, onSelect }: {
  data: SpendingDto
  params: ReportParams
  colors: Record<string, string>
  selectedKey: string | null
  money: Money
  onSelect: (key: string) => void
}) {
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const [expanded, setExpanded] = useState(new Set<string>())
  const [showAll, setShowAll] = useState(false)
  const toggle = (key: string, kind: string) => {
    const next = new Set(expanded)
    if (next.has(key)) next.delete(key)
    else next.add(key)
    setExpanded(next)
    trackEvent(METRICS.REPORTS_SPENDING_EXPAND, { kind, expanded: next.has(key) })
  }
  const orderSiblings = (rows: SpendingRowDto[]) => data.comparable
    ? [...rows].sort((a, b) => cmp(abs(b.change), abs(a.change)))
    : rows
  const rows = orderSiblings(data[params.side].rows)
  const grouped = new Map<string, SpendingRowDto[]>()
  const hasFolders = !!params.budgetId && rows.some((r) => r.folderId)
  const visible = hasFolders || showAll ? rows : rows.slice(0, 10)
  for (const row of visible) {
    const folder = row.folderId ?? ''
    if (!grouped.has(folder)) grouped.set(folder, [])
    grouped.get(folder)!.push(row)
  }
  const period = labels.range([data.from, data.to])
  const cell = 'px-2 py-2 text-right whitespace-nowrap'
  const line = (row: SpendingRowDto, parent?: SpendingRowDto) => {
    const key = rowKey(row, parent)
    const name = rowDisplayName(row, t)
    const open = expanded.has(key)
    const color = colors[key]
    return <Fragment key={key}>
      <tr aria-selected={key === selectedKey} className={`cursor-pointer border-b border-border/50 hover:bg-accent/50 ${key === selectedKey ? 'bg-accent/70' : ''}`} onClick={() => onSelect(key)}>
        <td className={`py-1.5 pr-1 ${parent ? 'pl-7' : 'pl-1'}`}>
          <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
            {row.children.length > 0 ? <button type="button" aria-expanded={open} aria-label={t(open ? 'reports.spending.collapse' : 'reports.spending.expand', { name })}
              className="grid size-6 shrink-0 place-items-center rounded hover:bg-accent" onClick={(e) => { e.stopPropagation(); toggle(key, row.kind) }}>
              <ChevronRight className={`size-4 text-muted-foreground ${open ? 'rotate-90' : ''}`} />
            </button> : params.budgetId && <span className="w-6 shrink-0" />}
            <SpendingIcon row={row} color={color} />
            <button type="button" aria-pressed={key === selectedKey} className="min-w-0 truncate text-left">{name}</button>
          </div>
        </td>
        <td className="hidden w-20 px-3 lg:table-cell" style={{ color }}><ReportSparkline values={row.buckets.map((b) => b.total)} className="!h-4 opacity-80" /></td>
        {data.comparable && <td className={`${cell} hidden text-muted-foreground md:table-cell`}>{money(row.previous)}</td>}
        <td className={cell}>{money(row.total)}<span className="block text-xs text-muted-foreground sm:hidden">
          {data.comparable ? <Change row={row} money={money} side={params.side} /> : percent(row.share, i18n.language)}
        </span></td>
        {data.comparable && <td className={`${cell} hidden sm:table-cell`}><Change row={row} money={money} side={params.side} /></td>}
        <td className={`${cell} hidden text-muted-foreground sm:table-cell`}>{money(row.monthlyAvg)}</td>
      </tr>
      {open && orderSiblings(row.children).map((child) => line(child, row))}
    </Fragment>
  }
  const header = 'px-2 pb-2 text-right align-bottom font-normal'
  return <section className="min-w-0">
    <h3 className="mb-3 text-lg">{t('reports.spending.details')}</h3>
    <table className="w-full table-fixed text-sm tabular-nums sm:table-auto" aria-label={t('reports.spending.details')}>
      <thead className="border-b text-xs text-muted-foreground"><tr>
        <th className="px-1 pb-2 text-left align-bottom font-normal">{t('reports.spending.col_name')}</th>
        <th className="hidden pb-2 text-left align-bottom font-normal lg:table-cell">{t('reports.spending.trend')}</th>
        {data.comparable && <th className={`${header} hidden md:table-cell`}>{labels.range([data.previousFrom, data.previousTo])}</th>}
        <th className={`${header} w-[42%] sm:w-auto`}>{period}</th>
        {data.comparable && <th className={`${header} hidden sm:table-cell`}>{t('reports.spending.col_change')}</th>}
        <th className={`${header} hidden sm:table-cell`}>{t('reports.spending.col_avg')}</th>
      </tr></thead>
      <tbody>{Array.from(grouped, ([id, members]) => <Fragment key={id}>
        {hasFolders && <tr><td colSpan={data.comparable ? 6 : 4} className="bg-econumo-card/70">
          <button type="button" aria-expanded={!expanded.has(id)} onClick={() => toggle(id, 'folder')} className="flex w-full items-center gap-2 px-2 py-2 text-left text-sm">
            <ChevronRight className={`size-4 ${expanded.has(id) ? '' : 'rotate-90'}`} /><Folder className="size-4 text-muted-foreground" />
            {members[0].folderName || t('reports.networth.no_folder')}
          </button>
        </td></tr>}
        {(!hasFolders || !expanded.has(id)) && members.map((row) => line(row))}
      </Fragment>)}</tbody>
    </table>
    {!hasFolders && rows.length > 10 && <button type="button" className="mt-2 rounded-md px-2 py-1 text-sm text-muted-foreground hover:bg-accent" onClick={() => {
      setShowAll(!showAll)
      trackEvent(METRICS.REPORTS_SPENDING_EXPAND, { kind: 'list', expanded: !showAll })
    }}>{showAll ? t('reports.spending.show_less') : t('reports.spending.show_more', { count: rows.length - 10 })}</button>}
  </section>
}
