import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { coreHandlers, fixtureDeRecipe, fixtureLabels, fixtureOwner, fixtureTransactions, userWithRecipe } from '@/test/fixtures'
import { useAccountTransactions, transactionTitleInfo } from './useAccountTransactions'
import type { ViewTransaction } from './useAccountTransactions'

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{children}</QueryClientProvider>
)

function sharedWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

const t = (key: string, params?: Record<string, string>) => {
  if (key.endsWith('transfer_from')) return `Transfer from ${params?.account}`
  if (key.endsWith('transfer_to')) return `Transfer to ${params?.account}`
  if (key.endsWith('name_hidden')) return '[Hidden Account]'
  return key
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

// Restored unconditionally, even if a test fails mid-assertion, so a leftover
// fake-timer install can't bleed into later tests.
afterEach(() => {
  vi.useRealTimers()
})

it('filters by account (both legs), groups by day desc with labels', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  server.use(
    ...coreHandlers({
      transactions: [
        { id: 'tx-today', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '1', amountRecipient: '1', categoryId: 'cat-food', description: '', payeeId: null, tagId: null, date: '2026-07-02 09:00:00' },
        { id: 'tx-yesterday', author: fixtureOwner, type: 'income', accountId: 'a1', accountRecipientId: null, amount: '2', amountRecipient: '2', categoryId: 'cat-salary', description: '', payeeId: null, tagId: null, date: '2026-07-01 09:00:00' },
        { id: 'tx-incoming-transfer', author: fixtureOwner, type: 'transfer', accountId: 'a2', accountRecipientId: 'a1', amount: '3', amountRecipient: '3', categoryId: null, description: '', payeeId: null, tagId: null, date: '2026-06-20 09:00:00' },
        { id: 'tx-other-account', author: fixtureOwner, type: 'expense', accountId: 'a2', accountRecipientId: null, amount: '4', amountRecipient: '4', categoryId: 'cat-food', description: '', payeeId: null, tagId: null, date: '2026-07-02 10:00:00' },
      ],
    }),
  )
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.length).toBeGreaterThan(0))

  const kinds = result.current.map((e) => (e.kind === 'separator' ? `sep:${e.label}` : e.transaction.id))
  expect(kinds).toEqual(['sep:today', 'tx-today', 'sep:yesterday', 'tx-yesterday', 'sep:date', 'tx-incoming-transfer'])
})

it('orders a day by the page account\'s sort key, not by time', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  const base = { author: fixtureOwner, amountRecipient: '1', categoryId: null, description: '', payeeId: null, tagId: null }
  server.use(
    ...coreHandlers({
      transactions: [
        { ...base, id: 'morning', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '1', date: '2026-06-20 08:00:00', sortKey: 'a3', recipientSortKey: null },
        { ...base, id: 'evening', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '1', date: '2026-06-20 20:00:00', sortKey: 'a1', recipientSortKey: null },
        { ...base, id: 'incoming', type: 'transfer', accountId: 'a2', accountRecipientId: 'a1', amount: '1', date: '2026-06-20 23:00:00', sortKey: 'a9', recipientSortKey: 'a2' },
      ],
    }),
  )
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.length).toBeGreaterThan(0))
  expect(result.current.filter((e) => e.kind === 'transaction').map((e) => (e.kind === 'transaction' ? e.transaction.id : ''))).toEqual(['morning', 'incoming', 'evening'])
})

it('search matches category, payee, description and amount terms', async () => {
  server.use(...coreHandlers())
  const { result, rerender } = renderHook(({ search }) => useAccountTransactions('a1', search), {
    wrapper,
    initialProps: { search: '' },
  })
  await waitFor(() => expect(result.current.length).toBeGreaterThan(0))

  rerender({ search: 'coffee' })
  expect(result.current.filter((e) => e.kind === 'transaction').map((e) => (e.kind === 'transaction' ? e.transaction.id : ''))).toEqual(['t1'])

  rerender({ search: 'salary' })
  expect(result.current.filter((e) => e.kind === 'transaction').map((e) => (e.kind === 'transaction' ? e.transaction.id : ''))).toEqual(['t2'])

  rerender({ search: '9.99' })
  expect(result.current.filter((e) => e.kind === 'transaction')).toHaveLength(1)

  rerender({ search: 'nothing-matches' })
  expect(result.current).toHaveLength(0)
})

it('search reads amounts as the number format displays them, and that format re-keys the index', async () => {
  const transactions = [
    ...fixtureTransactions,
    { ...fixtureTransactions[0], id: 't3', amount: '1250', amountRecipient: '1250', description: 'rent', date: '2026-06-30 08:00:00' },
  ]
  server.use(...coreHandlers({ transactions, user: userWithRecipe(fixtureDeRecipe) }))
  const ids = (entries: ReturnType<typeof useAccountTransactions>) => entries.flatMap((e) => (e.kind === 'transaction' ? [e.transaction.id] : []))
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const { result, rerender } = renderHook(({ search }) => useAccountTransactions('a1', search), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    initialProps: { search: '9,99' },
  })
  await waitFor(() => expect(ids(result.current)).toEqual(['t1']))

  rerender({ search: '\u22129,99' })
  expect(ids(result.current)).toEqual(['t1'])

  rerender({ search: '1.250,00' })
  expect(ids(result.current)).toEqual(['t3'])

  rerender({ search: '999' })
  expect(ids(result.current)).toEqual([])

  rerender({ search: '1,250.00' })
  expect(ids(result.current)).toEqual([])

  act(() => client.setQueryData(queryKeys.user, userWithRecipe(EN_US_RECIPE)))
  rerender({ search: '1,250.00' })
  expect(ids(result.current)).toEqual(['t3'])
  rerender({ search: '1.250,00' })
  expect(ids(result.current)).toEqual([])
})

it('title logic: transfer direction, source priority and suppression source', () => {
  const base = { id: 't', author: fixtureOwner, amount: 1, amountRecipient: null, categoryId: null, description: '', payeeId: null, tagId: null, date: '2026-07-01 00:00:00', accountRecipientId: null, isInFuture: false }
  const acc = (id: string, name: string) => ({ id, name }) as ViewTransaction['account']

  const outgoing = { ...base, type: 'transfer', accountId: 'page', accountRecipientId: 'other', account: acc('page', 'Mine'), accountRecipient: acc('other', 'Theirs') } as unknown as ViewTransaction
  expect(transactionTitleInfo(outgoing, 'page', t)).toEqual({ text: 'Transfer to Theirs', source: 'transfer' })

  const incoming = { ...outgoing, accountId: 'other', accountRecipientId: 'page', account: acc('other', 'Theirs'), accountRecipient: acc('page', 'Mine') } as unknown as ViewTransaction
  expect(transactionTitleInfo(incoming, 'page', t)).toEqual({ text: 'Transfer from Theirs', source: 'transfer' })

  const hidden = { ...incoming, account: undefined } as unknown as ViewTransaction
  expect(transactionTitleInfo(hidden, 'page', t).text).toBe('Transfer from [Hidden Account]')

  const categorized = { ...base, type: 'expense', accountId: 'page', category: { name: 'Food' }, description: 'x', payee: { name: 'P' } } as unknown as ViewTransaction
  expect(transactionTitleInfo(categorized, 'page', t)).toEqual({ text: 'Food', source: 'category' })

  const descOnly = { ...base, type: 'expense', accountId: 'page', description: 'lunch' } as unknown as ViewTransaction
  expect(transactionTitleInfo(descOnly, 'page', t)).toEqual({ text: 'lunch', source: 'description' })
})

it('merges one virtual row per template at its next payment date', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  const rt = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: 42.5, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'rent',
    schedule: 'monthly', nextPaymentAt: '2026-07-05 00:00:00',
  }
  server.use(...coreHandlers({ recurring: [rt] }))
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r1')).toBe(true))

  const kinds = result.current.map((e) => (e.kind === 'separator' ? `sep:${e.day}` : e.transaction.id))
  // 2026-07-05 is newer than every real row (today = 07-02), so the virtual
  // row and its separator sort first
  expect(kinds[0]).toBe('sep:2026-07-05')
  expect(kinds[1]).toBe('r1')

  const virtualEntry = result.current.find((e) => e.kind === 'transaction' && e.transaction.id === 'r1')
  expect(virtualEntry?.kind === 'transaction' && virtualEntry.transaction.recurring).toEqual(rt)
})

it('virtual transfer rows appear only on the source account', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  const rt = {
    id: 'r2', ownerUserId: 'u1', type: 'transfer', accountId: 'a1', accountRecipientId: 'a2',
    amount: 20, categoryId: null, payeeId: null, tagId: null, description: '',
    schedule: 'monthly', nextPaymentAt: '2026-07-10 00:00:00',
  }
  const txOnA2 = {
    id: 'tx-a2', author: fixtureOwner, type: 'expense', accountId: 'a2', accountRecipientId: null,
    amount: '5', amountRecipient: '5', categoryId: 'cat-food', description: '', payeeId: null, tagId: null,
    date: '2026-07-02 08:00:00',
  }
  server.use(...coreHandlers({ recurring: [rt], transactions: [...fixtureTransactions, txOnA2] }))
  const shared = sharedWrapper()

  const { result: resultA1 } = renderHook(() => useAccountTransactions('a1', ''), { wrapper: shared })
  await waitFor(() => expect(resultA1.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r2')).toBe(true))

  const { result: resultA2 } = renderHook(() => useAccountTransactions('a2', ''), { wrapper: shared })
  await waitFor(() => expect(resultA2.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'tx-a2')).toBe(true))
  expect(resultA2.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r2')).toBe(false)
})

it('pins due and overdue templates to the head of today\'s group', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  const overdue = {
    id: 'r-overdue', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: 12, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'overdue rent',
    schedule: 'monthly', nextPaymentAt: '2026-06-15 00:00:00',
  }
  const dueToday = { ...overdue, id: 'r-today', description: 'due today', nextPaymentAt: '2026-07-02 00:00:00' }
  server.use(...coreHandlers({ recurring: [overdue, dueToday] }))
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r-overdue')).toBe(true))

  const kinds = result.current.map((e) => (e.kind === 'separator' ? `sep:${e.label}` : e.transaction.id))
  // both unposted rows lead today's group, ahead of today's real transaction
  expect(kinds).toEqual(['sep:today', 'r-today', 'r-overdue', 't1', 'sep:yesterday', 't2'])
})

it('keeps a pinned row\'s own date so posting still knows when it was due', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 6, 2, 12, 0, 0))
  const rt = {
    id: 'r-overdue', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: 12, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'overdue rent',
    schedule: 'monthly', nextPaymentAt: '2026-06-15 00:00:00',
  }
  server.use(...coreHandlers({ recurring: [rt] }))
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r-overdue')).toBe(true))

  const row = result.current.find((e) => e.kind === 'transaction' && e.transaction.id === 'r-overdue')
  expect(row?.kind === 'transaction' && row.transaction.date).toBe('2026-06-15 00:00:00')
})

it('opens today\'s group for a pinned row even when today has no transactions', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  // 07-03: every fixture transaction is now in the past
  vi.setSystemTime(new Date(2026, 6, 3, 12, 0, 0))
  const rt = {
    id: 'r-overdue', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: 12, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'overdue rent',
    schedule: 'monthly', nextPaymentAt: '2026-06-15 00:00:00',
  }
  server.use(...coreHandlers({ recurring: [rt] }))
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'r-overdue')).toBe(true))

  expect(result.current[0]).toEqual({ kind: 'separator', day: '2026-07-03', label: 'today' })
  expect(result.current[1]).toMatchObject({ kind: 'transaction' })
  expect(result.current[1].kind === 'transaction' && result.current[1].transaction.id).toBe('r-overdue')
})

it('moves to the new day at local midnight with the page left open', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date(2026, 2, 1, 23, 59, 0))
  const base = { author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '1', amountRecipient: '1', categoryId: null, description: '', payeeId: null, tagId: null }
  const rt = {
    id: 'r-due', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: 12, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'rent',
    schedule: 'monthly', nextPaymentAt: '2026-03-02 00:00:00',
  }
  server.use(
    ...coreHandlers({
      recurring: [rt],
      transactions: [
        { ...base, id: 'tx-2-march', date: '2026-03-02 09:00:00' },
        { ...base, id: 'tx-1-march', date: '2026-03-01 09:00:00' },
      ],
    }),
  )
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  const view = () => result.current.map((e) => (e.kind === 'separator' ? `${e.day}:${e.label}` : `${e.transaction.id}${e.transaction.isInFuture ? ':future' : ''}`))
  // both dated 2 March: the later time leads while neither has happened yet
  await waitFor(() => expect(view()).toEqual(['2026-03-02:date', 'tx-2-march:future', 'r-due:future', '2026-03-01:today', 'tx-1-march']))

  await act(async () => { await vi.advanceTimersByTimeAsync(120_000) })
  expect(view()).toEqual(['2026-03-02:today', 'r-due', 'tx-2-march', '2026-03-01:yesterday', 'tx-1-march'])
})

it('title logic: no category, no description, no tag, no payee falls back to Uncategorized', () => {
  const base = { id: 't', author: fixtureOwner, amount: 1, amountRecipient: null, categoryId: null, description: '', payeeId: null, tagId: null, date: '2026-07-01 00:00:00', accountRecipientId: null, isInFuture: false }
  const bare = { ...base, type: 'expense', accountId: 'page' } as unknown as ViewTransaction
  expect(transactionTitleInfo(bare, 'page', t)).toEqual({ text: 'common.uncategorized', source: 'none' })
})

it('title logic: no category but WITH a description still shows the description, not Uncategorized', () => {
  const base = { id: 't', author: fixtureOwner, amount: 1, amountRecipient: null, categoryId: null, payeeId: null, tagId: null, date: '2026-07-01 00:00:00', accountRecipientId: null, isInFuture: false }
  const descOnly = { ...base, type: 'expense', accountId: 'page', description: 'lunch' } as unknown as ViewTransaction
  expect(transactionTitleInfo(descOnly, 'page', t)).toEqual({ text: 'lunch', source: 'description' })
})

it('resolves labelIds to the owner\'s label rows, skipping ids that no longer exist', async () => {
  server.use(
    ...coreHandlers({
      // a SECOND label the transaction does not carry: proves the ids filter,
      // rather than the row simply echoing every label the owner has
      labels: [
        ...fixtureLabels,
        { id: 'label2', ownerUserId: 'u1', name: 'unrelated', icon: 'label', position: 1, isArchived: 0, createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00' },
      ],
      transactions: [
        {
          id: 'tx-labelled', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
          amount: '5', amountRecipient: '5', categoryId: 'cat-food', description: '', payeeId: null, tagId: null,
          labelIds: ['label1', 'label-gone'], date: '2026-07-02 09:00:00',
        },
      ],
    }),
  )
  const { result } = renderHook(() => useAccountTransactions('a1', ''), { wrapper })
  await waitFor(() => expect(result.current.length).toBeGreaterThan(0))

  const row = result.current.find((e) => e.kind === 'transaction')
  const labels = row?.kind === 'transaction' ? row.transaction.labels : undefined
  // the unresolvable id is dropped rather than rendered as a blank badge
  expect(labels?.map((l) => l.name)).toEqual(['health'])
  expect(labels?.[0].icon).toBe('sell')
})

// Hidden-folder accounts are synced like every other account, so their page
// filters the shared list instead of loading one of its own.
it('a hidden-folder account shows its rows from the shared list', async () => {
  const requested: (string | null)[] = []
  const hiddenTx = { id: 'tx-hidden', author: fixtureOwner, type: 'income', accountId: 'a-hidden', accountRecipientId: null, amount: '12.4', amountRecipient: '12.4', categoryId: null, description: 'Dividend payout', payeeId: null, tagId: null, date: '2026-07-01 10:00:00' }
  server.use(
    http.get('*/api/v1/transaction/get-transaction-list', ({ request }) => {
      requested.push(new URL(request.url).searchParams.get('accountId'))
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
    ...coreHandlers({ transactions: [...fixtureTransactions, hiddenTx] }),
  )
  const { result } = renderHook(() => useAccountTransactions('a-hidden', ''), { wrapper })
  await waitFor(() => expect(result.current.some((e) => e.kind === 'transaction' && e.transaction.id === 'tx-hidden')).toBe(true))
  expect(result.current.filter((e) => e.kind === 'transaction')).toHaveLength(1)
  expect(requested).toEqual([])
})
