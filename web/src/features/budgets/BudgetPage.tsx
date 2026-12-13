import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactElement, ReactNode } from 'react'
import { DndContext, DragOverlay, MeasuringStrategy, PointerSensor, useSensor, useSensors } from '@dnd-kit/core'
import type { DragEndEvent, DragOverEvent } from '@dnd-kit/core'
import { SortableContext, arrayMove, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { besidePointer, centerRowOnPointer } from '@/lib/dnd'
import { afterIdFromDrop } from '@/lib/ordering'
import { toastRefusal } from '@/lib/apiError'
import { Check, ChevronLeft, Settings2 } from 'lucide-react'
import { v7 as uuidv7 } from 'uuid'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { InfoBox } from '@/components/InfoBox'
import { Button } from '@/components/ui/button'
import { LogoutEscapeButton } from '@/features/auth/LogoutEscapeButton'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { useIsPhone } from '@/hooks/useIsPhone'
import { useLogoutEscape } from '@/hooks/useLogoutEscape'
import { useScrollMemory } from '@/hooks/useScrollMemory'
import type { BudgetElementDto, ElementDebtDto } from '@/api/dto/budget'
import { BudgetElementType, UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { Id } from '@/api/types'
import type { CurrencyDto } from '@/api/dto/currency'
import { RouterPage } from '@/app/router-pages'
import { useUiStore } from '@/app/uiStore'
import { useCurrencies } from '@/features/currencies/queries'
import { useUserData, userOption } from '@/features/user/queries'
import { UserOptions } from '@/api/dto/user'
import { useAccounts } from '@/features/accounts/queries'
import {
  useBudget,
  useBudgets,
  useBudgetComments,
  monthPlanSpan,
  useBudgetPlan,
  usePlanSetLimit,
  useSetLimit,
  useMoveBudgetFolder,
  useMoveElement,
  useMoveIntoEnvelope,
  canConfigureBudget,
  canEditStructure,
  canEditBudget,
  canUpdateLimits,
  commentCellKey,
} from './queries'
import { useBudgetLineMenus } from './useBudgetLineMenus'
import { useBudgetPeriodStore } from './budgetStore'
import type { BudgetMode } from './budgetStore'
import { bucketElements, budgetTotals, elementDisplayName, makeBudgetExchange } from './budgetMath'
import { DebtExtraNote } from './debtRow'
import type { FolderBucket } from './budgetMath'
import { currentPeriod, periodStartDayOf } from './period'
import { BudgetTable, BudgetTotals } from './BudgetTable'
import { PeriodStrip } from './PeriodStrip'
import { PlanSheet } from './PlanSheet'
import { commentsReadOnly } from './PlanRows'
import { LimitEditor } from './LimitEditor'
import { SetLimitDialog } from './SetLimitDialog'
import { CommentMarker } from './CommentThread'
import { CommentsPanel } from './CommentsPanel'
import { CellShell } from './CellShell'
import { ElementSheet } from './ElementSheet'
import { planMonthFigures, sheetCell, sheetDebt as sheetDebtOf, sheetSetsPlan, sheetSpent, sheetUpcoming, type IncomeGroup, type SheetTarget } from './phoneMonth'
import type { UpcomingQuery } from './UpcomingPaymentsPanel'
import { planHintClass, wantsUpcomingPanel, type PlanHint } from './planHint'
import { PhoneMonthView } from './PhoneMonthView'
import { MonthFit } from './MonthFit'
import { ViewSwitch } from './ViewSwitch'
import { MonthFlows, MonthTotalsLines } from './MonthFlows'
import type { FlowTarget } from './MonthFlows'
import { LineControlsContext } from './monthLayout'
import type { LineControls } from './monthLayout'
import { COMMENT_ANCHOR_ATTR, commentAnchorOf } from './cellDom'
import { isEnvelopeType } from './elementEdit'
import { BudgetUpdateDialog } from './BudgetUpdateDialog'
import { BudgetTransactionsDialog } from './BudgetTransactionsDialog'
import type { BudgetTransactionsTarget } from './BudgetTransactionsDialog'
import { BudgetDialog } from './BudgetDialog'
import { useCreateBudget, useDefaultPeriodSettled } from './queries'
import type { ElementContainer } from './elementMove'
import { applyArrangement, arrangementFromBuckets, arrangementItem, dropIndicatorFor, envelopeCollisions, envelopeOfDrop, moveElementInArrangement, placeFromEnvelope, withoutElement } from './elementMove'
import type { DropIndicator } from './elementMove'
import { DragChild, DragFolder, DragGhost, DragRow, EnvelopeDrop, EnvelopeHeadDrop, FolderGrip } from './MonthDrag'
import { CoinLoader } from '@/components/CoinLoader'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { METRICS, trackEvent } from '@/lib/metrics'
import { currencyLabels } from '@/lib/numberFormat/parseAmountInput'

type CellTarget = Pick<BudgetElementDto, 'id' | 'name' | 'budgeted'>

const BUDGET_MODE_ROUTE: Record<BudgetMode, string> = {
  budget: RouterPage.BUDGET,
  plan: RouterPage.PLAN,
}

// one empty list while the currencies load: a new [] each render would be a new figures key
// (and a new plan month) each render, and the table would refit forever
const NO_CURRENCIES: CurrencyDto[] = []
const DESKTOP_COLUMNS = ['budget-col-2', 'budget-col-3'] as const
// a number per object, for keys that must change when an object is replaced
const versions = new WeakMap<object, number>()
let lastVersion = 0
function versionOf(o: object | null | undefined): number {
  if (!o) return 0
  let v = versions.get(o)
  if (v === undefined) {
    v = ++lastVersion
    versions.set(o, v)
  }
  return v
}
const PHONE_COLUMNS = ['phone-col-2'] as const

export function BudgetPage({ mode }: { mode: BudgetMode }) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const isPhone = useIsPhone()
  // limits queue offline; structure, comments and settings need the server
  const online = useOnline()
  const { data: user } = useUserData()
  // isPending covers the whole cold boot (incl. the disabled phase while the
  // user record loads); month switches show the previous period as placeholder
  // data (isPlaceholderData) while the new one loads
  const budgetQuery = useBudget()
  const { data: budget, dataPeriod, isPending, isPlaceholderData, isFetching, isError, error, refetch } = budgetQuery
  // offline, a month this device never loaded would hold the loader forever
  const monthOffline = useUnavailableOffline(budgetQuery)
  const { data: budgetList } = useBudgets()
  const showLogoutEscape = useLogoutEscape(isPending)
  const { data: currencies = NO_CURRENCIES } = useCurrencies()
  const { data: accounts = [] } = useAccounts()
  const selectedDate = useBudgetPeriodStore((s) => s.selectedDate)
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  const openDebtDetails = useUiStore((s) => s.openDebtDetails)
  const [editMode, setEditMode] = useState(false)
  const phoneView = isPhone && !editMode
  // the monthly view's own one-month window (also the phone view's, on both
  // routes); PlanSheet fetches its own — passing null on that route skips the
  // fetch instead of duplicating it. Keyed off the user's stored default budget
  // id, not `budget.meta.id`: waiting on the budget fetch to resolve first would
  // chain the comments fetch behind it instead of firing both together.
  // Latent coupling: every comment writer and CommentThread key off `budget.meta.id`
  // (and budgetCommentsFilter matches the query cache on that same id), not this
  // option-derived value. The two cannot diverge today only because useBudget() reads
  // this identical option internally — if it ever gains a non-option budget source,
  // this derivation must follow, or the markers below silently stop tracking writes.
  const budgetId = userOption(user, UserOptions.BUDGET)
  // the month's own fetches wait, like the budget's, until the default month settles
  const periodSettled = useDefaultPeriodSettled(budgetId)
  const monthBudgetId = (mode === 'budget' || isPhone) && periodSettled ? budgetId : null
  const { byCell: commentsByCell, truncated: commentsTruncated } = useBudgetComments(monthBudgetId, selectedDate, 1)
  // an element or a savings row: both dialogs need only the cell's id and name
  const [commentsTarget, setCommentsTarget] = useState<{ el: CellTarget; anchor: HTMLElement | null } | null>(null)
  const openComments = (el: CellTarget, anchor: HTMLElement | null = null) => setCommentsTarget({ el, anchor })

  const setLimit = useSetLimit()
  const orderFolders = useMoveBudgetFolder()
  const moveElement = useMoveElement()
  const moveIntoEnvelope = useMoveIntoEnvelope()
  const createBudget = useCreateBudget()
  // the list carries the day too, so the plan window below need not wait for the budget
  const periodMeta = budget?.meta.id === budgetId ? budget?.meta : budgetList?.find((b) => b.id === budgetId)
  const startDay = periodMeta ? periodStartDayOf(periodMeta) : 1
  const curPeriod = currentPeriod(startDay)
  const followCurrentPeriod = useBudgetPeriodStore((s) => s.followCurrentPeriod)
  useEffect(() => {
    if (budgetId && periodMeta) {
      followCurrentPeriod(budgetId, periodStartDayOf(periodMeta), periodMeta.startedAt)
    }
  }, [budgetId, periodMeta, followCurrentPeriod])
  // the month view's income, Balance and Total savings (phone and desktop alike): the
  // Plan view's own figures for the selected month; null until that month's window
  // has really loaded.
  // The window starts no later than the current period: the server books only
  // what precedes the window, so a future month's Balance needs every unmet plan
  // from the current period on inside it.
  const monthPlanWindow = monthPlanSpan(selectedDate, curPeriod)
  const monthPlan = useBudgetPlan(monthBudgetId, monthPlanWindow.first, monthPlanWindow.visible, startDay)
  const planSetLimit = usePlanSetLimit(monthPlan.planKey)
  const planMonth = useMemo(
    () => (monthPlan.data && !monthPlan.isPlaceholderData ? planMonthFigures(monthPlan.data, currencies, selectedDate) : null),
    [monthPlan.data, monthPlan.isPlaceholderData, currencies, selectedDate],
  )

  const setLastMode = useBudgetPeriodStore((s) => s.setLastMode)
  useEffect(() => {
    setLastMode(mode)
  }, [mode, setLastMode])
  // a phone shows one month view for both routes, so only a wider screen opens the Plan, once per visit
  const planOpenTracked = useRef(false)
  useEffect(() => {
    if (mode === 'plan' && !isPhone && !planOpenTracked.current) {
      planOpenTracked.current = true
      trackEvent(METRICS.BUDGET_PLAN_OPEN)
    }
  }, [mode, isPhone])
  // the two views are separate routes; the keyed remount ends edit structure
  const switchBudgetMode = (m: BudgetMode) => {
    if (m !== mode) {
      navigate(BUDGET_MODE_ROUTE[m])
    }
  }
  // phones have one view for both routes, so no switch
  const viewSwitch = isPhone ? null : <ViewSwitch mode={mode} onSwitch={switchBudgetMode} />
  const [createBudgetOpen, setCreateBudgetOpen] = useState(false)
  const [updateBudgetOpen, setUpdateBudgetOpen] = useState(false)
  const [configureOpen, setConfigureOpen] = useState(false)
  const [limitTarget, setLimitTarget] = useState<
    (CellTarget & { currencyId?: Id | null; viaPlan?: boolean; setsPlan?: boolean; upcoming?: UpcomingQuery | null; debt?: { figures: ElementDebtDto; currencyId: Id } }) | null
  >(null)
  const [transactionsTarget, setTransactionsTarget] = useState<BudgetTransactionsTarget | null>(null)
  const [sheetTarget, setSheetTarget] = useState<SheetTarget | null>(null)
  const menus = useBudgetLineMenus({ budget, plan: monthPlan.data, userId: user?.id, onOpenSettings: () => setUpdateBudgetOpen(true) })

  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 4 } }))

  // Per budget AND period: the table remounts on route changes and month
  // switches; only the same month of the same budget gets its spot back.
  // Also shields against modal-induced resets (full-screen envelope form /
  // set-limit drawer on phones).
  const tableScrollRef = useScrollMemory(`budget:${budget?.meta.id ?? ''}:${selectedDate}`)

  // Every month switch surfaces the loader for a beat: cache hits (persisted
  // months, local fetches) resolve in a frame or two, which reads as "nothing
  // happened" — a short guaranteed hold makes the reload perceivable, and a
  // slow fetch keeps it up until the period actually lands. Mutations refetch
  // the SAME period, so they never trip this.
  const PERIOD_LOADER_HOLD_MS = 400
  const [periodSwitching, setPeriodSwitching] = useState(false)
  const shownPeriod = useRef(selectedDate)
  useEffect(() => {
    if (shownPeriod.current !== selectedDate) {
      shownPeriod.current = selectedDate
      setPeriodSwitching(true)
    }
  }, [selectedDate])
  useEffect(() => {
    if (periodSwitching && !isFetching && !isPending) {
      const id = setTimeout(() => setPeriodSwitching(false), PERIOD_LOADER_HOLD_MS)
      return () => clearTimeout(id)
    }
  }, [periodSwitching, isFetching, isPending])

  // Live drag preview: while an element drag is in flight (and until the
  // refetched budget lands) the table renders this arrangement, so the row
  // moves across folders during the drag and never snaps back on drop.
  const [dragArrangement, setDragArrangement] = useState<ElementContainer[] | null>(null)
  // the element being dragged, for the gesture itself: its own categories collapse
  const [dragActiveId, setDragActiveId] = useState<string | null>(null)
  // a category on its way into or out of an envelope: hidden until the refetched
  // budget shows it in its new place, so it never snaps back
  const [pendingMemberId, setPendingMemberId] = useState<string | null>(null)
  // where the dragged row or category would land: the insertion line
  const [dropIndicator, setDropIndicator] = useState<DropIndicator | null>(null)
  const budgetFolds = useBudgetPeriodStore((s) => s.budgetFolds)
  const unfoldedElements = useBudgetPeriodStore((s) => s.unfoldedElements)
  // a FOLDER is being dragged: every section renders header-only
  const [draggingFolderId, setDraggingFolderId] = useState<Id | null>(null)
  useEffect(() => {
    setDragArrangement(null)
    setPendingMemberId(null)
  }, [budget])

  const serverBuckets = useMemo(() => {
    if (!budget) {
      return null
    }
    return bucketElements(budget, makeBudgetExchange(budget, currencies), i18n.language)
  }, [budget, currencies, i18n.language])

  const buckets = useMemo(() => {
    if (!budget || !serverBuckets) {
      return serverBuckets
    }
    if (!dragArrangement && !pendingMemberId) {
      return serverBuckets
    }
    const shown = pendingMemberId ? withoutElement(budget, pendingMemberId) : budget
    return bucketElements(dragArrangement ? applyArrangement(shown, dragArrangement) : shown, makeBudgetExchange(budget, currencies), i18n.language)
  }, [budget, serverBuckets, dragArrangement, pendingMemberId, currencies, i18n.language])

  // the Total row sums the expenses only, as on the phone: income and savings have
  // their own sections and totals lines
  const totals = useMemo(() => (buckets ? budgetTotals(buckets) : null), [buckets])
  // the figures themselves: edits waiting to be sent (overlaid on the budget), the Plan
  // query's month and the rates change them without a new budget fetch; each is a new
  // object when it changes (the queries share unchanged data)
  const figuresKey = `${versionOf(budget)}.${versionOf(planMonth)}.${versionOf(currencies)}`
  // what changes the month's figures at an unchanged width: MonthFit refits on it
  const monthFitKey = [
    i18n.language,
    budget?.meta.id,
    dataPeriod,
    budgetQuery.dataUpdatedAt,
    currencies.map((c) => `${c.id}:${c.fractionDigits}`).join(),
    editMode,
    Object.keys(unfoldedElements).filter((id) => unfoldedElements[id]).join(),
    Object.keys(budgetFolds).filter((id) => budgetFolds[id]).join(),
    figuresKey,
    // a month turning current shows its spent figures where dashes stood
    selectedDate > curPeriod,
  ].join('|')

  // An archived budget is read-only regardless of role: archived wins over
  // whatever the caller's grant would otherwise allow (the server enforces the
  // same rule with a coded 403).
  const archived = budget?.meta.isArchived === 1
  const configure = budget && !archived ? canEditStructure(budget.meta, user?.id) : false
  const editDetails = budget && !archived ? canEditBudget(budget.meta, user?.id) : false
  const limitsEditable = budget && !archived ? canUpdateLimits(budget.meta, user?.id, selectedDate) : false
  // touch screens have no hover, so their line controls wait for an edit mode; with a
  // mouse both views edit on hover
  const structureMode = isCompact
  const configureVisible = editDetails || (structureMode && configure)

  // on a phone the back button is the only way out of this page
  const budgetTitleParts = (name: string) => (
    <>
      {isCompact ? (
        <Button type="button" variant="ghost" size="icon" aria-label="back" onClick={() => navigate(RouterPage.HOME)}>
          <ChevronLeft className="size-5" />
        </Button>
      ) : null}
      <h1 className={isPhone ? 'min-w-0 shrink truncate text-lg font-medium' : 'min-w-0 shrink truncate text-xl'} title={name}>
        {name}
      </h1>
    </>
  )
  const budgetTitle = (name: string) => <header className="flex items-center gap-2">{budgetTitleParts(name)}</header>

  // The default budget can 403/404 while still being the stored option: access
  // was revoked or the budget deleted. keepPreviousData would otherwise pin
  // isPlaceholderData forever (the fetch never succeeds), so the error must be
  // handled before the loader branches below.
  const errorStatus = isAxiosError(error) ? error.response?.status : undefined
  const budgetUnavailable = isError && (errorStatus === 403 || errorStatus === 404)

  // Unresolved list counts as "has budgets": the budgets page is the recovery
  // surface either way; only a confirmed-empty list falls to onboarding below.
  if (budgetUnavailable && (budgetList === undefined || budgetList.length > 0)) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center" data-testid="budget-unavailable">
        <h1 className="text-xl font-semibold">{t('budgets.page.budget.unavailable.header')}</h1>
        <p className="max-w-md text-sm text-muted-foreground">{t('budgets.page.budget.unavailable.no_access')}</p>
        <Button type="button" onClick={() => navigate(RouterPage.SETTINGS_BUDGETS)}>
          {t('budgets.page.budget.unavailable.choose_budget')}
        </Button>
      </div>
    )
  }
  // Nothing to show yet: the page opened on a month never loaded. The header
  // and the month strip come from the budget list's meta, so a month the
  // device has stays one tap away; only without that meta is the page bare.
  if (monthOffline && !budget) {
    const listMeta = budgetList?.find((b) => b.id === budgetId)
    return (
      <div className="flex h-full flex-col gap-3 p-2.5 sm:p-4">
        {listMeta || isCompact ? budgetTitle(listMeta?.name ?? '') : null}
        {listMeta && (isPhone || mode === 'budget') ? (
          <PeriodStrip startedAt={listMeta.startedAt} endedAt={listMeta.endedAt} startDay={periodStartDayOf(listMeta)} leading={viewSwitch} />
        ) : listMeta ? (
          viewSwitch
        ) : null}
        <OfflineUnavailable />
      </div>
    )
  }
  if (isError && !budgetUnavailable && !monthOffline) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center" data-testid="budget-error">
        <p className="max-w-md text-sm text-muted-foreground">{t('common.app.error')}</p>
        <Button type="button" onClick={() => void refetch()}>
          {t('budgets.page.budget.error.retry')}
        </Button>
      </div>
    )
  }

  if (!isPending && (!budget || budgetUnavailable)) {
    // no default budget — the onboarding empty state (Vue's BudgetOnboarding)
    // categories are not needed: a budget can start empty and add them from its own menus
    const hasAccounts = accounts.length > 0
    return (
      <div className="relative flex h-full flex-col items-center justify-center gap-3 p-6 text-center" data-testid="budget-empty">
        {isCompact ? (
          <Button type="button" variant="ghost" size="icon" aria-label="back" className="absolute top-2.5 left-2.5" onClick={() => navigate(RouterPage.HOME)}>
            <ChevronLeft className="size-5" />
          </Button>
        ) : null}
        <h1 className="text-xl font-semibold">{t('budgets.page.budget.empty.header')}</h1>
        <p className="text-sm text-muted-foreground">{t('budgets.page.budget.empty.no_budget')}</p>
        {hasAccounts ? (
          <>
            <p className="max-w-md text-sm text-muted-foreground">{t('budgets.page.budget.empty.description')}</p>
            <Button type="button" disabled={!online} onClick={() => setCreateBudgetOpen(true)}>
              {t('budgets.page.budget.empty.create_budget')}
            </Button>
          </>
        ) : (
          <>
            <p className="max-w-md text-sm text-muted-foreground">{t('budgets.page.budget.empty.initial_setup')}</p>
            <Button type="button" disabled={!online} onClick={() => openAccountModal({})}>
              {t('budgets.page.budget.empty.create_account')}
            </Button>
          </>
        )}
        <BudgetDialog
          open={createBudgetOpen}
          onClose={() => setCreateBudgetOpen(false)}
          onSubmit={(form) => {
            createBudget.mutate(
              { id: uuidv7(), name: form.name, startDate: '', currencyId: form.currencyId, accountIds: form.accountIds, savingsAccountIds: form.savingsAccountIds, periodStartDay: form.periodStartDay, ownerUserId: user?.id },
              { onSuccess: () => setCreateBudgetOpen(false) },
            )
          }}
        />
      </div>
    )
  }

  if (!budget || !buckets) {
    // cold load only — month switches keep the previous period via keepPreviousData
    return isPending ? (
      <div className="relative flex h-full items-center justify-center" data-testid="budget-loading">
        <CoinLoader label={t('common.app.modal.loading.data_loading')} />
        {showLogoutEscape ? <LogoutEscapeButton placement="container" /> : null}
      </div>
    ) : null
  }

  const handleDragStart = (event: { active: { id: string | number } }) => {
    const activeId = String(event.active.id)
    if (budget.structure.folders.some((f) => f.id === activeId)) {
      setDraggingFolderId(activeId)
      return
    }
    setDragActiveId(activeId)
  }

  // the envelope each expense category sits in; a category may go into any other
  // live envelope
  const envelopeOfCategory = new Map(
    budget.structure.elements.flatMap((el) => (isEnvelopeType(el.type) ? el.children.map((c) => [c.id, el.id] as const) : [])),
  )
  const isExpenseCategory = (id: string) =>
    envelopeOfCategory.has(id) || budget.structure.elements.some((el) => el.id === id && el.type === BudgetElementType.CATEGORY)
  const canEnterEnvelope = (activeId: string, envelopeId: string) => isExpenseCategory(activeId) && envelopeOfCategory.get(activeId) !== envelopeId

  // No DOM re-ordering happens DURING the drag: rows stay put, a floating copy
  // follows the pointer and the insertion line marks where the drop lands.
  // Everything applies once, on drop — mutating the row order mid-drag shifts
  // layout under the pointer and feedback-loops the drag-over → re-measure cycle.
  // Folder drags preview with sortable sections while every section renders
  // collapsed.
  const handleDragOver = (event: DragOverEvent) => {
    const { active, over } = event
    if (draggingFolderId) {
      return
    }
    const activeId = String(active.id)
    const overId = over ? String(over.id) : null
    const fromEnvelope = envelopeOfCategory.get(activeId)
    if (!overId || overId === activeId || overId === fromEnvelope) {
      setDropIndicator(null)
      return
    }
    setDropIndicator(
      dropIndicatorFor(arrangementFromBuckets(buckets), activeId, overId, {
        fromEnvelope: fromEnvelope !== undefined,
        isFolded: (folderId) => !!budgetFolds[folderId ?? '__no_folder__'],
      }),
    )
  }

  // the floating copy of what is being dragged: a row, or a category from an envelope
  const draggedItem = (() => {
    if (!dragActiveId) {
      return null
    }
    for (const el of budget.structure.elements) {
      if (el.id === dragActiveId) {
        return { icon: el.icon, name: el.name }
      }
      const child = el.children.find((c) => c.id === dragActiveId)
      if (child) {
        return { icon: child.icon, name: child.name }
      }
    }
    return null
  })()

  const handleDragEnd = (event: DragEndEvent) => {
    setDragActiveId(null)
    setDropIndicator(null)
    const { active, over } = event
    if (draggingFolderId) {
      setDraggingFolderId(null)
      const folders = [...budget.structure.folders].sort((a, b) => a.position - b.position)
      const folderIds = folders.map((f) => f.id)
      const overId = over ? String(over.id).replace(/^bfolder:/, '') : null
      const from = folderIds.indexOf(draggingFolderId)
      const to = overId ? folderIds.indexOf(overId) : -1
      if (from === -1 || to === -1 || from === to) {
        return
      }
      const reordered = arrayMove(folderIds, from, to)
      orderFolders.mutate({
        budgetId: budget.meta.id,
        id: draggingFolderId,
        afterId: afterIdFromDrop(reordered, draggingFolderId),
      })
      return
    }
    const activeId = String(active.id)
    const overId = over ? String(over.id) : null
    const envelopeId = overId ? envelopeOfDrop(overId) : null
    if (envelopeId !== null) {
      if (canEnterEnvelope(activeId, envelopeId)) {
        setPendingMemberId(activeId)
        moveIntoEnvelope.mutate(
          { budgetId: budget.meta.id, id: activeId, envelopeId },
          {
            onError: (err) => {
              setPendingMemberId(null)
              toastRefusal(err)
            },
          },
        )
      }
      return
    }
    const fromEnvelope = envelopeOfCategory.get(activeId)
    if (fromEnvelope) {
      // dropped back on its own envelope: it stays where it is
      if (!overId || overId === fromEnvelope) {
        return
      }
      const item = placeFromEnvelope(arrangementFromBuckets(serverBuckets ?? buckets), activeId, overId)
      if (item) {
        setPendingMemberId(activeId)
        moveElement.mutate({ budgetId: budget.meta.id, item }, { onError: () => setPendingMemberId(null) })
      }
      return
    }
    const base = arrangementFromBuckets(serverBuckets ?? buckets)
    const final =
      over && active.id !== over.id ? moveElementInArrangement(base, String(active.id), String(over.id)) : base
    const item = arrangementItem(final, String(active.id))
    const before = arrangementItem(base, String(active.id))
    if (!item || (before && before.folderId === item.folderId && before.position === item.position)) {
      setDragArrangement(null)
      return
    }
    // keep the preview until the refetched budget replaces it (or rolls it back)
    setDragArrangement(final)
    moveElement.mutate({ budgetId: budget.meta.id, item })
  }

  // Desktop inline limit editing, shared by the table's budgeted cells and the
  // Savings block's planned cells; compact viewports use SetLimitDialog instead.
  const inlineLimitEditor =
    limitsEditable && !editMode && !isCompact
      ? (cell: BudgetElementDto, hint: PlanHint) => (
          <LimitEditor
            id={cell.id}
            name={cell.name}
            value={cell.budgeted}
            hint={hint}
            upcoming={upcomingQueryOf({ kind: 'expense', element: cell })}
            currency={currencies.find((c) => c.id === (cell.currencyId ?? budget.meta.currencyId))}
            note={cell.debt ? <DebtExtraNote row={cell.debt} currency={currencies.find((c) => c.id === (cell.currencyId ?? budget.meta.currencyId))} /> : undefined}
            onCommit={(amount) => setLimit.mutate({ budgetId: budget.meta.id, elementId: cell.id, period: selectedDate, amount })}
          />
        )
      : undefined

  const transactionsTargetOf = (element: BudgetElementDto): BudgetTransactionsTarget => ({
    id: element.id,
    type: element.type,
    name: elementDisplayName(element.id, element.name, t),
    icon: element.icon,
    currencyId: element.currencyId,
  })
  const sheetTransactionsTargetOf = (target: SheetTarget): BudgetTransactionsTarget | null => {
    switch (target.kind) {
      case 'expense':
        return transactionsTargetOf(target.element)
      case 'savings':
        return { id: target.row.id, type: BudgetElementType.SAVINGS, name: target.row.name, icon: target.row.icon, currencyId: target.row.currencyId }
      case 'plan': {
        const el = target.cell.element
        return { id: el.id, type: el.type, name: elementDisplayName(el.id, el.name, t), icon: el.icon, currencyId: el.currencyId }
      }
      case 'label':
        return { id: target.label.id, type: 'label', name: target.label.name, icon: target.label.icon, currencyId: null }
    }
  }
  const sheetTransactions = sheetTarget ? sheetTransactionsTargetOf(sheetTarget) : null
  // only a cell that can have money still to come gets a query, so opening any other editor fetches nothing
  const upcomingQueryOf = (target: SheetTarget): UpcomingQuery | null => {
    const spent = sheetSpent(target)
    const upcoming = sheetUpcoming(target)
    const listTarget = wantsUpcomingPanel(selectedDate, spent, upcoming, target.kind === 'savings', startDay) ? sheetTransactionsTargetOf(target) : null
    if (!listTarget) {
      return null
    }
    const currencyId = sheetCell(target, budget.meta.currencyId).currencyId
    return {
      budget,
      target: listTarget,
      periodStart: selectedDate,
      currency: currencies.find((c) => c.id === currencyId),
      exchange: makeBudgetExchange(budget, currencies),
      spent,
      upcoming,
    }
  }
  const sheetCanSetAmount = (target: SheetTarget): boolean => {
    if (!limitsEditable) {
      return false
    }
    switch (target.kind) {
      // an archived element's plan stays editable, to correct its history
      case 'expense':
        return target.element.id !== UNCATEGORIZED_ID
      case 'savings':
        return target.row.isArchived === 0
      case 'plan':
        // an income row exists only while its plan window is loaded
        return target.cell.element.id !== UNCATEGORIZED_ID && planMonth !== null
      case 'label':
        return false
    }
  }
  const sheetCellTarget = (target: SheetTarget): CellTarget => {
    const cell = sheetCell(target, budget.meta.currencyId)
    return { id: cell.id, name: cell.name, budgeted: cell.amount }
  }
  const sheetEdit = sheetTarget ? menus.editAccess(sheetTarget) : null
  // The ⋮ menus on the desktop/tablet month view: every line offers what it can do,
  // with no mode to switch on; Edit structure keeps its own menus while it is on.
  // With a mouse every line's ⋮ menu and grip show on hover, no mode needed; a touch
  // screen has no hover, so there they show on every line while edit mode is on
  const lineControls: LineControls | null = isCompact ? (editMode ? 'always' : null) : 'hover'
  const hoverMenus = lineControls !== null
  const dragEnabled = hoverMenus && configure
  const expenseFolderMenu = (bucket: FolderBucket) =>
    menus.folderActionsFor(bucket.folder ? { id: bucket.folder.id, name: bucket.folder.name } : null, bucket.elements.length === 0, 'expense')
  const incomeFolderMenu = (group: IncomeGroup) =>
    group.kind === 'folder' && group.name !== null
      ? menus.folderActionsFor({ id: group.id, name: group.name }, group.rows.length === 0, 'income')
      : group.kind === 'loose'
        ? menus.folderActionsFor(null, false, 'income')
        : undefined

  // phones get no hover corner; edit mode owns the pointer for dragging
  const cellActionsDisabled = isPhone || editMode
  // the hover-only corner that starts a thread on a cell with none yet
  const canAddComment = !cellActionsDisabled && !commentsReadOnly(budget.meta, selectedDate)
  const threadReadOnly = () => commentsReadOnly(budget.meta, selectedDate)
  const wrapBudgetCell = (element: BudgetElementDto, cell: ReactElement) => (
    <CellShell
      comments={commentsByCell.get(commentCellKey(element.id, selectedDate)) ?? []}
      previewDisabled={commentsTarget !== null || editMode}
      shortcutDisabled={editMode}
      onOpenComments={(anchor) => openComments(element, anchor)}
    >
      {cell}
    </CellShell>
  )

  const commitPlanned = (target: FlowTarget, amount: string | null) => {
    const elementId = sheetCell(target, budget.meta.currencyId).id
    // an income plan lives only in the plan window, so it patches that cache
    if (target.kind === 'plan' && planMonth) {
      planSetLimit.mutate({ budgetId: budget.meta.id, elementId, period: selectedDate, amount, monthIndex: planMonth.index })
      return
    }
    setLimit.mutate({ budgetId: budget.meta.id, elementId, period: selectedDate, amount })
  }
  const renderFlowPlanned = (target: FlowTarget, text: ReactNode, hint: PlanHint) => {
    const cell = sheetCell(target, budget.meta.currencyId)
    const name = elementDisplayName(cell.id, cell.name, t)
    const hintClass = planHintClass(hint)
    if (editMode) {
      return <span className={hintClass}>{text}</span>
    }
    if (isCompact) {
      return (
        <button type="button" className={`w-full min-w-12 text-right underline-offset-2 hover:underline ${hintClass}`} aria-label={`details ${name}`} onClick={() => setSheetTarget(target)}>
          {text}
        </button>
      )
    }
    const thread = sheetCellTarget(target)
    const cellComments = commentsByCell.get(commentCellKey(cell.id, selectedDate)) ?? []
    return (
      <CellShell comments={cellComments} previewDisabled={commentsTarget !== null} onOpenComments={(anchor) => openComments(thread, anchor)}>
        <span {...{ [COMMENT_ANCHOR_ATTR]: '' }} className="group/cell relative block">
          {sheetCanSetAmount(target) ? (
            <LimitEditor
              id={cell.id}
              name={name}
              value={cell.amount}
              hint={hint}
              upcoming={upcomingQueryOf(target)}
              currency={currencies.find((c) => c.id === cell.currencyId)}
              onCommit={(amount) => commitPlanned(target, amount)}
            />
          ) : (
            <button
              type="button"
              className={`w-full min-w-12 text-right underline-offset-2 hover:underline ${hintClass}`}
              aria-label={`comments ${name}`}
              onClick={(e) => openComments(thread, commentAnchorOf(e.currentTarget))}
            >
              {text}
            </button>
          )}
          {cellComments.length > 0 || canAddComment ? (
            <CommentMarker count={cellComments.length} placement="outset" onOpen={(anchor) => openComments(thread, anchor)} />
          ) : null}
        </span>
      </CellShell>
    )
  }

  const periodStartDay = periodStartDayOf(budget.meta)

  return (
    <div className="flex h-full flex-col gap-3 p-2.5 sm:p-4">
      <header className="flex items-center gap-2">
        {budgetTitleParts(budget.meta.name)}
        <span className="flex-1" />
        {editMode ? (
          <Button type="button" size="sm" onClick={() => setEditMode(false)}>
            <Check className="size-4" />
            {t('budgets.page.budget.settings.menu.edit_structure_done')}
          </Button>
        ) : configureVisible ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="uppercase tracking-wide text-muted-foreground"
            aria-label={t('budgets.page.budget.settings.button')}
            title={t('budgets.page.budget.settings.button')}
            disabled={!online}
            onClick={() => (structureMode ? setConfigureOpen(true) : setUpdateBudgetOpen(true))}
          >
            <Settings2 className="size-4" />
            <span className="hidden sm:inline">{t('budgets.page.budget.settings.button')}</span>
          </Button>
        ) : null}
      </header>

      {phoneView ? (
        <>
          {archived ? <InfoBox>{t('budgets.page.budget.archived_banner')}</InfoBox> : null}
          <PeriodStrip startedAt={budget.meta.startedAt} endedAt={budget.meta.endedAt} startDay={periodStartDay} />
          {monthOffline ? (
            <OfflineUnavailable />
          ) : isPlaceholderData || periodSwitching ? (
            <div className="flex flex-1 items-center justify-center" data-testid="budget-loading">
              <CoinLoader label={t('common.app.modal.loading.data_loading')} />
            </div>
          ) : (
            <div ref={tableScrollRef} className="min-h-0 flex-1 overflow-y-auto">
              <MonthFit contentKey={monthFitKey} columns={PHONE_COLUMNS} nameFloor="5rem" compactNameFloor="3.5rem">
              <PhoneMonthView
                budget={budget}
                buckets={buckets}
                currencies={currencies}
                selectedDate={selectedDate}
                dataPeriod={dataPeriod}
                planMonth={planMonth}
                commentsByCell={commentsByCell}
                onOpenSheet={setSheetTarget}
                onShowTransactions={setTransactionsTarget}
                canPlanDebts={menus.debtEditAccess}
              />
              </MonthFit>
            </div>
          )}
        </>
      ) : mode === 'plan' && !isPhone ? (
        <>
          {archived ? <InfoBox>{t('budgets.page.budget.archived_banner')}</InfoBox> : null}
          <PlanSheet
            budget={budget}
            currencies={currencies}
            userId={user?.id}
            editMode={editMode}
            onOpenSettings={() => setUpdateBudgetOpen(true)}
            viewSwitch={viewSwitch}
          />
        </>
      ) : (
        <>
          {archived ? <InfoBox>{t('budgets.page.budget.archived_banner')}</InfoBox> : null}
          <PeriodStrip startedAt={budget.meta.startedAt} endedAt={budget.meta.endedAt} startDay={periodStartDay} leading={viewSwitch} />

          {monthOffline ? (
            <OfflineUnavailable />
          ) : isPlaceholderData || periodSwitching ? (
            // month switch in flight — the strip stays put, the stale table is
            // replaced by the loader until the new period lands
            <div className="flex flex-1 items-center justify-center" data-testid="budget-loading">
              <CoinLoader label={t('common.app.modal.loading.data_loading')} />
            </div>
          ) : (
            <>
              <div ref={tableScrollRef} className="min-h-0 flex-1 overflow-y-auto">
                <LineControlsContext.Provider value={lineControls ?? 'hover'}>
                <MonthFit contentKey={monthFitKey} columns={DESKTOP_COLUMNS} nameFloor={isPhone ? '5rem' : '10rem'} compactNameFloor={isPhone ? '3.5rem' : '6rem'}>
                <div className="flex flex-col">
                  <MonthFlows
                    budget={budget}
                    dataPeriod={dataPeriod}
                    currencies={currencies}
                    planMonth={planMonth}
                    future={selectedDate > curPeriod}
                    actionsColumn={false}
                    renderPlanned={renderFlowPlanned}
                    onShowTransactions={setTransactionsTarget}
                    incomeMenu={hoverMenus ? menus.incomeRowMenu : undefined}
                    incomeFolderMenu={hoverMenus ? incomeFolderMenu : undefined}
                    incomeChildMenu={hoverMenus ? menus.envelopeChildMenu : undefined}
                    savingsMenu={hoverMenus ? menus.savingsRowMenu : undefined}
                    incomeSectionMenu={hoverMenus ? menus.sectionMenu('income') : undefined}
                    savingsSectionMenu={hoverMenus ? menus.savingsSectionMenu : undefined}
                    drag={
                      dragEnabled
                        ? {
                            onMoveIncome: (item, onFailed) => moveElement.mutate({ budgetId: budget.meta.id, item }, { onError: onFailed }),
                            onMoveIncomeIntoEnvelope: (id, envelopeId, onFailed) =>
                              moveIntoEnvelope.mutate(
                                { budgetId: budget.meta.id, id, envelopeId },
                                {
                                  onError: (err) => {
                                    onFailed()
                                    toastRefusal(err)
                                  },
                                },
                              ),
                            onMoveIncomeFolder: (id, afterId) => orderFolders.mutate({ budgetId: budget.meta.id, id, afterId }),
                            onMoveSavings: (id, afterId) =>
                              moveElement.mutate({ budgetId: budget.meta.id, item: { id, folderId: null, position: 0, afterId } }),
                          }
                        : undefined
                    }
                  />
                </div>
                <DndContext
                  sensors={sensors}
                  collisionDetection={envelopeCollisions(canEnterEnvelope)}
                  // rows collapse on drag start, so drop-zone rects must re-measure
                  // mid-drag and the grabbed node re-anchors to the pointer
                  measuring={{ droppable: { strategy: MeasuringStrategy.Always } }}
                  modifiers={[centerRowOnPointer]}
                  onDragStart={handleDragStart}
                  onDragOver={handleDragOver}
                  onDragEnd={handleDragEnd}
                  onDragCancel={() => {
                    setDragActiveId(null)
                    setDraggingFolderId(null)
                    setDropIndicator(null)
                    setDragArrangement(null)
                  }}
                >
                  <SortableContext
                    items={buckets.withFolder.map((b) => b.folder!.id)}
                    strategy={verticalListSortingStrategy}
                  >
                  <BudgetTable
                    budget={budget}
                    dataPeriod={dataPeriod}
                    buckets={buckets}
                    future={selectedDate > curPeriod}
                    hideTotals
                    collapsedElementId={dragActiveId}
                    showEmptyNoFolder={dragActiveId !== null}
                    hideContents={draggingFolderId !== null}
                    renderFolderHandle={dragEnabled ? (bucket) => (bucket.folder ? <FolderGrip name={bucket.folder.name} /> : null) : undefined}
                    // only in edit mode
                    renderBudgetCell={inlineLimitEditor}
                    // touch viewports reach set budget, comments and transactions through the item sheet
                    onBudgetCellDetails={isCompact && !editMode ? (element) => setSheetTarget({ kind: 'expense', element }) : undefined}
                    onBudgetCellComments={!editMode && !isCompact ? (element, anchor) => openComments(element, anchor) : undefined}
                    wrapBudgetCell={wrapBudgetCell}
                    renderBudgetCellMarker={(element) => {
                      const cellComments = commentsByCell.get(commentCellKey(element.id, selectedDate)) ?? []
                      if (cellComments.length === 0 && (!canAddComment || element.id === UNCATEGORIZED_ID)) {
                        return null
                      }
                      return <CommentMarker count={cellComments.length} placement="outset" onOpen={(anchor) => openComments(element, anchor)} />
                    }}
                    wrapChild={
                      dragEnabled
                        ? (child, parent, node) =>
                            isEnvelopeType(parent.type) && parent.isArchived === 0 ? <DragChild id={child.id}>{node}</DragChild> : node
                        : undefined
                    }
                    envelopeHeadDrop={dragEnabled ? (element) => (element.isArchived === 0 ? <EnvelopeHeadDrop envelopeId={element.id} /> : null) : undefined}
                    wrapChildren={
                      dragEnabled
                        ? (parent, node) =>
                            isEnvelopeType(parent.type) && parent.isArchived === 0 ? <EnvelopeDrop envelopeId={parent.id}>{node}</EnvelopeDrop> : node
                        : undefined
                    }
                    renderRowWrapper={
                      dragEnabled
                        ? (element, _bucket, row) => (
                            <DragRow
                              key={element.id}
                              id={element.id}
                              indicator={dropIndicator?.kind === 'row' && dropIndicator.id === element.id ? dropIndicator.edge : undefined}
                            >
                              {row}
                            </DragRow>
                          )
                        : undefined
                    }
                    sectionWrapper={
                      dragEnabled
                        ? (bucket, _key, node) => {
                            const folderKey = bucket.folder ? String(bucket.folder.id) : 'null'
                            return (
                              <DragFolder
                                sortableId={bucket.folder?.id ?? null}
                                dropId={`bfolder:${folderKey}`}
                                rowIds={bucket.elements.map((el) => el.id)}
                                indicator={dropIndicator?.kind === 'folder' && String(dropIndicator.folderId) === folderKey}
                                folderDragging={draggingFolderId !== null}
                              >
                                {node}
                              </DragFolder>
                            )
                          }
                        : undefined
                    }
                    onSpentClick={setTransactionsTarget}
                    rowMenu={hoverMenus ? menus.expenseRowMenu : undefined}
                    childMenu={hoverMenus ? menus.envelopeChildMenu : undefined}
                    folderMenu={hoverMenus ? expenseFolderMenu : undefined}
                    labelMenu={hoverMenus ? menus.labelMenu : undefined}
                    sectionMenu={hoverMenus ? menus.sectionMenu('expense') : undefined}
                    canPlanDebts={menus.debtEditAccess}
                  />
                  </SortableContext>
                  {/* no drop animation: the moved row shows in its new place instead */}
                  <DragOverlay dropAnimation={null} modifiers={[besidePointer]}>{draggedItem ? <DragGhost icon={draggedItem.icon} name={draggedItem.name} /> : null}</DragOverlay>
                </DndContext>
                <div className="mt-1 mb-4 flex flex-col">
                  {totals ? <BudgetTotals budget={budget} totals={totals} actionsColumn={false} future={selectedDate > curPeriod} /> : null}
                  {totals ? (
                    <MonthTotalsLines
                      budget={budget}
                      currencies={currencies}
                      planMonth={planMonth}
                      expensesSpent={totals.spent}
                      future={selectedDate > curPeriod}
                      actionsColumn={false}
                    />
                  ) : null}
                </div>
                </MonthFit>
                </LineControlsContext.Provider>
              </div>
            </>
          )}
        </>
      )}

      {/* the desktop Plan grid renders its own copy of the menus' dialogs */}
      {mode === 'plan' && !isPhone ? null : menus.dialogs}

      <SetLimitDialog
        target={limitTarget ? { id: limitTarget.id, name: elementDisplayName(limitTarget.id, limitTarget.name, t), value: limitTarget.budgeted } : null}
        plan={limitTarget?.setsPlan}
        labels={limitTarget ? currencyLabels(currencies.find((c) => c.id === (limitTarget.currencyId ?? budget.meta.currencyId))) : undefined}
        upcoming={limitTarget?.upcoming}
        note={limitTarget?.debt ? <DebtExtraNote row={limitTarget.debt.figures} currency={currencies.find((c) => c.id === limitTarget.debt?.currencyId)} /> : undefined}
        onClose={() => setLimitTarget(null)}
        onCommit={(elementId, amount) => {
          // an income plan lives only in the plan window, so it patches that cache;
          // the plain write (which also refreshes the plan) covers a window gone meanwhile
          if (limitTarget?.viaPlan && planMonth) {
            planSetLimit.mutate({ budgetId: budget.meta.id, elementId, period: selectedDate, amount, monthIndex: planMonth.index })
            return
          }
          setLimit.mutate({ budgetId: budget.meta.id, elementId, period: selectedDate, amount })
        }}
      />

      <ElementSheet
        target={sheetTarget}
        month={selectedDate}
        startDay={periodStartDayOf(budget.meta)}
        baseCurrencyId={budget.meta.currencyId}
        currencies={currencies}
        exchange={makeBudgetExchange(budget, currencies)}
        comments={sheetTarget ? commentsByCell.get(commentCellKey(sheetCell(sheetTarget, budget.meta.currencyId).id, selectedDate)) ?? [] : []}
        commentsReadOnly={sheetTarget ? threadReadOnly() : true}
        canSetAmount={sheetTarget ? sheetCanSetAmount(sheetTarget) : false}
        onClose={() => setSheetTarget(null)}
        onSetAmount={() => {
          if (sheetTarget) {
            const debt = sheetDebtOf(sheetTarget)
            setLimitTarget({
              ...sheetCellTarget(sheetTarget),
              currencyId: sheetCell(sheetTarget, budget.meta.currencyId).currencyId,
              viaPlan: sheetTarget.kind === 'plan',
              setsPlan: sheetSetsPlan(sheetTarget),
              upcoming: upcomingQueryOf(sheetTarget),
              ...(debt ? { debt: { figures: debt, currencyId: sheetCell(sheetTarget, budget.meta.currencyId).currencyId } } : {}),
            })
            setSheetTarget(null)
          }
        }}
        onOpenComments={() => {
          if (sheetTarget) {
            openComments(sheetCellTarget(sheetTarget))
            setSheetTarget(null)
          }
        }}
        onShowTransactions={
          sheetTransactions
            ? () => {
                setTransactionsTarget(sheetTransactions)
                setSheetTarget(null)
              }
            : undefined
        }
        onEdit={
          sheetTarget && sheetEdit !== null
            ? () => {
                // the element's own edit dialog replaces the sheet
                setSheetTarget(null)
                menus.editFromSheet(sheetTarget)
              }
            : undefined
        }
        canEdit={sheetEdit === true}
        onDebtDetails={(id, tab) => {
          openDebtDetails(id, tab)
          setSheetTarget(null)
        }}
        canPlanDebt={menus.debtEditAccess}
      />

      <CommentsPanel
        open={commentsTarget !== null}
        onClose={() => setCommentsTarget(null)}
        title={commentsTarget ? elementDisplayName(commentsTarget.el.id, commentsTarget.el.name, t) : ''}
        anchor={commentsTarget?.anchor ?? null}
        budgetId={budget.meta.id}
        elementId={commentsTarget?.el.id ?? ''}
        period={selectedDate}
        comments={commentsTarget ? commentsByCell.get(commentCellKey(commentsTarget.el.id, selectedDate)) ?? [] : []}
        currentUserId={user?.id}
        canModerate={canConfigureBudget(budget.meta, user?.id)}
        readOnly={commentsTarget ? threadReadOnly() : true}
        truncated={commentsTruncated}
      />

      {/* a touch screen has an edit mode to choose; with a mouse both views edit on
          hover, so Configure opens the details at once */}
      <ResponsiveDialog open={configureOpen} onOpenChange={(o) => !o && setConfigureOpen(false)} title={t('budgets.page.budget.settings.button')}>
        <ul className="flex flex-col">
          {[
            { label: t('budgets.page.budget.settings.menu.edit'), allowed: editDetails, onSelect: () => setUpdateBudgetOpen(true) },
            { label: t('budgets.page.budget.settings.menu.edit_structure'), allowed: configure, onSelect: () => setEditMode(true) },
          ].map((option) => (
            <li key={option.label}>
              <button
                type="button"
                disabled={!option.allowed}
                className="w-full rounded-md px-2 py-2.5 text-left text-sm hover:bg-econumo-hover disabled:pointer-events-none disabled:opacity-50"
                onClick={() => {
                  setConfigureOpen(false)
                  option.onSelect()
                }}
              >
                {option.label}
                {option.allowed ? null : <span className="text-muted-foreground"> ({t('budgets.page.plan.menu.no_access')})</span>}
              </button>
            </li>
          ))}
        </ul>
      </ResponsiveDialog>

      <BudgetUpdateDialog open={updateBudgetOpen} budget={budget} onClose={() => setUpdateBudgetOpen(false)} />

      <BudgetTransactionsDialog budget={budget} element={transactionsTarget} onClose={() => setTransactionsTarget(null)} />
    </div>
  )
}
