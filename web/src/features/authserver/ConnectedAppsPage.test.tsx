import { onlineManager } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getConnectedApps, revokeConnectedApp } from '@/api/authserver'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ConnectedAppsPage } from './ConnectedAppsPage'

vi.mock('@/api/authserver', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/authserver')>()),
  getConnectedApps: vi.fn(),
  revokeConnectedApp: vi.fn(),
}))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const apps = [
  { id: 'g1', clientName: 'Claude', redirectHost: 'claude.ai', isLoopback: false, isGlobal: false, createdAt: '2026-10-01 10:00:00', lastUsedAt: '2026-10-03 09:00:00', clientId: 'c1', isEmbeddable: false },
  { id: 'g2', clientName: 'Codex', redirectHost: '127.0.0.1', isLoopback: true, isGlobal: false, createdAt: '2026-10-02 10:00:00', lastUsedAt: '2026-10-02 10:00:00', clientId: 'c2', isEmbeddable: false },
]

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter([{ path: '/settings/profile/connected-apps', element: <ConnectedAppsPage /> }], {
    initialEntries: ['/settings/profile/connected-apps'],
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.mocked(getConnectedApps).mockReset()
  vi.mocked(revokeConnectedApp).mockReset().mockResolvedValue(undefined)
  vi.mocked(trackEvent).mockClear()
  localStorage.clear()
  window.econumoConfig = { MCP_URL: 'https://money.example.test/mcp' }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

test('lists connected apps with where they send you', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue(apps)
  renderPage()
  expect(await screen.findByText('Claude')).toBeInTheDocument()
  expect(screen.getByText(/claude\.ai/)).toBeInTheDocument()
  expect(screen.getByText(/this computer/i)).toBeInTheDocument()
  expect(screen.getAllByText(/Last used/)).toHaveLength(2)
})

test('marks official apps only', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([{ ...apps[0], isGlobal: true }, apps[1]])
  renderPage()
  await screen.findByText('Claude')
  const badges = screen.getAllByText('Official')
  expect(badges).toHaveLength(1)
  expect(screen.getByTestId('connected-app-g1')).toContainElement(badges[0])
  expect(screen.getByTestId('connected-app-g2')).not.toHaveTextContent('Official')
})

test('revoke asks for confirmation, calls the API and fires the metric', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue(apps)
  const user = userEvent.setup()
  renderPage()
  const revokeButtons = await screen.findAllByRole('button', { name: 'Revoke' })
  await user.click(revokeButtons[0])

  expect(await screen.findByText('Claude will lose access to your Econumo data.')).toBeInTheDocument()
  expect(revokeConnectedApp).not.toHaveBeenCalled()

  const confirm = await screen.findAllByRole('button', { name: 'Revoke' })
  await user.click(confirm[confirm.length - 1])

  await waitFor(() => expect(revokeConnectedApp).toHaveBeenCalledWith('g1'))
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.CONNECTED_APP_REVOKE, {}))
})

test('cancelling the confirmation revokes nothing', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue(apps)
  const user = userEvent.setup()
  renderPage()
  await user.click((await screen.findAllByRole('button', { name: 'Revoke' }))[0])
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByText(/will lose access/)).not.toBeInTheDocument())
  expect(revokeConnectedApp).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalled()
})

test('empty state shows the served MCP address, not the page origin, with a copy button', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([])
  const writeText = vi.fn().mockResolvedValue(undefined)
  const user = userEvent.setup()
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  renderPage()
  expect(await screen.findByText('https://money.example.test/mcp')).toBeInTheDocument()
  expect(screen.queryByText(`${window.location.origin}/mcp`)).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /copy/i }))
  expect(writeText).toHaveBeenCalledWith('https://money.example.test/mcp')
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
})

test('without a served MCP address the empty state says it is unavailable and offers no copy', async () => {
  window.econumoConfig = { MCP_URL: '' }
  vi.mocked(getConnectedApps).mockResolvedValue([])
  renderPage()
  expect(await screen.findByText(/with no path/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /copy/i })).not.toBeInTheDocument()
  expect(screen.queryByText(/\/mcp/)).not.toBeInTheDocument()
  expect(screen.queryByText(/add a custom connector/)).not.toBeInTheDocument()
})

test('existing grants stay listed and revocable when the MCP address is unavailable', async () => {
  window.econumoConfig = { MCP_URL: '' }
  vi.mocked(getConnectedApps).mockResolvedValue(apps)
  renderPage()
  expect(await screen.findByText('Claude')).toBeInTheDocument()
  expect(screen.getAllByRole('button', { name: 'Revoke' })).toHaveLength(2)
  expect(screen.queryByRole('button', { name: /copy/i })).not.toBeInTheDocument()
})

it('offline with nothing loaded on this device, the connected apps list says so instead of an empty or loading page', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderPage()
  expect(await screen.findByTestId('offline-unavailable')).toHaveTextContent('Not available offline')
})

test('ConnectedAppsPage renders DesktopAiConnect in desktop mode', async () => {
  window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_MCP_URL: 'http://127.0.0.1:47000/mcp' }
  renderPage()
  expect(await screen.findByTestId('desktop-ai-connect')).toBeInTheDocument()
  expect(getConnectedApps).not.toHaveBeenCalled()
})
