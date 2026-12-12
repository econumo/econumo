import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { hashKey, keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { QueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import * as budgetApi from '@/api/budget'
import type { BudgetCommentDto, BudgetDto, BudgetTransactionListDto, BudgetMetaDto, BudgetPlanDto } from '@/api/dto/budget'
import type { CurrentUserDto } from '@/api/dto/user'
import type { Id } from '@/api/types'
import { isDebtForecastKey, queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { apiErrorMessage } from '@/lib/apiError'
import { classify } from '@/lib/keptKey'
import { compareNames } from '@/lib/collate'
import { METRICS, trackEvent } from '@/lib/metrics'
import { applyMove } from '@/lib/ordering'
import type { ElementMoveItem } from './elementMove'
import { UserOptions } from '@/api/dto/user'
import { useUserData, userOption } from '@/features/user/queries'
import { useCategories, usePayees, useTags } from '@/features/classifications/queries'
import { scheduleIconRefresh } from '@/features/iconSuggestion/refresh'
import { followsCurrentPeriod, useBudgetPeriodStore } from './budgetStore'
import { addMonths, monthDiff, PLAN_COLUMNS_MAX } from './planMath'
import { usePendingOps } from '@/features/pendingWrites/hooks'
import { patchBudgetLimit, patchPlanLimit } from '@/features/pendingWrites/limitPatches'
import { overlayBudget, overlayBudgetTransactions, overlayPlan } from '@/features/pendingWrites/overlay'
import { submitChange } from '@/features/pendingWrites/submit'
import { budgetCurrentPeriod, currentPeriod, periodStartDayOf } from './period'
import type { OwnErrorHandling } from '@/lib/appQueryClient'
import { useOnline } from '@/hooks/useOnline'
import { coveredPlan, findCoveringPlan } from './planCover'

export function useBudgets() {
  const { i18n } = useTranslation()
  const { data: user } = useUserData()
  return useQuery({
    queryKey: queryKeys.budgets,
    queryFn: budgetApi.getBudgetList,
    staleTime: TEN_MINUTES,
    // the list is unsorted on the wire; the settings page shows name asc (Vue parity).
    // Invites I have not accepted are surfaced by the sharing-requests modal, not the list.
    select: (items) =>
      items
        .filter((b) => b.ownerUserId === user?.id || b.access.some((a) => a.user.id === user?.id && a.isAccepted === 1))
        .sort((a, b) => compareNames(a.name, b.name, i18n.language)),
  })
}

export function useCreateBudget({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudget()
  return useMutation({
    meta: { handlesOwnErrors },
    mutationFn: async (form: budgetApi.CreateBudgetForm & { ownerUserId?: Id }) => {
      // Vue guard: a same-name own budget resolves without an API call
      const existing = queryClient
        .getQueryData<BudgetMetaDto[]>(queryKeys.budgets)
        ?.find((b) => b.name.toLowerCase() === form.name.toLowerCase() && (!form.ownerUserId || b.ownerUserId === form.ownerUserId))
      if (existing) {
        return existing
      }
      const { ownerUserId: _owner, ...payload } = form
      const meta = await budgetApi.createBudget(payload)
      // here, not in onSuccess: the dedupe above creates nothing
      if ((form.savingsAccountIds?.length ?? 0) > 0) {
        trackEvent(METRICS.BUDGET_SAVINGS_TOGGLE)
      }
      return meta
    },
    onSuccess: (meta) => {
      queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) => {
        const items = prev ?? []
        return items.some((b) => b.id === meta.id) ? items : [...items, meta]
      })
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
      invalidate()
      trackEvent(METRICS.BUDGET_CREATE, { periodStartDay: periodStartDayOf(meta) })
    },
  })
}

export type BudgetRoleCheck = 'configure' | 'updateLimits' | 'deleteEnvelope'

export function myBudgetRole(meta: BudgetMetaDto | undefined | null, userId: Id | undefined): string | null {
  if (!meta || !userId) {
    return null
  }
  return meta.access.find((a) => a.user.id === userId && a.isAccepted === 1)?.role ?? null
}

export function canConfigureBudget(meta: BudgetMetaDto | undefined | null, userId: Id | undefined): boolean {
  const role = myBudgetRole(meta, userId)
  return role === 'owner' || role === 'admin'
}

// Mirrors the backend's canUpdate (update-budget): guest is read-only.
export function canEditBudget(meta: BudgetMetaDto | undefined | null, userId: Id | undefined): boolean {
  const role = myBudgetRole(meta, userId)
  return role === 'owner' || role === 'admin' || role === 'user'
}

// Mirrors the backend's canUpdate on folders, envelopes, moves and element
// currencies: every role but guest reshapes the budget's structure. Deleting an
// envelope stays owner|admin (canDeleteEnvelope).
export function canEditStructure(meta: BudgetMetaDto | undefined | null, userId: Id | undefined): boolean {
  return canEditBudget(meta, userId)
}

export function canUpdateLimits(meta: BudgetMetaDto | undefined | null, userId: Id | undefined, selectedDate: string): boolean {
  const role = myBudgetRole(meta, userId)
  if (!(role === 'owner' || role === 'admin' || role === 'user')) {
    return false
  }
  // limits cannot be edited for months outside the budget's start and end
  if (!meta || meta.startedAt.slice(0, 7) > selectedDate.slice(0, 7)) {
    return false
  }
  return !meta.endedAt || selectedDate.slice(0, 7) <= meta.endedAt.slice(0, 7)
}

export function canDeleteEnvelope(meta: BudgetMetaDto | undefined | null, userId: Id | undefined): boolean {
  return canConfigureBudget(meta, userId)
}

// The user's default budget for the selected period. No default -> data: null
// (the Vue store rejects with 'Budget is not selected'; the page shows onboarding).
const DEFAULT_PERIOD_WAIT_MS = 2000

/** false while an unpicked default month may still move to the budget's current
 *  period (until the page's followCurrentPeriod ran for this budget, judged by the
 *  day the budget list carries), so the period fetches ask for the month shown */
export function useDefaultPeriodSettled(budgetId: Id | null): boolean {
  const selectedDate = useBudgetPeriodStore((s) => s.selectedDate)
  const followedFor = useBudgetPeriodStore((s) => s.periodFollowedFor)
  const follows = useBudgetPeriodStore((s) => followsCurrentPeriod(s))
  const { data: budgets, isPending, failureCount } = useBudgets()
  // the wait runs per budget: opening another budget while the list still hangs
  // waits again rather than inheriting a wait already used up
  const [waitedFor, setWaitedFor] = useState<Id | null>(null)
  useEffect(() => {
    if (!budgetId) {
      return
    }
    const timer = setTimeout(() => setWaitedFor(budgetId), DEFAULT_PERIOD_WAIT_MS)
    return () => clearTimeout(timer)
  }, [budgetId])
  const waitedOut = waitedFor !== null && waitedFor === budgetId
  if (!budgetId || followedFor === budgetId || !follows) {
    return true
  }
  // a list that failed once settles at once: waiting out its retries would hold
  // the page for seconds, and the budget's own meta picks the period instead; a
  // list that stalls (no answer at all) settles after a short wait the same way
  if (isPending && failureCount === 0 && !waitedOut) {
    return false
  }
  const meta = budgets?.find((b) => b.id === budgetId)
  return !meta || budgetCurrentPeriod(meta) === selectedDate
}

// One definition for the page and for useKeepBudgetMonths, so the months kept
// for offline use land under the very keys the page reads.
export function budgetQueryOptions(budgetId: Id | null, period: string) {
  return {
    queryKey: [...queryKeys.budget, budgetId ?? 'none', period] as const,
    queryFn: (): Promise<BudgetDto | null> => (budgetId ? budgetApi.getBudget(budgetId, period) : Promise.resolve(null)),
    staleTime: TEN_MINUTES,
    // no default budget needs no server: offline, 'online' would pause the
    // query and the page would say the month is not saved instead of offering
    // to create a budget
    networkMode: budgetId ? ('online' as const) : ('always' as const),
  }
}

export function useBudget() {
  const { data: user } = useUserData()
  const selectedDate = useBudgetPeriodStore((s) => s.selectedDate)
  const resetFoldsFor = useBudgetPeriodStore((s) => s.resetFoldsFor)
  const budgetId = userOption(user, UserOptions.BUDGET)
  const periodSettled = useDefaultPeriodSettled(budgetId)
  const ops = usePendingOps()
  // Placeholder data is another period's: its waiting limits are matched by the
  // period it really holds, never the selected one.
  const shownPeriod = useRef(selectedDate)

  useEffect(() => {
    if (budgetId) {
      resetFoldsFor(budgetId)
    }
  }, [budgetId, resetFoldsFor])

  const query = useQuery<BudgetDto | null>({
    ...budgetQueryOptions(budgetId, selectedDate),
    enabled: user !== undefined && periodSettled,
    // month switches keep showing the previous period instead of a blank page
    placeholderData: keepPreviousData,
  })
  if (!query.isPlaceholderData) {
    shownPeriod.current = selectedDate
  }
  const period = shownPeriod.current
  const { data } = query
  const overlaid = useMemo(() => (data && budgetId ? overlayBudget(data, ops, budgetId, period) : data), [data, ops, budgetId, period])
  return { ...query, data: overlaid, dataPeriod: period } as typeof query & { dataPeriod: string }
}

// the plan of an element carrying a debt is that debt's payment in its forecast
function invalidateDebtForecasts(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ predicate: (q) => isDebtForecastKey(q.queryKey) })
}

export function useSetLimit() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { budgetId: Id; elementId: Id; period: string; amount: string | null }) =>
      submitChange(queryClient, { kind: 'limit', ...form }, (opts) => budgetApi.setLimit(form, opts)),
    onMutate: async (form) => {
      // optimistic budgeted patch with rollback (Vue parity: instant cell feedback)
      const key = [...queryKeys.budget, form.budgetId, form.period]
      await queryClient.cancelQueries({ queryKey: key })
      return { patch: patchBudgetLimit(queryClient, key, form) }
    },
    onError: (_err, _form, context) => context?.patch.withdraw(),
    // A queued change is not an error: the overlay shows it, so the raw cache
    // goes back to server truth and a discarded change leaves nothing behind.
    // A direct success is confirmed (caches invalidated, metric fired) by
    // submitChange, a queued one by the sender once it lands.
    onSuccess: (res, _form, context) => {
      if (res.queued) {
        context?.patch.withdraw()
      } else {
        context?.patch.confirm()
      }
    },
  })
}

export const PLAN_BUFFER = 2

const PLAN_MONTHS_MAX = 24

export function planFetchWindow(firstMonth: string, visibleMonths: number, startDay: number, now?: Date): { from: string; months: number } {
  // buffer both sides so arrow navigation renders instantly
  const buffered = addMonths(firstMonth, -PLAN_BUFFER)
  const end = addMonths(firstMonth, visibleMonths + PLAN_BUFFER)
  // The server books only what precedes the window and the projections add the
  // unmet plans of the current and later months inside it, so a window ahead of
  // the current month must reach back to it, or every projected balance drops
  // the months in between. Past the server's month cap it cannot.
  const cur = currentPeriod(startDay, now)
  if (buffered > cur && monthDiff(cur, end) <= PLAN_MONTHS_MAX) {
    return { from: cur, months: monthDiff(cur, end) }
  }
  return { from: buffered, months: Math.min(visibleMonths + 2 * PLAN_BUFFER, PLAN_MONTHS_MAX) }
}

export function budgetPlanQueryOptions(budgetId: Id | null, from: string, months: number) {
  return {
    queryKey: [...queryKeys.budgetPlan, budgetId ?? 'none', from, months] as const,
    queryFn: (): Promise<BudgetPlanDto | null> => (budgetId ? budgetApi.getBudgetPlan(budgetId, from, months) : Promise.resolve(null)),
    staleTime: TEN_MINUTES,
  }
}

/** periods before the earliest kept one the kept plan window reaches back */
export const KEPT_PLAN_REACH = 6

/** the plan window useKeepBudgetMonths keeps: from KEPT_PLAN_REACH periods before
 *  the previous period to the next period plus the widest Plan grid (which starts
 *  a column before the selected month, or at the budget's start when that is
 *  later), so every Plan or Budget view opened on a kept period falls inside it
 *  offline. 21 months; were it over the server's cap, the months ahead win. */
export function keptPlanWindow(current: string): { from: string; months: number } {
  const to = addMonths(current, 1 + PLAN_COLUMNS_MAX)
  const from = addMonths(current, -1 - KEPT_PLAN_REACH)
  const months = Math.min(monthDiff(from, to) + 1, PLAN_MONTHS_MAX)
  return { from: addMonths(to, -(months - 1)), months }
}

/** the Budget view's plan months. Within one period of the current one it is the
 *  kept window (less the buffer planFetchWindow adds back), so the previous,
 *  current and next period share it. Further away the window runs from the
 *  selected month, or from the current period to it: the server books only what
 *  precedes the window, so a future month's Balance needs every unmet plan from
 *  the current period on inside it. */
export function monthPlanSpan(selected: string, current: string): { first: string; visible: number } {
  if (Math.abs(monthDiff(current, selected)) <= 1) {
    const kept = keptPlanWindow(current)
    return { first: addMonths(kept.from, PLAN_BUFFER), visible: kept.months - 2 * PLAN_BUFFER }
  }
  const first = selected < current ? selected : current
  return { first, visible: monthDiff(first, selected) + 1 }
}

export function useBudgetPlan(budgetId: Id | null, firstMonth: string, visibleMonths: number, startDay: number) {
  const { from, months } = planFetchWindow(firstMonth, visibleMonths, startDay)
  const { queryKey: planKey, ...planOptions } = budgetPlanQueryOptions(budgetId, from, months)
  const ops = usePendingOps()
  const online = useOnline()
  const queryClient = useQueryClient()
  const select = useCallback(
    (plan: BudgetPlanDto | null) => (plan && budgetId ? overlayPlan(plan, ops, budgetId) : plan),
    [ops, budgetId],
  )
  const query = useQuery<BudgetPlanDto | null>({
    ...planOptions,
    queryKey: planKey,
    enabled: budgetId !== null,
    // shifting months keeps showing the previous window instead of a blank sheet
    placeholderData: keepPreviousData,
    select,
  })
  // Offline, a window this device never fetched under its own key (another width,
  // a clamped start, a period that rolled over) is served from a cached window
  // of the budget holding all its months. Only ever returned, never stored under
  // this key, so the next online fetch replaces it.
  const ownData = query.data !== undefined && !query.isPlaceholderData
  // once served, the cover stays until the key has data of its own: when the
  // connection returns the paused fetch resumes, and the window must not drop
  // to a loader until it lands; online, a failed fetch drops it so the error
  // and Retry show instead of the older window
  const keyHash = hashKey(planKey)
  const coveringKey = useRef<string | null>(null)
  const resuming = coveringKey.current === keyHash && !(online && query.isError)
  const wantsCover = budgetId !== null && !ownData && (!online || query.fetchStatus === 'paused' || resuming)
  const coverFirst = [firstMonth, currentPeriod(startDay)].sort()[0]
  const coverLast = addMonths(firstMonth, visibleMonths - 1)
  const cover = useSyncExternalStore(
    useCallback((onChange: () => void) => queryClient.getQueryCache().subscribe(onChange), [queryClient]),
    () => (wantsCover && budgetId ? findCoveringPlan(queryClient, budgetId, coverFirst, coverLast) : undefined),
  )
  const fetchLast = addMonths(from, months - 1)
  const covered = useMemo(
    () => (cover && budgetId ? overlayPlan(coveredPlan(cover, fetchLast), ops, budgetId) : undefined),
    [cover, fetchLast, ops, budgetId],
  )
  coveringKey.current = covered ? keyHash : null
  if (covered) {
    return {
      ...query,
      data: covered,
      isPlaceholderData: false,
      isPending: false,
      isSuccess: true,
      isError: false,
      error: null,
      status: 'success',
      fetchFrom: from,
      planKey,
    } as typeof query & { fetchFrom: string; planKey: typeof planKey }
  }
  return { ...query, fetchFrom: from, planKey }
}

export function usePlanSetLimit(planKey: readonly unknown[]) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { budgetId: Id; elementId: Id; period: string; amount: string | null; monthIndex: number }) =>
      submitChange(
        queryClient,
        { kind: 'limit', budgetId: form.budgetId, elementId: form.elementId, period: form.period, amount: form.amount },
        (opts) => budgetApi.setLimit({ budgetId: form.budgetId, elementId: form.elementId, period: form.period, amount: form.amount }, opts),
      ),
    onMutate: async (form) => {
      await queryClient.cancelQueries({ queryKey: planKey })
      return { patch: patchPlanLimit(queryClient, planKey, { elementId: form.elementId, monthIndex: form.monthIndex, planned: form.amount ?? '' }) }
    },
    onError: (_err, _form, context) => context?.patch.withdraw(),
    onSuccess: (res, _form, context) => {
      if (res.queued) {
        context?.patch.withdraw()
      } else {
        context?.patch.confirm()
      }
    },
  })
}

export function useFillPlannedCells(planKey: readonly unknown[]) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { budgetId: Id; elementId: Id; amount: string; targets: { period: string; monthIndex: number }[] }) =>
      Promise.all(
        form.targets.map((t) => {
          const amount = form.amount === '' ? null : form.amount
          return submitChange(
            queryClient,
            { kind: 'limit', budgetId: form.budgetId, elementId: form.elementId, period: t.period, amount },
            (opts) => budgetApi.setLimit({ budgetId: form.budgetId, elementId: form.elementId, period: t.period, amount }, opts),
          )
        }),
      ),
    onMutate: async (form) => {
      await queryClient.cancelQueries({ queryKey: planKey })
      return { patches: form.targets.map((t) => patchPlanLimit(queryClient, planKey, { elementId: form.elementId, monthIndex: t.monthIndex, planned: form.amount })) }
    },
    onSuccess: (results, _form, context) => {
      trackEvent(METRICS.BUDGET_PLAN_FILL_RIGHT)
      // waiting targets show through the overlay; the raw cache keeps server truth
      results.forEach((r, i) => {
        if (r.queued) {
          context?.patches[i]?.withdraw()
        }
      })
    },
    // No partial rollback: any failure means some months may have landed, so both a
    // success and a failure need the same resync — the budget-page caches (every
    // month: a savings plan moves the projected balance of the months after it too)
    // plus every cached plan window of the budget — from the server rather than trusting the
    // optimistic patch. Invalidating here (not split across onSuccess/onError) also
    // means it happens exactly once regardless of outcome.
    onSettled: (_res, _err, form, context) => {
      context?.patches.forEach((patch) => patch.confirm())
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.budget, form.budgetId] })
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.budgetPlan, form.budgetId] })
      invalidateDebtForecasts(queryClient)
    },
  })
}

function useInvalidateBudget() {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
    void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
  }
}

// An envelope's membership decides what its debt counts, and a deleted
// envelope or a row's currency takes its debt with it; the debts prefix
// covers each debt's details and forecast too.
function useInvalidateBudgetAndDebts() {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudget()
  return () => {
    invalidate()
    void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
  }
}

export function useCreateEnvelope() {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: budgetApi.createEnvelope,
    onSuccess: (item) => {
      invalidate()
      scheduleIconRefresh(queryClient, 'envelope', item.icon)
      trackEvent(METRICS.BUDGET_ENVELOPE_CREATE)
    },
  })
}

export function useUpdateEnvelope() {
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: budgetApi.updateEnvelope,
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_ENVELOPE_UPDATE)
    },
  })
}

export function useDeleteEnvelope() {
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: ({ budgetId, id }: { budgetId: Id; id: Id }) => budgetApi.deleteEnvelope(budgetId, id),
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_ENVELOPE_DELETE)
    },
  })
}

export function useCreateBudgetFolder() {
  const invalidate = useInvalidateBudget()
  return useMutation({
    mutationFn: budgetApi.createBudgetFolder,
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_FOLDER_CREATE)
    },
  })
}

export function useUpdateBudgetFolder() {
  const invalidate = useInvalidateBudget()
  return useMutation({
    mutationFn: budgetApi.updateBudgetFolder,
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_FOLDER_UPDATE)
    },
  })
}

export function useDeleteBudgetFolder() {
  const invalidate = useInvalidateBudget()
  return useMutation({
    mutationFn: ({ budgetId, id }: { budgetId: Id; id: Id }) => budgetApi.deleteBudgetFolder(budgetId, id),
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_FOLDER_DELETE)
    },
  })
}

export function useMoveBudgetFolder() {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudget()
  const selectedDate = useBudgetPeriodStore((s) => s.selectedDate)
  return useMutation({
    mutationFn: ({ budgetId, id, afterId }: { budgetId: Id; id: Id; afterId: Id | null }) =>
      budgetApi.moveBudgetFolder(budgetId, id, afterId),
    // optimistic folder positions with rollback — a dropped folder must land
    // instantly, not after the server round-trip
    onMutate: async ({ budgetId, id, afterId }) => {
      const key = [...queryKeys.budget, budgetId, selectedDate]
      await queryClient.cancelQueries({ queryKey: key })
      const previous = queryClient.getQueryData<BudgetDto | null>(key)
      queryClient.setQueryData<BudgetDto | null>(key, (prev) => {
        if (!prev) {
          return prev
        }
        const ordered = [...prev.structure.folders].sort((a, b) => a.position - b.position)
        return {
          ...prev,
          structure: { ...prev.structure, folders: applyMove(ordered, id, afterId) },
        }
      })
      return { previous, key }
    },
    onError: (_err, _form, context) => {
      if (context) {
        queryClient.setQueryData(context.key, context.previous)
      }
    },
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_FOLDER_CHANGE_ORDER)
    },
  })
}

// a category placed outside an envelope leaves the one it sat in
export function useMoveElement() {
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: ({ budgetId, item }: { budgetId: Id; item: ElementMoveItem }) =>
      budgetApi.moveElement(budgetId, item.id, item.folderId, item.afterId),
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_CHANGE_ORDER_ELEMENT)
    },
  })
}

// an account created from the budget's Savings line joins the budget as a savings member
export function useAddSavingsAccount() {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudget()
  return useMutation({
    mutationFn: ({ budgetId, accountId }: { budgetId: Id; accountId: Id }) => budgetApi.addAccount(budgetId, accountId, true),
    onSuccess: () => {
      invalidate()
      // a debt counts only the payments on its budget's accounts
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_SAVINGS_TOGGLE)
    },
  })
}

// joining an envelope changes its membership, as editing the envelope's categories does
export function useMoveIntoEnvelope() {
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: ({ budgetId, id, envelopeId }: { budgetId: Id; id: Id; envelopeId: Id }) => budgetApi.moveIntoEnvelope(budgetId, id, envelopeId),
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_ENVELOPE_UPDATE)
    },
  })
}

export function useChangeElementCurrency() {
  const invalidate = useInvalidateBudgetAndDebts()
  return useMutation({
    mutationFn: budgetApi.changeElementCurrency,
    onSuccess: () => {
      invalidate()
      trackEvent(METRICS.BUDGET_ELEMENT_CHANGE_CURRENCY)
    },
  })
}

function sameIdSet(a: Id[], b: Id[]): boolean {
  const set = new Set(a)
  return set.size === new Set(b).size && b.every((id) => set.has(id))
}

export function useUpdateBudgetDetail({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const queryClient = useQueryClient()
  const invalidate = useInvalidateBudget()
  return useMutation({
    meta: { handlesOwnErrors },
    // previousSavingsAccountIds is client-only: the set the dialog opened with,
    // so the metric fires only when the request actually changes a flag
    mutationFn: ({ previousSavingsAccountIds: _prev, ...form }: budgetApi.UpdateBudgetForm & { previousSavingsAccountIds?: Id[] }) =>
      budgetApi.updateBudget(form),
    onSuccess: (meta, variables) => {
      const before = queryClient.getQueryData<BudgetMetaDto[]>(queryKeys.budgets)?.find((b) => b.id === variables.id)
      queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) =>
        (prev ?? []).map((b) => (b.id === meta.id ? meta : b)),
      )
      invalidate()
      // a debt counts only the payments on its budget's accounts, and a debt on
      // a row with no currency of its own follows the budget's currency
      if (variables.accountIds !== undefined || before?.currencyId !== variables.currencyId) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      }
      trackEvent(METRICS.BUDGET_UPDATE)
      if (variables.endDate !== undefined) trackEvent(METRICS.BUDGET_SET_END_DATE)
      // the dialog sends the day only when it differs from the stored one; the
      // transaction lists are keyed by period key, so a new day changes their window
      if (variables.periodStartDay !== undefined) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.budgetTransactions })
        // an older server ignores the day and answers without it: report only what was stored
        if (meta.periodStartDay !== undefined) {
          trackEvent(METRICS.BUDGET_PERIOD_START_DAY_CHANGE, { periodStartDay: meta.periodStartDay })
        }
      }
      if (variables.savingsAccountIds !== undefined && !sameIdSet(variables.savingsAccountIds, variables.previousSavingsAccountIds ?? [])) {
        trackEvent(METRICS.BUDGET_SAVINGS_TOGGLE)
      }
    },
  })
}

export function useBudgetTransactions(params: budgetApi.BudgetTransactionsParams | null) {
  const ops = usePendingOps()
  const { data: categories } = useCategories()
  const { data: payees } = usePayees()
  const { data: tags } = useTags()
  const { data: budgets } = useBudgets()
  const meta = budgets?.find((b) => b.id === params?.budgetId)
  const select = useCallback((list: BudgetTransactionListDto) => {
    const lookups = { categories, payees, tags }
    const listing = params ? { params: [params], meta } : undefined
    return { ...list, items: overlayBudgetTransactions(list.items, ops, lookups, listing), upcoming: overlayBudgetTransactions(list.upcoming, ops, lookups, listing) }
  }, [ops, categories, payees, tags, params, meta])
  return useQuery({
    queryKey: [...queryKeys.budgetTransactions, params],
    queryFn: () => budgetApi.getBudgetTransactions(params as budgetApi.BudgetTransactionsParams),
    enabled: params !== null,
    select,
  })
}

export function useGrantBudgetAccess({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors },
    mutationFn: (form: { budgetId: Id; userId: Id; role: string }) => budgetApi.grantAccess(form),
    onSuccess: (items) => {
      queryClient.setQueryData(queryKeys.budgets, items)
      trackEvent(METRICS.BUDGET_GRANT_ACCESS)
    },
  })
}

export function useRevokeBudgetAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { budgetId: Id; userId: Id }) => budgetApi.revokeAccess(form),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_REVOKE_ACCESS)
    },
  })
}

export function useAcceptBudgetAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (budgetId: Id) => budgetApi.acceptAccess(budgetId),
    onSuccess: (items) => {
      queryClient.setQueryData(queryKeys.budgets, items)
      // accepting can change the default budget option + budget visibility
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
      // access also unlocks the owner's classifications and custom currencies
      // referenced by the budget's elements
      void queryClient.invalidateQueries({ queryKey: queryKeys.categories })
      void queryClient.invalidateQueries({ queryKey: queryKeys.tags })
      void queryClient.invalidateQueries({ queryKey: queryKeys.currencies })
      void queryClient.invalidateQueries({ queryKey: queryKeys.currencyRates })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_ACCEPT_ACCESS)
    },
  })
}

export function useDeclineBudgetAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (budgetId: Id) => budgetApi.declineAccess(budgetId),
    onSuccess: (_r, budgetId) => {
      // drop it synchronously so the invite disappears before the refetch lands
      queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) => (prev ?? []).filter((b) => b.id !== budgetId))
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_DECLINE_ACCESS)
    },
  })
}

export function useDeleteBudget() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: Id) => budgetApi.deleteBudget(id),
    onSuccess: (_r, id) => {
      queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) => (prev ?? []).filter((b) => b.id !== id))
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
      // the budget's debts go with it
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_DELETE)
    },
  })
}

/** replaces the budget's meta row in the list cache (archive/unarchive return it) */
function useReplaceBudgetMeta() {
  const queryClient = useQueryClient()
  return (meta: BudgetMetaDto) => {
    queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) =>
      (prev ?? []).map((b) => (b.id === meta.id ? meta : b)),
    )
    void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
    // an archived budget's debts are read-only
    void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
  }
}

export function useArchiveBudget() {
  const replace = useReplaceBudgetMeta()
  return useMutation({
    mutationFn: (id: Id) => budgetApi.archiveBudget(id),
    onSuccess: (meta) => {
      replace(meta)
      trackEvent(METRICS.BUDGET_ARCHIVE)
    },
  })
}

export function useUnarchiveBudget() {
  const replace = useReplaceBudgetMeta()
  return useMutation({
    mutationFn: (id: Id) => budgetApi.unarchiveBudget(id),
    onSuccess: (meta) => {
      replace(meta)
      trackEvent(METRICS.BUDGET_UNARCHIVE)
    },
  })
}

export function useCloneBudget() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: budgetApi.CloneBudgetForm) => budgetApi.cloneBudget(form),
    onSuccess: (meta) => {
      queryClient.setQueryData<BudgetMetaDto[]>(queryKeys.budgets, (prev) => [...(prev ?? []), meta])
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      // the copy has the debts of the budget it was cloned from
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      trackEvent(METRICS.BUDGET_CLONE)
    },
  })
}

// A row posted from this device whose create has not answered: it has no server id yet, so it
// can be neither edited nor deleted.
export type CommentRow = BudgetCommentDto & { pending?: true }

type CommentListData = { items: CommentRow[]; truncated: boolean }

/** Cache key for one cell's thread: element external id + first-of-month period. */
export function commentCellKey(elementId: Id, period: string): string {
  return `${elementId}|${period}`
}

export function useBudgetComments(budgetId: Id | null, from: string, months: number) {
  const key = [...queryKeys.budgetComments, budgetId ?? 'none', from, months] as const
  const query = useQuery({
    queryKey: key,
    queryFn: () => budgetApi.getCommentList({ budgetId: budgetId as Id, from, months }),
    enabled: budgetId !== null,
    staleTime: TEN_MINUTES,
  })
  const byCell = useMemo(() => {
    const map = new Map<string, BudgetCommentDto[]>()
    for (const item of query.data?.items ?? []) {
      const cell = commentCellKey(item.elementId, item.period)
      const bucket = map.get(cell)
      if (bucket) {
        bucket.push(item)
      } else {
        map.set(cell, [item])
      }
    }
    return map
  }, [query.data])
  return { ...query, items: query.data?.items ?? [], truncated: query.data?.truncated ?? false, byCell, commentsKey: key }
}

// this budget's cached comment lists, across every fetched window
function budgetCommentsFilter(budgetId: Id) {
  return { queryKey: queryKeys.budgetComments, predicate: (query: { queryKey: readonly unknown[] }) => query.queryKey[1] === budgetId }
}

export function useCreateComment(budgetId: Id) {
  const queryClient = useQueryClient()
  const filter = budgetCommentsFilter(budgetId)
  const dropPending = (pendingId: string) =>
    queryClient.setQueriesData<CommentListData>(filter, (data) =>
      data ? { ...data, items: data.items.filter((c) => c.id !== pendingId) } : data,
    )
  return useMutation({
    // A caller that may resend the same comment passes one key for every attempt: a resend
    // after a lost answer is then answered as a replay (null) instead of storing a second copy.
    mutationFn: async ({ idempotencyKey, ...form }: { idempotencyKey: string; elementId: Id; period: string; comment: string }): Promise<BudgetCommentDto | null> => {
      try {
        return await budgetApi.createComment({ budgetId, ...form }, { idempotencyKey })
      } catch (err) {
        if (classify(err) === 'replay') return null
        throw err
      }
    },
    onMutate: async (form) => {
      // a read cancelled here (a replay's read back among them) is started again once this post settles
      const interrupted = queryClient.isFetching(filter) > 0
      await queryClient.cancelQueries(filter)
      // a cache peek, never a fetch: subscribing via useUserData() here would pull in
      // getUserData's side effect of probing get-identity-list on every comment created
      const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
      const now = new Date().toISOString().slice(0, 19).replace('T', ' ')
      const pendingId = `pending:${form.idempotencyKey}`
      const optimistic: CommentRow = {
        id: pendingId,
        pending: true,
        elementId: form.elementId,
        period: form.period,
        comment: form.comment,
        author: user ? { id: user.id, avatar: user.avatar, name: user.name } : { id: '', avatar: '', name: '' },
        createdAt: now,
        updatedAt: now,
      }
      queryClient.setQueriesData<CommentListData>(filter, (data) =>
        data ? { ...data, items: [...data.items.filter((c) => c.id !== pendingId), optimistic] } : data,
      )
      return { pendingId, interrupted }
    },
    // A read started while this post waited (another comment's edit refetches the thread) may
    // land after the row was put in and drop it, so it is read again.
    onSettled: (item, _err, _form, context) => {
      const raced = item !== null && item !== undefined && queryClient.isFetching(filter) > 0
      if (context?.interrupted || raced) void queryClient.invalidateQueries(filter)
    },
    onError: (err, _form, context) => {
      if (context) dropPending(context.pendingId)
      toast.error(apiErrorMessage(err), { id: 'budget-comment-error' })
    },
    onSuccess: (item, _form, context) => {
      trackEvent(METRICS.BUDGET_CREATE_COMMENT)
      if (item === null) {
        // An earlier attempt stored it: the thread read back holds it, under its server id. A
        // read cancelled by another post, or failed, must not leave this row waiting for good.
        // Dropping it writes the windows that were not refetched (inactive ones) as fresh, so
        // they are marked stale again without a fetch.
        void queryClient.invalidateQueries(filter).finally(() => {
          dropPending(context.pendingId)
          void queryClient.invalidateQueries({ ...filter, refetchType: 'none' })
        })
        return
      }
      // only this post's row: a refetch would drop the rows of posts still waiting
      queryClient.setQueriesData<CommentListData>(filter, (data) => {
        if (!data) return data
        const rest = data.items.filter((c) => c.id !== item.id)
        const at = rest.findIndex((c) => c.id === context.pendingId)
        if (at === -1) return { ...data, items: [...rest, item] }
        return { ...data, items: rest.map((c, i) => (i === at ? item : c)) }
      })
    },
  })
}

export function useUpdateComment(budgetId: Id) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { id: Id; comment: string }) => budgetApi.updateComment(form),
    onError: (err) => {
      toast.error(apiErrorMessage(err), { id: 'budget-comment-error' })
    },
    onSuccess: () => {
      trackEvent(METRICS.BUDGET_UPDATE_COMMENT)
      void queryClient.invalidateQueries(budgetCommentsFilter(budgetId))
    },
  })
}

export function useDeleteComment(budgetId: Id) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { id: Id }) => budgetApi.deleteComment(form),
    onError: (err) => {
      toast.error(apiErrorMessage(err), { id: 'budget-comment-error' })
    },
    onSuccess: () => {
      trackEvent(METRICS.BUDGET_DELETE_COMMENT)
      void queryClient.invalidateQueries(budgetCommentsFilter(budgetId))
    },
  })
}
