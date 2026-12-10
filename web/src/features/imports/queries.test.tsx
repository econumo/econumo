import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import type { ImportQueueDto, ImportRuleDto, ImportSourceDto } from '@/api/dto/imports'
import type { TransactionDto } from '@/api/dto/transaction'
import { METRICS, trackEvent } from '@/lib/metrics'
import { profileAttributes, setAnalyticsQueryClient } from '@/lib/analyticsProfile'
import { usePayees } from '@/features/classifications/queries'
import {
  cancelSuggestionRefresh,
  scheduleSuggestionRefresh,
  suggestionRetry,
  useAcceptImportSuggestion,
  useApplyImportRule,
  useCreateSuggestedPayee,
  useDismissImportSuggestion,
  useImportSuggestions,
  useCreateImportRule,
  useCreateImportSource,
  useDeleteImportSource,
  useIgnoreImportAccount,
  useImportCredentialKey,
  useImportQueuedEvent,
  useImportRules,
  useImportSources,
  useLinkImportAccount,
  usePendingBankTransactions,
  useRetryImportEvent,
  useSkipQueuedEvent,
  useSyncImportSource,
  useUnlinkImportAccount,
} from './queries'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})
const trackEventMock = vi.mocked(trackEvent)

const card = { externalAccountId: 'wallet', externalName: 'Apple Card', externalCurrency: 'USD', state: 'unmapped' as const, accountId: '', queuedCount: 1, tapCount: 1, lastSeenAt: '2026-08-20 17:42:03' }
const wireSource: ImportSourceDto = { id: 's1', provider: 'apple-wallet', name: 'iPhone', status: 'active', createdAt: '2026-08-01 00:00:00', lastSyncedAt: '', lastRunStatus: '', lastRunAt: '', lastRunError: '', lastRunErrorAccountId: '', lastRunErrorCode: '', credentialCiphertext: '', cards: [card] }
const queued = { linkId: 'l1', sourceId: 's1', externalAccountId: 'wallet', accountId: '', payee: 'Blue Bottle', amount: '4.75', currency: 'USD', type: 'expense' as const, postedAt: '2026-08-20 17:42:03', reason: 'unmapped' as const }
const wireQueue: ImportQueueDto = { queued: [queued], skipped: [], failed: [] }

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  server.use(...coreHandlers())
  trackEventMock.mockReset()
})

afterEach(() => setAnalyticsQueryClient(null))

it('connect and disconnect events see the updated apple-wallet user attribute', async () => {
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importSources, [])
  setAnalyticsQueryClient(queryClient)
  const captured: unknown[] = []
  trackEventMock.mockImplementation((metric, data) => { captured.push([metric, data, profileAttributes().import_apple_wallet]) })
  server.use(
    http.post('*/api/v1/import/create-source', () => HttpResponse.json({ success: true, data: { item: { ...wireSource, cards: [] } } })),
    http.post('*/api/v1/import/delete-source', () => HttpResponse.json({ success: true, data: { items: [] } })),
  )
  const { result } = renderHook(() => ({ connect: useCreateImportSource(), disconnect: useDeleteImportSource() }), { wrapper })
  await act(() => result.current.connect.mutateAsync({ provider: 'apple-wallet', name: 'iPhone' }))
  await act(() => result.current.disconnect.mutateAsync('s1'))
  expect(captured).toEqual([
    [METRICS.IMPORT_SOURCE_CONNECT, { provider: 'apple-wallet' }, 'on'],
    [METRICS.IMPORT_SOURCE_DISCONNECT, { provider: 'apple-wallet' }, 'off'],
  ])
  server.use(http.post('*/api/v1/import/delete-source', () => HttpResponse.json({ message: 'unavailable' }, { status: 500 })))
  await act(async () => { await expect(result.current.disconnect.mutateAsync('s1')).rejects.toThrow() })
  expect(captured).toHaveLength(2)
})

it('useImportSources fetches the source list with its cards', async () => {
  server.use(http.get('*/api/v1/import/get-source-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [wireSource] } })))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportSources(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data![0].cards[0].state).toBe('unmapped')
})

it('useLinkImportAccount replaces the source in the cache and refetches the ledger when a run happened', async () => {
  const mapped = { ...wireSource, cards: [{ ...card, state: 'mapped', accountId: 'a1', queuedCount: 0 }] }
  server.use(http.post('*/api/v1/import/link-account', () =>
    HttpResponse.json({ success: true, message: '', data: { item: mapped, run: { id: 'r1', status: 'finished', importedCount: 1, matchedCount: 0, skippedCount: 0, failedCount: 0 } } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, [wireSource])
  queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, [])
  queryClient.setQueryData(queryKeys.debt('d1'), null)
  const { result } = renderHook(() => useLinkImportAccount(), { wrapper })
  result.current.mutate({ sourceId: 's1', externalAccountId: 'wallet', accountId: 'a1' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData<ImportSourceDto[]>(queryKeys.importSources)![0].cards[0].state).toBe('mapped')
  expect(queryClient.getQueryState(queryKeys.transactions)?.isInvalidated).toBe(true)
  // imported payments move a debt's balance, which Edit pre-fills from
  expect(queryClient.getQueryState(queryKeys.debt('d1'))?.isInvalidated).toBe(true)
})

it('a link fires map, remap or nothing extra depending on the card it replaces', async () => {
  const mappedTo = (accountId: string) => ({ ...wireSource, cards: [{ ...card, state: 'mapped' as const, accountId, queuedCount: 0 }] })
  const ignored = { ...wireSource, cards: [{ ...card, state: 'ignored' as const }] }
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    const { accountId } = await request.json() as { accountId: string }
    return HttpResponse.json({ success: true, message: '', data: { item: mappedTo(accountId), run: null } })
  }))
  const { queryClient, wrapper } = makeWrapper()
  const { result } = renderHook(() => useLinkImportAccount(), { wrapper })
  const link = async (before: ImportSourceDto | null, accountId: string) => {
    queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, before ? [before] : [])
    trackEventMock.mockReset()
    await act(() => result.current.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet', accountId }))
    return trackEventMock.mock.calls.filter(([metric]) => metric !== METRICS.IMPORT_ACCOUNT_LINK)
  }
  const counts = { imported: 0, matched: 0 }
  expect(await link(wireSource, 'a1')).toEqual([[METRICS.IMPORT_ACCOUNT_MAP, { provider: 'apple-wallet', from: 'unmapped', ...counts }]])
  expect(await link(ignored, 'a1')).toEqual([[METRICS.IMPORT_ACCOUNT_MAP, { provider: 'apple-wallet', from: 'ignored', ...counts }]])
  expect(await link(null, 'a1')).toEqual([[METRICS.IMPORT_ACCOUNT_MAP, { provider: 'apple-wallet', from: 'unmapped', ...counts }]])
  expect(await link(mappedTo('a1'), 'a2')).toEqual([[METRICS.IMPORT_ACCOUNT_REMAP, { provider: 'apple-wallet', ...counts }]])
  expect(await link(mappedTo('a1'), 'a1')).toEqual([])
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_ACCOUNT_LINK, counts)
})

it('useUnlinkImportAccount fires the unmap event', async () => {
  server.use(http.post('*/api/v1/import/unlink-account', () =>
    HttpResponse.json({ success: true, message: '', data: { item: wireSource, run: null } })))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useUnlinkImportAccount(), { wrapper })
  await act(() => result.current.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet' }))
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_ACCOUNT_UNMAP, { provider: 'apple-wallet' })
})

describe('a bridge source in analytics', () => {
  const bridgeSource: ImportSourceDto = { ...wireSource, id: 'b1', provider: 'bridge:monobank', name: 'Monobank', cards: [card] }
  const mappedTo = (accountId: string): ImportSourceDto => ({ ...bridgeSource, cards: [{ ...card, state: 'mapped', accountId, queuedCount: 0 }] })

  it('connect tracks the provider as bridge', async () => {
    server.use(http.post('*/api/v1/import/create-source', () => HttpResponse.json({ success: true, data: { item: bridgeSource } })))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useCreateImportSource(), { wrapper })
    await act(() => result.current.mutateAsync({ provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: 'c' }))
    expect(trackEventMock.mock.calls).toEqual([[METRICS.IMPORT_SOURCE_CONNECT, { provider: 'bridge' }]])
  })

  it('map, remap and unmap track the provider as bridge', async () => {
    server.use(
      http.post('*/api/v1/import/link-account', async ({ request }) => {
        const { accountId } = await request.json() as { accountId: string }
        return HttpResponse.json({ success: true, message: '', data: { item: mappedTo(accountId), run: null } })
      }),
      http.post('*/api/v1/import/unlink-account', () => HttpResponse.json({ success: true, message: '', data: { item: bridgeSource, run: null } })),
    )
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => ({ link: useLinkImportAccount(), unlink: useUnlinkImportAccount() }), { wrapper })
    const counts = { imported: 0, matched: 0 }
    queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, [bridgeSource])
    await act(() => result.current.link.mutateAsync({ sourceId: 'b1', externalAccountId: 'wallet', accountId: 'a1' }))
    await act(() => result.current.link.mutateAsync({ sourceId: 'b1', externalAccountId: 'wallet', accountId: 'a2' }))
    await act(() => result.current.unlink.mutateAsync({ sourceId: 'b1', externalAccountId: 'wallet' }))
    expect(trackEventMock.mock.calls.filter(([metric]) => metric !== METRICS.IMPORT_ACCOUNT_LINK)).toEqual([
      [METRICS.IMPORT_ACCOUNT_MAP, { provider: 'bridge', from: 'unmapped', ...counts }],
      [METRICS.IMPORT_ACCOUNT_REMAP, { provider: 'bridge', ...counts }],
      [METRICS.IMPORT_ACCOUNT_UNMAP, { provider: 'bridge' }],
    ])
    expect(JSON.stringify(trackEventMock.mock.calls)).not.toContain('monobank')
  })

  it('simplefin keeps its own value', async () => {
    const simplefin: ImportSourceDto = { ...bridgeSource, provider: 'simplefin', name: 'SimpleFIN' }
    server.use(http.post('*/api/v1/import/create-source', () => HttpResponse.json({ success: true, data: { item: simplefin } })))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useCreateImportSource(), { wrapper })
    await act(() => result.current.mutateAsync({ provider: 'simplefin', name: 'SimpleFIN', credentialCiphertext: 'c' }))
    expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_SOURCE_CONNECT, { provider: 'simplefin' })
  })

  it('a disconnect tracks the provider even when the source list changed during the request', async () => {
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, [bridgeSource])
    server.use(http.post('*/api/v1/import/delete-source', () => {
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, [])
      return HttpResponse.json({ success: true, data: { items: [] } })
    }))
    const { result } = renderHook(() => useDeleteImportSource(), { wrapper })
    await act(() => result.current.mutateAsync('b1'))
    expect(trackEventMock.mock.calls).toEqual([[METRICS.IMPORT_SOURCE_DISCONNECT, { provider: 'bridge' }]])
  })

  it('a disconnect drops the cached runs of that source only', async () => {
    const { queryClient, wrapper } = makeWrapper()
    const runOf = (id: string, sourceId: string) => ({ item: { id, sourceId }, links: [] })
    queryClient.setQueryData(queryKeys.importRuns('b1'), [runOf('r1', 'b1').item])
    queryClient.setQueryData(queryKeys.importRuns('s1'), [runOf('r2', 's1').item])
    queryClient.setQueryData(queryKeys.importRun('r1'), runOf('r1', 'b1'))
    queryClient.setQueryData(queryKeys.importRun('r2'), runOf('r2', 's1'))
    server.use(http.post('*/api/v1/import/delete-source', () => HttpResponse.json({ success: true, data: { items: [] } })))
    const { result } = renderHook(() => useDeleteImportSource(), { wrapper })
    await act(() => result.current.mutateAsync('b1'))
    expect(queryClient.getQueryData(queryKeys.importRuns('b1'))).toBeUndefined()
    expect(queryClient.getQueryData(queryKeys.importRun('r1'))).toBeUndefined()
    expect(queryClient.getQueryData(queryKeys.importRuns('s1'))).toEqual([runOf('r2', 's1').item])
    expect(queryClient.getQueryData(queryKeys.importRun('r2'))).toEqual(runOf('r2', 's1'))
  })
})

it('useImportQueuedEvent prepends the transaction and drops the queue row', async () => {
  const wireTx = {
    id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense',
    accountId: 'a1', accountRecipientId: null, amount: '4.75', amountRecipient: null,
    categoryId: 'c1', description: 'Blue Bottle', payeeId: null, tagId: null, labelIds: [], recurringId: null, isImported: 1, isAiAssigned: 0,
    date: '2026-08-20 17:42:03',
  }
  server.use(http.post('*/api/v1/import/import-queued-event', () =>
    HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<ImportQueueDto>(queryKeys.importQueue, wireQueue)
  queryClient.setQueryData<TransactionDto[]>(queryKeys.transactions, [])
  const { result } = renderHook(() => useImportQueuedEvent(), { wrapper })
  result.current.mutate({ payload: {
    linkId: 'l1',
    transaction: { type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '4.75', amountRecipient: null, categoryId: 'c1', description: 'Blue Bottle', payeeId: null, tagId: null, labelIds: [], date: '2026-08-20 17:42:03' },
  } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData<TransactionDto[]>(queryKeys.transactions)![0].id).toBe('t1')
  expect(queryClient.getQueryData<ImportQueueDto>(queryKeys.importQueue)!.queued).toHaveLength(0)
})

it('useImportQueuedEvent: a replay refreshes what a success would, and the app-wide after-write set', async () => {
  server.use(http.post('*/api/v1/import/import-queued-event', () =>
    HttpResponse.json({ success: false, message: 'Этот запрос уже выполнен.', code: 409, errors: {}, resourceId: 't1' }, { status: 409 })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useImportQueuedEvent(), { wrapper })
  await expect(result.current.mutateAsync({ payload: {
    linkId: 'l1',
    transaction: { type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '4.75', amountRecipient: null, categoryId: 'c1', description: 'Blue Bottle', payeeId: null, tagId: null, labelIds: [], date: '2026-08-20 17:42:03' },
  } })).rejects.toBeTruthy()
  const keys = spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown[] }).queryKey))
  expect(keys).toEqual(expect.arrayContaining([
    queryKeys.importQueue, ['importSourceHistory'], queryKeys.importSources, queryKeys.importSuggestions,
    queryKeys.recurring, queryKeys.budget, queryKeys.notifications, queryKeys.transactions, queryKeys.accounts,
    queryKeys.reportFlow, queryKeys.reportNetWorth,
  ].map((k) => JSON.stringify(k))))
})

it('useSkipQueuedEvent replaces the whole queue from the response', async () => {
  server.use(http.post('*/api/v1/import/skip-queued-event', () =>
    HttpResponse.json({ success: true, message: '', data: { queued: [], skipped: [queued], failed: [] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<ImportQueueDto>(queryKeys.importQueue, wireQueue)
  const { result } = renderHook(() => useSkipQueuedEvent(), { wrapper })
  result.current.mutate('l1')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData<ImportQueueDto>(queryKeys.importQueue)!.skipped).toHaveLength(1)
})

it('useSyncImportSource refreshes ledger caches only when the run wrote something, and fires IMPORT_SYNC', async () => {
  const run = {
    id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'completed', trigger: 'manual',
    importedCount: 2, matchedCount: 1, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0,
    errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02',
  }
  let body: unknown
  server.use(http.post('*/api/v1/import/sync-source', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { run, accounts: [] } })
  }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.transactions, { stale: true })
  queryClient.setQueryData(queryKeys.debts, [])
  const { result } = renderHook(() => useSyncImportSource(), { wrapper })
  await act(() => result.current.mutateAsync({ sourceId: 's2', accessUrl: 'https://u:p@b/x', binding: 'v1:c v1:k', startDate: '2026-08-01' }))
  expect(body).toEqual({ sourceId: 's2', accessUrl: 'https://u:p@b/x', startDate: '2026-08-01' })
  expect(queryClient.getQueryState(queryKeys.transactions)?.isInvalidated).toBe(true)
  expect(queryClient.getQueryState(queryKeys.debts)?.isInvalidated).toBe(true)
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_SYNC, { trigger: 'manual', imported: 2, matched: 1, pending: 0, from: 'settings' })
})

describe('pending bank rows', () => {
  const hold = { id: 'h1', accountId: 'a1', sourceId: 'b1', sourceName: 'Monobank', payee: 'Corner Coffee', description: '', amount: '-4.50', currency: 'USD', date: '2026-12-09 10:00:00', checkedAt: '2026-12-09 10:00:05' }
  const syncRun = {
    id: 'r1', sourceId: 'b1', provider: 'bridge:monobank', status: 'completed', trigger: 'manual',
    importedCount: 0, matchedCount: 0, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0,
    errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02',
  }

  it('a GET started before a mapping change is aborted, and the refetch decides', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => { release = r })
    let calls = 0
    let heldAborted: boolean | undefined
    server.use(
      http.get('*/api/v1/import/get-pending-transaction-list', async ({ request }) => {
        calls += 1
        if (calls === 1) {
          await gate
          heldAborted = request.signal.aborted
          return HttpResponse.json({ success: true, message: '', data: { items: [hold] } })
        }
        return HttpResponse.json({ success: true, message: '', data: { items: [] } })
      }),
      http.post('*/api/v1/import/ignore-account', () =>
        HttpResponse.json({ success: true, message: '', data: { item: wireSource, run: null } })),
    )
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => ({ pending: usePendingBankTransactions(), ignore: useIgnoreImportAccount() }), { wrapper })
    await waitFor(() => expect(calls).toBe(1))
    await act(() => result.current.ignore.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet' }))
    await waitFor(() => expect(result.current.pending.data).toEqual([]))
    release()
    await waitFor(() => expect(heldAborted).toBe(true))
    expect(result.current.pending.data).toEqual([])
  })

  it('a link, ignore, unlink, reconnect and disconnect each refresh the rows', async () => {
    server.use(
      http.post('*/api/v1/import/link-account', () => HttpResponse.json({ success: true, message: '', data: { item: wireSource, run: null } })),
      http.post('*/api/v1/import/ignore-account', () => HttpResponse.json({ success: true, message: '', data: { item: wireSource, run: null } })),
      http.post('*/api/v1/import/unlink-account', () => HttpResponse.json({ success: true, message: '', data: { item: wireSource, run: null } })),
      http.post('*/api/v1/import/create-source', () => HttpResponse.json({ success: true, data: { item: { ...wireSource, credentialCiphertext: 'new' } } })),
      http.post('*/api/v1/import/delete-source', () => HttpResponse.json({ success: true, data: { items: [] } })),
    )
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => ({
      link: useLinkImportAccount(),
      ignore: useIgnoreImportAccount(),
      unlink: useUnlinkImportAccount(),
      connect: useCreateImportSource(),
      disconnect: useDeleteImportSource(),
    }), { wrapper })
    const refreshedBy = async (write: () => Promise<unknown>) => {
      queryClient.setQueryData(queryKeys.importPending, [hold])
      expect(queryClient.getQueryState(queryKeys.importPending)?.isInvalidated).toBe(false)
      await act(write)
      await waitFor(() => expect(queryClient.getQueryState(queryKeys.importPending)?.isInvalidated).toBe(true))
    }
    await refreshedBy(() => result.current.link.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet', accountId: 'a1' }))
    await refreshedBy(() => result.current.ignore.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet' }))
    await refreshedBy(() => result.current.unlink.mutateAsync({ sourceId: 's1', externalAccountId: 'wallet' }))
    await refreshedBy(() => result.current.connect.mutateAsync({ provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: 'new' }))
    await refreshedBy(() => result.current.disconnect.mutateAsync('s1'))
  })

  it('a sync reports the holds it stored in its event and refreshes the rows', async () => {
    server.use(http.post('*/api/v1/import/sync-source', () =>
      HttpResponse.json({ success: true, message: '', data: { run: syncRun, accounts: [], pendingCount: 2 } })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(queryKeys.importPending, [hold])
    const { result } = renderHook(() => useSyncImportSource(), { wrapper })
    await act(() => result.current.mutateAsync({ sourceId: 'b1', accessUrl: 'https://u:p@b/x', binding: 'v1:c v1:k', startDate: '2026-08-01' }))
    expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_SYNC, { trigger: 'manual', imported: 0, matched: 0, pending: 2, from: 'settings' })
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.importPending)?.isInvalidated).toBe(true))
  })

  it('a server without the route reads as no rows', async () => {
    server.use(http.get('*/api/v1/import/get-pending-transaction-list', () => HttpResponse.json({ message: 'Not Found' }, { status: 404 })))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => usePendingBankTransactions(), { wrapper })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.data).toEqual([])
  })
})

it('a sync refreshes the payees with the suggestions', async () => {
  const run = {
    id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'completed', trigger: 'manual',
    importedCount: 1, matchedCount: 0, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0,
    errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02',
  }
  server.use(http.post('*/api/v1/import/sync-source', () => HttpResponse.json({ success: true, message: '', data: { run, accounts: [] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.payees, [])
  const { result } = renderHook(() => useSyncImportSource(), { wrapper })
  await act(() => result.current.mutateAsync({ sourceId: 's2', accessUrl: 'https://u:p@b/x', binding: 'v1:c v1:k', startDate: '2026-08-01' }))
  expect(queryClient.getQueryState(queryKeys.payees)?.isInvalidated).toBe(true)
})

// An Apple Wallet tap reaches the server without this device, and the job then fills it in: the
// suggestion list's refetch on focus also refreshes an accounts list older than a minute, whose
// revisions drive the transaction sync.
it('a suggestion list fetch refreshes the accounts list when it is older than a minute', async () => {
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [], { updatedAt: Date.now() - 61_000 })
  const { result } = renderHook(() => useImportSuggestions(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryState(queryKeys.accounts)?.isInvalidated).toBe(true)
})

it('a suggestion list fetch leaves a fresh accounts list alone', async () => {
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [])
  const { result } = renderHook(() => useImportSuggestions(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryState(queryKeys.accounts)?.isInvalidated).toBe(false)
})

// the create-payee state of a suggestion no longer listed (accepted or dismissed elsewhere) is dropped
it('a suggestion gone from the list forgets its create-payee key', async () => {
  const ids: string[] = []
  server.use(
    http.get('*/api/v1/payee/get-payee-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
    http.post('*/api/v1/payee/create-payee', async ({ request }) => {
      const body = (await request.json()) as { name: string }
      ids.push(request.headers.get('Idempotency-Key') ?? '')
      return ids.length === 1
        ? HttpResponse.error()
        : HttpResponse.json({ success: true, message: '', data: { item: { id: 'p-new', ownerUserId: 'u1', name: body.name, position: 0, isArchived: 0, createdAt: '', updatedAt: '' } } })
    }),
    http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
  )
  const { wrapper } = makeWrapper()
  const create = renderHook(() => useCreateSuggestedPayee(), { wrapper })
  const vars = { suggestionId: 'sg-pruned', name: 'Blue Bottle', ownerUserId: 'u1' }
  await expect(act(() => create.result.current.mutateAsync(vars))).rejects.toBeDefined()
  const list = renderHook(() => useImportSuggestions(), { wrapper })
  await waitFor(() => expect(list.result.current.isSuccess).toBe(true))
  await act(() => create.result.current.mutateAsync(vars))
  expect(ids).toHaveLength(2)
  expect(ids[1]).not.toBe(ids[0])
})

it('a suggestion naming a payee the cached list lacks refetches the payee list', async () => {
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'sg1', payeeId: 'p-job', payeeName: '' }] } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.payees, [{ id: 'p1', ownerUserId: 'u1', name: 'Grocer', position: 0, isArchived: 0, createdAt: '', updatedAt: '' }])
  const { result } = renderHook(() => useImportSuggestions(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryState(queryKeys.payees)?.isInvalidated).toBe(true)
})

it('useAcceptImportSuggestion invalidates the plan with the other ledger views', async () => {
  server.use(http.post('*/api/v1/import/accept-suggestion', () => HttpResponse.json({ success: true, message: '', data: { updated: 1 } })))
  const { queryClient, wrapper } = makeWrapper()
  for (const key of [queryKeys.budgetPlan, queryKeys.budget, queryKeys.budgetTransactions, queryKeys.transactions, queryKeys.accounts]) {
    queryClient.setQueryData(key, { stale: true })
  }
  const { result } = renderHook(() => useAcceptImportSuggestion(), { wrapper })
  await act(() => result.current.mutateAsync({ id: 'sg1', ruleId: 'r1', changes: { changedMatch: false, changedCategory: false, changedPayee: false } }))
  for (const key of [queryKeys.budgetPlan, queryKeys.budget, queryKeys.budgetTransactions, queryKeys.transactions, queryKeys.accounts]) {
    expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true)
  }
})

it('an accept retried from a new hook instance after a lost answer counts as done', async () => {
  const calls: number[] = []
  server.use(
    http.post('*/api/v1/import/accept-suggestion', () => {
      calls.push(1)
      return calls.length === 1
        ? HttpResponse.error()
        : HttpResponse.json({ success: false, message: 'Import suggestion not found', code: 0, errors: {} }, { status: 400 })
    }),
    http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
  )
  const vars = { id: 'sg-remount', ruleId: 'r1', changes: { changedMatch: false, changedCategory: false, changedPayee: false } }
  const { wrapper } = makeWrapper()
  const first = renderHook(() => useAcceptImportSuggestion(), { wrapper })
  await expect(act(() => first.result.current.mutateAsync(vars))).rejects.toBeDefined()
  first.unmount()
  const second = renderHook(() => useAcceptImportSuggestion(), { wrapper })
  await expect(act(() => second.result.current.mutateAsync(vars))).resolves.toEqual({ updated: 0, alreadyGone: true })
})

it('an accept after a definite refusal is a first attempt again, so a gone suggestion is an error', async () => {
  const calls: number[] = []
  server.use(
    http.post('*/api/v1/import/accept-suggestion', () => {
      calls.push(1)
      return calls.length === 1
        ? HttpResponse.json({ success: false, message: 'Import rule not found', code: 0, errors: {} }, { status: 400 })
        : HttpResponse.json({ success: false, message: 'Import suggestion not found', code: 0, errors: {} }, { status: 400 })
    }),
    http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
  )
  const vars = { id: 'sg-refused', ruleId: 'r1', changes: { changedMatch: false, changedCategory: false, changedPayee: false } }
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAcceptImportSuggestion(), { wrapper })
  await expect(act(() => result.current.mutateAsync(vars))).rejects.toBeDefined()
  await expect(act(() => result.current.mutateAsync(vars))).rejects.toBeDefined()
  expect(calls).toHaveLength(2)
})

it('a dismiss refused because the suggestion is already gone counts as done', async () => {
  server.use(
    http.post('*/api/v1/import/dismiss-suggestion', () => HttpResponse.json({ success: false, message: 'Import suggestion not found', code: 0, errors: {} }, { status: 400 })),
    http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importSuggestions, [{ id: 'sg1' }])
  const { result } = renderHook(() => useDismissImportSuggestion(), { wrapper })
  await act(() => result.current.mutateAsync('sg1'))
  expect(queryClient.getQueryData(queryKeys.importSuggestions)).toEqual([])
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_SUGGESTION_DISMISS)
})

// Dismisses answered out of order must not bring a dismissed row back: only
// that id leaves the cache, and the list is refetched.
it('a dismiss removes only its own row from the cached list and invalidates it', async () => {
  server.use(
    http.post('*/api/v1/import/dismiss-suggestion', () => HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'sg1' }, { id: 'sg2' }, { id: 'sg3' }] } })),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importSuggestions, [{ id: 'sg1' }, { id: 'sg2' }])
  const { result } = renderHook(() => useDismissImportSuggestion(), { wrapper })
  await act(() => result.current.mutateAsync('sg1'))
  expect(queryClient.getQueryData(queryKeys.importSuggestions)).toEqual([{ id: 'sg2' }])
  expect(queryClient.getQueryState(queryKeys.importSuggestions)?.isInvalidated).toBe(true)
})

it('a dismiss refused for a suggestion still listed stays an error', async () => {
  server.use(
    http.post('*/api/v1/import/dismiss-suggestion', () => HttpResponse.json({ success: false, message: 'boom', code: 0, errors: {} }, { status: 400 })),
    http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'sg1' }] } })),
  )
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useDismissImportSuggestion(), { wrapper })
  await act(async () => { await expect(result.current.mutateAsync('sg1')).rejects.toThrow() })
})

it('the suggestion list does not retry a 404 from an older server', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => {
    calls += 1
    return HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })
  }))
  const queryClient = new QueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useImportSuggestions(), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(calls).toBe(1)
})

it('suggestionRetry retries other failures like every read', () => {
  const httpError = (status: number) => Object.assign(new Error('x'), { isAxiosError: true, response: { status } })
  expect(suggestionRetry(0, httpError(404))).toBe(false)
  expect(suggestionRetry(0, httpError(500))).toBe(true)
  expect(suggestionRetry(3, httpError(500))).toBe(false)
})

describe('suggestion refresh after a sync', () => {
  afterEach(() => {
    cancelSuggestionRefresh()
    vi.useRealTimers()
  })

  // the job assigns categories and payees (creating payees) after the sync answered: the ledger
  // views and the payee list must show them
  it('refetches the suggestions, the payees and the ledger views at 15 s and 60 s when AI is on', () => {
    vi.useFakeTimers()
    window.econumoConfig = { AI_ENABLED: true }
    const queryClient = new QueryClient()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    scheduleSuggestionRefresh(queryClient)
    vi.advanceTimersByTime(14_999)
    expect(spy).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    const keys = [queryKeys.importSuggestions, queryKeys.payees, queryKeys.transactions, queryKeys.accounts, queryKeys.budget, queryKeys.budgetPlan, queryKeys.debts, queryKeys.budgetTransactions, queryKeys.notifications]
    expect(spy.mock.calls).toEqual(keys.map((queryKey) => [{ queryKey }]))
    vi.advanceTimersByTime(45_000)
    expect(spy).toHaveBeenCalledTimes(keys.length * 2)
  })

  it('schedules nothing without AI', () => {
    vi.useFakeTimers()
    window.econumoConfig = { AI_ENABLED: false }
    const queryClient = new QueryClient()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    scheduleSuggestionRefresh(queryClient)
    vi.advanceTimersByTime(120_000)
    expect(spy).not.toHaveBeenCalled()
  })

  it('a sync that imported rows schedules the refresh', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    window.econumoConfig = { IMPORT_SIMPLEFIN: true, AI_ENABLED: true }
    const run = {
      id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'completed', trigger: 'manual',
      importedCount: 1, matchedCount: 0, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0,
      errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02',
    }
    server.use(http.post('*/api/v1/import/sync-source', () => HttpResponse.json({ success: true, message: '', data: { run, accounts: [] } })))
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useSyncImportSource(), { wrapper })
    await act(() => result.current.mutateAsync({ sourceId: 's2', accessUrl: 'https://u:p@b/x', binding: 'v1:c v1:k', startDate: '2026-08-01' }))
    queryClient.setQueryData(queryKeys.importSuggestions, [])
    expect(queryClient.getQueryState(queryKeys.importSuggestions)?.isInvalidated).toBe(false)
    vi.advanceTimersByTime(15_000)
    expect(queryClient.getQueryState(queryKeys.importSuggestions)?.isInvalidated).toBe(true)
  })
})

it('useSyncImportSource invalidates the source list on a failed sync (a failed run still recorded on the source)', async () => {
  server.use(http.post('*/api/v1/import/sync-source', () =>
    HttpResponse.json({ success: false, message: 'boom', code: 0, errors: {} }, { status: 500 })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importSources, [wireSource])
  const { result } = renderHook(() => useSyncImportSource(), { wrapper })
  await act(() =>
    result.current.mutateAsync({ sourceId: 's1', accessUrl: 'https://u:p@b/x', binding: 'v1:c v1:k', startDate: '2026-08-01' }).catch(() => {}),
  )
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(queryClient.getQueryState(queryKeys.importSources)?.isInvalidated).toBe(true)
})

it('getImportCredentialKey maps the empty no-key-yet payload to null', async () => {
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportCredentialKey(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data).toBeNull()
})

const wireRule: ImportRuleDto = {
  id: 'rule1', sourceId: '', action: 'classify', matchField: 'external_payee', matchType: 'contains', matchValue: 'BLUE BOTTLE',
  isCaseSensitive: false, categoryId: 'c1', payeeId: '', tagId: '', labelIds: [], priority: 0,
  createdAt: '2026-09-08 10:00:00', updatedAt: '2026-09-08 10:00:00',
}

it('useImportRules fetches the rule list', async () => {
  server.use(http.get('*/api/v1/import/get-rule-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [wireRule] } })))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportRules(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data![0].matchValue).toBe('BLUE BOTTLE')
})

// The server REQUIRES a client-minted id (it is the create's idempotency
// key) and rejects a blank one with a 400 on field `id` — no call site passes
// one, so the hook mints it. Asserting on the posted body is the only thing
// that would have caught the mismatch: msw does not validate it.
it('useCreateImportRule mints the rule id, posts the spec, appends to the cache, and reports the action', async () => {
  let body: Record<string, unknown> | null = null
  server.use(http.post('*/api/v1/import/create-rule', async ({ request }) => {
    body = await request.json() as Record<string, unknown>
    return HttpResponse.json({ success: true, message: '', data: { ...wireRule, action: body.action } })
  }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<ImportRuleDto[]>(queryKeys.importRules, [])
  const { result } = renderHook(() => useCreateImportRule(), { wrapper })
  const { id: _id, createdAt: _c, updatedAt: _u, ...spec } = wireRule
  await act(async () => { await result.current.mutateAsync({ spec: { ...spec, action: 'skip' } }) })
  expect(body).toMatchObject({ action: 'skip', matchValue: 'BLUE BOTTLE' })
  expect(body!.id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  expect(queryClient.getQueryData<ImportRuleDto[]>(queryKeys.importRules)).toHaveLength(1)
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_RULE_CREATE, { action: 'skip' })
})

it('useCreateImportRule posts a caller-supplied id verbatim', async () => {
  let body: Record<string, unknown> | null = null
  server.use(http.post('*/api/v1/import/create-rule', async ({ request }) => {
    body = await request.json() as Record<string, unknown>
    return HttpResponse.json({ success: true, message: '', data: wireRule })
  }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useCreateImportRule(), { wrapper })
  const { id: _id, createdAt: _c, updatedAt: _u, ...spec } = wireRule
  await act(async () => { await result.current.mutateAsync({ spec, id: '0192b1e4-0000-7000-8000-000000000001' }) })
  expect(body!.id).toBe('0192b1e4-0000-7000-8000-000000000001')
})

it('useApplyImportRule posts the scope and invalidates the ledger caches', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/apply-rule', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { updated: 3, skipped: 2 } })
  }))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useApplyImportRule(), { wrapper })
  let out: unknown
  await act(async () => {
    out = await result.current.mutateAsync({ ruleId: 'rule1', scope: { scope: 'run', runId: 'r1', scopeSourceId: '' }, includeEdited: false })
  })
  expect(body).toEqual({ ruleId: 'rule1', scope: 'run', runId: 'r1', scopeSourceId: '', includeEdited: false })
  expect(out).toEqual({ updated: 3, skipped: 2 })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.transactions })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.budget })
  // a recategorized row can become, or stop being, a debt payment
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.debts })
  // the low-balance warnings read the same ledger
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.notifications })
  // an apply rewrites applied_* on the rows it touched; that cache holds them
  // for ten minutes and the post-edit rule prompt compares against it
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['transactionImports'] })
  expect(trackEventMock).toHaveBeenCalledWith(METRICS.IMPORT_RULE_APPLY, { updated: 3, skipped: 2 })
})

it('useRetryImportEvent refreshes the ledger caches, debts included', async () => {
  server.use(http.post('*/api/v1/import/retry-event', () => HttpResponse.json({ success: true, message: '', data: {} })))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useRetryImportEvent(), { wrapper })
  await act(() => result.current.mutateAsync('e1'))
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.budget })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.debts })
  // the low-balance warnings read the same ledger
  expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.notifications })
})


it('the suggested payee read cancels an older payee list read, so that one cannot land over it', async () => {
  const blue = { id: 'p-blue', ownerUserId: 'u1', name: 'Blue Bottle', position: 0, isArchived: 0, createdAt: '', updatedAt: '' }
  let reads = 0
  let releaseStale: () => void = () => {}
  server.use(http.get('*/api/v1/payee/get-payee-list', async () => {
    reads++
    if (reads === 1) {
      await new Promise<void>((resolve) => {
        releaseStale = resolve
      })
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }
    return HttpResponse.json({ success: true, message: '', data: { items: [blue] } })
  }))
  const { queryClient, wrapper } = makeWrapper()
  renderHook(() => usePayees(), { wrapper })
  await waitFor(() => expect(reads).toBe(1))
  const create = renderHook(() => useCreateSuggestedPayee(), { wrapper })
  const answer = await act(() => create.result.current.mutateAsync({ suggestionId: 'sg-fresh', name: 'Blue Bottle', ownerUserId: 'u1' }))
  expect(answer.payee?.id).toBe('p-blue')
  releaseStale()
  await new Promise((r) => setTimeout(r, 50))
  expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.payees)?.map((p) => p.id)).toEqual(['p-blue'])
})

it('useImportQueuedEvent: a refusal (the row Saved in another tab) reads the queue again', async () => {
  server.use(http.post('*/api/v1/import/import-queued-event', () =>
    HttpResponse.json({ success: false, message: 'This bank transaction is no longer waiting.', code: 400, errors: {} }, { status: 400 })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useImportQueuedEvent(), { wrapper })
  await expect(result.current.mutateAsync({ payload: {
    linkId: 'l1',
    transaction: { type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '4.75', amountRecipient: null, categoryId: 'c1', description: 'Blue Bottle', payeeId: null, tagId: null, labelIds: [], date: '2026-08-20 17:42:03' },
  } })).rejects.toBeTruthy()
  const keys = spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown[] }).queryKey))
  expect(keys).toEqual([JSON.stringify(queryKeys.importQueue)])
})
