import { onlineManager } from '@tanstack/react-query'
import type { ReactElement } from 'react'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureOwner, fixtureUser } from '@/test/fixtures'
import { formatDateTime } from '@/lib/datetime'
import { removeToken, setToken } from '@/lib/storage'
import { InboxButton } from './InboxButton'
import { InboxPage } from './InboxPage'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))

const queued = (over: Record<string, unknown> = {}) => ({
  linkId: 'l1', sourceId: 's1', externalAccountId: 'Apple Card', accountId: '', payee: 'Blue Bottle', amount: '12.5',
  currency: 'USD', type: 'expense', postedAt: '2026-08-20 10:42:03', reason: 'unmapped', ...over,
})
const failedEvent = { eventId: 'e9', sourceId: 's1', receivedAt: '2026-08-21 08:00:00', error: 'amount: This value should not be blank.', payload: '{"account":"Apple Card","amount":""}' }
const syncProblemSource = (over: Record<string, unknown> = {}) => ({
  id: 's2', provider: 'simplefin', name: 'Bank', status: 'active', createdAt: '2026-08-01 00:00:00',
  lastSyncedAt: '', lastRunStatus: 'failed', lastRunAt: '2026-09-29 09:14:00', lastRunError: 'token expired',
  lastRunErrorAccountId: '', credentialCiphertext: '', cards: [], ...over,
})

function renderInbox(extraRoutes: { path: string; element: ReactElement }[] = []) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/inbox', element: <InboxPage /> }, ...extraRoutes],
    { initialEntries: ['/inbox'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

const pendingOwner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
const pendingBudget = {
  id: 'b-pending', ownerUserId: 'u2', name: 'Shared budget', startedAt: '2026-01-01 00:00:00', currencyId: 'cur-usd',
  access: [
    { user: pendingOwner, role: 'owner', isAccepted: 1 },
    { user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'admin', isAccepted: 0 },
  ],
}
const acceptedBudget = {
  ...pendingBudget,
  access: [pendingBudget.access[0], { ...pendingBudget.access[1], isAccepted: 1 }],
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('renders the sections in a fixed order: To review, Sync problems, Failed imports, Skipped', async () => {
  server.use(...coreHandlers({
    importSources: [syncProblemSource()],
    importQueue: { queued: [queued()], skipped: [queued({ linkId: 'l2' })], failed: [failedEvent] },
  }))
  renderInbox()
  await screen.findByText('Bank (legacy) sync failed')
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
  expect(headings).toEqual(['To review', 'Sync problems', 'Failed imports', 'Skipped (1)'])
})

it('does not render empty sections', async () => {
  server.use(...coreHandlers({ importQueue: { queued: [queued()], skipped: [], failed: [] } }))
  renderInbox()
  expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
  expect(screen.queryByText('Failed imports')).toBeNull()
  expect(screen.queryByText('Sync problems')).toBeNull()
})

it('shows All caught up only once the queue has resolved, and not before', async () => {
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/import/get-queued-event-list', async () => {
    await delay(50)
    return HttpResponse.json({ success: true, message: '', data: { queued: [], skipped: [], failed: [] } })
  }))
  renderInbox()
  expect(screen.queryByText('All caught up')).toBeNull()
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
})

it('does not show All caught up while the connections are loading; a marked connection then shows its notice', async () => {
  let release: () => void = () => {}
  const held = new Promise<void>((resolve) => {
    release = resolve
  })
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/connection/get-connection-list', async () => {
    await held
    return HttpResponse.json({ success: true, message: '', data: { items: [{
      user: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, accessLevel: 'full', accessUntil: '', createdAt: '',
      sharedAccounts: [], deletionMarkedAt: '2026-11-20 09:30:15',
    }] } })
  }))
  renderInbox()
  // every other request settles; the connections one is still pending
  await new Promise((r) => setTimeout(r, 100))
  expect(screen.queryByText('All caught up')).toBeNull()
  release()
  expect(await screen.findByText(/Partner's data is scheduled for deletion/)).toBeInTheDocument()
  expect(screen.queryByText('All caught up')).toBeNull()
})

it('keeps the skipped list collapsed until its header is toggled', async () => {
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [queued()], failed: [] } }))
  renderInbox()
  const toggle = await screen.findByRole('button', { name: 'Skipped (1)' })
  expect(screen.queryByRole('button', { name: 'Restore Blue Bottle' })).toBeNull()
  const user = userEvent.setup()
  await user.click(toggle)
  expect(await screen.findByRole('button', { name: 'Restore Blue Bottle' })).toBeInTheDocument()
})

it('does not show All caught up next to the error when a background refetch fails on an empty cached queue', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] } }))
  const router = createMemoryRouter([{ path: '/inbox', element: <InboxPage /> }], { initialEntries: ['/inbox'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('All caught up')).toBeInTheDocument()

  server.use(http.get('*/api/v1/import/get-queued-event-list', () =>
    HttpResponse.json({ success: false, message: 'Something went wrong. Please try again.', code: 500, errors: {} }, { status: 500 })))
  await queryClient.refetchQueries({ queryKey: ['importQueue'] })

  await screen.findByText('Something went wrong. Please try again.')
  expect(screen.queryByText('All caught up')).toBeNull()
})

it('shows the generic error with a working retry when the queue fails to load', async () => {
  let calls = 0
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/import/get-queued-event-list', () => {
    calls += 1
    return HttpResponse.json({ success: false, message: 'Something went wrong. Please try again.', code: 500, errors: {} }, { status: 500 })
  }))
  renderInbox()
  expect(await screen.findByText('Something went wrong. Please try again.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  expect(screen.queryByText('All caught up')).toBeNull()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(calls).toBeGreaterThanOrEqual(2))
})

it('shows the error and Retry (never blank, never All caught up) when the source list fails with an empty queue', async () => {
  let sourceCalls = 0
  let queueCalls = 0
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] } }))
  server.use(
    http.get('*/api/v1/import/get-source-list', () => {
      sourceCalls += 1
      return HttpResponse.json({ success: false, message: 'Something went wrong. Please try again.', code: 500, errors: {} }, { status: 500 })
    }),
    http.get('*/api/v1/import/get-queued-event-list', () => {
      queueCalls += 1
      return HttpResponse.json({ success: true, message: '', data: { queued: [], skipped: [], failed: [] } })
    }),
  )
  renderInbox()
  expect(await screen.findByText('Something went wrong. Please try again.')).toBeInTheDocument()
  expect(screen.queryByText('All caught up')).toBeNull()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(sourceCalls).toBeGreaterThanOrEqual(2))
  await waitFor(() => expect(queueCalls).toBeGreaterThanOrEqual(2))
})

it('keeps a cached queued row visible alongside the error notice when a background refetch fails', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  server.use(...coreHandlers({ importQueue: { queued: [queued()], skipped: [], failed: [] } }))
  const router = createMemoryRouter([{ path: '/inbox', element: <InboxPage /> }], { initialEntries: ['/inbox'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()

  server.use(http.get('*/api/v1/import/get-queued-event-list', () =>
    HttpResponse.json({ success: false, message: 'Something went wrong. Please try again.', code: 500, errors: {} }, { status: 500 })))
  await queryClient.refetchQueries({ queryKey: ['importQueue'] })

  await screen.findByText('Something went wrong. Please try again.')
  expect(screen.getByText('Blue Bottle')).toBeInTheDocument()
})

it('a failed sync problem links to SimpleFIN settings and shows the run error', async () => {
  server.use(...coreHandlers({ importSources: [syncProblemSource()] }))
  renderInbox()
  expect(await screen.findByText('Bank (legacy) sync failed')).toBeInTheDocument()
  expect(screen.getByText('token expired')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /Bank \(legacy\) sync failed/ })).toHaveAttribute('href', '/settings/simplefin')
})

it('a failed bridge sync is a sync problem', async () => {
  server.use(...coreHandlers({
    importSources: [syncProblemSource({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank' })],
    importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }],
  }))
  renderInbox()
  expect(await screen.findByText('Monobank sync failed')).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Sync problems' })).toBeInTheDocument()
})

it("its link opens the bridge's page and its title uses the bridge's current name", async () => {
  server.use(...coreHandlers({
    importSources: [syncProblemSource({ id: 'sm', provider: 'bridge:monobank', name: 'Old Monobank', lastRunStatus: 'partial' })],
    importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }],
  }))
  renderInbox()
  // until the bridge list is in, the row goes by the stored name and leads to Settings
  await waitFor(() => expect(screen.getByRole('link', { name: /^Monobank synced with errors/ })).toHaveAttribute('href', '/settings/bridges/monobank'))
  expect(screen.queryByText(/Old Monobank/)).toBeNull()
})

it('a sync problem of a bridge that is not listed links to Settings under its stored name', async () => {
  server.use(...coreHandlers({ importSources: [syncProblemSource({ id: 'sc', provider: 'bridge:citybank', name: 'Citybank' })] }))
  renderInbox()
  expect(await screen.findByRole('link', { name: /Citybank sync failed/ })).toHaveAttribute('href', '/settings')
})

it('an Apple Wallet partial run is still not a sync problem', async () => {
  server.use(...coreHandlers({ importSources: [syncProblemSource({ provider: 'apple-wallet', name: 'iPhone', lastRunStatus: 'partial' })] }))
  renderInbox()
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
  expect(screen.queryByText(/iPhone synced with errors/)).toBeNull()
})

it('a per-account run error names the card by its external name', async () => {
  server.use(...coreHandlers({
    importSources: [syncProblemSource({
      lastRunError: 'Import failed for this account',
      lastRunErrorAccountId: 'acct-9',
      cards: [{ externalAccountId: 'acct-9', externalName: 'Chase Checking', externalCurrency: '', state: 'mapped', accountId: 'a1', queuedCount: 0, tapCount: 1, lastSeenAt: '' }],
    })],
  }))
  renderInbox()
  expect(await screen.findByText('Chase Checking: Import failed for this account')).toBeInTheDocument()
})

it('a per-account run error reads as an unnamed account when the card is unknown', async () => {
  server.use(...coreHandlers({
    importSources: [syncProblemSource({ lastRunError: 'Import failed for this account', lastRunErrorAccountId: 'acct-9', cards: [] })],
  }))
  renderInbox()
  expect(await screen.findByText('Unnamed account ct-9: Import failed for this account')).toBeInTheDocument()
})

it("a failed sync's reason is shown in the user's words, naming the source once", async () => {
  server.use(...coreHandlers({
    importSources: [
      syncProblemSource({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', lastRunError: 'The provider could not be reached', lastRunErrorCode: 'import.provider_unavailable' }),
      syncProblemSource({ lastRunError: 'The saved connection is not valid', lastRunErrorCode: 'import.access_url_invalid' }),
    ],
    importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }],
  }))
  renderInbox()
  expect(await screen.findByText('Monobank could not be reached. Try again in a few minutes.')).toBeInTheDocument()
  // a credential that no longer works says the source needs connecting again
  expect(screen.getByText('The saved SimpleFIN connection is not valid. Reconnect SimpleFIN with a new setup token.')).toBeInTheDocument()
  expect(screen.queryByText('The provider could not be reached')).toBeNull()
})

it('a failed sync that kept no reason says the sync did not finish', async () => {
  server.use(...coreHandlers({ importSources: [syncProblemSource({ lastRunError: '' })] }))
  renderInbox()
  expect(await screen.findByText('Bank (legacy) sync failed')).toBeInTheDocument()
  expect(screen.getByText('The sync did not finish.')).toBeInTheDocument()
})

it('a partial sync problem is worded differently', async () => {
  server.use(...coreHandlers({ importSources: [syncProblemSource({ lastRunStatus: 'partial' })] }))
  renderInbox()
  expect(await screen.findByText('Bank (legacy) synced with errors')).toBeInTheDocument()
})

it('puts Sharing last, after To review, and accepting a budget invite drops it, navigates to the budget page, and lowers the Inbox count', async () => {
  let budgetListCalls = 0
  server.use(...coreHandlers({ importQueue: { queued: [queued()], skipped: [], failed: [] } }))
  server.use(
    http.get('*/api/v1/budget/get-budget-list', () => {
      budgetListCalls += 1
      return HttpResponse.json({ success: true, message: '', data: { items: [budgetListCalls === 1 ? pendingBudget : acceptedBudget] } })
    }),
    http.post('*/api/v1/budget/accept-access', async () =>
      HttpResponse.json({ success: true, message: '', data: { items: [acceptedBudget] } }),
    ),
    http.post('*/api/v1/user/update-budget', async () =>
      HttpResponse.json({ success: true, message: '', data: { user: { id: 'u1', name: 'Ada', avatar: 'face:emerald', options: [] } } }),
    ),
  )
  // InboxButton is mounted in a layout wrapping both routes so it survives
  // the post-accept navigation away from InboxPage, letting the badge count
  // be observed both before and after the mutation clears the invite.
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      {
        element: (
          <div>
            <InboxButton variant="row" />
            <Outlet />
          </div>
        ),
        children: [
          { path: '/inbox', element: <InboxPage /> },
          { path: '/budget', element: <div>BUDGET PAGE</div> },
        ],
      },
    ],
    { initialEntries: ['/inbox'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )

  await screen.findByText('Blue Bottle')
  await screen.findByText('Partner invited you')
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
  expect(headings).toEqual(['To review', 'Sharing'])
  await waitFor(() => expect(screen.getByTestId('inbox-badge')).toHaveTextContent('2'))

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  expect(await screen.findByText('BUDGET PAGE')).toBeInTheDocument()

  expect(screen.queryByText('Partner invited you')).toBeNull()
  await waitFor(() => expect(screen.getByTestId('inbox-badge')).toHaveTextContent('1'))
})

it('shows only the Sharing section when there is a pending invite and no imports', async () => {
  server.use(...coreHandlers({ budgets: [pendingBudget] }))
  renderInbox()
  expect(await screen.findByText('Partner invited you')).toBeInTheDocument()
  expect(screen.queryByText('To review')).toBeNull()
  expect(screen.queryByText('Failed imports')).toBeNull()
  expect(screen.queryByText('Sync problems')).toBeNull()
  expect(screen.queryByText('All caught up')).toBeNull()
})

it('the Apps section is last', async () => {
  const appId = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
  window.econumoConfig = { IMPORT_SIMPLEFIN: true, APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  try {
    server.use(...coreHandlers({ budgets: [pendingBudget], importQueue: { queued: [queued()], skipped: [], failed: [] } }))
    server.use(http.get('*/api/v1/apps/get-app-notification-list', () => HttpResponse.json({
      success: true, message: '', data: {
        items: [{ id: 'an1', appId, text: 'Rent is due', path: '', expiresAt: '2099-12-20 10:00:00' }],
        apps: { [appId]: { name: 'Notes', logo: '', icon: 'note' } },
      },
    })))
    renderInbox()
    await screen.findByText('Partner invited you')
    await screen.findByText('Rent is due')
    const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
    expect(headings).toEqual(['To review', 'Sharing', 'Apps'])
  } finally {
    removeToken()
  }
})

describe('All caught up waits for the app notice list', () => {
  const appId = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
  const list = (n: number) => ({
    items: Array.from({ length: n }, (_, i) => ({ id: `an${i}`, appId, text: 'Rent is due', path: '', expiresAt: '2099-12-20 10:00:00' })),
    apps: { [appId]: { name: 'Notes', logo: '', icon: 'note' } },
  })

  beforeEach(() => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true, APPS: true, MCP_URL: window.location.origin + '/mcp' }
    setToken('t1', 'u1')
    server.use(...coreHandlers())
    server.use(http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  })

  afterEach(() => removeToken())

  function heldAppList() {
    let release: (data: unknown) => void = () => {}
    let calls = 0
    server.use(http.get('*/api/v1/apps/get-app-notification-list', async () => {
      calls++
      const data = await new Promise((resolve) => { release = resolve })
      return HttpResponse.json({ success: true, message: '', data })
    }))
    return { calls: () => calls, answer: (data: unknown) => release(data) }
  }

  // The other lists answer at once from coreHandlers; only the app list is held.
  const otherListsLoaded = () => new Promise((r) => setTimeout(r, 100))

  it('is absent while the list is held, and the section shows when it answers with notices', async () => {
    const held = heldAppList()
    renderInbox()
    await waitFor(() => expect(held.calls()).toBe(1))
    await otherListsLoaded()
    expect(screen.queryByText('All caught up')).toBeNull()
    held.answer(list(1))
    expect(await screen.findByText('Rent is due')).toBeInTheDocument()
    expect(screen.queryByText('All caught up')).toBeNull()
  })

  it('shows once the list answers empty', async () => {
    const held = heldAppList()
    renderInbox()
    await waitFor(() => expect(held.calls()).toBe(1))
    await otherListsLoaded()
    expect(screen.queryByText('All caught up')).toBeNull()
    held.answer(list(0))
    expect(await screen.findByText('All caught up')).toBeInTheDocument()
  })
})

const daysFromNow = (days: number) => formatDateTime(new Date(Date.now() + days * 24 * 3600 * 1000))
const dueTemplate = (over: Record<string, unknown> = {}) => ({
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Streaming',
  schedule: 'monthly', nextPaymentAt: daysFromNow(-5), ...over,
})

it('puts Due first and Sharing last, marking overdue templates and today\'s apart', async () => {
  const today = new Date()
  today.setHours(9, 0, 0, 0)
  server.use(...coreHandlers({
    budgets: [pendingBudget],
    recurring: [dueTemplate(), dueTemplate({ id: 'r-today', nextPaymentAt: formatDateTime(today) })],
    importQueue: { queued: [queued()], skipped: [], failed: [] },
  }))
  renderInbox()
  const overdue = await screen.findByTestId('due-r1')
  expect(overdue).toHaveTextContent('Overdue')
  expect(overdue).toHaveTextContent('Cash')
  expect(screen.getByTestId('due-r-today')).toHaveTextContent('Today')
  expect(screen.getByTestId('due-r-today')).not.toHaveTextContent('Overdue')
  await screen.findByText('Partner invited you')
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
  expect(headings).toEqual(['Scheduled transactions', 'To review', 'Sharing'])
})

it('posting a due template from the Inbox drops it and lowers the badge', async () => {
  let posted: Record<string, unknown> | null = null
  // the list answers as the server would after the post: the refetch that
  // follows must not bring the old due date back
  let list = [dueTemplate()]
  server.use(
    ...coreHandlers({ recurring: [dueTemplate()], transactions: [] }),
    http.post('*/api/v1/recurring/post-recurring-transaction', async ({ request }) => {
      posted = (await request.json()) as Record<string, unknown>
      list = [dueTemplate({ nextPaymentAt: daysFromNow(25) })]
      return HttpResponse.json({
        success: true, message: '',
        data: {
          item: {
            id: 't-new', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
            amount: '9.99', amountRecipient: null, categoryId: 'cat-food', description: 'Streaming',
            payeeId: null, tagId: null, date: daysFromNow(0), recurringId: 'r1',
          },
          accounts: fixtureAccounts,
          nextPaymentAt: daysFromNow(25),
        },
      })
    }),
  )
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => HttpResponse.json({ success: true, message: '', data: { items: list } })))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ element: <div><InboxButton variant="row" /><Outlet /></div>, children: [{ path: '/inbox', element: <InboxPage /> }] }],
    { initialEntries: ['/inbox'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('inbox-badge')).toHaveTextContent('1'))

  const user = userEvent.setup()
  await user.click(await screen.findByTestId('due-r1'))
  await user.click(await screen.findByRole('button', { name: 'Post' }))

  await waitFor(() => expect(posted).toMatchObject({ recurringId: 'r1', amount: '9.99', accountId: 'a1' }))
  await waitFor(() => expect(screen.queryByTestId('due-r1')).toBeNull())
  expect(screen.queryByTestId('inbox-badge')).toBeNull()
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
})

it('skipping a due template from the Inbox drops it', async () => {
  let list = [dueTemplate()]
  server.use(
    ...coreHandlers({ recurring: [dueTemplate()] }),
    http.post('*/api/v1/recurring/skip-recurring-transaction', () => {
      list = [dueTemplate({ nextPaymentAt: daysFromNow(25) })]
      return HttpResponse.json({ success: true, message: '', data: { item: list[0] } })
    }),
  )
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => HttpResponse.json({ success: true, message: '', data: { items: list } })))
  renderInbox()
  const user = userEvent.setup()
  await user.click(await screen.findByTestId('due-r1'))
  await user.click(await screen.findByRole('button', { name: 'Skip' }))
  await waitFor(() => expect(screen.queryByTestId('due-r1')).toBeNull())
})

it('does not list a due template on an account shared with me read-only', async () => {
  const readOnly = {
    ...fixtureAccounts[0], id: 'a-ro', name: 'Their cash', owner: pendingOwner,
    sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'guest', isAccepted: 1 }],
  }
  server.use(...coreHandlers({
    accounts: [...fixtureAccounts, readOnly],
    recurring: [dueTemplate({ id: 'r-ro', accountId: 'a-ro', ownerUserId: 'u2' })],
  }))
  renderInbox()
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
  expect(screen.queryByTestId('due-r-ro')).toBeNull()
})

it('lists no next steps, even for a user still in onboarding', async () => {
  server.use(...coreHandlers({ user: { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value: 'started' } : o)) } }))
  renderInbox()
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
  expect(screen.queryByText('Next steps')).toBeNull()
})

it('offline with the import queue never loaded, the inbox says so instead of an error or a blank page', async () => {
  server.use(...coreHandlers())
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderInbox()
  expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
  expect(screen.queryByText('Something went wrong. Please try again.')).toBeNull()
  expect(screen.queryByText('All caught up')).toBeNull()
})

it('shows a connected user marked for deletion under Sharing instead of All caught up', async () => {
  server.use(...coreHandlers({
    connections: [{
      user: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, accessLevel: 'full', accessUntil: '', createdAt: '',
      sharedAccounts: [], deletionMarkedAt: '2026-11-20 09:30:15',
    }],
  }))
  renderInbox()
  expect(await screen.findByText(/^Partner's data is scheduled for deletion\./)).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Sharing' })).toBeInTheDocument()
  expect(screen.queryByText('All caught up')).toBeNull()
})
