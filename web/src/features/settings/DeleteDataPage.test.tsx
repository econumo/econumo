import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { AxiosError } from 'axios'
import { createAppQueryClient } from '@/lib/appQueryClient'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureConnections, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { setToken } from '@/lib/storage'
import { api, apiUrl } from '@/api/client'
import { addChange, settleRefused } from '@/features/pendingWrites/queue'
import { getOps, loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { LoginPage } from '@/features/auth/LoginPage'
import { backendHost, selfHosted } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { deletionPending, onDeletionRefused } from '@/features/apps/appKeys'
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

// records this device's push pass and can replace it; the real one runs otherwise
const pushPass = vi.hoisted(() => ({ impl: null as null | ((userId: string) => Promise<void>), calls: [] as string[] }))
vi.mock('@/features/notifications/push/operations', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/notifications/push/operations')>()
  return {
    ...real,
    signOutPushDevice: async (userId: string, stillValid: () => boolean) => {
      pushPass.calls.push(userId)
      return pushPass.impl ? pushPass.impl(userId) : real.signOutPushDevice(userId, stillValid)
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
      { path: '/settings/connections', element: <div>Connections page</div> },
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

// the first two steps answered: the code is emailed, and accepted
function stepHandlers() {
  return [
    http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()),
    http.post('*/api/v1/user/confirm-user-deletion', () => okEnvelope()),
  ]
}

async function goToCode(user: ReturnType<typeof userEvent.setup>, withPassword = true) {
  if (withPassword) {
    await user.type(screen.getByLabelText('Password'), 'secret123')
  }
  await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
  await screen.findByLabelText('Confirmation code')
}

// vi.waitFor polls on the real timers, so this also works where setInterval is faked
async function goToFinish(user: ReturnType<typeof userEvent.setup>, { unlock = true } = {}) {
  await goToCode(user)
  await user.type(screen.getByLabelText('Confirmation code'), '482913')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  await vi.waitFor(() => expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument())
  if (unlock) {
    const download = screen.getByRole('button', { name: 'Download my transactions' })
    await vi.waitFor(() => expect(download).toBeEnabled())
    await user.click(download)
    await vi.waitFor(() => expect(screen.getByText('Your transactions were downloaded.')).toBeInTheDocument())
  }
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
  pushPass.impl = null
  pushPass.calls = []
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
    const heading = screen.getByRole('heading', { name: 'Enter the code' })
    expect(heading.nextElementSibling).toHaveTextContent('We sent a confirmation code to your email.')
    expect(screen.queryByRole('heading', { name: 'Confirm deletion' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'What will be deleted' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Schedule deletion' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Download my transactions' })).not.toBeInTheDocument()
    expect(screen.queryByText(/cancels the deletion/)).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    const action = screen.getByRole('button', { name: 'Continue' })
    expect(action).toHaveAttribute('type', 'submit')
    expect(action).toHaveClass('bg-primary')
    expect(action).not.toHaveClass('text-destructive')
    expect(log.calls).toEqual([])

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

describe('the apps line', () => {
  const line = 'Apps you connected are asked to delete the data they keep about you.'

  it('is shown where apps are available', () => {
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
    server.use(...coreHandlers())
    renderPage()
    const box = screen.getByRole('heading', { name: 'What will be deleted' }).parentElement!
    expect(within(box).getByText(line)).toBeInTheDocument()
  })

  it('is absent with apps off', () => {
    window.econumoConfig = { APPS: false, MCP_URL: window.location.origin + '/mcp' }
    server.use(...coreHandlers())
    renderPage()
    expect(screen.queryByText(line)).not.toBeInTheDocument()
  })

  it('is absent without the OAuth server', () => {
    window.econumoConfig = { APPS: true }
    server.use(...coreHandlers())
    renderPage()
    expect(screen.queryByText(line)).not.toBeInTheDocument()
  })
})

describe('the sharing note', () => {
  const note = /keep seeing the accounts and budgets you shared until your data is deleted/
  const linkName = 'Open Shared access'

  it('with a connection, ends the box with the note and a link to the sharing settings', async () => {
    server.use(...coreHandlers({ connections: fixtureConnections }))
    renderPage()
    const box = screen.getByRole('heading', { name: 'What will be deleted' }).parentElement!
    const text = await within(box).findByText(note)
    expect(text).toHaveTextContent('To stop sharing sooner, remove the connection yourself before you continue.')
    expect(box.lastElementChild).toBe(text.closest('p'))
    const link = within(box).getByRole('link', { name: linkName })
    expect(link).toHaveAttribute('href', '/settings/connections')
  })

  it('following the link is tracked once and opens the sharing settings', async () => {
    server.use(...coreHandlers({ connections: fixtureConnections }))
    vi.mocked(trackEvent).mockClear()
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('link', { name: linkName }))
    expect(await screen.findByText('Connections page')).toBeInTheDocument()
    expect(vi.mocked(trackEvent).mock.calls.filter(([key]) => key === METRICS.USER_DELETE_DATA_OPEN_SHARING)).toHaveLength(1)
  })

  it('is absent without connections', async () => {
    let asked = false
    server.use(...coreHandlers())
    server.use(http.get('*/api/v1/connection/get-connection-list', () => {
      asked = true
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }))
    renderPage()
    await waitFor(() => expect(asked).toBe(true))
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: linkName })).not.toBeInTheDocument()
  })

  it('is absent while the connections are loading, and when they failed', async () => {
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    server.use(...coreHandlers())
    server.use(http.get('*/api/v1/connection/get-connection-list', async () => {
      await held
      return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })
    }))
    const { queryClient } = renderPage()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    release()
    await waitFor(() => expect(queryClient.getQueryState(['connections'])?.status).toBe('error'))
    expect(screen.queryByText(note)).not.toBeInTheDocument()
  })

  it('is not shown on the code and finish steps', async () => {
    server.use(...coreHandlers({ connections: fixtureConnections }), exportHandler({ calls: [] }), ...stepHandlers())
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await screen.findByText(note)
    await goToCode(user)
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: linkName })).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await screen.findByRole('heading', { name: 'Confirm deletion' })
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: linkName })).not.toBeInTheDocument()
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

describe('the code step', () => {
  const continueButton = () => screen.getByRole('button', { name: 'Continue' })

  it('sends exactly the code as an ordinary request and opens the finish step', async () => {
    let body: unknown
    let flagWhenSent: string | null = 'unset'
    let markerWhenSent: string | null = 'unset'
    server.use(...stepHandlers())
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      http.post('*/api/v1/user/confirm-user-deletion', async ({ request }) => {
        body = await request.json()
        flagWhenSent = localStorage.getItem(CLEANUP_KEY)
        markerWhenSent = localStorage.getItem(IN_FLIGHT_KEY)
        return okEnvelope()
      }),
    )
    vi.mocked(trackEvent).mockClear()
    const post = vi.spyOn(api, 'post')
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(continueButton())
    expect(await screen.findByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(body).toEqual({ code: '482913' })
    expect(flagWhenSent).toBeNull()
    expect(markerWhenSent).toBeNull()
    const confirmCall = post.mock.calls.find(([url]) => String(url).includes('confirm-user-deletion'))
    // a check that never answers must not leave Continue disabled for good
    expect((confirmCall?.[2] as { timeout?: number } | undefined)?.timeout).toBe(30_000)
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(localStorage.getItem('token')).toBe('tok')
    expect(signOutGate.calls).toBe(0)
    expect(assign).not.toHaveBeenCalled()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.USER_DELETE_DATA)
    expect(vi.mocked(trackEvent).mock.calls.filter(([key]) => key === METRICS.USER_DELETE_DATA_CONFIRM_CODE)).toHaveLength(1)
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
  })

  it('a check that times out shows the no-response message, keeps the code and enables Continue', async () => {
    server.use(...stepHandlers(), ...coreHandlers())
    const post = api.post.bind(api)
    let confirmConfig: unknown
    vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
      if (String(url).includes('confirm-user-deletion')) {
        confirmConfig = config
        return Promise.reject(new AxiosError('timeout of 30000ms exceeded', AxiosError.ECONNABORTED))
      }
      return post(url, data, config)
    })
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(continueButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong')
    expect(confirmConfig).toMatchObject({ timeout: 30_000 })
    await waitFor(() => expect(continueButton()).toBeEnabled())
    expect(screen.getByLabelText('Confirmation code')).toHaveValue('482913')
    expect(screen.queryByRole('heading', { name: 'Confirm deletion' })).not.toBeInTheDocument()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(assign).not.toHaveBeenCalled()
  })

  it('a wrong code shows the server message as an alert and stays on the step', async () => {
    server.use(...stepHandlers())
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    vi.mocked(trackEvent).mockClear()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '999999')
    await user.click(continueButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.USER_DELETE_DATA_CONFIRM_CODE)
    expect(screen.getByLabelText('Confirmation code')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Confirm deletion' })).not.toBeInTheDocument()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem('token')).toBe('tok')
    expect(assign).not.toHaveBeenCalled()
    await waitFor(() => expect(continueButton()).toBeEnabled())
  })

  it('a second tap after a lost response sends a fresh key and opens the finish step', async () => {
    const keys: (string | null)[] = []
    server.use(...stepHandlers())
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', ({ request }) => {
        keys.push(request.headers.get('Idempotency-Key'))
        return keys.length === 1 ? HttpResponse.error() : okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(continueButton())
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    await waitFor(() => expect(continueButton()).toBeEnabled())
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    await user.click(continueButton())
    expect(await screen.findByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(keys).toHaveLength(2)
    expect(keys[0]).toBeTruthy()
    expect(keys[1]).toBeTruthy()
    expect(keys[1]).not.toBe(keys[0])
  })

  it('a 401 is an ordinary expired session: nothing is wiped', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    server.use(...stepHandlers())
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(continueButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
    expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
    expect(signOutGate.calls).toBe(0)
    expect(getOps()).toHaveLength(1)
  })

  it('is disabled while the code is being checked', async () => {
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    server.use(...stepHandlers())
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/confirm-user-deletion', async () => {
        await held
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(continueButton())
    await waitFor(() => expect(continueButton()).toBeDisabled())
    release()
    expect(await screen.findByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
  })

  it('focuses a fresh code field once the password step succeeds', async () => {
    server.use(...coreHandlers(), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    const passwordInput = screen.getByLabelText('Password')
    await goToCode(user)
    const codeInput = screen.getByLabelText('Confirmation code')
    expect(codeInput).toHaveAttribute('id', 'dd-code')
    expect(codeInput).not.toBe(passwordInput)
    expect(codeInput).toHaveFocus()
  })

  it('focuses the code field on the passwordless path too', async () => {
    server.use(...coreHandlers(), ...stepHandlers())
    const user = userEvent.setup()
    renderPage({ ...fixtureUser, hasPassword: false })
    await goToCode(user, false)
    expect(screen.getByLabelText('Confirmation code')).toHaveFocus()
  })

  it('is disabled offline', async () => {
    server.use(...coreHandlers(), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(continueButton()).toBeEnabled()
    act(() => onlineManager.setOnline(false))
    expect(continueButton()).toBeDisabled()
  })
})

describe('the finish step', () => {
  const downloadButton = () => screen.getByRole('button', { name: 'Download my transactions' })
  const scheduleButton = () => screen.getByRole('button', { name: 'Schedule deletion' })
  const skipName = 'Continue without the file'

  it('lays out the card, the sentence and the locked final button', async () => {
    server.use(...coreHandlers({ user: { ...fixtureUser, inactivityMonths: 12, inactivityChoices: [6, 12] } }), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage({ ...fixtureUser, inactivityMonths: 12, inactivityChoices: [6, 12] })
    await goToFinish(user, { unlock: false })
    const heading = screen.getByRole('heading', { name: 'Confirm deletion' })
    const title = screen.getByRole('heading', { name: 'Download your data' })
    const card = title.parentElement!
    expect(heading.nextElementSibling).toBe(card)
    expect(card).toHaveClass('bg-econumo-card')
    expect(card.firstElementChild).toBe(title)
    expect(within(card).getByText('Download a file with the transactions of your accounts. You can schedule the deletion once you have it.')).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Download my transactions' })).toBe(downloadButton())
    expect(screen.queryByText(/deleted earlier/)).not.toBeInTheDocument()
    expect(screen.queryByText('We sent a confirmation code to your email.')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'What will be deleted' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Automatic deletion after inactivity/ })).not.toBeInTheDocument()
    const cancel = screen.getByText('Signing in again before your data is deleted cancels the deletion.')
    expect(cancel.nextElementSibling).toBe(scheduleButton())
    expect(scheduleButton()).toHaveAttribute('type', 'submit')
    expect(scheduleButton()).toHaveClass('text-destructive')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('the final button is locked when the step opens, with no skip control', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    expect(scheduleButton()).toBeDisabled()
    expect(screen.queryByRole('button', { name: skipName })).not.toBeInTheDocument()
  })

  it('a successful download unlocks it; no skip control', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    expect(scheduleButton()).toBeEnabled()
    expect(screen.queryByRole('button', { name: skipName })).not.toBeInTheDocument()
  })

  it('"nothing to export" unlocks it', async () => {
    server.use(
      ...coreHandlers({ accounts: [{ ...fixtureAccounts[0], id: 'a-shared', name: 'Partner wallet', owner: partner }] }),
      exportHandler({ calls: [] }),
      ...stepHandlers(),
    )
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('You have no accounts of your own to export.')).toBeInTheDocument()
    expect(scheduleButton()).toBeEnabled()
    expect(screen.queryByRole('button', { name: skipName })).not.toBeInTheDocument()
  })

  it('after a failed download it stays locked until "Continue without the file"', async () => {
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log, 500), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    const failed = await screen.findByText('The download of your transactions failed.')
    expect(scheduleButton()).toBeDisabled()
    const skip = screen.getByRole('button', { name: skipName })
    expect(skip).toHaveAttribute('type', 'button')
    expect(failed.compareDocumentPosition(skip) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(skip).not.toHaveClass('text-destructive')

    vi.mocked(trackEvent).mockClear()
    await user.click(skip)
    expect(vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.USER_DELETE_DATA_SKIP_EXPORT)).toHaveLength(1)
    expect(scheduleButton()).toBeEnabled()
    expect(downloadButton()).toBeEnabled()
    expect(screen.queryByRole('button', { name: skipName })).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it('stays unlocked when a download fails after one succeeded', async () => {
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    server.use(exportHandler(log, 500))
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(scheduleButton()).toBeEnabled()
    expect(screen.queryByRole('button', { name: skipName })).not.toBeInTheDocument()
  })

  it('schedules after "Continue without the file", with no file saved', async () => {
    let body: unknown
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }, 500),
      ...stepHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    await user.click(await screen.findByRole('button', { name: skipName }))
    await user.click(scheduleButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(body).toEqual({ code: '482913' })
    expect(downloads).toEqual([])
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

  it('starts nothing when the finish step opens', async () => {
    const log: ExportLog = { calls: [] }
    const accounts = { calls: 0 }
    server.use(countedAccountList(accounts), ...coreHandlers(), exportHandler(log), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await new Promise((resolve) => setTimeout(resolve, 100))
    expect(accounts.calls).toBe(0)
    expect(log.calls).toEqual([])
    expect(downloads).toEqual([])
    expect(screen.queryByText(/Your transactions were downloaded/)).not.toBeInTheDocument()
  })

  it('a tap downloads the user\'s own accounts with the timeouts, and again on a second tap', async () => {
    const log: ExportLog = { calls: [] }
    const withShared = [...fixtureAccounts, { ...fixtureAccounts[0], id: 'a-shared', name: 'Partner wallet', owner: partner }]
    server.use(...coreHandlers({ accounts: withShared }), exportHandler(log), ...stepHandlers())
    const get = vi.spyOn(api, 'get')
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    const card = screen.getByRole('heading', { name: 'Download your data' }).parentElement!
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
    server.use(...coreHandlers({ accounts: fresh }), exportHandler(log), ...stepHandlers())
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
    await goToFinish(user)
    expect(log.calls).toHaveLength(1)
    expect(log.calls[0].split(',').sort()).toEqual(['a-hidden', 'a-new', 'a1', 'a2', 'a3'])
  })

  it('says so and requests no file for a user who owns no account', async () => {
    const log: ExportLog = { calls: [] }
    server.use(
      ...coreHandlers({ accounts: [{ ...fixtureAccounts[0], id: 'a-shared', name: 'Partner wallet', owner: partner }] }),
      exportHandler(log),
      ...stepHandlers(),
    )
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('You have no accounts of your own to export.')).toBeInTheDocument()
    expect(log.calls).toEqual([])
  })

  it('an unreachable account list ends as a failed download under the app\'s own retry policy; the same button tries again', async () => {
    const log: ExportLog = { calls: [] }
    const accounts = { calls: 0 }
    let mode: 'ok' | 'network' = 'network'
    server.use(countedAccountList(accounts, () => mode), ...coreHandlers(), exportHandler(log), ...stepHandlers())
    const user = userEvent.setup()
    renderPage(fixtureUser, createAppQueryClient())
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(downloadButton()).toBeEnabled()
    expect(scheduleButton()).toBeDisabled()
    expect(log.calls).toEqual([])

    mode = 'ok'
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(screen.queryByText('The download of your transactions failed.')).not.toBeInTheDocument()
    expect(accounts.calls).toBe(2)
    expect(log.calls).toEqual(['a1,a2,a3,a-hidden'])
    expect(scheduleButton()).toBeEnabled()
  })

  it('a failed account list over cached accounts is a failed download', async () => {
    const log: ExportLog = { calls: [] }
    server.use(countedAccountList({ calls: 0 }, () => '500'), ...coreHandlers(), exportHandler(log), ...stepHandlers())
    const user = userEvent.setup()
    const { queryClient } = renderPage()
    queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(log.calls).toEqual([])
  })

  it('a failed file request shows the failure and the button works again', async () => {
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log, 500), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('The download of your transactions failed.')).toBeInTheDocument()
    expect(downloadButton()).toBeEnabled()
    expect(scheduleButton()).toBeDisabled()

    server.use(exportHandler(log))
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(log.calls).toHaveLength(2)
    expect(scheduleButton()).toBeEnabled()
  })

  it('disables both buttons while a download runs', async () => {
    let releaseExport: () => void = () => {}
    const exportReady = new Promise<void>((resolve) => {
      releaseExport = resolve
    })
    let held = false
    server.use(
      ...coreHandlers(),
      http.get('*/api/v1/transaction/export-transaction-list', async () => {
        if (held) {
          await exportReady
        }
        return new HttpResponse('transaction_id\n', { headers: { 'Content-Type': 'text/csv; charset=UTF-8' } })
      }),
      ...stepHandlers(),
    )
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    held = true
    await user.click(downloadButton())
    await waitFor(() => expect(downloadButton()).toBeDisabled())
    expect(downloadButton()).toHaveAttribute('aria-busy', 'true')
    expect(scheduleButton()).toBeDisabled()
    releaseExport()
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    expect(downloadButton()).not.toHaveAttribute('aria-busy')
    expect(scheduleButton()).toBeEnabled()
  })

  it('is disabled while the stored queue is loading', async () => {
    queueOverride.settled = false
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
    queueOverride.settled = undefined
    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    expect(await screen.findByText('Your transactions were downloaded.')).toBeInTheDocument()
    expect(scheduleButton()).toBeEnabled()
  })

  it('is disabled while a change waits to be sent', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }))
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
    expect(screen.getByText(/Some of your changes are still waiting to be sent/)).toBeInTheDocument()
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
  })

  it('is disabled offline', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    expect(scheduleButton()).toBeEnabled()
    act(() => onlineManager.setOnline(false))
    expect(downloadButton()).toBeDisabled()
    expect(scheduleButton()).toBeDisabled()
  })

  it('tracks a successful download only', async () => {
    vi.mocked(trackEvent).mockClear()
    const log: ExportLog = { calls: [] }
    server.use(...coreHandlers(), exportHandler(log, 500), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user, { unlock: false })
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

  it('a tap does not submit the schedule form', async () => {
    let schedules = 0
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      ...stepHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', () => {
        schedules++
        return okEnvelope()
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    await user.click(downloadButton())
    await waitFor(() => expect(downloads).toHaveLength(2))
    expect(schedules).toBe(0)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })
})

describe('the schedule request', () => {
  function finishHandlers() {
    return [...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers()]
  }

  async function schedule(user: ReturnType<typeof userEvent.setup>) {
    await goToFinish(user)
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
  }

  it('POSTs the confirmed code, clears the local data and goes to the sign-in page', async () => {
    let body: unknown
    let flagWhenSent: string | null = null
    let markerWhenSent: string | null = null
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        body = await request.json()
        flagWhenSent = localStorage.getItem(CLEANUP_KEY)
        markerWhenSent = localStorage.getItem(IN_FLIGHT_KEY)
        return okEnvelope()
      }),
    )
    vi.mocked(trackEvent).mockClear()
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)

    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(body).toEqual({ code: '482913' })
    expect(Number(flagWhenSent)).toBeGreaterThan(0)
    expect(Number(markerWhenSent)).toBeGreaterThan(0)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_DELETE_DATA)
    expect(signOutGate.owedAtStart).toHaveLength(1)
    expect(Number(signOutGate.owedAtStart[0])).toBeGreaterThan(0)
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('a failed local sign-out after the schedule leaves the clean-up owed to the next start', async () => {
    signOutGate.fail = true
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => okEnvelope()))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(signOutGate.calls).toBe(1))
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    expect(Number(localStorage.getItem(OWED_KEY))).toBeGreaterThan(0)
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()
  })

  it('a refusal returns to the first step with the server message and drops the flag', async () => {
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'The code is expired', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    vi.mocked(trackEvent).mockClear()
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('The code is expired')
    expect(screen.getByLabelText('Password')).toHaveValue('')
    expect(screen.getByRole('heading', { name: 'What will be deleted' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send confirmation code' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Schedule deletion' })).not.toBeInTheDocument()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(localStorage.getItem('token')).toBe('tok')
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.USER_DELETE_DATA)
    expect(assign).not.toHaveBeenCalled()

    // a new code starts the later steps afresh: the code field is empty, the final button locked again
    await goToCode(user)
    expect(screen.getByLabelText('Confirmation code')).toHaveValue('')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await screen.findByRole('heading', { name: 'Confirm deletion' })
    expect(screen.queryByText('Your transactions were downloaded.')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeDisabled()
  })

  it('is disabled when a change starts waiting to be sent after the download', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    server.use(...finishHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    expect(screen.queryByText(/Some of your changes are still waiting to be sent/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled()
    await act(() => mutate((ops) => addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 })))
    expect(await screen.findByText(/Some of your changes are still waiting to be sent/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeDisabled()
  })

  it('a refused change does not block it', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    server.use(...finishHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
  })

  it('a 401 on a first attempt is an ordinary expired session: nothing is wiped', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await schedule(user)

    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
    expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
    expect(getOps()).toHaveLength(1)
  })

  it('a 401 on another request while the schedule is in flight wipes nothing; the schedule decides', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    let releaseSchedule: () => void = () => {}
    const scheduleHeld = new Promise<void>((resolve) => {
      releaseSchedule = resolve
    })
    let scheduleArrived = false
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', async () => {
        scheduleArrived = true
        await scheduleHeld
        return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
      }),
      http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 }),
      ),
    )
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(scheduleArrived).toBe(true))
    // a download started now would be cut off by the sign-out that follows the schedule
    expect(screen.getByRole('button', { name: 'Download my transactions' })).toBeDisabled()

    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(assign).not.toHaveBeenCalled()
    expect(getOps()).toHaveLength(1)

    releaseSchedule()
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
    expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
    expect(getOps()).toHaveLength(1)
  })

  describe('the in-flight marker is cleared once the schedule settles', () => {
    // a 401 elsewhere with a fresh flag finishes the clean-up only when no schedule is in flight
    async function siblingUnauthorizedRunsCleanup() {
      server.use(http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })))
      localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      assign.mockClear()
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    }

    async function scheduleWith(response: () => Response) {
      server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', response))
      setToken('tok', 'u1')
      const user = userEvent.setup()
      renderPage()
      await schedule(user)
    }

    it('after a success, only once the page finished its own clean-up', async () => {
      let releaseSignOut: () => void = () => {}
      signOutGate.hold = new Promise<void>((resolve) => {
        releaseSignOut = resolve
      })
      server.use(http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })))
      await scheduleWith(() => okEnvelope())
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

    it('after a timed-out schedule, which keeps the flag', async () => {
      const post = api.post.bind(api)
      let scheduleConfig: unknown
      vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
        if (String(url).includes('schedule-user-deletion')) {
          scheduleConfig = config
          return Promise.reject(new AxiosError('timeout of 60000ms exceeded', AxiosError.ECONNABORTED))
        }
        return post(url, data, config)
      })
      await scheduleWith(() => okEnvelope())
      expect(await screen.findByText(/timeout|Something went wrong|try again/i)).toBeInTheDocument()
      expect(scheduleConfig).toMatchObject({ timeout: 60_000 })
      expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled()
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
      expect(assign).not.toHaveBeenCalled()
      await siblingUnauthorizedRunsCleanup()
    })

    it('after a refusal', async () => {
      await scheduleWith(() =>
        HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }))
      expect(await screen.findByText('The confirmation code is not valid.')).toBeInTheDocument()
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      await siblingUnauthorizedRunsCleanup()
    })

    it('after a network error', async () => {
      await scheduleWith(() => HttpResponse.error())
      await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
      expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
      await siblingUnauthorizedRunsCleanup()
    })
  })

  it('the password and its error are gone once the code is sent, so a restart asks afresh', async () => {
    let requests = 0
    server.use(...finishHandlers())
    server.use(
      http.post('*/api/v1/user/request-user-deletion', () => {
        requests++
        return requests === 1
          ? HttpResponse.json({ success: false, message: 'Invalid', code: 400, errors: { password: ['Wrong password'] } }, { status: 400 })
          : okEnvelope()
      }),
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'The code is expired', code: 400, errors: {} }, { status: 400 })),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'nope')
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    expect(await screen.findByText('Wrong password')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Password'))
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('The code is expired')
    expect(screen.getByLabelText('Password')).toHaveValue('')
    expect(screen.getByLabelText('Password')).not.toHaveAttribute('aria-invalid')
    expect(screen.queryByText('Wrong password')).not.toBeInTheDocument()
  })

  it('after a restart the final request carries the newly confirmed code', async () => {
    const bodies: unknown[] = []
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        bodies.push(await request.json())
        return bodies.length === 1
          ? HttpResponse.json({ success: false, message: 'The code is expired', code: 400, errors: {} }, { status: 400 })
          : okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await screen.findByRole('alert')
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '135790')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    const download = await screen.findByRole('button', { name: 'Download my transactions' })
    await waitFor(() => expect(download).toBeEnabled())
    await user.click(download)
    await screen.findByText('Your transactions were downloaded.')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(bodies).toEqual([{ code: '482913' }, { code: '135790' }])
  })

  // The unanswered attempt may have landed and marked the user; the second tap
  // then finds the request consumed. Only the next 401 can tell.
  it('a refusal after an attempt that got no response keeps the flag; the next 401 finishes the clean-up', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    let attempts = 0
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', () => {
        attempts++
        return attempts === 1
          ? HttpResponse.error()
          : HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 })
      }),
      http.get('*/api/v1/secure', () =>
        HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })),
    )
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(attempts).toBe(2)
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(assign).not.toHaveBeenCalled()

    await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    await waitFor(() => expect(getOps()).toHaveLength(0))
  })

  describe('the kept flag carries the unanswered tap\'s time', () => {
    const T0 = Date.UTC(2026, 11, 5, 10, 0, 0)
    let now = T0

    // tap 1 at T0 gets no response; tap 2 at T0+9min is refused with a 400
    async function unansweredThenRefused(user: ReturnType<typeof userEvent.setup>) {
      setToken('tok', 'u1')
      await loadPendingWrites('u1')
      await mutate((ops) => settleRefused(
        addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
      localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
      let attempts = 0
      server.use(
        ...finishHandlers(),
        http.post('*/api/v1/user/schedule-user-deletion', () => {
          attempts++
          return attempts === 1
            ? HttpResponse.error()
            : HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 })
        }),
        http.get('*/api/v1/secure', () =>
          HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })),
      )
      renderPage()
      await schedule(user)
      await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(String(T0))
      now = T0 + 9 * 60_000
      await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
      expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
      expect(attempts).toBe(2)
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(String(T0))
    }

    beforeEach(() => {
      now = T0
      vi.spyOn(Date, 'now').mockImplementation(() => now)
    })

    it('a 401 more than 10 minutes after the unanswered tap is an ordinary expiry', async () => {
      const user = userEvent.setup()
      await unansweredThenRefused(user)
      now = T0 + 11 * 60_000
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
      expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
      expect(localStorage.getItem('econumo.query-cache')).toBe('{"stale":"finances"}')
      expect(getOps()).toHaveLength(1)
    })

    it('a 401 within 10 minutes of the unanswered tap still runs the clean-up', async () => {
      const user = userEvent.setup()
      await unansweredThenRefused(user)
      now = T0 + 9 * 60_000 + 30_000
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
      expect(localStorage.getItem('token')).toBeNull()
    })

    it('a new code sent after the refusal drops the flag: the account was not marked', async () => {
      const user = userEvent.setup()
      await unansweredThenRefused(user)
      await user.type(screen.getByLabelText('Password'), 'secret123')
      await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
      await screen.findByLabelText('Confirmation code')
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
      await expect(api.get(apiUrl('/api/v1/secure'))).rejects.toThrow()
      await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=expired'))
      expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
      expect(getOps()).toHaveLength(1)
    })
  })

  // The clean-up flag is changed only by the tab that owns the value it changes.
  describe('the flag is compared before it is changed', () => {
    const T0 = Date.UTC(2026, 11, 5, 10, 0, 0)
    let now = T0

    beforeEach(() => {
      now = T0
      vi.spyOn(Date, 'now').mockImplementation(() => now)
    })

    // tap 1 at T0 gets no response; tap 2 at T0+1min gets `second`, after `during` ran
    async function unansweredThen(user: ReturnType<typeof userEvent.setup>, second: () => Response, during: () => void = () => {}) {
      let attempts = 0
      server.use(
        ...finishHandlers(),
        http.post('*/api/v1/user/schedule-user-deletion', () => {
          attempts++
          if (attempts === 1) {
            return HttpResponse.error()
          }
          during()
          return second()
        }),
      )
      setToken('tok', 'u1')
      renderPage()
      await schedule(user)
      await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(String(T0))
      now = T0 + 60_000
      await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    }

    const refused = () =>
      HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 })

    it('a refusal leaves the flag absent when another tab removed it meanwhile', async () => {
      const user = userEvent.setup()
      await unansweredThen(user, refused, () => localStorage.removeItem(CLEANUP_KEY))
      expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    })

    it('a refusal keeps a stamp another tab wrote meanwhile', async () => {
      const user = userEvent.setup()
      const other = String(T0 + 30_000)
      await unansweredThen(user, refused, () => localStorage.setItem(CLEANUP_KEY, other))
      expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(other)
    })

    it('a refused first tap keeps a stamp another tab wrote meanwhile', async () => {
      const other = String(T0 + 30_000)
      server.use(
        ...finishHandlers(),
        http.post('*/api/v1/user/schedule-user-deletion', () => {
          localStorage.setItem(CLEANUP_KEY, other)
          return refused()
        }),
      )
      setToken('tok', 'u1')
      const user = userEvent.setup()
      renderPage()
      await schedule(user)
      expect(await screen.findByRole('alert')).toHaveTextContent('The confirmation code is not valid.')
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(other)
    })

    it('a 429 after an unanswered tap restores that tap\'s stamp and stays on the finish step', async () => {
      const user = userEvent.setup()
      await unansweredThen(user, () =>
        HttpResponse.json({ success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} }, { status: 429 }))
      expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts. Try again later.')
      expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(String(T0))
    })

    it('a code request removes the flag it saw when sent, not a newer stamp', async () => {
      const X = String(T0 - 60_000)
      const Y = String(T0 + 1)
      localStorage.setItem(CLEANUP_KEY, X)
      server.use(...coreHandlers(), http.post('*/api/v1/user/request-user-deletion', () => {
        localStorage.setItem(CLEANUP_KEY, Y)
        return okEnvelope()
      }))
      const user = userEvent.setup()
      renderPage()
      await goToCode(user)
      expect(localStorage.getItem(CLEANUP_KEY)).toBe(Y)
    })

    it('a code request removes the flag it saw when sent while it is unchanged', async () => {
      localStorage.setItem(CLEANUP_KEY, String(T0 - 60_000))
      server.use(...coreHandlers(), http.post('*/api/v1/user/request-user-deletion', () => okEnvelope()))
      const user = userEvent.setup()
      renderPage()
      await goToCode(user)
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    })

    it('a code request answered after the page unmounted still removes the flag it saw', async () => {
      localStorage.setItem(CLEANUP_KEY, String(T0 - 60_000))
      let release: () => void = () => {}
      const held = new Promise<void>((resolve) => {
        release = resolve
      })
      let arrived = false
      server.use(...coreHandlers(), http.post('*/api/v1/user/request-user-deletion', async () => {
        arrived = true
        await held
        return okEnvelope()
      }))
      const user = userEvent.setup()
      const { unmount, queryClient } = renderPage()
      await user.type(screen.getByLabelText('Password'), 'secret123')
      await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
      await waitFor(() => expect(arrived).toBe(true))
      unmount()
      release()
      await waitFor(() => expect(queryClient.isMutating()).toBe(0))
      await waitFor(() => expect(localStorage.getItem(CLEANUP_KEY)).toBeNull())
    })
  })

  // the server can refuse on its attempt limits before it reads the confirmed request
  it('a 429 stays on the finish step; a second tap sends the same code', async () => {
    const bodies: unknown[] = []
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        bodies.push(await request.json())
        return bodies.length === 1
          ? HttpResponse.json({ success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} }, { status: 429 })
          : okEnvelope()
      }),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts. Try again later.')
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    expect(screen.getByText('Your transactions were downloaded.')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(assign).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(bodies).toEqual([{ code: '482913' }, { code: '482913' }])
  })

  it('a 502 keeps the flag and the finish step: the mark may have committed behind the proxy', async () => {
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'Bad gateway', code: 0, exceptionType: 'x' }, { status: 502 })),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('Bad gateway')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    const cancel = screen.getByText('Signing in again before your data is deleted cancels the deletion.')
    expect(cancel.nextElementSibling).toBe(screen.getByRole('button', { name: 'Schedule deletion' }))
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()
  })

  it('a 401 after an attempt that got no response finishes the deletion clean-up', async () => {
    setToken('tok', 'u1')
    await loadPendingWrites('u1')
    await mutate((ops) => settleRefused(
      addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-11-01', amount: '1' }, { key: 'k', seq: 1 }), 'k', 'refused'))
    let attempts = 0
    const keys: (string | null)[] = []
    server.use(
      ...finishHandlers(),
      http.post('*/api/v1/user/schedule-user-deletion', ({ request }) => {
        attempts++
        keys.push(request.headers.get('Idempotency-Key'))
        if (attempts === 1) {
          return HttpResponse.error()
        }
        return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(assign).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(attempts).toBe(2)
    expect(keys[1]).not.toBe(keys[0])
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

  const handlers = () => [...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers()]

  async function startSchedule(response: () => Response | Promise<Response>) {
    server.use(...handlers(), http.post('*/api/v1/user/schedule-user-deletion', response))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    const page = renderPage()
    await goToFinish(user)
    expect(vi.getTimerCount()).toBe(0)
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

  it('does not beat while the code is checked', async () => {
    const { gate, release } = held()
    let arrived = false
    server.use(...handlers())
    server.use(http.post('*/api/v1/user/confirm-user-deletion', async () => {
      arrived = true
      await gate
      return okEnvelope()
    }))
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    await user.type(screen.getByLabelText('Confirmation code'), '482913')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await vi.waitFor(() => expect(arrived).toBe(true))
    expect(vi.getTimerCount()).toBe(0)
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    release()
    await vi.waitFor(() => expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument())
  })

  it('refreshes the stamp every 2 seconds while the schedule is held, then stops on success', async () => {
    const { gate, release } = held()
    let arrived = false
    await startSchedule(async () => {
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

  it('stops after a refusal', async () => {
    await startSchedule(() =>
      HttpResponse.json({ success: false, message: 'The confirmation code is not valid.', code: 400, errors: {} }, { status: 400 }))
    expect(await screen.findByText('The confirmation code is not valid.')).toBeInTheDocument()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    // jsdom 31 runs a focus fixup on a one-frame setInterval that clears itself once it ran;
    // one frame is far below the 2-second heartbeat, so a leaked heartbeat still counts
    act(() => {
      vi.advanceTimersByTime(20)
    })
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after a network error', async () => {
    await startSchedule(() => HttpResponse.error())
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops after a timed-out schedule', async () => {
    const post = api.post.bind(api)
    vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
      if (String(url).includes('schedule-user-deletion')) {
        return Promise.reject(new AxiosError('timeout of 60000ms exceeded', AxiosError.ECONNABORTED))
      }
      return post(url, data, config)
    })
    await startSchedule(() => okEnvelope())
    await vi.waitFor(() => expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeEnabled())
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('stops when the page unmounts mid-schedule', async () => {
    const { gate, release } = held()
    let arrived = false
    const page = await startSchedule(async () => {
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

it('offline, every submit button is disabled', async () => {
  server.use(...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers())
  const user = userEvent.setup()
  renderPage()
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Send confirmation code' })).toBeDisabled()
  act(() => onlineManager.setOnline(true))
  await goToCode(user)
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
  act(() => onlineManager.setOnline(true))
  await user.type(screen.getByLabelText('Confirmation code'), '482913')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  await screen.findByRole('heading', { name: 'Confirm deletion' })
  const download = screen.getByRole('button', { name: 'Download my transactions' })
  await waitFor(() => expect(download).toBeEnabled())
  await user.click(download)
  await screen.findByText('Your transactions were downloaded.')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Schedule deletion' })).toBeDisabled()
  expect(download).toBeDisabled()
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

  it('in the desktop app says the data was deleted', async () => {
    window.econumoConfig = { APP_MODE: 'desktop', USER_DELETION_DAYS: 30 }
    renderSignIn()
    expect(await screen.findByText('Your data was deleted.')).toBeInTheDocument()
    expect(screen.queryByText(/to keep it/)).not.toBeInTheDocument()
  })

  it('on a server says the data was deleted after an immediate deletion', async () => {
    window.econumoConfig = { USER_DELETION_DAYS: 30 }
    server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
    const router = createMemoryRouter([{ path: '/login', element: <LoginPage /> }], { initialEntries: ['/login?reason=data-deleted'] })
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Your data was deleted.')).toBeInTheDocument()
    expect(screen.queryByText(/to keep it/)).not.toBeInTheDocument()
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

describe('in the desktop app', () => {
  const DESKTOP_CODE = '271828'
  const note = /keep seeing the accounts and budgets you shared until your data is deleted/
  const deleteButton = () => screen.getByRole('button', { name: 'Delete my data' })
  const downloadButton = () => screen.getByRole('button', { name: 'Download my transactions' })

  interface DesktopLog {
    requests: unknown[]
    confirms: number
    schedules: unknown[]
  }

  function desktopHandlers(log: DesktopLog, scheduleStatus: () => number = () => 200) {
    return [
      http.post('*/api/v1/user/request-user-deletion', async ({ request }) => {
        log.requests.push(await request.json())
        return HttpResponse.json({ success: true, message: '', data: { code: DESKTOP_CODE } })
      }),
      http.post('*/api/v1/user/confirm-user-deletion', () => {
        log.confirms++
        return okEnvelope()
      }),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        log.schedules.push(await request.json())
        const status = scheduleStatus()
        if (status !== 200) {
          // the body httpx writes for an ordinary failure: no exceptionType, no errors
          return HttpResponse.json({ success: false, message: 'Internal Server Error', code: 0 }, { status })
        }
        return okEnvelope()
      }),
    ]
  }

  function newLog(): DesktopLog {
    return { requests: [], confirms: 0, schedules: [] }
  }

  async function continueToFinish(user: ReturnType<typeof userEvent.setup>, withPassword = true) {
    if (withPassword) {
      await user.type(screen.getByLabelText('Password'), 'secret123')
    }
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await screen.findByRole('heading', { name: 'Confirm deletion' })
  }

  async function unlockByDownload(user: ReturnType<typeof userEvent.setup>) {
    await vi.waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    await screen.findByText('The download has started. Check that the file was saved before you delete your data.')
  }

  beforeEach(() => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    vi.mocked(trackEvent).mockClear()
  })

  afterEach(() => {
    window.econumoConfig = {}
  })

  it('step 1 says Continue, with no inactivity row and no sharing note even with a connection', async () => {
    let asked = false
    const desktopUser = { ...fixtureUser, inactivityMonths: 0, inactivityChoices: [] }
    server.use(...coreHandlers({ user: desktopUser, connections: fixtureConnections }))
    server.use(http.get('*/api/v1/connection/get-connection-list', () => {
      asked = true
      return HttpResponse.json({ success: true, message: '', data: { items: fixtureConnections } })
    }))
    renderPage(desktopUser)
    expect(screen.getByRole('heading', { name: 'What will be deleted' })).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toHaveAttribute('type', 'submit')
    expect(screen.queryByRole('button', { name: 'Send confirmation code' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Automatic deletion after inactivity/ })).not.toBeInTheDocument()
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(asked).toBe(false)
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Open Shared access' })).not.toBeInTheDocument()
  })

  it('shows no inactivity row while the server offers no choices', () => {
    server.use(...coreHandlers())
    renderPage({ ...fixtureUser, inactivityMonths: 36, inactivityChoices: [] })
    expect(screen.queryByRole('button', { name: /Automatic deletion after inactivity/ })).not.toBeInTheDocument()
  })

  it('a returned code skips to the last step, which is locked until the download and sends that code', async () => {
    const log = newLog()
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(log))
    setToken('tok', 'u1')
    localStorage.setItem('econumo.query-cache', '{"stale":"finances"}')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    expect(log.requests).toEqual([{ password: 'secret123' }])
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Enter the code' })).not.toBeInTheDocument()
    expect(screen.queryByText('Signing in again before your data is deleted cancels the deletion.')).not.toBeInTheDocument()
    const sentence = screen.getByText('Your data is deleted right away. This cannot be undone in the app.')
    expect(sentence.nextElementSibling).toBe(deleteButton())
    expect(deleteButton()).toHaveClass('text-destructive')
    expect(screen.queryByRole('button', { name: 'Schedule deletion' })).not.toBeInTheDocument()
    expect(deleteButton()).toBeDisabled()

    await unlockByDownload(user)
    expect(deleteButton()).toBeEnabled()
    await user.click(deleteButton())

    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(log.schedules).toEqual([{ code: DESKTOP_CODE }])
    expect(log.confirms).toBe(0)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_DELETE_DATA)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.USER_DELETE_DATA_CONFIRM_CODE)
    expect(signOutGate.calls).toBe(1)
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('econumo.query-cache')).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('the deletion also clears this device\'s push state for the profile, harmlessly without push support', async () => {
    const log = newLog()
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(log))
    setToken('tok', 'u1')
    const pushKey = `econumo.push.${window.location.origin}.u1`
    localStorage.setItem(pushKey, JSON.stringify({ remembered: { deviceId: 'd1', endpointHash: 'h' } }))
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(pushPass.calls).toEqual(['u1'])
    expect(localStorage.getItem(pushKey)).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
    expect(localStorage.getItem('econumo.deletionCleanupOwedUser')).toBeNull()
  })

  it('a push pass that never settles still ends on the sign-in page', async () => {
    pushPass.impl = () => new Promise<void>(() => {})
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'), { timeout: 3000 })
    expect(pushPass.calls).toEqual(['u1'])
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
  })

  it('a passwordless profile continues without a password', async () => {
    const log = newLog()
    const passwordless = { ...fixtureUser, hasPassword: false }
    server.use(...coreHandlers({ user: passwordless }), exportHandler({ calls: [] }), ...desktopHandlers(log))
    const user = userEvent.setup()
    renderPage(passwordless)
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    await continueToFinish(user, false)
    expect(log.requests).toEqual([{ password: '' }])
  })

  it('after a failed download, "Continue without the file" unlocks the final button', async () => {
    const log = newLog()
    server.use(...coreHandlers(), exportHandler({ calls: [] }, 500), ...desktopHandlers(log))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await vi.waitFor(() => expect(downloadButton()).toBeEnabled())
    await user.click(downloadButton())
    await user.click(await screen.findByRole('button', { name: 'Continue without the file' }))
    expect(deleteButton()).toBeEnabled()
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(log.schedules).toEqual([{ code: DESKTOP_CODE }])
  })

  it('a 500 keeps the step and the unlock; a later request is not treated as a deletion; a second tap deletes', async () => {
    const log = newLog()
    let fail = true
    server.use(
      ...coreHandlers(),
      exportHandler({ calls: [] }),
      ...desktopHandlers(log, () => (fail ? 500 : 200)),
      http.get('*/api/v1/secure', () => HttpResponse.json({ success: true, message: '', data: {} })),
    )
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()

    await api.get(apiUrl('/api/v1/secure'))
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(assign).not.toHaveBeenCalled()
    expect(signOutGate.calls).toBe(0)
    expect(localStorage.getItem('token')).toBe('tok')
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.USER_DELETE_DATA)

    fail = false
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(log.schedules).toEqual([{ code: DESKTOP_CODE }, { code: DESKTOP_CODE }])
  })

  it('the loading dialog of step 1 shows the generic loading label, not the email text', async () => {
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    server.use(...coreHandlers(), exportHandler({ calls: [] }), http.post('*/api/v1/user/request-user-deletion', async () => {
      await held
      return HttpResponse.json({ success: true, message: '', data: { code: DESKTOP_CODE } })
    }))
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'secret123')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(await screen.findByRole('status', { name: 'loading' })).toBeInTheDocument()
    expect(screen.queryByText('Sending confirmation code…')).not.toBeInTheDocument()
    expect(screen.queryByRole('status', { name: 'Sending confirmation code…' })).not.toBeInTheDocument()
    release()
    await screen.findByRole('heading', { name: 'Confirm deletion' })
  })

  it('the download card says the data can be deleted once the file is there', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    const card = screen.getByRole('heading', { name: 'Download your data' }).parentElement!
    expect(within(card).getByText('Download a file with the transactions of your accounts. You can delete your data once you have it.')).toBeInTheDocument()
    expect(screen.queryByText(/You can schedule the deletion once you have it/)).not.toBeInTheDocument()
  })

  it('a 500 drops this tap\'s clean-up flag, keeps the code, the download and the unlock', async () => {
    const log = newLog()
    let fail = true
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(log, () => (fail ? 500 : 200)))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('Internal Server Error')
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(screen.getByText('The download has started. Check that the file was saved before you delete your data.')).toBeInTheDocument()
    expect(deleteButton()).toBeEnabled()

    fail = false
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(log.schedules).toEqual([{ code: DESKTOP_CODE }, { code: DESKTOP_CODE }])
  })

  it('a 500 after a tap that got no response writes that tap\'s flag back', async () => {
    let attempts = 0
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    // a later use() comes first
    server.use(http.post('*/api/v1/user/schedule-user-deletion', () => {
        attempts++
        return attempts === 1
          ? HttpResponse.error()
          : HttpResponse.json({ success: false, message: 'Internal Server Error', code: 0 }, { status: 500 })
      }))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    const first = localStorage.getItem(CLEANUP_KEY)
    expect(Number(first)).toBeGreaterThan(0)
    vi.spyOn(Date, 'now').mockReturnValue(Number(first) + 5_000)
    await user.click(deleteButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('Internal Server Error')
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    expect(attempts).toBe(2)
    expect(localStorage.getItem(CLEANUP_KEY)).toBe(first)
  })

  it('no response keeps the clean-up flag, as on a server', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    server.use(http.post('*/api/v1/user/schedule-user-deletion', () => HttpResponse.error()))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
  })

  it('the download line on desktop says where the file went and asks to check it', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    expect(screen.queryByText('Your transactions were downloaded.')).not.toBeInTheDocument()
    expect(deleteButton()).toBeEnabled()
  })

  it('focuses the download button when step 1 hands over to the last step', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await waitFor(() => expect(downloadButton()).toHaveFocus())
  })

  it('gives the final request five minutes', async () => {
    const post = api.post.bind(api)
    let scheduleConfig: unknown
    vi.spyOn(api, 'post').mockImplementation((url, data, config) => {
      if (String(url).includes('schedule-user-deletion')) {
        scheduleConfig = config
      }
      return post(url, data, config)
    })
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(scheduleConfig).toMatchObject({ timeout: 300_000 })
  })

  it('an expired or invalid code goes back to step 1 with a message that mentions no code', async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    server.use(http.post('*/api/v1/user/schedule-user-deletion', () =>
      HttpResponse.json({ success: false, message: 'The code is expired', code: 400, errors: {} }, { status: 400 })))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    expect(await screen.findByRole('alert')).toHaveTextContent('This took too long. Continue again to delete your data.')
    expect(screen.queryByText(/code/i)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
  })

  it("a 502 keeps the clean-up flag: only the app's own 500 says nothing was deleted", async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    server.use(http.post('*/api/v1/user/schedule-user-deletion', () =>
      HttpResponse.json({ success: false, message: 'Bad gateway', code: 0, exceptionType: 'x' }, { status: 502 })))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
  })

  it("a 500 whose body is not the app's envelope keeps the clean-up flag", async () => {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    server.use(http.post('*/api/v1/user/schedule-user-deletion', () =>
      new HttpResponse('<html>proxy error</html>', { status: 500, headers: { 'Content-Type': 'text/html' } })))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
  })

  async function finalTapWith(response: () => Response) {
    server.use(...coreHandlers(), exportHandler({ calls: [] }), ...desktopHandlers(newLog()))
    server.use(http.post('*/api/v1/user/schedule-user-deletion', response))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await continueToFinish(user)
    await unlockByDownload(user)
    await user.click(deleteButton())
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    await waitFor(() => expect(deleteButton()).toBeEnabled())
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
  }

  it('the panic-shaped 500 also drops the flag', async () => {
    await finalTapWith(() =>
      HttpResponse.json({ success: false, message: 'Internal Server Error', code: 0, exceptionType: 'panic' }, { status: 500 }))
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
  })

  it("a 500 whose JSON carries errors is not the app's exception and keeps the flag", async () => {
    await finalTapWith(() =>
      HttpResponse.json({ success: false, message: 'Internal Server Error', code: 0, errors: {} }, { status: 500 }))
    expect(Number(localStorage.getItem(CLEANUP_KEY))).toBeGreaterThan(0)
  })
})

describe('on a server', () => {
  it('a response without a code still goes to the code step', async () => {
    server.use(...coreHandlers(), ...stepHandlers())
    const user = userEvent.setup()
    renderPage()
    await goToCode(user)
    expect(screen.getByRole('heading', { name: 'Enter the code' })).toBeInTheDocument()
  })
})

describe('a server that answers with a code', () => {
  it("makes the last step immediate even when the page's config says server", async () => {
    window.econumoConfig = {}
    let body: unknown
    server.use(...coreHandlers(), exportHandler({ calls: [] }),
      http.post('*/api/v1/user/request-user-deletion', () => HttpResponse.json({ success: true, message: '', data: { code: '271828' } })),
      http.post('*/api/v1/user/schedule-user-deletion', async ({ request }) => {
        body = await request.json()
        return okEnvelope()
      }))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'secret123')
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    await screen.findByRole('heading', { name: 'Confirm deletion' })
    expect(screen.queryByLabelText('Confirmation code')).not.toBeInTheDocument()
    expect(screen.getByText('Your data is deleted right away. This cannot be undone in the app.')).toBeInTheDocument()
    expect(screen.queryByText(/cancels the deletion/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Schedule deletion' })).not.toBeInTheDocument()
    expect(screen.getByText('Download a file with the transactions of your accounts. You can delete your data once you have it.')).toBeInTheDocument()
    const download = screen.getByRole('button', { name: 'Download my transactions' })
    await vi.waitFor(() => expect(download).toBeEnabled())
    await user.click(download)
    // the saved-to-Downloads line is the desktop shell's; a browser keeps the ordinary one
    await screen.findByText('Your transactions were downloaded.')
    await user.click(screen.getByRole('button', { name: 'Delete my data' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=data-deleted'))
    expect(body).toEqual({ code: '271828' })
  })
})

describe('a restart after an answer with a code', () => {
  it("step 1 keeps reading Continue even when the page's config says server", async () => {
    window.econumoConfig = {}
    server.use(...coreHandlers(), exportHandler({ calls: [] }),
      http.post('*/api/v1/user/request-user-deletion', () => HttpResponse.json({ success: true, message: '', data: { code: '271828' } })),
      http.post('*/api/v1/user/schedule-user-deletion', () =>
        HttpResponse.json({ success: false, message: 'The code is expired', code: 400, errors: {} }, { status: 400 })))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await user.type(screen.getByLabelText('Password'), 'secret123')
    await user.click(screen.getByRole('button', { name: 'Send confirmation code' }))
    await screen.findByRole('heading', { name: 'Confirm deletion' })
    const download = screen.getByRole('button', { name: 'Download my transactions' })
    await vi.waitFor(() => expect(download).toBeEnabled())
    await user.click(download)
    await screen.findByText('Your transactions were downloaded.')
    await user.click(screen.getByRole('button', { name: 'Delete my data' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('This took too long. Continue again to delete your data.')
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Send confirmation code' })).not.toBeInTheDocument()
  })
})

describe('this device\'s push state after a scheduled deletion', () => {
  const OWED_USER_KEY = 'econumo.deletionCleanupOwedUser'
  const handlers = () => [...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => okEnvelope())]

  async function schedule(user: ReturnType<typeof userEvent.setup>) {
    await goToFinish(user)
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
  }

  it('the session user\'s push state goes with the local data', async () => {
    server.use(...handlers())
    setToken('tok', 'u1')
    const pushKey = `econumo.push.${window.location.origin}.u1`
    localStorage.setItem(pushKey, JSON.stringify({ remembered: { deviceId: 'd1', endpointHash: 'h' } }))
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(pushPass.calls).toEqual(['u1'])
    expect(localStorage.getItem(pushKey)).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
    expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
  })

  it('records the user beside the owed clean-up before the local sign-out', async () => {
    let release = () => {}
    signOutGate.hold = new Promise<void>((resolve) => {
      release = resolve
    })
    server.use(...handlers())
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(signOutGate.calls).toBe(1))
    expect(localStorage.getItem(OWED_USER_KEY)).toBe('u1')
    release()
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem(OWED_USER_KEY)).toBeNull()
  })

  it('a push pass that rejects: the markers go and the page redirects as before', async () => {
    pushPass.impl = () => Promise.reject(new Error('no push'))
    server.use(...handlers())
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
  })

  it('a push pass that never settles is cut off by its bound', async () => {
    pushPass.impl = () => new Promise<void>(() => {})
    server.use(...handlers())
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'), { timeout: 3000 })
    expect(pushPass.calls).toEqual(['u1'])
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
    expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
    expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull()
  })

  it('no user id: nothing is attempted and the deletion still ends on the sign-in page', async () => {
    server.use(...handlers())
    setToken('tok')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(pushPass.calls).toEqual([])
    expect(localStorage.getItem(OWED_KEY)).toBeNull()
  })

  it('a failed local sign-out keeps the user beside the owed clean-up for the next start', async () => {
    signOutGate.fail = true
    server.use(...handlers())
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(signOutGate.calls).toBe(1))
    await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
    expect(Number(localStorage.getItem(OWED_KEY))).toBeGreaterThan(0)
    expect(localStorage.getItem(OWED_USER_KEY)).toBe('u1')
    expect(assign).not.toHaveBeenCalled()
  })
})

describe('the session around the schedule request', () => {
  const STOP_KEY = 'econumo-app-stop:a1'
  const finishHandlers = () => [...coreHandlers(), exportHandler({ calls: [] }), ...stepHandlers()]

  async function schedule(user: ReturnType<typeof userEvent.setup>) {
    await goToFinish(user)
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
  }

  const answer = (status: number) => status === 200
    ? okEnvelope()
    : HttpResponse.json({ success: false, message: status === 401 ? 'Invalid access token' : 'Refused', code: status, errors: {} }, { status })

  it('stop keys go before the schedule request; the token stays until its answer', async () => {
    let sent: { stop: string | null; token: string | null } | null = null
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => {
      sent = { stop: localStorage.getItem(STOP_KEY), token: localStorage.getItem('token') }
      return answer(429)
    }))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await goToFinish(user)
    localStorage.setItem(STOP_KEY, '{}')
    await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toEqual({ stop: null, token: 'tok' })
  })

  it('deletionPending(token) holds from before the schedule request until its answer', async () => {
    const pendingWhenSent: boolean[] = []
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => {
      pendingWhenSent.push(deletionPending('tok'))
      return answer(429)
    }))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('Refused')
    expect(pendingWhenSent).toEqual([true])
    expect(deletionPending('tok')).toBe(false)
    expect(deletionPending('other')).toBe(false)
  })

  for (const [status, refused] of [[429, ['tok']], [200, []]] as const) {
    it(`a schedule answered ${status} reports a refusal to the apps only when nothing was scheduled`, async () => {
      server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => answer(status)))
      const seen: string[] = []
      const off = onDeletionRefused((token) => seen.push(token))
      try {
        setToken('tok', 'u1')
        const user = userEvent.setup()
        renderPage()
        await schedule(user)
        await waitFor(() => expect(deletionPending('tok')).toBe(false))
        if (status === 200) {
          await waitFor(() => expect(assign).toHaveBeenCalled())
        } else {
          await screen.findByRole('alert')
        }
        expect(seen).toEqual(refused)
      } finally {
        off()
      }
    })
  }

  it('a 400 ends the pending state and restarts the steps signed in', async () => {
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => answer(400)))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('Refused')
    expect(screen.getByRole('button', { name: 'Send confirmation code' })).toBeInTheDocument()
    expect(deletionPending('tok')).toBe(false)
    expect(localStorage.getItem('token')).toBe('tok')
    expect(signOutGate.calls).toBe(0)
  })

  it('a 429 keeps the step and the session', async () => {
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => answer(429)))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    expect(await screen.findByRole('alert')).toHaveTextContent('Refused')
    expect(screen.getByRole('heading', { name: 'Confirm deletion' })).toBeInTheDocument()
    expect(deletionPending('tok')).toBe(false)
    expect(localStorage.getItem('token')).toBe('tok')
    expect(signOutGate.calls).toBe(0)
  })

  it('success signs out, retiring first and passing the captured user to signOutDevicePush', async () => {
    const tokenAtPush: (string | null)[] = []
    pushPass.impl = async () => {
      tokenAtPush.push(localStorage.getItem('token'))
    }
    server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => answer(200)))
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderPage()
    await schedule(user)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('/login?reason=deletion-scheduled'))
    expect(pushPass.calls).toEqual(['u1'])
    expect(tokenAtPush).toEqual([null])
    expect(localStorage.getItem('token')).toBeNull()
  })

  for (const [label, status, earlier] of [
    ['a delayed schedule success', 200, false],
    ['an owned 401 on a first attempt', 401, false],
    ['an owned 401 after an unanswered attempt', 401, true],
  ] as const) {
    it(`${label} arriving after a new sign-in retires nothing`, async () => {
      server.use(...finishHandlers(), http.post('*/api/v1/user/schedule-user-deletion', () => {
        localStorage.setItem('token', 'new-tok')
        localStorage.setItem('sessionUserId', 'u2')
        return answer(status)
      }))
      const { setRouter } = await import('@/app/routerRef')
      const navigate = vi.fn(async () => {})
      setRouter({ navigate } as unknown as Parameters<typeof setRouter>[0])
      onTestFinished(() => setRouter(null))
      setToken('tok', 'u1')
      const user = userEvent.setup()
      renderPage()
      await goToFinish(user)
      if (earlier) {
        localStorage.setItem(CLEANUP_KEY, String(Date.now()))
      }
      await user.click(screen.getByRole('button', { name: 'Schedule deletion' }))
      await waitFor(() => expect(localStorage.getItem(IN_FLIGHT_KEY)).toBeNull())
      await new Promise((r) => setTimeout(r, 50))
      expect(localStorage.getItem('token')).toBe('new-tok')
      expect(localStorage.getItem('sessionUserId')).toBe('u2')
      expect(signOutGate.calls).toBe(0)
      expect(pushPass.calls).toEqual([])
      expect(localStorage.getItem(OWED_KEY)).toBeNull()
      // the old session's flag would turn the new user's next ordinary 401 into a deletion clean-up
      expect(localStorage.getItem(CLEANUP_KEY)).toBeNull()
      // expireSession would navigate here; finishDeletionCleanup would assign the deletion page
      expect(navigate).not.toHaveBeenCalled()
      expect(assign).not.toHaveBeenCalledWith('/login?reason=deletion-scheduled')
      // a success reloads the tab into the new session; a 401 leaves the page as it is
      if (status === 200) {
        expect(assign).toHaveBeenCalledWith('/')
      } else {
        expect(assign).not.toHaveBeenCalled()
      }
    })
  }
})
