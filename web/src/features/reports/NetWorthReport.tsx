import { useMemo, useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import type { ReactNode } from 'react'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { useTranslation } from 'react-i18next'
import { ChevronRight, List, X } from 'lucide-react'
import { Area, CartesianGrid, ComposedChart, ReferenceArea, ReferenceLine, XAxis, YAxis } from 'recharts'
import type { MouseHandlerDataParam } from 'recharts'
import type { NetWorthAccountDto } from '@/api/dto/report'
import { Button } from '@/components/ui/button'
import { ChartContainer, ChartTooltip } from '@/components/ui/chart'
import type { ChartConfig } from '@/components/ui/chart'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useUserData } from '@/features/user/queries'
import { useIsPhone } from '@/hooks/useIsPhone'
import { add, cmp, isNegative, isZero, round, sub } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { netWorthGroupOf } from './reportMath'
import { netWorthQueryArgs } from './reportPeriod'
import { usePeriodLabels } from './usePeriodLabels'
import { useNetWorthReport, useReportBudgets } from './queries'
import { compactNumber, signedMoney, useCompactMoney, useMoney } from './reportFormat'
import { useFitLevel } from '@/hooks/useFitLevel'
import { ReportUpdatedAt } from './ReportUpdatedAt'
import { NAME_COL } from '@/features/budgets/monthLayout'
import { addMonths } from '@/features/budgets/planMath'
import { ReportTransactionsDialog } from './ReportTransactionsDialog'
import type { AccountsDrill } from './ReportTransactionsDialog'
import { useReportTabs } from './reportTabs'
import type { ReportParams, ReportTab } from './reportTabs'

const PRESETS = [
  { value: 'last12', key: 'reports.networth.period_1y' },
  { value: 'last3y', key: 'reports.networth.period_3y' },
  { value: 'all', key: 'reports.networth.period_all' },
] as const
const MINE = 'mine'
// figure columns as wide as their longest amount, aligned across rows (each row a subgrid);
// the name takes the rest down to a floor (it holds the account rows' indent), below which the amounts get shorter (FIT)
const TABLE = 'grid gap-x-3 sm:gap-x-6'
const COLS = 'grid-cols-[minmax(8.5rem,1fr)_repeat(2,max-content)] sm:grid-cols-[minmax(8rem,1fr)_repeat(3,max-content)]'
// compact is the last step: the name gives up its floor before the table scrolls
const COLS_COMPACT = 'grid-cols-[minmax(5.5rem,1fr)_repeat(2,max-content)] sm:grid-cols-[minmax(6rem,1fr)_repeat(3,max-content)]'
const ROW = 'group/line col-span-full grid grid-cols-subgrid items-center pr-2.5 pl-2'
const COL = 'flex justify-end text-right tabular-nums whitespace-nowrap sm:min-w-20'
// the amounts as they are, in whole units, then compact ("371.4B")
const FIT = 3
const STROKE = 'var(--primary)'
// calm, ordered by size: the biggest band gets the first colour
const BANDS = ['#a78bfa', '#7dd3fc', '#6ee7b7', '#fcd34d', '#f9a8d4', '#cbd5e1']

// coloured by the sign as shown: a change too small to show stays muted
const changeClass = (shown: string) => (shown.startsWith('+') ? 'text-income' : shown.startsWith('−') ? 'text-expense' : 'text-muted-foreground')
// another member's unshared everyday accounts: one nameless sum per owner
const isEverydaySum = (a: NetWorthAccountDto) => a.id === `everyday-${a.ownerUserId}`
const allZero = (a: NetWorthAccountDto) => a.balances.every((b) => isZero(b))
const sumAt = (rows: NetWorthAccountDto[], i: number) => rows.reduce((s, a) => add(s, a.balances[i] ?? '0'), '0')

interface Line {
  icon?: ReactNode
  /** an account the user can list the transactions of: a budget's savings
   *  member through the budget's list, any other from the local store */
  drill?: { id: string; kind: 'account' | 'savings' }
  id: string
  name: string
  start: string
  now: string
  change: string
}
const lineOf = (id: string, name: string, start: string, now: string): Line => ({ id, name, start, now, change: sub(now, start) })
const byNow = (a: Line, b: Line) => cmp(b.now, a.now) || a.name.localeCompare(b.name)

export function NetWorthReport({ tab }: { tab: ReportTab }) {
  const { t, i18n } = useTranslation()
  const labels = usePeriodLabels()
  const p = tab.params
  const setParams = (patch: Partial<ReportParams>) => useReportTabs.getState().setParams(tab.id, patch)
  const report = useNetWorthReport(netWorthQueryArgs(p))
  const money = useMoney(report.data?.currencyId)
  const isPhone = useIsPhone()
  const wholeMoney = useMoney(report.data?.currencyId, { whole: true })
  const compactMoney = useCompactMoney(report.data?.currencyId, i18n.language)
  const compact = useMemo(() => compactNumber(i18n.language), [i18n.language])
  const { data: user } = useUserData()
  const accountsQuery = useAccounts()
  const accounts = accountsQuery.data
  const { data: budgets } = useReportBudgets()
  const foldersQuery = useFolders()
  const folders = foldersQuery.data
  const [open, setOpen] = useState<Set<string>>(new Set())
  // a dragged range of months (a refetch can move their indices); `key` ignores it
  // on a tab whose scope or period just changed from elsewhere
  const rangeKey = `${p.budgetId ?? MINE}|${p.period}`
  const [range, setRange] = useState<{ key: string; a: string; b: string } | null>(null)
  const [dragFrom, setDragFrom] = useState<number | null>(null)
  const [drill, setDrill] = useState<AccountsDrill | null>(null)
  const preset = PRESETS.find((o) => o.value === p.period) ?? PRESETS[1]

  const scopePicker = (budgets ?? []).length === 0 ? null : (
    <Select
      value={p.budgetId ?? MINE}
      onValueChange={(v) => {
        const budgetId = v === MINE ? null : v
        setRange(null)
        setParams({ budgetId })
        trackEvent(METRICS.REPORTS_CHANGE_SCOPE, { scope: budgetId ? 'budget' : 'mine' })
      }}
    >
      <SelectTrigger
        aria-label={t('reports.list.scope')}
        className="h-7 w-auto gap-1 border-0 bg-transparent px-1.5 text-sm text-muted-foreground shadow-none hover:text-foreground dark:bg-transparent"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        <SelectItem value={MINE}>{t('reports.list.scope_mine')}</SelectItem>
        {(budgets ?? []).map((b) => (
          <SelectItem key={b.id} value={b.id}>{b.name}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )

  const periodPicker = (
    <div role="radiogroup" aria-label={t('reports.networth.period')} className="flex gap-0.5 text-xs">
      {PRESETS.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={preset.value === o.value}
          onClick={() => {
            if (preset.value === o.value) return
            setRange(null)
            setParams({ period: o.value })
            trackEvent(METRICS.REPORTS_CHANGE_PERIOD, { period: o.value })
          }}
          className={`rounded-md px-2 py-0.5 ${preset.value === o.value ? 'bg-primary/15 text-primary' : 'text-muted-foreground hover:text-foreground'}`}
        >
          {t(o.key)}
        </button>
      ))}
    </div>
  )

  // offline, a period or scope with nothing cached has no figures: never the
  // previous report's under this one's labels
  const unavailable = useUnavailableOffline(report)
  const data = unavailable ? undefined : report.data
  const shown = data ? data.accounts.filter((a) => !allZero(a)) : []
  const me = user?.id ?? ''
  const budget = budgets?.find((b) => b.id === p.budgetId)
  const scopeName = budget?.name ?? t('reports.list.scope_mine')
  const ownerAvatar = (id: string) =>
    id === me
      ? user?.avatar
      : (budget?.access.find((a) => a.user.id === id)?.user.avatar ?? (accounts ?? []).find((a) => a.owner.id === id)?.owner.avatar)
  const accountLine = (a: NetWorthAccountDto): Line => ({
    ...lineOf(a.id, a.name, a.balances[lo], a.balances[hi]),
    icon: <EntityIcon name={a.icon} className="text-base text-muted-foreground" />,
    drill:
      p.budgetId && a.isSavings === 1
        ? { id: a.id, kind: 'savings' }
        : (accounts ?? []).some((x) => x.id === a.id)
          ? { id: a.id, kind: 'account' }
          : undefined,
  })
  const ownerName = (id: string) =>
    budget?.access.find((a) => a.user.id === id)?.user.name ??
    (accounts ?? []).find((a) => a.owner.id === id)?.owner.name ??
    t('reports.networth.other_owner')

  const n = data?.months.length ?? 0
  const liveFrom = range && range.key === rangeKey && data ? data.months.indexOf(range.a) : -1
  const liveTo = range && range.key === rangeKey && data ? data.months.indexOf(range.b) : -1
  // a month the refetched report no longer holds ends the selection
  const live = liveFrom >= 0 && liveTo >= 0 ? { a: liveFrom, b: liveTo } : null
  const selected = live !== null && live.a !== live.b
  // the figures run from `lo` to `hi`: the whole window, or the dragged range
  const lo = selected ? Math.min(live.a, live.b) : 0
  const hi = selected ? Math.max(live.a, live.b) : n - 1
  const total = data ? data.months.map((_, i) => sumAt(shown, i)) : []
  const totalLine = lineOf('total', t('reports.networth.total'), total[lo] ?? '0', total[hi] ?? '0')
  const partnerIds = [...new Set(shown.filter((a) => a.ownerUserId !== me).map((a) => a.ownerUserId))]
  const partners = partnerIds
    .map((id) => {
      const rows = shown.filter((a) => a.ownerUserId === id)
      return lineOf(id, ownerName(id), sumAt(rows, lo), sumAt(rows, hi))
    })
    .sort(byNow)

  // My accounts: folders, each expandable to its accounts (as before).
  const groupOf = netWorthGroupOf({
    me,
    folderOf: Object.fromEntries((accounts ?? []).map((a) => [a.id, a.folderId])),
    folders: folders ?? [],
    owners: {},
    names: { noFolder: t('reports.networth.no_folder'), otherOwner: t('reports.networth.other_owner') },
  })
  const folderGroups = p.budgetId
    ? []
    : [...new Set(shown.map((a) => groupOf(a).id))]
        .map((id) => {
          const rows = shown.filter((a) => groupOf(a).id === id)
          return {
            balances: Array.from({ length: n }, (_, i) => sumAt(rows, i)),
            line: lineOf(id, groupOf(rows[0]).name, sumAt(rows, lo), sumAt(rows, hi)),
            accounts: rows.map(accountLine).sort(byNow),
          }
        })
        .sort((a, b) => byNow(a.line, b.line))
  const toggle = (id: string) =>
    setOpen((cur) => {
      const next = new Set(cur)
      if (next.has(id)) next.delete(id)
      else {
        next.add(id)
        trackEvent(METRICS.REPORTS_NETWORTH_EXPAND, { scope: 'mine' })
      }
      return next
    })
  // a phone starts at whole amounts; a window too narrow for the amounts (big numbers in
  // a currency like IRR) steps down until the table fits its width, and scrolls past the last
  // step. money('1') stands for the currency's symbol and decimals, which may load later
  const [fit, fitRef] = useFitLevel(FIT, isPhone ? 1 : 0, `${i18n.language}|${money('1')}|${report.dataUpdatedAt}|${accountsQuery.dataUpdatedAt}|${foldersQuery.dataUpdatedAt}|${me}|${p.budgetId}|${lo}-${hi}|${[...open].join()}`,
  )
  const cellMoney = fit === 2 ? compactMoney : fit === 1 ? wholeMoney : money
  // with compact amounts the names have the least room: a phone's account rows give up most of their indent
  const childIndent = fit === 2 ? 'pl-5 sm:pl-12' : 'pl-9 sm:pl-12'
  // Lines styled like the Budget/Plan rows: rounded hover, no rules between rows.
  const figures = (l: Line, muted = false) => {
    // whole amounts: the change is taken from the rounded figures, so the row adds up
    const change = fit === 1 ? sub(round(l.now, 0), round(l.start, 0)) : l.change
    // a shortened amount keeps the exact one on hover
    const cell = (v: string, signed = false) => {
      const text = signed ? signedMoney(v, cellMoney) : cellMoney(v)
      return { children: text, title: fit === 0 ? undefined : signed ? signedMoney(l.change, money) : money(v) }
    }
    const changeCell = cell(change, true)
    return (
      <>
        <span role="cell" className={`hidden ${COL} text-muted-foreground sm:flex`} {...cell(l.start)} />
        <span role="cell" className={`${COL} ${muted ? '' : 'text-foreground'}`} {...cell(l.now)} />
        <span role="cell" className={`${COL} ${changeClass(changeCell.children)}`} {...changeCell} />
      </>
    )
  }
  const groupRows = (groups: { line: Line; accounts: Line[] }[]) => groups.flatMap((g) => {
    const isOpen = open.has(g.line.id)
    if (g.accounts.length === 0) {
      return [
        <div key={g.line.id} role="row" className={`${ROW} min-h-10 rounded-md py-1.5 pl-6 hover:bg-accent/50`}>
          <span role="cell" className={NAME_COL}>{g.line.icon}<span className="truncate">{g.line.name}</span></span>
          {figures(g.line)}
        </div>,
      ]
    }
    return [
      <div
        key={g.line.id}
        role="row"
        onClick={() => toggle(g.line.id)}
        className={`${ROW} min-h-10 cursor-pointer rounded-md py-1.5 hover:bg-accent/50`}
      >
        <span role="cell" className={NAME_COL}>
          <button
            type="button"
            aria-expanded={isOpen}
            aria-label={t(isOpen ? 'reports.networth.collapse' : 'reports.networth.expand', { name: g.line.name })}
            onClick={(e) => {
              e.stopPropagation()
              toggle(g.line.id)
            }}
            className="grid size-4 shrink-0 place-items-center text-muted-foreground"
          >
            <ChevronRight className={`size-4 transition-transform ${isOpen ? 'rotate-90' : ''}`} />
          </button>
          {g.line.icon}
          <span className="truncate">{g.line.name}</span>
        </span>
        {figures(g.line)}
      </div>,
      ...(isOpen
        ? g.accounts.map((acc) => {
            const target = acc.drill
            const show = target
              ? () => {
                  setDrill({ ...target, name: acc.name })
                  trackEvent(METRICS.REPORTS_DRILL_DOWN, { scope: p.budgetId ? 'budget' : 'mine', mode: 'networth' })
                }
              : undefined
            return (
              <div
                key={`${g.line.id}-${acc.id}`}
                role="row"
                onClick={show}
                className={`${ROW} min-h-8 rounded-md py-1 ${childIndent} text-sm text-muted-foreground hover:bg-accent/50 ${show ? 'cursor-pointer' : ''}`}
              >
                <span role="cell" className={NAME_COL}>
                  {acc.icon}
                  {show ? (
                    <button
                      type="button"
                      aria-label={t('reports.networth.show_transactions', { name: acc.name })}
                      onClick={(e) => {
                        e.stopPropagation()
                        show()
                      }}
                      className="truncate text-left"
                    >
                      {acc.name}
                    </button>
                  ) : (
                    <span className="truncate">{acc.name}</span>
                  )}
                </span>
                {figures(acc, true)}
              </div>
            )
          })
        : []),
    ]
  })

  const meRows = shown.filter((a) => a.ownerUserId === me)
  const series = (rows: NetWorthAccountDto[]) => Array.from({ length: n }, (_, i) => sumAt(rows, i))
  const bands = p.budgetId
    ? [
        ...partners.map((l) => ({ id: l.id, name: l.name, balances: series(shown.filter((a) => a.ownerUserId === l.id)) })),
        ...(meRows.length > 0 ? [{ id: me, name: user?.name ?? '', balances: series(meRows) }] : []),
      ]
    : folderGroups.map((g) => ({ id: g.line.id, name: g.line.name, balances: g.balances }))
  const DEBT = '#fda4af'
  const assets = bands.filter((b) => !isNegative(b.balances[n - 1] ?? '0'))
  const colorOf = (id: string) => {
    const i = assets.findIndex((b) => b.id === id)
    return i < 0 ? DEBT : BANDS[i % BANDS.length]
  }
  const folderRows = groupRows(folderGroups)
  // Each person: their savings members by name, everything else summed as "Other";
  // partners first, the user last.
  const personGroup = (id: string, name: string) => {
    const rows = shown.filter((a) => a.ownerUserId === id)
    // savings members by name, everything else as one total: all the server
    // sends of a partner's unshared accounts, and shared ones join them here
    const listed = rows.filter((a) => a.isSavings === 1)
    const rest = rows.filter((a) => a.isSavings !== 1)
    const children = listed.map(accountLine).sort(byNow)
    if (listed.length > 0 && rest.length > 0) children.push({ ...lineOf(`${id}-other`, t('reports.networth.everyday'), sumAt(rest, lo), sumAt(rest, hi)), icon: <EntityIcon name="account_balance_wallet" className="text-base text-muted-foreground" /> })
    const avatar = ownerAvatar(id)
    return {
      line: { ...lineOf(id, name, sumAt(rows, lo), sumAt(rows, hi)), icon: avatar ? <UserAvatar avatar={avatar} size="xs" /> : undefined },
      accounts: listed.length > 0 ? children : [],
    }
  }
  const personRows = p.budgetId
    ? groupRows(
        [
          ...partners.map((l) => personGroup(l.id, l.name)),
          ...(meRows.length > 0 ? [personGroup(me, user?.name ?? '')] : []),
        ],
      )
    : []

  // All opens at the zero close before the first transaction: the figures start
  // from it, but the chart starts at the first month that has transactions.
  const chartFrom = p.period === 'all' && n > 2 && isZero(total[0]) ? 1 : 0
  const chartData = data
    ? data.months.map((m, i) => ({
        label: labels.month(m),
        value: Number(total[i]),
        ...Object.fromEntries(bands.map((b, bi) => [`b${bi}`, Number(b.balances[i])])),
      })).slice(chartFrom)
    : []
  const config: ChartConfig = {
    value: { label: t('reports.networth.total'), color: STROKE },
    ...Object.fromEntries(bands.map((b, bi) => [`b${bi}`, { label: b.name, color: colorOf(b.id) }])),
  }
  const hasNegative = total.some((v) => isNegative(v))
  const dim = report.isPlaceholderData ? 'opacity-60 transition-opacity' : ''
  const indexOf = (s: MouseHandlerDataParam) => {
    const i = Number(s.activeTooltipIndex) + chartFrom
    return s.activeTooltipIndex == null || !Number.isInteger(i) || i < 0 || i >= n ? null : i
  }
  // balances are month-end, so the change from `lo` to `hi` is the activity of the months after `lo`
  const drillRange = data && n > 0 ? [addMonths(data.months[lo], n > 1 ? 1 : 0), data.months[hi]] as const : null


  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-start justify-between gap-3">
        <section aria-label={t('reports.networth.headline')} className={`flex min-w-0 flex-col ${dim}`}>
          {/* the months the figures cover, the whole window or the dragged range; the space holds the line while loading */}
          <span className="text-sm text-muted-foreground">{drillRange ? labels.range([drillRange[0], drillRange[1]]) : '\u00a0'}</span>
          <span className="text-2xl tabular-nums sm:text-3xl">{data ? money(totalLine.now) : unavailable ? '\u00a0' : '…'}</span>
          {data && n > 1 ? (
            <span className="text-sm">
              <span className={changeClass(signedMoney(totalLine.change, money))}>{signedMoney(totalLine.change, money)}</span>{' '}
              <span className="text-muted-foreground">
                {selected ? t('reports.networth.range_words', { from: labels.month(data.months[lo]) }) : t(`${preset.key}_words`)}
              </span>
            </span>
          ) : null}
        </section>
        {scopePicker}
      </div>
      <ReportUpdatedAt query={report} />

      {unavailable ? (
        <OfflineUnavailable />
      ) : report.isPending ? (
        <div className="h-64 animate-pulse rounded-xl bg-econumo-hover" />
      ) : report.isError && !data ? (
        <p className="text-sm text-muted-foreground">{t('common.app.error')}</p>
      ) : shown.length === 0 ? (
        // the period stays switchable: an empty 1y window may hide balances All would show
        <div className="flex flex-col gap-1">
          <div className="flex justify-end">{periodPicker}</div>
          <p className="py-6 text-sm text-muted-foreground">{t('reports.networth.empty')}</p>
        </div>
      ) : (
        <>
          <figure aria-label={t('reports.networth.chart')} className={`-mt-2 flex flex-col gap-2 ${dim}`}>
            {/* the row the presets already hold, so the range's button moves nothing below */}
            <div className="flex min-h-6 items-center justify-between gap-2">
              {selected ? (
                <Button
                  variant="outline"
                  size="xs"
                  onClick={() => {
                    const onDevice = (id: string) => (accounts ?? []).some((x) => x.id === id)
                    setDrill({
                      id: 'range',
                      kind: 'accounts',
                      name: scopeName,
                      accountIds: shown.filter((a) => !isEverydaySum(a)).map((a) => a.id),
                      savingsIds: shown.filter((a) => a.isSavings === 1 && !onDevice(a.id)).map((a) => a.id),
                    })
                    trackEvent(METRICS.REPORTS_DRILL_DOWN, { scope: p.budgetId ? 'budget' : 'mine', mode: 'networth_range' })
                  }}
                >
                  <List />
                  {t('reports.networth.range_transactions')}
                </Button>
              ) : (
                <span />
              )}
              {selected && drillRange ? (
                // a selected range takes the presets' place; it names the months whose transactions make the change
                <span className="flex h-6 items-center gap-0.5 rounded-md bg-primary/15 pl-2 pr-0.5 text-xs text-primary">
                  {labels.range([drillRange[0], drillRange[1]])}
                  <button
                    type="button"
                    aria-label={t('reports.networth.clear_range')}
                    onClick={() => setRange(null)}
                    className="grid size-5 place-items-center rounded hover:bg-primary/20"
                  >
                    <X className="size-3" />
                  </button>
                </span>
              ) : (
                periodPicker
              )}
            </div>
            {/* a click focuses the chart's svg or one of its layers, and browsers (Safari) frame it */}
            <ChartContainer config={config} className="aspect-auto h-56 w-full sm:h-64 [&_*]:outline-none [&_*:focus]:outline-none">
              <ComposedChart
                data={chartData}
                margin={{ top: 6, right: 4, left: 0, bottom: 0 }}
                className="cursor-crosshair select-none"
                onMouseDown={(s: MouseHandlerDataParam) => {
                  const i = indexOf(s)
                  if (i === null || !data) return
                  setDragFrom(i)
                  setRange({ key: rangeKey, a: data.months[i], b: data.months[i] })
                }}
                onMouseMove={(s: MouseHandlerDataParam) => {
                  const i = indexOf(s)
                  if (dragFrom === null || i === null || !data) return
                  setRange({ key: rangeKey, a: data.months[dragFrom], b: data.months[i] })
                }}
                onMouseUp={() => {
                  if (dragFrom === null) return
                  setDragFrom(null)
                  // a plain click (no drag) clears the selection
                  if (live && live.a !== live.b) trackEvent(METRICS.REPORTS_NETWORTH_RANGE, { scope: p.budgetId ? 'budget' : 'mine' })
                  else setRange(null)
                }}
                onMouseLeave={() => setDragFrom(null)}
              >
                <CartesianGrid vertical={false} strokeOpacity={0.5} />
                <XAxis dataKey="label" tickLine={false} axisLine={false} interval="preserveStartEnd" minTickGap={40} />
                <YAxis width="auto" tickLine={false} axisLine={false} tickFormatter={compact} />
                {selected ? (
                  <ReferenceArea x1={chartData[Math.max(lo - chartFrom, 0)].label} x2={chartData[hi - chartFrom].label} fill={STROKE} fillOpacity={0.08} stroke={STROKE} strokeOpacity={0.3} />
                ) : null}
                {hasNegative ? <ReferenceLine y={0} stroke="var(--muted-foreground)" strokeOpacity={0.6} /> : null}
                <ChartTooltip
                  cursor={{ stroke: 'var(--muted-foreground)', strokeDasharray: '3 3' }}
                  content={({ active, payload }) => {
                    if (!active || !payload?.length) return null
                    const row = payload[0].payload as Record<string, number | string>
                    return (
                      <div className="min-w-40 rounded-lg border bg-background px-2.5 py-1.5 text-xs shadow-sm">
                        <div className="mb-1 text-muted-foreground">{row.label}</div>
                        {bands.map((b, bi) => (
                          <div key={b.id} className="flex items-center justify-between gap-3 text-muted-foreground">
                            <span className="flex items-center gap-1.5">
                              <span className="size-2 rounded-full" style={{ background: colorOf(b.id) }} />
                              {b.name}
                            </span>
                            <span className="tabular-nums">{money(String(row[`b${bi}`]))}</span>
                          </div>
                        ))}
                        <div className="mt-1 flex items-center justify-between gap-3 border-t pt-1">
                          <span>{t('reports.networth.total')}</span>
                          <span className="tabular-nums">{money(String(row.value))}</span>
                        </div>
                      </div>
                    )
                  }}
                />
                <defs>
                  <linearGradient id="nw-fill" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={STROKE} stopOpacity={0.25} />
                    <stop offset="100%" stopColor={STROKE} stopOpacity={0.02} />
                  </linearGradient>
                </defs>
                <Area dataKey="value" type="monotone" stroke={STROKE} strokeWidth={2.5} fill="url(#nw-fill)" isAnimationActive={false} />
              </ComposedChart>
            </ChartContainer>
            {selected ? null : (
              // dragging needs a mouse, so the hint stays off touch screens
              <p className="hidden text-right text-xs text-muted-foreground [@media(hover:hover)]:block">{t('reports.networth.drag_hint')}</p>
            )}
          </figure>

          <div ref={fitRef} role="table" aria-label={t('reports.list.networth_q')} className={`-mx-2 ${TABLE} ${fit === 2 ? `overflow-x-auto ${COLS_COMPACT}` : COLS} ${dim}`}>
            <div role="row" className={`${ROW} pb-1 text-xs text-muted-foreground`}>
              <span role="columnheader" className={NAME_COL} />
              <span role="columnheader" className={`hidden ${COL} sm:flex`}>{t('reports.networth.col_start')}</span>
              <span role="columnheader" className={COL}>{t('reports.networth.col_now')}</span>
              <span role="columnheader" className={COL}>{t('reports.networth.col_change')}</span>
            </div>
            {p.budgetId ? personRows : folderRows}
            <div className="col-span-full mt-1 grid grid-cols-subgrid border-t pt-1">
              <div role="row" className={`${ROW} min-h-10 rounded-md py-1.5 pl-6 text-[15px] hover:bg-accent/50`}>
                <span role="cell" className={NAME_COL}>{totalLine.name}</span>
                {figures(totalLine)}
              </div>
            </div>
          </div>
        </>
      )}
      {drill && drillRange ? (
        <ReportTransactionsDialog
          budgetId={p.budgetId}
          row={drill}
          from={drillRange[0]}
          to={drillRange[1]}
          onClose={() => setDrill(null)}
        />
      ) : null}
    </div>
  )
}
