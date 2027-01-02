import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, focusManager, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureOwner, fixtureTransactions, fixtureUser } from '@/test/fixtures'
import { useUiStore } from '@/app/uiStore'
import { formatShortInstantDay } from '@/lib/datetime'
import { AccountPage } from './AccountPage'
import { __resetPendingShownForTests } from './pendingBank'
import * as metrics from '@/lib/metrics'
import { TransactionDialog } from '@/features/transactions/TransactionDialog'

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('1023') ? compact : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function renderPage(entry: string | { pathname: string; state: unknown } = '/account/a1') {
  return renderPageWithRouter(entry).queryClient
}

function renderPageWithRouter(entry: string | { pathname: string; state: unknown }, transactions?: unknown[]) {
  if (transactions) server.use(...coreHandlers({ transactions }))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      {
        path: '/account/:id',
        element: (
          <>
            <AccountPage />
            <TransactionDialog />
          </>
        ),
      },
      { path: '/', element: <div>HOME</div> },
    ],
    { initialEntries: [entry] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { queryClient, router }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  useUiStore.setState({ transactionModal: null, accountModal: null, switchAccountPrompt: null })
})

it('renders the header balance and the grouped transaction rows', async () => {
  mockViewport(false)
  renderPage()
  expect(await screen.findByRole('heading', { name: 'Cash' })).toBeInTheDocument()
  expect(screen.getByTestId('account-balance')).toHaveTextContent('$100.50')
  expect(await within(screen.getByRole('banner')).findByRole('button', { name: 'Jump to month' })).toHaveTextContent('July 2026')
  // expense row: category title + separate description; the sign, and no symbol: the header names the currency once
  const expenseRow = await screen.findByTestId('tx-t1')
  expect(expenseRow).toHaveTextContent('Food')
  expect(expenseRow).toHaveTextContent('coffee beans')
  expect(screen.getByTestId('amount-col-t1').textContent).toBe('\u22129.99')
  // income row
  expect(screen.getByTestId('amount-col-t2').textContent).toBe('+500.00')
})

it('heads a day with what it spent and received, over the rows the search leaves', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  const base = { ...fixtureTransactions[0], accountId: 'a1', accountRecipientId: null, categoryId: 'cat-food', payeeId: null, tagId: null, date: '2026-07-02 09:30:00' }
  renderPageWithRouter('/account/a1', [
    { ...base, id: 'd1', type: 'expense', amount: '10.10', amountRecipient: '10.10', description: 'coffee' },
    { ...base, id: 'd2', type: 'expense', amount: '2.20', amountRecipient: '2.20', description: 'bread' },
    { ...base, id: 'd3', type: 'income', amount: '1500', amountRecipient: '1500', description: 'refund' },
    { ...base, id: 'd4', type: 'transfer', accountRecipientId: 'a2', categoryId: null, amount: '300', amountRecipient: '300', description: '' },
  ])
  await screen.findByTestId('tx-d1')
  const total = screen.getByTestId('day-total')
  expect(within(total).getByTitle('Income')).toHaveTextContent('Income +1,500.00')
  expect(within(total).getByTitle('Spent')).toHaveTextContent('Spent \u221212.30')
  expect(total.textContent).toBe('Spent \u221212.30Income +1,500.00')

  await user.type(screen.getByLabelText('Search'), 'coffee')
  expect(screen.getByTestId('day-total').textContent).toBe('Spent \u221210.10')
})

it('search narrows the list', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t1')
  await user.type(screen.getByLabelText('Search'), 'salary')
  expect(screen.queryByTestId('tx-t1')).not.toBeInTheDocument()
  expect(screen.getByTestId('tx-t2')).toBeInTheDocument()
})

it('jumps to older account history and resets the timeline to matching months when searching', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  const recent = Array.from({ length: 220 }, (_, index) => ({
    id: `recent-${index}`, author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '1', amountRecipient: '1', categoryId: 'cat-food', description: 'coffee',
    payeeId: null, tagId: null, date: '2026-07-02 09:30:00',
  }))
  server.use(...coreHandlers({ transactions: [
    ...recent,
    { ...recent[0], id: 'old', date: '2020-05-15 12:00:00', description: 'old groceries' },
  ] }))
  renderPage()
  await screen.findByTestId('tx-recent-0')
  expect(screen.queryByTestId('tx-old')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Jump to month' }))
  await user.selectOptions(screen.getByRole('combobox', { name: 'Year' }), '2020')
  await user.click(screen.getByRole('button', { name: 'May 2020' }))
  expect(screen.getByTestId('tx-old')).toBeInTheDocument()
  expect(screen.queryByTestId('tx-recent-0')).not.toBeInTheDocument()

  await user.type(screen.getByRole('textbox', { name: 'Search' }), 'groceries')
  expect(screen.getByTestId('tx-old')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Jump to month' })).toHaveTextContent('May 2020')
  await user.clear(screen.getByRole('textbox', { name: 'Search' }))
  expect(screen.getByTestId('tx-recent-0')).toBeInTheDocument()
  expect(screen.queryByTestId('tx-old')).not.toBeInTheDocument()
  expect(screen.getByRole('slider')).toHaveAttribute('aria-valuetext', 'July 2026')
  // 220 rows re-filtered on every keystroke run close to the 5 s default on a busy machine
}, 15_000)

it('delete flow: confirm dialog fires the API and applies the returned accounts', async () => {
  mockViewport(false)
  let deleted: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/delete-transaction', async ({ request }) => {
      deleted = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true,
        message: '',
        data: {
          item: { id: 't1', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: '', payeeId: null, tagId: null, date: '2026-07-02 09:30:00' },
          accounts: [{ ...fixtureAccounts[0], balance: '110.49' }],
        },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t1')
  await user.click(screen.getByRole('button', { name: 'actions t1' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  expect(await screen.findByText('Are you sure you want to delete this transaction?')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(deleted).toEqual({ id: 't1' }))
  await waitFor(() => expect(screen.queryByTestId('tx-t1')).not.toBeInTheDocument())
  await waitFor(() => expect(screen.getByTestId('account-balance')).toHaveTextContent('$110.49'))
})

it('edit opens the transaction dialog prefilled', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t1')
  await user.click(screen.getByRole('button', { name: 'actions t1' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  expect(await screen.findByRole('heading', { name: 'Edit transaction' })).toBeInTheDocument()
  expect(screen.getByLabelText('Amount')).toHaveValue('9.99')
})

it('windows long lists: first chunk renders, scroll sentinel loads more', async () => {
  mockViewport(false)
  const ioCallbacks: IntersectionObserverCallback[] = []
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: IntersectionObserverCallback) {
        ioCallbacks.push(cb)
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  const many = Array.from({ length: 250 }, (_, i) => ({
    id: `bulk-${i}`, author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '1', amountRecipient: '1', categoryId: 'cat-food', description: `bulk ${i}`,
    payeeId: null, tagId: null, date: '2026-07-02 09:30:00',
  }))
  server.use(...coreHandlers({ transactions: many }))
  renderPage()
  await screen.findByTestId('tx-bulk-0')
  const rendered = () => document.querySelectorAll('[data-testid^="tx-"]').length
  expect(rendered()).toBeLessThanOrEqual(100)
  const before = rendered()
  act(() => {
    for (const cb of ioCallbacks) {
      cb([{ isIntersecting: true }] as IntersectionObserverEntry[], {} as IntersectionObserver)
    }
  })
  await waitFor(() => expect(rendered()).toBeGreaterThan(before))
  vi.unstubAllGlobals()
})

it('desktop: clicking anywhere on the row opens the transaction preview', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByTestId('tx-t1'))
  const dialog = await screen.findByRole('dialog', { name: 'Transaction details' })
  expect(within(dialog).getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
})

it('desktop: the kebab menu still offers edit/delete without opening the preview', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t1')
  await user.click(screen.getByRole('button', { name: 'actions t1' }))
  expect(await screen.findByRole('menuitem', { name: 'Edit' })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: 'Delete' })).toBeInTheDocument()
  expect(screen.queryByRole('dialog', { name: 'Transaction details' })).not.toBeInTheDocument()
})

it('shared account: rows overlay the author avatar on the category icon', async () => {
  mockViewport(false)
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  server.use(
    ...coreHandlers({
      accounts: [{ ...fixtureAccounts[0], sharedAccess: [{ user: partner, role: 'user' }] }],
    }),
  )
  renderPage()
  const row = await screen.findByTestId('tx-t1')
  const avatar = within(row).getByTestId('user-avatar')
  expect(avatar).toHaveAttribute('data-avatar', fixtureOwner.avatar)
  // the avatar is decorative; the wrapping tooltip still names the author
  expect(avatar.parentElement).toHaveAttribute('title', 'Ada')
  // the header avatar cluster also names each member (Partner appears only there)
  expect(screen.getByTitle('Partner')).toBeInTheDocument()
})

it('private account: rows show no author avatar', async () => {
  mockViewport(false)
  renderPage()
  const row = await screen.findByTestId('tx-t1')
  expect(within(row).queryByTestId('user-avatar')).not.toBeInTheDocument()
})

it('compact viewport: add-transaction lives in the footer, header keeps only settings', async () => {
  mockViewport(true)
  renderPage()
  await screen.findByTestId('tx-t1')
  const header = screen.getByRole('banner')
  expect(within(header).getByRole('button', { name: 'Jump to month' })).toHaveTextContent('July 2026')
  expect(within(header).queryByRole('button', { name: 'Add transaction' })).not.toBeInTheDocument()
  expect(within(header).getByRole('button', { name: 'Configure' })).toBeInTheDocument()
  const footer = screen.getByRole('contentinfo')
  expect(within(footer).getByRole('button', { name: 'Add transaction' })).toBeInTheDocument()
})

it('preview labels the payee by money direction (expense pays TO a recipient)', async () => {
  mockViewport(true)
  server.use(
    ...coreHandlers({
      transactions: [{
        id: 't-payee', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
        amount: '5', amountRecipient: '5', categoryId: 'cat-food', description: '', payeeId: 'p1', tagId: null,
        date: '2026-07-02 09:30:00',
      }],
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByTestId('tx-t-payee'))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('Recipient')).toBeInTheDocument()
  expect(within(dialog).getByText('Grocer')).toBeInTheDocument()
  expect(within(dialog).queryByText('Payee')).not.toBeInTheDocument()
})

it('compact + shared account: preview hero overlays the author avatar', async () => {
  mockViewport(true)
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  server.use(
    ...coreHandlers({
      accounts: [{ ...fixtureAccounts[0], sharedAccess: [{ user: partner, role: 'user' }] }],
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByTestId('tx-t1'))
  const dialog = await screen.findByRole('dialog')
  // the hero avatar (named by its tooltip) replaces a separate author row
  const avatar = within(dialog).getByTestId('user-avatar')
  expect(avatar).toHaveAttribute('data-avatar', fixtureOwner.avatar)
  expect(avatar.parentElement).toHaveAttribute('title', 'Ada')
  expect(within(dialog).queryByText('Author')).not.toBeInTheDocument()
})

it('keeps the add-transaction actions while the user is read-only (backend guards writes)', async () => {
  mockViewport(false)
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' } }))
  renderPage()
  expect(await screen.findByText('Cash')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Add transaction' })).toBeInTheDocument()
})

it('posted transaction preview: one tap on the recurring row opens the template editor', async () => {
  mockViewport(true)
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'coffee sub',
    schedule: 'monthly', nextPaymentAt: '2099-01-01 00:00:00',
  }
  const posted = {
    id: 't-posted', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'coffee sub',
    payeeId: null, tagId: null, date: '2026-07-03 09:00:00', recurringId: 'r1',
  }
  server.use(...coreHandlers({ recurring: [template], transactions: [posted] }))
  useUiStore.setState({ recurringModal: null })
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('tx-t-posted'))
  const dialog = await screen.findByRole('dialog', { name: 'Transaction details' })
  await user.click(within(dialog).getByRole('button', { name: /Recurring transaction/i }))
  // straight to the editor: the template PREVIEW shares this dialog's body, so
  // hopping through it read as the preview merely refreshing
  await waitFor(() => expect(useUiStore.getState().recurringModal?.recurring?.id).toBe('r1'))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Transaction details' })).not.toBeInTheDocument())
})

it('a completed template adds no not-posted row', async () => {
  mockViewport(false)
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'gym',
    schedule: 'monthly', nextPaymentAt: '2026-01-01 00:00:00', endsAt: null, completedAt: '2026-02-01 09:00:00',
  }
  const past = {
    id: 't-past', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'settled',
    payeeId: null, tagId: null, date: '2026-01-05 09:00:00', recurringId: null,
  }
  server.use(...coreHandlers({ recurring: [template], transactions: [past] }))
  renderPage()
  await screen.findByTestId('tx-t-past')
  expect(screen.queryByTestId('tx-r1')).toBeNull()
})

it('a transaction posted by a completed template reads "Ended" and still opens the series', async () => {
  mockViewport(true)
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'coffee sub',
    schedule: 'monthly', nextPaymentAt: '2026-08-03 00:00:00', endsAt: null, completedAt: '2026-07-20 09:00:00',
  }
  const posted = {
    id: 't-posted', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'coffee sub',
    payeeId: null, tagId: null, date: '2026-07-03 09:00:00', recurringId: 'r1',
  }
  server.use(...coreHandlers({ recurring: [template], transactions: [posted] }))
  useUiStore.setState({ recurringModal: null })
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('tx-t-posted'))
  const dialog = await screen.findByRole('dialog', { name: 'Transaction details' })
  const row = within(dialog).getByRole('button', { name: /Recurring transaction/i })
  expect(row).toHaveTextContent(`Monthly · Ended ${formatShortInstantDay('2026-07-20 09:00:00', 'en')}`)
  await user.click(row)
  await waitFor(() => expect(useUiStore.getState().recurringModal?.recurring?.id).toBe('r1'))
})

it('places the today anchor between the future block and the past', async () => {
  mockViewport(false)
  const day = 24 * 3600 * 1000
  const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} 12:00:00`
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'upcoming',
    schedule: 'monthly', nextPaymentAt: stamp(new Date(Date.now() + 5 * day)),
  }
  const past = {
    id: 't-past', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'settled',
    payeeId: null, tagId: null, date: stamp(new Date(Date.now() - 5 * day)), recurringId: null,
  }
  server.use(...coreHandlers({ recurring: [template], transactions: [past] }))
  renderPage()
  await screen.findByTestId('tx-r1')

  // the marker the initial scroll lands on sits between the future block and
  // everything at-or-before today, so the future starts above the fold
  const order = Array.from(document.querySelectorAll('[data-testid^="tx-"], [data-testid="future-anchor"]')).map(
    (el) => el.getAttribute('data-testid'),
  )
  expect(order).toEqual(['tx-r1', 'future-anchor', 'tx-t-past'])
})

it('posts a due template straight from the preview, without the transaction form', async () => {
  mockViewport(true)
  const day = 24 * 3600 * 1000
  const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} 12:00:00`
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'sub',
    schedule: 'monthly', nextPaymentAt: stamp(new Date(Date.now() - 5 * day)),
  }
  let posted: Record<string, unknown> | null = null
  server.use(
    ...coreHandlers({ recurring: [template], transactions: [] }),
    http.post('*/api/v1/recurring/post-recurring-transaction', async ({ request }) => {
      posted = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: {
          item: {
            id: 't-new', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
            amount: '9.99', amountRecipient: null, categoryId: 'cat-food', description: 'sub',
            payeeId: null, tagId: null, date: template.nextPaymentAt, recurringId: 'r1',
          },
          accounts: fixtureAccounts,
          nextPaymentAt: stamp(new Date(Date.now() + 25 * day)),
        },
      })
    }),
  )
  renderPage()
  const user = userEvent.setup()
  await user.click(await screen.findByTestId('tx-r1'))
  await user.click(await screen.findByRole('button', { name: 'Post' }))

  await waitFor(() => expect(posted).not.toBeNull())
  expect(posted).toMatchObject({ recurringId: 'r1', amount: '9.99', accountId: 'a1' })
  // catching up on a missed schedule moves the money TODAY, so the posted row
  // is dated now rather than at the date it was originally due
  expect(posted!.date).not.toBe(template.nextPaymentAt)
  // local, not UTC: the payload is built with the browser's local clock
  const now = new Date()
  const localToday = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`
  expect(posted!.date).toMatch(new RegExp(`^${localToday} `))
  // the prefilled form is what this flow replaced: posting must not open it
  expect(useUiStore.getState().transactionModal).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('posting a future template renders the next occurrence as a new row, not the tapped one moved', async () => {
  mockViewport(true)
  const day = 24 * 3600 * 1000
  const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} 12:00:00`
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'sub',
    schedule: 'monthly', nextPaymentAt: stamp(new Date(Date.now() + 5 * day)),
  }
  // the list answers as the server would after the post: the refetch that
  // follows must not bring the old date back
  let list = [template]
  server.use(
    ...coreHandlers({ recurring: [template], transactions: [] }),
    http.post('*/api/v1/recurring/post-recurring-transaction', () => {
      list = [{ ...template, nextPaymentAt: stamp(new Date(Date.now() + 35 * day)) }]
      return HttpResponse.json({
        success: true, message: '',
        data: {
          item: {
            id: 't-new', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
            amount: '9.99', amountRecipient: null, categoryId: 'cat-food', description: 'sub',
            payeeId: null, tagId: null, date: stamp(new Date()), recurringId: 'r1',
          },
          accounts: fixtureAccounts,
          nextPaymentAt: stamp(new Date(Date.now() + 35 * day)),
        },
      })
    }),
  )
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => HttpResponse.json({ success: true, message: '', data: { items: list } })))
  renderPage()
  const user = userEvent.setup()
  const tapped = await screen.findByTestId('tx-r1')
  await user.click(tapped)
  await user.click(await screen.findByRole('button', { name: 'Post' }))
  await screen.findByTestId('tx-t-new')

  // Reusing the tapped node for the next occurrence would carry it to the top
  // of the future block, and browser scroll anchoring would follow it there.
  expect(tapped.isConnected).toBe(false)
  expect(screen.getByTestId('tx-r1')).not.toBe(tapped)
})

it('a post refused because the series ended elsewhere closes the preview once the list refetches', async () => {
  mockViewport(true)
  const day = 24 * 3600 * 1000
  const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} 12:00:00`
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'sub',
    schedule: 'monthly', nextPaymentAt: stamp(new Date(Date.now() + 5 * day)), endsAt: null, completedAt: null as string | null,
  }
  let list = [template]
  server.use(
    ...coreHandlers({ recurring: [template], transactions: [] }),
    http.post('*/api/v1/recurring/post-recurring-transaction', () => {
      list = [{ ...template, completedAt: stamp(new Date()) }]
      return HttpResponse.json({ success: false, message: 'This recurring transaction has ended.', code: 400, errors: {} }, { status: 400 })
    }),
  )
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => HttpResponse.json({ success: true, message: '', data: { items: list } })))
  renderPage()
  const user = userEvent.setup()
  await user.click(await screen.findByTestId('tx-r1'))
  await user.click(await screen.findByRole('button', { name: 'Post' }))
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Post' })).toBeNull())
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('colours the Not posted label red only when the template is due', async () => {
  mockViewport(false)
  const day = 24 * 3600 * 1000
  const stamp = (d: Date) => `${d.toISOString().slice(0, 10)} 12:00:00`
  const template = (over: Record<string, unknown>) => ({
    ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'sub',
    schedule: 'monthly', ...over,
  })
  server.use(
    ...coreHandlers({
      transactions: [],
      recurring: [
        template({ id: 'r-due', nextPaymentAt: stamp(new Date(Date.now() - 5 * day)) }),
        template({ id: 'r-ahead', nextPaymentAt: stamp(new Date(Date.now() + 5 * day)) }),
      ],
    }),
  )
  renderPage()

  // innermost span carrying the text: the wrapper span shares its textContent
  const label = (id: string) =>
    Array.from((screen.getByTestId(id) as HTMLElement).querySelectorAll('span'))
      .filter((el) => el.textContent === 'Not posted')
      .pop()
  await screen.findByTestId('tx-r-due')
  expect(label('tx-r-due')?.className).toContain('text-destructive')
  expect(label('tx-r-ahead')?.className ?? '').not.toContain('text-destructive')
})

it('renders no anchor when nothing is scheduled ahead', async () => {
  mockViewport(false)
  const day = 24 * 3600 * 1000
  const past = {
    id: 't-past', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'settled',
    payeeId: null, tagId: null, date: `${new Date(Date.now() - 5 * day).toISOString().slice(0, 10)} 12:00:00`, recurringId: null,
  }
  server.use(...coreHandlers({ recurring: [], transactions: [past] }))
  renderPage()
  await screen.findByTestId('tx-t-past')
  expect(screen.queryByTestId('future-anchor')).toBeNull()
})

it('recurring rows carry the interval beside the title; plain rows do not', async () => {
  mockViewport(false)
  const template = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'coffee sub',
    schedule: 'weekly', nextPaymentAt: '2099-01-01 00:00:00',
  }
  const posted = {
    id: 't-posted', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: 'coffee sub',
    payeeId: null, tagId: null, date: '2026-07-03 09:00:00', recurringId: 'r1',
  }
  server.use(...coreHandlers({ recurring: [template], transactions: [posted] }))
  renderPage()

  // the posted transaction resolves its template's schedule...
  expect(await screen.findByTestId('tx-t-posted')).toHaveTextContent('Weekly')
  // ...and the template's own virtual row carries it directly
  expect(screen.getByTestId('tx-r1')).toHaveTextContent('Weekly')
  // only the unposted virtual row is marked; the posted one is settled money
  expect(screen.getByTestId('tx-r1')).toHaveTextContent('Not posted')
  expect(screen.getByTestId('tx-t-posted')).not.toHaveTextContent('Not posted')
})

it('a plain transaction row shows no interval note', async () => {
  mockViewport(false)
  renderPage()
  const row = await screen.findByTestId('tx-t1')
  expect(row).not.toHaveTextContent('Monthly')
  expect(row).not.toHaveTextContent('Weekly')
})

it('compact viewport: row click opens the preview dialog with details', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t1')
  await user.click(screen.getByTestId('tx-t1'))
  // header is visually hidden; the title still names the dialog for a11y
  const dialog = await screen.findByRole('dialog', { name: 'Transaction details' })
  expect(within(dialog).getByText('Expense')).toBeInTheDocument()
  expect(within(dialog).getByText('coffee beans')).toBeInTheDocument()
  expect(within(dialog).getByText('2026-07-02 09:30:00')).toBeInTheDocument()
  // hero: category name with its icon and the signed amount
  expect(within(dialog).getByText('Food')).toBeInTheDocument()
  expect(within(dialog).getByText('restaurant')).toBeInTheDocument()
  expect(within(dialog).getByText('\u2212$9.99')).toBeInTheDocument()
  // private account: no author avatar anywhere in the preview
  expect(within(dialog).queryByTestId('user-avatar')).not.toBeInTheDocument()
  // footer is one row: delete icon, wide Edit, collapse icon (no full Cancel button)
  expect(within(dialog).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
})

// Issue #261: rows written before the server required a transfer recipient
// hold a NULL accountRecipientId. They are broken, not hidden — the user must
// still be able to delete them.
it('a transfer with no recipient account still offers delete', async () => {
  mockViewport(false)
  server.use(...coreHandlers({
    transactions: [{
      id: 't-broken', author: fixtureOwner, type: 'transfer', accountId: 'a1', accountRecipientId: null,
      amount: '300', amountRecipient: '300', categoryId: null, description: '', payeeId: null, tagId: null,
      labelIds: [], date: '2026-07-02 09:30:00',
    }],
  }))
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('tx-t-broken')
  await user.click(screen.getByRole('button', { name: 'actions t-broken' }))
  expect(await screen.findByRole('menuitem', { name: 'Delete' })).toBeInTheDocument()
})

const hiddenTransfer = {
  id: 't-hidden', author: fixtureOwner, type: 'transfer', accountId: 'a-not-visible', accountRecipientId: 'a1',
  amount: '500', amountRecipient: '500', categoryId: null, description: '', payeeId: null, tagId: null,
  labelIds: [], date: '2026-07-02 09:30:00',
}

it('desktop: a transfer from a hidden account has no kebab but keeps its column, so amounts stay aligned', async () => {
  mockViewport(false)
  server.use(...coreHandlers({ transactions: [hiddenTransfer, ...fixtureTransactions] }))
  renderPage()
  await screen.findByTestId('tx-t-hidden')
  expect(screen.queryByRole('button', { name: 'actions t-hidden' })).not.toBeInTheDocument()
  const placeholder = screen.getByTestId('actions-placeholder-t-hidden')
  expect(placeholder).toHaveAttribute('aria-hidden', 'true')
  const kebab = screen.getByRole('button', { name: 'actions t1' })
  for (const cls of ['size-8', 'mt-0.5', 'shrink-0']) {
    expect(placeholder.className.split(' ')).toContain(cls)
  }
  expect(kebab.className).toMatch(/\bsize-8\b/)
  expect(screen.queryByTestId('actions-placeholder-t1')).not.toBeInTheDocument()
})

it('compact: rows reserve no actions column', async () => {
  mockViewport(true)
  server.use(...coreHandlers({ transactions: [hiddenTransfer, ...fixtureTransactions] }))
  renderPage()
  await screen.findByTestId('tx-t-hidden')
  await screen.findByTestId('tx-t1')
  expect(document.querySelector('[data-testid^="actions-placeholder-"]')).toBeNull()
  expect(screen.queryByRole('button', { name: 'actions t1' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'actions t-hidden' })).not.toBeInTheDocument()
})

describe('drag to reorder', () => {
  const handles = () => screen.queryAllByRole('button', { name: 'Drag to reorder' })

  it('desktop: every transaction row has a drag handle', async () => {
    mockViewport(false)
    renderPage()
    await screen.findByTestId('tx-t1')
    expect(handles().length).toBe(document.querySelectorAll('[data-testid^="tx-"]').length)
  })

  it('desktop: a row waiting or refused in the queue has no handle, even online', async () => {
    const { loadPendingWrites, mutate, resetPendingWritesForTests } = await import('@/features/pendingWrites/store')
    const { addChange } = await import('@/features/pendingWrites/queue')
    resetPendingWritesForTests()
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'tx-delete', txId: 't1', previous: null }, { key: 'k1', seq: 1 }, false))
    mockViewport(false)
    renderPage()
    await screen.findByTestId('tx-t2')
    expect(handles().length).toBe(document.querySelectorAll('[data-testid^="tx-"]').length - (document.querySelector('[data-testid="tx-t1"]') ? 1 : 0))
    expect(handles().length).toBeGreaterThan(0)
    resetPendingWritesForTests()
  })

  it('desktop: a refused row has no handle either', async () => {
    const { loadPendingWrites, mutate, resetPendingWritesForTests } = await import('@/features/pendingWrites/store')
    const { addChange } = await import('@/features/pendingWrites/queue')
    resetPendingWritesForTests()
    await loadPendingWrites('u1')
    await mutate((ops) =>
      addChange(ops, { kind: 'tx-delete', txId: 't1', previous: null }, { key: 'k1', seq: 1 }, false).map((op) => ({ ...op, status: 'failed' as const, error: 'refused' })),
    )
    mockViewport(false)
    renderPage()
    await screen.findByTestId('tx-t2')
    const rows = document.querySelectorAll('[data-testid^="tx-"]').length - (document.querySelector('[data-testid="tx-t1"]') ? 1 : 0)
    expect(handles().length).toBe(rows)
    expect(handles().length).toBeGreaterThan(0)
    resetPendingWritesForTests()
  })

  it('desktop: no handles offline', async () => {
    mockViewport(false)
    renderPage()
    await screen.findByTestId('tx-t1')
    expect(handles().length).toBeGreaterThan(0)
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    await waitFor(() => expect(handles()).toHaveLength(0))
  })

  it('desktop: no handles while searching', async () => {
    mockViewport(false)
    const user = userEvent.setup()
    renderPage()
    await screen.findByTestId('tx-t1')
    await user.type(screen.getByRole('textbox', { name: 'Search' }), 'coffee')
    await screen.findByTestId('tx-t1')
    expect(handles()).toHaveLength(0)
  })

  it('desktop: no handles on an account shared as guest', async () => {
    mockViewport(false)
    server.use(...coreHandlers({ accounts: [{ ...fixtureAccounts[0], owner: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, sharedAccess: [{ user: fixtureOwner, role: 'guest' }] }] }))
    renderPage()
    await screen.findByTestId('tx-t1')
    expect(handles()).toHaveLength(0)
  })

  it('desktop: the grip shows only while the row is hovered', async () => {
    mockViewport(false)
    renderPage()
    await screen.findByTestId('tx-t1')
    const classes = (handles()[0].firstElementChild as HTMLElement).className.split(' ')
    expect(classes).toContain('opacity-0')
    expect(classes).toContain('group-hover:opacity-100')
    expect(classes.some((c) => c.includes('hover:none'))).toBe(false)
  })

  it('desktop: the grip has an invisible grab area around it, and a click on it still opens the preview', async () => {
    mockViewport(false)
    const user = userEvent.setup()
    renderPage()
    await screen.findByTestId('tx-t1')
    const grab = handles()[0]
    expect(grab.className.split(' ')).toContain('absolute')
    await user.click(grab)
    expect(await screen.findByRole('dialog', { name: 'Transaction details' })).toBeInTheDocument()
  })

  it('compact: rows lift by press-and-hold, so there is no grip', async () => {
    mockViewport(true)
    renderPage()
    await screen.findByTestId('tx-t1')
    expect(handles()).toHaveLength(0)
  })

  it('tap opens preview without dragging', async () => {
    mockViewport(true)
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByTestId('tx-t1'))
    expect(await screen.findByRole('dialog', { name: 'Transaction details' })).toBeInTheDocument()
  })
})

it('opens on the day a link asks for instead of today', async () => {
  mockViewport(false)
  const future = {
    id: 't-future', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', amountRecipient: '120.00', categoryId: 'cat-food', description: 'electricity',
    payeeId: null, tagId: null, date: '2099-12-12 00:00:00', recurringId: null,
  }
  server.use(...coreHandlers({ transactions: [future, ...fixtureTransactions] }))
  renderPage({ pathname: '/account/a1', state: { date: '2099-12-12' } })
  await screen.findByTestId('tx-t-future')
  expect(await within(screen.getByRole('banner')).findByRole('button', { name: 'Jump to month' })).toHaveTextContent('December 2099')
})

it('opens on the asked-for day even when the synced list predates the payment', async () => {
  mockViewport(false)
  const { router } = renderPageWithRouter('/account/a1')
  await screen.findByTestId('tx-t1')
  await act(() => router.navigate('/'))
  await screen.findByText('HOME')

  // the payment was added elsewhere: the account's revision moved on the server,
  // while the cached account list is still fresh at the old one
  const future = {
    id: 't-future', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', amountRecipient: '120.00', categoryId: 'cat-food', description: 'electricity',
    payeeId: null, tagId: null, date: '2099-12-12 00:00:00', recurringId: null,
  }
  const accounts = fixtureAccounts.map((a) => (a.id === 'a1' ? { ...a, transactionsRevision: 2 } : a))
  server.use(...coreHandlers({ accounts, transactions: [future, ...fixtureTransactions] }))
  await act(() => router.navigate('/account/a1', { state: { date: '2099-12-12' } }))
  await screen.findByTestId('tx-t-future')
  expect(await within(screen.getByRole('banner')).findByRole('button', { name: 'Jump to month' })).toHaveTextContent('December 2099')
})

it('anchors on the asked-for day offline without waiting for a sync', async () => {
  mockViewport(false)
  const future = {
    id: 't-future', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', amountRecipient: '120.00', categoryId: 'cat-food', description: 'electricity',
    payeeId: null, tagId: null, date: '2099-12-12 00:00:00', recurringId: null,
  }
  // a later payment puts another month above the asked-for one, so an
  // unanchored list (which reads the topmost month) is told apart
  const later = { ...future, id: 't-later', description: 'rent', date: '2100-01-20 00:00:00' }
  const { router } = renderPageWithRouter('/account/a1', [later, future, ...fixtureTransactions])
  await screen.findByTestId('tx-t-future')
  await act(() => router.navigate('/'))
  await screen.findByText('HOME')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  await act(() => router.navigate('/account/a1', { state: { date: '2099-12-12' } }))
  await screen.findByTestId('tx-t-future')
  await waitFor(() =>
    expect(within(screen.getByRole('banner')).getByRole('button', { name: 'Jump to month' })).toHaveTextContent('December 2099'),
  )
})

it('anchors on the asked-for day when the connection drops during the sync', async () => {
  mockViewport(false)
  const future = {
    id: 't-future', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', amountRecipient: '120.00', categoryId: 'cat-food', description: 'electricity',
    payeeId: null, tagId: null, date: '2099-12-12 00:00:00', recurringId: null,
  }
  const later = { ...future, id: 't-later', description: 'rent', date: '2100-01-20 00:00:00' }
  const { router } = renderPageWithRouter('/account/a1', [later, future, ...fixtureTransactions])
  await screen.findByTestId('tx-t-future')
  await act(() => router.navigate('/'))
  await screen.findByText('HOME')
  // the account list never answers, so the sync is still running when the
  // connection drops
  server.use(http.get('*/api/v1/account/get-account-list', () => new Promise<never>(() => {})))
  await act(() => router.navigate('/account/a1', { state: { date: '2099-12-12' } }))
  await screen.findByTestId('tx-t-future')
  expect(within(screen.getByRole('banner')).getByRole('button', { name: 'Jump to month' })).toHaveTextContent('January 2100')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  await waitFor(() =>
    expect(within(screen.getByRole('banner')).getByRole('button', { name: 'Jump to month' })).toHaveTextContent('December 2099'),
  )
})

describe('header type and credit line', () => {
  const useAccount = (patch: Record<string, unknown>) =>
    server.use(...coreHandlers({ accounts: [{ ...fixtureAccounts[0], ...patch }] }))
  const card = { kind: 'credit_card', negativeLimit: '1000', balance: '-300' }

  const detail = () => screen.getByTestId('account-detail')

  it('desktop: the type and the limit share one line under the balance, without the symbol', async () => {
    mockViewport(false)
    useAccount(card)
    renderPage()
    await waitFor(() => expect(detail()).toHaveTextContent('Credit card · limit 1K'))
    expect(detail().textContent).not.toContain('$')
    expect(screen.getByTestId('account-balance')).toHaveTextContent('\u2212$300.00')
  })

  it('phone: the same line under the balance, avatars beside the name', async () => {
    mockViewport(true)
    useAccount({ ...card, sharedAccess: [{ user: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, role: 'user' }] })
    renderPage()
    await waitFor(() => expect(detail()).toHaveTextContent('Credit card · limit 1K'))
    const row = screen.getByRole('heading', { name: 'Cash' }).parentElement as HTMLElement
    expect(within(row).getAllByTestId('user-avatar')).toHaveLength(2)
    expect(row).not.toContainElement(screen.getByTestId('account-balance'))
  })

  it('names an overdrawn card by how far over it is', async () => {
    mockViewport(false)
    useAccount({ ...card, balance: '-1050' })
    renderPage()
    await waitFor(() => expect(detail()).toHaveTextContent('Credit card · 50.00 over limit'))
  })

  it('names an overdrawn checking overdraft', async () => {
    mockViewport(false)
    useAccount({ kind: 'checking', negativeLimit: '500', balance: '-600' })
    renderPage()
    await waitFor(() => expect(detail()).toHaveTextContent('Checking · 100.00 over limit'))
  })

  it('checking in the black names its overdraft', async () => {
    mockViewport(false)
    useAccount({ kind: 'checking', negativeLimit: '500', balance: '2340.5' })
    renderPage()
    await waitFor(() => expect(detail()).toHaveTextContent('Checking · overdraft 500'))
  })

  it('shows no line for a plain account', async () => {
    mockViewport(false)
    renderPage()
    await screen.findByRole('heading', { name: 'Cash' })
    expect(screen.queryByTestId('account-detail')).not.toBeInTheDocument()
  })

  it('shows no line for a typed account without a limit', async () => {
    mockViewport(false)
    useAccount({ kind: 'savings', negativeLimit: null, balance: '500' })
    renderPage()
    await screen.findByRole('heading', { name: 'Cash' })
    expect(screen.queryByTestId('account-detail')).not.toBeInTheDocument()
    expect(screen.queryByText('Savings')).not.toBeInTheDocument()
  })
})

describe('pending at bank', () => {
  const pending = (over: Record<string, unknown>) => ({
    id: 'p1', accountId: 'a1', sourceId: 's1', sourceName: 'Bank Bridge', payee: 'Corner Coffee', description: 'card tap',
    amount: '-4.50', currency: 'USD', date: '2026-07-02 09:30:00', checkedAt: '2026-07-01 08:00:00', ...over,
  })
  const twoRows = [
    pending({}),
    pending({ id: 'p2', payee: 'Green Grocer', description: '', amount: '-62.18', date: '' }),
    pending({ id: 'p3', accountId: 'a2', payee: 'Elsewhere Inc' }),
  ]
  const usePending = (rows: unknown[]) => server.use(...coreHandlers({ importPending: rows }))

  beforeEach(() => {
    __resetPendingShownForTests()
  })

  it('shows the card with both rows, read-only, and a hint below the balance', async () => {
    mockViewport(false)
    usePending(twoRows)
    renderPage()
    const card = await screen.findByTestId('pending-bank-card')
    expect(card).toHaveAttribute('role', 'region')
    expect(card).toHaveAccessibleName('Pending at bank · −$66.68')
    expect(within(card).getByText('Corner Coffee')).toBeInTheDocument()
    expect(within(card).getByText('Green Grocer')).toBeInTheDocument()
    expect(within(card).queryByText('Elsewhere Inc')).not.toBeInTheDocument()
    expect(within(card).getByText('No date')).toBeInTheDocument()
    expect(within(card).getByText(formatShortInstantDay('2026-07-02 09:30:00', 'en'))).toBeInTheDocument()
    expect(within(card).getAllByTestId('pending-bank-row')).toHaveLength(2)
    expect(within(card).getAllByRole('button')).toHaveLength(1)
    expect(within(card).queryAllByRole('link')).toHaveLength(0)
    expect(within(card).getAllByTestId('pending-bank-row')[0]).toHaveTextContent('−$4.50')

    const hint = screen.getByTestId('account-pending-hint')
    expect(hint).toHaveTextContent('−$66.68 pending · not in balance')
    const balance = screen.getByTestId('account-balance')
    expect(balance).toHaveTextContent('$100.50')
    expect(balance.parentElement).not.toContainElement(hint)
    // Configure stays on the balance line, not pushed down to the hint's
    const configure = screen.getByRole('button', { name: 'Configure' })
    expect(configure.parentElement).toContainElement(balance)
    expect(configure.parentElement).not.toContainElement(hint)
  })

  it('phone: the hint is its own line below the balance row', async () => {
    mockViewport(true)
    usePending(twoRows)
    renderPage()
    const hint = await screen.findByTestId('account-pending-hint')
    expect(hint).toHaveTextContent('−$66.68 pending · not in balance')
    expect(screen.getByTestId('account-balance')).not.toContainElement(hint)
    expect(screen.getByTestId('account-balance').compareDocumentPosition(hint) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByTestId('pending-bank-card')).toBeInTheDocument()
  })

  it('leaves the balance exactly as without holds', async () => {
    mockViewport(false)
    usePending(twoRows)
    renderPage()
    await screen.findByTestId('pending-bank-card')
    const withHolds = screen.getByTestId('account-balance').textContent
    cleanup()
    usePending([])
    renderPage()
    await screen.findByRole('heading', { name: 'Cash' })
    expect(screen.getByTestId('account-balance').textContent).toBe(withHolds)
  })

  it('shows neither the card nor the hint without holds', async () => {
    mockViewport(false)
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    onTestFinished(() => track.mockRestore())
    renderPage()
    await screen.findByTestId('tx-t1')
    expect(screen.queryByTestId('pending-bank-card')).not.toBeInTheDocument()
    expect(screen.queryByTestId('account-pending-hint')).not.toBeInTheDocument()
    expect(track).not.toHaveBeenCalledWith(metrics.METRICS.ACCOUNT_PENDING_SHOW, expect.anything())
  })

  it('shows five rows until Show all is clicked', async () => {
    mockViewport(false)
    const user = userEvent.setup()
    usePending(Array.from({ length: 7 }, (_, i) => pending({ id: `p${i}`, payee: `Shop ${i}` })))
    renderPage()
    const card = await screen.findByTestId('pending-bank-card')
    expect(within(card).getAllByTestId('pending-bank-row')).toHaveLength(5)
    await user.click(within(card).getByRole('button', { name: 'Show all 7' }))
    expect(within(card).getAllByTestId('pending-bank-row')).toHaveLength(7)
    expect(within(card).queryByRole('button', { name: 'Show all 7' })).not.toBeInTheDocument()
    await user.click(within(card).getByRole('button', { name: 'Show fewer' }))
    expect(within(card).getAllByTestId('pending-bank-row')).toHaveLength(5)
    expect(within(card).getByRole('button', { name: 'Show all 7' })).toBeInTheDocument()
  })

  it('folds to its heading line and remembers that on this device', async () => {
    mockViewport(false)
    onTestFinished(() => localStorage.removeItem('econumo.pendingCollapsed'))
    const user = userEvent.setup()
    usePending(twoRows)
    renderPage()
    const card = await screen.findByTestId('pending-bank-card')
    const heading = within(card).getByRole('button', { name: /^Pending at bank · −\$66\.68\s*Hide$/ })
    expect(heading).toHaveAttribute('aria-expanded', 'true')
    await user.click(heading)
    expect(heading).toHaveAttribute('aria-expanded', 'false')
    expect(heading).toHaveAccessibleName(expect.stringMatching(/^Pending at bank · −\$66\.68\s*Show$/))
    expect(within(card).queryAllByTestId('pending-bank-row')).toHaveLength(0)
    expect(screen.getByTestId('account-pending-hint')).toBeInTheDocument()
    cleanup()
    renderPage()
    const again = await screen.findByTestId('pending-bank-card')
    expect(within(again).queryAllByTestId('pending-bank-row')).toHaveLength(0)
    await user.click(within(again).getByRole('button', { name: /^Pending at bank · −\$66\.68\s*Show$/ }))
    expect(within(again).getAllByTestId('pending-bank-row')).toHaveLength(2)
    cleanup()
    renderPage()
    expect(within(await screen.findByTestId('pending-bank-card')).getAllByTestId('pending-bank-row')).toHaveLength(2)
  })

  it('never says when the bank was checked', async () => {
    mockViewport(false)
    usePending(twoRows)
    renderPage()
    const card = await screen.findByTestId('pending-bank-card')
    expect(within(card).queryByText(/checked/i)).not.toBeInTheDocument()
  })

  it('tracks the first show once, with only the row count', async () => {
    mockViewport(false)
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    onTestFinished(() => track.mockRestore())
    usePending(twoRows)
    renderPage()
    await screen.findByTestId('pending-bank-card')
    await waitFor(() => expect(track).toHaveBeenCalledWith(metrics.METRICS.ACCOUNT_PENDING_SHOW, { rows: 2 }))
    cleanup()
    renderPage()
    await screen.findByTestId('pending-bank-card')
    expect(track.mock.calls.filter(([m]) => m === metrics.METRICS.ACCOUNT_PENDING_SHOW)).toHaveLength(1)
  })

  it('names the source on each row only when two sources feed the account', async () => {
    mockViewport(false)
    usePending([pending({}), pending({ id: 'p2', sourceId: 's2', payee: 'Green Grocer' })])
    renderPage()
    const rows = await screen.findAllByTestId('pending-bank-row')
    for (const r of rows) expect(r).toHaveTextContent('Bank Bridge')
    cleanup()
    usePending([pending({}), pending({ id: 'p2', payee: 'Green Grocer' })])
    renderPage()
    const single = await screen.findAllByTestId('pending-bank-row')
    for (const r of single) expect(r).not.toHaveTextContent('Bank Bridge')
  })

  it('a warm page keeps the card offline and asks the server nothing', async () => {
    mockViewport(false)
    usePending(twoRows)
    let reads = 0
    server.events.on('request:start', ({ request }) => {
      if (request.url.includes('/api/v1/import/get-pending-transaction-list')) reads += 1
    })
    onTestFinished(() => server.events.removeAllListeners('request:start'))
    const queryClient = renderPage()
    await screen.findByTestId('pending-bank-card')
    await waitFor(() => expect(queryClient.getQueryState(['importPending'])?.fetchStatus).toBe('idle'))
    const before = reads
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    await act(async () => {
      void queryClient.invalidateQueries({ queryKey: ['importPending'] })
      focusManager.setFocused(false)
      focusManager.setFocused(true)
    })
    onTestFinished(() => focusManager.setFocused(undefined))
    await waitFor(() => expect(queryClient.getQueryState(['importPending'])?.fetchStatus).toBe('paused'))
    expect(reads).toBe(before)
    expect(screen.getByTestId('pending-bank-card')).toBeInTheDocument()
    expect(screen.getByTestId('account-pending-hint')).toBeInTheDocument()
  })

  it('a foreign hold shows the digits the bank sent, and the hint counts', async () => {
    mockViewport(false)
    usePending([pending({ currency: 'EUR', amount: '-0.40' })])
    renderPage()
    const [r] = await screen.findAllByTestId('pending-bank-row')
    expect(r.textContent).toMatch(/−(EUR\s?0\.40|0\.40\s?EUR)$/)
    expect(screen.getByTestId('account-pending-hint')).toHaveTextContent('1 pending · not in balance')
    expect(screen.getByTestId('pending-bank-card')).toHaveAccessibleName('Pending at bank · 1')
  })

  it('a foreign hold of whole cents keeps its trailing zero', async () => {
    mockViewport(false)
    usePending([pending({ currency: 'EUR', amount: '-4.50' }), pending({ id: 'p2', currency: 'EUR', amount: '12', payee: 'Refund' })])
    renderPage()
    const [cents, refund] = await screen.findAllByTestId('pending-bank-row')
    expect(cents.textContent).toMatch(/−(EUR\s?4\.50|4\.50\s?EUR)$/)
    expect(refund.textContent).toMatch(/\+(EUR\s?12|12\s?EUR)$/)
    expect(screen.getByTestId('account-pending-hint')).toHaveTextContent('2 pending')
  })
})
