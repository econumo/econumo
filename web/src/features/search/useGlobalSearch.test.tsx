import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import {
  coreHandlers, fixtureAccounts, fixtureCategories, fixtureDeRecipe, fixtureLabels, fixtureOwner, fixturePayees, fixtureTags, fixtureUser, fixtureUsd,
  userWithRecipe,
} from '@/test/fixtures'
import { useGlobalSearch, type SearchScope } from './useGlobalSearch'

const ME = fixtureUser.id
const OTHER = 'u-other'
const ALL: SearchScope = { kind: 'all' }

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{children}</QueryClientProvider>
)

const stamp = { createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00' }

const categories = [
  { id: 'cat-fuel-old', ownerUserId: ME, name: 'Fuel old', position: 0, type: 'expense', icon: 'local_gas_station', isArchived: 1, ...stamp },
  { id: 'cat-other-fees', ownerUserId: OTHER, name: 'Fees', position: 1, type: 'expense', icon: 'receipt', isArchived: 0, ...stamp },
  ...fixtureCategories.filter((c) => c.id !== 'cat-archived'),
]
const payees = [
  { id: 'p-other', ownerUserId: OTHER, name: 'Grocer Other', position: 1, isArchived: 0, ...stamp },
  ...fixturePayees,
]
const tags = [{ id: 'tag-other', ownerUserId: OTHER, name: 'vacation other', icon: 'tag', position: 1, isArchived: 0, ...stamp }, ...fixtureTags]
const labels = [{ id: 'label-other', ownerUserId: OTHER, name: 'health other', icon: 'sell', position: 1, isArchived: 0, ...stamp }, ...fixtureLabels]

const sharedAccount = {
  id: 'a-shared', owner: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, folderId: 'f1', name: 'Partner wallet', position: 4,
  currency: fixtureUsd, balance: '1', type: 1, icon: 'wallet', sharedAccess: [],
}

const tx = (over: Record<string, unknown>) => ({
  author: fixtureOwner, type: 'expense', accountRecipientId: null, amountRecipient: null, categoryId: null,
  description: '', payeeId: null, tagId: null, labelIds: [], recurringId: null, isImported: 0, isAiAssigned: 0, ...over,
})

// t-bank is the oldest and carries every classification; t-coffee and t-salary
// are on the Cash account.
const transactions = [
  tx({ id: 't-bank', accountId: 'a2', amount: '30', categoryId: 'cat-food', payeeId: 'p1', tagId: 'tag1', labelIds: ['label1'], description: 'weekly shop', date: '2026-06-15 10:00:00' }),
  tx({ id: 't-coffee', accountId: 'a1', amount: '9.99', categoryId: 'cat-food', payeeId: 'p1', description: 'coffee beans', date: '2026-07-02 09:30:00' }),
  tx({ id: 't-salary', type: 'income', accountId: 'a1', amount: '500', categoryId: 'cat-salary', description: '', date: '2026-07-01 08:00:00' }),
  tx({ id: 't-hidden', accountId: 'a-hidden', amount: '5', labelIds: ['label1'], description: 'loose change', date: '2026-07-01 08:00:00' }),
]
const TOTAL_TX = transactions.length

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(
    ...coreHandlers({
      transactions,
      categories,
      payees,
      tags,
      labels,
      accounts: [...fixtureAccounts, sharedAccount],
    }),
  )
})

const txIds = (result: { current: ReturnType<typeof useGlobalSearch> }) =>
  result.current.transactions.flatMap((e) => (e.kind === 'transaction' ? [e.transaction.id] : []))

it('empty query: every transaction, no entity groups', async () => {
  const { result } = renderHook(() => useGlobalSearch('', ALL), { wrapper })
  await waitFor(() => expect(result.current.transactionCount).toBe(TOTAL_TX))
  expect(result.current.accounts).toEqual([])
  expect(result.current.categories).toEqual([])
  expect(result.current.payees).toEqual([])
  expect(result.current.tags).toEqual([])
  expect(result.current.labels).toEqual([])
})

describe('future transactions', () => {
  const future = tx({ id: 't-future', accountId: 'a1', amount: '70', categoryId: 'cat-food', description: 'concert tickets', date: '2099-01-01 10:00:00' })
  beforeEach(() => {
    server.use(...coreHandlers({ transactions: [...transactions, future], categories, payees, tags, labels, accounts: [...fixtureAccounts, sharedAccount] }))
  })

  it('the recent feed leaves them out', async () => {
    const { result } = renderHook(() => useGlobalSearch('', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBe(TOTAL_TX))
    expect(txIds(result)).not.toContain('t-future')
  })

  it('a query still finds them', async () => {
    const { result } = renderHook(() => useGlobalSearch('concert', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(['t-future'])
  })

  it('a drill-down still lists them', async () => {
    const scope: SearchScope = { kind: 'category', id: 'cat-food' }
    const { result } = renderHook(() => useGlobalSearch('', scope), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBe(3))
    expect(txIds(result)[0]).toBe('t-future')
  })
})

it('classifications are own-only and archived ones come last', async () => {
  const { result } = renderHook(() => useGlobalSearch('f', ALL), { wrapper })
  await waitFor(() => expect(result.current.categories.length).toBeGreaterThan(0))
  expect(result.current.categories.map((c) => c.id)).toEqual(['cat-food', 'cat-fuel-old'])
  expect(result.current.categories.every((c) => c.ownerUserId === ME)).toBe(true)
  const archivedIdx = result.current.categories.findIndex((c) => c.isArchived === 1)
  expect(result.current.categories.slice(archivedIdx).every((c) => c.isArchived === 1)).toBe(true)
})

it('payees, tags and labels exclude other users items', async () => {
  const payee = renderHook(() => useGlobalSearch('grocer', ALL), { wrapper })
  await waitFor(() => expect(payee.result.current.payees.length).toBeGreaterThan(0))
  expect(payee.result.current.payees.map((p) => p.id)).toEqual(['p1'])

  const tag = renderHook(() => useGlobalSearch('vacation', ALL), { wrapper })
  await waitFor(() => expect(tag.result.current.tags.length).toBeGreaterThan(0))
  expect(tag.result.current.tags.map((t) => t.id)).toEqual(['tag1'])

  const label = renderHook(() => useGlobalSearch('health', ALL), { wrapper })
  await waitFor(() => expect(label.result.current.labels.length).toBeGreaterThan(0))
  expect(label.result.current.labels.map((l) => l.id)).toEqual(['label1'])
})

it('accounts include hidden-folder and shared accounts', async () => {
  const hidden = renderHook(() => useGlobalSearch('mattress', ALL), { wrapper })
  await waitFor(() => expect(hidden.result.current.accounts.length).toBeGreaterThan(0))
  expect(hidden.result.current.accounts.map((a) => a.id)).toEqual(['a-hidden'])

  const shared = renderHook(() => useGlobalSearch('partner', ALL), { wrapper })
  await waitFor(() => expect(shared.result.current.accounts.length).toBeGreaterThan(0))
  expect(shared.result.current.accounts.map((a) => a.id)).toEqual(['a-shared'])
  expect(shared.result.current.accounts[0].owner.id).not.toBe(ME)
})

it('an account name finds its transactions', async () => {
  const { result } = renderHook(() => useGlobalSearch('bank', ALL), { wrapper })
  await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
  expect(txIds(result)).toEqual(['t-bank'])
  expect(result.current.accounts.map((a) => a.id)).toEqual(['a2'])
})

it('a skipped character still finds a transaction by description', async () => {
  const { result } = renderHook(() => useGlobalSearch('cofee', ALL), { wrapper })
  await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
  expect(txIds(result)).toEqual(['t-coffee'])
})

it.each([
  { kind: 'category', id: 'cat-food', expected: ['t-coffee', 't-bank'] },
  { kind: 'payee', id: 'p1', expected: ['t-coffee', 't-bank'] },
  { kind: 'tag', id: 'tag1', expected: ['t-bank'] },
  { kind: 'label', id: 'label1', expected: ['t-hidden', 't-bank'] },
] as const)('scope $kind narrows to that item', async ({ kind, id, expected }) => {
  const scope: SearchScope = { kind, id }
  const { result } = renderHook(() => useGlobalSearch('', scope), { wrapper })
  await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
  expect(txIds(result)).toEqual(expected)
  for (const entry of result.current.transactions) {
    if (entry.kind !== 'transaction') continue
    const t = entry.transaction
    if (kind === 'label') expect(t.labelIds).toContain(id)
    else expect(t[`${kind}Id`]).toBe(id)
  }
  expect(result.current.accounts).toEqual([])
  expect(result.current.categories).toEqual([])
  expect(result.current.payees).toEqual([])
  expect(result.current.tags).toEqual([])
  expect(result.current.labels).toEqual([])
})

it('orders transactions newest first and groups by day', async () => {
  const { result } = renderHook(() => useGlobalSearch('', ALL), { wrapper })
  await waitFor(() => expect(result.current.transactionCount).toBe(TOTAL_TX))
  const entries = result.current.transactions
  expect(entries[0]).toMatchObject({ kind: 'separator', day: '2026-07-02' })
  expect(entries[1]).toMatchObject({ kind: 'transaction', transaction: { id: 't-coffee' } })
  expect(entries.map((e) => (e.kind === 'separator' ? `sep:${e.day}` : e.transaction.id))).toEqual([
    'sep:2026-07-02', 't-coffee',
    'sep:2026-07-01', 't-hidden', 't-salary',
    'sep:2026-06-15', 't-bank',
  ])
})

describe('amounts', () => {
  // server-shaped amounts: no trailing zeros, no separators
  const amounts = [
    tx({ id: 't-small', accountId: 'a1', amount: '12.5', date: '2026-07-05 10:00:00' }),
    tx({ id: 't-big', accountId: 'a1', amount: '1250', date: '2026-07-04 10:00:00' }),
    tx({ id: 't-move', type: 'transfer', accountId: 'a1', accountRecipientId: 'a2', amount: '7', amountRecipient: '7', date: '2026-07-03 10:00:00' }),
    tx({ id: 't-in', type: 'income', accountId: 'a1', amount: '8', date: '2026-07-02 10:00:00' }),
  ]

  beforeEach(() => {
    server.use(...coreHandlers({ transactions: amounts, accounts: [...fixtureAccounts] }))
  })

  it.each([
    { query: '12.5', expected: ['t-small'] },
    { query: '12.50', expected: ['t-small'] },
    { query: '1,250.00', expected: ['t-big'] },
    { query: '1250.00', expected: ['t-big'] },
    // no skipped digits: 1250 is not 12.50
    { query: '1250', expected: ['t-big'] },
  ])('"$query" finds the amount as typed or as displayed', async ({ query, expected }) => {
    const { result } = renderHook(() => useGlobalSearch(query, ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(expected)
  })

  it('a transfer carries no sign: "+" finds income only', async () => {
    const { result } = renderHook(() => useGlobalSearch('+', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(['t-in'])
  })

  it('USD 7 is found as 7.00', async () => {
    const { result } = renderHook(() => useGlobalSearch('7.00', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(['t-move'])
  })

  it('an expense is found by its signed display', async () => {
    const { result } = renderHook(() => useGlobalSearch('\u221212.50', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(['t-small'])
  })
})

describe('amounts in a decimal-comma format', () => {
  const amounts = [
    tx({ id: 't-small', accountId: 'a1', amount: '12.5', date: '2026-07-05 10:00:00' }),
    tx({ id: 't-big', accountId: 'a1', amount: '1250', date: '2026-07-04 10:00:00' }),
    tx({ id: 't-move', type: 'transfer', accountId: 'a1', accountRecipientId: 'a3', amount: '30', amountRecipient: '27.6', date: '2026-07-03 10:00:00' }),
    tx({ id: 't-lost', type: 'transfer', accountId: 'a-gone', accountRecipientId: 'a2', amount: '44', amountRecipient: null, date: '2026-07-02 10:00:00' }),
  ]

  beforeEach(() => {
    server.use(...coreHandlers({ transactions: amounts, accounts: [...fixtureAccounts], user: userWithRecipe(fixtureDeRecipe) }))
  })

  it.each([
    { query: '12,50', expected: ['t-small'] },
    { query: '\u221212,50', expected: ['t-small'] },
    { query: '-12,50', expected: ['t-small'] },
    { query: '1.250,00', expected: ['t-big'] },
    { query: '1250,00', expected: ['t-big'] },
    // 12,50 must not read as 1250
    { query: '1250', expected: ['t-big'] },
    { query: '30,00', expected: ['t-move'] },
    { query: '27,60', expected: ['t-move'] },
    // the source account is unknown and the recipient side carries no amount: the wire value stays
    { query: '44', expected: ['t-lost'] },
  ])('"$query" finds the amount as displayed', async ({ query, expected }) => {
    const { result } = renderHook(() => useGlobalSearch(query, ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBeGreaterThan(0))
    expect(txIds(result)).toEqual(expected)
  })

  it('a change of number format re-keys the amounts', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
    const { result, rerender } = renderHook(({ query }) => useGlobalSearch(query, ALL), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
      initialProps: { query: '1.250,00' },
    })
    await waitFor(() => expect(txIds(result)).toEqual(['t-big']))
    rerender({ query: '1,250.00' })
    expect(txIds(result)).toEqual([])

    act(() => client.setQueryData(queryKeys.user, userWithRecipe(EN_US_RECIPE)))
    await waitFor(() => expect(txIds(result)).toEqual(['t-big']))
    rerender({ query: '1.250,00' })
    expect(txIds(result)).toEqual([])
  })
})

describe('recurring templates', () => {
  const template = (over: Record<string, unknown>) => ({
    ownerUserId: ME, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '15', categoryId: null, payeeId: null,
    tagId: null, labelIds: [], description: '', schedule: 'monthly', nextPaymentAt: '2026-08-01 00:00:00', ...over,
  })
  const recurring = [
    template({ id: 'r-gym', description: 'gym membership', categoryId: 'cat-food', nextPaymentAt: '2026-08-05 00:00:00' }),
    template({ id: 'r-rent', description: 'flat rent', amount: '900', nextPaymentAt: '2026-08-01 00:00:00' }),
  ]
  const ids = (result: { current: ReturnType<typeof useGlobalSearch> }) => result.current.recurring.map((tx) => tx.recurring?.id)

  beforeEach(() => {
    server.use(...coreHandlers({ transactions, recurring, categories, payees, tags, labels, accounts: [...fixtureAccounts, sharedAccount] }))
  })

  it('the recent feed lists none', async () => {
    const { result } = renderHook(() => useGlobalSearch('', ALL), { wrapper })
    await waitFor(() => expect(result.current.transactionCount).toBe(TOTAL_TX))
    expect(result.current.recurring).toEqual([])
  })

  it.each([
    { query: 'gym', expected: ['r-gym'] },
    { query: '900', expected: ['r-rent'] },
    { query: 'monthly', expected: ['r-rent', 'r-gym'] },
  ])('"$query" finds templates by description, amount or schedule, soonest first', async ({ query, expected }) => {
    const { result } = renderHook(() => useGlobalSearch(query, ALL), { wrapper })
    await waitFor(() => expect(result.current.recurring.length).toBeGreaterThan(0))
    expect(ids(result)).toEqual(expected)
  })

  it('a drill-down lists the templates of that item', async () => {
    const scope: SearchScope = { kind: 'category', id: 'cat-food' }
    const { result } = renderHook(() => useGlobalSearch('', scope), { wrapper })
    await waitFor(() => expect(result.current.recurring.length).toBeGreaterThan(0))
    expect(ids(result)).toEqual(['r-gym'])
  })
})
