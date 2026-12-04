import type { ReactElement, ReactNode } from 'react'
import { ChevronDown, ChevronRight, Info } from 'lucide-react'
import { PendingLimitMark } from '@/features/pendingWrites/NotSavedIcon'
import { useTranslation } from 'react-i18next'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { EntityIcon } from '@/components/EntityIcon'
import { cmp, isZero } from '@/lib/decimal'
import { useCellMoney, useExactTitle } from './cellMoney'
import { pluralPick } from '@/lib/plural'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { BudgetChildElementDto, BudgetDto, BudgetElementDto, LabelSpendDto } from '@/api/dto/budget'
import { UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { CurrencyDto } from '@/api/dto/currency'
import type { UserDto } from '@/api/dto/user'
import { useCurrencies } from '@/features/currencies/queries'
import { COMMENT_ANCHOR_ATTR, commentAnchorOf } from './cellDom'
import { isEnvelopeType } from './elementEdit'
import type { BudgetBuckets, BucketStats, FolderBucket } from './budgetMath'
import { budgetTotals, carryOver, displayAvailable, elementDisplayName, makeBudgetExchange, nothingToShow, overBudget, tagGroupStats } from './budgetMath'
import { REPORTING_TAGS_FOLD_ID, useBudgetPeriodStore } from './budgetStore'
import type { BudgetTransactionsTarget } from './BudgetTransactionsDialog'
import { ActionsSpacer, CurrencyTag, Dash, FolderLine, MonthSectionHeader, PlanDash, RowMenu } from './monthLines'
import type { MenuAction } from './monthLayout'
import { CHILD_INDENT, FIRST_COL, FOLD_LINE, foldOnLineClick, FOLDER_INDENT, groupedLevel, LINE, NAME_COL, ROW_INDENT, RowLevelContext, SECOND_COL, THIRD_COL, useRowLevel } from './monthLayout'
import { segmentTagGroups } from './tagGroups'
import { sheetPlanHint } from './phoneMonth'
import type { PlanHint } from './planHint'
import { planHintClass } from './planHint'
import { periodOf, periodStartDayOf } from './period'
import { ElementDebtLine } from './debtRow'
import { showsDebtLine } from './debtSummary'

export interface ElementRowExtras {
  /** the budget cell contents (set-limit editor) — defaults to a plain value */
  renderBudgetCell?: (element: BudgetElementDto, hint: PlanHint) => ReactNode
  /** the entry point of a cell without `renderBudgetCell` that is not editable
   *  here (non-editable role, an archived element, or a read-only section): the
   *  plain budgeted value opens the cell's thread */
  onBudgetCellComments?: (element: BudgetElementDto, anchor: HTMLElement) => void
  /** touch viewports: the budgeted amount opens the item sheet; wins over
   *  `renderBudgetCell` and `onBudgetCellComments` */
  onBudgetCellDetails?: (element: BudgetElementDto) => void
  /** wraps the budgeted cell (hover preview, Shift+F2) */
  wrapBudgetCell?: (element: BudgetElementDto, cell: ReactElement) => ReactNode
  /** the comment-marker overlay for the budgeted cell — absolutely positioned by
   *  the caller; returns null/undefined for a cell with no comments */
  renderBudgetCellMarker?: (element: BudgetElementDto) => ReactNode
  /** trailing actions (edit-mode menus, drag handle) */
  renderActions?: (element: BudgetElementDto, bucket: FolderBucket) => ReactNode
  renderRowWrapper?: (element: BudgetElementDto, bucket: FolderBucket, row: ReactNode) => ReactNode
  /** wraps a category inside an unfolded envelope (its drag grip) */
  wrapChild?: (child: BudgetChildElementDto, parent: BudgetElementDto, node: ReactNode) => ReactNode
  /** wraps an unfolded envelope's category list (its drop zone) */
  wrapChildren?: (parent: BudgetElementDto, node: ReactNode) => ReactNode
  /** the ⋮ menu of a category inside an unfolded envelope */
  childMenu?: (child: BudgetChildElementDto, parent: BudgetElementDto) => MenuAction[] | undefined
  /** a folded envelope's own drop zone, inside its row */
  envelopeHeadDrop?: (element: BudgetElementDto) => ReactNode
  onSpentClick?: (target: BudgetTransactionsTarget) => void
  /** the row's ⋮ menu, shown on hover */
  rowMenu?: (element: BudgetElementDto) => MenuAction[] | undefined
}

interface BudgetTableProps extends ElementRowExtras {
  budget: BudgetDto
  buckets: BudgetBuckets
  /** the month `budget` really holds, which a month switch can leave behind the selected one */
  dataPeriod: string
  /** a month that has not started: Spent reads as a dash and nothing turns red */
  future?: boolean
  /** the caller renders BudgetTotals itself (below the Savings block) */
  hideTotals?: boolean
  /** folder actions, right after the folder's name (edit mode) */
  renderFolderActions?: (bucket: FolderBucket, index: number, total: number) => ReactNode
  /** wraps folder/no-folder sections (dnd droppables in edit mode) */
  sectionWrapper?: (bucket: FolderBucket, sectionKey: string, node: ReactNode) => ReactNode
  /** the element being dragged: it renders collapsed */
  collapsedElementId?: string | null
  /** a drag is in progress: an empty No folder shows, as the drop target for
   *  taking an element out of its folder or envelope */
  showEmptyNoFolder?: boolean
  /** a FOLDER drag is in progress: sections render header-only */
  hideContents?: boolean
  /** folder drag handle, rendered before the folder name (edit mode) */
  renderFolderHandle?: (bucket: FolderBucket) => ReactNode
  /** a folder line's ⋮ menu (real folders and No folder) */
  folderMenu?: (bucket: FolderBucket) => MenuAction[] | undefined
  /** a label's ⋮ menu */
  labelMenu?: (label: LabelSpendDto) => MenuAction[] | undefined
  /** the Expenses line's ⋮ menu */
  sectionMenu?: MenuAction[]
  /** the caller plans in the unarchived budget, online: a debt not set up offers Finish setup */
  canPlanDebts?: boolean
}

/* an expense row's Available: a green pill while money is left, red once it runs out */
function AvailablePill({ available, currency }: { available: string; currency: CurrencyDto | undefined }) {
  const fmt = useCellMoney()
  const exactTitle = useExactTitle()
  return (
    <span
      title={exactTitle(available, currency)}
      data-testid="available-pill"
      data-pill=""
      className={`inline-flex items-center rounded-full px-2 py-0.5 text-sm font-medium tabular-nums ${
        cmp(available, '0') >= 0 ? 'bg-income/10 text-income' : 'bg-expense/10 text-expense'
      }`}
    >
      {fmt(available, currency)}
    </span>
  )
}

/* An explanation available on demand. Kept out of any collapsible trigger:
   explaining a block must never fold it. */
export function InfoNote({ text, testId }: { text: string; testId: string }) {
  const { t } = useTranslation()
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className="shrink-0 text-muted-foreground hover:text-foreground"
          aria-label={t('common.button.info.label')}
          title={t('common.button.info.label')}
        >
          <Info className="size-3.5" />
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-72 text-xs text-muted-foreground" data-testid={testId}>
        {text}
      </PopoverContent>
    </Popover>
  )
}

/** what earlier months left, read-only, right before the budget: "530.00 + 700.00" */
function CarryLeadIn({ carry, text, testId, currency }: { carry: string; text: string; testId: string; currency: CurrencyDto | undefined }) {
  const { t } = useTranslation()
  const exact = useExactTitle()(carry, currency)
  return (
    <span
      data-testid={testId}
      title={`${exact ? `${exact}. ` : ''}${t('budgets.page.budget.structure.carry_over_hint')}`}
      className={`shrink-0 text-[13px] ${cmp(carry, '0') < 0 ? 'text-expense' : 'text-muted-foreground'}`}
    >
      {text}
    </span>
  )
}

function ElementRow({
  element,
  bucket,
  budget,
  currencies,
  accessById,
  extras,
  dataPeriod,
  actionsColumn = false,
  hideChildren = false,
  future = false,
  ownerHint,
  canPlanDebts = false,
}: {
  element: BudgetElementDto
  bucket: FolderBucket
  budget: BudgetDto
  currencies: CurrencyDto[]
  accessById: Map<string, UserDto>
  extras: ElementRowExtras
  dataPeriod: string
  /** the table renders an actions column (edit mode): rows without their own actions pad it */
  actionsColumn?: boolean
  hideChildren?: boolean
  future?: boolean
  /** a tag in a same-name group: whose tag it is, since the names match */
  ownerHint?: string
  canPlanDebts?: boolean
}) {
  const { t } = useTranslation()
  const level = useRowLevel()
  const unfolded = useBudgetPeriodStore((s) => !!s.unfoldedElements[element.id]) && !hideChildren
  const toggleElement = useBudgetPeriodStore((s) => s.toggleElement)

  const currencyId = element.currencyId ?? budget.meta.currencyId
  const currency = currencies.find((c) => c.id === currencyId)
  const available = displayAvailable(element)
  const carry = carryOver(element)
  // an envelope unfolds even while empty: its list is where a category is dropped
  const expandable = element.children.length > 0 || isEnvelopeType(element.type)
  const fmt = useCellMoney()
  const showTransactionsTitle = t('budgets.page.budget.structure.element.action.show_transactions')
  const displayName = elementDisplayName(element.id, element.name, t)
  // categoryless spending can never be budgeted: those columns read as a dash
  const isUncategorized = element.id === UNCATEGORIZED_ID
  // the + adds the carry to this month's plan; with no plan there is nothing to add it to
  const carryText = isUncategorized || isZero(carry) ? null : `${fmt(carry, currency)}${element.budgeted === '' ? '' : ' +'}`
  // red marks a problem only: this month spent more than its budget and what earlier
  // months left does not cover it
  const overspent = !isUncategorized && overBudget({ budgeted: element.budgeted, spent: element.spent, available }, future)
  const blank = isUncategorized || nothingToShow({ budgeted: element.budgeted, spent: element.spent, available })
  // Uncategorized sits among the folders and reads like one: a folder line's step,
  // height and type, with no icon
  const size = isUncategorized ? '' : 'text-[15px]'
  const startDay = periodStartDayOf(budget.meta)
  // filters.periodStart is the period's first day; the hint wants its key
  const hint = sheetPlanHint({ kind: 'expense', element }, { month: periodOf(budget.filters.periodStart.slice(0, 10), startDay), startDay })
  const hintClass = planHintClass(hint)
  // no plan set reads as a dash; a plan of 0 shows its 0
  const plannedText = element.budgeted === '' ? <PlanDash /> : fmt(element.budgeted, currency)

  const spentCell = (target: BudgetTransactionsTarget, spent: string, danger: boolean) => {
    if (future) {
      return <Dash />
    }
    const color = danger ? 'text-expense' : 'text-muted-foreground'
    return extras.onSpentClick ? (
      <button
        type="button"
        title={showTransactionsTitle}
        aria-label={`transactions ${target.name}`}
        className={`tabular-nums underline-offset-2 hover:text-foreground hover:underline ${color}`}
        onClick={() => extras.onSpentClick!(target)}
      >
        {fmt(spent, currency)}
      </button>
    ) : (
      <span className={`tabular-nums ${color}`}>{fmt(spent, currency)}</span>
    )
  }

  const Chevron = unfolded ? ChevronDown : ChevronRight
  const name = (
    <>
      {expandable ? <Chevron className="size-3.5 shrink-0 text-muted-foreground" /> : <span className="w-3.5 shrink-0" />}
      {isUncategorized ? null : <EntityIcon name={element.icon} className="text-lg text-muted-foreground" />}
      <span className={`truncate ${size}`} title={displayName}>
        {displayName}
      </span>
      {ownerHint ? <span className="shrink-0 truncate text-xs text-muted-foreground">{ownerHint}</span> : null}
      {currencyId !== budget.meta.currencyId && currency ? <CurrencyTag code={currency.code} /> : null}
      {isUncategorized ? <InfoNote text={t('budgets.page.budget.structure.uncategorized.info')} testId="budget-uncategorized-info-note" /> : null}
    </>
  )

  const budgetCell = (() => {
    const cell = (
      <span {...{ [COMMENT_ANCHOR_ATTR]: '' }} className={`group/cell relative ${FIRST_COL} ${size}`} data-testid="cell-budgeted">
        {carryText !== null ? <CarryLeadIn carry={carry} text={carryText} testId="cell-carry" currency={currency} /> : null}
        <span className="shrink-0">
          {isUncategorized ? (
            <Dash />
          ) : extras.onBudgetCellDetails ? (
            <button
              type="button"
              className={`w-full min-w-12 text-right underline-offset-2 hover:underline ${hintClass}`}
              aria-label={`details ${displayName}`}
              onClick={() => extras.onBudgetCellDetails!(element)}
            >
              {plannedText}
            </button>
          ) : extras.renderBudgetCell ? (
            extras.renderBudgetCell(element, hint)
          ) : extras.onBudgetCellComments ? (
            <button
              type="button"
              className={`w-full min-w-12 text-right underline-offset-2 hover:underline ${hintClass}`}
              aria-label={`comments ${displayName}`}
              onClick={(e) => extras.onBudgetCellComments!(element, commentAnchorOf(e.currentTarget))}
            >
              {plannedText}
            </button>
          ) : (
            <span data-testid="plan-figure" className={hintClass}>
              {plannedText}
            </span>
          )}
        </span>
        {isUncategorized ? null : <PendingLimitMark budgetId={budget.meta.id} elementId={element.id} period={dataPeriod} className="ml-1" />}
        {extras.renderBudgetCellMarker?.(element)}
      </span>
    )
    return !isUncategorized && extras.wrapBudgetCell ? extras.wrapBudgetCell(element, cell) : cell
  })()

  const childList = (
    <div className="pb-1" data-testid={`children-${element.id}`}>
      {element.children.length === 0 ? (
        <p className={`${CHILD_INDENT[level]} px-2 py-1 text-xs text-muted-foreground`}>{t('budgets.page.budget.structure.empty_envelope.note')}</p>
      ) : null}
      {element.children.map((child) => {
        const owner = accessById.size > 1 && child.ownerUserId ? accessById.get(child.ownerUserId) : undefined
        const childDisplayName = elementDisplayName(child.id, child.name, t)
        const line = (
          <div
            key={child.id}
            className={`group ${LINE} ${CHILD_INDENT[level]} min-h-8 rounded-md py-1 text-sm text-muted-foreground hover:bg-accent/50`}
            data-testid={`child-${child.id}`}
          >
            <span className={NAME_COL}>
              <EntityIcon name={child.icon} className="text-lg" />
              <span className="truncate" title={childDisplayName}>
                {childDisplayName}
              </span>
            </span>
            <RowMenu name={childDisplayName} actions={isEnvelopeType(element.type) ? extras.childMenu?.(child, element) : undefined} />
            {/* owner sits in the budget column, flush under the amounts; row hover only (multi-user budgets) */}
            <span className={`${FIRST_COL} truncate text-xs text-muted-foreground/60 opacity-0 group-hover:opacity-100`}>{owner?.name}</span>
            <span data-testid="child-spent" className={SECOND_COL}>
              {spentCell(
                { id: child.id, type: child.type, name: childDisplayName, icon: child.icon, currencyId: element.currencyId, parent: { id: element.id, type: element.type } },
                child.spent,
                false,
              )}
            </span>
            <span className={THIRD_COL} />
            {actionsColumn ? <ActionsSpacer /> : null}
          </div>
        )
        return extras.wrapChild ? <div key={child.id}>{extras.wrapChild(child, element, line)}</div> : line
      })}
    </div>
  )

  const row = (
    <div className="flex flex-col" data-testid={`element-${element.id}`}>
      <div data-testid={`element-row-${element.id}`} className="relative rounded-md hover:bg-accent/50">
        <div
          className={`${LINE} relative ${isUncategorized ? `${FOLDER_INDENT} min-h-9 text-sm text-muted-foreground` : `${ROW_INDENT[level]} min-h-10 py-1.5`}`}
        >
          {expandable ? (
            <button
              type="button"
              className={`${NAME_COL} text-left`}
              aria-expanded={unfolded}
              title={t(unfolded ? 'common.button.collapse.label' : 'common.button.expand.label')}
              onClick={() => toggleElement(element.id)}
            >
              {name}
            </button>
          ) : (
            // a folder line's chevron-to-name gap, so the name lines up with the folders'
            <span className={`${NAME_COL} ${isUncategorized ? 'gap-1.5!' : ''}`}>{name}</span>
          )}
          <RowMenu name={displayName} actions={extras.rowMenu?.(element)} />
          {budgetCell}
          <span data-testid="cell-spent" className={`${SECOND_COL} ${size}`}>
            {spentCell({ id: element.id, type: element.type, name: displayName, icon: element.icon, currencyId: element.currencyId }, element.spent, overspent)}
          </span>
          <span data-testid="cell-available" className={`${THIRD_COL} ${size} ${blank ? 'text-muted-foreground' : ''}`}>
            {blank ? <Dash /> : <AvailablePill available={available} currency={currency} />}
          </span>
          {extras.renderActions ? extras.renderActions(element, bucket) : actionsColumn ? <ActionsSpacer /> : null}
          {extras.envelopeHeadDrop && isEnvelopeType(element.type) && !unfolded ? extras.envelopeHeadDrop(element) : null}
        </div>
        {/* under the name, past the chevron and icon, so it reads as part of the row */}
        {showsDebtLine(element.debt, canPlanDebts) ? (
          <div className={ROW_INDENT[level]}>
            <ElementDebtLine debt={element.debt} canPlan={canPlanDebts} className="-mt-1.5 pr-2.5 pb-1.5 pl-14" />
          </div>
        ) : null}
      </div>
      {expandable && unfolded ? (extras.wrapChildren ? extras.wrapChildren(element, childList) : childList) : null}
    </div>
  )

  return extras.renderRowWrapper ? <>{extras.renderRowWrapper(element, bucket, row)}</> : row
}

/** Same-name tags (each partner's own "Travel") under one line carrying their sums.
 *  The line has no limit of its own: each tag keeps its own, on its row below. */
function TagGroupRow({
  groupKey,
  name,
  elements,
  budget,
  currencies,
  actionsColumn,
  future,
  children,
}: {
  groupKey: string
  name: string
  elements: BudgetElementDto[]
  budget: BudgetDto
  currencies: CurrencyDto[]
  actionsColumn: boolean
  future: boolean
  children: ReactNode
}) {
  const { t, i18n } = useTranslation()
  const level = useRowLevel()
  const open = useBudgetPeriodStore((s) => !!s.unfoldedElements[groupKey])
  const toggleElement = useBudgetPeriodStore((s) => s.toggleElement)
  const { stats, currencyId } = tagGroupStats(elements, budget, makeBudgetExchange(budget, currencies))
  const currency = currencies.find((c) => c.id === currencyId)
  const fmt = useCellMoney()
  const overspent = overBudget(stats, future)
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <div className="flex flex-col" data-testid={`tag-group-${groupKey}`}>
      <div className={`${LINE} ${ROW_INDENT[level]} relative min-h-10 rounded-md py-1.5 hover:bg-accent/50`}>
        <button
          type="button"
          className={`${NAME_COL} text-left`}
          aria-expanded={open}
          title={t(open ? 'common.button.collapse.label' : 'common.button.expand.label')}
          onClick={() => {
            if (!open) {
              trackEvent(METRICS.BUDGET_TAG_GROUP_EXPAND, { view: 'budget', tags: elements.length })
            }
            toggleElement(groupKey)
          }}
        >
          <Chevron className="size-3.5 shrink-0 text-muted-foreground" />
          <EntityIcon name="tag" className="text-lg text-muted-foreground" />
          <span className="truncate text-[15px] text-muted-foreground" title={name}>
            {name}
          </span>
          <span className="shrink-0 text-xs text-muted-foreground">{pluralPick(t('budgets.page.budget.structure.tag_group.count'), elements.length, i18n.language)}</span>
          {currencyId !== budget.meta.currencyId && currency ? <CurrencyTag code={currency.code} /> : null}
        </button>
        {/* a sum, not a row of its own: grey like a folder line, red only where the
            tags together overspent */}
        <span className={`${FIRST_COL} text-[15px] text-muted-foreground`} data-testid="tag-group-budgeted">
          {!isZero(stats.carry) ? <CarryLeadIn carry={stats.carry} text={`${fmt(stats.carry, currency)} +`} testId="tag-group-carry" currency={currency} /> : null}
          <span className="shrink-0">{fmt(stats.budgeted, currency)}</span>
        </span>
        <span className={`${SECOND_COL} text-[15px] tabular-nums ${overspent ? 'text-expense' : 'text-muted-foreground'}`} data-testid="tag-group-spent">
          {future ? <Dash /> : fmt(stats.spent, currency)}
        </span>
        <span className={`${THIRD_COL} text-[15px] tabular-nums ${overspent ? 'text-expense' : 'text-muted-foreground'}`} data-testid="tag-group-available">
          {nothingToShow(stats) ? <Dash /> : fmt(stats.available, currency)}
        </span>
        {actionsColumn ? <ActionsSpacer /> : null}
      </div>
      {open ? <RowLevelContext.Provider value={groupedLevel(level)}>{children}</RowLevelContext.Provider> : null}
    </div>
  )
}

/** one label: the row columns, with the amount under Spent — a label has
 *  only one amount, so Budget and Available read as dashes */
function LabelRow({
  label,
  currency,
  future,
  onLabelClick,
  menu,
}: {
  label: LabelSpendDto
  currency: CurrencyDto | undefined
  future: boolean
  onLabelClick?: (target: BudgetTransactionsTarget) => void
  menu?: MenuAction[]
}) {
  const { t } = useTranslation()
  const fmt = useCellMoney()
  const level = useRowLevel()
  const unfolded = useBudgetPeriodStore((s) => !!s.unfoldedElements[label.id])
  const toggleElement = useBudgetPeriodStore((s) => s.toggleElement)

  const children = label.children ?? []
  const expandable = children.length > 0
  const showTransactionsTitle = t('budgets.page.budget.structure.element.action.show_transactions')
  const Chevron = unfolded ? ChevronDown : ChevronRight

  const spentCell = (target: BudgetTransactionsTarget, spent: string) =>
    future ? (
      <Dash />
    ) : onLabelClick ? (
      <button
        type="button"
        title={showTransactionsTitle}
        aria-label={`transactions ${target.name}`}
        className="tabular-nums text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
        onClick={() => onLabelClick(target)}
      >
        {fmt(spent, currency)}
      </button>
    ) : (
      <span className="tabular-nums text-muted-foreground">{fmt(spent, currency)}</span>
    )

  const name = (
    <>
      {expandable ? <Chevron className="size-3.5 shrink-0 text-muted-foreground" /> : <span className="w-3.5 shrink-0" />}
      <EntityIcon name={label.icon} className="text-lg text-muted-foreground" />
      <span className={`truncate text-[15px] ${label.isArchived === 1 ? 'text-muted-foreground' : ''}`} title={label.name}>
        {label.name}
      </span>
    </>
  )

  return (
    <li className="flex flex-col" data-testid={`budget-label-${label.id}`}>
      <div className={`${LINE} ${ROW_INDENT[level]} relative min-h-10 rounded-md py-1.5 hover:bg-accent/50`}>
        {expandable ? (
          <button
            type="button"
            className={`${NAME_COL} text-left`}
            aria-expanded={unfolded}
            title={t(unfolded ? 'common.button.collapse.label' : 'common.button.expand.label')}
            onClick={() => toggleElement(label.id)}
          >
            {name}
          </button>
        ) : (
          <span className={NAME_COL}>{name}</span>
        )}
        <RowMenu name={label.name} actions={menu} />
        <span className={`${FIRST_COL} text-[15px]`}>
          <Dash />
        </span>
        <span className={`${SECOND_COL} text-[15px]`}>
          {spentCell({ id: label.id, type: 'label', name: label.name, icon: label.icon, currencyId: null }, label.spent)}
        </span>
        <span className={`${THIRD_COL} text-[15px]`}>
          <Dash />
        </span>
      </div>
      {expandable && unfolded ? (
        <ul className="pb-1">
          {children.map((child) => {
            const childDisplayName = elementDisplayName(child.id, child.name, t)
            return (
              <li
                key={child.id}
                className={`${LINE} ${CHILD_INDENT[level]} min-h-8 rounded-md py-1 text-sm text-muted-foreground hover:bg-accent/50`}
                data-testid={`label-child-${child.id}`}
              >
                <span className={NAME_COL}>
                  <EntityIcon name={child.icon} className="text-lg" />
                  <span className="truncate" title={childDisplayName}>
                    {childDisplayName}
                  </span>
                </span>
                <span className={FIRST_COL} />
                <span className={SECOND_COL}>
                  {spentCell(
                    {
                      id: child.id,
                      type: child.type,
                      name: childDisplayName,
                      icon: child.icon,
                      currencyId: null,
                      // the child is this category's slice of THIS tag, not the
                      // whole category: the drill-down must filter by both
                      parent: { id: label.id, type: 'label' },
                    },
                    child.spent,
                  )}
                </span>
                <span className={THIRD_COL} />
              </li>
            )
          })}
        </ul>
      ) : null}
    </li>
  )
}

function LabelsFolder({
  labels,
  currency,
  future,
  actionsColumn,
  onLabelClick,
  labelMenu,
}: {
  labels: LabelSpendDto[]
  currency: CurrencyDto | undefined
  future: boolean
  actionsColumn: boolean
  onLabelClick?: (target: BudgetTransactionsTarget) => void
  labelMenu?: (label: LabelSpendDto) => MenuAction[] | undefined
}) {
  const { t } = useTranslation()
  const open = useBudgetPeriodStore((s) => !!s.unfoldedElements[REPORTING_TAGS_FOLD_ID])
  const toggleElement = useBudgetPeriodStore((s) => s.toggleElement)
  const Chevron = open ? ChevronDown : ChevronRight

  return (
    <section data-testid="budget-labels-section">
      <div
        className={`${LINE} ${FOLD_LINE} ${FOLDER_INDENT} min-h-9 text-sm text-muted-foreground`}
        onClick={foldOnLineClick(() => toggleElement(REPORTING_TAGS_FOLD_ID))}
      >
        <button
          type="button"
          data-fold=""
          className="flex min-w-0 items-center gap-1.5 py-1 text-left"
          aria-expanded={open}
          title={t(open ? 'common.button.collapse.label' : 'common.button.expand.label')}
        >
          <Chevron className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate" data-testid="budget-labels-heading">
            {t('budgets.page.budget.structure.labels.heading')}
          </span>
        </button>
        <InfoNote text={t('budgets.page.budget.structure.labels.info')} testId="budget-labels-info-note" />
        <span className="flex-1" />
        {actionsColumn ? <ActionsSpacer /> : null}
      </div>
      {open && labels.length === 0 ? (
        <p className={`${ROW_INDENT['in-folder']} px-2 py-1 text-xs text-muted-foreground`} data-testid="budget-labels-empty">
          {t('budgets.page.budget.structure.labels.empty')}
        </p>
      ) : open ? (
        <ul>
          {labels.map((label) => (
            <LabelRow key={label.id} label={label} currency={currency} future={future} onLabelClick={onLabelClick} menu={labelMenu?.(label)} />
          ))}
        </ul>
      ) : null}
    </section>
  )
}

/** a folder's sums, in the row columns: muted, and red only where the folder as a
 *  whole overspent */
function folderSums(
  stats: BucketStats,
  currency: CurrencyDto | undefined,
  future: boolean,
  fmt: (amount: string, currency: CurrencyDto | undefined) => string,
): [ReactNode, ReactNode, ReactNode] {
  const danger = overBudget(stats, future)
  return [
    fmt(stats.budgeted, currency),
    future ? <Dash key="dash-452-1" /> : <span key="spent" className={danger ? 'text-expense' : ''}>{fmt(stats.spent, currency)}</span>,
    nothingToShow(stats) ? <Dash key="dash-453-1" /> : <span key="available" className={danger ? 'text-expense' : ''}>{fmt(stats.available, currency)}</span>,
  ]
}

export function BudgetTable({
  budget,
  buckets,
  dataPeriod,
  future = false,
  renderFolderActions,
  renderFolderHandle,
  sectionWrapper,
  collapsedElementId,
  showEmptyNoFolder = false,
  hideContents,
  hideTotals,
  folderMenu,
  labelMenu,
  sectionMenu,
  canPlanDebts = false,
  ...extras
}: BudgetTableProps) {
  const { t } = useTranslation()
  const { data: currencies = [] } = useCurrencies()
  const budgetCurrency = currencies.find((c) => c.id === budget.meta.currencyId)
  const totals = budgetTotals(buckets)
  const actionsColumn = !!extras.renderActions
  const accessById = new Map(budget.meta.access.map((a) => [a.user.id, a.user]))
  const labels = budget.structure.labels ?? []
  const folded = useBudgetPeriodStore((s) => !!s.budgetFolds.expense)
  const budgetFolds = useBudgetPeriodStore((s) => s.budgetFolds)
  const toggleBudgetFold = useBudgetPeriodStore((s) => s.toggleBudgetFold)

  const realFolders = buckets.withFolder
  // fold keys: a folder's own id (the Plan grid's), '__no_folder__', and 'archived'
  // (the Plan grid's Archived band)
  const sections: { key: string; foldKey: string; name: string; bucket: FolderBucket; folderIndex: number | null }[] = [
    ...realFolders.map((bucket, index) => ({ key: bucket.folder!.id, foldKey: bucket.folder!.id, name: bucket.folder!.name, bucket, folderIndex: index })),
    { key: '__no_folder__', foldKey: '__no_folder__', name: t('budgets.page.plan.menu.no_folder'), bucket: buckets.withoutFolder, folderIndex: null },
    { key: '__uncategorized__', foldKey: '__uncategorized__', name: t('common.uncategorized'), bucket: buckets.uncategorized, folderIndex: null },
    { key: '__archive__', foldKey: 'archived', name: t('budgets.page.budget.structure.in_archive'), bucket: buckets.archive, folderIndex: null },
  ]
  const fmt = useCellMoney()

  const elementRow = (element: BudgetElementDto, bucket: FolderBucket, rowExtras: ElementRowExtras, ownerHint?: string) => (
    <ElementRow
      key={element.id}
      element={element}
      bucket={bucket}
      budget={budget}
      currencies={currencies}
      accessById={accessById}
      extras={rowExtras}
      dataPeriod={dataPeriod}
      actionsColumn={actionsColumn}
      hideChildren={collapsedElementId === element.id}
      future={future}
      ownerHint={ownerHint}
      canPlanDebts={canPlanDebts}
    />
  )
  const rowsOf = (bucket: FolderBucket, rowExtras: ElementRowExtras) =>
    segmentTagGroups(bucket.elements, (el) => el, bucket === buckets.archive ? 'archived' : (bucket.folder?.id ?? null)).map((segment) =>
      segment.kind === 'row' ? (
        elementRow(segment.item, bucket, rowExtras)
      ) : (
        <TagGroupRow
          key={segment.key}
          groupKey={segment.key}
          name={segment.name}
          elements={segment.items}
          budget={budget}
          currencies={currencies}
          actionsColumn={actionsColumn}
          future={future}
        >
          {segment.items.map((el) => elementRow(el, bucket, rowExtras, (el.ownerUserId && accessById.get(el.ownerUserId)?.name) || undefined))}
        </TagGroupRow>
      ),
    )

  return (
    <div className="flex flex-col border-t pt-1" data-testid="budget-table">
      <MonthSectionHeader
        foldKey="expense"
        testId="column-headers"
        label={t('budgets.page.plan.section.expenses')}
        headings={[t('budgets.page.budget.structure.tab.budgeted'), t('budgets.page.budget.structure.tab.spent'), t('budgets.page.budget.structure.tab.available')]}
        sums={[
          fmt(totals.budgeted, budgetCurrency),
          future ? <Dash key="dash-516-1" /> : fmt(totals.spent, budgetCurrency),
          nothingToShow(totals) ? <Dash key="dash-517-1" /> : fmt(totals.available, budgetCurrency),
        ]}
        actionsColumn={actionsColumn}
        menu={sectionMenu}
      />

      {folded
        ? null
        : sections.flatMap((section) => {
            // archive and uncategorized are read-only: no drag handle, no folder
            // actions, never a drop container
            const isReadOnlySection = section.key === '__archive__' || section.key === '__uncategorized__'
            // Uncategorized is a single fixed row, not a group: it renders flat,
            // with no line of its own, so the label appears once
            if (section.key === '__uncategorized__') {
              if (section.bucket.elements.length === 0) {
                return []
              }
              return [
                <section key={section.key} className="pt-1" data-testid={`budget-folder-${section.name}`}>
                  <RowLevelContext.Provider value="top">
                    {rowsOf(section.bucket, { onSpentClick: extras.onSpentClick, rowMenu: extras.rowMenu })}
                  </RowLevelContext.Provider>
                </section>,
              ]
            }
            if (section.bucket.elements.length === 0 && section.folderIndex === null) {
              // both read-only sections hide when they have nothing to show; the
              // empty No folder survives only as a drop target, while a drag is
              // in progress (or in the folder-actions edit mode)
              if (isReadOnlySection || realFolders.length === 0 || !(renderFolderActions || showEmptyNoFolder)) {
                return []
              }
            }
            // without real folders the folder-less rows need no line naming them
            const named = section.key !== '__no_folder__' || realFolders.length > 0 || !!renderFolderActions
            const sectionFolded = named && !!budgetFolds[section.foldKey]
            const rowExtras: ElementRowExtras = isReadOnlySection
              ? {
                  onSpentClick: extras.onSpentClick,
                  // an individually-archived element keeps its thread (marker and
                  // new comments) and its limit editing, so its history can be
                  // corrected; drag and folder actions stay off. This branch is
                  // reached only by the Archive section (Uncategorized returns
                  // earlier, above, with its own fixed extras)
                  renderBudgetCell: extras.renderBudgetCell,
                  renderBudgetCellMarker: extras.renderBudgetCellMarker,
                  onBudgetCellComments: extras.onBudgetCellComments,
                  onBudgetCellDetails: extras.onBudgetCellDetails,
                  wrapBudgetCell: extras.wrapBudgetCell,
                  rowMenu: extras.rowMenu,
                }
              : extras
            const sectionNode = (
              <section key={section.key} className="pt-1" data-testid={`budget-folder-${section.name}`}>
                {named ? (
                  <FolderLine
                    name={section.name}
                    folded={sectionFolded}
                    onToggle={() => toggleBudgetFold(section.foldKey)}
                    sums={section.bucket.elements.length > 0 ? folderSums(section.bucket.stats, budgetCurrency, future, fmt) : null}
                    handle={!isReadOnlySection ? renderFolderHandle?.(section.bucket) : null}
                    actions={!isReadOnlySection ? renderFolderActions?.(section.bucket, section.folderIndex ?? -1, realFolders.length) : null}
                    actionsColumn={actionsColumn}
                    menu={!isReadOnlySection ? folderMenu?.(section.bucket) : undefined}
                  />
                ) : null}
                {hideContents || sectionFolded ? null : section.bucket.elements.length === 0 ? (
                  <p className={`${ROW_INDENT['in-folder']} px-2 py-1 text-xs text-muted-foreground`}>{t('budgets.page.budget.structure.empty_folder.note')}</p>
                ) : named ? (
                  rowsOf(section.bucket, rowExtras)
                ) : (
                  // no folder line above: the rows sit at its step
                  <RowLevelContext.Provider value="top">{rowsOf(section.bucket, rowExtras)}</RowLevelContext.Provider>
                )}
              </section>
            )
            return [
              !isReadOnlySection && sectionWrapper ? (
                <div key={section.key}>{sectionWrapper(section.bucket, section.key, sectionNode)}</div>
              ) : (
                sectionNode
              ),
            ]
          })}

      {/* an ephemeral folder, last: none of the edit-mode props (folder
          actions, drag handles, section/row wrappers) reach it, so it can
          never be renamed, moved, deleted, or become a drop target */}
      {!folded ? (
        <LabelsFolder
          labels={labels}
          currency={budgetCurrency}
          future={future}
          actionsColumn={actionsColumn}
          onLabelClick={extras.onSpentClick}
          labelMenu={labelMenu}
        />
      ) : null}

      {hideTotals ? null : <BudgetTotals budget={budget} totals={totals} actionsColumn={actionsColumn} future={future} />}
    </div>
  )
}

/** The Total row (desktop) and its phone card. The budget page renders it itself,
 *  below the Savings block, with the savings rows added in. */
export function BudgetTotals({
  budget,
  totals,
  actionsColumn,
  future = false,
}: {
  budget: BudgetDto
  totals: BucketStats
  actionsColumn: boolean
  future?: boolean
}) {
  const { t } = useTranslation()
  const { data: currencies = [] } = useCurrencies()
  const budgetCurrency = currencies.find((c) => c.id === budget.meta.currencyId)
  const fmt = useCellMoney()
  // the Total line has no sheet or list behind it: a shortened total keeps its exact amount on hover
  const exactTitle = useExactTitle()
  const danger = overBudget(totals, future)
  return (
    <>
      {/* the rule sits on a wrapper: on the line itself the hover's rounded corners
          would bend it */}
      <div className="hidden border-t border-foreground/20 sm:block">
        <div className={`${LINE} min-h-10 rounded-md py-1.5 text-[15px] hover:bg-accent/50`} data-testid="budget-totals">
          <span className={NAME_COL}>
            <span className="truncate">{t('budgets.page.budget.structure.total.name')}</span>
          </span>
          <span className={FIRST_COL}>
            {!isZero(totals.carry) ? <CarryLeadIn carry={totals.carry} text={`${fmt(totals.carry, budgetCurrency)} +`} testId="totals-carry" currency={budgetCurrency} /> : null}
            <span className="shrink-0" title={exactTitle(totals.budgeted, budgetCurrency)}>
              {fmt(totals.budgeted, budgetCurrency)}
            </span>
          </span>
          <span className={`${SECOND_COL} ${danger ? 'text-expense' : 'text-muted-foreground'}`}>
            {future ? <Dash /> : <span title={exactTitle(totals.spent, budgetCurrency)}>{fmt(totals.spent, budgetCurrency)}</span>}
          </span>
          <span className={`${THIRD_COL} ${danger ? 'text-expense' : ''}`} data-testid="totals-available">
            {nothingToShow(totals) ? <Dash /> : <span title={exactTitle(totals.available, budgetCurrency)}>{fmt(totals.available, budgetCurrency)}</span>}
          </span>
          {actionsColumn ? <ActionsSpacer /> : null}
        </div>
      </div>

      {/* the phone table hides the budget column, so the totals unfold into
          labeled lines; the margin keeps the card off the very screen edge */}
      <div
        className="mb-[max(env(safe-area-inset-bottom),0.75rem)] flex flex-col gap-2 rounded-md border px-3 py-2.5 sm:hidden"
        data-testid="budget-totals-mobile"
      >
        <span className="text-[15px]">{t('budgets.page.budget.structure.total.name')}</span>
        <span className="flex items-baseline justify-between">
          <span className="text-[13px] text-muted-foreground">{t('budgets.page.budget.structure.tab.budgeted')}</span>
          <span className="text-[15px] tabular-nums">{fmt(totals.budgeted, budgetCurrency)}</span>
        </span>
        <span className="flex items-baseline justify-between">
          <span className="text-[13px] text-muted-foreground">{t('budgets.page.budget.structure.tab.spent')}</span>
          <span className="text-[15px] tabular-nums text-muted-foreground">{fmt(totals.spent, budgetCurrency)}</span>
        </span>
        <span className="flex items-baseline justify-between">
          <span className="text-[13px] text-muted-foreground">{t('budgets.page.budget.structure.tab.available')}</span>
          <span className={`text-[15px] tabular-nums ${danger ? 'text-expense' : ''}`}>{fmt(totals.available, budgetCurrency)}</span>
        </span>
      </div>
    </>
  )
}
