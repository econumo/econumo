import { type QueryClient, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import * as recurringApi from '@/api/recurring'
import type { CreateRecurringDto, PostRecurringPayload, RecurringDto, SkipRecurringPayload, UpdateRecurringDto } from '@/api/dto/recurring'
import type { Id } from '@/api/types'
import type { TransactionDto } from '@/api/dto/transaction'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { apiFieldErrors, toastRefusal, toastWriteError } from '@/lib/apiError'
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

// Every template change moves the upcoming money the budget and plan figures
// include, the budget transaction list's upcoming rows and the low balance warnings.
const BUDGET_UPCOMING_KEYS = [
  queryKeys.budget,
  queryKeys.debts,
  queryKeys.budgetPlan,
  queryKeys.budgetTransactions,
  queryKeys.notifications,
] as const

function invalidateKeys(queryClient: QueryClient, keys: readonly (readonly unknown[])[]): void {
  for (const key of keys) {
    void queryClient.invalidateQueries({ queryKey: key })
  }
}

// A skip moves the template and the upcoming money, but writes no transaction
// and moves no balance.
export function invalidateAfterRecurringSkip(queryClient: QueryClient): void {
  invalidateKeys(queryClient, [queryKeys.recurring, ...BUDGET_UPCOMING_KEYS])
}

// What a create or post may have changed: a skip's set plus the posted row and
// its accounts. Shared by the success path and the replay path, which has no
// result to patch in.
export function invalidateAfterRecurringWrite(queryClient: QueryClient): void {
  invalidateAfterRecurringSkip(queryClient)
  invalidateKeys(queryClient, [queryKeys.transactions, queryKeys.accounts])
}

// A replay (an earlier request under the same key committed) or a stale
// occurrence (posted or skipped already, here or elsewhere) both mean the
// payment the user acted on is handled: nothing to report.
export function isOccurrenceHandled(err: unknown): boolean {
  return classify(err) === 'replay' || apiFieldErrors(err, 'expectedNextPaymentAt') !== undefined
}

// A lost answer or a 5xx may follow a commit. A 401, 402 or 429 is refused before
// the handler runs, and a quick tap's key is fresh, so nothing can have been written.
function mayHaveCommitted(err: unknown): boolean {
  return isAxiosError(err) && (!err.response || err.response.status >= 500)
}

// The handled outcomes reject the mutation, which skips the app-wide
// after-write invalidation, so they run it here.
function refreshAfterHandledRejection(queryClient: QueryClient, invalidateFeature: (queryClient: QueryClient) => void): void {
  invalidateFeature(queryClient)
  invalidateAfterWrite(queryClient)
}

function useInvalidateBudgetUpcoming() {
  const queryClient = useQueryClient()
  return () => invalidateKeys(queryClient, BUDGET_UPCOMING_KEYS)
}

function putRecurring(queryClient: QueryClient, item: RecurringDto): void {
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, (prev) => {
    const items = prev ?? []
    return items.some((r) => r.id === item.id) ? items.map((r) => (r.id === item.id ? item : r)) : [...items, item]
  })
}

function useReplaceRecurring() {
  const queryClient = useQueryClient()
  const invalidateBudget = useInvalidateBudgetUpcoming()
  return (item: RecurringDto) => {
    invalidateBudget()
    putRecurring(queryClient, item)
  }
}

export function useCreateRecurring() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<CreateRecurringDto>) => recurringApi.createRecurring(payload, { idempotencyKey }),
    onSuccess: (item, { payload: form }) => {
      putRecurring(queryClient, item)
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
    // A replay rejects the mutation, which skips the success refresh and the
    // app-wide one. Having an onError also turns off the app-wide no-response
    // toast, so a lost answer's is shown here; every other failure is the dialog's to show.
    onError: (err) => {
      if (classify(err) === 'replay') {
        refreshAfterHandledRejection(queryClient, invalidateAfterRecurringWrite)
      } else if (isAxiosError(err) && !err.response) {
        toastWriteError(err)
      }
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
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<SkipRecurringPayload>) => recurringApi.skipRecurring(payload, { idempotencyKey }),
    onSuccess: (item) => {
      putRecurring(queryClient, item)
      invalidateAfterRecurringSkip(queryClient)
    },
    // A stale occurrence may be a Post made elsewhere, which moved a balance
    // and wrote a transaction; only a replay of this skip is known to be a skip.
    onError: (err) => {
      if (classify(err) === 'replay') {
        refreshAfterHandledRejection(queryClient, invalidateAfterRecurringSkip)
        return
      }
      if (isOccurrenceHandled(err)) {
        refreshAfterHandledRejection(queryClient, invalidateAfterRecurringWrite)
        return
      }
      if (isAxiosError(err) && !err.response) toastWriteError(err)
      else toastRefusal(err)
      if (mayHaveCommitted(err)) refreshAfterHandledRejection(queryClient, invalidateAfterRecurringSkip)
      else void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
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
        refreshAfterHandledRejection(queryClient, invalidateAfterRecurringWrite)
        return
      }
      if (isAxiosError(err) && !err.response) toastWriteError(err)
      else if (toastRefusals) toastRefusal(err)
      if (mayHaveCommitted(err)) refreshAfterHandledRejection(queryClient, invalidateAfterRecurringWrite)
      else void queryClient.invalidateQueries({ queryKey: queryKeys.recurring })
    },
  })
}

// For a quick Post or Skip: the preview closes once the payment is handled,
// whether by this tap or, as the server reports, already. It also closes when
// the tap may have committed (a lost answer, a 5xx): the
// refetched list then shows the next occurrence, and a second tap on the open
// preview would act on that one under a fresh key.
export function closeWhenHandled(close: () => void) {
  return {
    onSuccess: close,
    onError: (err: unknown) => {
      if (isOccurrenceHandled(err) || mayHaveCommitted(err)) close()
    },
  }
}
