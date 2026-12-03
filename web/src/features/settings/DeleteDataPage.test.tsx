import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { AxiosError } from 'axios'
import { createAppQueryClient } from '@/lib/appQueryClient'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { setToken } from '@/lib/storage'
import { api, apiUrl } from '@/api/client'
import { addChange, settleRefused } from '@/features/pendingWrites/queue'
import { getOps, loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { LoginPage } from '@/features/auth/LoginPage'
import { backendHost, selfHosted } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { DeleteDataPage } from './DeleteDataPage'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const queueOverride = vi.hoisted(() => ({ settled: undefined as boolean | undefined }))
vi.mock('@/features/pendingWrites/hooks', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/pendingWrites/hooks')>()
  return {
    ...real,
    useStoredQueueSettled: () => {
      const settled = real.useStoredQueueSettled()
      return queueOverride.settled ?? settled
    },
  }
})

// counts sign-outs and can hold one, for the page's own clean-up and the interceptor's alike
const signOutGate = vi.hoisted(() => ({ hold: null as Promise<void> | null, calls: 0, fail: false, owedAtStart: [] as (string | null)[] }))
vi.mock('@/features/auth/localSignOut', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/auth/localSignOut')>()
  return {
    ...real,
    signOutLocally: async (...args: Parameters<typeof real.signOutLocally>) => {
      signOutGate.calls++
      signOutGate.owedAtStart.push(localStorage.getItem('econumo.deletionCleanupOwed'))
      if (signOutGate.hold) {
        await signOutGate.hold
      }
      if (signOutGate.fail) {
        throw new Error('storage gone')
      }
      return real.signOutLocally(...args)
    },
  }
})

const CLEANUP_KEY = 'econumo.deletionCleanup'
const IN_FLIGHT_KEY = 'econumo.deletionConfirmInFlight'
const OWED_KEY = 'econumo.deletionCleanupOwed'
const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
const assign = vi.fn()
const downloads: string[] = []

function renderPage(
  user: Record<string, unknown> = fixtureUser,
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } }),
) {
  queryClient.setQueryData(queryKeys.user, user)
  const router = createMemoryRouter(
    [
      { path: '/settings/profile/delete-data', element: <DeleteDataPage /> },
      { path: '/settings/profile', element: <div>Profile page</div> },
    ],
    { initialEntries: ['/settings/profile/delete-data'] },
  )
  const { unmount } = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { queryClient, unmount }
}

function okEnvelope() {
  return HttpResponse.json({ success: true, message: '', data: {} })
}

interface ExportLog {
  calls: string[]
}

function exportHandler(log: ExportLog, status = 200) {
  return http.get('*/api/v1/transaction/export-transaction-list', ({ request }) => {
    log.calls.push(new URL(request.url).searchParams.get('accountId') ?? '')
    if (status !== 200) {
      return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status })
    }
    return new HttpResponse('transaction_id\n', { headers: { 'Content-Type': 'text/csv; charset=UTF-8' } })
  })
}

async function goToCode(user: ReturnType<typeof userEvent.setup>, withPassword = true) {
  if (withPassword) {
    await user.type(screen.getByLabelText('Password'), 'secret123')
  }
  await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
  await screen.findByLabelText('Confirmation code')
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  onlineManager.setOnline(true)
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  URL.createObjectURL = vi.fn(() => 'blob:mock')
  URL.revokeObjectURL = vi.fn()
  downloads.length = 0
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    downloads.push(this.download)
  })
  assign.mockClear()
  queueOverride.settled = undefined
  signOutGate.hold = null
  signOutGate.calls = 0
  signOutGate.fail = false
  signOutGate.owedAtStart = []
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
})

afterEach(() => {
  onlineManager.setOnline(true)
  vi.restoreAllMocks()
})

describe('the request phase', () => {
  it('asks for the password, then POSTs it and shows the code phase', async () => {
    let body: unknown
    const log: ExportLog = { calls: [] }
    server.use(
      ...coreHandlers(),
      exportHandler(log),
      http.post('*/api/v1/user/request-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage()
    const box = screen.getByRole('heading', { name: 'What will be deleted' }).parentElement!
    expect(box.firstElementChild).toHaveTextContent('What will be deleted')
    expect(within(box).getByText(/This deletes your accounts with their transactions/)).toBeInTheDocument()
    expect(within(box).getByText('People you share with lose access to the accounts and budgets you shared with them.')).toBeInTheDocument()
    expect(within(box).getByText('They keep their own data. Transactions you entered in their accounts stay, and transfers with your accounts become corrections that keep the description.')).toBeInTheDocument()
    expect(screen.queryByText(/cancels the deletion/)).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Delete my data now' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    expect(await screen.findByText('Required field')).toBeInTheDocument()
    expect(body).toBeUndefined()
    expect(screen.getByLabelText('Password')).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByLabelText('Password')).toHaveAccessibleDescription('Required field')
    expect(screen.getByRole('alert')).toHaveTextContent('Required field')

    await goToCode(user)
    expect(body).toEqual({ password: 'secret123' })
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(screen.getByText('We sent a confirmation code to your email.')).toBeInTheDocument()
    const cancel = screen.getByText('Signing in again before your data is deleted cancels the deletion.')
    const action = screen.getByRole('button', { name: 'Schedule deletion' })
    expect(cancel.compareDocumentPosition(action) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(cancel.nextElementSibling).toBe(action)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()

    await waitFor(() => expect(action).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '12')
    await user.click(action)
    const code = screen.getByLabelText('Confirmation code')
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a valid code')
    expect(code).toHaveAttribute('aria-invalid', 'true')
    expect(code).toHaveAccessibleDescription('Enter a valid code')
  })

  it('a wrong password shows the field error', async () => {
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/request-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid', code: 400, errors: { password: ['Wrong password'] } }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'nope')
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    expect(await screen.findByText('Wrong password')).toBeInTheDocument()
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
  })

  it('a refused request shows its message as an alert', async () => {
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/request-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} }, { status: 429 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'secret123')
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts. Try again later.')
    expect(screen.getByLabelText('Password')).not.toHaveAttribute('aria-invalid')
  })

  it('a passwordless user is asked for no password and sends an empty one', async () => {
    let body: unknown
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      http.post('*/api/v1/user/request-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage({ ...fixtureUser, hasPassword: false })
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    await goToCode(user, false)
    expect(body).toEqual({ password: '' })
  })

  it('asks for no password where the signed-in backend has password sign-in off', async () => {
    window.econumoConfig = { PASSWORD_LOGIN: false }
    let body: unknown
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      http.post('*/api/v1/user/request-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage({ ...fixtureUser, hasPassword: true })
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    await goToCode(user, false)
    expect(body).toEqual({ password: '' })
  })

  it('says nothing about a subscription, even with billing configured', () => {
    window.econumoConfig = { BILLING_URL: 'https://billing.example.test' }
    server.use(...coreHandlers())
    renderPage()
    expect(screen.queryByText(/subscription/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open billing' })).not.toBeInTheDocument()
  })
})

describe('the inactivity period', () => {
  const rowName = /Automatic deletion after inactivity/

  function withPeriod(inactivityMonths: number, inactivityChoices: number[]) {
    const current = { ...fixtureUser, inactivityMonths, inactivityChoices }
    server.use(...coreHandlers({ user: current }), exportHandler({ calls: [] }))
    return current
  }

  async function openDialog(user: ReturnType<typeof userEvent.setup>) {
    await user.click(screen.getByRole('button', { name: rowName }))
    return screen.findByRole('dialog')
  }

  function entries(dialog: HTMLElement) {
    return within(dialog).getAllByRole('button', { name: /months?$/ })
  }

  it('is absent when the server does not delete inactive accounts; the warning box is shown', () => {
    renderPage(withPeriod(0, []))
    expect(screen.queryByRole('button', { name: rowName })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'What will be deleted' })).toBeInTheDocument()
  })

  it('is the first control, above the password, and saves a choice from its dialog', async () => {
    const current = withPeriod(12, [6, 12, 24])
    vi.mocked(trackEvent).mockClear()
    let body: unknown
    server.use(
      http.post('*/api/v1/user/update-inactivity-period', async ({ request }) => {
        body = await request.json()
        return HttpResponse.json({ success: true, message: '', data: { user: { ...current, inactivityMonths: 6 } } })
      }),
    )
    const user = userEvent.setup()
    renderPage(current)
    const row = screen.getByRole('button', { name: rowName })
    expect(row.closest('form')?.firstElementChild).toBe(row)
    expect(row).toHaveTextContent('Automatic deletion after inactivity12 months')
    expect(row.compareDocumentPosition(screen.getByLabelText('Password')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

    const dialog = await openDialog(user)
    expect(dialog).toHaveAccessibleName('Automatic deletion after inactivity')
    const explanation =
      "We'll email you before deleting your inactive account. Signing in before deletion keeps your data. " +
      'Your account is also kept while someone you share with keeps using Econumo.'
    expect(dialog).toHaveAccessibleDescription(explanation)
    expect(within(dialog).getByText(explanation)).toBeVisible()
    for (const entry of entries(dialog)) {
      expect(entry).toHaveClass('normal-case!')
    }
    expect(entries(dialog).map((b) => b.textContent)).toEqual(['6 months', '12 months', '24 months'])
    expect(within(dialog).getByRole('button', { name: '12 months' })).toHaveAttribute('aria-pressed', 'true')

    await user.click(within(dialog).getByRole('button', { name: '6 months' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(body).toEqual({ months: 6 })
    expect(screen.getByRole('button', { name: rowName })).toHaveTextContent('6 months')
    expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_UPDATE_INACTIVITY_PERIOD, { months: 6 })
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
  })

  it('lists a period outside the choices last, selected; tapping it only closes; a saved choice drops it', async () => {
    const current = withPeriod(36, [6, 12, 24])
    let calls = 0
    server.use(
      http.post('*/api/v1/user/update-inactivity-period', () => {
        calls++
        return HttpResponse.json({ success: true, message: '', data: { user: { ...current, inactivityMonths: 24 } } })
      }),
    )
    const user = userEvent.setup()
    renderPage(current)
    expect(screen.getByRole('button', { name: rowName })).toHaveTextContent('36 months')
    let dialog = await openDialog(user)
    expect(entries(dialog).map((b) => b.textContent)).toEqual(['6 months', '12 months', '24 months', '36 months'])
    expect(within(dialog).getByRole('button', { name: '36 months' })).toHaveAttribute('aria-pressed', 'true')

    await user.click(within(dialog).getByRole('button', { name: '36 months' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(calls).toBe(0)

    dialog = await openDialog(user)
    await user.click(within(dialog).getByRole('button', { name: '24 months' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(calls).toBe(1)

    dialog = await openDialog(user)
    expect(entries(dialog).map((b) => b.textContent)).toEqual(['6 months', '12 months', '24 months'])
    expect(within(dialog).getByRole('button', { name: '24 months' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('places a period outside the choices in ascending order', async () => {
    const user = userEvent.setup()
    renderPage(withPeriod(9, [6, 12, 24]))
    const dialog = await openDialog(user)
    expect(entries(dialog).map((b) => b.textContent)).toEqual(['6 months', '9 months', '12 months', '24 months'])
    expect(within(dialog).getByRole('button', { name: '9 months' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('reads one month in the singular', () => {
    renderPage(withPeriod(1, [1, 2]))
    expect(screen.getByRole('button', { name: rowName })).toHaveTextContent('1 month')
  })

  it('cannot be changed offline', async () => {
    const user = userEvent.setup()
    renderPage(withPeriod(12, [6, 12, 24]))
    const dialog = await openDialog(user)
    act(() => onlineManager.setOnline(false))
    for (const entry of entries(dialog)) {
      expect(entry).toBeDisabled()
    }
  })

  it('a refused save shows the message and keeps the dialog open', async () => {
    const current = withPeriod(12, [6, 12, 24])
    server.use(
      http.post('*/api/v1/user/update-inactivity-period', () => HttpResponse.json(
        { success: false, message: 'Form validation error', code: 400, errors: { months: ['This value is not valid.'] } },
        { status: 400 },
      )),
    )
    const user = userEvent.setup()
    renderPage(current)
    const dialog = await openDialog(user)
    await user.click(within(dialog).getByRole('button', { name: '6 months' }))
    expect(await within(dialog).findByText('This value is not valid.')).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: rowName, hidden: true })).toHaveTextContent('12 months')
  })

  it('a tap on the row does not submit the request; Enter in the password field does', async () => {
    let body: unknown
    let requests = 0
    server.use(http.post('*/api/v1/user/request-user-deletion', async ({ request }) => {
      requests++
      body = await request.json()
      return okEnvelope()
    }))
    const user = userEvent.setup()
    renderPage(withPeriod(12, [6, 12, 24]))
    await openDialog(user)
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(requests).toBe(0)
    expect(screen.queryByText('Required field')).not.toBeInTheDocument()

    await user.type(screen.getByLabelText('Password'), 'secret123{Enter}')
    await screen.findByLabelText('Confirmation code')
    expect(requests).toBe(1)
    expect(body).toEqual({ password: 'secret123' })
  })

  it('is not shown on the code phase', async () => {
    server.use(http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage(withPeriod(12, [6, 12, 24]))
    await goToCode(user)
    expect(screen.queryByRole('button', { name: rowName })).not.toBeInTheDocument()
  })
})

describe('the download', () => {
  const downloadName = 'Download my transactions'
  const downloadButton = () => screen.getByRole('button', { name: downloadName })
  const scheduleButton = () => screen.getByRole('button', { name: 'Schedule deletion' })

  function countedAccountList(counter: { calls: number }, fail: () => 'ok' | '500' | 'network' = () => 'ok') {
    return http.get('*/api/v1/account/get-account-list', () => {
      counter.calls++
      const mode = fail()
      if (mode === 'network') {
        return HttpResponse.error()
      }
      if (mode === '500') {
        return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })
      }
      return HttpResponse.json({ success: true, message: '', data: { items: fixtureAccounts } })
    })
  }

  it('starts nothing when the code step opens', async () => {
    const log: ExportLog = { calls: [] }
    const accounts = { calls: 0 }
    server.use(countedAccountList(accounts), ...coreHandlers(), exportHandler(log), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await new Promise((resolve) => setTimeout(resolve, 100))
    expect(accounts.calls).toBe(0)
    expect(log.calls).toEqual([])
    expect(downloads).toEqual([])
    expect(screen.queryByText(/Your transactions were downloaded/)).not.toBeInTheDocument()
  })

  it('is a card before the code field; a tap downloads the user\'s own accounts with the timeouts, and again on a second tap', async () => {
    const log: ExportLog = { calls: [] }
    const withShared = [...fixtureAccounts, { ...fixtureAccounts[0], id: 'a-shared', name: 'Partner wallet', owner: partner }]
    server.use(...coreHandlers({ accounts: withShared }), exportHandler(log), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const get = vi.spyOn(api, 'get')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    const title = screen.getByRole('heading', { name: 'Download your data first' })
    const card = title.parentElement!
    expect(card).toHaveClass('bg-econumo-card')
    expect(card.firstElementChild).toBe(title)
    const explanation = within(card).getByText('Before you enter the code, you can download a file with the transactions of your current accounts. Accounts you deleted earlier are not in it.')
    expect(within(card).getByRole('button', { name: downloadName })).toBe(downloadButton())
    const codeInput = screen.getByLabelText('Confirmation code')
    for (const el of [title, explanation, downloadButton()]) {
      expect(el.compareDocumentPosition(codeInput) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
    expect(screen.getByText('We sent a confirmation code to your email.').nextElementSibling).toBe(card)
    expect(screen.queryByRole('button', { name: 'Try the download again' })).not.toBeInTheDocument()

    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await within(card).findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(log.calls).toEqual(['a1,a2,a3,a-hidden'])
    expect(downloads).toEqual([expect.stringMatching(/^transactions-\d{4}-\d{2}-\d{2}\.csv$/)])
    const listCall = get.mock.calls.find(([url]) => String(url).includes('get-account-list'))
    expect(listCall?.[1]).toMatchObject({ timeout: 30_000 })
    const exportCall = get.mock.calls.find(([url]) => String(url).includes('export-transaction-list'))
    expect(exportCall?.[1]).toMatchObject({ timeout: 5 * 60_000 })

    expect(downloadButton()).toBeEnabled()
    await user.click(downloadButton())
    await waitFor(() => expect(downloads).toHaveLength(2))
    expect(log.calls).toHaveLength(2)
  })

  it('exports the freshly fetched account list, not the cached one', async () => {
    const log: ExportLog = { calls: [] }
    const fresh = [...fixtureAccounts, { ...fixtureAccounts[0], id: 'a-new', name: 'Made on another device' }]
    server.use(...coreHandlers({ accounts: fresh }), exportHandler(log), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(log.calls).toHaveLength(1)
    expect(log.calls[0].split(',').sort()).toEqual(['a-hidden', 'a-new', 'a1', 'a2', 'a3'])
  })

  it('says so and requests no file for a user who owns no account', async () => {
    const log: ExportLog = { calls: [] }
    server.use(
      ...coreHandlers({ accounts: [{ ...fixtureAccounts[0], id: 'a-shared', name: 'Partner wallet', owner: partner }] }),
      exportHandler(log),
      http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('You have no accounts of your own to export.')).toBeInTheDocument()
    expect(log.calls).toEqual([])
  })

  it('an unreachable account list ends as a failed download under the app\'s own retry policy; the same button tries again', async () => {
    const log: ExportLog = { calls: [] }
    const accounts = { calls: 0 }
    let mode: 'ok' | 'network' = 'network'
    server.use(countedAccountList(accounts, () => mode), ...coreHandlers(), exportHandler(log), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage(fixtureUser, createAppQueryClient())
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(downloadButton()).toBeEnabled()
    expect(scheduleButton()).toBeEnabled()
    expect(log.calls).toEqual([])

    mode = 'ok'
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(screen.queryByText('The download of your transactions failed.')).not.toBeInTheDocument()
    expect(accounts.calls).toBe(2)
    expect(log.calls).toEqual(['a1,a2,a3,a-hidden'])
  })

  it('a failed account list over cached accounts is a failed download', async () => {
    const log: ExportLog = { calls: [] }
    server.use(countedAccountList({ calls: 0 }, () => '500'), ...coreHandlers(), exportHandler(log), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(log.calls).toEqual([])
  })

  it('a failed file request shows the failure and the button works again', async () => {
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log, 500), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(downloadButton()).toBeEnabled()
    expect(scheduleButton()).toBeEnabled()

    server.use(exportHandler(log))
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(log.calls).toHaveLength(2)
  })

  it('disables both buttons while a download runs', async () => {
    let releaseExport: () => void = () => {}
    const exportReady = new Promise<void>((resolve) => {
      releaseExport = resolve
    })
    server.use(
      ...coreHandlers(),
      http.get('*/api/v1/transaction/export-transaction-list', async () => {
        await exportReady
        return new HttpResponse('transaction_id\n', { headers: { 'Content-Type': 'text/csv; charset=UTF-8' } })
      }),
      http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    await waitFor(() => expect(downloadButton()).toBeDisabled())
    expect(downloadButton()).toHaveAttribute('aria-busy', 'true')
    expect(scheduleButton()).toBeDisabled()
    releaseExport()
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(downloadButton()).toBeEnabled()
    expect(downloadButton()).not.toHaveAttribute('aria-busy')
    expect(scheduleButton()).toBeEnabled()
  })

  it('is disabled while the stored queue is loading', async () => {
    queueOverride.settled = false
    server.use(...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
    queueOverride.settled = undefined
    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    expect(scheduleButton()).toBeEnabled()
  })

  it('is disabled while a change waits to be sent', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }))
    server.use(...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(screen.getByText(/Some of your changes are still waiting to be sent/)).toBeInTheDocument()
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
  })

  it('is disabled offline', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    act(() => onlineManager.setOnline(false))
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
  })

  it('tracks a successful download only', async () => {
    vi.mocked(trackEvent).mockClear()
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log, 500), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_EXPORT)

    server.use(exportHandler(log))
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_EXPORT)
    expect(vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.TRANSACTION_EXPORT)).toHaveLength(1)
  })

  it('a tap does not submit the code form', async () => {
    let confirms = 0
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()),
      http.post('*/api/v1/user/confirm-user-deletion', () => {
        confirms++
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(confirms).toBe(0)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it('deleting without a download is allowed', async () => {
    const log: ExportLog = { calls: [] }
    let body: unknown
    server.use(
      ...coreHandlers(),
      exportHandler(log),
      http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()),
      http.post('*/api/v1/user/confirm-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(scheduleButton()).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(scheduleButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(body).toEqual({ code: '482913' })
    expect(log.calls).toEqual([])
    expect(downloads).toEqual([])
  })
})

describe('the confirm', () => {
  function codePhaseHandlers() {
    return [...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope())]
  }

  it('POSTs the code, clears the local data and goes to the sign-in page', async () => {
    let body: unknown
    let flagWhenSent: string | null = null
    let markerWhenSent: string | null = null
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', async ({ request }) => {
        body = await request.json()
        flagWhenSent = localStorage.getItem(CLEANUP_KEY)
        markerWhenSent = localStorage.getItem(IN_FLIGHT_KEY)
        return okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))

    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(body).toEqual({ code: '482913' })
    expect(Number(flagWhenSent)).toBeGreaterThan(0)
    expect(Number(markerWhenSent)).toBeGreaterThan(0)
    expect(signOutGate.owedAtStart).toHaveLength(1)
    expect(Number(signOutGate.owedAtStart[0])).toBeGreaterThan(0)
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('a failed local sign-out after the confirm leaves the clean-up owed to the next start', async () => {
    signOutGate.fail = true
    server.use(...codePhaseHandlers(), http.post('*/api/v1/user/confirm-user-deletion', () => okEnvelope()))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(signOutGate.calls).toBe(1))
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    expect(Number(localStorage.getItem(OWED_KEY))).toBeGreaterThan(0)
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()
  })

  it('a refused code shows the server message, stays on the code phase and drops the flag', async () => {
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '999999')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    expect(await screen.findByText('The confirmation code is not valid.')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
    expect(screen.getByLabelText('Confirmation code')).toBeInTheDocument()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem('token')).toBe('tok')
    expect(assign).not.toHaveBeenCalled()
  })

  it('is disabled while a change waits to be sent', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }))
    server.use(...codePhaseHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(screen.getByText(/Some of your changes are still waiting to be sent/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeDisabled()
  })

  it('is enabled with the queue empty', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    server.use(...codePhaseHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(screen.queryByText(/Some of your changes are still waiting to be sent/)).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
  })

  it('a refused change does not block Confirm', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    server.use(...codePhaseHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
  })

  it('a 401 on a first attempt is an ordinary expired session: nothing is wiped', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))

    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
    expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
    expect(getOps()).toHaveLength(1)
  })

  it('a 401 on another request while the confirm is in flight wipes nothing; the confirm decides', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    let releaseConfirm: () => void = () => {}
    const confirmHeld = new Promise<void>((resolve) => {
      releaseConfirm = resolve
    })
    let confirmArrived = false
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', async () => {
        confirmArrived = true
        await confirmHeld
        return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
      }),
      http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(confirmArrived).toBe(true))
    // a download started now would be cut off by the sign-out that follows the confirm
    expect(screen.getByRole('button', { name: 'Download my transactions' })).toBeDisabled()

    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(assign).not.toHaveBeenCalled()
    expect(getOps()).toHaveLength(1)

    releaseConfirm()
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
    expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
    expect(getOps()).toHaveLength(1)
  })

  describe('the in-flight marker is cleared once the confirm settles', () => {
    // a 401 elsewhere with a fresh flag finishes the clean-up only when no confirm is in flight
    async function siblingUnauthorizedRunsCleanup() {
      server.use(http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })))
      localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      assign.mockClear()
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    }

    async function confirmWith(response: () => Response) {
      server.use(...codePhaseHandlers(), http.post('*/api/v1/user/confirm-user-deletion', response))
      setToken('tok', 'u1')
      const user = userEvent.setup()
      renderPage()
      await goToCode(user)
      await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
      await user.type(screen.getByLabelText('Confirmation code'), '482913')
      await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    }

    it('after a success, only once the page finished its own clean-up', async () => {
      let releaseSignOut: () => void = () => {}
      signOutGate.hold = new Promise<void>((resolve) => {
        releaseSignOut = resolve
      })
      server.use(http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })))
      await confirmWith(() => okEnvelope())
      await waitFor(() => expect(signOutGate.calls).toBe(1))
      expect(localStorage.getItem(IN_FLIGHT_KEY)).not.toBeNull()
      expect(localStorage.getItem(OWED_KEY)).not.toBeNull()
      // a sibling 401 while the page signs out must not start a second clean-up
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await new Promise((resolve) => setTimeout(resolve, 20))
      expect(signOutGate.calls).toBe(1)

      signOutGate.hold = null
      releaseSignOut()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
      expect(signOutGate.calls).toBe(1)
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      setToken('tok', 'u1')
      await siblingUnauthorizedRunsCleanup()
    })

    it('after a timed-out confirm, which keeps the flag', async () => {
      const post = api.post.bind(api)
      let confirmConfig: unknown
      vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
        if (String(url).includes('confirm-user-deletion')) {
          confirmConfig = config
          return Promise.reject(new AxiosError('timeout of 60000ms exceeded', AxiosError.ECONNABORTED))
        }
        return post(url, data, config)
      })
      await confirmWith(() => okEnvelope())
      expect(await screen.findByText(/timeout|Something went wrong|try again/i)).toBeInTheDocument()
      expect(confirmConfig).toMatchObject({ timeout: 60_000 })
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
      expect(assign).not.toHaveBeenCalled()
      await siblingUnauthorizedRunsCleanup()
    })

    it('after a refused code', async () => {
      await confirmWith(() =>
        HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }))
      expect(await screen.findByText('The confirmation code is not valid.')).toBeInTheDocument()
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      await siblingUnauthorizedRunsCleanup()
    })

    it('after a network error', async () => {
      await confirmWith(() => HttpResponse.error())
      await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      await siblingUnauthorizedRunsCleanup()
    })
  })

  it('a 502 keeps the flag: the mark may have committed behind the proxy', async () => {
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Bad gateway', code: 0, exceptionType: 'x' }, { status: 502 })),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()
  })

  it('a 401 after an attempt that got no response finishes the deletion clean-up', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    let attempts = 0
    server.use(
      ...codePhaseHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () => {
        attempts++
        if (attempts === 1) {
          return HttpResponse.error()
        }
        return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(attempts).toBe(2)
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    await waitFor(() => expect(getOps()).toHaveLength(0))
  })
})

describe('the in-flight heartbeat', () => {
  // only the intervals are fake: the requests and the user events run on real time; the
  // waits are vi.waitFor, which polls on the real timers (testing-library's polls on setInterval)
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const handlers = () => [...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope())]

  async function startConfirm(response: () => Response | Promise<Response>) {
    server.use(...handlers(), http.post('*/api/v1/user/confirm-user-deletion', response))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    const page = renderPage()
    await goToCode(user)
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    return page
  }

  function held() {
    let release: () => void = () => {}
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    return { gate, release }
  }

  it('refreshes the stamp every 2 seconds while the confirm is held, then stops on success', async () => {
    const { gate, release } = held()
    let arrived = false
    await startConfirm(async () => {
      arrived = true
      await gate
      return okEnvelope()
    })
    await vi.waitFor(() => expect(arrived).toBe(true))
    localStorage.setItem(IN_FLIGHT_KEY, '1')
    act(() => {
      vi.advanceTimersByTime(2_000)
    })
    expect(Number(localStorage.getItem(IN_FLIGHT_KEY))).toBeGreaterThan(1)
    release()
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after a refused code', async () => {
    await startConfirm(() =>
      HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }))
    expect(await screen.findByText('The confirmation code is not valid.')).toBeInTheDocument()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after a network error', async () => {
    await startConfirm(() => HttpResponse.error())
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after a timed-out confirm', async () => {
    const post = api.post.bind(api)
    vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
      if (String(url).includes('confirm-user-deletion')) {
        return Promise.reject(new AxiosError('timeout of 60000ms exceeded', AxiosError.ECONNABORTED))
      }
      return post(url, data, config)
    })
    await startConfirm(() => okEnvelope())
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops when the page unmounts mid-confirm', async () => {
    const { gate, release } = held()
    let arrived = false
    const page = await startConfirm(async () => {
      arrived = true
      await gate
      return HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 })
    })
    await vi.waitFor(() => expect(arrived).toBe(true))
    expect(vi.getTimerCount()).toBe(1)
    page.unmount()
    expect(vi.getTimerCount()).toBe(0)
    localStorage.setItem(IN_FLIGHT_KEY, '1')
    vi.advanceTimersByTime(4_000)
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBe('1')
    release()
    await vi.waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
  })
})

it('offline, both submit buttons are disabled', async () => {
  server.use(...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
  const user = userEvent.setup()
  renderPage()
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Send confirmation code' })).toBeDisabled()
  act(() => onlineManager.setOnline(true))
  await goToCode(user)
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeDisabled()
})

describe('the sign-in page after a deletion request', () => {
  function renderSignIn() {
    server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const router = createMemoryRouter([{ path: '/login', element: <LoginPage /> }], { initialEntries: ['/login?reason=deletion-scheduled'] })
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    )
  }

  it('says in how many days the data will be deleted', async () => {
    window.econumoConfig = { USER_DELETION_DAYS: 30 }
    renderSignIn()
    expect(await screen.findByText('Your data will be deleted in 30 days. Sign in before then to keep it.')).toBeInTheDocument()
  })

  it('uses the singular for one day', async () => {
    window.econumoConfig = { USER_DELETION_DAYS: 1 }
    renderSignIn()
    expect(await screen.findByText('Your data will be deleted in 1 day. Sign in before then to keep it.')).toBeInTheDocument()
  })

  it('promises no date when the operator deletes by hand', async () => {
    window.econumoConfig = { USER_DELETION_DAYS: 0 }
    renderSignIn()
    expect(
      await screen.findByText('Your data will be deleted after a manual review of your request. Sign in before then to keep it.'),
    ).toBeInTheDocument()
    expect(screen.queryByText(/in 0 days/)).not.toBeInTheDocument()
  })

  it('promises nothing about timing when the page talks to another server', async () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true, USER_DELETION_DAYS: 30 }
    selfHosted(true)
    backendHost('https://other.example.test')
    renderSignIn()
    expect(await screen.findByText('Your data is scheduled for deletion. Sign in to keep it.')).toBeInTheDocument()
    expect(screen.queryByText(/30 days/)).not.toBeInTheDocument()
  })
})
