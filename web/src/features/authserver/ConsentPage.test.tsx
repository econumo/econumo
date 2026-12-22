import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AxiosError } from 'axios'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import i18n from '@/app/i18n'
import { server } from '@/test/msw'
import { approveAuthorization, declineAuthorization, getAuthorizationRequest } from '@/api/authserver'
import type { AuthorizationRequestResultDto } from '@/api/dto/authserver'
import { METRICS, trackEvent } from '@/lib/metrics'
import { takePostLoginRedirect } from './postLoginRedirect'
import { ConsentPage } from './ConsentPage'

vi.mock('@/api/authserver', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/authserver')>()),
  getAuthorizationRequest: vi.fn(),
  approveAuthorization: vi.fn(),
  declineAuthorization: vi.fn(),
}))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const SEARCH =
  '?client_id=abc&redirect_uri=https%3A%2F%2Fclaude.ai%2Fapi%2Fmcp%2Fauth_callback&response_type=code&code_challenge=x&code_challenge_method=S256&state=s'
const CALLBACK = 'https://claude.ai/api/mcp/auth_callback?code=c&state=s'

// What the server answers for Econumo's own /mcp.
const econumoItself = { appName: '', appId: '', appHost: '', appPermissions: [], appApproval: '', appReady: true }

const claude = { clientName: 'Claude', redirectHost: 'claude.ai', isLoopback: false, isGlobal: false, scope: 'mcp' as const, errorRedirectUrl: '', ...econumoItself }

function httpError(status: number, message: string) {
  return new AxiosError('failed', String(status), undefined, undefined, {
    status,
    data: { success: false, message, code: status, errors: {} },
  } as never)
}

function renderPage(search = SEARCH) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/oauth/authorize', element: <ConsentPage /> },
      { path: '/logout', element: <div data-testid="logout" /> },
      { path: '/apps/:appId', element: <div data-testid="app-page" /> },
    ],
    { initialEntries: [`/oauth/authorize${search}`] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

function pointerMove(dx: number) {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: dx, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

// Allow is armed by a real interaction with the page while it is focused
// (jsdom reports no focus by default); tests move the pointer.
async function clickAllow() {
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  const allow = await screen.findByRole('button', { name: /allow/i })
  pointerMove(4)
  await waitFor(() => expect(allow).toBeEnabled())
  await userEvent.click(allow)
}

let assign: ReturnType<typeof vi.fn>

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = {}
  assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  vi.mocked(getAuthorizationRequest).mockReset()
  vi.mocked(approveAuthorization).mockReset()
  vi.mocked(declineAuthorization).mockReset()
  vi.mocked(trackEvent).mockClear()
  server.use(
    http.get('*/api/v1/user/get-user-data', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: { user: { id: 'u1', name: 'Ada', email: 'ada@example.test', avatar: 'face:fuchsia', options: [], accessLevel: 'full', accessUntil: '', hasPassword: true } },
      }),
    ),
  )
})

it('shows the client and where it will send the user, then approves', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  vi.mocked(approveAuthorization).mockResolvedValue({ redirectUrl: CALLBACK })
  renderPage()
  expect(await screen.findByText('Claude')).toBeInTheDocument()
  expect(screen.getByText(/claude\.ai/)).toBeInTheDocument()
  expect(await screen.findByText(/ada@example\.test/)).toBeInTheDocument()
  await clickAllow()
  await waitFor(() => expect(assign).toHaveBeenCalledWith(CALLBACK))
  expect(approveAuthorization).toHaveBeenCalledWith(
    expect.objectContaining({ clientId: 'abc', state: 's', redirectUri: 'https://claude.ai/api/mcp/auth_callback', codeChallengeMethod: 'S256' }),
  )
  expect(trackEvent).toHaveBeenCalledWith(METRICS.CONNECTED_APP_APPROVE, {})
  expect(takePostLoginRedirect()).toBe('/')
})

it('reads a loopback client as an app on this computer', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({ clientName: 'Codex', redirectHost: '127.0.0.1', isLoopback: true, isGlobal: false, scope: 'mcp', errorRedirectUrl: '', ...econumoItself })
  renderPage()
  expect(await screen.findByText('Codex')).toBeInTheDocument()
  expect(screen.getByText(/app on this computer/)).toBeInTheDocument()
  expect(screen.queryByText(/127\.0\.0\.1/)).not.toBeInTheDocument()
})

it('marks an official app and adds no unverified-name line', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...claude, isGlobal: true })
  renderPage()
  expect(await screen.findByText('Claude')).toBeInTheDocument()
  expect(screen.getByText('Official')).toBeInTheDocument()
  expect(screen.queryByText(/Econumo doesn't verify its name/)).toBeNull()
})

it('warns that a user app named itself, above the address line', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  renderPage()
  expect(await screen.findByText('Claude')).toBeInTheDocument()
  expect(screen.queryByText('Official')).toBeNull()
  const warning = screen.getByText("Registered by the app itself. Econumo doesn't verify its name; check the address below.")
  const address = screen.getByText("After you allow, you'll be sent to claude.ai.")
  expect(warning.compareDocumentPosition(address) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('warns a loopback user app without pointing at an address it does not show', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({ clientName: 'Codex', redirectHost: '127.0.0.1', isLoopback: true, isGlobal: false, scope: 'mcp', errorRedirectUrl: '', ...econumoItself })
  renderPage()
  expect(await screen.findByText('Codex')).toBeInTheDocument()
  expect(screen.queryByText('Official')).toBeNull()
  const warning = screen.getByText("Registered by the app itself. Econumo doesn't verify its name.")
  const address = screen.getByText(/app on this computer/)
  expect(warning.compareDocumentPosition(address) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByText(/check the address below/)).toBeNull()
})

it('deny navigates to the access_denied redirect', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  vi.mocked(declineAuthorization).mockResolvedValue({ redirectUrl: 'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s' })
  renderPage()
  await userEvent.click(await screen.findByRole('button', { name: /deny/i }))
  await waitFor(() => expect(assign).toHaveBeenCalledWith('https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s'))
  expect(declineAuthorization).toHaveBeenCalledWith(expect.objectContaining({ clientId: 'abc', state: 's' }))
  expect(approveAuthorization).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalled()
})

it('an invalid request shows an error card and only navigates when the user asks', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({
    ...claude,
    errorRedirectUrl: 'https://claude.ai/api/mcp/auth_callback?error=invalid_request&state=s',
  })
  renderPage()
  expect(await screen.findByText(/sent an invalid request/i)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /allow/i })).not.toBeInTheDocument()
  await new Promise((r) => setTimeout(r, 30))
  expect(assign).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Return to claude.ai' }))
  expect(assign).toHaveBeenCalledWith('https://claude.ai/api/mcp/auth_callback?error=invalid_request&state=s')
})

it('an invalid request from a loopback client offers a return to the app', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({
    clientName: 'Codex', redirectHost: '127.0.0.1', isLoopback: true, isGlobal: false, scope: 'mcp',
    errorRedirectUrl: 'http://127.0.0.1:1455/cb?error=invalid_request',
    ...econumoItself,
  })
  renderPage()
  await userEvent.click(await screen.findByRole('button', { name: 'Return to the app' }))
  expect(assign).toHaveBeenCalledWith('http://127.0.0.1:1455/cb?error=invalid_request')
})

it('an unknown client shows the server message and never navigates', async () => {
  vi.mocked(getAuthorizationRequest).mockRejectedValue(httpError(400, 'This app is not registered.'))
  renderPage()
  expect(await screen.findByText('This app is not registered.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /allow|deny|return/i })).not.toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
  expect(takePostLoginRedirect()).toBe('/')
})

it('a stale session keeps the consent URL for after the sign-in', async () => {
  vi.mocked(getAuthorizationRequest).mockRejectedValue(httpError(401, 'Invalid access token'))
  renderPage()
  await waitFor(() => expect(getAuthorizationRequest).toHaveBeenCalled())
  await new Promise((r) => setTimeout(r, 30))
  expect(takePostLoginRedirect()).toBe(`/oauth/authorize${SEARCH}`)
})

it('an invalid request drops the remembered URL', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...claude, errorRedirectUrl: 'https://claude.ai/cb?error=invalid_request' })
  renderPage()
  await screen.findByText(/sent an invalid request/i)
  expect(takePostLoginRedirect()).toBe('/')
})

it('never navigates to a non-http(s) redirect', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  vi.mocked(approveAuthorization).mockResolvedValue({ redirectUrl: 'javascript:alert(1)' })
  renderPage()
  await clickAllow()
  expect(await screen.findByText(/sent an invalid request/i)).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalled()
})

it('offers no return button for a non-http(s) error redirect', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...claude, errorRedirectUrl: 'data:text/html,x' })
  renderPage()
  expect(await screen.findByText(/sent an invalid request/i)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /return/i })).not.toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
})

it('a read-only user is told why and can send the app back with a refusal', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  vi.mocked(approveAuthorization).mockRejectedValue(httpError(402, 'Read-only access. Write operations are disabled.'))
  vi.mocked(declineAuthorization).mockResolvedValue({ redirectUrl: 'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s' })
  renderPage()
  await clickAllow()
  expect(await screen.findByText(/read-only/i)).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalled()
  expect(screen.queryByRole('button', { name: /allow/i })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Return to the app' }))
  await waitFor(() => expect(assign).toHaveBeenCalledWith('https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s'))
})

it('shows another failure inline and keeps the buttons usable', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  vi.mocked(approveAuthorization).mockRejectedValue(httpError(500, 'Something broke'))
  renderPage()
  await clickAllow()
  expect(await screen.findByText('Something broke')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /allow/i })).toBeEnabled()
})

it('remembers its URL for after login and links to switch account', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  renderPage()
  await screen.findByText('Claude')
  expect(takePostLoginRedirect()).toBe(`/oauth/authorize${SEARCH}`)
  expect(screen.getByRole('link', { name: /switch account/i })).toHaveAttribute('href', '/logout')
})

describe('an assistant for one app', () => {
  const APP_ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
  const checklists: AuthorizationRequestResultDto = {
    ...claude, scope: 'app_mcp', appName: 'Checklists', appId: APP_ID, appPermissions: ['users', 'notifications'], appApproval: 'appr-1',
  }
  const notReady: AuthorizationRequestResultDto = { ...checklists, appPermissions: [], appApproval: '', appReady: false }

  it('names the assistant and the app, and lists what the app may use, not access to all Econumo data', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue(checklists)
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Connect an assistant to Checklists' })).toBeInTheDocument()
    expect(screen.getByText('Claude')).toBeInTheDocument()
    expect(screen.getByText('wants to use Checklists as you.')).toBeInTheDocument()
    expect(screen.getByText('It can do what Checklists offers to AI assistants, which can include changing, sharing and deleting.')).toBeInTheDocument()
    const list = screen.getByRole('list', { name: "It can't use Econumo itself, but it sees what Checklists shows. Checklists can use from Econumo:" })
    expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      'See your profile and connected people', 'Send you notifications',
    ])
    expect(screen.queryByText('Connect an app to Econumo')).not.toBeInTheDocument()
    expect(screen.queryByText('wants to access your Econumo account.')).not.toBeInTheDocument()
    expect(screen.queryByText('It will be able to read and change your data.')).not.toBeInTheDocument()
  })

  it.each([
    [false, "The assistant chose this name itself. Econumo doesn't verify it; check the address below."],
    [true, "The assistant chose this name itself. Econumo doesn't verify it."],
  ])('warns about the name of the assistant, not of the app, before what it can do (loopback %s)', async (isLoopback, text) => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...checklists, isLoopback })
    renderPage()
    const warning = await screen.findByText(text)
    expect(screen.getByText('wants to use Checklists as you.').compareDocumentPosition(warning)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(warning.compareDocumentPosition(screen.getByText(/It can do what Checklists offers/))).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(screen.queryByText(/registered by the app itself/i)).not.toBeInTheDocument()
  })

  it('has no warning for an official client', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...checklists, isGlobal: true })
    renderPage()
    await screen.findByText('Claude')
    expect(screen.queryByText(/chose this name itself|registered by the app itself/i)).not.toBeInTheDocument()
  })

  it.each([
    ['ready to approve', checklists],
    ['not ready yet', notReady],
  ])('says under the title where an app installed by address comes from (%s)', async (_name, answer) => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...answer, appHost: 'notes.example.test' })
    renderPage()
    const title = await screen.findByRole('heading', { name: 'Connect an assistant to Checklists' })
    expect(title.nextElementSibling).toHaveTextContent(/^From notes\.example\.test$/)
  })

  it.each([['an official app', ''], ['an older server', undefined]])('names no address for %s', async (_name, appHost) => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue({ ...checklists, appHost })
    renderPage()
    await screen.findByRole('heading', { name: 'Connect an assistant to Checklists' })
    expect(screen.queryByText(/^From/)).not.toBeInTheDocument()
  })

  it('an app that turns out to come from an address must be read again', async () => {
    let answer!: (r: AuthorizationRequestResultDto) => void
    vi.mocked(getAuthorizationRequest)
      .mockResolvedValueOnce(checklists)
      .mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))
    vi.mocked(approveAuthorization).mockRejectedValueOnce(httpError(400, 'refused')).mockResolvedValue({ redirectUrl: CALLBACK })
    renderPage()
    await clickAllow()
    await waitFor(() => expect(getAuthorizationRequest).toHaveBeenCalledTimes(2))
    // Only the host differs, so only it can disarm the button.
    await act(async () => answer({ ...checklists, appHost: 'notes.example.test' }))
    expect(await screen.findByText('From notes.example.test')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /allow/i })).toBeDisabled()
    await clickAllow()
    await waitFor(() => expect(assign).toHaveBeenCalledWith(CALLBACK))
  })

  it('approves with the approval the page showed', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue(checklists)
    vi.mocked(approveAuthorization).mockResolvedValue({ redirectUrl: CALLBACK })
    renderPage(`${SEARCH}&resource=https%3A%2F%2Fchecklists.example.test%2Fmcp`)
    await clickAllow()
    await waitFor(() => expect(assign).toHaveBeenCalledWith(CALLBACK))
    expect(approveAuthorization).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ clientId: 'abc', resource: 'https://checklists.example.test/mcp', appApproval: 'appr-1' }),
    )
  })

  it('an app not ready yet offers to open it and no decision', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValue(notReady)
    const router = renderPage()
    expect(await screen.findByRole('heading', { name: 'Connect an assistant to Checklists' })).toBeInTheDocument()
    expect(screen.getByText('Open Checklists in Econumo first, then connect the assistant again.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /allow|deny/i })).not.toBeInTheDocument()
    expect(await screen.findByRole('link', { name: /switch account/i })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('link', { name: 'Open Checklists' }))
    expect(await screen.findByTestId('app-page')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe(`/apps/${APP_ID}`)
    expect(assign).not.toHaveBeenCalled()
  })

  it('an approval refused because the app changed meanwhile shows the app as it is now', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValueOnce(checklists).mockResolvedValue(notReady)
    vi.mocked(approveAuthorization).mockRejectedValue(httpError(400, 'Open the app in Econumo first, then connect the assistant again.'))
    renderPage()
    await clickAllow()
    expect(await screen.findByRole('link', { name: 'Open Checklists' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /allow/i })).not.toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it('a refused approval must be read again before the new one can be allowed', async () => {
    const refusal = 'Open the app in Econumo first, then connect the assistant again.'
    let answer!: (r: AuthorizationRequestResultDto) => void
    vi.mocked(getAuthorizationRequest)
      .mockResolvedValueOnce(checklists)
      .mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))
    vi.mocked(approveAuthorization).mockRejectedValueOnce(httpError(400, refusal)).mockResolvedValue({ redirectUrl: CALLBACK })
    renderPage()
    await clickAllow()
    expect(await screen.findByText(refusal)).toBeInTheDocument()
    await waitFor(() => expect(getAuthorizationRequest).toHaveBeenCalledTimes(2))
    pointerMove(4)
    expect(screen.getByRole('button', { name: /allow/i })).toBeDisabled()

    // Enabled in any render that already shows the new list = a click the user never meant for it.
    let enabledWithNewList = false
    const observer = new MutationObserver(() => {
      const allow = screen.queryByRole<HTMLButtonElement>('button', { name: /allow/i })
      enabledWithNewList ||= !!screen.queryByText('Add and change transactions') && !!allow && !allow.disabled
    })
    observer.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true })
    await act(async () => answer({ ...checklists, appPermissions: ['users', 'write'], appApproval: 'appr-2' }))
    expect(await screen.findByText('Checklists has changed since you opened this page. Check again what it can use.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /allow/i })).toBeDisabled()
    expect(screen.getByText('Add and change transactions')).toBeInTheDocument()
    expect(enabledWithNewList).toBe(false)
    observer.disconnect()
    expect(screen.queryByText(refusal)).not.toBeInTheDocument()

    await clickAllow()
    await waitFor(() => expect(assign).toHaveBeenCalledWith(CALLBACK))
    expect(approveAuthorization).toHaveBeenLastCalledWith(expect.objectContaining({ appApproval: 'appr-2' }))
  })

  it('a refresh lost on the way after a refusal keeps the page and the refusal', async () => {
    const refusal = 'Open the app in Econumo first, then connect the assistant again.'
    vi.mocked(getAuthorizationRequest).mockResolvedValueOnce(checklists).mockRejectedValue(new AxiosError('Network Error', 'ERR_NETWORK'))
    vi.mocked(approveAuthorization).mockRejectedValue(httpError(400, refusal))
    renderPage()
    await clickAllow()
    expect(await screen.findByText(refusal)).toBeInTheDocument()
    await waitFor(() => expect(getAuthorizationRequest).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.getByRole('button', { name: /deny/i })).toBeEnabled())
    expect(await screen.findByRole('button', { name: /allow/i })).toBeEnabled()
    expect(screen.getByText(refusal)).toBeInTheDocument()
    expect(takePostLoginRedirect()).toBe(`/oauth/authorize${SEARCH}`)
  })

  it('a refresh that finds the request itself invalid shows that', async () => {
    vi.mocked(getAuthorizationRequest).mockResolvedValueOnce(checklists).mockRejectedValue(httpError(400, 'Unknown client'))
    vi.mocked(approveAuthorization).mockRejectedValue(httpError(400, 'Unknown client'))
    renderPage()
    await clickAllow()
    await waitFor(() => expect(screen.queryByRole('button', { name: /allow/i })).not.toBeInTheDocument())
    expect(screen.getByText('Unknown client')).toBeInTheDocument()
  })

  it('an answer without the app fields, from an older server, is the ordinary consent', async () => {
    const { appName: _n, appId: _i, appPermissions: _p, appApproval: _a, appReady: _r, ...older } = claude
    vi.mocked(getAuthorizationRequest).mockResolvedValue(older as AuthorizationRequestResultDto)
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Connect an app to Econumo' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /allow/i })).toBeInTheDocument()
    expect(screen.getByText("Registered by the app itself. Econumo doesn't verify its name; check the address below.")).toBeInTheDocument()
  })
})

describe('double-clickjacking guard', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  async function renderConsent() {
    vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
    renderPage()
    await screen.findByText('Claude')
  }

  it('keeps Allow disabled until the page has been visible and focused for a moment', async () => {
    const focused = vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    await renderConsent()
    vi.useFakeTimers()
    const allow = screen.getByRole('button', { name: /allow/i })
    expect(allow).toBeDisabled()
    expect(screen.getByRole('button', { name: /deny/i })).toBeEnabled()

    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(allow).toBeDisabled() // never focused: the clock does not run

    focused.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    act(() => {
      vi.advanceTimersByTime(300)
    })
    expect(allow).toBeDisabled()
    focused.mockReturnValue(false)
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })
    focused.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    act(() => {
      vi.advanceTimersByTime(300)
    })
    expect(allow).toBeDisabled() // losing focus restarted the wait
    act(() => {
      vi.advanceTimersByTime(250)
    })
    expect(allow).toBeEnabled()
  })

  it('arms on a keypress or a moving pointer while focused, not a motionless one', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    await renderConsent()
    const allow = screen.getByRole('button', { name: /allow/i })
    pointerMove(0)
    expect(allow).toBeDisabled()
    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
    })
    expect(allow).toBeEnabled()
  })

  it('arms on pointer movement while focused', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    await renderConsent()
    const allow = screen.getByRole('button', { name: /allow/i })
    expect(allow).toBeDisabled()
    pointerMove(-3)
    expect(allow).toBeEnabled()
  })

  it('does not arm on pointer movement or a keypress while the window is not focused', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    await renderConsent()
    const allow = screen.getByRole('button', { name: /allow/i })
    pointerMove(5)
    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
    })
    expect(allow).toBeDisabled()
  })

  it('disarms when the window loses focus and re-arms only after a fresh interval', async () => {
    const focused = vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    await renderConsent()
    vi.useFakeTimers()
    const allow = screen.getByRole('button', { name: /allow/i })
    pointerMove(4)
    expect(allow).toBeEnabled()

    focused.mockReturnValue(false)
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })
    expect(allow).toBeDisabled()

    focused.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    expect(allow).toBeDisabled()
    act(() => {
      vi.advanceTimersByTime(499)
    })
    expect(allow).toBeDisabled()
    act(() => {
      vi.advanceTimersByTime(2)
    })
    expect(allow).toBeEnabled()
  })

  it('cancels the pending timer when focus is lost before it fires', async () => {
    const focused = vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    await renderConsent()
    vi.useFakeTimers()
    const allow = screen.getByRole('button', { name: /allow/i })
    focused.mockReturnValue(true)
    act(() => {
      window.dispatchEvent(new Event('focus'))
      vi.advanceTimersByTime(300)
    })
    expect(allow).toBeDisabled()
    focused.mockReturnValue(false)
    act(() => {
      window.dispatchEvent(new Event('blur'))
      vi.advanceTimersByTime(2000)
    })
    expect(allow).toBeDisabled()
  })

  it('disarms on blur even if the document still reports focus during the event', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    await renderConsent()
    const allow = screen.getByRole('button', { name: /allow/i })
    pointerMove(4)
    expect(allow).toBeEnabled()
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })
    expect(allow).toBeDisabled()
  })

  it('disarms when the page becomes hidden and re-arms after a fresh interval once visible', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    await renderConsent()
    vi.useFakeTimers()
    const allow = screen.getByRole('button', { name: /allow/i })
    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
    })
    expect(allow).toBeEnabled()

    visibility.mockReturnValue('hidden')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(allow).toBeDisabled()
    pointerMove(5)
    expect(allow).toBeDisabled() // hidden pages cannot arm either

    visibility.mockReturnValue('visible')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(allow).toBeDisabled()
    act(() => {
      vi.advanceTimersByTime(499)
    })
    expect(allow).toBeDisabled()
    act(() => {
      vi.advanceTimersByTime(2)
    })
    expect(allow).toBeEnabled()
  })

  it('disarms when the language changes, as every text on the page does', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    await renderConsent()
    const allow = screen.getByRole('button', { name: /allow/i })
    pointerMove(4)
    await waitFor(() => expect(allow).toBeEnabled())
    try {
      await act(() => i18n.changeLanguage('ru'))
      expect(allow).toBeDisabled()
    } finally {
      await act(() => i18n.changeLanguage('en'))
    }
  })

  it('leaves Deny usable before the guard arms', async () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    vi.mocked(declineAuthorization).mockResolvedValue({ redirectUrl: 'https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s' })
    await renderConsent()
    expect(screen.getByRole('button', { name: /allow/i })).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: /deny/i }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://claude.ai/api/mcp/auth_callback?error=access_denied&state=s'))
  })
})

it('a read-scoped client says it only reads, with no verified line', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue({
    clientName: 'Reports', redirectHost: 'reports.example.test', isLoopback: false, isGlobal: false, scope: 'read', errorRedirectUrl: '', ...econumoItself,
  })
  renderPage()
  expect(await screen.findByText('Reports')).toBeInTheDocument()
  expect(screen.getByText('wants to read your Econumo data.')).toBeInTheDocument()
  expect(screen.getByText(/It can't change anything\./)).toBeInTheDocument()
  expect(screen.queryByText(/made by|verified/i)).not.toBeInTheDocument()
  expect(screen.queryByText('It will be able to read and change your data.')).not.toBeInTheDocument()
})

it('an mcp-scoped third-party client keeps the full-access texts', async () => {
  vi.mocked(getAuthorizationRequest).mockResolvedValue(claude)
  renderPage()
  expect(await screen.findByText('It will be able to read and change your data.')).toBeInTheDocument()
})
