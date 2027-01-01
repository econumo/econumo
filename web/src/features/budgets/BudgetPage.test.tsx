import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { act } from 'react'
import { coreHandlers, fixtureBudgets, fixtureCategories, fixtureElementDebt, fixtureUser, fixtureWireBudget, fixtureWirePlan, planHandler } from '@/test/fixtures'
import { BudgetPage } from './BudgetPage'
import { HomePage } from '@/features/home/HomePage'
import { useBudgetPeriodStore } from './budgetStore'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { METRICS, trackEvent } from '@/lib/metrics'

// a shifted budget names each month in the strip with its dates on a second line
async function expectSelectedDates(text: string) {
  await waitFor(() =>
    expect(
      within(within(screen.getByRole('tablist', { name: 'period' })).getByRole('tab', { selected: true })).getByTestId('period-strip-dates'),
    ).toHaveTextContent(text),
  )
}

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

const userWithBudget = {
  ...fixtureUser,
  options: fixtureUser.options.map((o) => (o.name === 'budget' ? { ...o, value: 'b1' } : o)),
}

function mockViewport() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderPage(initialPath: '/budget' | '/plan' = '/budget', configure?: (queryClient: QueryClient) => void) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  configure?.(queryClient)
  const router = createMemoryRouter(
    [
      { path: '/budget', element: <BudgetPage key="budget" mode="budget" /> },
      { path: '/plan', element: <BudgetPage key="plan" mode="plan" /> },
      { path: '/', element: <BudgetPage key="budget" mode="budget" /> },
      { path: '/settings/budgets', element: <div>BUDGETS LIST</div> },
    ],
    { initialEntries: [initialPath] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { queryClient, router }
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  window.econumoConfig = {}
  mockViewport()
  useBudgetPeriodStore.setState({ lastMode: 'budget', selectedDate: '2026-07-01', unfoldedElements: {}, foldBudgetId: null, planFolds: {}, budgetFolds: {}, planUnfoldedElements: {} })
})

it('renders the full budget page: strip, chips, table, totals', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
  )
  renderPage()
  expect(await screen.findByText('Main budget')).toBeInTheDocument()
  // the strip spans the full window (pre-start months stay browsable as
  // read-only history): 47 month tabs + the Budget/Plan mode toggle's 2 tabs
  expect(screen.getAllByRole('tab')).toHaveLength(49)
  expect(await screen.findByTestId('budget-folder-Essentials')).toBeInTheDocument()
  expect(screen.getByTestId('budget-totals')).toBeInTheDocument()
  // the header carries no currency chips and there is no spending widget
  expect(screen.queryByRole('button', { name: /^currency / })).not.toBeInTheDocument()
  expect(screen.queryByTestId('expense-widget')).not.toBeInTheDocument()
})

it('the cold-load spinner grows a logout escape after three seconds when the backend never answers', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', async () => {
      await delay('infinite')
      return HttpResponse.error()
    }),
  )
  vi.useFakeTimers({ shouldAdvanceTime: true })
  try {
    renderPage()
    expect(await screen.findByTestId('budget-loading')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Log out' })).not.toBeInTheDocument()
    await vi.advanceTimersByTimeAsync(3000)
    const link = await screen.findByRole('link', { name: 'Log out' })
    expect(link).toHaveAttribute('href', '/logout')
    expect(screen.getByText(/Having trouble\?/)).toBeInTheDocument()
    // anchored inside the loader area (not the viewport) so it centers under
    // the spinner next to the sidebar, without shifting layout
    expect(link.closest('div')?.className).toContain('absolute')
    expect(screen.getByTestId('budget-loading').className).toContain('relative')
  } finally {
    vi.useRealTimers()
  }
})

it('Create folder from the Expenses line posts with a v7 id', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    http.post('*/api/v1/budget/create-folder', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'bf-new', name: 'Fun', position: 0 } } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(within(await screen.findByTestId('column-headers')).getByRole('button', { name: 'menu Expenses' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Create folder' }))
  await user.type(await screen.findByLabelText('Folder name'), 'Fun')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.budgetId).toBe('b1')
  expect(body!.name).toBe('Fun')
  expect(body!.side).toBe('expense')
  expect(String(body!.id)).toMatch(/^[0-9a-f-]{36}$/)
})

it('guest role: no Configure button on the desktop Budget view (nothing a guest may configure)', async () => {
  const guestBudget = {
    ...fixtureWireBudget,
    meta: {
      ...fixtureWireBudget.meta,
      ownerUserId: 'u9',
      access: [
        { user: { id: 'u9', avatar: 'face:sky', name: 'Owner' }, role: 'owner', isAccepted: 1 },
        { user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'guest', isAccepted: 1 },
      ],
    },
  }
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: guestBudget } })),
  )
  renderPage()
  await screen.findByRole('tablist', { name: 'period' })
  expect(screen.queryByRole('button', { name: 'Configure' })).toBeNull()
})

it('user role: no structure actions; an envelope is not editable (the server refuses it)', async () => {
  const userBudget = {
    ...fixtureWireBudget,
    meta: {
      ...fixtureWireBudget.meta,
      ownerUserId: 'u9',
      access: [
        { user: { id: 'u9', avatar: 'face:sky', name: 'Owner' }, role: 'owner', isAccepted: 1 },
        { user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'user', isAccepted: 1 },
      ],
    },
  }
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: userBudget } })),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByRole('tablist', { name: 'period' })
  await screen.findByTestId('budget-folder-Essentials')
  expect(within(screen.getByTestId('budget-folder-Essentials')).queryByRole('button', { name: 'menu Essentials' })).toBeNull()
  const envelopeMenu = screen.queryByRole('button', { name: 'menu Living' })
  if (envelopeMenu) {
    await user.click(envelopeMenu)
    for (const label of ['Move to folder…', 'Change currency', 'Delete']) {
      expect(screen.queryByRole('menuitem', { name: label })).toBeNull()
    }
    const edit = screen.queryByRole('menuitem', { name: 'Edit' })
    if (edit) {
      expect(edit).toHaveAttribute('aria-disabled', 'true')
    }
  }
})

it('owner role: Configure opens the budget details dialog', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Configure' }))
  expect(await screen.findByRole('heading', { name: 'Budget settings' })).toBeInTheDocument()
})

it('deleting an empty folder asks for confirmation before posting', async () => {
  let body: Record<string, unknown> | undefined
  const budgetWithEmptyFolder = {
    ...fixtureWireBudget,
    structure: {
      ...fixtureWireBudget.structure,
      folders: [...fixtureWireBudget.structure.folders, { id: 'bf-empty', name: 'Fun', position: 1 }],
    },
  }
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budgetWithEmptyFolder } })),
    http.post('*/api/v1/budget/delete-folder', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(within(await screen.findByTestId('budget-folder-Fun')).getByRole('button', { name: 'menu Fun' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete folder' }))
  // nothing posted until the confirmation is accepted
  expect(body).toBeUndefined()
  const confirm = await screen.findByRole('dialog', { name: 'Delete folder?' })
  expect(within(confirm).getByText('Are you sure you want to delete the folder “Fun”?')).toBeInTheDocument()
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(body).toEqual({ budgetId: 'b1', id: 'bf-empty' }))
})

it('inline limit editor commits a formula as a normalized string', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    http.post('*/api/v1/budget/set-limit', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const food = await screen.findByTestId('element-cat-food')
  await user.click(within(food).getByRole('button', { name: 'limit Food' }))
  const input = await screen.findByLabelText('Budget')
  await user.clear(input)
  await user.type(input, '100+50')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(body).toEqual({ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: '150' }))
})

it('a plan of 0 shows as 0 and is kept; clearing the input removes the plan', async () => {
  const bodies: unknown[] = []
  const budget = JSON.parse(JSON.stringify(fixtureWireBudget))
  const food = budget.structure.elements.find((el: { id: string }) => el.id === 'cat-food')
  Object.assign(food, { budgeted: '0', isBudgeted: 1 })
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    http.post('*/api/v1/budget/set-limit', async ({ request }) => {
      const body = (await request.json()) as { amount: string | null }
      bodies.push(body)
      Object.assign(food, { budgeted: body.amount ?? '0', isBudgeted: body.amount === null ? 0 : 1 })
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const row = await screen.findByTestId('element-cat-food')
  const trigger = within(row).getByRole('button', { name: 'limit Food' })
  expect(trigger).toHaveTextContent(/^0\.00$/)
  await user.click(trigger)
  const input = await screen.findByLabelText('Budget')
  expect(input).toHaveValue('0')
  await user.clear(input)
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(bodies).toEqual([{ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: null }]))
  await waitFor(() => expect(trigger).toHaveTextContent(/^—$/))

  await user.click(trigger)
  await user.type(await screen.findByLabelText('Budget'), '0')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(bodies[1]).toEqual({ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: '0' }))
})

it('empty state: no default budget shows create-budget when accounts exist', async () => {
  server.use(...coreHandlers())
  renderPage()
  expect(await screen.findByTestId('budget-empty')).toBeInTheDocument()
  expect(screen.getByText('You haven’t created a budget yet.')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create a budget' })).toBeInTheDocument())
})

it('empty state: no accounts shows the initial-setup prompt', async () => {
  server.use(...coreHandlers({ accounts: [] }))
  renderPage()
  expect(await screen.findByTestId('budget-empty')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add account' })).toBeInTheDocument())
})

it('empty state: accounts without categories still offer create-budget', async () => {
  server.use(...coreHandlers({ categories: [] }))
  renderPage()
  expect(await screen.findByTestId('budget-empty')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create a budget' })).toBeInTheDocument())
  expect(screen.queryByRole('button', { name: 'Add account' })).not.toBeInTheDocument()
})

it('/ renders the budget for an onboarded user with a default budget', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter([{ path: '/', element: <HomePage /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('Main budget')).toBeInTheDocument()
})

it('/ reopens the Plan when it was the view last opened, and keeps remembering it', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  useBudgetPeriodStore.setState({ lastMode: 'plan' })
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter([{ path: '/', element: <HomePage /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  expect(await screen.findByTestId('plan-sheet')).toBeInTheDocument()
  expect(useBudgetPeriodStore.getState().lastMode).toBe('plan')
})

const accessDenied = () =>
  HttpResponse.json({ success: false, message: 'Access denied', code: 0, errors: [] }, { status: 403 })

it('revoked budget access shows the unavailable state with a way to pick another budget', async () => {
  server.use(
    // the revoked budget b1 is gone from the list; b2 remains
    ...coreHandlers({ user: userWithBudget, budgets: fixtureBudgets.filter((b) => b.id !== 'b1') }),
    http.get('*/api/v1/budget/get-budget', accessDenied),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByTestId('budget-unavailable')).toBeInTheDocument()
  expect(screen.queryByTestId('budget-loading')).not.toBeInTheDocument()
  expect(screen.queryByTestId('budget-empty')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Choose another budget' }))
  expect(await screen.findByText('BUDGETS LIST')).toBeInTheDocument()
})

it('a budget that starts failing after a period switch stops the placeholder loader', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget, budgets: fixtureBudgets.filter((b) => b.id !== 'b1') }),
    http.get('*/api/v1/budget/get-budget', ({ request }) =>
      new URL(request.url).searchParams.get('date') === '2026-07-01'
        ? HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })
        : accessDenied(),
    ),
  )
  renderPage()
  expect(await screen.findByText('Main budget')).toBeInTheDocument()
  // the month switch keeps the July budget as placeholder data while June 403s
  act(() => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-06-01' })
  })
  expect(await screen.findByTestId('budget-unavailable')).toBeInTheDocument()
  expect(screen.queryByTestId('budget-loading')).not.toBeInTheDocument()
})

it('revoked access with no remaining budgets falls back to onboarding', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget, budgets: [] }),
    http.get('*/api/v1/budget/get-budget', accessDenied),
  )
  renderPage()
  expect(await screen.findByTestId('budget-empty')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Create a budget' })).toBeInTheDocument())
})

it('a server error settles into a retryable error state instead of an endless loader', async () => {
  let failing = true
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () =>
      failing
        ? HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })
        : HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } }),
    ),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByTestId('budget-error')).toBeInTheDocument()
  failing = false
  await user.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('Main budget')).toBeInTheDocument()
})

it('Configure opens Budget settings at once on the desktop, in the Budget and Plan views alike', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const user = userEvent.setup()
  const { router } = renderPage()
  await screen.findByRole('tablist', { name: 'period' })

  // both views edit on hover, so there is nothing to choose: the details open
  await user.click(screen.getByRole('button', { name: 'Configure' }))
  expect(await screen.findByRole('dialog', { name: 'Budget settings' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem')).toBeNull()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Budget settings' })).not.toBeInTheDocument())

  await act(() => router.navigate('/plan'))
  await screen.findByTestId('plan-sheet')
  await user.click(screen.getByRole('button', { name: 'Configure' }))
  expect(await screen.findByRole('dialog', { name: 'Budget settings' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Edit structure' })).not.toBeInTheDocument()
})

it('the header tabs navigate between /budget and /plan and reflect the route', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const user = userEvent.setup()
  const { router } = renderPage()
  const strip = await screen.findByRole('tablist', { name: 'period' })
  // the views lead the month row, not the header
  expect(strip.parentElement).toContainElement(screen.getByRole('tablist', { name: 'budget mode' }))
  expect(screen.getByRole('heading', { name: 'Main budget' }).closest('header')).not.toContainElement(screen.getByRole('tablist', { name: 'budget mode' }))
  const modeTabs = within(screen.getByRole('tablist', { name: 'budget mode' }))
  expect(modeTabs.getByRole('tab', { name: 'Budget' })).toHaveAttribute('aria-selected', 'true')

  await user.click(modeTabs.getByRole('tab', { name: 'Plan' }))
  await screen.findByTestId('plan-sheet')
  expect(router.state.location.pathname).toBe('/plan')
  expect(within(screen.getByRole('tablist', { name: 'budget mode' })).getByRole('tab', { name: 'Plan' })).toHaveAttribute('aria-selected', 'true')

  await user.click(within(screen.getByRole('tablist', { name: 'budget mode' })).getByRole('tab', { name: 'Budget' }))
  await screen.findByRole('tablist', { name: 'period' })
  expect(router.state.location.pathname).toBe('/budget')
})

it('tablet viewport: no ⋮ menus or grips until Edit structure is on; then on every line; Done hides them', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const user = userEvent.setup()
  renderPage()
  const food = await screen.findByTestId('element-cat-food')
  expect(within(food).queryByRole('button', { name: 'menu Food' })).toBeNull()
  expect(screen.queryByRole('button', { name: /^move / })).toBeNull()

  await user.click(screen.getByRole('button', { name: 'Configure' }))
  await user.click(await screen.findByRole('button', { name: 'Edit structure' }))
  const menu = within(screen.getByTestId('element-cat-food')).getByRole('button', { name: 'menu Food' })
  expect(menu.className).not.toContain('opacity-0')
  expect(screen.getByRole('button', { name: 'move cat-food' }).className).not.toContain('opacity-0')

  await user.click(screen.getByRole('button', { name: /Done editing/ }))
  expect(within(screen.getByTestId('element-cat-food')).queryByRole('button', { name: 'menu Food' })).toBeNull()
})

it('tablet viewport: the views lead the month row, as on desktop, and nothing is left in the settings menu', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const user = userEvent.setup()
  const { router } = renderPage()
  expect(await screen.findByText('Main budget')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Configure' }))
  expect(screen.queryByRole('menuitemradio')).not.toBeInTheDocument()
  await user.keyboard('{Escape}')

  await user.click(within(screen.getByRole('tablist', { name: 'budget mode' })).getByRole('tab', { name: 'Plan' }))
  await screen.findByTestId('plan-sheet')
  expect(router.state.location.pathname).toBe('/plan')
  await user.click(within(screen.getByRole('tablist', { name: 'budget mode' })).getByRole('tab', { name: 'Budget' }))
  await screen.findByRole('tablist', { name: 'period' })
  expect(router.state.location.pathname).toBe('/budget')
})

it('the route hop remounts the page: edit structure started on /plan is off again on /budget', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  // only a touch screen has an edit mode to start
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  const user = userEvent.setup()
  const { router } = renderPage('/plan')
  await screen.findByTestId('plan-sheet')
  await user.click(screen.getByRole('button', { name: 'Configure' }))
  await user.click(await screen.findByRole('button', { name: 'Edit structure' }))
  expect(screen.getByRole('button', { name: 'Done editing' })).toBeInTheDocument()

  await act(() => router.navigate('/budget'))
  await screen.findByRole('tablist', { name: 'period' })
  expect(screen.queryByRole('button', { name: 'Done editing' })).not.toBeInTheDocument()
})

it('opening a view remembers it for the main menu link', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const { router } = renderPage('/plan')
  await screen.findByTestId('plan-sheet')
  expect(useBudgetPeriodStore.getState().lastMode).toBe('plan')
  await act(() => router.navigate('/budget'))
  await screen.findByRole('tablist', { name: 'period' })
  expect(useBudgetPeriodStore.getState().lastMode).toBe('budget')
})

it('rendering /plan fires BUDGET_PLAN_OPEN once; /budget does not', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  const { router } = renderPage()
  await screen.findByRole('tablist', { name: 'period' })
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.BUDGET_PLAN_OPEN)

  await act(() => router.navigate('/plan'))
  await screen.findByTestId('plan-sheet')
  expect(vi.mocked(trackEvent).mock.calls.filter(([k]) => k === METRICS.BUDGET_PLAN_OPEN)).toHaveLength(1)
})

it('/plan fires BUDGET_PLAN_OPEN once per visit, however often the window crosses the phone width', async () => {
  let phone = true
  const listeners: ((e: { matches: boolean }) => void)[] = []
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('639') && phone, media: q,
    addEventListener: (_: string, f: (e: { matches: boolean }) => void) => { if (q.includes('639')) listeners.push(f) },
    removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  renderPage('/plan')
  await screen.findByRole('tablist', { name: 'period' })
  const cross = (matches: boolean) => act(() => { phone = matches; listeners.forEach((f) => f({ matches })) })
  await cross(false)
  await screen.findByTestId('plan-sheet')
  await cross(true)
  await cross(false)
  await screen.findByTestId('plan-sheet')
  expect(vi.mocked(trackEvent).mock.calls.filter(([k]) => k === METRICS.BUDGET_PLAN_OPEN)).toHaveLength(1)
})

it('on a phone /plan is the month view and fires no BUDGET_PLAN_OPEN', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('639'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(),
  )
  renderPage('/plan')
  await screen.findByRole('tablist', { name: 'period' })
  expect(screen.queryByTestId('plan-sheet')).toBeNull()
  expect(useBudgetPeriodStore.getState().lastMode).toBe('plan')
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.BUDGET_PLAN_OPEN)
})

it('offers change currency on every element, and move to folder', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByRole('tablist', { name: 'period' })

  // an ENVELOPE previously had no Change currency item — only Edit/Delete
  await user.click(within(await screen.findByTestId('element-env-1')).getByRole('button', { name: 'menu Living' }))
  expect(await screen.findByRole('menuitem', { name: 'Change currency' })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: 'Move to folder…' })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: 'Edit' })).toBeInTheDocument()
})

it('an archived budget shows the banner and blocks structure editing', async () => {
  const archivedWire = { ...fixtureWireBudget, meta: { ...fixtureWireBudget.meta, isArchived: 1 } }
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: archivedWire } })),
  )
  const user = userEvent.setup()
  renderPage()

  expect(await screen.findByText('This budget is archived and read-only')).toBeInTheDocument()

  // archived wins over role: no structure actions, no grips, no Create folder
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByRole('button', { name: 'menu Living' }))
  const items = (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
  expect(items).not.toContain('Change currency')
  expect(items).not.toContain('Move to folder…')
  expect(screen.queryByRole('button', { name: /^move / })).toBeNull()
  expect(within(screen.getByTestId('column-headers')).queryByRole('button', { name: 'menu Expenses' })).toBeNull()
})

it('a live budget shows no archived banner', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
  )
  renderPage()
  expect(await screen.findByRole('button', { name: 'Configure' })).toBeInTheDocument()
  expect(screen.queryByText('This budget is archived and read-only')).not.toBeInTheDocument()
})

const budgetWithSavings = () => {
  const budget = JSON.parse(JSON.stringify(fixtureWireBudget))
  budget.structure.savings = [
    { id: 'acc-s1', type: 5, name: 'Rainy day', icon: 'savings', currencyId: 'cur-usd', ownerUserId: 'u1', isArchived: 0, position: 0,
      budgeted: '100', spent: '120', available: '-20', closingBalance: '2500' },
  ]
  return budget
}

it('the Budget view follows the phone order: Income, Savings, Expenses, then the totals lines', async () => {
  const budget = budgetWithSavings()
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    planHandler(),
  )
  renderPage()
  const income = await screen.findByTestId('month-income')
  const savings = screen.getByTestId('month-savings')
  const expenses = screen.getByTestId('budget-table')
  expect(income.compareDocumentPosition(savings) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(savings.compareDocumentPosition(expenses) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

  // July of the plan fixture: Salaries planned 2000, nothing in; Freelance 500 planned, 400 in
  await waitFor(() => expect(within(income).getByTestId('month-income-row-cat-freelance')).toHaveTextContent('400.00'))
  // the third column: what each source is still expected to bring
  expect(within(within(income).getByTestId('month-income-row-cat-freelance')).getByTestId('flow-third')).toHaveTextContent(/^100\.00$/)
  expect(within(within(income).getByTestId('month-income-row-ie1')).getByTestId('flow-third')).toHaveTextContent(/^2,000\.00$/)
  expect(screen.getByTestId('month-income-header')).toHaveTextContent('To receive')
  expect(within(income).getByTestId('month-income-row-ie1')).toHaveTextContent('2,000.00')
  const savingsRow = within(savings).getByTestId('month-savings-row-acc-s1')
  expect(savingsRow).toHaveTextContent('100.00')
  expect(savingsRow).toHaveTextContent('120.00')
  expect(savingsRow).toHaveTextContent('2,500.00')

  // the Total row stays expenses only (BudgetTable.test: 300.00 / 45.50 / 554.50)
  const totals = screen.getByTestId('budget-totals')
  await waitFor(() => expect(totals).toHaveTextContent('554.50'))
  expect(totals).not.toHaveTextContent('165.50')
  expect(screen.getByTestId('month-total-income')).toHaveTextContent('400.00')
  expect(screen.getByTestId('month-total-expenses')).toHaveTextContent('45.50')
  expect(screen.getByTestId('month-total-savings')).toHaveTextContent('120.00')
  expect(screen.queryByTestId('month-total-transfers')).toBeNull()
  expect(screen.getByTestId('month-total-balance')).toBeInTheDocument()
})

it('a debt shows on its element: no Debts block, and the expense totals are the elements\' own', async () => {
  const budget = budgetWithSavings()
  budget.structure.elements[0].debt = fixtureElementDebt()
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    planHandler(),
  )
  renderPage()
  const food = await screen.findByTestId('element-cat-food')
  expect(within(food).getByTestId('element-debt-line')).toHaveTextContent('24 payments left')
  expect(screen.queryByTestId('month-debts')).toBeNull()
  // the Total row: the expenses' own 300.00 / 45.50 / 554.50
  const totals = screen.getByTestId('budget-totals')
  expect(totals).toHaveTextContent('300.00')
  expect(totals).toHaveTextContent('45.50')
  expect(totals).not.toHaveTextContent('945.50')
  expect(screen.getByTestId('month-total-expenses')).toHaveTextContent('45.50')
})

it('the plan editor of an element carrying a debt says what an extra buys and plans the element', async () => {
  let body: unknown
  const budget = budgetWithSavings()
  budget.structure.elements[0].debt = fixtureElementDebt({ payoffDate: '2027-08-05', overpaymentLeft: '1500' })
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    planHandler(),
    http.post('*/api/v1/budget/set-limit', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const food = await screen.findByTestId('element-cat-food')
  await user.click(within(food).getByRole('button', { name: 'limit Food' }))
  expect(await screen.findByTestId('debt-extra-effect')).toHaveTextContent('Paid off 14 months earlier')
  const input = await screen.findByLabelText('Budget')
  await user.clear(input)
  await user.type(input, '2000')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(body).toEqual({ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: '2000' }))
})

it('the Budget view\'s Total and totals lines take the element rows\' hover tint', async () => {
  const budget = budgetWithSavings()
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    planHandler(),
  )
  renderPage()
  const row = await screen.findByTestId('month-savings-row-acc-s1')
  const hoverOf = (el: HTMLElement) => el.className.split(' ').filter((c) => c.startsWith('hover:') || c === 'rounded-md')
  const rowHover = hoverOf(row)
  expect(rowHover).toEqual(['rounded-md', 'hover:bg-accent/50'])
  const lines = [
    screen.getByTestId('budget-totals'),
    screen.getByTestId('month-total-income'),
    screen.getByTestId('month-total-expenses'),
    screen.getByTestId('month-total-savings'),
    screen.getByTestId('month-total-balance'),
  ]
  for (const line of lines) {
    expect(hoverOf(line)).toEqual(rowHover)
  }
})

it('the Budget view groups income like the Plan grid: folders with sums, No folder, envelopes unfold to categories', async () => {
  const plan = JSON.parse(JSON.stringify(fixtureWirePlan))
  plan.structure.folders = [...plan.structure.folders, { id: 'bf-inc', name: 'Side gigs', position: 1 }]
  plan.structure.elements = plan.structure.elements.map((el: { id: string }) => (el.id === 'cat-freelance' ? { ...el, folderId: 'bf-inc' } : el))
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(plan),
  )
  const user = userEvent.setup()
  renderPage()
  const folder = await screen.findByTestId('month-income-folder-bf-inc')
  expect(within(folder).getByText('Side gigs')).toBeInTheDocument()
  // July: Freelance planned 500, received 400 — the folder line sums its rows
  expect(within(folder).getByRole('banner')).toHaveTextContent('500.00')
  expect(within(folder).getByRole('banner')).toHaveTextContent('400.00')
  expect(within(folder).getByTestId('month-income-row-cat-freelance')).toBeInTheDocument()
  const loose = screen.getByTestId('month-income-folder-__no_folder__')
  expect(within(loose).getByText('No folder')).toBeInTheDocument()
  expect(within(loose).getByTestId('month-income-row-ie1')).toBeInTheDocument()
  expect(folder.compareDocumentPosition(loose) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

  // the Salaries envelope unfolds to its Salary category
  expect(screen.queryByTestId('month-income-child-cat-salary')).toBeNull()
  await user.click(within(loose).getByRole('button', { name: 'Salaries' }))
  expect(await screen.findByTestId('month-income-child-cat-salary')).toBeInTheDocument()
})

it('an income row with no plan reads "—" under To receive, even when money came in', async () => {
  const plan = JSON.parse(JSON.stringify(fixtureWirePlan))
  // Freelance in July: no plan, 400 in
  plan.structure.elements.find((el: { id: string }) => el.id === 'cat-freelance').cells[2] = { actual: '400', planned: '' }
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    planHandler(plan),
  )
  renderPage()
  const row = await screen.findByTestId('month-income-row-cat-freelance')
  expect(within(row).getByTestId('flow-third')).toHaveTextContent(/^—$/)
  expect(within(within(row).getByTestId('flow-third')).getByText('—')).toHaveClass('text-muted-foreground/50')
  // Salaries still expects its 2,000.00
  expect(within(screen.getByTestId('month-income-row-ie1')).getByTestId('flow-third')).toHaveTextContent(/^2,000\.00$/)
})

it('a Budget view section header folds its section, shows its sums, and shares the fold with the Plan view', async () => {
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budgetWithSavings() } })),
    planHandler(),
  )
  const user = userEvent.setup()
  renderPage()
  const header = await screen.findByTestId('month-income-header')
  await screen.findByTestId('month-income-row-cat-freelance')
  expect(header).toHaveTextContent('Planned')

  await user.click(within(header).getByRole('button', { name: 'Income' }))
  expect(screen.queryByTestId('month-income-row-cat-freelance')).toBeNull()
  expect(useBudgetPeriodStore.getState().budgetFolds.income).toBe(true)
  // folded: the section's sums take the column headings' place
  expect(screen.getByTestId('month-income-header')).toHaveTextContent('2,500.00')
  expect(screen.getByTestId('month-income-header')).not.toHaveTextContent('Planned')

  await user.click(within(screen.getByTestId('column-headers')).getByRole('button', { name: 'Expenses' }))
  expect(screen.queryByTestId('budget-folder-Essentials')).toBeNull()
  expect(useBudgetPeriodStore.getState().budgetFolds.expense).toBe(true)
})


describe('the ⋮ menus on the Budget view', () => {
  const plainHandlers = (budget: unknown = fixtureWireBudget) => [
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
    planHandler(),
  ]

  it('an expense row offers Edit, Change currency, Move to folder, and the category\'s Archive, Merge and Delete; its transactions open from Spent, not the menu', async () => {
    server.use(...plainHandlers())
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    const food = await screen.findByTestId('element-cat-food')
    // the category list says who owns Food
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.categories)).toBeTruthy())
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    const items = (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
    expect(items).toEqual(['Edit', 'Change currency', 'Move to folder…', 'Track as debt', 'Archive', 'Merge into…', 'Delete'])
  })

  it('a greyed-out action says why: Edit on another member\'s category, Delete on a folder with items', async () => {
    const budget = JSON.parse(JSON.stringify(fixtureWireBudget))
    budget.structure.elements.find((el: { id: string }) => el.id === 'cat-food').ownerUserId = 'u9'
    server.use(...plainHandlers(budget))
    const user = userEvent.setup()
    renderPage()
    const food = await screen.findByTestId('element-cat-food')
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    const item = (text: string) => async () => (await screen.findAllByRole('menuitem')).find((i) => i.textContent === text)
    expect(await item('Edit (no access)')()).toHaveAttribute('aria-disabled', 'true')
    await user.keyboard('{Escape}')

    await user.click(within(screen.getByTestId('budget-folder-Essentials')).getByRole('button', { name: 'menu Essentials' }))
    expect(await item('Delete folder (not empty)')()).toHaveAttribute('aria-disabled', 'true')
    // the menu is as wide as its longest item, not as its ⋮ button
    expect(screen.getByRole('menu')).toHaveClass('w-max')
  })

  it('a guest gets no structure actions: only Edit, and Archive, Merge and Delete, on what they own', async () => {
    const guestBudget = {
      ...fixtureWireBudget,
      meta: {
        ...fixtureWireBudget.meta,
        ownerUserId: 'u9',
        access: [
          { user: { id: 'u9', avatar: 'face:sky', name: 'Owner' }, role: 'owner', isAccepted: 1 },
          { user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'guest', isAccepted: 1 },
        ],
      },
    }
    server.use(...plainHandlers(guestBudget))
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    const food = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.categories)).toBeTruthy())
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    const items = (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
    // a category is personal: its owner manages it in any budget; debts are for those who plan
    expect(items).toEqual(['Edit', 'Archive', 'Merge into…', 'Delete'])
    // and the Expenses line has no Create folder for a guest
    expect(within(screen.getByTestId('column-headers')).queryByRole('button', { name: 'menu Expenses' })).toBeNull()
  })

  it('the Income menus offer New envelope, and it creates an income envelope in that folder', async () => {
    const plan = JSON.parse(JSON.stringify(fixtureWirePlan))
    plan.structure.folders = [...plan.structure.folders, { id: 'bf-inc', name: 'Side gigs', position: 1, side: 'income' }]
    plan.structure.elements = plan.structure.elements.map((el: { id: string }) => (el.id === 'cat-freelance' ? { ...el, folderId: 'bf-inc' } : el))
    let sent: { folderId: string | null; side?: string; name: string } | null = null
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
      planHandler(plan),
      http.post('*/api/v1/budget/create-envelope', async ({ request }) => {
        sent = (await request.json()) as typeof sent
        return HttpResponse.json({ success: true, message: '', data: { item: { id: 'env-new' } } })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    const items = async () => (await screen.findAllByRole('menuitem')).map((i) => i.textContent)

    await user.click(within(await screen.findByTestId('month-income-header')).getByRole('button', { name: 'menu Income' }))
    expect(await items()).toEqual(['Create folder', 'New envelope', 'New category'])
    await user.keyboard('{Escape}')
    await user.click(within(screen.getByTestId('month-income-folder-__no_folder__')).getByRole('button', { name: 'menu No folder' }))
    expect(await items()).toEqual(['New envelope', 'New category'])
    await user.keyboard('{Escape}')

    await user.click(within(screen.getByTestId('month-income-folder-bf-inc')).getByRole('button', { name: 'menu Side gigs' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New envelope' }))
    await user.type(await screen.findByRole('textbox', { name: 'Name' }), 'Jobs')
    await user.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(sent).toMatchObject({ name: 'Jobs', folderId: 'bf-inc', side: 'income' }))
  })

  it('a new expense envelope sends no side', async () => {
    let sent: Record<string, unknown> | null = null
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
      planHandler(fixtureWirePlan),
      http.post('*/api/v1/budget/create-envelope', async ({ request }) => {
        sent = (await request.json()) as Record<string, unknown>
        return HttpResponse.json({ success: true, message: '', data: { item: { id: 'env-new' } } })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('column-headers')).getByRole('button', { name: 'menu Expenses' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New envelope' }))
    await user.type(await screen.findByRole('textbox', { name: 'Name' }), 'Home')
    await user.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(sent).toMatchObject({ name: 'Home', folderId: null }))
    expect(sent).not.toHaveProperty('side')
  })

  it('a refused envelope save keeps the dialog open with the server\'s message under the categories', async () => {
    const message = 'A category that tracks a debt cannot go into an envelope'
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
      planHandler(fixtureWirePlan),
      http.post('*/api/v1/budget/create-envelope', () =>
        HttpResponse.json({ success: false, message: 'Validation failed', code: 400, errors: { categories: [message] } }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('column-headers')).getByRole('button', { name: 'menu Expenses' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New envelope' }))
    await user.type(await screen.findByRole('textbox', { name: 'Name' }), 'Home')
    await user.click(screen.getByRole('button', { name: 'Create' }))
    expect(await screen.findByTestId('envelope-server-error')).toHaveTextContent(message)
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('Home')
  })

  it('Create folder from Income creates an income folder, listed under Income while still empty', async () => {
    let created: { id: string; name: string; side?: string } | null = null
    const folderWire = () => (created ? [{ id: created.id, name: created.name, position: 9, side: created.side }] : [])
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      // get-budget leaves income folders out; the plan reports every folder with its side
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
      http.get('*/api/v1/budget/get-budget-plan', () => {
        const plan = JSON.parse(JSON.stringify(fixtureWirePlan))
        plan.structure.folders = [...plan.structure.folders, ...folderWire()]
        return HttpResponse.json({ success: true, message: '', data: { item: plan } })
      }),
      http.post('*/api/v1/budget/create-folder', async ({ request }) => {
        const body = (await request.json()) as { id: string; name: string; side?: string }
        created = { id: body.id, name: body.name, side: body.side }
        return HttpResponse.json({ success: true, message: '', data: { item: folderWire()[0] } })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    const header = await screen.findByTestId('month-income-header')
    await user.click(within(header).getByRole('button', { name: 'menu Income' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Create folder' }))
    await user.type(await screen.findByRole('textbox', { name: 'Folder name' }), 'Side gigs')
    await user.click(screen.getByRole('button', { name: 'Create' }))

    await waitFor(() => expect(created?.side).toBe('income'))
    const folder = await screen.findByTestId(`month-income-folder-${created!.id}`)
    expect(folder).toHaveTextContent('Side gigs')
    expect(screen.queryByTestId('budget-folder-Side gigs')).toBeNull()

    // an income row may move there; the expense folders are not offered
    await user.click(within(screen.getByTestId('month-income-row-cat-freelance')).getByRole('button', { name: 'menu Freelance' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Move to folder…' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('button', { name: 'Side gigs' })).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Essentials' })).toBeNull()
  })
})

describe('managing categories, tags and accounts from the ⋮ menus', () => {
  const setup = (budget: unknown = fixtureWireBudget) => {
    const calls: { path: string; body: Record<string, unknown> }[] = []
    const record = (path: string) =>
      http.post(`*${path}`, async ({ request }) => {
        calls.push({ path, body: (await request.json()) as Record<string, unknown> })
        const data = path.endsWith('create-category')
          ? { item: { id: 'cat-new', ownerUserId: 'u1', name: 'Gym', position: 9, type: 'expense', icon: 'x', isArchived: 0, createdAt: '', updatedAt: '' } }
          : path.endsWith('create-tag')
            ? { item: { id: 'tag-new', ownerUserId: 'u1', name: 'Wedding', position: 9, icon: 'tag', isArchived: 0, createdAt: '', updatedAt: '' } }
            : {}
        return HttpResponse.json({ success: true, message: '', data })
      })
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: budget } })),
      planHandler(fixtureWirePlan),
      record('/api/v1/category/create-category'),
      record('/api/v1/tag/create-tag'),
      record('/api/v1/category/archive-category'),
      record('/api/v1/category/delete-category'),
      record('/api/v1/budget/move-element'),
      record('/api/v1/budget/add-account'),
    )
    return calls
  }

  it('New category in a folder creates an expense category there', async () => {
    const calls = setup()
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('budget-folder-Essentials')).getByRole('button', { name: 'menu Essentials' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New category' }))
    // the type is the section's: no income/expense switch
    expect(screen.queryByRole('radiogroup', { name: 'type' })).toBeNull()
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Gym')
    await user.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(calls.map((c) => c.path)).toEqual(['/api/v1/category/create-category', '/api/v1/budget/move-element']))
    expect(calls[0].body).toMatchObject({ name: 'Gym', type: 'expense' })
    expect(calls[1].body).toMatchObject({ budgetId: 'b1', id: 'cat-new', folderId: 'bf1', afterId: null })
  })

  it('New tag in a folder creates a tag there', async () => {
    const calls = setup()
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('budget-folder-Essentials')).getByRole('button', { name: 'menu Essentials' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New tag' }))
    // a budget line can only be a tag: no tag/label choice
    const dialog = await screen.findByRole('dialog', { name: 'New tag' })
    expect(within(dialog).queryByRole('radiogroup')).toBeNull()
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Wedding')
    await user.click(within(dialog).getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(calls.map((c) => c.path)).toEqual(['/api/v1/tag/create-tag', '/api/v1/budget/move-element']))
    expect(calls[0].body).toMatchObject({ name: 'Wedding' })
    expect(calls[1].body).toMatchObject({ budgetId: 'b1', id: 'tag-new', folderId: 'bf1', afterId: null })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TAG_CREATE)
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New tag' })).toBeNull())
  })

  it('New tag from the Expenses section and No folder lands outside any folder', async () => {
    const calls = setup()
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('column-headers')).getByRole('button', { name: 'menu Expenses' }))
    expect((await screen.findAllByRole('menuitem')).map((i) => i.textContent)).toEqual(['Create folder', 'New envelope', 'New category', 'New tag'])
    await user.click(screen.getByRole('menuitem', { name: 'New tag' }))
    const dialog = await screen.findByRole('dialog', { name: 'New tag' })
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Wedding')
    await user.click(within(dialog).getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(calls.map((c) => c.path)).toEqual(['/api/v1/tag/create-tag', '/api/v1/budget/move-element']))
    expect(calls[1].body).toMatchObject({ budgetId: 'b1', id: 'tag-new', folderId: null, afterId: null })
  })

  it('a tag name the server refuses keeps the dialog open with its message, and places nothing', async () => {
    const calls = setup()
    server.use(
      http.post('*/api/v1/tag/create-tag', () =>
        HttpResponse.json({ success: false, message: 'Tag already exists', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('budget-folder-Essentials')).getByRole('button', { name: 'menu Essentials' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New tag' }))
    const dialog = await screen.findByRole('dialog', { name: 'New tag' })
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Wedding')
    await user.click(within(dialog).getByRole('button', { name: 'Create' }))
    expect(await within(dialog).findByText('Tag already exists')).toBeInTheDocument()
    expect(calls.map((c) => c.path)).not.toContain('/api/v1/budget/move-element')
  })

  it('Archive and Delete act on the category behind the row', async () => {
    const calls = setup()
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    const food = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.categories)).toBeTruthy())
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Archive' }))
    await waitFor(() => expect(calls.map((c) => c.path)).toContain('/api/v1/category/archive-category'))
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(calls.find((c) => c.path === '/api/v1/category/delete-category')?.body).toMatchObject({ id: 'cat-food' }))
  })

  it('another member\'s category shows the actions greyed out, saying why', async () => {
    const budget = JSON.parse(JSON.stringify(fixtureWireBudget))
    budget.structure.elements.find((el: { id: string }) => el.id === 'cat-food').ownerUserId = 'u9'
    setup(budget)
    server.use(
      http.get('*/api/v1/category/get-category-list', () =>
        HttpResponse.json({ success: true, message: '', data: { items: fixtureCategories.map((c) => (c.id === 'cat-food' ? { ...c, ownerUserId: 'u9' } : c)) } }),
      ),
    )
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    const food = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.categories)).toBeTruthy())
    await user.click(within(food).getByRole('button', { name: 'menu Food' }))
    const texts = (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
    expect(texts).toEqual(expect.arrayContaining(['Archive (no access)', 'Merge into… (no access)', 'Delete (no access)']))
  })

  it('a category inside an envelope has its own menu', async () => {
    setup()
    useBudgetPeriodStore.setState({ unfoldedElements: { 'env-1': true }, foldBudgetId: 'b1' })
    const user = userEvent.setup()
    renderPage()
    const rent = await screen.findByTestId('child-cat-rent')
    await user.click(within(rent).getByRole('button', { name: 'menu Rent' }))
    const items = (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
    expect(items[0]).toBe('Edit')
    expect(items.some((i) => i?.startsWith('Merge into…'))).toBe(true)
  })

  it('New account on the Savings line opens the account dialog, and the new account joins as savings', async () => {
    const budget = JSON.parse(JSON.stringify(fixtureWireBudget))
    budget.structure.savings = [{ id: 'acc-s1', type: 5, name: 'Rainy day', icon: 'savings', currencyId: 'cur-usd', ownerUserId: 'u1', isArchived: 0, position: 0, budgeted: '0', spent: '0', available: '0' }]
    const calls = setup(budget)
    const user = userEvent.setup()
    renderPage()
    await user.click(within(await screen.findByTestId('month-savings')).getByRole('button', { name: 'menu Savings' }))
    await user.click(await screen.findByRole('menuitem', { name: 'New account' }))
    const params = useUiStore.getState().accountModal
    expect(params?.account).toBeUndefined()
    act(() => params!.onCreated!({ id: 'acc-new' } as never))
    await waitFor(() => expect(calls.find((c) => c.path === '/api/v1/budget/add-account')?.body).toEqual({ id: 'b1', accountId: 'acc-new', isSavings: true }))
  })
})

describe('upcoming recurring as a plan hint', () => {
  const hintBudget = () => {
    const budget = budgetWithSavings()
    Object.assign(budget.structure.elements.find((el: { id: string }) => el.id === 'cat-food'), { budgeted: '0', isBudgeted: 0, spent: '0', available: '0', budgetSpent: '0', upcoming: '650' })
    Object.assign(budget.structure.savings[0], { budgeted: '0', isBudgeted: 0, spent: '0', available: '0', upcoming: '300' })
    return budget
  }
  const hintPlan = () => {
    const plan = JSON.parse(JSON.stringify(fixtureWirePlan))
    const salaries = plan.structure.elements.find((el: { id: string }) => el.id === 'ie1')
    salaries.cells[2] = { actual: '0', planned: '', upcoming: '1500' }
    return plan
  }

  it('the inline editors show no suggestion and open on an empty input', async () => {
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: hintBudget() } })),
      planHandler(hintPlan()),
    )
    const user = userEvent.setup()
    renderPage()
    const food = await screen.findByTestId('element-cat-food')
    const trigger = within(food).getByRole('button', { name: 'limit Food' })
    // no plan reads as a dash, never as 0
    expect(trigger).toHaveTextContent(/^—$/)
    expect(trigger).not.toHaveClass('italic')

    const savings = within(screen.getByTestId('month-savings-row-acc-s1')).getByRole('button', { name: 'limit Rainy day' })
    expect(savings).toHaveTextContent(/^—$/)
    expect(savings).not.toHaveClass('italic')

    const salaries = await waitFor(() => within(screen.getByTestId('month-income-row-ie1')).getByRole('button', { name: 'limit Salaries' }))
    expect(salaries).toHaveTextContent(/^—$/)
    expect(salaries).not.toHaveClass('italic')

    await user.click(trigger)
    expect(await screen.findByLabelText('Budget')).toHaveValue('')
  })
})

describe('a budget whose months start on the 28th', () => {
  const shifted = { ...fixtureWireBudget, meta: { ...fixtureWireBudget.meta, periodStartDay: 28 } }

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 9, 5, 12))
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens on the period holding today and shows its dates', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    const dates: string[] = []
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', ({ request }) => {
        dates.push(new URL(request.url).searchParams.get('date') ?? '')
        return HttpResponse.json({ success: true, message: '', data: { item: shifted } })
      }),
    )
    renderPage()
    await waitFor(() => expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01'))
    expect(await screen.findByRole('tab', { selected: true, name: 'September, Sep 28 – Oct 27' })).toBeInTheDocument()
    await expectSelectedDates('Sep 28 – Oct 27')
    // only the selected month shows its dates, none sit at the end of the line; the others name theirs
    expect(within(screen.getByRole('tab', { name: 'October, Oct 28 – Nov 27' })).queryByTestId('period-strip-dates')).toBeNull()
    expect(screen.getByRole('tablist', { name: 'period' }).nextElementSibling).toBeNull()
    await waitFor(() => expect(dates).toContain('2026-09-01'))
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.BUDGET_CHANGE_DATE)
  })

  // the list already names the day: the page asks for the adopted period only, so a
  // cold open on 5 October never fetches (and flashes) October first
  it('requests only the adopted period when the budget list carries the day', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null, periodFollowedFor: null })
    const dates: string[] = []
    const planFrom: string[] = []
    server.use(
      ...coreHandlers({ user: userWithBudget, budgets: fixtureBudgets.map((b) => (b.id === 'b1' ? { ...b, periodStartDay: 28 } : b)) }),
      http.get('*/api/v1/budget/get-budget', ({ request }) => {
        dates.push(new URL(request.url).searchParams.get('date') ?? '')
        return HttpResponse.json({ success: true, message: '', data: { item: shifted } })
      }),
      http.get('*/api/v1/budget/get-budget-plan', ({ request }) => {
        planFrom.push(new URL(request.url).searchParams.get('from') ?? '')
        return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureWirePlan, meta: shifted.meta } } })
      }),
    )
    renderPage()
    await expectSelectedDates('Sep 28 – Oct 27')
    expect(dates).toEqual(['2026-09-01'])
    await waitFor(() => expect(planFrom.length).toBeGreaterThan(0))
    expect(new Set(planFrom).size).toBe(1)
  })

  // the adopted September belongs to the day-28 budget: switching the default to a
  // calendar-month budget holds its fetches until the default is back on October
  it('a switch to a budget with another day requests only its own current period', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null, periodFollowedFor: null })
    const requested: string[] = []
    server.use(
      ...coreHandlers({ user: userWithBudget, budgets: fixtureBudgets.map((b) => (b.id === 'b1' ? { ...b, periodStartDay: 28 } : b)) }),
      http.get('*/api/v1/budget/get-budget', ({ request }) => {
        const url = new URL(request.url)
        const id = url.searchParams.get('id') ?? ''
        requested.push(`budget ${id} ${url.searchParams.get('date') ?? ''}`)
        const item = id === 'b1' ? shifted : { ...fixtureWireBudget, meta: { ...fixtureWireBudget.meta, id } }
        return HttpResponse.json({ success: true, message: '', data: { item } })
      }),
      http.get('*/api/v1/budget/get-comment-list', ({ request }) => {
        const url = new URL(request.url)
        requested.push(`comments ${url.searchParams.get('budgetId') ?? ''} ${url.searchParams.get('from') ?? ''}`)
        return HttpResponse.json({ success: true, message: '', data: { items: [], truncated: false } })
      }),
    )
    const { queryClient } = renderPage()
    await expectSelectedDates('Sep 28 – Oct 27')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')

    act(() => {
      queryClient.setQueryData(queryKeys.user, {
        ...userWithBudget,
        options: userWithBudget.options.map((o) => (o.name === 'budget' ? { ...o, value: 'b2' } : o)),
      })
    })
    await waitFor(() => expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01'))
    await waitFor(() => expect(requested).toContain('budget b2 2026-10-01'))
    await waitFor(() => expect(requested).toContain('comments b2 2026-10-01'))
    expect(requested.filter((r) => r.includes(' b2 ') && !r.endsWith('2026-10-01'))).toEqual([])
    expect(screen.queryAllByTestId('period-strip-dates')).toHaveLength(0)
  })

  // a failing budget list must not hold the page through its retries: the budget's
  // own meta then picks the period
  it('does not wait for a failing budget list to retry', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null, periodFollowedFor: null })
    const requested: string[] = []
    server.use(
      http.get('*/api/v1/budget/get-budget-list', () => {
        requested.push('list')
        return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      }),
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', ({ request }) => {
        requested.push(`budget ${new URL(request.url).searchParams.get('date') ?? ''}`)
        return HttpResponse.json({ success: true, message: '', data: { item: shifted } })
      }),
    )
    // the app's three attempts, spaced far beyond the test's patience
    renderPage('/budget', (qc) => qc.setQueryDefaults(queryKeys.budgets, { retry: 3, retryDelay: 60_000 }))
    await waitFor(() => expect(requested.some((r) => r.startsWith('budget '))).toBe(true))
    expect(requested.filter((r) => r === 'list')).toHaveLength(1)
    await expectSelectedDates('Sep 28 – Oct 27')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
  })

  // a budget list that never answers must not hold the page forever
  it('does not wait for a stalled budget list', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null, periodFollowedFor: null })
    const requested: string[] = []
    server.use(
      http.get('*/api/v1/budget/get-budget-list', () => new Promise<never>(() => {})),
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', ({ request }) => {
        requested.push(`budget ${new URL(request.url).searchParams.get('date') ?? ''}`)
        return HttpResponse.json({ success: true, message: '', data: { item: shifted } })
      }),
    )
    renderPage()
    await waitFor(() => expect(requested.some((r) => r.startsWith('budget '))).toBe(true), { timeout: 10_000 })
    await expectSelectedDates('Sep 28 – Oct 27')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
  })

  it('keeps a month the user picked', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: true, adoptedPeriod: null })
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: shifted } })),
    )
    renderPage()
    await expectSelectedDates('Oct 28 – Nov 27')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('a calendar-month budget shows no dates', async () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
    )
    renderPage()
    expect(await screen.findByTestId('budget-folder-Essentials')).toBeInTheDocument()
    expect(screen.queryAllByTestId('period-strip-dates')).toHaveLength(0)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })
})

describe('offline', () => {
  const goOffline = () => {
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
  }
  const budgetHandlers = () =>
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: true, message: '', data: { item: fixtureWireBudget } })),
      planHandler(),
    )

  it('a month never loaded on this device says so instead of an endless loader; the strip stays usable', async () => {
    budgetHandlers()
    renderPage()
    await screen.findByTestId('element-cat-food')
    goOffline()
    act(() => useBudgetPeriodStore.setState({ selectedDate: '2026-06-01' }))
    const state = await screen.findByTestId('offline-unavailable')
    expect(state).toHaveTextContent("This data isn't available without an internet connection.")
    expect(screen.queryByTestId('budget-loading')).toBeNull()
    expect(screen.getByRole('tablist', { name: 'period' })).toBeInTheDocument()
    // a month the device has comes back at once
    act(() => useBudgetPeriodStore.setState({ selectedDate: '2026-07-01' }))
    expect(await screen.findByTestId('element-cat-food')).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('opening the page offline on a month never loaded shows the offline state, not the cold loader and its log-out escape', async () => {
    budgetHandlers()
    const { router } = renderPage()
    await screen.findByTestId('element-cat-food')
    goOffline()
    await act(() => router.navigate('/settings/budgets'))
    act(() => useBudgetPeriodStore.setState({ selectedDate: '2026-06-01' }))
    await act(() => router.navigate('/budget'))
    const state = await screen.findByTestId('offline-unavailable')
    expect(state).toHaveTextContent("This data isn't available without an internet connection.")
    expect(screen.queryByTestId('budget-loading')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Log out' })).toBeNull()
    // the header and the month strip come from the cached budget list, so a
    // month the device has is one tap away
    expect(screen.getByRole('heading', { name: 'Main budget' })).toBeInTheDocument()
    const strip = screen.getByRole('tablist', { name: 'period' })
    expect(within(strip).getByRole('tab', { selected: true })).toHaveTextContent(/Jun/)
    expect(screen.getByRole('tab', { name: 'Budget' })).toBeInTheDocument()
    act(() => useBudgetPeriodStore.setState({ selectedDate: '2026-07-01' }))
    expect(await screen.findByTestId('element-cat-food')).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('opening the page offline on a month never loaded, with the budget list not cached either, keeps the bare offline state', async () => {
    budgetHandlers()
    const { router, queryClient } = renderPage()
    await screen.findByTestId('element-cat-food')
    goOffline()
    await act(() => router.navigate('/settings/budgets'))
    queryClient.removeQueries({ queryKey: queryKeys.budgets })
    act(() => useBudgetPeriodStore.setState({ selectedDate: '2026-06-01' }))
    await act(() => router.navigate('/budget'))
    expect(await screen.findByTestId('offline-unavailable')).toHaveTextContent("This data isn't available without an internet connection.")
    expect(screen.queryByRole('tablist', { name: 'period' })).toBeNull()
  })

  it('a user with no default budget sees the no-budget screen offline, not the offline state', async () => {
    server.use(...coreHandlers())
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    renderPage('/budget', (qc) => {
      qc.setQueryData(queryKeys.user, fixtureUser)
      qc.setQueryData(queryKeys.budgets, [])
    })
    expect(await screen.findByTestId('budget-empty')).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('the Plan: months never loaded on this device say so, and the arrows still lead back', async () => {
    budgetHandlers()
    const user = userEvent.setup()
    renderPage('/plan')
    await screen.findByTestId('plan-month-header')
    goOffline()
    await user.click(screen.getByRole('button', { name: 'Scroll to later months' }))
    const state = await screen.findByTestId('offline-unavailable')
    expect(state).toHaveTextContent("This data isn't available without an internet connection.")
    await user.click(screen.getByRole('button', { name: 'Scroll to earlier months' }))
    expect(await screen.findByTestId('plan-month-header')).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('a server error while online keeps the retryable error', async () => {
    server.use(
      ...coreHandlers({ user: userWithBudget }),
      http.get('*/api/v1/budget/get-budget', () => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })),
    )
    renderPage()
    expect(await screen.findByTestId('budget-error')).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('the inline limit editor stays enabled', async () => {
    budgetHandlers()
    const user = userEvent.setup()
    renderPage()
    await screen.findByTestId('element-cat-food')
    goOffline()
    await act(async () => {})
    const limit = within(await screen.findByTestId('element-cat-food')).getByRole('button', { name: 'limit Food' })
    expect(limit).toBeEnabled()
    await user.click(limit)
    expect(await screen.findByLabelText('Budget')).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  it('a non-limit line menu item is disabled, saying why', async () => {
    budgetHandlers()
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(queryClient.getQueryData(queryKeys.categories)).toBeTruthy())
    goOffline()
    await act(async () => {})
    await user.click(within(await screen.findByTestId('element-cat-food')).getByRole('button', { name: 'menu Food' }))
    const change = (await screen.findAllByRole('menuitem')).find((i) => i.textContent?.startsWith('Change currency'))
    expect(change).toHaveAttribute('aria-disabled', 'true')
    expect(change).toHaveTextContent('No connection')
  })

  it('structure controls are off: Configure and the drag grips are disabled, the rows stay', async () => {
    budgetHandlers()
    renderPage()
    await screen.findByTestId('element-cat-food')
    const grips = () => screen.getAllByRole('button', { name: /^move / })
    expect(grips().length).toBeGreaterThan(0)
    grips().forEach((g) => expect(g).toBeEnabled())
    goOffline()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Configure' })).toBeDisabled())
    await waitFor(() => grips().forEach((g) => expect(g).toBeDisabled()))
  })

  it('an open limit editor survives the connection dropping: the typed value stays and saving queues it', async () => {
    const { getOps, loadPendingWrites, resetPendingWritesForTests } = await import('@/features/pendingWrites/store')
    resetPendingWritesForTests()
    await loadPendingWrites('u1')
    onTestFinished(() => resetPendingWritesForTests())
    budgetHandlers()
    const user = userEvent.setup()
    // the app's client sends writes offline into the queue instead of pausing them
    renderPage('/budget', (qc) => qc.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false, networkMode: 'always' } }))
    const food = await screen.findByTestId('element-cat-food')
    await user.click(within(food).getByRole('button', { name: 'limit Food' }))
    const input = await screen.findByLabelText('Budget')
    await user.clear(input)
    await user.type(input, '321')
    goOffline()
    await act(async () => {})
    expect(screen.getByLabelText('Budget')).toHaveValue('321')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByLabelText('Budget')).toBeNull())
    await waitFor(() => expect(getOps().some((op) => op.kind === 'limit' && op.amount === '321')).toBe(true))
  })
})
