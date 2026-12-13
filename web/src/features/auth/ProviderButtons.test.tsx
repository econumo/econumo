import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { resetDesktopBridgeForTests } from '@/lib/desktopBridge'
import { ProviderButtons } from './ProviderButtons'

function renderButtons(intent: 'login' | 'link' = 'login') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(<QueryClientProvider client={qc}><ProviderButtons intent={intent} /></QueryClientProvider>)
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('renders nothing when no provider is configured', async () => {
  server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  const { container } = renderButtons()
  await new Promise((r) => setTimeout(r, 20))
  expect(container.querySelector('[data-testid="provider-buttons"]')).toBeNull()
})

it('renders one button per provider, in order, and starts the flow on click', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  server.use(
    http.get('*/api/v1/oauth/get-provider-list', () =>
      HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }, { id: 'apple', name: 'Apple' }, { id: 'oidc', name: 'Authentik' }] })),
    http.post('*/api/v1/oauth/start-login', async ({ request }) => {
      const { provider } = (await request.json()) as { provider: string }
      return HttpResponse.json({ success: true, message: '', data: { url: `https://idp/${provider}` } })
    }),
  )
  renderButtons()
  const buttons = await screen.findAllByRole('button')
  expect(buttons.map((b) => b.textContent)).toEqual(['Continue with Google', 'Continue with Apple', 'Continue with Authentik'])
  expect(screen.getByText('or continue with')).toBeInTheDocument()
  await userEvent.click(buttons[2])
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('https://idp/oidc'))
})

it('hides the buttons on the web when the SPA is served from a different origin than the backend', async () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: true }
  localStorage.setItem('selfHosted', JSON.stringify(true))
  localStorage.setItem('backendHost', JSON.stringify('https://money.example.org'))
  server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })))
  const { container } = renderButtons()
  await new Promise((r) => setTimeout(r, 20))
  expect(container.querySelector('[data-testid="provider-buttons"]')).toBeNull()
})

it('shows the buttons when the stored backend host is same-origin but for a trailing slash', async () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: true }
  localStorage.setItem('selfHosted', JSON.stringify(true))
  localStorage.setItem('backendHost', JSON.stringify(`${window.location.origin}/`))
  server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })))
  renderButtons()
  expect(await screen.findByTestId('provider-buttons')).toBeInTheDocument()
})

it('in the desktop window with no bridge, shows the sign-in error instead of navigating', async () => {
  const assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  resetDesktopBridgeForTests()
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)')
  let started = false
  server.use(
    http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })),
    http.post('*/api/v1/oauth/start-login', () => {
      started = true
      return HttpResponse.json({ success: true, message: '', data: { url: 'https://idp/google', flow: 'f' } })
    }),
  )
  renderButtons()
  await userEvent.click(await screen.findByRole('button', { name: 'Continue with Google' }))
  expect(await screen.findByText("Couldn't open your browser. Try again.")).toBeInTheDocument()
  expect(screen.queryByText('The sign-in provider returned an error. Please try again.')).not.toBeInTheDocument()
  expect(started).toBe(false)
  expect(assign).not.toHaveBeenCalled()
  vi.restoreAllMocks()
})

it('in the desktop window, a server refusing the start keeps the sign-in error', async () => {
  resetDesktopBridgeForTests()
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)')
  const shell = window as unknown as { webkit?: unknown; __econumoDesktop?: { receive(m: unknown): void } }
  shell.webkit = {
    messageHandlers: {
      econumo: {
        postMessage: (text: string) => {
          const m = JSON.parse(text) as { id?: string; op: string; doc: string }
          if (m.op === 'signin.begin') {
            setTimeout(() => shell.__econumoDesktop?.receive({ id: m.id, ok: true, port: 41999, nonce: 'n1', doc: m.doc }), 0)
          }
        },
      },
    },
  }
  server.use(
    http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })),
    http.post('*/api/v1/oauth/start-login', () => HttpResponse.json({ success: false, message: 'no', code: 400, errors: {} }, { status: 400 })),
  )
  try {
    renderButtons()
    await userEvent.click(await screen.findByRole('button', { name: 'Continue with Google' }))
    expect(await screen.findByText('The sign-in provider returned an error. Please try again.')).toBeInTheDocument()
    expect(screen.queryByText("Couldn't open your browser. Try again.")).not.toBeInTheDocument()
  } finally {
    delete shell.webkit
    vi.restoreAllMocks()
  }
})
