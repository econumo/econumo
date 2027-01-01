import { formatAccessDate } from '@/lib/access'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from '@/app/i18n'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider, useLocation } from 'react-router'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { backendHost } from '@/lib/config'
import { Toaster } from '@/components/ui/sonner'
import { useTransactions } from '@/features/transactions/queries'
import { resetRevisions } from '@/features/transactions/revisionTracking'
import { METRICS, trackEvent } from '@/lib/metrics'
import { loadBuckets } from '@/lib/transactionStore'
import { useUiStore } from '@/app/uiStore'
import type { AvailableUpdate } from '@/hooks/useAvailableUpdate'
import { SettingsPage } from './SettingsPage'

const mockUpdate = vi.hoisted(() => ({ value: null as AvailableUpdate | null }))
vi.mock('@/hooks/useAvailableUpdate', () => ({
  useAvailableUpdate: () => mockUpdate.value,
}))

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

// the application shell keeps the transactions list mounted on every page
function TransactionsMounted() {
  useTransactions()
  return null
}

function LogoutRoute() {
  const { state } = useLocation()
  return <div>LOGOUT ROUTE<span data-testid="logout-state">{state ? JSON.stringify(state) : ''}</span></div>
}

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('1023') ? compact : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function renderPage(retry: boolean | number = false, { retryDelay = 60_000, seed }: { retryDelay?: number; seed?: (qc: QueryClient) => void } = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry, retryDelay }, mutations: { retry: false } } })
  seed?.(queryClient)
  const router = createMemoryRouter(
    [
      { path: '/settings', element: <><SettingsPage /><TransactionsMounted /><Toaster /></> },
      { path: '/settings/profile', element: <div>PROFILE PAGE</div> },
      { path: '/settings/budgets', element: <div>BUDGETS PAGE</div> },
      { path: '/settings/apps', element: <div>APPS PAGE</div> },
      { path: '/settings/data', element: <div>DATA PAGE</div> },
      { path: '/settings/apple-wallet', element: <div>WALLET PAGE</div> },
      { path: '/logout', element: <LogoutRoute /> },
    ],
    { initialEntries: ['/settings'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  resetRevisions()
  vi.mocked(trackEvent).mockClear()
  localStorage.clear()
  // the transaction store writes only for the user the session belongs to
  localStorage.setItem('token', 'eco_ses_test')
  localStorage.setItem('sessionUserId', fixtureUser.id)
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockUpdate.value = null
  mockViewport(false)
})

it('renders the menu rows with exact labels and navigates', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Settings')).toBeInTheDocument()
  // Full sync moved to the sidebar footer refresh button
  expect(screen.queryByText('Full sync')).not.toBeInTheDocument()
  // grouped menu; currency moved to the profile page
  expect(screen.getByText('Finances')).toBeInTheDocument()
  expect(screen.getByText('Classification')).toBeInTheDocument()
  expect(screen.getByText('Data')).toBeInTheDocument()
  expect(screen.queryByText('Default currency')).not.toBeInTheDocument()
  expect(screen.getByText('Shared access')).toBeInTheDocument()
  expect(screen.getByText('Accounts')).toBeInTheDocument()
  expect(screen.getByText('Payees')).toBeInTheDocument()
  await user.click(screen.getByText('Budgets & Plans'))
  expect(await screen.findByText('BUDGETS PAGE')).toBeInTheDocument()
})

it('the Settings menu shows Apps only when apps are available', async () => {
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Data')).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Apps' })).not.toBeInTheDocument()
  cleanup()

  window.econumoConfig = { APPS: false, MCP_URL: window.location.origin + '/mcp' }
  renderPage()
  expect(await screen.findByText('Data')).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Apps' })).not.toBeInTheDocument()
  cleanup()

  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  renderPage()
  const row = await screen.findByRole('link', { name: 'Apps' })
  expect(row).toHaveAttribute('href', '/settings/apps')
  const service = screen.getAllByRole('link').map((l) => l.textContent)
  expect(service.indexOf('Apps')).toBe(service.findIndex((t) => t?.startsWith('Recurring')) + 1)
  await user.click(row)
  expect(await screen.findByText('APPS PAGE')).toBeInTheDocument()
})

it('the last row opens the feedback dialog, unless the server turns feedback off', async () => {
  const user = userEvent.setup()
  useUiStore.setState({ feedbackOpen: false })
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Send feedback' }))
  expect(useUiStore.getState().feedbackOpen).toBe(true)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.FEEDBACK_OPEN, { type: 'feedback', topic: 'general' })
  cleanup()

  window.econumoConfig = { FEEDBACK: false }
  renderPage()
  expect(await screen.findByText('Data')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Send feedback' })).not.toBeInTheDocument()
})

it('hides non-semver version text while linking to the Econumo website', async () => {
  window.econumoConfig = { VERSION: 'dev' }
  renderPage()
  const label = await screen.findByRole('link', { name: 'Econumo' })
  expect(label).toHaveAttribute('href', 'https://econumo.com/?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=settings')
})

it('links a semver version to the Econumo website', async () => {
  window.econumoConfig = { VERSION: 'v1.2.3' }
  renderPage()
  const label = await screen.findByText('Econumo v1.2.3')
  expect(label).toHaveAttribute('href', 'https://econumo.com/?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=settings')
})

it('links to the API docs at the configured backend host', async () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: 'true' }
  localStorage.setItem('selfHosted', JSON.stringify(true))
  localStorage.setItem('backendHost', JSON.stringify('https://api.example.test'))
  renderPage()
  const link = await screen.findByRole('link', { name: 'API' })
  expect(link).toHaveAttribute('href', 'https://api.example.test/api/doc')
})

it('the Data group links to the page for files', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Import & export files'))
  expect(await screen.findByText('DATA PAGE')).toBeInTheDocument()
})

it('the Data group starts with the automatic import', async () => {
  server.use(...coreHandlers({ importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] }))
  renderPage()
  const rows = ['Automatic import', 'Import & export files', 'Apple Wallet', 'Import rules', 'Clear cache and reload']
  await screen.findByText(rows[0])
  const names = screen.getAllByText((text) => rows.includes(text)).map((row) => row.textContent)
  expect(names).toEqual(rows)
})

it('the Data group links to the Apple Wallet page', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Apple Wallet'))
  expect(await screen.findByText('WALLET PAGE')).toBeInTheDocument()
})

it('shows the new-version menu row above the Finances group when an update is available', async () => {
  mockUpdate.value = { version: 'v9.9.9', url: 'https://econumo.com/releases/v9.9.9/' }
  renderPage()
  const link = await screen.findByRole('link', { name: /v9\.9\.9/ })
  expect(link).toHaveAttribute('href', 'https://econumo.com/releases/v9.9.9/?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=settings-update')
  expect(link).toHaveAttribute('target', '_blank')
  const finances = screen.getByText('Finances')
  expect(link.compareDocumentPosition(finances) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('the new-version row follows a language switch to the translated release notes', async () => {
  mockUpdate.value = { version: 'v9.9.9', url: 'https://econumo.com/releases/v9.9.9/' }
  renderPage()
  await screen.findByRole('link', { name: /v9\.9\.9/ })
  const tags = '?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=settings-update'
  const link = () => screen.getByRole('link', { name: /v9\.9\.9/ })
  expect(link()).toHaveAttribute('href', `https://econumo.com/releases/v9.9.9/${tags}`)
  try {
    await act(() => i18n.changeLanguage('de'))
    expect(link()).toHaveAttribute('href', `https://econumo.com/de/releases/v9.9.9/${tags}`)
  } finally {
    await act(() => i18n.changeLanguage('en'))
  }
})

it('shows no new-version link when no update is available', async () => {
  renderPage()
  expect(await screen.findByText('Settings')).toBeInTheDocument()
  expect(screen.queryByText(/New version/)).not.toBeInTheDocument()
})

function utcIn(days: number): string {
  return new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 19).replace('T', ' ')
}

it('hides the Billing group when BILLING_URL is empty', async () => {
  mockViewport(false)
  renderPage()
  expect(await screen.findByText('Finances')).toBeInTheDocument()
  expect(screen.queryByText('Billing')).not.toBeInTheDocument()
})

it('shows the Billing group with the portal row for full access', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  mockViewport(false)
  renderPage()
  expect(await screen.findByText('Billing')).toBeInTheDocument()
  expect(screen.getByText('Manage subscription')).toBeInTheDocument()
  expect(screen.queryByText(/Trial/)).not.toBeInTheDocument()
})

it('shows the trial status hint from day one', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(40) } }))
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(/Subscription ends/)).toBeInTheDocument()
})

it('shows when a subscription renews instead of when its access ends', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' },
      billingAccess: {
        available: true,
        user: { paid: true, renewing: true, renewsAt: '2099-12-24 10:00:00', endsAt: '', paymentFailed: false, discountUntil: '' },
        connections: [],
      },
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(`Renews ${formatAccessDate('2099-12-24 10:00:00', 'en')}`)).toBeInTheDocument()
  expect(screen.queryByText(/Subscription ends/)).not.toBeInTheDocument()
})

it('says the subscription is active while its renewal payment is landing', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' },
      billingAccess: {
        available: true,
        user: { paid: true, renewing: true, renewsAt: '2026-01-01 10:00:00', endsAt: '', paymentFailed: false, discountUntil: '' },
        connections: [],
      },
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText('Active subscription')).toBeInTheDocument()
  expect(screen.queryByText(/Renews|Subscription ends/)).not.toBeInTheDocument()
})

it('holds the subscription hint until billing access has answered', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  let release = () => {}
  const answered = new Promise<void>((resolve) => (release = resolve))
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' } }))
  server.use(
    http.get('*/api/v1/user/get-billing-access', async () => {
      await answered
      return HttpResponse.json({
        success: true,
        message: '',
        data: {
          available: true,
          user: { paid: true, renewing: true, renewsAt: '2099-12-24 10:00:00', endsAt: '', paymentFailed: false, discountUntil: '' },
          connections: [],
        },
      })
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText('Billing')).toBeInTheDocument()
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.queryByText(/Subscription ends/)).not.toBeInTheDocument()
  release()
  expect(await screen.findByText(`Renews ${formatAccessDate('2099-12-24 10:00:00', 'en')}`)).toBeInTheDocument()
})

it('shows the scheduled end of a cancelled subscription', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' },
      billingAccess: {
        available: true,
        user: { paid: true, renewing: false, renewsAt: '', endsAt: '2099-12-24 10:00:00', paymentFailed: false, discountUntil: '' },
        connections: [],
      },
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(`Subscription ends ${formatAccessDate('2099-12-24 10:00:00', 'en')}`)).toBeInTheDocument()
  expect(screen.queryByText(/Renews/)).not.toBeInTheDocument()
})

it('says the trial ends for someone billing reports as not paying', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' },
      billingAccess: {
        available: true,
        user: { paid: false, renewing: false, renewsAt: '', endsAt: '', paymentFailed: false, discountUntil: '' },
        connections: [],
      },
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(`Trial ends ${formatAccessDate('2099-12-31 10:00:00', 'en')}`)).toBeInTheDocument()
  expect(screen.queryByText(/Subscription ends/)).not.toBeInTheDocument()
})

it('never calls a failing subscription a trial', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' },
      billingAccess: {
        available: true,
        user: { paid: false, renewing: false, renewsAt: '', endsAt: '', paymentFailed: true, discountUntil: '' },
        connections: [],
      },
    }),
  )
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(`Subscription ends ${formatAccessDate('2099-12-31 10:00:00', 'en')}`)).toBeInTheDocument()
  expect(screen.queryByText(/Trial ends/)).not.toBeInTheDocument()
})

// Without billing's answer a dated access may be a subscription: the neutral
// wording stays.
it('keeps the trial hint while billing access is unavailable', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: '2099-12-31 10:00:00' } }))
  mockViewport(false)
  renderPage()
  expect(await screen.findByText(`Subscription ends ${formatAccessDate('2099-12-31 10:00:00', 'en')}`)).toBeInTheDocument()
})

it('shows the read-only status hint', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' } }))
  mockViewport(false)
  renderPage()
  expect(await screen.findByText('Billing')).toBeInTheDocument()
  expect(await screen.findByText(/^Expired$/)).toBeInTheDocument()
})

it('the header card links to the profile page and shows name, email and the Personal settings hint', async () => {
  renderPage()
  const link = await screen.findByRole('link', { name: /Ada/ })
  expect(link).toHaveAttribute('href', '/settings/profile')
  expect(within(link).getByText(fixtureUser.email)).toBeInTheDocument()
  expect(within(link).getByText('Personal settings')).toBeInTheDocument()
})

it('the Log out button opens the confirm dialog and confirming navigates to the logout route', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Log out' }))
  expect(await screen.findByText('Are you sure you want to log out?')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Stay' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Log out' }))
  expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
})

describe('Clear cache and reload', () => {
  it('is the last row of the Data group, below the import rows', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    renderPage()
    const row = await screen.findByRole('button', { name: 'Clear cache and reload' })
    const group = row.closest('nav')!
    expect(group.lastElementChild).toBe(row)
    expect(within(group).getByText('Import rules')).toBeInTheDocument()
  })

  it('downloads every account again, one per request, says so and counts it', async () => {
    const user = userEvent.setup()
    const asked: (string | null)[] = []
    const record = ({ request }: { request: Request }) => {
      const url = new URL(request.url)
      if (url.pathname.endsWith('/get-account-transaction-list')) asked.push(url.searchParams.get('accountIds'))
    }
    server.events.on('request:start', record)
    onTestFinished(() => server.events.removeListener('request:start', record))
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    asked.length = 0

    await user.click(screen.getByRole('button', { name: 'Clear cache and reload' }))
    expect(await screen.findByText('Clearing the cache and reloading…')).toBeInTheDocument()
    // the download starts only after the store is cleared, so nothing may be fetching yet
    await waitFor(() => expect(asked).toEqual(fixtureAccounts.map((a) => a.id)))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(trackEvent).toHaveBeenCalledTimes(1)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DATA_FULL_RELOAD, { source: 'settings' })
  })

  it('cannot be pressed again while its reload runs', async () => {
    const user = userEvent.setup()
    let release: () => void = () => {}
    const gate = new Promise<void>((r) => { release = r })
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    server.use(http.get('*/api/v1/transaction/get-account-transaction-list', async () => {
      await gate
      return undefined
    }))
    const row = screen.getByRole('button', { name: 'Clear cache and reload' })
    await user.click(row)
    await waitFor(() => expect(row).toBeDisabled())
    release()
    await waitFor(() => expect(row).toBeEnabled())
    expect(trackEvent).toHaveBeenCalledTimes(1)
  })

  it('stays usable while an ordinary refresh hangs', async () => {
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    server.use(http.get('*/api/v1/account/get-account-list', () => new Promise<Response>(() => {})))
    void queryClient.invalidateQueries()
    await waitFor(() => expect(queryClient.isFetching({ queryKey: queryKeys.transactions })).toBe(1))
    expect(screen.getByRole('button', { name: 'Clear cache and reload' })).toBeEnabled()
  })

  it('is enabled again once the reload fails, while it keeps retrying', async () => {
    const user = userEvent.setup()
    const queryClient = renderPage(true)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    server.use(http.get('*/api/v1/transaction/get-account-transaction-list', () =>
      HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })))
    const row = screen.getByRole('button', { name: 'Clear cache and reload' })
    await user.click(row)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.fetchFailureCount).toBe(1))
    await waitFor(() => expect(row).toBeEnabled())
    expect(queryClient.isFetching({ queryKey: queryKeys.transactions })).toBe(1)
  })

  it('keeps every stored transaction when the server cannot be reached', async () => {
    const user = userEvent.setup()
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    await waitFor(async () => expect((await loadBuckets('u1')).size).toBe(fixtureAccounts.length))
    const before = await loadBuckets('u1')
    // online as far as the browser knows, but every download fails
    server.use(http.get('*/api/v1/transaction/get-account-transaction-list', () => HttpResponse.error()))
    await user.click(screen.getByRole('button', { name: 'Clear cache and reload' }))
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('error'))
    const after = await loadBuckets('u1')
    expect([...after.keys()].sort()).toEqual([...before.keys()].sort())
    for (const [id, bucket] of before) {
      expect(after.get(id)!.items).toEqual(bucket.items)
    }
  })

  it('a second press during the reload counts nothing and reloads nothing more', async () => {
    let release: () => void = () => {}
    const gate = new Promise<void>((r) => { release = r })
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    server.use(http.get('*/api/v1/transaction/get-account-transaction-list', async () => {
      await gate
      return undefined
    }))
    const row = screen.getByRole('button', { name: 'Clear cache and reload' })
    // two presses before the row can re-render as disabled
    row.click()
    row.click()
    release()
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(trackEvent).toHaveBeenCalledTimes(1)
    expect(screen.getAllByText('Clearing the cache and reloading…')).toHaveLength(1)
  })

  it('offline, keeps the stored data and says to try again online', async () => {
    const user = userEvent.setup()
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    await waitFor(async () => expect((await loadBuckets('u1')).size).toBe(fixtureAccounts.length))
    const asked: string[] = []
    const record = ({ request }: { request: Request }) => {
      if (request.url.includes('/get-account-transaction-list')) asked.push(request.url)
    }
    server.events.on('request:start', record)
    onTestFinished(() => server.events.removeListener('request:start', record))
    onlineManager.setOnline(false)
    onTestFinished(() => onlineManager.setOnline(true))

    await user.click(screen.getByRole('button', { name: 'Clear cache and reload' }))
    expect(await screen.findByText("You're offline. Clear the cache and reload when you're back online.")).toBeInTheDocument()
    expect(screen.queryByText('Clearing the cache and reloading…')).not.toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalled()
    expect((await loadBuckets('u1')).size).toBe(fixtureAccounts.length)
    expect(asked).toEqual([])
    expect(screen.getByRole('button', { name: 'Clear cache and reload' })).toBeEnabled()
  })

  it('unlocks when the connection drops during the reload and the download pauses', async () => {
    const user = userEvent.setup()
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    onTestFinished(() => onlineManager.setOnline(true))
    // the connection drops right after the reload's online check
    vi.mocked(trackEvent).mockImplementationOnce(() => onlineManager.setOnline(false))
    const row = screen.getByRole('button', { name: 'Clear cache and reload' })
    await user.click(row)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.fetchStatus).toBe('paused'))
    await waitFor(() => expect(row).toBeEnabled())
  })
})

it('has no Debts entry: debts are reached from their budget row', async () => {
  mockViewport(false)
  renderPage()

  expect(await screen.findByRole('link', { name: /^Budgets/ })).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: /Debts/ })).toBeNull()
})

it('hides Apple Wallet when the server turns it off', async () => {
  window.econumoConfig = { IMPORT_APPLE_WALLET: false }
  renderPage()
  expect(await screen.findByText('Import rules')).toBeInTheDocument()
  expect(screen.queryByText('Apple Wallet')).not.toBeInTheDocument()
})

describe('desktop mode', () => {
  beforeEach(() => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    sessionStorage.setItem('econumo.desktopKey', 'key-1')
  })

  afterEach(() => {
    sessionStorage.clear()
  })

  it('keeps the normal "Log out" control and dialog', async () => {
    const user = userEvent.setup()
    renderPage()
    expect(screen.queryByRole('button', { name: 'Switch user' })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Log out' }))
    const dialog = await screen.findByRole('dialog', { name: 'Log out' })
    expect(within(dialog).getByText('Are you sure you want to log out?')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Log out' }))
    expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
  })

  it('has no Shared access row: every profile is already connected', async () => {
    renderPage()
    expect(await screen.findByText('Accounts')).toBeInTheDocument()
    expect(screen.queryByText('Shared access')).not.toBeInTheDocument()
  })

  it('without the desktop key it still reads "Log out", and still hides Shared access', async () => {
    sessionStorage.clear()
    const user = userEvent.setup()
    renderPage()
    expect(await screen.findByText('Accounts')).toBeInTheDocument()
    expect(screen.queryByText('Shared access')).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Log out' }))
    await user.click(await screen.findByRole('button', { name: 'Log out' }))
    expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
    expect(screen.getByTestId('logout-state')).toBeEmptyDOMElement()
  })
})

describe('automatic import', () => {
  const ROW = { name: 'Automatic import' }
  const monobank = { provider: 'bridge:monobank', name: 'Monobank' }
  const service = { provider: 'ebridge:hub:northwind', name: 'Northwind Bank', via: '', logo: '', needsNewerVersion: false, connectedSourceId: '', signupUrl: '' }
  const source = { id: 's1', provider: 'ebridge:hub:northwind', name: 'Northwind Bank', status: 'active', createdAt: '2026-12-01 00:00:00', lastSyncedAt: '', lastRunStatus: '', credentialCiphertext: '', cards: [] }
  const fail = (path: string) => server.use(http.get(path, () => HttpResponse.json({ success: false, message: 'down', code: 0, errors: {} }, { status: 500 })))
  const dataLinks = () => screen.getAllByRole('link').map((a) => a.getAttribute('href'))

  it('is one row, however many sources there are', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    server.use(...coreHandlers({ importBridges: [monobank], bankSearch: { items: [service], links: [] }, importSources: [source] }))
    renderPage()
    expect(await screen.findByRole('link', ROW)).toHaveAttribute('href', '/settings/institutions')
    await waitFor(() => expect(screen.queryByText('SimpleFIN')).toBeNull())
    expect(screen.queryByText('Monobank')).toBeNull()
    expect(screen.queryByText('Northwind Bank')).toBeNull()
    const links = dataLinks()
    const first = links.indexOf('/settings/institutions')
    expect(links.slice(first, first + 4)).toEqual(['/settings/institutions', '/settings/data', '/settings/apple-wallet', '/settings/import-rules'])
  })

  it('is absent while this server has nothing to connect, the built-in SimpleFIN included', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    const queryClient = renderPage()
    expect(await screen.findByText('Import rules')).toBeInTheDocument()
    await waitFor(() => {
      expect(queryClient.getQueryState(queryKeys.importBridges(backendHost()))?.status).toBe('success')
      expect(queryClient.getQueryState(queryKeys.bridgeServices)?.status).toBe('success')
      expect(queryClient.getQueryState(queryKeys.importSources)?.status).toBe('success')
    })
    expect(screen.queryByRole('link', ROW)).toBeNull()
  })

  it.each([
    ['a bridge', { importBridges: [monobank] }],
    ['a service of a bridge', { bankSearch: { items: [service], links: [] } }],
    ['a SimpleFIN connection', { importSources: [{ ...source, provider: 'simplefin' }] }],
    ['a source from before its bridge was removed', { importSources: [source] }],
  ])('shows with only %s', async (_, data) => {
    server.use(...coreHandlers(data))
    renderPage()
    expect(await screen.findByRole('link', ROW)).toBeInTheDocument()
  })

  it('an Apple Wallet source alone does not show it', async () => {
    server.use(...coreHandlers({ importSources: [{ ...source, provider: 'apple-wallet' }] }))
    const queryClient = renderPage()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.importSources)?.status).toBe('success'))
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.bridgeServices)?.status).toBe('success'))
    expect(screen.queryByRole('link', ROW)).toBeNull()
  })

  it.each(['*/api/v1/import/get-bridge-list', '*/api/v1/import/get-source-list', '*/api/v1/import/search-bank-list'])('a failed %s does not pass for nothing to connect', async (path) => {
    fail(path)
    renderPage(false, { retryDelay: 0 })
    expect(await screen.findByRole('link', ROW)).toBeInTheDocument()
  })
})
