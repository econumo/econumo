import type { ReactNode } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { PendingLimitMark } from '@/features/pendingWrites/NotSavedIcon'
import { useTranslation } from 'react-i18next'
import { EntityIcon } from '@/components/EntityIcon'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { cellMoney, useCellMoney } from './cellMoney'
import { MonthFit } from './MonthFit'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cmp, isZero } from '@/lib/decimal'
import type { BudgetCommentDto, BudgetDto, BudgetElementDto, BudgetSavingsElementDto, LabelSpendDto } from '@/api/dto/budget'
import { UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { BudgetElementType } from '@/api/dto/budget'
import type { CurrencyDto } from '@/api/dto/currency'
import type { Id } from '@/api/types'
import type { BudgetBuckets, FolderBucket } from './budgetMath'
import { budgetTotals, carryOver, displayAvailable, elementDisplayName, makeBudgetExchange, overBudget, rowProgress, tagGroupStats, totalsWithSavings } from './budgetMath'
import { REPORTING_TAGS_FOLD_ID, useBudgetPeriodStore } from './budgetStore'
import type { BudgetTransactionsTarget } from './BudgetTransactionsDialog'
import type { IncomeGroup, PlanCellFigures, PlanMonthFigures, SheetTarget } from './phoneMonth'
import { sheetPlanHint } from './phoneMonth'
import { planHintClass } from './planHint'
import { currentPeriod, periodStartDayOf } from './period'
import { commentCellKey } from './queries'
import { ElementDebtLine } from './debtRow'
import { showsDebtLine } from './debtSummary'
import { segmentTagGroups } from './tagGroups'

const INCOME_FOLD_ID = '__phone_income__'
const SAVINGS_FOLD_ID = '__phone_savings__'
const EMPTY = '—'
// name | Budget | Spent: the heading row, folder headers and rows share one grid; the
// Budget column grows to the left for a carry-over lead-in while its right edge stays put
// the last column is as wide as the widest second figure in the month (--phone-col-2,
// measured by the page) so every row's columns end on one edge; the name keeps --name-floor
const GRID = 'grid grid-cols-[minmax(var(--name-floor,0px),1fr)_minmax(min-content,auto)_max(5.5rem,var(--phone-col-2,0px))] items-center gap-x-2'
// Every line pads just its last cell, so the other tracks stay flush right — a container
// padding would pull the Budget column left of the rows' figures. phone-col-2 marks the
// cell for the page to measure, inset included; a flex end so a figure too long for it
// spills left, as the measuring expects.
const LAST_CELL = 'phone-col-2 flex justify-end pr-2'


export interface PhoneMonthViewProps {
  budget: BudgetDto
  buckets: BudgetBuckets
  currencies: CurrencyDto[]
  selectedDate: string
  /** the month `budget` really holds, which a month switch can leave behind the selected one */
  dataPeriod: string
  /** null while get-budget-plan loads, fails, or still shows another window */
  planMonth: PlanMonthFigures | null
  commentsByCell: Map<string, BudgetCommentDto[]>
  onOpenSheet: (target: SheetTarget) => void
  /** rows whose only action is their transaction list (children, labels) */
  onShowTransactions: (target: BudgetTransactionsTarget) => void
  /** the caller plans in the unarchived budget, online: a debt not set up offers Finish setup */
  canPlanDebts?: boolean
}

interface RowProps {
  testId: string
  icon: string
  name: string
  tag?: string
  /** read-only lead-in to `first`: what earlier months left, e.g. "530.00 +" */
  carry?: { text: string; negative: boolean }
  first: string
  /** the plan hint's style on `first` */
  firstClass?: string
  /** marks the plan figure while a change to it waits to be sent */
  pendingLimit?: { budgetId: Id; elementId: Id; period: string }
  second: string
  secondClass?: string
  progress?: number | null
  barClass?: string
  commented?: boolean
  ariaLabel: string
  onOpen: () => void
  /** an expandable row's name folds and unfolds its children */
  toggle?: { open: boolean; onToggle: () => void }
  /** Uncategorized sits among the folders and reads like one: a folder line's height
   *  and type, with no icon and no bar */
  folderLike?: boolean
  /** a tag inside a same-name group: one step in, with its owner's name */
  grouped?: { owner?: string }
  /** a sum line (a same-name tag group): grey name and figures */
  muted?: boolean
  /** a line under the name and figures (the debt the row carries) */
  subline?: ReactNode
}

// with a bar under it, the row's first line gives up its bottom padding and minimum
// height so the bar sits right under the figures and the whole row stays 44px tall
const cellPad = (barred: boolean) => (barred ? 'pt-2 pb-1' : 'min-h-11 py-2')
const NAME_CELL = 'flex min-w-0 items-center gap-2 pl-2'

// the name and the figures are separate targets: the name folds an expandable row
// (and does nothing otherwise), only Budget/Spent open the item sheet
function PhoneRow({
  testId,
  icon,
  name,
  tag,
  carry,
  first,
  firstClass = '',
  pendingLimit,
  second,
  secondClass = '',
  progress = null,
  barClass = '',
  commented = false,
  ariaLabel,
  onOpen,
  toggle,
  folderLike = false,
  grouped,
  muted = false,
  subline,
}: RowProps) {
  const Chevron = toggle?.open ? ChevronDown : ChevronRight
  const pad = folderLike ? 'min-h-9 py-1' : cellPad(progress !== null)
  const size = folderLike ? 'text-xs font-medium text-muted-foreground' : muted ? 'text-[15px] text-muted-foreground' : 'text-[15px]'
  const label = (
    <>
      <span className={`min-w-0 truncate ${size}`}>{name}</span>
      {grouped?.owner ? <span className="shrink-0 truncate text-xs text-muted-foreground">{grouped.owner}</span> : null}
      {tag ? (
        <span data-testid="phone-currency-tag" className="shrink-0 rounded bg-muted px-1 text-[10px] font-medium text-muted-foreground">
          {tag}
        </span>
      ) : null}
    </>
  )
  return (
    <div className={`${GRID} rounded-md`} data-testid={testId}>
      {toggle ? (
        <button
          type="button"
          aria-expanded={toggle.open}
          onClick={toggle.onToggle}
          className={`${NAME_CELL} ${grouped ? 'pl-9' : ''} ${pad} rounded-md text-left active:bg-accent/50`}
        >
          <Chevron aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
          {label}
        </button>
      ) : folderLike ? (
        // a folder header's chevron slot and gap, so the name lines up with the folders'
        <span className={`${NAME_CELL} ${pad} gap-1!`}>
          <span className="w-3.5 shrink-0" />
          {label}
        </span>
      ) : (
        <span className={`${NAME_CELL} ${grouped ? 'pl-9' : ''} ${pad}`}>
          <EntityIcon name={icon} className="text-lg text-muted-foreground" />
          {label}
        </span>
      )}
      <button
        type="button"
        aria-label={ariaLabel}
        onClick={onOpen}
        className={`col-span-2 grid grid-cols-subgrid items-center rounded-md active:bg-accent/50 ${pad}`}
      >
        <span className={`flex items-baseline justify-end gap-1 text-right whitespace-nowrap tabular-nums ${size}`}>
          {carry ? (
            <span data-testid="phone-carry" className={`shrink-0 text-[13px] ${carry.negative ? 'text-expense' : 'text-muted-foreground'}`}>
              {carry.text}
            </span>
          ) : null}
          {pendingLimit ? <PendingLimitMark {...pendingLimit} /> : null}
          <span className={`shrink-0 ${firstClass}`}>{first}</span>
        </span>
        {/* a colour of its own (overspent) replaces the muted grey rather than racing it */}
        <span className={`${LAST_CELL} relative text-right tabular-nums ${secondClass ? size.replace(' text-muted-foreground', '') : size} ${secondClass}`}>
          {second}
          {commented ? (
            <span
              aria-hidden="true"
              data-testid="phone-comment-indicator"
              className="absolute -top-1.5 right-0 h-0 w-0 border-t-[7px] border-l-[7px] border-t-primary border-l-transparent"
            />
          ) : null}
        </span>
      </button>
      {progress !== null ? (
        // the bar spans the row, not the name column: a carry-over widens the Budget
        // column per row, which would leave every bar a different length
        <span data-testid="phone-progress" className="col-span-full mx-2 mb-2 h-1 overflow-hidden rounded-full bg-muted">
          <span className={`block h-full rounded-full ${barClass}`} style={{ width: `${Math.round(progress * 100)}%` }} />
        </span>
      ) : null}
      {/* under the bar, so the bar stays right under the figures it measures */}
      {subline ? <div className={`col-span-full -mt-1 pr-2 pb-1.5 ${grouped ? 'pl-16' : 'pl-9'}`}>{subline}</div> : null}
    </div>
  )
}

function Card({ testId, header, children }: { testId: string; header?: ReactNode; children: ReactNode }) {
  return (
    <section className="rounded-md border p-1" data-testid={testId}>
      {header}
      {children}
    </section>
  )
}

// a section's column labels, above its cards: the section name stands where the
// currency code used to, and each section names its own two figures
function SectionHeading({ testId, name, first, second, className = '' }: { testId: string; name: string; first: string; second: string; className?: string }) {
  return (
    // outside the cards: pr-[5px] is a card's border + padding, so the tracks end where the rows' do
    <div className={`${GRID} pr-[5px] pl-3 text-[11px] uppercase tracking-wide text-muted-foreground ${className}`} data-testid={testId}>
      <span className="truncate">{name}</span>
      <span className="text-right">{first}</span>
      <span className={`text-right ${LAST_CELL}`}>{second}</span>
    </div>
  )
}

/** a folded section's one line: Total and its two sums, the same name | Budget |
 *  Spent geometry as a folder header, as one fold button */
function SectionSummary({
  testId,
  open,
  onToggle,
  label,
  first,
  second,
  firstTestId,
  secondTestId,
}: {
  testId: string
  open: boolean
  onToggle: () => void
  label: string
  first: string
  second: string
  firstTestId?: string
  secondTestId?: string
}) {
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <button
      type="button"
      data-testid={testId}
      aria-expanded={open}
      onClick={onToggle}
      className={`${GRID} min-h-11 w-full rounded-md py-1.5 pl-2 text-left text-sm active:bg-accent/50`}
    >
      <span className="flex min-w-0 items-center gap-1">
        <Chevron className="size-4 shrink-0" />
        <span className="truncate">{label}</span>
      </span>
      <span data-testid={firstTestId} className="text-right tabular-nums">
        {first}
      </span>
      <span data-testid={secondTestId} className={`text-right tabular-nums ${LAST_CELL}`}>
        {second}
      </span>
    </button>
  )
}

/** a folder's line: its name and sums; the whole line folds the folder's rows */
function CardHeader({ name, first, second, fold }: { name: string; first?: string; second?: string; fold?: { folded: boolean; onToggle: () => void } }) {
  const cells = (
    <>
      <span className="flex min-w-0 items-center gap-1">
        {fold ? fold.folded ? <ChevronRight aria-hidden="true" className="size-3.5 shrink-0" /> : <ChevronDown aria-hidden="true" className="size-3.5 shrink-0" /> : null}
        <span className="truncate">{name}</span>
      </span>
      <span className="text-right tabular-nums">{first}</span>
      <span className={`text-right tabular-nums ${LAST_CELL}`}>{second}</span>
    </>
  )
  if (!fold) {
    return <div className={`${GRID} pt-1.5 pb-0.5 pl-2 text-xs font-medium text-muted-foreground`}>{cells}</div>
  }
  return (
    <button
      type="button"
      aria-expanded={!fold.folded}
      onClick={fold.onToggle}
      className={`${GRID} min-h-9 w-full rounded-md py-1 pl-2 text-left text-xs font-medium text-muted-foreground active:bg-accent/50`}
    >
      {cells}
    </button>
  )
}

function TotalLine({ testId, label, value, negative = false }: { testId: string; label: string; value: string; negative?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3" data-testid={testId}>
      <span className="text-[13px] text-muted-foreground">{label}</span>
      <span className={`text-[15px] tabular-nums ${negative ? 'text-expense' : ''}`}>{value}</span>
    </div>
  )
}

const NO_COLUMNS: readonly string[] = []

/** the Total card: its own fit (MonthFit around it), so it keeps every digit while
 *  its lines have room, whatever the rows above had to do */
function PhoneTotals({
  base,
  expenseTotals,
  planMonth,
  savingsSum,
  future,
}: {
  base: CurrencyDto | undefined
  expenseTotals: { budgeted: string; spent: string; available: string; carry: string }
  planMonth: PlanMonthFigures | null
  savingsSum: { spent: string } | null
  future: boolean
}) {
  const { t } = useTranslation()
  const cell = useCellMoney()
  const fmt = (amount: string) => cell(amount, base)
  return (
    <section
    className="mb-[max(env(safe-area-inset-bottom),0.75rem)] flex flex-col gap-2 rounded-md border px-3 py-2.5"
    data-testid="phone-totals"
  >
    <span className="text-[15px] font-medium">{t('budgets.page.budget.structure.total.name')}</span>
    <div className="flex items-baseline justify-between gap-3" data-testid="phone-total-budget">
      <span className="text-[13px] text-muted-foreground">{t('budgets.page.budget.structure.tab.budgeted')}</span>
      <span className="flex flex-col items-end">
        <span className="text-[15px] tabular-nums">
          {isZero(expenseTotals.carry) ? (
            fmt(expenseTotals.budgeted)
          ) : (
            <>
              <span className={`text-[13px] ${cmp(expenseTotals.carry, '0') < 0 ? 'text-expense' : 'text-muted-foreground'}`}>
                {fmt(expenseTotals.carry)} +
              </span>{' '}
              {fmt(expenseTotals.budgeted)}
            </>
          )}
        </span>
        <span
          data-testid="phone-budget-available"
          className={`text-[13px] tabular-nums ${cmp(expenseTotals.available, '0') < 0 ? 'text-expense' : 'text-muted-foreground'}`}
        >
          {t('budgets.page.phone.available', { amount: fmt(expenseTotals.available) })}
        </span>
      </span>
    </div>
    {planMonth ? (
      <TotalLine
        testId="phone-total-income"
        label={t('budgets.page.plan.totals.income')}
        value={future ? EMPTY : fmt(planMonth.income.received)}
      />
    ) : null}
    <TotalLine testId="phone-total-expenses" label={t('budgets.page.plan.totals.expenses')} value={future ? EMPTY : fmt(expenseTotals.spent)} />
    {planMonth && !isZero(planMonth.transfersNet) ? (
      <TotalLine testId="phone-total-transfers" label={t('budgets.page.plan.totals.transfers')} value={fmt(planMonth.transfersNet)} />
    ) : null}
    {savingsSum ? <TotalLine testId="phone-total-savings" label={t('budgets.page.plan.totals.savings')} value={future ? EMPTY : fmt(savingsSum.spent)} /> : null}
    {planMonth?.savingsBalance != null ? (
      <TotalLine testId="phone-total-savings-balance" label={t('budgets.page.plan.totals.savings_balance')} value={fmt(planMonth.savingsBalance)} />
    ) : null}
    {planMonth ? <TotalLine testId="phone-total-balance" label={t('budgets.page.phone.balance')} value={fmt(planMonth.balance)} /> : null}
  </section>
  )
}

export function PhoneMonthView({
  budget,
  buckets,
  currencies,
  selectedDate,
  dataPeriod,
  planMonth,
  commentsByCell,
  onOpenSheet,
  onShowTransactions,
  canPlanDebts = false,
}: PhoneMonthViewProps) {
  const { t, i18n } = useTranslation()
  const unfolded = useBudgetPeriodStore((s) => s.unfoldedElements)
  const accessById = new Map(budget.meta.access.map((a) => [a.user.id, a.user]))
  const toggleElement = useBudgetPeriodStore((s) => s.toggleElement)
  const budgetFolds = useBudgetPeriodStore((s) => s.budgetFolds)
  const toggleBudgetFold = useBudgetPeriodStore((s) => s.toggleBudgetFold)

  const base = budget.meta.currencyId
  const currencyOf = (id: Id | null) => currencies.find((c) => c.id === (id ?? base))
  const cell = useCellMoney()
  const money = useMoneyFormat()
  const fmt = (amount: string, currencyId: Id | null = base) => cell(amount, currencyOf(currencyId))
  // a row's spoken name has no width to fit: always the exact amount, whatever the table shows
  const exact = (amount: string, currencyId: Id | null = base) => cellMoney(amount, currencyOf(currencyId), 0, money)
  const tagOf = (currencyId: Id | null) => (currencyId && currencyId !== base ? currencyOf(currencyId)?.code : undefined)
  const planFigure = (target: SheetTarget, planned: string, currencyId: Id | null) => {
    const hint = sheetPlanHint(target, { month: selectedDate, startDay: periodStartDayOf(budget.meta) })
    const elementId = target.kind === 'expense' ? target.element.id : target.kind === 'savings' ? target.row.id : target.kind === 'plan' ? target.cell.element.id : null
    return {
      first: planned === '' ? EMPTY : fmt(planned, currencyId),
      firstClass: planHintClass(hint),
      ...(elementId ? { pendingLimit: { budgetId: budget.meta.id, elementId, period: dataPeriod } } : {}),
    }
  }
  const future = selectedDate > currentPeriod(periodStartDayOf(budget.meta))
  const commented = (id: Id) => (commentsByCell.get(commentCellKey(id, selectedDate))?.length ?? 0) > 0

  // an envelope's category: its own amount, which opens that category's share of the
  // envelope's transactions
  const childLine = (
    child: { id: Id; type: BudgetElementType; name: string; icon: string },
    amount: string,
    parent: { id: Id; type: BudgetElementType; currencyId: Id | null },
    grouped = false,
  ) => {
    const childName = elementDisplayName(child.id, child.name, t)
    const childAmount = future ? EMPTY : fmt(amount, parent.currencyId)
    return (
      <div key={child.id} data-testid={`phone-child-${child.id}`} className={`${GRID} rounded-md text-sm text-muted-foreground`}>
        <span className={`flex min-h-10 min-w-0 items-center gap-2 py-1.5 ${grouped ? 'pl-16' : 'pl-9'}`}>
          <EntityIcon name={child.icon} className="text-lg" />
          <span className="truncate">{childName}</span>
        </span>
        <button
          type="button"
          aria-label={t('budgets.page.phone.child_aria', { name: childName, spent: future ? EMPTY : exact(amount, parent.currencyId) })}
          className="col-span-2 grid min-h-10 grid-cols-subgrid items-center rounded-md py-1.5 active:bg-accent/50"
          onClick={() =>
            onShowTransactions({
              id: child.id,
              type: child.type,
              name: childName,
              icon: child.icon,
              currencyId: parent.currencyId,
              parent: { id: parent.id, type: parent.type },
            })
          }
        >
          <span />
          <span className={`text-right tabular-nums ${LAST_CELL}`}>{childAmount}</span>
        </button>
      </div>
    )
  }

  const expenseRow = (element: BudgetElementDto, grouped?: { owner?: string }) => {
    const name = elementDisplayName(element.id, element.name, t)
    const isUncategorized = element.id === UNCATEGORIZED_ID
    const carry = carryOver(element)
    const figures = { budgeted: element.budgeted, spent: element.spent, available: displayAvailable(element), carry }
    const overspent = !isUncategorized && overBudget(figures, future)
    // the + adds the carry to this month's plan; with no plan there is nothing to add it to
    const carryText = isUncategorized || isZero(carry) ? null : `${fmt(carry, element.currencyId)}${element.budgeted === '' ? '' : ' +'}`
    const budgetText = isUncategorized || element.budgeted === '' ? EMPTY : fmt(element.budgeted, element.currencyId)
    const spentText = future ? EMPTY : fmt(element.spent, element.currencyId)
    const expandable = element.children.length > 0
    const open = !!unfolded[element.id]
    return (
      <div key={element.id}>
        <PhoneRow
          testId={`phone-row-${element.id}`}
          icon={element.icon}
          name={name}
          tag={tagOf(element.currencyId)}
          carry={carryText ? { text: carryText, negative: cmp(carry, '0') < 0 } : undefined}
          {...(isUncategorized ? { first: budgetText } : planFigure({ kind: 'expense', element }, element.budgeted, element.currencyId))}
          second={spentText}
          secondClass={overspent ? 'text-expense' : ''}
          // a row with nothing to measure against, or a month that has not happened
          // yet, still draws the empty track, as a budgeted row with nothing spent does;
          // an overspent row fills it, even when there was no budget to fill toward
          progress={isUncategorized ? null : future ? 0 : overspent ? 1 : (rowProgress(figures) ?? 0)}
          barClass={overspent ? 'bg-expense' : 'bg-muted-foreground/40'}
          commented={commented(element.id)}
          ariaLabel={t('budgets.page.phone.row_aria', {
            name,
            budget: `${carryText ? `${exact(carry, element.currencyId)}${element.budgeted === '' ? '' : ' +'} ` : ''}${isUncategorized || element.budgeted === '' ? EMPTY : exact(element.budgeted, element.currencyId)}`,
            spent: future ? EMPTY : exact(element.spent, element.currencyId),
          })}
          onOpen={() => onOpenSheet({ kind: 'expense', element })}
          toggle={expandable ? { open, onToggle: () => toggleElement(element.id) } : undefined}
          folderLike={isUncategorized}
          grouped={grouped}
          subline={showsDebtLine(element.debt, canPlanDebts) ? <ElementDebtLine debt={element.debt} canPlan={canPlanDebts} /> : undefined}
        />
        {expandable && open ? element.children.map((child) => childLine(child, child.spent, element, !!grouped)) : null}
      </div>
    )
  }

  // same-name tags (each partner's own) under one row with their sums; the row has
  // no sheet of its own, so its figures fold it too
  const tagGroup = (key: string, name: string, elements: BudgetElementDto[]) => {
    const { stats, currencyId } = tagGroupStats(elements, budget, makeBudgetExchange(budget, currencies))
    const open = !!unfolded[key]
    const overspent = overBudget(stats, future)
    const budgetText = fmt(stats.budgeted, currencyId)
    const spentText = future ? EMPTY : fmt(stats.spent, currencyId)
    const toggle = () => {
      if (!open) {
        trackEvent(METRICS.BUDGET_TAG_GROUP_EXPAND, { view: 'phone', tags: elements.length })
      }
      toggleElement(key)
    }
    return (
      <div key={key} data-testid={`phone-tag-group-${key}`}>
        <PhoneRow
          testId={`phone-tag-group-row-${key}`}
          icon="tag"
          name={name}
          tag={tagOf(currencyId)}
          first={budgetText}
          second={spentText}
          secondClass={overspent ? 'text-expense' : ''}
          progress={future ? 0 : overspent ? 1 : (rowProgress(stats) ?? 0)}
          barClass={overspent ? 'bg-expense' : 'bg-muted-foreground/40'}
          ariaLabel={t('budgets.page.phone.row_aria', { name, budget: exact(stats.budgeted, currencyId), spent: future ? EMPTY : exact(stats.spent, currencyId) })}
          onOpen={toggle}
          toggle={{ open, onToggle: toggle }}
          muted
        />
        {open
          ? elements.map((el) => expenseRow(el, { owner: (el.ownerUserId && accessById.get(el.ownerUserId)?.name) || undefined }))
          : null}
      </div>
    )
  }

  // a named folder folds on its line; folded, the line with its sums stays. The fold is
  // kept under the folder's own key, the one the Plan grid folds it by
  const folderCard = (key: string, foldKey: string, name: string | null, bucket: FolderBucket) => {
    const folded = name !== null && !!budgetFolds[foldKey]
    return (
      <Card
        key={key}
        testId={`phone-folder-${key}`}
        header={
          name !== null ? (
            <CardHeader
              name={name}
              first={fmt(bucket.stats.budgeted)}
              second={future ? EMPTY : fmt(bucket.stats.spent)}
              fold={{ folded, onToggle: () => toggleBudgetFold(foldKey) }}
            />
          ) : undefined
        }
      >
        {folded
          ? null
          : segmentTagGroups(bucket.elements, (el) => el, bucket === buckets.archive ? 'archived' : (bucket.folder?.id ?? null)).map((segment) =>
              segment.kind === 'row' ? expenseRow(segment.item) : tagGroup(segment.key, segment.name, segment.items),
            )}
      </Card>
    )
  }

  // income and savings fill toward their plan and turn green once it is met: unlike
  // spending, reaching the figure is the goal, so only the bar is coloured
  const planBar = (planned: string, actual: string) => ({
    progress: future ? 0 : (rowProgress({ budgeted: planned, spent: actual }) ?? 0),
    barClass: !future && cmp(planned, '0') > 0 && cmp(actual, planned) >= 0 ? 'bg-income' : 'bg-muted-foreground/40',
  })

  const incomeRow = (row: PlanCellFigures) => {
    const el = row.element
    const name = elementDisplayName(el.id, el.name, t)
    // income Uncategorized can never be planned: a dash, as on the desktop
    const isUncategorized = el.id === UNCATEGORIZED_ID
    const planned = isUncategorized || row.planned === '' ? EMPTY : fmt(row.planned, el.currencyId)
    const received = future ? EMPTY : fmt(row.actual, el.currencyId)
    const expandable = el.children.length > 0
    const open = expandable && !!unfolded[el.id]
    return (
      <div key={`${el.id}:${el.type}`}>
        <PhoneRow
          testId={`phone-income-row-${el.id}`}
          icon={el.icon}
          name={name}
          tag={tagOf(el.currencyId)}
          {...(isUncategorized ? { first: planned } : planFigure({ kind: 'plan', cell: row }, row.planned, el.currencyId))}
          second={received}
          {...(isUncategorized ? {} : planBar(row.planned, row.actual))}
          commented={commented(el.id)}
          ariaLabel={t('budgets.page.phone.income_row_aria', {
            name,
            planned: isUncategorized || row.planned === '' ? EMPTY : exact(row.planned, el.currencyId),
            received: future ? EMPTY : exact(row.actual, el.currencyId),
          })}
          onOpen={() => onOpenSheet({ kind: 'plan', cell: row })}
          toggle={expandable ? { open, onToggle: () => toggleElement(el.id) } : undefined}
          folderLike={isUncategorized}
        />
        {open && planMonth ? el.children.map((child) => childLine(child, child.cells[planMonth.index]?.actual ?? '0', el)) : null}
      </div>
    )
  }

  // the expense cards' labels: the folder-less rows are named only when there are
  // folders, Uncategorized stands alone, archived rows sit under Archived
  const incomeGroupName = (g: IncomeGroup, groups: IncomeGroup[]): string | null => {
    switch (g.kind) {
      case 'folder':
        return g.name
      case 'loose':
        return groups.some((o) => o.kind === 'folder') ? t('budgets.page.plan.menu.no_folder') : null
      case 'uncategorized':
        return null
      case 'archived':
        return t('budgets.page.budget.structure.in_archive')
    }
  }
  const incomeGroup = (g: IncomeGroup, groups: IncomeGroup[]) => {
    const groupName = incomeGroupName(g, groups)
    // income's own No folder and Archived groups fold apart from the expense ones
    const foldKey = g.kind === 'folder' ? g.id : `__income${g.id}`
    const folded = groupName !== null && !!budgetFolds[foldKey]
    return (
      <div key={g.id} data-testid={`phone-income-group-${g.id}`}>
        {groupName !== null ? (
          <CardHeader
            name={groupName}
            // an empty folder reads as dashes
            first={g.rows.length === 0 ? EMPTY : fmt(g.planned)}
            second={future || g.rows.length === 0 ? EMPTY : fmt(g.received)}
            fold={{ folded, onToggle: () => toggleBudgetFold(foldKey) }}
          />
        ) : null}
        {folded ? null : g.rows.map(incomeRow)}
      </div>
    )
  }

  const savingsRow = (row: BudgetSavingsElementDto) => {
    const saved = future ? EMPTY : fmt(row.spent, row.currencyId)
    return (
      <PhoneRow
        key={row.id}
        testId={`phone-savings-row-${row.id}`}
        icon={row.icon}
        name={row.name}
        tag={tagOf(row.currencyId)}
        {...planFigure({ kind: 'savings', row }, row.budgeted, row.currencyId)}
        second={saved}
        {...planBar(row.budgeted, row.spent)}
        commented={commented(row.id)}
        ariaLabel={t('budgets.page.phone.savings_row_aria', {
          name: row.name,
          planned: row.budgeted === '' ? EMPTY : exact(row.budgeted, row.currencyId),
          saved: future ? EMPTY : exact(row.spent, row.currencyId),
        })}
        onOpen={() => onOpenSheet({ kind: 'savings', row })}
      />
    )
  }

  const labelRow = (label: LabelSpendDto) => {
    const spent = future ? EMPTY : fmt(label.spent)
    return (
      <PhoneRow
        key={label.id}
        testId={`phone-label-${label.id}`}
        icon={label.icon}
        name={label.name}
        first={EMPTY}
        second={spent}
        ariaLabel={t('budgets.page.phone.child_aria', { name: label.name, spent: future ? EMPTY : exact(label.spent) })}
        onOpen={() => onOpenSheet({ kind: 'label', label })}
      />
    )
  }

  const exchangeFn = makeBudgetExchange(budget, currencies)
  const expenseTotals = budgetTotals(buckets)
  const savingsRows = [...(budget.structure.savings ?? [])].sort((a, b) => a.isArchived - b.isArchived || a.position - b.position)
  const savingsSum = savingsRows.length > 0 ? totalsWithSavings({ budgeted: '0', spent: '0', available: '0', carry: '0' }, budget, exchangeFn) : null
  // the card's own figures: they alone decide its fit
  const totalsFitKey = JSON.stringify([i18n.language, expenseTotals, savingsSum?.spent, planMonth?.income.received, planMonth?.transfersNet, planMonth?.savingsBalance, planMonth?.balance, future, currencyOf(null)?.fractionDigits])
  const labels = budget.structure.labels ?? []
  const labelsOpen = !!unfolded[REPORTING_TAGS_FOLD_ID]
  const incomeOpen = !!unfolded[INCOME_FOLD_ID]
  const savingsOpen = !!unfolded[SAVINGS_FOLD_ID]
  const hasFolders = buckets.withFolder.length > 0
  const showFlows = planMonth !== null || savingsSum !== null

  return (
    <div className="flex flex-col gap-3" data-testid="phone-month-view">
      {showFlows ? (
        // income and savings share one Planned · Actual heading, a card each with a
        // section line, folded by default, so the money coming in and set aside costs
        // two lines above the expenses; separate cards keep Savings from reading as
        // one of the income folders
        <>
          <SectionHeading testId="phone-heading-flows" name={currencyOf(base)?.code ?? ''} first={t('budgets.page.savings.planned')} second={t('budgets.page.phone.actual')} />
          <div className="flex flex-col gap-2" data-testid="phone-flows">
            {planMonth ? (
              <Card testId="phone-income-card">
                <SectionSummary
                  testId="phone-income-summary"
                  open={incomeOpen}
                  onToggle={() => toggleElement(INCOME_FOLD_ID)}
                  label={t('budgets.page.plan.section.income')}
                  first={fmt(planMonth.income.planned)}
                  second={future ? EMPTY : fmt(planMonth.income.received)}
                  firstTestId="phone-income-planned"
                  secondTestId="phone-income-received"
                />
                {incomeOpen ? planMonth.income.groups.map((g) => incomeGroup(g, planMonth.income.groups)) : null}
              </Card>
            ) : null}
            {savingsSum ? (
              <Card testId="phone-savings-card">
                <SectionSummary
                  testId="phone-savings-summary"
                  open={savingsOpen}
                  onToggle={() => toggleElement(SAVINGS_FOLD_ID)}
                  label={t('budgets.page.savings.title')}
                  first={fmt(savingsSum.budgeted)}
                  second={future ? EMPTY : fmt(savingsSum.spent)}
                />
                {savingsOpen ? savingsRows.map(savingsRow) : null}
              </Card>
            ) : null}
          </div>
        </>
      ) : null}
      <SectionHeading
        className={showFlows ? 'mt-3' : ''}
        testId="phone-heading-expenses"
        name={t('budgets.page.plan.totals.expenses')}
        first={t('budgets.page.budget.structure.tab.budgeted')}
        second={t('budgets.page.budget.structure.tab.spent')}
      />
      {buckets.withFolder.filter((b) => b.elements.length > 0).map((b) => folderCard(b.folder!.id, b.folder!.id, b.folder!.name, b))}
      {buckets.withoutFolder.elements.length > 0
        ? folderCard('__no_folder__', '__no_folder__', hasFolders ? t('budgets.page.plan.menu.no_folder') : null, buckets.withoutFolder)
        : null}
      {buckets.uncategorized.elements.length > 0 ? folderCard('__uncategorized__', '__uncategorized__', null, buckets.uncategorized) : null}
      {buckets.archive.elements.length > 0 ? folderCard('__archive__', 'archived', t('budgets.page.budget.structure.in_archive'), buckets.archive) : null}
      <Card testId="phone-labels">
          <button
            type="button"
            aria-expanded={labelsOpen}
            onClick={() => toggleElement(REPORTING_TAGS_FOLD_ID)}
            className="flex min-h-11 w-full items-center gap-2 rounded-md px-2 py-2 text-left text-sm font-medium"
          >
            {labelsOpen ? <ChevronDown className="size-4 shrink-0 text-muted-foreground" /> : <ChevronRight className="size-4 shrink-0 text-muted-foreground" />}
            {t('budgets.page.budget.structure.labels.heading')}
          </button>
          {labelsOpen && labels.length === 0 ? (
            <p className="px-2 pb-2 text-xs text-muted-foreground" data-testid="phone-labels-empty">
              {t('budgets.page.budget.structure.labels.empty')}
            </p>
          ) : labelsOpen ? (
            labels.map(labelRow)
          ) : null}
        </Card>


      <MonthFit contentKey={totalsFitKey} columns={NO_COLUMNS} nameFloor="0px" compactNameFloor="0px" isolated>
        <PhoneTotals base={currencyOf(null)} expenseTotals={expenseTotals} planMonth={planMonth} savingsSum={savingsSum} future={future} />
      </MonthFit>
    </div>
  )
}
