import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { installFakeShell } from '@/test/fakeDesktopShell'
import { RequireAuth } from '@/app/RequireAuth'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, resetAppLockForTests } from '@/features/appLock/lockStore'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { METRICS, trackEvent } from '@/lib/metrics'
import { DesktopSignInListener } from './DesktopSignInDialog'
import { OAuthCallbackPage } from './OAuthCallbackPage'
import { resetDesktopSignInForTests, storedDesktopNonce, useDesktopSignIn, useStartOAuth } from './oauthQueries'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const START = { success: true, message: '' }

function StartButton({ intent }: { intent: 'login' | 'link' }) {
  const start = useStartOAuth()
  return (
    <button type="button" onClick={() => start.mutate({ provider: 'google', intent })}>
      start
    </button>
  )
}

function renderApp(path: string, extraRoutes: Parameters<typeof createMemoryRouter>[0] = []) {
  const router = createMemoryRouter(
    [
      {
        element: (
          <>
            <DesktopSignInListener />
            <Outlet />
          </>
        ),
        children: [
          { path: '/login', element: <div>LOGIN PAGE</div> },
          { path: '/start-login', element: <StartButton intent="login" /> },
          ...extraRoutes,
          {
            element: <RequireAuth />,
            children: [
              { path: '/start-link', element: <StartButton intent="link" /> },
              { path: '/settings/profile/linked-accounts', element: <div>LINKED ACCOUNTS</div> },
            ],
          },
        ],
      },
    ],
    { initialEntries: [path] },
  )
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

let shell: ReturnType<typeof installFakeShell>
const assign = vi.fn()

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = {}
  resetDesktopSignInForTests()
  resetAppLockForTests()
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  assign.mockClear()
  vi.mocked(trackEvent).mockClear()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  shell = installFakeShell()
  server.use(
    http.post('*/api/v1/oauth/start-login', () => HttpResponse.json({ ...START, data: { url: 'https://idp/login', flow: 'f-login' } })),
    http.post('*/api/v1/oauth/start-link', () => HttpResponse.json({ ...START, data: { url: 'https://idp/link', flow: 'f-link' } })),
  )
})

afterEach(() => {
  shell.uninstall()
  vi.restoreAllMocks()
})

async function startFrom(path: string) {
  const router = renderApp(path)
  await userEvent.click(screen.getByRole('button', { name: 'start' }))
  await screen.findByText('Finish signing in in your browser')
  return router
}

it('shows the waiting dialog, and Cancel cancels the attempt and clears both slots', async () => {
  await startFrom('/start-login')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(shell.cancelled()).toEqual(['nonce-1'])
  expect(storedDesktopNonce()).toBe('')
  expect(sessionStorage.getItem('oauthFlow')).toBeNull()
  expect(screen.queryByText('Finish signing in in your browser')).not.toBeInTheDocument()
})

it('expiry closes the dialog with no message', async () => {
  const router = await startFrom('/start-login')
  act(() => shell.emit({ event: 'signin.expired', nonce: 'nonce-1' }))
  await waitFor(() => expect(screen.queryByText('Finish signing in in your browser')).not.toBeInTheDocument())
  expect(router.state.location.search).toBe('')
  expect(assign).not.toHaveBeenCalled()
})

it('ignores a result for another nonce', async () => {
  await startFrom('/start-login')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-0', kind: 'login', code: 'c0' }))
  expect(assign).not.toHaveBeenCalled()
  expect(screen.getByText('Finish signing in in your browser')).toBeInTheDocument()
})

it('an error result goes to the sign-in page with its code', async () => {
  const router = await startFrom('/start-login')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-1', kind: 'error', error: 'account_exists_password', intent: 'login' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/login'))
  expect(router.state.location.search).toBe('?oauthError=account_exists_password')
  expect(storedDesktopNonce()).toBe('')
})

it('a login result hands the code to the callback page, which still finds the flow after the reload', async () => {
  await startFrom('/start-login')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-1', kind: 'login', code: 'c1' }))
  expect(assign).toHaveBeenCalledWith('/oauth/callback#handoff=c1')
  expect(storedDesktopNonce()).toBe('')

  // the navigation is a new document: in-memory state is gone and the root listener mounts again
  let exchanged: unknown
  server.use(http.post('*/api/v1/oauth/exchange-handoff', async ({ request }) => {
    exchanged = await request.json()
    return HttpResponse.json({ token: 'eco_ses_new', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '', createdAt: '2020-01-01 00:00:00' } })
  }))
  shell.uninstall()
  shell = installFakeShell()
  resetDesktopSignInForTests()
  cleanup()
  window.history.replaceState(null, '', '/oauth/callback#handoff=c1')
  const router = renderApp('/oauth/callback#handoff=c1', [{ path: '/oauth/callback', element: <OAuthCallbackPage /> }, { path: '/', element: <div>HOME</div> }])
  await waitFor(() => expect(exchanged).toEqual({ code: 'c1', flow: 'f-login' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/'))
  expect(shell.cancelled()).toEqual([])
  expect(vi.mocked(trackEvent)).toHaveBeenCalledWith(METRICS.DESKTOP_BROWSER_SIGN_IN)
})

it('after a reload the abandoned attempt is cancelled and its late result ignored', async () => {
  sessionStorage.setItem('oauthDesktopNonce', 'nonce-old')
  sessionStorage.setItem('oauthFlow', 'f-old')
  const router = renderApp('/login')
  await waitFor(() => expect(shell.cancelled()).toEqual(['nonce-old']))
  expect(storedDesktopNonce()).toBe('')
  expect(sessionStorage.getItem('oauthFlow')).toBe('f-old')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-old', kind: 'login', code: 'late' }))
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-old', kind: 'error', error: 'denied', intent: 'login' }))
  expect(assign).not.toHaveBeenCalled()
  expect(router.state.location.search).toBe('')
})

it('a link result is completed at once while App lock is engaged', async () => {
  signIn('u1')
  let completed: unknown
  server.use(http.post('*/api/v1/oauth/complete-link', async ({ request }) => {
    completed = await request.json()
    return HttpResponse.json({ ...START, data: { provider: 'google' } })
  }))
  const router = await startFrom('/start-link')
  writeConfig(testConfig({ userId: 'u1' }))
  act(() => initAppLock())
  expect(useDesktopSignIn.getState().active?.intent).toBe('link')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-1', kind: 'link', code: 'lc1' }))
  await waitFor(() => expect(completed).toEqual({ code: 'lc1', flow: 'f-link' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/profile/linked-accounts'))
  expect(screen.queryByText('LINKED ACCOUNTS')).not.toBeInTheDocument()
  expect(vi.mocked(trackEvent)).toHaveBeenCalledWith(METRICS.IDENTITY_LINKED, { provider: 'google' })
  expect(vi.mocked(trackEvent)).toHaveBeenCalledWith(METRICS.DESKTOP_BROWSER_SIGN_IN)
})

it('a refused link completion reaches the linked accounts page with its message', async () => {
  signIn('u1')
  server.use(http.post('*/api/v1/oauth/complete-link', () =>
    HttpResponse.json({ success: false, message: 'Linked elsewhere', code: 400, errors: {} }, { status: 400 })))
  const router = await startFrom('/start-link')
  act(() => shell.emit({ event: 'signin.result', nonce: 'nonce-1', kind: 'link', code: 'lc1' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/profile/linked-accounts'))
  expect(router.state.location.state).toEqual({ desktopLinkError: 'Linked elsewhere' })
  expect(vi.mocked(trackEvent)).not.toHaveBeenCalledWith(METRICS.DESKTOP_BROWSER_SIGN_IN)
})

it('renders nothing and installs no receiver outside the desktop window', () => {
  shell.uninstall()
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 Chrome/140')
  renderApp('/login')
  expect((window as unknown as { __econumoDesktop?: unknown }).__econumoDesktop).toBeUndefined()
})
