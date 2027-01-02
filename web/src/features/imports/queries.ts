import { type QueryClient, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { toast } from 'sonner'
import { v7 as uuidv7 } from 'uuid'
import { mintIdempotencyKey } from '@/api/client'
import * as importsApi from '@/api/imports'
import * as payeeApi from '@/api/payee'
import type { PayeeDto } from '@/api/dto/payee'
import type { Id } from '@/api/types'
import type {
  ImportPendingTransactionDto,
  ImportProvider,
  ImportQueueDto,
  ImportQueuedEventPayload,
  ImportRuleDto,
  ImportRunDetailDto,
  ImportRuleScopeDto,
  ImportRuleSpecDto,
  ImportSourceDto,
  ImportSuggestionDto,
  PullProvider,
  UpdateImportAccountDto,
} from '@/api/dto/imports'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { apiErrorMessage } from '@/lib/apiError'
import { useApplyTransactionItem } from '@/features/transactions/queries'
import { invalidateAfterWrite, retryPolicy, type OwnErrorHandling } from '@/lib/appQueryClient'
import { classify } from '@/lib/keptKey'
import { invalidateAfterRecurringWrite, type Keyed } from '@/features/recurring/queries'
import { afterFailedPullSync, afterPullSync, failedSyncWasAttempt, notePullSync } from './sidebarSync'
import { analyticsProvider } from './providers'
import { boundedRetry } from './useBridges'
import { similarityText } from '@/lib/importMatch'
import { resolveSuggestedPayee } from './suggestionRule'
import { refetchPayeesIfUnknown } from '@/features/classifications/unknownPayees'

// The queries reached from surfaces that exist with transaction import off
// (the Inbox, the transaction dialogs) never fetch then: the server does not
// mount the routes.
export function useImportSources() {
  return useQuery({ queryKey: queryKeys.importSources, queryFn: importsApi.getImportSourceList, staleTime: TEN_MINUTES })
}

export function useImportQueue() {
  return useQuery({ queryKey: queryKeys.importQueue, queryFn: importsApi.getImportQueue, staleTime: TEN_MINUTES })
}

export function usePendingBankTransactions() {
  return useQuery<ImportPendingTransactionDto[]>({
    queryKey: queryKeys.importPending,
    queryFn: ({ signal }) => importsApi.getPendingTransactionList({ signal }),
    staleTime: TEN_MINUTES,
    refetchOnWindowFocus: true,
  })
}

export async function refreshPendingBank(queryClient: QueryClient): Promise<void> {
  // a GET started before the write would otherwise land after it and be taken as fresh
  await queryClient.cancelQueries({ queryKey: queryKeys.importPending, exact: true })
  await queryClient.invalidateQueries({ queryKey: queryKeys.importPending, exact: true })
}

// The server writes suggestions in the background after an import answers, and an Apple Wallet
// push reaches the server without this device knowing: a short staleTime plus a refetch on focus
// is how they show up. The same refetch brings the tap itself and what the AI job filled in on
// it: an accounts list older than the staleTime is refreshed (at most once a minute), and its
// revisions make the transaction sync download the changed accounts, which refreshes the budget,
// plan and debt views.
const SUGGESTIONS_STALE_MS = 60_000

export function useImportSuggestions() {
  const queryClient = useQueryClient()
  return useQuery({
    queryKey: queryKeys.importSuggestions,
    queryFn: async () => {
      const items = await importsApi.getImportSuggestionList()
      refetchPayeesIfUnknown(queryClient, items.map((s) => s.payeeId))
      // a suggestion no longer listed (accepted or dismissed elsewhere) never saves again
      for (const id of suggestedPayees.keys()) {
        if (!items.some((s) => s.id === id)) suggestedPayees.delete(id)
      }
      const accounts = queryClient.getQueryState(queryKeys.accounts)
      if (accounts && Date.now() - accounts.dataUpdatedAt > SUGGESTIONS_STALE_MS) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      }
      return items
    },
    staleTime: SUGGESTIONS_STALE_MS,
    refetchOnWindowFocus: true,
    retry: suggestionRetry,
  })
}

// A 404 is an older server without the route: asking again cannot help.
export function suggestionRetry(failureCount: number, error: unknown): boolean {
  return !(isAxiosError(error) && error.response?.status === 404) && retryPolicy(failureCount, error)
}

export { cancelSuggestionRefresh, scheduleSuggestionRefresh, SUGGESTION_REFRESH_DELAYS_MS } from './suggestionRefresh'

export interface SuggestionChanges {
  changedMatch: boolean
  changedCategory: boolean
  changedPayee: boolean
  /** the rule carries the payee the suggestion proposed, created by this save */
  newPayee?: true
}

// Per suggestion and payee name (the user may type another after a failed Save, and a replayed key
// would answer with the first name's payee): the create-payee Idempotency-Key, minted once so a Save retried after a lost
// answer is answered as a replay instead of making a second payee; whether a request went out
// under it with no settled answer (the key is then kept); and whether the payee is one this
// suggestion's Save created. Module level, so Cancel and a reopen of the prompt keep it; dropped
// once the suggestion is accepted, dismissed or no longer listed.
const suggestedPayees = new Map<Id, Map<string, SuggestedPayeeOp>>()
type SuggestedPayeeOp = { key: string; unsettled: boolean; created: boolean; counted?: true }

// A create confirmed late (a lost answer, then a replay or the payee in the list) is counted like
// an answered one, once per key.
function countPayeeCreate(op: SuggestedPayeeOp): void {
  if (op.counted) return
  op.counted = true
  trackEvent(METRICS.PAYEE_CREATE)
}

// The payee list read fresh, not from the cache: Save checks that a payee chosen when the list
// loaded is still active.
export function useFreshPayees() {
  const queryClient = useQueryClient()
  return () => queryClient.fetchQuery({ queryKey: queryKeys.payees, queryFn: payeeApi.getPayeeList, staleTime: 0 })
}

// The payee a suggestion proposes, or the user typed in its place, created unless the owner already has one of that name;
// an archived one of that name means none (payee null). A replay of the key means an earlier
// create committed: the payee is then found in the owner's list read after it. A payee this Save
// created that the list no longer has (deleted or merged elsewhere since) is made again under a
// fresh key, and only once a list read succeeded and showed it absent. Any other refusal (a name
// already taken) is looked up by name, and stands when the payee is not there.
export function useCreateSuggestedPayee() {
  const queryClient = useQueryClient()
  // read after the answer that asks for it, never joined to a read already running (that one is
  // cancelled), and tracked by the query client so a later read supersedes it in the cache
  const readPayees = async () => {
    await queryClient.cancelQueries({ queryKey: queryKeys.payees })
    return queryClient.fetchQuery({ queryKey: queryKeys.payees, queryFn: payeeApi.getPayeeList, staleTime: 0 })
  }
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: async ({ suggestionId, name, ownerUserId }: { suggestionId: Id; name: string; ownerUserId: Id | undefined }): Promise<{ payee: PayeeDto | null; created: boolean }> => {
      const ops = suggestedPayees.get(suggestionId) ?? new Map<string, SuggestedPayeeOp>()
      suggestedPayees.set(suggestionId, ops)
      // spelled another way it is still the same payee, so the same request
      const nameKey = similarityText(name) || name
      let op = ops.get(nameKey)
      if (!op) {
        op = { key: mintIdempotencyKey(), unsettled: false, created: false }
        ops.set(nameKey, op)
      }
      // A fresh list, not the cache: the server refuses only an exact name, so a payee of that
      // name made since the list was read (another device, the import job) would get a twin.
      const named = resolveSuggestedPayee(await readPayees(), name, ownerUserId)
      if (named.kind === 'archived') {
        return { payee: null, created: false }
      }
      if (named.kind === 'active') {
        // the earlier request whose answer was lost made it
        if (op.unsettled) {
          op.unsettled = false
          op.created = true
        }
        if (op.created) countPayeeCreate(op)
        return { payee: named.payee, created: op.created }
      }
      if (op.created) {
        op = { key: mintIdempotencyKey(), unsettled: false, created: false }
        ops.set(nameKey, op)
      }
      for (let replaced = false; ; replaced = true) {
        try {
          const payee = await payeeApi.createPayee({ name }, { idempotencyKey: op.key })
          op.unsettled = false
          op.created = true
          countPayeeCreate(op)
          return { payee, created: true }
        } catch (err) {
          const outcome = classify(err)
          if (outcome === 'unsettled') {
            op.unsettled = true
            throw err
          }
          if (outcome === 'replay') {
            // recorded before the read: a failed read keeps the key and this, and creates nothing
            op.unsettled = false
            op.created = true
            countPayeeCreate(op)
            const found = resolveSuggestedPayee(await readPayees(), name, ownerUserId)
            if (found.kind === 'active') return { payee: found.payee, created: true }
            if (found.kind === 'archived') return { payee: null, created: false }
            if (replaced) throw err
            // the payee it made is gone since
            op = { key: mintIdempotencyKey(), unsettled: false, created: false }
            ops.set(nameKey, op)
            continue
          }
          // a refused key was not recorded: a new one unless an earlier attempt under it is unsettled
          if (!op.unsettled) op.key = mintIdempotencyKey()
          const found = resolveSuggestedPayee(await readPayees(), name, ownerUserId)
          if (found.kind === 'archived') return { payee: null, created: false }
          if (found.kind === 'new') throw err
          return { payee: found.payee, created: op.created }
        }
      }
    },
    onSuccess: ({ payee }) => {
      if (!payee) return
      queryClient.setQueryData<PayeeDto[]>(queryKeys.payees, (prev) => {
        const items = prev ?? []
        return items.some((p) => p.id === payee.id) ? items : [...items, payee]
      })
    },
  })
}

// The AI's match text for an edited import. An empty answer (no AI) and a
// failed request (an error with no data, a 429 included) both leave the
// heuristic in place; no error is surfaced.
export function useSuggestMatchText(linkId: Id, enabled: boolean) {
  return useQuery({
    queryKey: ['importMatchText', linkId],
    queryFn: () => importsApi.suggestImportMatchText(linkId),
    enabled,
    staleTime: Infinity,
    retry: false,
  })
}

// A refused accept or dismiss whose suggestion is no longer listed already
// happened: a retry after a lost answer, or another device. Answers the fresh
// list then, else null (the refusal stands).
async function listWithout(err: unknown, id: Id): Promise<ImportSuggestionDto[] | null> {
  if (!isAxiosError(err) || err.response === undefined || err.response.status >= 500) {
    return null
  }
  const items = await importsApi.getImportSuggestionList().catch(() => undefined)
  return items !== undefined && !items.some((s) => s.id === id) ? items : null
}

// suggestions an accept was sent for whose outcome is unknown (no answer, or a 5xx the server may
// have answered after committing): only a retry may find its suggestion gone because its own first
// attempt landed; a first accept refused that way was settled elsewhere (a dismiss, the list's
// cleanup) and is an error. A definite refusal (a 4xx) landed nothing, so it is forgotten. Module
// level, so Cancel and a reopen of the prompt keep it.
const acceptsSent = new Set<Id>()

export function useAcceptImportSuggestion() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: async ({ id, ruleId }: { id: Id; ruleId: Id; changes: SuggestionChanges }): Promise<{ updated: number; alreadyGone?: true }> => {
      const retry = acceptsSent.has(id)
      acceptsSent.add(id)
      try {
        return await importsApi.acceptImportSuggestion(id, ruleId)
      } catch (err) {
        if (retry && (await listWithout(err, id)) !== null) return { updated: 0, alreadyGone: true }
        if (isAxiosError(err) && err.response !== undefined && err.response.status < 500) acceptsSent.delete(id)
        throw err
      }
    },
    onSuccess: (_result, { id, changes }) => {
      acceptsSent.delete(id)
      suggestedPayees.delete(id)
      for (const queryKey of [queryKeys.importSuggestions, queryKeys.transactions, queryKeys.accounts, queryKeys.budget, queryKeys.budgetPlan, queryKeys.budgetTransactions, queryKeys.notifications]) {
        void queryClient.invalidateQueries({ queryKey })
      }
      void queryClient.invalidateQueries({ queryKey: ['transactionImports'] })
      trackEvent(METRICS.IMPORT_SUGGESTION_ACCEPT, { ...changes })
    },
  })
}

export function useDismissImportSuggestion() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: async (id: Id) => {
      try {
        await importsApi.dismissImportSuggestion(id)
      } catch (err) {
        if ((await listWithout(err, id)) === null) throw err
      }
    },
    // Never replace the cache with the answer's list: two dismisses answered out of order would
    // bring the first one's row back. Drop this id and refetch.
    onSuccess: (_result, id) => {
      suggestedPayees.delete(id)
      queryClient.setQueryData<ImportSuggestionDto[]>(queryKeys.importSuggestions, (prev) => prev?.filter((s) => s.id !== id))
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      trackEvent(METRICS.IMPORT_SUGGESTION_DISMISS)
    },
  })
}

export function useCreateImportSource({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors },
    mutationFn: ({ provider, name, credentialCiphertext }: { provider: ImportProvider; name: string; credentialCiphertext?: string }) =>
      importsApi.createImportSource(provider, name, credentialCiphertext),
    onSuccess: (item) => {
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) => {
        const items = prev ?? []
        return items.some((s) => s.id === item.id) ? items.map((s) => (s.id === item.id ? item : s)) : [...items, item]
      })
      void refreshPendingBank(queryClient)
      trackEvent(METRICS.IMPORT_SOURCE_CONNECT, { provider: analyticsProvider(item.provider) })
    },
  })
}

export function useDeleteImportSource({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors },
    mutationFn: importsApi.deleteImportSource,
    // Read before the request: the cache may lose the source while it runs.
    onMutate: (id) => ({
      provider: queryClient.getQueryData<ImportSourceDto[]>(queryKeys.importSources)?.find((item) => item.id === id)?.provider,
    }),
    onSuccess: (items, id, context) => {
      queryClient.setQueryData(queryKeys.importSources, items)
      // it says which services are connected
      void queryClient.invalidateQueries({ queryKey: queryKeys.bridgeServices })
      // the source's runs went with it: a cached one must not show as a finished import
      queryClient.removeQueries({ queryKey: queryKeys.importRuns(id), exact: true })
      queryClient.removeQueries({
        queryKey: ['importRun'],
        predicate: (q) => (q.state.data as ImportRunDetailDto | undefined)?.item.sourceId === id,
      })
      void queryClient.invalidateQueries({ queryKey: queryKeys.importQueue })
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      void refreshPendingBank(queryClient)
      trackEvent(METRICS.IMPORT_SOURCE_DISCONNECT, context?.provider ? { provider: analyticsProvider(context.provider) } : {})
    },
  })
}

// link/ignore/unlink all return the refreshed source; a link that drained a
// queue also created transactions, so the ledger caches are invalidated too.
function useApplyImportAccount() {
  const queryClient = useQueryClient()
  return (result: UpdateImportAccountDto) => {
    queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) =>
      (prev ?? []).map((s) => (s.id === result.item.id ? result.item : s)))
    void queryClient.invalidateQueries({ queryKey: queryKeys.importQueue })
    void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
    void refreshPendingBank(queryClient)
    if (result.run) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgetTransactions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
    }
  }
}

// Read before the response replaces the source in the cache. A card the cache
// does not hold yet (a SimpleFIN account listed but never stored) is unmapped.
function useCardBefore() {
  const queryClient = useQueryClient()
  return (sourceId: Id, externalAccountId: string) =>
    queryClient.getQueryData<ImportSourceDto[]>(queryKeys.importSources)
      ?.find((s) => s.id === sourceId)?.cards.find((c) => c.externalAccountId === externalAccountId)
}

export function useLinkImportAccount() {
  const apply = useApplyImportAccount()
  const cardBefore = useCardBefore()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ sourceId, externalAccountId, accountId, externalName }: { sourceId: Id; externalAccountId: string; accountId: Id; externalName?: string }) =>
      importsApi.linkImportAccount(sourceId, externalAccountId, accountId, externalName),
    onSuccess: (result, { sourceId, externalAccountId, accountId }) => {
      const before = cardBefore(sourceId, externalAccountId)
      apply(result)
      const imported = result.run?.importedCount ?? 0
      const matched = result.run?.matchedCount ?? 0
      trackEvent(METRICS.IMPORT_ACCOUNT_LINK, { imported, matched })
      const provider = analyticsProvider(result.item.provider)
      if (before?.state === 'mapped') {
        if (before.accountId !== accountId) {
          trackEvent(METRICS.IMPORT_ACCOUNT_REMAP, { provider, imported, matched })
        }
      } else {
        trackEvent(METRICS.IMPORT_ACCOUNT_MAP, { provider, from: before?.state ?? 'unmapped', imported, matched })
      }
    },
  })
}

export function useIgnoreImportAccount() {
  const apply = useApplyImportAccount()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ sourceId, externalAccountId, externalName }: { sourceId: Id; externalAccountId: string; externalName?: string }) =>
      importsApi.ignoreImportAccount(sourceId, externalAccountId, externalName),
    onSuccess: (result) => {
      apply(result)
      trackEvent(METRICS.IMPORT_ACCOUNT_IGNORE)
    },
  })
}

export function useUnlinkImportAccount() {
  const apply = useApplyImportAccount()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ sourceId, externalAccountId }: { sourceId: Id; externalAccountId: string }) =>
      importsApi.unlinkImportAccount(sourceId, externalAccountId),
    onSuccess: (result) => {
      apply(result)
      trackEvent(METRICS.IMPORT_ACCOUNT_UNMAP, { provider: analyticsProvider(result.item.provider) })
    },
  })
}

// What importing a queued row may have changed: everything a posted transaction
// touches, and the queue, the sources and their history, and the suggestions.
// Shared by the success path and the replay path, which has no result to patch in.
export function invalidateAfterQueuedImport(queryClient: QueryClient): void {
  invalidateAfterRecurringWrite(queryClient)
  for (const key of [queryKeys.importQueue, ['importSourceHistory'], queryKeys.importSources, queryKeys.importSuggestions]) {
    void queryClient.invalidateQueries({ queryKey: key })
  }
}

export function useImportQueuedEvent() {
  const queryClient = useQueryClient()
  const apply = useApplyTransactionItem()
  return useMutation({
    mutationFn: ({ payload, idempotencyKey }: Keyed<ImportQueuedEventPayload>) => importsApi.importQueuedEvent(payload, { idempotencyKey }),
    onSuccess: (result, { payload }) => {
      apply(result, 'add')
      // a skipped row can be imported too (from the import history)
      queryClient.setQueryData<ImportQueueDto>(queryKeys.importQueue, (prev) =>
        prev
          ? { ...prev, queued: prev.queued.filter((q) => q.linkId !== payload.linkId), skipped: prev.skipped.filter((q) => q.linkId !== payload.linkId) }
          : prev)
      invalidateAfterQueuedImport(queryClient)
      trackEvent(METRICS.IMPORT_QUEUE_IMPORT)
    },
    // A replay rejects the mutation, which skips the app-wide after-write
    // invalidation. Having an onError also turns off the app-wide no-response
    // toast, which the dialog (it toasts only answered refusals) relies on. A
    // refusal is usually the row handled elsewhere (Saved or Skipped in another
    // tab), so the queue is read again and the row leaves it.
    onError: (err) => {
      const outcome = classify(err)
      if (outcome === 'replay') {
        invalidateAfterQueuedImport(queryClient)
        invalidateAfterWrite(queryClient)
      } else if (outcome === 'refused') {
        void queryClient.invalidateQueries({ queryKey: queryKeys.importQueue })
      } else if (isAxiosError(err) && (!err.response || err.response.status >= 500)) {
        // a lost answer or a 5xx may follow a commit
        if (!err.response) toast.error(apiErrorMessage(err), { id: 'no-response' })
        invalidateAfterQueuedImport(queryClient)
        invalidateAfterWrite(queryClient)
      }
    },
  })
}

function useReplaceQueue() {
  const queryClient = useQueryClient()
  return (queue: ImportQueueDto) => {
    queryClient.setQueryData(queryKeys.importQueue, queue)
    void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
  }
}

export function useSkipQueuedEvent() {
  const replace = useReplaceQueue()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: importsApi.skipQueuedEvent,
    onSuccess: (queue) => {
      replace(queue)
      trackEvent(METRICS.IMPORT_QUEUE_SKIP)
    },
  })
}

export function useUnskipQueuedEvent() {
  const replace = useReplaceQueue()
  return useMutation({ meta: { handlesOwnErrors: true }, mutationFn: importsApi.unskipQueuedEvent, onSuccess: replace })
}

export function useDiscardImportEvent({ handlesOwnErrors = false }: OwnErrorHandling = {}) {
  const replace = useReplaceQueue()
  return useMutation({ meta: { handlesOwnErrors }, mutationFn: importsApi.discardImportEvent, onSuccess: replace })
}

// A retry may create a transaction (status "created") or park the event
// somewhere else in the queue, so every cache it could have touched is refetched.
export function useRetryImportEvent() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: importsApi.retryImportEvent,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.importQueue })
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
    },
  })
}

// "Import again" on a row whose transaction was deleted: it may create a
// transaction or adopt an existing one (a transfer entered by hand), and the
// row gets a new id in its run and history.
export function useReimportImportLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: importsApi.reimportLink,
    onSuccess: (res) => {
      for (const key of [['importRun'], ['importSourceHistory'], queryKeys.importQueue, queryKeys.importSources, queryKeys.transactions, queryKeys.accounts, queryKeys.budget, queryKeys.budgetTransactions, queryKeys.debts, queryKeys.notifications]) {
        void queryClient.invalidateQueries({ queryKey: key })
      }
      trackEvent(METRICS.IMPORT_REIMPORT, { status: res.status })
    },
  })
}

export function useTransactionImportLinks(transactionId: Id, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.transactionImports(transactionId),
    queryFn: () => importsApi.getTransactionImportList(transactionId),
    enabled,
    staleTime: TEN_MINUTES,
  })
}

export function useImportCredentialKey() {
  return useQuery({ queryKey: queryKeys.importCredentialKey, queryFn: importsApi.getImportCredentialKey, staleTime: TEN_MINUTES, retry: boundedRetry })
}

export function useSetImportCredentialKey() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: importsApi.setImportCredentialKey,
    onSuccess: (key) => queryClient.setQueryData(queryKeys.importCredentialKey, key),
  })
}

export function useClaimSetupToken() {
  return useMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    mutationFn: ({ setupToken, provider }: { setupToken: string; provider: PullProvider }) => importsApi.claimSetupToken(setupToken, provider),
  })
}

// The access URL is a per-request secret: it is the query's input, never
// part of the key (keys are visible in devtools and persisted caches).
export function useExternalAccounts(sourceId: Id, credential: { accessUrl: string; binding: string } | null) {
  return useQuery({
    queryKey: queryKeys.importExternalAccounts(sourceId, credential?.binding ?? ''),
    queryFn: () => importsApi.listExternalAccounts(sourceId, credential?.accessUrl ?? ''),
    enabled: credential !== null,
    staleTime: TEN_MINUTES,
    gcTime: 0,
  })
}

export function useUpdateSourcePending() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ id, enabled }: { id: Id; enabled: boolean }) => importsApi.updateSourcePending(id, enabled),
    onSuccess: (item, { enabled }) => {
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) => prev?.map((s) => (s.id === item.id ? item : s)))
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
      void refreshPendingBank(queryClient)
      trackEvent(METRICS.IMPORT_PENDING_TOGGLE, { enabled })
    },
  })
}

export function useUpdateSourceSyncInterval() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ id, hours }: { id: Id; hours: number }) => importsApi.updateSourceSyncInterval(id, hours),
    onSuccess: (item, { hours }) => {
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) => prev?.map((s) => (s.id === item.id ? item : s)))
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
      trackEvent(METRICS.IMPORT_SYNC_INTERVAL, { provider: analyticsProvider(item.provider), hours })
    },
  })
}

export function useSyncImportSource() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ sourceId, accessUrl, startDate, endDate }: { sourceId: Id; accessUrl: string; binding: string; startDate: string; endDate?: string }) =>
      importsApi.syncImportSource(sourceId, accessUrl, startDate, endDate),
    onSuccess: (result, vars) => afterPullSync(queryClient, vars.sourceId, vars.binding, result, 'settings'),
    onError: (err, vars) => {
      if (failedSyncWasAttempt(err)) {
        notePullSync(vars.sourceId)
      }
      afterFailedPullSync(queryClient)
    },
  })
}

// Runs are listed per source: each provider shows its own history.
export function useImportRuns(sourceId: Id | undefined) {
  return useQuery({
    queryKey: queryKeys.importRuns(sourceId ?? ''),
    queryFn: () => importsApi.getImportRunList(sourceId),
    staleTime: TEN_MINUTES,
    enabled: Boolean(sourceId),
  })
}

// get-run answers a run that is gone (its source disconnected, perhaps in another tab) with a
// 400; nothing else on that route does.
export function isRunGone(err: unknown): boolean {
  return isAxiosError(err) && err.response?.status === 400
}

// Checked on every open, so a run removed elsewhere is not shown from the cache for ten minutes;
// a gone run is final, so it is not retried while the old summary stays on screen.
export function useImportRun(id: Id) {
  return useQuery({
    queryKey: queryKeys.importRun(id),
    queryFn: () => importsApi.getImportRun(id),
    staleTime: TEN_MINUTES,
    refetchOnMount: 'always',
    retry: (failureCount, err) => !isRunGone(err) && retryPolicy(failureCount, err),
  })
}

// Taps keep arriving while the page is closed, so it refetches every time it
// opens rather than trusting a cached copy.
export function useImportSourceHistory(sourceId: Id | undefined) {
  return useInfiniteQuery({
    queryKey: queryKeys.importSourceHistory(sourceId ?? ''),
    queryFn: ({ pageParam }) => importsApi.getImportSourceHistory(sourceId ?? '', pageParam),
    initialPageParam: 0,
    getNextPageParam: (last, pages) => (last.hasMore ? pages.reduce((n, p) => n + p.items.length, 0) : undefined),
    enabled: Boolean(sourceId),
  })
}

export function useImportRules() {
  return useQuery({ queryKey: queryKeys.importRules, queryFn: importsApi.getImportRuleList, staleTime: TEN_MINUTES })
}

export function useCreateImportRule() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    // The id is the create's idempotency key and the server requires it, so it
    // is minted HERE — the one choke point every call site goes through.
    mutationFn: ({ spec, id }: { spec: ImportRuleSpecDto; id?: Id }) => importsApi.createImportRule(spec, id ?? uuidv7()),
    onSuccess: (rule) => {
      queryClient.setQueryData<ImportRuleDto[]>(queryKeys.importRules, (prev = []) => [...prev.filter((r) => r.id !== rule.id), rule])
      trackEvent(METRICS.IMPORT_RULE_CREATE, { action: rule.action })
    },
  })
}

export function useUpdateImportRule() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ id, spec }: { id: Id; spec: ImportRuleSpecDto }) => importsApi.updateImportRule(id, spec),
    onSuccess: (rule) => {
      queryClient.setQueryData<ImportRuleDto[]>(queryKeys.importRules, (prev = []) => prev.map((r) => (r.id === rule.id ? rule : r)))
    },
  })
}

export function useDeleteImportRule() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (id: Id) => importsApi.deleteImportRule(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<ImportRuleDto[]>(queryKeys.importRules, (prev = []) => prev.filter((r) => r.id !== id))
    },
  })
}

// A preview is a read that travels as a POST (the spec is the body); it is
// never cached — the count must reflect the value the user is typing.
export function usePreviewImportRule() {
  return useMutation({
    meta: { skipInvalidate: true },
    mutationFn: ({ spec, scope }: { spec: ImportRuleSpecDto; scope: ImportRuleScopeDto }) => importsApi.previewImportRule(spec, scope),
  })
}

export function useApplyImportRule() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ ruleId, scope, includeEdited }: { ruleId: Id; scope: ImportRuleScopeDto; includeEdited: boolean }) =>
      importsApi.applyImportRule(ruleId, scope, includeEdited),
    onSuccess: (result) => {
      trackEvent(METRICS.IMPORT_RULE_APPLY, { updated: result.updated, skipped: result.skipped })
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      // an apply rewrote the rows' applied_* snapshots; the per-transaction
      // link caches hold them for ten minutes, and a stale snapshot is what
      // the post-edit rule prompt compares against
      void queryClient.invalidateQueries({ queryKey: ['transactionImports'] })
    },
  })
}
