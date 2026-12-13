import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, useLocation } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureDeRecipe } from '@/test/fixtures'
import { recipeJson } from '@/lib/numberFormat/recipe'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { formatDate, formatDateTime } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'
import { InboxPage } from './InboxPage'
import { LowBalanceSection } from './LowBalanceSection'
import { setToken } from '@/lib/storage'
import { resetPushChannelForTests } from '@/features/notifications/push/usePushChannel'
import { pushSupport } from '@/features/notifications/push/support'

vi.mock('@/features/notifications/push/support', () => ({ pushSupport: vi.fn(() => 'supported'), workerSupportsPush: async () => true, upcomingWorker: async () => null, isBrave: async () => false }))
vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

const day = (offset: number) => {
  const d = new Date()
  d.setDate(d.getDate() + offset)
  return d
}

const warning = (over: Record<string, unknown> = {}) => ({
  id: 'n1', kind: 'low_balance', accountId: 'a1', accountName: 'Cash', currencyId: 'cur-eur',
  paymentKind: 'transaction', paymentId: 't-future', paymentDate: formatDate(day(1)),
  nameKind: 'payment', name: 'Electricity', amount: '120.00', needed: '40.00', ...over,
})

function AccountProbe() {
  const location = useLocation()
  return <div data-testid="account-page">{`${location.pathname} ${JSON.stringify(location.state)}`}</div>
}

function renderInbox() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/inbox', element: <InboxPage /> }, { path: '/account/:id', element: <AccountProbe /> }],
    { initialEntries: ['/inbox'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  vi.mocked(trackEvent).mockClear()
  useUiStore.setState({ recurringModal: null })
})

it('section renders before Due with needed in red', async () => {
  const overdue = day(-5)
  overdue.setHours(9, 0, 0, 0)
  server.use(...coreHandlers({
    notifications: [warning()],
    recurring: [{
      id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
      amount: '9.99', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Streaming',
      schedule: 'monthly', nextPaymentAt: formatDateTime(overdue),
    }],
  }))
  renderInbox()
  const row = await screen.findByTestId('low-balance-n1')
  await screen.findByTestId('due-r1')
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
  expect(headings).toEqual(['Low balance', 'Scheduled transactions'])
  expect(row).toHaveTextContent('Electricity')
  expect(row).toHaveTextContent('Cash')
  expect(row).toHaveTextContent('Tomorrow')
  // the account's own currency, never converted
  await waitFor(() => expect(row).toHaveTextContent('€120.00'))
  const needed = within(row).getByText('Add €40.00 to cover it')
  expect(needed.className).toContain('text-destructive')
  expect(screen.queryByRole('button', { name: 'Post' })).toBeNull()
})

describe('amounts', () => {
  const listWith = (items: unknown[], numberFormat: string | null) =>
    http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: true, message: '', data: { items, numberFormat } }))

  it('formats with the list number format, the item label and exactly the wire decimals', async () => {
    server.use(listWith([warning({ currencySymbol: 'Fr.', currencyCode: 'CHF', amount: '120.125', needed: '40.5' })], recipeJson(fixtureDeRecipe)), ...coreHandlers())
    renderInbox()
    const row = await screen.findByTestId('low-balance-n1')
    expect(row.textContent).toContain('120,125\u00a0Fr.')
    expect(row.textContent).toContain('Add 40,5\u00a0Fr. to cover it')
  })

  it('without a list format, uses the profile format', async () => {
    server.use(listWith([warning({ currencySymbol: '€', currencyCode: 'EUR' })], null), ...coreHandlers())
    renderInbox()
    const row = await screen.findByTestId('low-balance-n1')
    expect(row.textContent).toContain('€120.00')
  })

  it('labels with the code when the symbol is blank', async () => {
    server.use(listWith([warning({ currencySymbol: '', currencyCode: 'EUR' })], null), ...coreHandlers())
    renderInbox()
    const row = await screen.findByTestId('low-balance-n1')
    expect(row.textContent).toContain('EUR\u00a0120.00')
  })

  it('an item from an older server takes its label from the cached currency, keeping the wire decimals', async () => {
    server.use(listWith([warning({ amount: '120.5' })], null), ...coreHandlers())
    renderInbox()
    const row = await screen.findByTestId('low-balance-n1')
    await waitFor(() => expect(row.textContent).toContain('€120.5'))
    expect(row.textContent).not.toContain('€120.50')
  })
})

it('names today, a later date, a blank payment and a visible transfer recipient', async () => {
  server.use(...coreHandlers({
    notifications: [
      warning({ id: 'n-today', paymentDate: formatDate(day(0)), name: '' }),
      warning({ id: 'n-later', paymentDate: '2099-12-12', nameKind: 'transfer', name: 'Savings' }),
    ],
  }))
  renderInbox()
  const today = await screen.findByTestId('low-balance-n-today')
  expect(today).toHaveTextContent('Payment')
  expect(today).toHaveTextContent('Today')
  const later = screen.getByTestId('low-balance-n-later')
  expect(later).toHaveTextContent('Transfer to Savings')
  expect(later).toHaveTextContent('Dec 12')
})

it('null name shows Transfer', async () => {
  server.use(...coreHandlers({ notifications: [warning({ nameKind: 'transfer', name: null })] }))
  renderInbox()
  const row = await screen.findByTestId('low-balance-n1')
  expect(within(row).getByText('Transfer')).toBeInTheDocument()
})

it('dismiss calls the endpoint and fires appNotificationDismissed', async () => {
  let dismissed: unknown = null
  let list = [warning()]
  server.use(...coreHandlers())
  server.use(
    http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: true, message: '', data: { items: list } })),
    http.post('*/api/v1/notification/dismiss-notification', async ({ request }) => {
      dismissed = await request.json()
      list = []
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  renderInbox()
  const user = userEvent.setup()
  const row = await screen.findByTestId('low-balance-n1')
  await user.click(within(row).getByRole('button', { name: 'Dismiss' }))
  await waitFor(() => expect(dismissed).toEqual({ id: 'n1' }))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_DISMISS)
  await waitFor(() => expect(screen.queryByTestId('low-balance-n1')).toBeNull())
  expect(await screen.findByText('All caught up')).toBeInTheDocument()
})

it('dismiss is disabled offline', async () => {
  server.use(...coreHandlers({ notifications: [warning()] }))
  renderInbox()
  const row = await screen.findByTestId('low-balance-n1')
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  await waitFor(() => expect(within(row).getByRole('button', { name: 'Dismiss' })).toBeDisabled())
})

it('a real transaction opens the account page aimed at its date', async () => {
  server.use(...coreHandlers({ notifications: [warning({ paymentDate: '2099-12-12' })] }))
  renderInbox()
  const user = userEvent.setup()
  await user.click(await screen.findByText('Electricity'))
  expect(await screen.findByTestId('account-page')).toHaveTextContent('/account/a1 {"date":"2099-12-12"}')
})

it('a recurring occurrence opens the recurring editor', async () => {
  const template = {
    id: 'r9', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Electricity',
    schedule: 'monthly', nextPaymentAt: '2099-12-12 00:00:00',
  }
  server.use(...coreHandlers({
    recurring: [template],
    notifications: [warning({ paymentKind: 'recurring', paymentId: 'r9', paymentDate: '2099-12-12' })],
  }))
  const queryClient = renderInbox()
  const user = userEvent.setup()
  await screen.findByTestId('low-balance-n1')
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.recurring)).toBeDefined())
  await user.click(screen.getByText('Electricity'))
  await waitFor(() => expect(useUiStore.getState().recurringModal).toEqual({ recurring: expect.objectContaining({ id: 'r9' }) }))
  expect(screen.queryByTestId('account-page')).toBeNull()
})

it('a recurring warning waits for the recurring list before it can be opened', async () => {
  const template = {
    id: 'r9', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Electricity',
    schedule: 'monthly', nextPaymentAt: '2099-12-12 00:00:00',
  }
  let release!: () => void
  const held = new Promise<void>((resolve) => { release = resolve })
  server.use(...coreHandlers({ notifications: [warning({ paymentKind: 'recurring', paymentId: 'r9', paymentDate: '2099-12-12' })] }))
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', async () => {
    await held
    return HttpResponse.json({ success: true, message: '', data: { items: [template] } })
  }))
  renderInbox()
  const user = userEvent.setup()
  const row = await screen.findByTestId('low-balance-n1')
  const open = within(row).getByText('Electricity').closest('button')!
  expect(open).toBeDisabled()
  await user.click(open)
  expect(screen.queryByTestId('account-page')).toBeNull()

  release()
  await waitFor(() => expect(open).toBeEnabled())
  await user.click(open)
  await waitFor(() => expect(useUiStore.getState().recurringModal).toEqual({ recurring: expect.objectContaining({ id: 'r9' }) }))
})

it('a recurring warning still opens the account when the recurring list fails', async () => {
  server.use(...coreHandlers({ notifications: [warning({ paymentKind: 'recurring', paymentId: 'r9', paymentDate: '2099-12-12' })] }))
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => HttpResponse.json({ success: false, message: 'x', code: 0 }, { status: 500 })))
  renderInbox()
  const user = userEvent.setup()
  const row = await screen.findByTestId('low-balance-n1')
  const open = within(row).getByText('Electricity').closest('button')!
  await waitFor(() => expect(open).toBeEnabled())
  await user.click(open)
  expect(await screen.findByTestId('account-page')).toHaveTextContent('/account/a1 {"date":"2099-12-12"}')
})

it('a recurring warning whose template the cached list lacks reads the list again', async () => {
  const template = {
    id: 'r9', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '120.00', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'Electricity',
    schedule: 'monthly', nextPaymentAt: '2099-12-12 00:00:00',
  }
  let reads = 0
  server.use(...coreHandlers({ notifications: [warning({ paymentKind: 'recurring', paymentId: 'r9', paymentDate: '2099-12-12' })] }))
  // made on another device after this one cached its list
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => {
    reads++
    return HttpResponse.json({ success: true, message: '', data: { items: reads === 1 ? [] : [template] } })
  }))
  renderInbox()
  const user = userEvent.setup()
  const row = await screen.findByTestId('low-balance-n1')
  const open = within(row).getByText('Electricity').closest('button')!
  await waitFor(() => expect(open).toBeEnabled())
  await user.click(open)
  await waitFor(() => expect(useUiStore.getState().recurringModal).toEqual({ recurring: expect.objectContaining({ id: 'r9' }) }))
  expect(reads).toBe(2)
  expect(screen.queryByTestId('account-page')).toBeNull()
})

it('offline, a recurring warning missing from the cached list opens the account at once', async () => {
  let reads = 0
  server.use(...coreHandlers({ notifications: [warning({ paymentKind: 'recurring', paymentId: 'r9', paymentDate: '2099-12-12' })] }))
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => {
    reads++
    return HttpResponse.json({ success: true, message: '', data: { items: [] } })
  }))
  renderInbox()
  const user = userEvent.setup()
  const row = await screen.findByTestId('low-balance-n1')
  const open = within(row).getByText('Electricity').closest('button')!
  await waitFor(() => expect(open).toBeEnabled())
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  await user.click(open)
  expect(await screen.findByTestId('account-page')).toHaveTextContent('/account/a1 {"date":"2099-12-12"}')
  expect(reads).toBe(1)
})

describe('push prompt', () => {
  const channelBody = {
    range: { from: 9, to: 22 }, lowBalance: { enabled: true },
    channels: [{ provider: 'webpush', kind: 'device', available: true, publicKey: 'K', devices: [] }],
  }

  beforeEach(() => {
    setToken('tok', 'u1')
    resetPushChannelForTests()
    vi.stubGlobal('Notification', Object.assign(function () {}, { permission: 'default', requestPermission: vi.fn() }))
    vi.mocked(pushSupport).mockReturnValue('supported')
    server.use(http.get('*/api/v1/notification/get-settings', () => HttpResponse.json({ success: true, message: '', data: channelBody })))
  })

  afterEach(() => vi.unstubAllGlobals())

  const renderSection = (items: ReturnType<typeof warning>[]) => render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={createMemoryRouter([{ path: '/', element: <LowBalanceSection list={{ items: items as never, numberFormat: null }} /> }])} />
    </QueryClientProvider>,
  )

  it('shows with a warning', async () => {
    renderSection([warning()])
    expect(await screen.findByText('Get warnings on this device')).toBeInTheDocument()
  })

  it('does not show without a warning', async () => {
    renderSection([])
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
  })
})
