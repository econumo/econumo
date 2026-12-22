import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureConnections, fixtureOwner, fixtureTransactions } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { METRICS, trackEvent } from '@/lib/metrics'
import { GlobalSearchDialog } from './GlobalSearchDialog'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

function LocationProbe() {
  return <div data-testid="location">{useLocation().pathname}</div>
}

function renderDialog(restoredTransactions?: unknown[]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  if (restoredTransactions) {
    queryClient.setQueryData(queryKeys.transactions, restoredTransactions)
  }
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={['/']}>
        <GlobalSearchDialog />
        <Routes>
          <Route path="*" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const input = () => screen.getByRole('combobox')
const txRows = () =>
  Array.from(document.querySelectorAll('[data-testid^="tx-"]')).filter((el) => !el.getAttribute('data-testid')!.startsWith('tx-account-'))

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers(),
    // the analytics auth-method probe fired once the user data lands
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
  useUiStore.setState({ searchOpen: true, transactionModal: null, accountModal: null, recurringModal: null })
  vi.mocked(trackEvent).mockClear()
})

it('empty query shows the recent transactions and no group headings', async () => {
  renderDialog()
  expect(await screen.findByTestId('tx-t1')).toBeInTheDocument()
  expect(screen.getByTestId('tx-t2')).toBeInTheDocument()
  // global mode names the account on every row
  expect(screen.getByTestId('tx-account-t1')).toHaveTextContent('Cash')
  for (const heading of ['Accounts', 'Categories', 'Payees', 'Tags', 'Labels', 'Transactions']) {
    expect(screen.queryByText(heading)).not.toBeInTheDocument()
  }
})

it('typing an account name shows the Accounts group; selecting it navigates and closes', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'bank')
  expect(await screen.findByText('Accounts')).toBeInTheDocument()
  const row = screen.getByTestId('search-account-a2')
  // folder name identifies the account even in a hidden folder
  expect(row).toHaveTextContent('Savings')
  await user.click(row)
  expect(screen.getByTestId('location')).toHaveTextContent('/account/a2')
  expect(useUiStore.getState().searchOpen).toBe(false)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.GLOBAL_SEARCH_SELECT, { type: 'account' })
})

it('a new query or scope shows the results from the top; expanding a group keeps the position', async () => {
  const stamp = { createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00' }
  const fuel = Array.from({ length: 7 }, (_, i) => ({
    id: `cat-fuel-${i}`, ownerUserId: 'u1', name: `Fuel ${i}`, position: 10 + i, type: 'expense', icon: 'local_gas_station', isArchived: 0, ...stamp,
  }))
  server.use(...coreHandlers({ categories: [...fixtureCategories, ...fuel] }))
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  const list = document.querySelector('[cmdk-list]')!
  // cmdk scrolls to the row highlighted before the query changed, after the new results are in
  const scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(() => {
    list.scrollTop = 266
  })
  try {
    await user.type(input(), 'f')
    expect(scrollIntoView).toHaveBeenCalled()
    await waitFor(() => expect(list.scrollTop).toBe(0))

    list.scrollTop = 120
    await user.click(await screen.findByText(/^Show all/))
    await act(() => new Promise((resolve) => requestAnimationFrame(resolve)))
    expect(list.scrollTop).not.toBe(0)

    list.scrollTop = 120
    await user.click(screen.getByTestId('search-category-cat-fuel-6'))
    await screen.findByRole('button', { name: 'Back' })
    await waitFor(() => expect(list.scrollTop).toBe(0))
  } finally {
    scrollIntoView.mockRestore()
  }
})

it('Enter selects the highlighted result and arrows move the highlight', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.keyboard('{ArrowDown}{Enter}')
  // t2 (Salary) is the second row: the preview opened for it, not t1
  const preview = await screen.findByRole('dialog', { name: 'Transaction details' })
  expect(within(preview).getByText('Salary')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.GLOBAL_SEARCH_SELECT, { type: 'transaction' })
})

it('a group with 7 matches shows 5 rows and a Show all row that lifts the cap', async () => {
  const stamp = { createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00' }
  const fuel = Array.from({ length: 7 }, (_, i) => ({
    id: `cat-fuel-${i}`, ownerUserId: 'u1', name: `Fuel ${i}`, position: 10 + i, type: 'expense', icon: 'local_gas_station', isArchived: 0, ...stamp,
  }))
  server.use(...coreHandlers({ categories: [...fixtureCategories, ...fuel] }))
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'fuel')
  await screen.findByText('Categories')
  const categoryRows = () => document.querySelectorAll('[data-testid^="search-category-"]')
  expect(categoryRows()).toHaveLength(5)
  await user.click(screen.getByText('Show all (7)'))
  expect(categoryRows()).toHaveLength(7)
  expect(screen.queryByText('Show all (7)')).not.toBeInTheDocument()
  // a new query starts capped again
  await user.type(input(), '{Backspace}')
  await waitFor(() => expect(categoryRows()).toHaveLength(5))
  expect(screen.getByText('Show all (7)')).toBeInTheDocument()
})

it('archived classifications are dimmed and badged', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'old')
  const row = await screen.findByTestId('search-category-cat-archived')
  expect(row).toHaveTextContent('Archived')
  expect(row.className).toContain('opacity-60')
})

it('selecting a classification narrows to its transactions and clears the input', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'food')
  await user.click(await screen.findByTestId('search-category-cat-food'))
  expect(input()).toHaveValue('')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.GLOBAL_SEARCH_SELECT, { type: 'category' })
  await waitFor(() => expect(screen.queryByTestId('tx-t2')).not.toBeInTheDocument())
  expect(screen.getByTestId('tx-t1')).toBeInTheDocument()
  expect(screen.queryByText('Categories')).not.toBeInTheDocument()
  expect(useUiStore.getState().searchOpen).toBe(true)
})

it('typing gibberish shows Nothing found', async () => {
  const user = userEvent.setup()
  // the transactions sync itself waits for the user, so only a restored list can show first
  renderDialog(fixtureTransactions)
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'zzqqxx')
  expect(await screen.findByText('Nothing found')).toBeInTheDocument()
  expect(txRows()).toHaveLength(0)
})

it('does not claim Nothing found while the user data is still loading', async () => {
  server.use(
    http.get('*/api/v1/user/get-user-data', async () => {
      await delay('infinite')
      return HttpResponse.json({})
    }),
  )
  const user = userEvent.setup()
  // the transactions sync itself waits for the user, so only a restored list can show first
  renderDialog(fixtureTransactions)
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'zzqqxx')
  await waitFor(() => expect(txRows()).toHaveLength(0))
  expect(screen.queryByText('Nothing found')).not.toBeInTheDocument()
})

it('a transaction opens the preview; Delete confirms and posts', async () => {
  let deletedId: unknown
  server.use(
    http.post('*/api/v1/transaction/delete-transaction', async ({ request }) => {
      deletedId = ((await request.json()) as { id: string }).id
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureTransactions[0], accounts: [] } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  await user.click(await screen.findByTestId('tx-t1'))
  expect(await screen.findByRole('button', { name: 'Edit' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(deletedId).toBe('t1'))
  // the search stays open; the list refreshes in place
  expect(useUiStore.getState().searchOpen).toBe(true)
})

it('Edit hands the transaction to the form and closes the search', async () => {
  const user = userEvent.setup()
  renderDialog()
  await user.click(await screen.findByTestId('tx-t1'))
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  expect(useUiStore.getState().transactionModal?.transaction?.id).toBe('t1')
  expect(useUiStore.getState().searchOpen).toBe(false)
})

describe('recurring templates', () => {
  const rent = {
    id: 'r-rent', ownerUserId: fixtureOwner.id, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '900',
    categoryId: null, payeeId: null, tagId: null, labelIds: [], description: 'flat rent', schedule: 'monthly', nextPaymentAt: '2026-08-01 00:00:00',
  }
  beforeEach(() => {
    server.use(...coreHandlers({ recurring: [rent] }))
  })

  it('offline: the template preview cannot be posted or skipped', async () => {
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'rent')
    await user.click(await screen.findByTestId('search-recurring-r-rent'))
    const preview = await screen.findByRole('dialog', { name: 'Transaction details' })
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    await waitFor(() => expect(within(preview).getByRole('button', { name: 'Post' })).toBeDisabled())
  })

  it('a query shows the Recurring group; a template opens its preview and Edit hands it to the form', async () => {
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    expect(screen.queryByText('Recurring')).not.toBeInTheDocument()
    await user.type(input(), 'rent')
    expect(await screen.findByText('Recurring')).toBeInTheDocument()
    await user.click(screen.getByTestId('search-recurring-r-rent'))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.GLOBAL_SEARCH_SELECT, { type: 'recurring' })
    const preview = await screen.findByRole('dialog', { name: 'Transaction details' })
    expect(within(preview).getByRole('button', { name: 'Post' })).toBeEnabled()
    await user.click(within(preview).getByText('Monthly'))
    expect(useUiStore.getState().recurringModal?.recurring?.id).toBe('r-rent')
    expect(useUiStore.getState().searchOpen).toBe(false)
  })
})

it('renders the first 100 of 250 transactions', async () => {
  const many = Array.from({ length: 250 }, (_, i) => ({
    id: `m${i}`, author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '1', amountRecipient: '1', categoryId: 'cat-food', description: `item ${i}`,
    payeeId: null, tagId: null, date: `2026-06-${String(1 + (i % 25)).padStart(2, '0')} 10:00:00`,
  }))
  server.use(...coreHandlers({ transactions: many }))
  renderDialog()
  await waitFor(() => expect(txRows().length).toBeGreaterThan(0))
  expect(txRows()).toHaveLength(100)
})

it('focuses the input on open and starts empty on every reopen', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await waitFor(() => expect(input()).toHaveFocus())
  await user.type(input(), 'coffee')
  act(() => useUiStore.getState().closeSearch())
  await waitFor(() => expect(screen.queryByRole('combobox')).not.toBeInTheDocument())
  act(() => useUiStore.setState({ searchOpen: true }))
  expect(await screen.findByRole('combobox')).toHaveValue('')
  await waitFor(() => expect(input()).toHaveFocus())
})

it('the account ⋯ menu does not select the row; Edit opens the form over the search', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'bank')
  await user.click(await screen.findByRole('button', { name: 'account actions Bank' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  expect(useUiStore.getState().accountModal?.account?.id).toBe('a2')
  expect(screen.getByTestId('location')).toHaveTextContent(/^\/$/)
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.GLOBAL_SEARCH_SELECT, expect.anything())
})

it('an outside click still dismisses the search after a row menu was closed with Escape', async () => {
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'food')
  await user.click(await screen.findByRole('button', { name: 'actions Food' }))
  expect(await screen.findByRole('menuitem', { name: 'Edit' })).toBeInTheDocument()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('menuitem', { name: 'Edit' })).not.toBeInTheDocument())
  expect(useUiStore.getState().searchOpen).toBe(true)
  await user.click(document.querySelector('[data-slot="dialog-overlay"]')!)
  expect(useUiStore.getState().searchOpen).toBe(false)
})

describe('drill-down', () => {
  const header = () => screen.queryByTestId('search-drill-header')

  async function drillIntoFood(user: ReturnType<typeof userEvent.setup>) {
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'foo')
    await user.click(await screen.findByTestId('search-category-cat-food'))
    await waitFor(() => expect(header()).toBeInTheDocument())
  }

  it('selecting a category shows its header with Back and only its transactions', async () => {
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    expect(header()).toHaveTextContent('Food')
    expect(within(header()!).getByRole('button', { name: 'Back' })).toBeInTheDocument()
    expect(within(header()!).getByRole('button', { name: 'actions Food' })).toBeInTheDocument()
    expect(input()).toHaveValue('')
    await waitFor(() => expect(screen.queryByTestId('tx-t2')).not.toBeInTheDocument())
    expect(screen.getByTestId('tx-t1')).toBeInTheDocument()
  })

  it('typing inside the drill-down narrows within the item transactions', async () => {
    const pizza = { ...fixtureTransactions[0], id: 't3', description: 'pizza night', date: '2026-07-03 12:00:00' }
    server.use(...coreHandlers({ transactions: [...fixtureTransactions, pizza] }))
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    expect(await screen.findByTestId('tx-t3')).toBeInTheDocument()
    expect(screen.getByTestId('tx-t1')).toBeInTheDocument()
    await user.type(input(), 'pizza')
    await waitFor(() => expect(screen.queryByTestId('tx-t1')).not.toBeInTheDocument())
    expect(screen.getByTestId('tx-t3')).toBeInTheDocument()
    expect(header()).toBeInTheDocument()
  })

  it('Back returns to the results with the previous query restored', async () => {
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    await user.click(within(header()!).getByRole('button', { name: 'Back' }))
    expect(header()).not.toBeInTheDocument()
    expect(input()).toHaveValue('foo')
    expect(await screen.findByTestId('search-category-cat-food')).toBeInTheDocument()
  })

  it('Backspace on an empty input goes back; on a non-empty one it only edits', async () => {
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    await user.type(input(), 'x')
    await user.keyboard('{Backspace}')
    expect(input()).toHaveValue('')
    expect(header()).toBeInTheDocument()
    await user.keyboard('{Backspace}')
    expect(header()).not.toBeInTheDocument()
    expect(input()).toHaveValue('foo')
  })

  it('a held Backspace stops at the empty input instead of leaving the drill-down', async () => {
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    fireEvent.keyDown(input(), { key: 'Backspace', repeat: true })
    expect(header()).toBeInTheDocument()
    expect(input()).toHaveValue('')
  })

  it('an item without transactions says Nothing found', async () => {
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'vacation')
    await user.click(await screen.findByTestId('search-tag-tag1'))
    await waitFor(() => expect(header()).toHaveTextContent('vacation'))
    expect(await screen.findByText('Nothing found')).toBeInTheDocument()
    expect(txRows()).toHaveLength(0)
  })

  it('a label drill-down shows only transactions carrying that label', async () => {
    const labelled = fixtureTransactions.map((tx) => (tx.id === 't1' ? { ...tx, labelIds: ['label1'] } : { ...tx, labelIds: [] }))
    server.use(...coreHandlers({ transactions: labelled }))
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'health')
    await user.click(await screen.findByTestId('search-label-label1'))
    await waitFor(() => expect(header()).toHaveTextContent('health'))
    await waitFor(() => expect(screen.queryByTestId('tx-t2')).not.toBeInTheDocument())
    expect(screen.getByTestId('tx-t1')).toBeInTheDocument()
  })

  it('deleting the drilled category from its header returns to the results', async () => {
    let deleted = false
    server.use(
      http.post('*/api/v1/category/delete-category', () => {
        deleted = true
        return HttpResponse.json({ success: true, message: '', data: {} })
      }),
      http.get('*/api/v1/category/get-category-list', () =>
        HttpResponse.json({ success: true, message: '', data: { items: deleted ? fixtureCategories.filter((c) => c.id !== 'cat-food') : fixtureCategories } }),
      ),
    )
    const user = userEvent.setup()
    renderDialog()
    await drillIntoFood(user)
    await user.click(within(header()!).getByRole('button', { name: 'actions Food' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(deleted).toBe(true))
    await waitFor(() => expect(header()).not.toBeInTheDocument())
    expect(input()).toHaveValue('foo')
    expect(useUiStore.getState().searchOpen).toBe(true)
  })
})

describe('account actions from a result', () => {
  const partner = { id: 'u2', avatar: 'face:amber', name: 'Bob' }
  const shared = {
    ...fixtureAccounts[0], id: 'a-shared', name: 'Joint', owner: partner,
    sharedAccess: [{ user: fixtureOwner, role: 'user' }],
  }

  function accountHandlers() {
    const posted: unknown[] = []
    let accounts = [...fixtureAccounts, shared]
    server.use(
      http.get('*/api/v1/account/get-account-list', () => HttpResponse.json({ success: true, message: '', data: { items: accounts } })),
      http.post('*/api/v1/account/delete-account', async ({ request }) => {
        const { id } = (await request.json()) as { id: string }
        posted.push(id)
        accounts = accounts.filter((a) => a.id !== id)
        return HttpResponse.json({ success: true, message: '', data: {} })
      }),
    )
    return posted
  }

  it('an owner Delete keeps the search open and drops the row', async () => {
    const posted = accountHandlers()
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'bank')
    await user.click(await screen.findByRole('button', { name: 'account actions Bank' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(posted).toEqual(['a2']))
    await waitFor(() => expect(screen.queryByTestId('search-account-a2')).not.toBeInTheDocument())
    expect(useUiStore.getState().searchOpen).toBe(true)
  })

  it('a shared-account Decline keeps the search open and drops the row', async () => {
    const posted = accountHandlers()
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    await user.type(input(), 'joint')
    await user.click(await screen.findByRole('button', { name: 'account actions Joint' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Decline' }))
    await user.click(await screen.findByRole('button', { name: 'Decline' }))
    await waitFor(() => expect(posted).toEqual(['a-shared']))
    await waitFor(() => expect(screen.queryByTestId('search-account-a-shared')).not.toBeInTheDocument())
    expect(useUiStore.getState().searchOpen).toBe(true)
  })
})

describe('layout', () => {
  const phone = (matches: boolean) => {
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
    }))
  }

  it('on a phone the search has a short placeholder, no dialog corner close, and an uncapped list', async () => {
    phone(true)
    renderDialog()
    await screen.findByTestId('tx-t1')
    expect(input()).toHaveAttribute('placeholder', 'Search')
    expect(document.querySelector('[data-slot="dialog-close"]')).not.toBeInTheDocument()
    const list = document.querySelector('[cmdk-list]')!
    expect(list.className).toContain('max-h-none')
    expect(list.className).toContain('sm:max-h-[70vh]')
  })

  it('on a phone the ✕ beside the field is the only close button and closes the search', async () => {
    phone(true)
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('tx-t1')
    const cross = screen.getByRole('button', { name: 'Close' })
    expect(cross.closest('[cmdk-root]')).not.toBeNull()
    await user.click(cross)
    expect(useUiStore.getState().searchOpen).toBe(false)
  })

  it('on a phone the ✕ is hidden while the transaction preview is open', async () => {
    phone(true)
    const user = userEvent.setup()
    renderDialog()
    const searchSheet = await screen.findByRole('dialog', { name: 'Search' })
    expect(within(searchSheet).getByRole('button', { name: 'Close' })).toBeInTheDocument()
    await user.click(await screen.findByTestId('tx-t1'))
    await screen.findByRole('dialog', { name: 'Transaction details' })
    expect(within(searchSheet).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
  })

  it('on desktop the palette is wide, uses the long placeholder, and has no close button at all', async () => {
    phone(false)
    renderDialog()
    await screen.findByTestId('tx-t1')
    expect(document.querySelector('[data-slot="dialog-content"]')?.className).toContain('sm:max-w-2xl')
    expect(input()).toHaveAttribute('placeholder', 'Search transactions, accounts, categories…')
    expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
  })
})

it('shows who spent on every transaction once the user has a connection', async () => {
  server.use(...coreHandlers({ connections: fixtureConnections }))
  renderDialog()
  await screen.findByTestId('tx-t1')
  await waitFor(() => expect(within(screen.getByTestId('tx-t1')).getByTitle(fixtureOwner.name)).toBeInTheDocument())
})

it('shows no author avatars without connections', async () => {
  server.use(...coreHandlers({ connections: [] }))
  renderDialog()
  await screen.findByTestId('tx-t1')
  expect(within(screen.getByTestId('tx-t1')).queryByTitle(fixtureOwner.name)).not.toBeInTheDocument()
})

it('marks an account found in a hidden folder', async () => {
  server.use(...coreHandlers())
  const user = userEvent.setup()
  renderDialog()
  await screen.findByTestId('tx-t1')
  await user.type(input(), 'mattress')
  const hidden = await screen.findByTestId('search-account-a-hidden')
  expect(within(hidden).getByLabelText('Hidden folder')).toBeInTheDocument()

  await user.clear(input())
  await user.type(input(), 'cash')
  const visible = await screen.findByTestId('search-account-a1')
  expect(within(visible).queryByLabelText('Hidden folder')).not.toBeInTheDocument()
})
