import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { serveRecurringOccurrences } from '@/test/recurringOccurrences'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { formatDateTime } from '@/lib/datetime'
import { AccountPage } from '@/features/accounts/AccountPage'
import { InboxPage } from '@/features/inbox/InboxPage'
import { GlobalSearchDialog } from '@/features/search/GlobalSearchDialog'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), message: vi.fn() }) }))
vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => true }))

const day = 24 * 3600 * 1000
const atNoon = (offsetDays: number) => {
  const d = new Date(Date.now() + offsetDays * day)
  d.setHours(12, 0, 0, 0)
  return formatDateTime(d)
}

const due = (over: Record<string, unknown> = {}) => ({
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Streaming',
  schedule: 'monthly', nextPaymentAt: atNoon(-5), endsAt: null, completedAt: null, ...over,
})

function client(staleList?: unknown[]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // a view restored from the persisted cache: it does not refetch on mount
  if (staleList) queryClient.setQueryData(queryKeys.recurring, staleList)
  return queryClient
}

function renderAccount(queryClient = client()) {
  const router = createMemoryRouter([{ path: '/account/:id', element: <AccountPage /> }], { initialEntries: ['/account/a1'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

function renderInbox(queryClient = client()) {
  const router = createMemoryRouter([{ path: '/inbox', element: <InboxPage /> }], { initialEntries: ['/inbox'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

function renderSearch(queryClient = client()) {
  useUiStore.setState({ searchOpen: true })
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={['/']}>
        <GlobalSearchDialog />
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return queryClient
}

const user = () => userEvent.setup()

async function tapFromAccount(button: 'Post' | 'Skip') {
  const u = user()
  await u.click(await screen.findByTestId('tx-r1'))
  await u.click(await screen.findByRole('button', { name: button }))
}

async function tapFromInbox(button: 'Post' | 'Skip') {
  const u = user()
  await u.click(await screen.findByTestId('due-r1'))
  await u.click(await screen.findByRole('button', { name: button }))
}

async function tapFromSearch(button: 'Post' | 'Skip') {
  const u = user()
  await u.type(await screen.findByRole('combobox'), 'Streaming')
  await u.click(await screen.findByTestId('search-recurring-r1'))
  await u.click(await screen.findByRole('button', { name: button }))
}

function invalidatedKeys(queryClient: QueryClient) {
  const spy = vi.spyOn(queryClient, 'invalidateQueries')
  return () => spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown[] }).queryKey))
}

// what a handled tap refreshes: the feature caches and the app-wide after-write set
const handledKeys = [
  queryKeys.recurring, queryKeys.budget, queryKeys.notifications, queryKeys.transactions, queryKeys.accounts,
  queryKeys.reportFlow, queryKeys.reportNetWorth, queryKeys.importSuggestions,
].map((k) => JSON.stringify(k))
// a skip writes no transaction and moves no balance
const ledgerKeys = [queryKeys.transactions, queryKeys.accounts].map((k) => JSON.stringify(k))
const handledSkipKeys = handledKeys.filter((k) => !ledgerKeys.includes(k))

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers({ transactions: [] }),
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
  useUiStore.setState({ transactionModal: null, recurringModal: null, searchOpen: false })
  vi.mocked(toast.error).mockClear()
})

describe.each([
  ['an ongoing series', {}],
  ['the final payment', { endsAt: atNoon(-5) }],
])('quick Post of %s', (_label, over) => {
  it('a second tap from a stale Inbox posts nothing more and closes quietly', async () => {
    const occ = serveRecurringOccurrences([due(over)])
    renderAccount()
    await tapFromAccount('Post')
    await waitFor(() => expect(occ.transactions).toHaveLength(1))
    cleanup()

    const stale = renderInbox(client([due(over)]))
    const keys = invalidatedKeys(stale)
    await tapFromInbox('Post')
    await waitFor(() => expect(occ.requests).toHaveLength(2))
    const [first, second] = occ.requests
    expect(second.key).not.toBe(first.key)
    expect(second.expectedNextPaymentAt).toBe(first.expectedNextPaymentAt)
    expect(first.expectedNextPaymentAt).toBe(due().nextPaymentAt)
    expect('id' in first.body).toBe(false)
    expect(second.status).toBe(400)
    expect(occ.transactions).toHaveLength(1)
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Post' })).toBeNull())
    expect(toast.error).not.toHaveBeenCalled()
    expect(keys()).toEqual(expect.arrayContaining(handledKeys))
  })

  it('a stale Global Search preview posts nothing more and closes quietly', async () => {
    const occ = serveRecurringOccurrences([due(over)])
    renderAccount()
    await tapFromAccount('Post')
    await waitFor(() => expect(occ.transactions).toHaveLength(1))
    cleanup()

    const stale = renderSearch(client([due(over)]))
    const keys = invalidatedKeys(stale)
    await tapFromSearch('Post')
    await waitFor(() => expect(occ.requests).toHaveLength(2))
    expect(occ.requests[1].expectedNextPaymentAt).toBe(occ.requests[0].expectedNextPaymentAt)
    expect(occ.requests[1].status).toBe(400)
    expect(occ.transactions).toHaveLength(1)
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Post' })).toBeNull())
    expect(toast.error).not.toHaveBeenCalled()
    expect(keys()).toEqual(expect.arrayContaining(handledKeys))
  })
})

it.each([
  ['an ongoing series', {}],
  ['the final payment', { endsAt: atNoon(-5) }],
])('a stale Account preview of %s restored after a remount posts nothing more', async (_label, over) => {
  const occ = serveRecurringOccurrences([due(over)])
  renderInbox()
  await tapFromInbox('Post')
  await waitFor(() => expect(occ.transactions).toHaveLength(1))
  cleanup()

  renderAccount(client([due(over)]))
  await tapFromAccount('Post')
  await waitFor(() => expect(occ.requests).toHaveLength(2))
  expect(occ.requests[1].status).toBe(400)
  expect(occ.requests[1].expectedNextPaymentAt).toBe(occ.requests[0].expectedNextPaymentAt)
  expect(occ.transactions).toHaveLength(1)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Post' })).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
})

it('a replay answer to a quick Post is handled the same quiet way', async () => {
  const occ = serveRecurringOccurrences([due()])
  occ.replayNext()
  const queryClient = renderInbox()
  const keys = invalidatedKeys(queryClient)
  await tapFromInbox('Post')
  await waitFor(() => expect(occ.requests).toHaveLength(1))
  expect(occ.requests[0].status).toBe(409)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Post' })).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
  expect(keys()).toEqual(expect.arrayContaining(handledKeys))
})

it('a quick Skip from a stale Inbox skips nothing more, closes quietly and refreshes the ledger too', async () => {
  const occ = serveRecurringOccurrences([due()])
  renderAccount()
  await tapFromAccount('Skip')
  await waitFor(() => expect(occ.requests).toHaveLength(1))
  const advanced = occ.template('r1').nextPaymentAt
  cleanup()

  const stale = renderInbox(client([due()]))
  const keys = invalidatedKeys(stale)
  await tapFromInbox('Skip')
  await waitFor(() => expect(occ.requests).toHaveLength(2))
  const [first, second] = occ.requests
  expect(first.body).toEqual({ id: 'r1', expectedNextPaymentAt: due().nextPaymentAt })
  expect(second.key).not.toBe(first.key)
  expect(second.expectedNextPaymentAt).toBe(first.expectedNextPaymentAt)
  expect(second.status).toBe(400)
  expect(occ.template('r1').nextPaymentAt).toBe(advanced)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
  // the occurrence may have been POSTED elsewhere, which moved a balance
  expect(keys()).toEqual(expect.arrayContaining(handledKeys))
})

it('a stale Global Search Skip skips nothing more and closes quietly', async () => {
  const occ = serveRecurringOccurrences([due()])
  renderInbox()
  await tapFromInbox('Skip')
  await waitFor(() => expect(occ.requests).toHaveLength(1))
  cleanup()

  renderSearch(client([due()]))
  await tapFromSearch('Skip')
  await waitFor(() => expect(occ.requests).toHaveLength(2))
  expect(occ.requests[1].status).toBe(400)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
})

it('a replay answer to a quick Skip is handled the same quiet way', async () => {
  const occ = serveRecurringOccurrences([due()])
  occ.replayNext()
  const keys = invalidatedKeys(renderAccount())
  await tapFromAccount('Skip')
  await waitFor(() => expect(occ.requests).toHaveLength(1))
  expect(occ.requests[0].status).toBe(409)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
  // a replay of this skip is a skip: nothing moved a balance
  expect(keys()).toEqual(expect.arrayContaining(handledSkipKeys))
  expect(keys().filter((k) => ledgerKeys.includes(k))).toEqual([])
})

it('any other refusal of a quick Post is still shown', async () => {
  const occ = serveRecurringOccurrences([due({ completedAt: atNoon(-1) })])
  renderInbox(client([due()]))
  await tapFromInbox('Post')
  await waitFor(() => expect(occ.requests).toHaveLength(1))
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith('This recurring transaction is completed'))
})
