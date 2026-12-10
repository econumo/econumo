import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureOwner, fixtureTransactions } from '@/test/fixtures'
import { ReportTransactionsDialog } from './ReportTransactionsDialog'
import type { AccountsDrill } from './ReportTransactionsDialog'
import type { DrillRow } from './reportRows'
import { setViewport } from './reportsTestUtils'

beforeEach(() => setViewport(false))

const partner = { id: 'u2', avatar: 'face:sky', name: 'Bob' }
const accounts = [
  ...fixtureAccounts,
  { ...fixtureAccounts[0], id: 'a-shared', name: 'Bob cash', owner: partner, sharedAccess: [{ user: fixtureOwner, role: 'user' }] },
]
const tx = (id: string, over: Record<string, unknown>) => ({ ...fixtureTransactions[0], id, ...over })
const transactions = [
  ...fixtureTransactions,
  tx('t-aug', { description: 'august groceries', date: '2026-08-10 10:00:00' }),
  tx('t-old', { description: 'last year groceries', date: '2025-07-10 10:00:00' }),
  tx('t-partner', { description: 'partner groceries', accountId: 'a-shared', author: partner, date: '2026-07-06 10:00:00' }),
  tx('t-in', { description: 'moved in', type: 'transfer', accountId: 'a-shared', accountRecipientId: 'a1', categoryId: null, payeeId: null, date: '2026-07-07 10:00:00' }),
]

function renderDialog(props: { labelIds?: string[]; row: AccountsDrill | DrillRow; from: string; to: string; expected?: { amount: string; currencyId: string } }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ReportTransactionsDialog {...props} onClose={() => {}} />
    </QueryClientProvider>,
  )
}

const cash: AccountsDrill = { id: 'a1', kind: 'account', name: 'Cash' }

it('an account: its own transactions in the range, a transfer into it included', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: cash, from: '2026-07-01', to: '2026-08-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.getByText('august groceries')).toBeInTheDocument()
  expect(screen.getByText('moved in')).toBeInTheDocument()
  expect(screen.queryByText('last year groceries')).toBeNull()
  expect(screen.queryByText('partner groceries')).toBeNull()
  expect(screen.getByRole('dialog', { name: /^Cash · Jul\s–\sAug 2026$/ })).toBeInTheDocument()
})

it('a set of accounts: every transaction touching one of them', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: { id: 'range', kind: 'accounts', name: 'Family', accountIds: ['a1', 'a-shared'] }, from: '2026-07-01', to: '2026-07-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.getByText('partner groceries')).toBeInTheDocument()
  expect(screen.queryByText('august groceries')).toBeNull()
})

// report rows (Spending): a category, payee or envelope over the range
const food: DrillRow = { id: 'cat-food', kind: 'category', name: 'Food', side: 'expense' }

it('my accounts: lists my own matching transactions in the range', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: food, from: '2026-07-01', to: '2026-08-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.getByText('august groceries')).toBeInTheDocument()
  expect(screen.queryByText('last year groceries')).toBeNull()
  expect(screen.queryByText('not food')).toBeNull()
  expect(screen.queryByText('partner groceries')).toBeNull()
  expect(screen.getByRole('dialog', { name: /^Food · Jul\s–\sAug 2026$/ })).toBeInTheDocument()
})

it('my accounts: excludes a transaction dated later in the active month', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 7, 5, 12))
  onTestFinished(() => { vi.useRealTimers() })
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: food, from: '2026-07-01', to: '2026-08-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.queryByText('august groceries')).toBeNull()
})

it('an account: a transaction dated after today is not listed, as the balance does not count it', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 7, 5, 12))
  onTestFinished(() => { vi.useRealTimers() })
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: cash, from: '2026-07-01', to: '2026-08-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.queryByText('august groceries')).toBeNull()
})

const deletedNote = /deleted accounts are counted in the report/

it('my accounts: no note while the listed transactions add up to the report figure', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: food, from: '2026-07-01', to: '2026-08-01', expected: { amount: '19.98', currencyId: 'cur-usd' } })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.queryByText(deletedNote)).toBeNull()
})

it('my accounts: a note when the report counts more than is listed (deleted accounts)', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: food, from: '2026-07-01', to: '2026-08-01', expected: { amount: '50', currencyId: 'cur-usd' } })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.getByText(deletedNote)).toBeInTheDocument()
})

it('my accounts: no note when listed rows are in another currency than the report', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: food, from: '2026-07-01', to: '2026-08-01', expected: { amount: '50', currencyId: 'cur-eur' } })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.queryByText(deletedNote)).toBeNull()
})

it('my accounts: a payee row matches by payee and side', async () => {
  server.use(...coreHandlers({ accounts, transactions }))
  renderDialog({ row: { id: 'p1', kind: 'payee', name: 'Grocer', side: 'expense' }, from: '2026-07-01', to: '2026-07-01' })
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  expect(screen.queryByText('august groceries')).toBeNull()
})

it('offline on a device that never downloaded the transactions, an account drill says so instead of an empty list', async () => {
  const { onlineManager } = await import('@tanstack/react-query')
  server.use(...coreHandlers({ accounts, transactions }))
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderDialog({ row: cash, from: '2026-07-01', to: '2026-08-01' })
  expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
  expect(screen.queryByText('List is empty')).toBeNull()
})

it('My accounts drills show a transaction matching either label once', async () => {
  server.use(...coreHandlers({ accounts, transactions: [
    tx('t-both', { description: 'both labels', labelIds: ['work', 'trip'] }),
    tx('t-trip', { description: 'trip only', labelIds: ['trip'] }),
    ...transactions,
  ] }))
  renderDialog({ labelIds: ['work', 'trip'], row: food, from: '2026-07-01', to: '2026-07-01' })
  expect(await screen.findAllByText('both labels')).toHaveLength(1)
  expect(screen.getByText('trip only')).toBeInTheDocument()
  expect(screen.queryByText('coffee beans')).toBeNull()
})

