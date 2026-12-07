import { type QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as recurringApi from '@/api/recurring'
import type { CreateRecurringDto, PostRecurringPayload, RecurringDto, SkipRecurringPayload, UpdateRecurringDto } from '@/api/dto/recurring'
import type { Id } from '@/api/types'
import type { TransactionDto } from '@/api/dto/transaction'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { apiFieldErrors, toastRefusal } from '@/lib/apiError'
import { invalidateAfterWrite } from '@/lib/appQueryClient'
import { classify } from '@/lib/keptKey'
import { beginLocalWrite, noteOwnWrite, patchTransactions } from '@/features/transactions/revisionTracking'

function byNextPayment(items: RecurringDto[]): RecurringDto[] {
  return [...items].sort((a, b) => (a.nextPaymentAt < b.nextPaymentAt ? -1 : a.nextPaymentAt > b.nextPaymentAt ? 1 : 0))
}

export function useRecurring() {
  return useQuery({
    queryKey: queryKeys.recurring,
    queryFn: recurringApi.getRecurringList,
    staleTime: TEN_MINUTES,
    select: byNextPayment,
  })
}

// a template without the field (an older cached list) reads as active
export function isCompletedRecurring(rt: RecurringDto): boolean {
  return rt.completedAt !== null && rt.completedAt !== undefined
}

export function useActiveRecurring() {
  return useQuery({
    queryKey: queryKeys.recurring,
    queryFn: recurringApi.getRecurringList,
    staleTime: TEN_MINUTES,
    select: (items) => byNextPayment(items).filter((r) => !isCompletedRecurring(r)),
  })
}

/** A write's body, and the Idempotency-Key a form keeps across its Saves (absent = a fresh one per request). */
export interface Keyed<T> {
  payload: T
  idempotencyKey?: string
}

// What a create, post or skip may have changed: the templates, the upcoming money
// in budget and plan figures, the low balance warnings, and the posted row with its
// accounts. Shared by the success path and the replay path, which has no result to patch in.
export function invalidateAfterRecurringWrite(queryClient: QueryClient): void {
  for (const key of [
    queryKeys.recurring,
    queryKeys.budget,
    queryKeys.debts,
    queryKeys.budgetPlan,
    queryKeys.budgetTransactions,
    queryKeys.notifications,
    queryKeys.transactions,
    queryKeys.accounts,
  ]) {
    void queryClient.invalidateQueries({ queryKey: key })
  }
}

// A replay (an earlier request under the same key committed) or a stale
// occurrence (posted or skipped already, here or elsewhere) both mean the
// payment the user acted on is handled: nothing to report.
export function isOccurrenceHandled(err: unknown): boolean {
  return classify(err) === 'replay' || apiFieldErrors(err, 'expectedNextPaymentAt') !== undefined
}

// The handled outcomes reject the mutation, which skips the app-wide
// after-write invalidation, so they run it here.
function refreshHandledOccurrence(queryClient: QueryClient): void {
  invalidateAfterRecurringWrite(queryClient)
  invalidateAfterWrite(queryClient)
}

// every template change moves the upcoming money the budget and plan figures
// include, the budget transaction list's upcoming rows and the low balance warnings
function useInvalidateBudgetUpcoming() {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
    void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
    void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
    void queryClient.invalidateQueries({ queryKey: queryKeys.budgetTransactions })
    void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
  }
}

function useReplaceRecurring() {
  const queryClient = useQueryClient()
  const invalidateBudget = useInvalidateBudgetUpcoming()
  return (item: RecurringDto) => {
    invalidateBudget()
    queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, (prev) => {
      const items = prev ?? []
      return items.some((r) => r.id === item.id) ? items.map((r) => (r.id === item.id ? item : r)) : [...items, item]
    })
  }
}

export function useCreateRecurring() {
  const queryClient = useQueryClient()
  const replace = useReplaceRecurring()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<CreateRecurringDto>) => recurringApi.createRecurring(payload, { idempotencyKey }),
    onSuccess: (item, { payload: form }) => {
      replace(item)
      // created FROM a transaction: the backend linked the source to the new
      // template, so mirror that here and the recurring sign shows up on the
      // account list without a refetch
      if (form.sourceTransactionId) {
        patchTransactions(queryClient, (rows) =>
          rows.map((tx) => (tx.id === form.sourceTransactionId ? { ...tx, recurringId: item.id } : tx)),
        )
      }
      invalidateAfterRecurringWrite(queryClient)
    },
  })
}

export function useUpdateRecurring() {
  const replace = useReplaceRecurring()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<UpdateRecurringDto>) => recurringApi.updateRecurring(payload, { idempotencyKey }),
    onSuccess: replace,
  })
}

export function useDeleteRecurring() {
  const queryClient = useQueryClient()
  const invalidateBudget = useInvalidateBudgetUpcoming()
  return useMutation({
    mutationFn: (id: Id) => recurringApi.deleteRecurring(id),
    onSuccess: (_res, id) => {
      invalidateBudget()
      queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, (prev) => (prev ?? []).filter((r) => r.id !== id))
      // mirror the backend's ON DELETE SET NULL: posted transactions lose their
      // link too, so the recurring sign leaves the account list without a
      // refetch
      patchTransactions(queryClient, (rows) => rows.map((tx) => (tx.recurringId === id ? { ...tx, recurringId: null } : tx)))
    },
  })
}

// skipping the last payment completes the series on the server; the refetch
// keeps the list in step with it
export function useSkipRecurring() {
  const queryClient = useQueryClient()
  const replace = useReplaceRecurring()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<SkipRecurringPayload>) => recurringApi.skipRecurring(payload, { idempotencyKey }),
    onSuccess: (item) => {
      replace(item)
      invalidateAfterRecurringWrite(queryClient)
    },
    onError: (err) => {
      if (isOccurrenceHandled(err)) {
        refreshHandledOccurrence(queryClient)
        return
      }
      toastRefusal(err)
      void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
    },
  })
}

export function useCompleteRecurring() {
  const queryClient = useQueryClient()
  const replace = useReplaceRecurring()
  return useMutation({
    mutationFn: (id: Id) => recurringApi.completeRecurring(id),
    onSuccess: (item) => {
      replace(item)
      trackEvent(METRICS.RECURRING_COMPLETE)
    },
    onError: (err) => {
      toastRefusal(err)
      void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
    },
  })
}

export function useUncompleteRecurring() {
  const queryClient = useQueryClient()
  const replace = useReplaceRecurring()
  return useMutation({
    mutationFn: (id: Id) => recurringApi.uncompleteRecurring(id),
    onSuccess: (item) => {
      replace(item)
      trackEvent(METRICS.RECURRING_UNCOMPLETE)
    },
    onError: (err) => {
      toastRefusal(err)
      void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
    },
  })
}

// the server completes the series when the schedule moves past the end date;
// until the refetch lands, a local stamp keeps the template out of the due
// lists
function afterPost(rt: RecurringDto, nextPaymentAt: string): RecurringDto {
  const pastEnd = rt.endsAt != null && nextPaymentAt.slice(0, 10) > rt.endsAt.slice(0, 10)
  if (!pastEnd || isCompletedRecurring(rt)) return { ...rt, nextPaymentAt }
  return { ...rt, nextPaymentAt, completedAt: new Date().toISOString().slice(0, 19).replace('T', ' ') }
}

// A refusal is usually a series completed on another device: the refetch drops
// it. toastRefusals is off for a caller that shows the refusal itself. A handled
// occurrence is never toasted, and the mutation still rejects with the raw error.
export function usePostRecurring({ toastRefusals = true }: { toastRefusals?: boolean } = {}) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<PostRecurringPayload>) => recurringApi.postRecurring(payload, { idempotencyKey }),
    onSuccess: (result, { payload }) => {
      const patch = beginLocalWrite(queryClient)
      if (patch) {
        noteOwnWrite(result.accounts, [result.item.accountId, result.item.accountRecipientId])
      }
      queryClient.setQueryData(queryKeys.accounts, result.accounts)
      if (patch) {
        queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, (prev) => [result.item, ...(prev ?? [])])
      }
      queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, (prev) =>
        (prev ?? []).map((r) => (r.id === payload.recurringId ? afterPost(r, result.nextPaymentAt) : r)),
      )
      invalidateAfterRecurringWrite(queryClient)
    },
    onError: (err) => {
      if (isOccurrenceHandled(err)) {
        refreshHandledOccurrence(queryClient)
        return
      }
      if (toastRefusals) toastRefusal(err)
      void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
    },
  })
}

// For a quick Post or Skip: the preview closes once the payment is handled,
// whether by this tap or, as the server reports, already.
export function closeWhenHandled(close: () => void) {
  return {
    onSuccess: close,
    onError: (err: unknown) => {
      if (isOccurrenceHandled(err)) close()
    },
  }
}
