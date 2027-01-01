import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { addChange } from '@/features/pendingWrites/queue'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { useAcceptAccountAccess, useAccounts, useCreateAccount, useDeclineAccountAccess, useDeleteAccount, useFolders, useGrantAccountAccess, useHideFolder, useLeaveSharedAccount, useMoveAccount, useReplaceFolder, useRevokeAccountAccess, useShowFolder, useUpdateAccount } from './queries'

const wireOwner = { id: 'u1', avatar: '', name: 'Ada' }
const wireUser = { id: 'u1', name: 'Ada', email: 'ada@example.test', avatar: 'face:emerald', options: [] }
const wireAccount = {
  id: 'a-real', owner: wireOwner, folderId: 'f1', name: 'Cash', position: 0,
  currency: { id: 'c1', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 },
  balance: '100.5', type: 1, icon: 'wallet', sharedAccess: [],
}
const wirePartner = { id: 'u2', avatar: '', name: 'Partner' }
function pendingAccount(isAccepted: 0 | 1) {
  return {
    id: 'a-pending', owner: wirePartner, folderId: null, name: 'Shared wallet', position: 1,
    currency: { id: 'c1', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 },
    balance: '0', type: 1, icon: 'wallet',
    sharedAccess: [{ user: wireOwner, role: 'user', isAccepted }],
  }
}
const wireCorrection = {
  id: 't-corr', author: wireOwner, type: 'income', accountId: 'a-real', accountRecipientId: null,
  amount: '100.5', amountRecipient: '100.5', categoryId: null, description: '', payeeId: null, tagId: null,
  date: '2026-07-03 12:00:00',
}

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('create-account upserts the item and inserts the opening-balance transaction', async () => {
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireAccount, transaction: wireCorrection } }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [])
  queryClient.setQueryData(queryKeys.transactions, [])
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])

  const { result } = renderHook(() => useCreateAccount(), { wrapper })
  result.current.mutate({ name: 'Cash', currencyId: 'c1', balance: '100.5', icon: 'wallet', folderId: 'f1' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.accounts)!.map((a) => a.id)).toEqual(['a-real'])
  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.transactions)!.map((t) => t.id)).toEqual(['t-corr'])
})

it('a balance edit that returns a correction refetches budget and plan data', async () => {
  server.use(
    http.post('*/api/v1/account/update-account', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireAccount, transaction: wireCorrection } }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount])
  queryClient.setQueryData(queryKeys.transactions, [])
  queryClient.setQueryData([...queryKeys.budget, 'b1', '2026-09-01'], null)
  queryClient.setQueryData([...queryKeys.budgetPlan, 'b1', '2026-07-01', 6], null)
  const { result } = renderHook(() => useUpdateAccount(), { wrapper })
  result.current.mutate({ id: 'a-real', name: 'Cash', balance: '100.5', icon: 'wallet', currencyId: 'c1', updatedAt: '2026-09-24 10:00:00' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryState([...queryKeys.budget, 'b1', '2026-09-01'])!.isInvalidated).toBe(true)
  expect(queryClient.getQueryState([...queryKeys.budgetPlan, 'b1', '2026-07-01', 6])!.isInvalidated).toBe(true)
})

it('create-account with an empty folders cache refetches folders (first-account auto-folder)', async () => {
  let folderListHits = 0
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireAccount, transaction: null } }),
    ),
    http.get('*/api/v1/account/get-folder-list', () => {
      folderListHits++
      return HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }] } })
    }),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.folders, [])
  // an active useFolders observer, so invalidation triggers a refetch
  const { result } = renderHook(() => ({ create: useCreateAccount(), folders: useFolders() }), { wrapper })
  result.current.create.mutate({ name: 'Cash', currencyId: 'c1', balance: '0', icon: 'wallet', folderId: null })
  await waitFor(() => expect(result.current.create.isSuccess).toBe(true))
  await waitFor(() => expect(folderListHits).toBeGreaterThan(0))
})

it('accept-access invalidates the transactions cache (pending accounts have their transactions hidden)', async () => {
  server.use(
    http.post('*/api/v1/account/accept-access', () =>
      HttpResponse.json({ success: true, message: '', data: {} }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.transactions, [])

  const { result } = renderHook(() => useAcceptAccountAccess(), { wrapper })
  result.current.mutate({ accountId: 'a-pending', folderId: 'f1' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryState(queryKeys.transactions)?.isInvalidated).toBe(true)
})

it('decline-access immediately drops the pending account from the cache', async () => {
  server.use(
    http.post('*/api/v1/account/decline-access', () =>
      HttpResponse.json({ success: true, message: '', data: {} }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount, pendingAccount(0)])

  const { result } = renderHook(() => useDeclineAccountAccess(), { wrapper })
  result.current.mutate('a-pending')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.accounts)!.map((a) => a.id)).toEqual(['a-real'])
})

// Deleting an account is a soft delete on the server: it keeps the transfers
// that pointed at the account, and still lists them on the surviving side. So
// the cache must only drop a transaction when NEITHER of its accounts is left
// — dropping the transfer here would hide it until the next refetch, then let
// it reappear.
it('delete-account keeps a transfer whose other account survives, drops the rest', async () => {
  server.use(
    http.post('*/api/v1/account/delete-account', () =>
      HttpResponse.json({ success: true, message: '', data: {} }),
    ),
  )
  const survivor = { ...wireAccount, id: 'a-keep' }
  const transfer = {
    ...wireCorrection, id: 't-transfer', type: 'transfer', accountId: 'a-real', accountRecipientId: 'a-keep',
  }
  const ownExpense = { ...wireCorrection, id: 't-own', type: 'expense', accountId: 'a-real', accountRecipientId: null }
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount, survivor])
  queryClient.setQueryData(queryKeys.transactions, [transfer, ownExpense])

  const { result } = renderHook(() => useDeleteAccount(), { wrapper })
  result.current.mutate('a-real')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.accounts)!.map((a) => a.id)).toEqual(['a-keep'])
  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.transactions)!.map((t) => t.id)).toEqual(['t-transfer'])
})

// The patched list is written through to IndexedDB under unchanged revisions,
// so it must match what the server still lists for my own account.
it('leaving a shared account keeps a transfer with one of my accounts', async () => {
  server.use(
    http.post('*/api/v1/account/delete-account', () =>
      HttpResponse.json({ success: true, message: '', data: {} }),
    ),
  )
  const shared = { ...wireAccount, id: 'a-shared', owner: wirePartner }
  const transfer = {
    ...wireCorrection, id: 't-transfer', type: 'transfer', accountId: 'a-shared', accountRecipientId: 'a-real',
  }
  const sharedExpense = { ...wireCorrection, id: 't-shared', type: 'expense', accountId: 'a-shared', accountRecipientId: null }
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount, shared])
  queryClient.setQueryData(queryKeys.transactions, [transfer, sharedExpense])

  const { result } = renderHook(() => useLeaveSharedAccount(), { wrapper })
  result.current.mutate('a-shared')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.accounts)!.map((a) => a.id)).toEqual(['a-real'])
  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.transactions)!.map((t) => t.id)).toEqual(['t-transfer'])
})

it('useAccounts hides an account pending my acceptance, and shows it once accepted', async () => {
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: wireUser } })),
    http.get('*/api/v1/account/get-account-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [wireAccount, pendingAccount(0)] } }),
    ),
  )
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAccounts(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data?.map((a) => a.id)).toEqual(['a-real'])

  server.use(
    http.get('*/api/v1/account/get-account-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [wireAccount, pendingAccount(1)] } }),
    ),
  )
  await result.current.refetch()
  await waitFor(() => expect(result.current.data?.map((a) => a.id)).toEqual(['a-real', 'a-pending']))
})

it('useAccounts leaves the transaction query\'s queryFn alone, so a retry still reaches it', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 1, retryDelay: 0 } } })
  queryClient.setQueryData(queryKeys.accounts, [])
  await loadPendingWrites('u1')
  await mutate((ops) => addChange(ops, { kind: 'tx-delete', txId: 't1', previous: null }, { key: 'k1', seq: 1 }, false))
  let calls = 0
  let rerender: () => void = () => {}
  const queryFn = vi.fn(async () => {
    calls += 1
    if (calls === 1) {
      // a render of a useAccounts consumer between the attempts
      rerender()
      throw new Error('first attempt fails')
    }
    return []
  })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  const hook = renderHook(
    () => ({ accounts: useAccounts(), txs: useQuery({ queryKey: queryKeys.transactions, queryFn }) }),
    { wrapper },
  )
  rerender = () => hook.rerender()
  await waitFor(() => expect(hook.result.current.txs.status).toBe('success'))
  expect(queryFn).toHaveBeenCalledTimes(2)
})

it('useAccounts counts a waiting row dated tomorrow once midnight passes with the app open', async () => {
  await loadPendingWrites('u1')
  await mutate((ops) =>
    addChange(ops, {
      kind: 'tx-create',
      txId: 't1',
      payload: { id: 't1', type: 'expense', accountId: 'a-real', accountRecipientId: null, amount: '10', amountRecipient: null, categoryId: null, description: '', payeeId: null, tagId: null, labelIds: [], date: '2026-11-10 08:00:00' },
    }, { key: 'k1', seq: 1 }),
  )
  vi.useFakeTimers({ now: new Date(2026, 10, 9, 23, 59, 30) })
  onTestFinished(() => { vi.useRealTimers() })
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.user, wireUser)
  queryClient.setQueryData(queryKeys.accounts, [wireAccount])
  const { result } = renderHook(() => useAccounts(), { wrapper })
  expect(result.current.data?.[0]?.balance).toBe('100.5')

  await act(async () => { await vi.advanceTimersByTimeAsync(31_000) })
  expect(result.current.data?.[0]?.balance).toBe('90.5')
})

it('moving accounts between folders and hiding or showing a folder refetch the low-balance warnings', async () => {
  const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
  server.use(
    http.post('*/api/v1/account/move-account', () => ok({ items: [wireAccount] })),
    http.post('*/api/v1/account/hide-folder', () => ok({})),
    http.post('*/api/v1/account/show-folder', () => ok({})),
    http.post('*/api/v1/account/replace-folder', () => ok({})),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount])
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])
  const run = async (fire: () => void) => {
    queryClient.setQueryData(queryKeys.notifications, [])
    expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(false)
    act(fire)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(true))
  }

  const move = renderHook(() => useMoveAccount(), { wrapper }).result
  await run(() => move.current.mutate({ id: 'a-real', afterId: null, folderId: 'f1' }))
  const hide = renderHook(() => useHideFolder(), { wrapper }).result
  await run(() => hide.current.mutate('f1'))
  const show = renderHook(() => useShowFolder(), { wrapper }).result
  await run(() => show.current.mutate('f1'))
  const replace = renderHook(() => useReplaceFolder(), { wrapper }).result
  await run(() => replace.current.mutate({ id: 'f1', replaceId: 'f2' }))
})

it('sharing changes refetch the low-balance warnings (they decide who is warned)', async () => {
  const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
  server.use(
    http.post('*/api/v1/account/delete-account', () => ok({})),
    http.post('*/api/v1/account/accept-access', () => ok({})),
    http.post('*/api/v1/account/grant-access', () => ok({})),
    http.post('*/api/v1/account/revoke-access', () => ok({})),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [wireAccount, pendingAccount(1)])
  const run = async (fire: () => void) => {
    queryClient.setQueryData(queryKeys.notifications, [])
    expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(false)
    act(fire)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(true))
  }

  const leave = renderHook(() => useLeaveSharedAccount(), { wrapper }).result
  await run(() => leave.current.mutate('a-pending'))
  const accept = renderHook(() => useAcceptAccountAccess(), { wrapper }).result
  await run(() => accept.current.mutate({ accountId: 'a-pending', folderId: 'f1' }))
  const grant = renderHook(() => useGrantAccountAccess(), { wrapper }).result
  await run(() => grant.current.mutate({ accountId: 'a-real', userId: 'u2', role: 'user' }))
  const revoke = renderHook(() => useRevokeAccountAccess(), { wrapper }).result
  await run(() => revoke.current.mutate({ accountId: 'a-real', userId: 'u2' }))
})

it('an account in a folder the list has as hidden refetches the folders: the server may have shown it again', async () => {
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireAccount, transaction: null } })),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 0 }])
  const { result } = renderHook(() => useCreateAccount(), { wrapper })
  await act(async () => void (await result.current.mutateAsync({ name: 'Cash', currencyId: 'c1', balance: '0', icon: 'wallet', folderId: null })))
  expect(queryClient.getQueryState(queryKeys.folders)!.isInvalidated).toBe(true)
})

it('an account whose folder the list does not know refetches the folders; a known one does not', async () => {
  const item = { ...wireAccount }
  server.use(
    http.post('*/api/v1/account/create-account', () => HttpResponse.json({ success: true, message: '', data: { item, transaction: null } })),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])
  const { result } = renderHook(() => useCreateAccount(), { wrapper })
  const form = { name: 'Cash', currencyId: 'c1', balance: '0', icon: 'wallet', folderId: null }
  await act(async () => void (await result.current.mutateAsync(form)))
  expect(queryClient.getQueryState(queryKeys.folders)!.isInvalidated).toBe(false)

  item.folderId = 'f-made'
  await act(async () => void (await result.current.mutateAsync(form)))
  expect(queryClient.getQueryState(queryKeys.folders)!.isInvalidated).toBe(true)
})

it('deleting a folder refetches the folders, the accounts and the apps it moved', async () => {
  server.use(http.post('*/api/v1/account/replace-folder', () => HttpResponse.json({ success: true, message: '', data: {} })))
  const { queryClient, wrapper } = makeWrapper()
  const keys = [queryKeys.folders, queryKeys.accounts, queryKeys.apps]
  for (const key of keys) queryClient.setQueryData(key, [])
  const { result } = renderHook(() => useReplaceFolder(), { wrapper })
  await act(async () => void (await result.current.mutateAsync({ id: 'f1', replaceId: 'f2' })))
  for (const key of keys) expect(queryClient.getQueryState(key)!.isInvalidated).toBe(true)
})
