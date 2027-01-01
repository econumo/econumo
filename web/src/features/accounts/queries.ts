import { useCallback, useSyncExternalStore } from 'react'
import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import * as accountApi from '@/api/account'
import type { AccountDto, AccountItemDto, AccountRole } from '@/api/dto/account'
import type { FolderDto } from '@/api/dto/folder'
import type { Id } from '@/api/types'
import type { TransactionDto } from '@/api/dto/transaction'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { useLocalDay } from '@/hooks/useLocalDay'
import { cmp } from '@/lib/decimal'
import { METRICS, trackEvent } from '@/lib/metrics'
import { applyMove } from '@/lib/ordering'
import { fetchAccounts } from './accountsQuery'
import { requestAppsRefetch } from '@/features/apps/connectivity'
import { currentSession, isSameSession } from '@/features/apps/session'
import { isPendingForMe } from '@/features/connections/shared'
import { useUserData } from '@/features/user/queries'
import { scheduleIconRefresh } from '@/features/iconSuggestion/refresh'
import { usePendingOps } from '@/features/pendingWrites/hooks'
import { overlayAccounts } from '@/features/pendingWrites/overlay'
import { beginAccountsWrite, beginLocalWrite, noteOwnWrite } from '@/features/transactions/revisionTracking'

// Reads the stored rows without observing the query: an observer without a queryFn would
// overwrite the shared query's options on every render and break the sync's retries.
function useStoredTransactions(enabled: boolean): TransactionDto[] | undefined {
  const queryClient = useQueryClient()
  const subscribe = useCallback(
    (notify: () => void) =>
      enabled
        ? queryClient.getQueryCache().subscribe((event) => {
            if (event.query.queryKey[0] === queryKeys.transactions[0]) {
              notify()
            }
          })
        : () => {},
    [queryClient, enabled],
  )
  return useSyncExternalStore(subscribe, () => (enabled ? queryClient.getQueryData<TransactionDto[]>(queryKeys.transactions) : undefined))
}

/** The balance the server stores, without the waiting changes the list shows. */
export function useStoredBalance(accountId: string | undefined): string | undefined {
  const queryClient = useQueryClient()
  const subscribe = useCallback(
    (notify: () => void) =>
      queryClient.getQueryCache().subscribe((event) => {
        if (event.query.queryKey[0] === queryKeys.accounts[0]) {
          notify()
        }
      }),
    [queryClient],
  )
  return useSyncExternalStore(subscribe, () => queryClient.getQueryData<AccountDto[]>(queryKeys.accounts)?.find((a) => a.id === accountId)?.balance)
}

export function useAccounts(enabled = true) {
  const { data: user } = useUserData()
  const ops = usePendingOps()
  // an update or delete reverses the stored row's effect, so those need the rows (read without observing)
  const needsRows = ops.some((op) => op.kind === 'tx-update' || op.kind === 'tx-delete')
  const serverRows = useStoredTransactions(needsRows && enabled)
  const userId = user?.id
  // a waiting row counts from its day on, so midnight has to reach the memoized select
  const today = useLocalDay()
  // get-account-list response order differs from order-account-list; position is authoritative.
  // Invites I have not accepted are surfaced by the sharing-requests modal, not the lists.
  const select = useCallback(
    (items: AccountDto[]) =>
      overlayAccounts(
        items.filter((a) => !isPendingForMe(a, userId)).sort((a, b) => a.position - b.position),
        ops,
        serverRows ?? [],
        today,
      ),
    [userId, ops, serverRows, today],
  )
  return useQuery({
    queryKey: queryKeys.accounts,
    queryFn: fetchAccounts,
    staleTime: TEN_MINUTES,
    select,
    enabled,
  })
}

export function useFolders(enabled = true) {
  return useQuery({
    queryKey: queryKeys.folders,
    queryFn: accountApi.getFolderList,
    staleTime: TEN_MINUTES,
    enabled,
    select: (items) => [...items].sort((a, b) => a.position - b.position),
  })
}

function upsert<T extends { id: string }>(list: T[] | undefined, item: T): T[] {
  const items = list ?? []
  const idx = items.findIndex((x) => x.id === item.id)
  if (idx === -1) {
    return [...items, item]
  }
  const next = [...items]
  next[idx] = item
  return next
}

export function useAccountItemEffects() {
  const queryClient = useQueryClient()
  return (result: AccountItemDto) => {
    beginAccountsWrite(queryClient)
    // only a correction proves the revision moved because of this write
    const patch = result.transaction !== null && beginLocalWrite(queryClient)
    if (patch) {
      noteOwnWrite([result.item], [result.item.id])
    }
    queryClient.setQueryData<AccountDto[]>(queryKeys.accounts, (prev) => upsert(prev, result.item))
    void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
    if (result.transaction) {
      if (patch) {
        // stored under the new revision, so it must match the list's row exactly
        const row: TransactionDto = { labelIds: [], recurringId: null, isImported: 0, isAiAssigned: 0, ...result.transaction }
        queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, (prev) => [row, ...(prev ?? [])])
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
    }
    // the server may have made the folder for this account, or shown a hidden one again
    const { folderId } = result.item
    if (folderId && !queryClient.getQueryData<FolderDto[]>(queryKeys.folders)?.some((f) => f.id === folderId && f.isVisible === 1)) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.folders })
    }
  }
}

type KindFields = Pick<accountApi.CreateAccountForm, 'kind' | 'negativeLimit'>

// Fired only when the server stored what was sent: a limit it echoes as "2000"
// for a typed "2000.00" is the same limit.
function trackKindSet(sent: KindFields, item: AccountDto): void {
  const sentKind = 'kind' in sent
  const sentLimit = 'negativeLimit' in sent
  if (!sentKind && !sentLimit) {
    return
  }
  if (sentKind && item.kind !== sent.kind) {
    return
  }
  if (sentLimit) {
    const want = sent.negativeLimit ?? null
    const got = item.negativeLimit ?? null
    if ((want === null) !== (got === null) || (want !== null && got !== null && cmp(want, got) !== 0)) {
      return
    }
  }
  trackEvent(METRICS.ACCOUNT_KIND_SET, { kind: item.kind ?? '' })
}

export function useCreateAccount() {
  const queryClient = useQueryClient()
  const applyItem = useAccountItemEffects()
  return useMutation({
    mutationFn: (form: accountApi.CreateAccountForm) => accountApi.createAccount(form),
    onSuccess: (result, form) => {
      applyItem(result)
      scheduleIconRefresh(queryClient, 'account', result.item.icon)
      trackEvent(METRICS.ACCOUNT_CREATE)
      trackKindSet(form, result.item)
    },
  })
}

export function useUpdateAccount() {
  const applyItem = useAccountItemEffects()
  return useMutation({
    mutationFn: accountApi.updateAccount,
    onSuccess: (result, form) => {
      applyItem(result)
      trackEvent(METRICS.ACCOUNT_UPDATE)
      trackKindSet(form, result.item)
    },
  })
}

// The cached rows are written through to IndexedDB under unchanged revisions,
// so this patch must leave exactly what the server lists.
function dropAccount(queryClient: QueryClient, id: Id): void {
  beginAccountsWrite(queryClient)
  const remaining = (queryClient.getQueryData<AccountDto[]>(queryKeys.accounts) ?? []).filter((a) => a.id !== id)
  queryClient.setQueryData<AccountDto[]>(queryKeys.accounts, remaining)
  const survives = new Set(remaining.map((a) => a.id))
  queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, (prev) =>
    (prev ?? []).filter((t) => survives.has(t.accountId) || (t.accountRecipientId !== null && survives.has(t.accountRecipientId))),
  )
}

export function useDeleteAccount() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: accountApi.deleteAccount,
    onSuccess: (_result, id) => {
      // Deleting an account is a soft delete that leaves its transactions in
      // place, and the server still lists a transfer whose OTHER leg is a
      // surviving account (the money did move). Dropping those here would only
      // hide them until the next refetch, so mirror the server: a transaction
      // goes only when neither of its accounts is left.
      dropAccount(queryClient, id)
      // deleting an account writes a "Balance adjustment (account deleted)"
      // correction and may drop it from a budget's membership, so both the
      // budget queries and the transaction list need a real refetch beyond
      // the optimistic cache patch above.
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.debts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.ACCOUNT_DELETE)
    },
  })
}

// Leaving an ACCEPTED share (settings page "Decline"): delete-account from a
// non-owner drops only the caller's own access; the server never deletes a
// shared account. A PENDING invite is declined via useDeclineAccountAccess
// (the decline-access endpoint) instead.
export function useLeaveSharedAccount() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: accountApi.deleteAccount,
    onSuccess: (_result, id) => {
      // a transfer with one of my own accounts stays listed there, as on the server
      dropAccount(queryClient, id)
      // only users with write access are warned
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.ACCOUNT_DECLINE_ACCESS)
    },
  })
}

export interface MoveAccountVariables {
  id: Id
  /** an account or an app */
  afterId: Id | null
  folderId: Id | null
  /** the account to put it after in the cached list, when afterId may be an app; absent = afterId */
  localAfterId?: Id | null
}

export function useMoveAccount() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, afterId, folderId }: MoveAccountVariables) =>
      accountApi.moveAccount(id, afterId, folderId),
    // optimistic: the new arrangement lands instantly, the echo just confirms it
    onMutate: async ({ id, afterId, folderId, localAfterId = afterId }) => {
      const started = currentSession()
      await queryClient.cancelQueries({ queryKey: queryKeys.accounts })
      const previous = queryClient.getQueryData<AccountDto[]>(queryKeys.accounts)
      // The RAW cache holds get-account-list's response, which is REVERSED
      // (useAccounts sorts a derived view, never the cache). applyMove assumes
      // position order and re-stamps positions by array index, so applied to
      // the reversed array it would flip the whole list until the echo lands.
      queryClient.setQueryData<AccountDto[]>(queryKeys.accounts, (prev) =>
        applyMove(
          [...(prev ?? [])].sort((a, b) => a.position - b.position),
          id,
          localAfterId,
          // its old key would misplace the apps around it until the server sends the new one
        ).map((a) => (a.id === id ? { ...a, folderId, sortKey: undefined } : a)),
      )
      return { previous, started }
    },
    // Another user may have signed in meanwhile: neither list is theirs.
    onError: (_err, _vars, context) => {
      if (context?.previous && isSameSession(context.started)) {
        queryClient.setQueryData(queryKeys.accounts, context.previous)
      }
    },
    onSuccess: (items, _vars, context) => {
      if (!isSameSession(context.started)) {
        return
      }
      queryClient.setQueryData(queryKeys.accounts, items)
      // an account in a hidden folder is not watched
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.ACCOUNT_ORDER_LIST)
    },
  })
}

export function useCreateFolder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: accountApi.createFolder,
    onSuccess: (item) => {
      queryClient.setQueryData<FolderDto[]>(queryKeys.folders, (prev) => upsert(prev, item))
      trackEvent(METRICS.ACCOUNT_FOLDER_CREATE)
    },
  })
}

export function useUpdateFolder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) => accountApi.updateFolder(id, name),
    onSuccess: (item) => {
      queryClient.setQueryData<FolderDto[]>(queryKeys.folders, (prev) => upsert(prev, item))
      trackEvent(METRICS.ACCOUNT_FOLDER_UPDATE)
    },
  })
}

export function useMoveFolder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, afterId }: { id: Id; afterId: Id | null }) => accountApi.moveFolder(id, afterId),
    onMutate: async ({ id, afterId }) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.folders })
      const previous = queryClient.getQueryData<FolderDto[]>(queryKeys.folders)
      queryClient.setQueryData<FolderDto[]>(queryKeys.folders, (prev) => applyMove(prev ?? [], id, afterId))
      return { previous }
    },
    onError: (_err, _vars, context) => {
      if (context?.previous) {
        queryClient.setQueryData(queryKeys.folders, context.previous)
      }
    },
    onSuccess: (items) => {
      queryClient.setQueryData(queryKeys.folders, items)
      trackEvent(METRICS.ACCOUNT_FOLDER_ORDER_LIST)
    },
  })
}

export function useReplaceFolder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, replaceId }: { id: string; replaceId: string }) => accountApi.replaceFolder(id, replaceId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.folders })
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void requestAppsRefetch(queryClient)
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.ACCOUNT_FOLDER_REPLACE)
    },
  })
}

function useSetFolderVisibility(mutationFn: (id: string) => Promise<void>, isVisible: 0 | 1) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn,
    onMutate: async (id: string) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.folders })
      const previous = queryClient.getQueryData<FolderDto[]>(queryKeys.folders)
      queryClient.setQueryData<FolderDto[]>(queryKeys.folders, (prev) =>
        (prev ?? []).map((f) => (f.id === id ? { ...f, isVisible } : f)),
      )
      return { previous }
    },
    onError: (_err, _id, context) => {
      if (context?.previous) {
        queryClient.setQueryData(queryKeys.folders, context.previous)
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.folders })
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(isVisible ? METRICS.ACCOUNT_FOLDER_SHOW : METRICS.ACCOUNT_FOLDER_HIDE)
    },
  })
}

export function useHideFolder() {
  return useSetFolderVisibility(accountApi.hideFolder, 0)
}

export function useShowFolder() {
  return useSetFolderVisibility(accountApi.showFolder, 1)
}

export function useGrantAccountAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { accountId: Id; userId: Id; role: AccountRole }) => accountApi.grantAccess(form),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      // the role decides who is warned
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.CONNECTION_UPDATE_ACCOUNT_ACCESS)
    },
  })
}

export function useAcceptAccountAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { accountId: Id; folderId?: Id }) => accountApi.acceptAccess(form),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.folders })
      // the pre-accept cache excludes this account's transactions (pending = no access)
      void queryClient.invalidateQueries({ queryKey: queryKeys.transactions })
      // access also unlocks the owner's classifications and custom currencies;
      // without a refetch every shared transaction renders as "Uncategorized"
      void queryClient.invalidateQueries({ queryKey: queryKeys.categories })
      void queryClient.invalidateQueries({ queryKey: queryKeys.tags })
      void queryClient.invalidateQueries({ queryKey: queryKeys.labels })
      void queryClient.invalidateQueries({ queryKey: queryKeys.payees })
      void queryClient.invalidateQueries({ queryKey: queryKeys.currencies })
      void queryClient.invalidateQueries({ queryKey: queryKeys.currencyRates })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.CONNECTION_ACCEPT_ACCOUNT_ACCESS)
    },
  })
}

export function useDeclineAccountAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (accountId: Id) => accountApi.declineAccess(accountId),
    onSuccess: (_r, accountId) => {
      // drop it synchronously so the invite disappears before the refetch lands
      queryClient.setQueryData<AccountDto[]>(queryKeys.accounts, (prev) => (prev ?? []).filter((a) => a.id !== accountId))
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      trackEvent(METRICS.CONNECTION_DECLINE_ACCOUNT_ACCESS)
    },
  })
}

export function useRevokeAccountAccess() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (form: { accountId: Id; userId: Id }) => accountApi.revokeAccess(form),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.CONNECTION_REVOKE_ACCOUNT_ACCESS)
    },
  })
}
