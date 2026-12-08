import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import type { PostRecurringPayload, RecurringDto } from '@/api/dto/recurring'
import { toast } from 'sonner'
import { trackEvent } from '@/lib/metrics'
import { closeWhenHandled, useActiveRecurring, useCompleteRecurring, useUncompleteRecurring, useCreateRecurring, useDeleteRecurring, usePostRecurring, useRecurring, useSkipRecurring, useUpdateRecurring } from './queries'

const wireRecurring = {
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '50.5', categoryId: 'c1', payeeId: null, tagId: null, description: 'rent',
  schedule: 'monthly', nextPaymentAt: '2026-08-31 00:00:00', endsAt: null, completedAt: null,
}

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@/lib/metrics', async (orig) => ({ ...(await orig<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('useRecurring fetches the list with decimal-string amounts', async () => {
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [wireRecurring] } })))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useRecurring(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data![0].amount).toBe('50.5')
})

it('useSkipRecurring updates the cached template', async () => {
  server.use(http.post('*/api/v1/recurring/skip-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurring, nextPaymentAt: '2026-09-30 00:00:00' } } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [{ ...wireRecurring, amount: '50.5' } as RecurringDto])
  const { result } = renderHook(() => useSkipRecurring(), { wrapper })
  result.current.mutate({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  const cached = queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)
  expect(cached![0].nextPaymentAt).toBe('2026-09-30 00:00:00')
})

it('usePostRecurring prepends the transaction, replaces accounts, advances the template', async () => {
  const wireTx = {
    id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense',
    accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null,
    categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00',
  }
  server.use(http.post('*/api/v1/recurring/post-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt: '2026-09-30 00:00:00' } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [{ ...wireRecurring, amount: '50.5' } as RecurringDto])
  queryClient.setQueryData(queryKeys.transactions, [])
  const { result } = renderHook(() => usePostRecurring(), { wrapper })
  result.current.mutate({ payload: { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, labelIds: [], date: '2026-08-31 00:00:00' } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect((queryClient.getQueryData(queryKeys.transactions) as unknown[]).length).toBe(1)
  expect(queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)![0].nextPaymentAt).toBe('2026-09-30 00:00:00')
})

it('useCreateRecurring from a transaction links the cached source to the new template', async () => {
  server.use(http.post('*/api/v1/recurring/create-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.transactions, [
    { id: 't-source', recurringId: null },
    { id: 't-other', recurringId: null },
  ])
  const { result } = renderHook(() => useCreateRecurring(), { wrapper })
  result.current.mutate({ payload: {
    type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5',
    categoryId: 'c1', payeeId: null, tagId: null, labelIds: [], description: 'rent',
    schedule: 'monthly', nextPaymentAt: '2026-08-31 00:00:00', endsAt: null, sourceTransactionId: 't-source',
  } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)![0].id).toBe('r1')
  // the backend linked the source in the same write; the cache mirrors it
  const txs = queryClient.getQueryData<{ id: string; recurringId: string | null }[]>(queryKeys.transactions)!
  expect(txs.find((tx) => tx.id === 't-source')?.recurringId).toBe('r1')
  expect(txs.find((tx) => tx.id === 't-other')?.recurringId).toBeNull()
})

it('useDeleteRecurring drops the template and severs cached transaction links', async () => {
  server.use(http.post('*/api/v1/recurring/delete-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: {} })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [wireRecurring as RecurringDto])
  // one posted from r1, one posted from another template, one plain
  queryClient.setQueryData(queryKeys.transactions, [
    { id: 't-from-r1', recurringId: 'r1' },
    { id: 't-from-other', recurringId: 'r2' },
    { id: 't-plain', recurringId: null },
  ])
  const { result } = renderHook(() => useDeleteRecurring(), { wrapper })
  result.current.mutate('r1')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))

  expect(queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)).toEqual([])
  // mirrors the backend's ON DELETE SET NULL — only r1's transactions lose the link
  const txs = queryClient.getQueryData<{ id: string; recurringId: string | null }[]>(queryKeys.transactions)!
  expect(txs.find((tx) => tx.id === 't-from-r1')?.recurringId).toBeNull()
  expect(txs.find((tx) => tx.id === 't-from-other')?.recurringId).toBe('r2')
  expect(txs.find((tx) => tx.id === 't-plain')?.recurringId).toBeNull()
})

function invalidatedKeys(spy: { mock: { calls: unknown[][] } }): string[] {
  return spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown[] }).queryKey))
}

const budgetKeys = [queryKeys.budget, queryKeys.budgetPlan, queryKeys.budgetTransactions, queryKeys.debts].map((k) => JSON.stringify(k))

it('skip recurring invalidates budget, plan and budget transactions', async () => {
  server.use(http.post('*/api/v1/recurring/skip-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurring, nextPaymentAt: '2026-09-30 00:00:00' } } })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useSkipRecurring(), { wrapper })
  result.current.mutate({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining(budgetKeys))
})

it('create, update, delete and post recurring invalidate the budget queries too', async () => {
  const wireTx = {
    id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense',
    accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null,
    categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00',
  }
  server.use(
    http.post('*/api/v1/recurring/create-recurring-transaction', () => HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })),
    http.post('*/api/v1/recurring/update-recurring-transaction', () => HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })),
    http.post('*/api/v1/recurring/delete-recurring-transaction', () => HttpResponse.json({ success: true, message: '', data: {} })),
    http.post('*/api/v1/recurring/post-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt: '2026-09-30 00:00:00' } })),
  )
  const form = {
    id: 'r1', type: 'expense' as const, accountId: 'a1', accountRecipientId: null, amount: '50.5',
    categoryId: 'c1', payeeId: null, tagId: null, labelIds: [], description: 'rent',
    schedule: 'monthly' as const, nextPaymentAt: '2026-08-31 00:00:00', endsAt: null,
  }
  const runs: [string, (qc: ReturnType<typeof makeWrapper>) => Promise<void>][] = [
    ['create', async ({ wrapper }) => {
      const { result } = renderHook(() => useCreateRecurring(), { wrapper })
      const { id: _id, ...created } = form
      result.current.mutate({ payload: created })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    }],
    ['update', async ({ wrapper }) => {
      const { result } = renderHook(() => useUpdateRecurring(), { wrapper })
      result.current.mutate({ payload: form })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    }],
    ['delete', async ({ wrapper }) => {
      const { result } = renderHook(() => useDeleteRecurring(), { wrapper })
      result.current.mutate('r1')
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    }],
    ['post', async ({ wrapper }) => {
      const { result } = renderHook(() => usePostRecurring(), { wrapper })
      result.current.mutate({ payload: { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, labelIds: [], date: '2026-08-31 00:00:00' } })
      await waitFor(() => expect(result.current.isSuccess).toBe(true))
    }],
  ]
  for (const [name, run] of runs) {
    const harness = makeWrapper()
    const spy = vi.spyOn(harness.queryClient, 'invalidateQueries')
    await run(harness)
    expect({ name, keys: invalidatedKeys(spy) }).toEqual({ name, keys: expect.arrayContaining(budgetKeys) })
  }
})

const done = { ...wireRecurring, id: 'r2', completedAt: '2026-09-01 00:00:00' }

it('useActiveRecurring hides completed templates, useRecurring keeps them', async () => {
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [wireRecurring, done] } })))
  const { wrapper } = makeWrapper()
  const active = renderHook(() => useActiveRecurring(), { wrapper })
  const all = renderHook(() => useRecurring(), { wrapper })
  await waitFor(() => expect(active.result.current.isSuccess).toBe(true))
  expect(active.result.current.data!.map((r) => r.id)).toEqual(['r1'])
  expect(all.result.current.data!.map((r) => r.id).sort()).toEqual(['r1', 'r2'])
})

it('useCompleteRecurring replaces the item with the returned completedAt and tracks', async () => {
  server.use(http.post('*/api/v1/recurring/complete-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurring, completedAt: '2026-09-01 00:00:00' } } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [wireRecurring as RecurringDto])
  const { result } = renderHook(() => useCompleteRecurring(), { wrapper })
  result.current.mutate('r1')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)![0].completedAt).toBe('2026-09-01 00:00:00')
  expect(trackEvent).toHaveBeenCalledWith('appRecurringComplete')
})

it('useUncompleteRecurring clears completedAt and tracks', async () => {
  server.use(http.post('*/api/v1/recurring/uncomplete-recurring-transaction', () =>
    HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [{ ...wireRecurring, completedAt: '2026-09-01 00:00:00' } as RecurringDto])
  const { result } = renderHook(() => useUncompleteRecurring(), { wrapper })
  result.current.mutate('r1')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)![0].completedAt).toBeNull()
  expect(trackEvent).toHaveBeenCalledWith('appRecurringUncomplete')
})

it('post and skip invalidate the recurring query', async () => {
  const wireTx = {
    id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense',
    accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null,
    categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00',
  }
  server.use(
    http.post('*/api/v1/recurring/skip-recurring-transaction', () => HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })),
    http.post('*/api/v1/recurring/post-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt: '2026-09-30 00:00:00' } })),
  )
  const recurringKey = JSON.stringify(queryKeys.recurring)
  {
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSkipRecurring(), { wrapper })
    result.current.mutate({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(invalidatedKeys(spy)).toContain(recurringKey)
  }
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => usePostRecurring(), { wrapper })
  result.current.mutate({ payload: { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, labelIds: [], date: '2026-08-31 00:00:00' } })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(invalidatedKeys(spy)).toContain(recurringKey)
})

describe('usePostRecurring with an end date', () => {
  const wireTx = {
    id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense',
    accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null,
    categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00',
  }
  const payload = { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, labelIds: [], date: '2026-08-31 00:00:00' } satisfies PostRecurringPayload

  async function postWithEnd(endsAt: string | undefined, nextPaymentAt: string) {
    server.use(http.post('*/api/v1/recurring/post-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt } })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData<RecurringDto[]>(queryKeys.recurring, [{ ...wireRecurring, endsAt } as RecurringDto])
    const { result } = renderHook(() => usePostRecurring(), { wrapper })
    result.current.mutate({ payload })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    return queryClient.getQueryData<RecurringDto[]>(queryKeys.recurring)![0]
  }

  it('marks the template completed when the schedule moves past the end', async () => {
    const cached = await postWithEnd('2026-08-31 00:00:00', '2026-09-30 00:00:00')
    expect(cached.nextPaymentAt).toBe('2026-09-30 00:00:00')
    expect(cached.completedAt).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
  })

  it('leaves a template cached without the field active', async () => {
    const cached = await postWithEnd(undefined, '2026-09-30 00:00:00')
    expect(cached.nextPaymentAt).toBe('2026-09-30 00:00:00')
    expect(cached.completedAt).toBeNull()
  })

  it('leaves it active while the next payment is on or before the end', async () => {
    const cached = await postWithEnd('2026-09-30 00:00:00', '2026-09-30 00:00:00')
    expect(cached.completedAt).toBeNull()
  })
})

it('useCompleteRecurring toasts a refusal and refetches the list', async () => {
  server.use(http.post('*/api/v1/recurring/complete-recurring-transaction', () =>
    HttpResponse.json({ success: false, message: 'Recurring transaction not found', code: 400, errors: {} }, { status: 400 })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useCompleteRecurring(), { wrapper })
  result.current.mutate('r1')
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(toast.error).toHaveBeenCalledWith('Recurring transaction not found')
  expect(invalidatedKeys(spy)).toContain(JSON.stringify(queryKeys.recurring))
})

describe('usePostRecurring refused', () => {
  const payload = { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, labelIds: [], date: '2026-08-31 00:00:00' } satisfies PostRecurringPayload

  beforeEach(() => {
    vi.mocked(toast.error).mockClear()
    server.use(http.post('*/api/v1/recurring/post-recurring-transaction', () =>
      HttpResponse.json({ success: false, message: 'This recurring transaction is completed', code: 400, errors: {} }, { status: 400 })))
  })

  it('toasts the refusal and refetches the list', async () => {
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => usePostRecurring(), { wrapper })
    result.current.mutate({ payload })
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(toast.error).toHaveBeenCalledWith('This recurring transaction is completed')
    expect(invalidatedKeys(spy)).toContain(JSON.stringify(queryKeys.recurring))
  })

  it('leaves the toast to a caller that shows the refusal itself', async () => {
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => usePostRecurring({ toastRefusals: false }), { wrapper })
    result.current.mutate({ payload })
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(toast.error).not.toHaveBeenCalled()
  })
})

it('useUncompleteRecurring toasts a refusal and refetches the list', async () => {
  vi.mocked(toast.error).mockClear()
  server.use(http.post('*/api/v1/recurring/uncomplete-recurring-transaction', () =>
    HttpResponse.json({ success: false, message: 'Recurring transaction not found', code: 400, errors: {} }, { status: 400 })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useUncompleteRecurring(), { wrapper })
  result.current.mutate('r1')
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(toast.error).toHaveBeenCalledWith('Recurring transaction not found')
  expect(invalidatedKeys(spy)).toContain(JSON.stringify(queryKeys.recurring))
})

describe('handled occurrences', () => {
  const payload = { recurringId: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 09:00:00' } satisfies PostRecurringPayload
  const moved = () => HttpResponse.json(
    { success: false, message: 'Form validation error', code: 400, errors: { expectedNextPaymentAt: ['This payment was already posted or skipped.'] } },
    { status: 400 },
  )
  const replayed = () => HttpResponse.json({ success: false, message: 'Этот запрос уже выполнен.', code: 409, errors: {}, resourceId: 't-earlier' }, { status: 409 })
  const handledKeys = [
    queryKeys.recurring, queryKeys.budget, queryKeys.budgetPlan, queryKeys.notifications, queryKeys.transactions, queryKeys.accounts,
    queryKeys.reportFlow, queryKeys.reportNetWorth, queryKeys.importSuggestions,
  ].map((k) => JSON.stringify(k))
  const ledgerKeys = [queryKeys.transactions, queryKeys.accounts].map((k) => JSON.stringify(k))

  beforeEach(() => vi.mocked(toast.error).mockClear())

  it.each([['occurrence_moved', moved], ['a replay', replayed]])('post: %s rejects raw, never toasts, refreshes like a success', async (_label, reply) => {
    server.use(http.post('*/api/v1/recurring/post-recurring-transaction', reply))
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => usePostRecurring(), { wrapper })
    await expect(result.current.mutateAsync({ payload })).rejects.toMatchObject({ response: { status: expect.any(Number) } })
    expect(toast.error).not.toHaveBeenCalled()
    expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining(handledKeys))
  })

  it('skip: a replay never toasts and refreshes like a skip success', async () => {
    server.use(http.post('*/api/v1/recurring/skip-recurring-transaction', replayed))
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSkipRecurring(), { wrapper })
    await expect(result.current.mutateAsync({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })).rejects.toBeTruthy()
    expect(toast.error).not.toHaveBeenCalled()
    expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining(handledKeys.filter((k) => !ledgerKeys.includes(k))))
    expect(invalidatedKeys(spy).filter((k) => ledgerKeys.includes(k))).toEqual([])
  })

  it('skip: an occurrence posted elsewhere never toasts and refreshes transactions and accounts too', async () => {
    server.use(http.post('*/api/v1/recurring/skip-recurring-transaction', moved))
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSkipRecurring(), { wrapper })
    await expect(result.current.mutateAsync({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })).rejects.toBeTruthy()
    expect(toast.error).not.toHaveBeenCalled()
    expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining(handledKeys))
  })

  it.each(['post', 'skip'] as const)('%s: a lost answer toasts the no-response message', async (kind) => {
    server.use(http.post(`*/api/v1/recurring/${kind}-recurring-transaction`, () => HttpResponse.error()))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => (kind === 'post' ? usePostRecurring({ toastRefusals: false }) : useSkipRecurring()), { wrapper })
    const variables = kind === 'post' ? { payload } : { payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } }
    await expect((result.current.mutateAsync as (v: unknown) => Promise<unknown>)(variables)).rejects.toBeTruthy()
    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(vi.mocked(toast.error).mock.calls[0][1]).toEqual({ id: 'no-response' })
  })

  it('skip success refreshes the template and upcoming money, not transactions or accounts', async () => {
    server.use(http.post('*/api/v1/recurring/skip-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurring, nextPaymentAt: '2026-09-30 00:00:00' } } })))
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSkipRecurring(), { wrapper })
    await result.current.mutateAsync({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })
    expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining([JSON.stringify(queryKeys.recurring), ...budgetKeys, JSON.stringify(queryKeys.notifications)]))
    expect(invalidatedKeys(spy).filter((k) => ledgerKeys.includes(k))).toEqual([])
  })

  it('post success refreshes transactions and accounts too', async () => {
    const wireTx = { id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00' }
    server.use(http.post('*/api/v1/recurring/post-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt: '2026-09-30 00:00:00' } })))
    const { queryClient, wrapper } = makeWrapper()
    const spy = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => usePostRecurring(), { wrapper })
    await result.current.mutateAsync({ payload })
    expect(invalidatedKeys(spy)).toEqual(expect.arrayContaining(ledgerKeys))
  })

  it('sends the given Idempotency-Key on post, skip and create', async () => {
    const keys: Record<string, string | null> = {}
    const wireTx = { id: 't1', author: { id: 'u1', name: 'U', avatar: 'face:fuchsia' }, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null, categoryId: 'c1', description: 'rent', payeeId: null, tagId: null, date: '2026-08-31 00:00:00' }
    server.use(
      http.post('*/api/v1/recurring/post-recurring-transaction', ({ request }) => {
        keys.post = request.headers.get('Idempotency-Key')
        return HttpResponse.json({ success: true, message: '', data: { item: wireTx, accounts: [], nextPaymentAt: '2026-09-30 00:00:00' } })
      }),
      http.post('*/api/v1/recurring/skip-recurring-transaction', ({ request }) => {
        keys.skip = request.headers.get('Idempotency-Key')
        return HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })
      }),
      http.post('*/api/v1/recurring/create-recurring-transaction', async ({ request }) => {
        keys.create = request.headers.get('Idempotency-Key')
        keys.createBodyHasId = String('id' in ((await request.json()) as object))
        return HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })
      }),
    )
    const { wrapper } = makeWrapper()
    const post = renderHook(() => usePostRecurring(), { wrapper })
    await post.result.current.mutateAsync({ payload, idempotencyKey: 'k-post' })
    const skip = renderHook(() => useSkipRecurring(), { wrapper })
    await skip.result.current.mutateAsync({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' }, idempotencyKey: 'k-skip' })
    const create = renderHook(() => useCreateRecurring(), { wrapper })
    const { id: _id, ownerUserId: _o, completedAt: _c, ...created } = wireRecurring
    await create.result.current.mutateAsync({ payload: { ...created, type: 'expense', schedule: 'monthly', labelIds: [] }, idempotencyKey: 'k-create' })
    expect(keys).toEqual({ post: 'k-post', skip: 'k-skip', create: 'k-create', createBodyHasId: 'false' })
  })
})

describe('closeWhenHandled', () => {
  const axiosError = (response?: { status: number; data: unknown }) => Object.assign(new Error('x'), { isAxiosError: true, response })

  it('closes on success, a replay, a stale occurrence, a lost answer and a server error', () => {
    const close = vi.fn()
    const handlers = closeWhenHandled(close)
    handlers.onSuccess()
    handlers.onError(axiosError({ status: 409, data: { success: false, message: '', code: 409, errors: {} } }))
    handlers.onError(axiosError({ status: 400, data: { success: false, message: '', code: 400, errors: { expectedNextPaymentAt: ['moved'] } } }))
    handlers.onError(axiosError())
    handlers.onError(axiosError({ status: 502, data: '' }))
    expect(close).toHaveBeenCalledTimes(5)
  })

  it('stays open on a refusal, including those answered before the handler runs', () => {
    const close = vi.fn()
    const handlers = closeWhenHandled(close)
    handlers.onError(axiosError({ status: 400, data: { success: false, message: 'completed', code: 400, errors: {} } }))
    for (const status of [401, 402, 429]) handlers.onError(axiosError({ status, data: { success: false, message: '', code: status, errors: {} } }))
    expect(close).not.toHaveBeenCalled()
  })
})

it.each(['create', 'skip'] as const)('%s success refreshes each budget key once', async (kind) => {
  server.use(http.post(`*/api/v1/recurring/${kind}-recurring-transaction`, () => HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })))
  const { queryClient, wrapper } = makeWrapper()
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  if (kind === 'create') {
    const { result } = renderHook(() => useCreateRecurring(), { wrapper })
    await result.current.mutateAsync({ payload: { type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', categoryId: 'c1', payeeId: null, tagId: null, labelIds: [], description: 'rent', schedule: 'monthly', nextPaymentAt: '2026-08-31 00:00:00', endsAt: null } })
  } else {
    const { result } = renderHook(() => useSkipRecurring(), { wrapper })
    await result.current.mutateAsync({ payload: { id: 'r1', expectedNextPaymentAt: '2026-08-31 00:00:00' } })
  }
  const keys = invalidatedKeys(spy)
  for (const key of [...budgetKeys, JSON.stringify(queryKeys.notifications)]) {
    expect({ key, count: keys.filter((k) => k === key).length }).toEqual({ key, count: 1 })
  }
})
