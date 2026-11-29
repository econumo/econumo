import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider, QueryClient, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { formatDateTime, formatShortInstantDay } from '@/lib/datetime'
import { useUiStore } from '@/app/uiStore'
import { RecurringSettingsPage } from './RecurringSettingsPage'

function mockMatchMedia(compact = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: compact, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/settings/recurring', element: <RecurringSettingsPage /> }],
    { initialEntries: ['/settings/recurring'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

// a year out, so the "not overdue" assertions never age into failures
const futurePaymentAt = formatDateTime(new Date(Date.now() + 365 * 24 * 3600 * 1000))

const wireRecurring = {
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '50.5', categoryId: 'cat-food', payeeId: null, tagId: null, description: 'rent',
  schedule: 'monthly', nextPaymentAt: futurePaymentAt,
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  mockMatchMedia()
  // the ui store is module-scoped, so a leftover request would leak between tests
  useUiStore.setState({ transactionModal: null, recurringModal: null })
})

it('lists templates as transaction rows', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  renderPage()
  expect(await screen.findByText('rent')).toBeInTheDocument()
})

it('lists a template on a hidden-folder account under a marked group', async () => {
  server.use(...coreHandlers({ recurring: [{ ...wireRecurring, accountId: 'a-hidden' }] }))
  renderPage()
  expect(await screen.findByText('rent')).toBeInTheDocument()
  expect(await screen.findByText('Hidden folder')).toBeInTheDocument()
})

it('does not mark a group on a visible account', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  renderPage()
  await screen.findByText('rent')
  expect(screen.queryByText('Hidden folder')).not.toBeInTheDocument()
})

it('shows the interval beside the title and the next payment under the amount', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  renderPage()
  const row = (await screen.findByTestId('recurring-r1')) as HTMLElement
  // interval trails the title line
  expect(row).toHaveTextContent('Monthly')
  // next payment under the amount, not overdue -> not red
  const next = screen.getByTestId('recurring-next-r1')
  expect(next).toHaveTextContent(futurePaymentAt.slice(0, 10))
  expect(next.className).not.toContain('text-destructive')
})

it('marks a due template by turning its next payment red', async () => {
  const due = { ...wireRecurring, id: 'r-due', nextPaymentAt: '2020-01-01 00:00:00' }
  server.use(...coreHandlers({ recurring: [wireRecurring, due] }))
  renderPage()
  expect((await screen.findByTestId('recurring-next-r-due')).className).toContain('text-destructive')
  expect(screen.getByTestId('recurring-next-r1').className).not.toContain('text-destructive')
})

it('shows the empty state when there are no templates', async () => {
  server.use(...coreHandlers({ recurring: [] }))
  renderPage()
  expect(await screen.findByText('No recurring transactions yet')).toBeInTheDocument()
  // the how-it-works hint renders above the list, as on the budget page
  expect(screen.getByText(/nothing is added automatically/)).toBeInTheDocument()
})

it('clicking a row opens the action menu with post/edit/complete/delete', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('recurring-r1'))
  const menu = await screen.findByRole('menu')
  const items = Array.from(menu.querySelectorAll('[role="menuitem"]')).map((el) => el.textContent)
  // skip belongs to the account list, where a due template is actionable in place
  expect(items).toEqual(['Post', 'Edit', 'Complete', 'Delete'])
})

it('the kebab opens the same menu without the row handler reopening it', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByRole('button', { name: 'actions rent' }))
  expect(await screen.findByRole('menu')).toBeInTheDocument()
})

it('deleting from the menu asks for confirmation first', async () => {
  server.use(
    ...coreHandlers({ recurring: [wireRecurring] }),
    http.post('*/api/v1/recurring/delete-recurring-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: {} })),
  )
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('recurring-r1'))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  expect(await screen.findByText('Delete this recurring transaction?')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await screen.findByText('No recurring transactions yet')
})

it('offers no skip action, and never calls skip', async () => {
  // skipping a payment is an account-list action (a due template shown among the
  // transactions it will become), not template management
  let skipCalls = 0
  server.use(
    ...coreHandlers({ recurring: [wireRecurring] }),
    http.post('*/api/v1/recurring/skip-recurring-transaction', () => {
      skipCalls += 1
      return HttpResponse.json({ success: true, message: '', data: { item: wireRecurring } })
    }),
  )
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('recurring-r1'))
  await screen.findByRole('menu')
  expect(screen.queryByRole('menuitem', { name: 'Skip' })).toBeNull()
  expect(skipCalls).toBe(0)
})

it('posting from the menu opens the transaction dialog for that template', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('recurring-r1'))
  await user.click(await screen.findByRole('menuitem', { name: 'Post' }))
  // the dialog itself lives in the app shell, so assert the store request instead
  await waitFor(() => expect(useUiStore.getState().transactionModal?.postRecurring?.id).toBe('r1'))
})

it('compact: tapping a row opens the action sheet, not a kebab menu', async () => {
  // a tiny kebab is a poor touch target, so compact rows get a bottom sheet
  mockMatchMedia(true)
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  const user = userEvent.setup()
  renderPage()

  await user.click(await screen.findByTestId('recurring-r1'))
  for (const label of ['Post', 'Edit', 'Complete', 'Delete']) {
    expect(await screen.findByRole('button', { name: label })).toBeInTheDocument()
  }
  expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'actions rent' })).toBeNull()
})

it('renders the account list row, undimmed', async () => {
  server.use(...coreHandlers({ recurring: [wireRecurring] }))
  renderPage()
  await screen.findByText('rent')
  // the shared TransactionRow, not a bespoke layout
  const row = document.querySelector('[data-testid="tx-r1"]') as HTMLElement
  expect(row).not.toBeNull()
  // every row here is a template, so dimming them all would just look disabled
  expect(row.className).not.toContain('opacity-50')
})

it('groups templates by account, soonest next payment first', async () => {
  server.use(
    ...coreHandlers({
      recurring: [
        // Bank group listed after Cash (account order), despite the earliest date
        { ...wireRecurring, id: 'r-bank', accountId: 'a2', nextPaymentAt: '2026-03-09 00:00:00' },
        { ...wireRecurring, id: 'r-jun-27', nextPaymentAt: '2027-06-05 00:00:00' },
        { ...wireRecurring, id: 'r-jan', nextPaymentAt: '2026-01-17 00:00:00' },
        { ...wireRecurring, id: 'r-dec', nextPaymentAt: '2026-12-05 00:00:00' },
      ],
    }),
  )
  renderPage()
  await screen.findByTestId('recurring-r-bank')

  const ids = Array.from(document.querySelectorAll('[data-testid^="recurring-r"]')).map((el) =>
    el.getAttribute('data-testid'),
  )
  expect(ids).toEqual(['recurring-r-jan', 'recurring-r-dec', 'recurring-r-jun-27', 'recurring-r-bank'])
  // the rows never name the account, so the captions carry it
  expect(screen.getByText('Cash')).toBeInTheDocument()
  expect(screen.getByText('Bank')).toBeInTheDocument()
})

it('labels the create action "Add transaction"', async () => {
  server.use(...coreHandlers({ recurring: [] }))
  renderPage()
  expect(await screen.findByTestId('recurring-create')).toHaveTextContent('Add transaction')
})

describe('completed templates', () => {
  const completedOld = { ...wireRecurring, id: 'r-old', description: 'gym', endsAt: null, completedAt: '2026-03-10 09:00:00' }
  const completedNew = { ...wireRecurring, id: 'r-new', description: 'phone', endsAt: '2026-05-01 00:00:00', completedAt: '2026-06-02 09:00:00' }

  it('hides the Completed block when nothing is completed', async () => {
    server.use(...coreHandlers({ recurring: [{ ...wireRecurring, endsAt: null, completedAt: null }] }))
    renderPage()
    await screen.findByText('rent')
    expect(screen.queryByRole('button', { name: /^Completed/ })).toBeNull()
  })

  it('keeps completed templates out of the active list, in a collapsed block that opens newest first', async () => {
    server.use(...coreHandlers({ recurring: [wireRecurring, completedOld, completedNew] }))
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('rent')
    const toggle = screen.getByRole('button', { name: 'Completed (2)' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByTestId('recurring-r-old')).toBeNull()
    expect(screen.queryByText('gym')).toBeNull()

    await user.click(toggle)
    const ids = Array.from(document.querySelectorAll('[data-testid^="recurring-r-"]')).map((el) => el.getAttribute('data-testid'))
    expect(ids).toEqual(['recurring-r-new', 'recurring-r-old'])
    expect(screen.getByTestId('recurring-r-new')).toHaveTextContent(`Ended ${formatShortInstantDay('2026-06-02 09:00:00', 'en')}`)
    expect(screen.getByTestId('recurring-r-old')).toHaveTextContent(`Ended ${formatShortInstantDay('2026-03-10 09:00:00', 'en')}`)
  })

  it('an active template with an end date shows it after the schedule; a completed one shows only Ended', async () => {
    server.use(...coreHandlers({ recurring: [{ ...wireRecurring, endsAt: '2027-02-12 00:00:00', completedAt: null }, completedNew] }))
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('rent')
    expect(screen.getByTestId('recurring-r1')).toHaveTextContent('Monthly · Until Feb 12, 2027')
    await user.click(screen.getByRole('button', { name: 'Completed (1)' }))
    expect(screen.getByTestId('recurring-r-new')).not.toHaveTextContent('Until')
  })

  it('an all-completed list shows the block, not the empty state', async () => {
    server.use(...coreHandlers({ recurring: [completedOld] }))
    renderPage()
    expect(await screen.findByRole('button', { name: 'Completed (1)' })).toBeInTheDocument()
    expect(screen.queryByText('No recurring transactions yet')).toBeNull()
  })

  it('an active template offers Complete, which asks first and then completes it', async () => {
    const completed: string[] = []
    server.use(
      ...coreHandlers({ recurring: [wireRecurring] }),
      http.post('*/api/v1/recurring/complete-recurring-transaction', async ({ request }) => {
        const { id } = (await request.json()) as { id: string }
        completed.push(id)
        return HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurring, completedAt: '2026-06-02 09:00:00' } } })
      }),
    )
    const user = userEvent.setup()
    renderPage()

    await user.click(await screen.findByTestId('recurring-r1'))
    await user.click(await screen.findByRole('menuitem', { name: 'Complete' }))
    expect(await screen.findByText('Complete this recurring transaction?')).toBeInTheDocument()
    expect(screen.getByText('No more payments will be expected. Transactions already posted stay.')).toBeInTheDocument()
    expect(completed).toEqual([])

    await user.click(screen.getByRole('button', { name: 'Complete' }))
    await waitFor(() => expect(completed).toEqual(['r1']))
    expect(await screen.findByRole('button', { name: 'Completed (1)' })).toBeInTheDocument()
  })

  it('a completed template offers Edit, Uncomplete and Delete, and uncompletes without asking', async () => {
    const uncompleted: string[] = []
    server.use(
      ...coreHandlers({ recurring: [completedOld] }),
      http.post('*/api/v1/recurring/uncomplete-recurring-transaction', async ({ request }) => {
        const { id } = (await request.json()) as { id: string }
        uncompleted.push(id)
        return HttpResponse.json({ success: true, message: '', data: { item: { ...completedOld, completedAt: null } } })
      }),
    )
    const user = userEvent.setup()
    renderPage()

    await user.click(await screen.findByRole('button', { name: 'Completed (1)' }))
    await user.click(screen.getByTestId('recurring-r-old'))
    const menu = await screen.findByRole('menu')
    const items = Array.from(menu.querySelectorAll('[role="menuitem"]')).map((el) => el.textContent)
    expect(items).toEqual(['Edit', 'Uncomplete', 'Delete'])

    await user.click(screen.getByRole('menuitem', { name: 'Uncomplete' }))
    await waitFor(() => expect(uncompleted).toEqual(['r-old']))
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Completed/ })).toBeNull())
  })

  it('compact: the sheet branches the same way', async () => {
    mockMatchMedia(true)
    server.use(...coreHandlers({ recurring: [completedOld] }))
    const user = userEvent.setup()
    renderPage()

    await user.click(await screen.findByRole('button', { name: 'Completed (1)' }))
    await user.click(screen.getByTestId('recurring-r-old'))
    for (const label of ['Edit', 'Uncomplete', 'Delete']) {
      expect(await screen.findByRole('button', { name: label })).toBeInTheDocument()
    }
    expect(screen.queryByRole('button', { name: 'Post' })).toBeNull()
  })

  it('offline: Complete and Uncomplete are disabled', async () => {
    server.use(...coreHandlers({ recurring: [wireRecurring, completedOld] }))
    const user = userEvent.setup()
    renderPage()
    const row = await screen.findByTestId('recurring-r1')
    // offline only once loaded: a paused query would never fetch the list
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))

    await user.click(row)
    expect(await screen.findByRole('menuitem', { name: 'Complete' })).toHaveAttribute('data-disabled')
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Completed (1)' }))
    await user.click(screen.getByTestId('recurring-r-old'))
    expect(await screen.findByRole('menuitem', { name: 'Uncomplete' })).toHaveAttribute('data-disabled')
  })
})
