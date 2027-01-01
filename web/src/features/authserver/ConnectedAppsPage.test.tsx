import { onlineManager } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getAppList, uninstallApp } from '@/api/apps'
import { getConnectedApps, revokeConnectedApp } from '@/api/authserver'
import type { AppDto } from '@/api/dto/apps'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ConnectedAppsPage } from './ConnectedAppsPage'

vi.mock('@/api/authserver', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/authserver')>()),
  getConnectedApps: vi.fn(),
  revokeConnectedApp: vi.fn(),
}))
vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
  uninstallApp: vi.fn(),
}))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const apps = [
  { id: 'g1', clientName: 'Claude', redirectHost: 'claude.ai', isLoopback: false, isGlobal: false, createdAt: '2026-10-01 10:00:00', lastUsedAt: '2026-10-03 09:00:00', clientId: 'c1', isEmbeddable: false, deletesData: false, resourceName: '' },
  { id: 'g2', clientName: 'Codex', redirectHost: '127.0.0.1', isLoopback: true, isGlobal: false, createdAt: '2026-10-02 10:00:00', lastUsedAt: '2026-10-02 10:00:00', clientId: 'c2', isEmbeddable: false, deletesData: false, resourceName: '' },
]

const embedded = [
  { id: 'g3', clientName: 'Planner', redirectHost: 'planner.example.test', isLoopback: false, isGlobal: true, createdAt: '2026-10-04 10:00:00', lastUsedAt: '2026-10-05 10:00:00', clientId: 'app1', isEmbeddable: true, deletesData: false, resourceName: '' },
  { id: 'g4', clientName: 'Planner', redirectHost: 'planner.example.test', isLoopback: false, isGlobal: true, createdAt: '2026-10-06 10:00:00', lastUsedAt: '2026-10-06 11:00:00', clientId: 'app1', isEmbeddable: true, deletesData: false, resourceName: '' },
]

const plannerApp: AppDto = {
  id: 'app1', name: 'Planner', description: '', logo: '', icon: 'apps', origin: 'https://planner.example.test',
  page: '/', website: '', permissions: ['read', 'write', 'import'], granted: ['read', 'write', 'import'], launcherText: '',
  isGlobal: true, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
}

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
  vi.mocked(revokeConnectedApp).mockReset().mockResolvedValue({ appId: 'a1', approval: 'appr-1' })
  vi.mocked(getAppList).mockReset().mockResolvedValue([])
  vi.mocked(uninstallApp).mockReset().mockResolvedValue({ appId: 'a1', approval: 'appr-1' })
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

test('an assistant connected to an app is a row of its own, named for that app, beside its Econumo connection', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], { ...apps[0], id: 'g5', resourceName: 'Checklists' }])
  const user = userEvent.setup()
  renderPage()
  const forApp = await screen.findByTestId('connected-app-g5')
  expect(forApp).toHaveTextContent('Claude')
  expect(within(forApp).getByText('for Checklists')).toBeInTheDocument()
  expect(within(screen.getByTestId('connected-app-g1')).queryByText(/^for /)).not.toBeInTheDocument()

  await user.click(within(forApp).getByRole('button', { name: 'Revoke' }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveTextContent('Claude will lose access to Checklists.')
  await user.click(within(dialog).getByRole('button', { name: 'Revoke' }))
  await waitFor(() => expect(revokeConnectedApp).toHaveBeenCalledWith('g5'))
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

test('with nothing connected the page shows the served MCP address, not the page origin, with a copy button', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([])
  const writeText = vi.fn().mockResolvedValue(undefined)
  const user = userEvent.setup()
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  renderPage()
  expect(await screen.findByText('No apps are connected yet.')).toBeInTheDocument()
  expect(screen.getByText('https://money.example.test/mcp')).toBeInTheDocument()
  expect(screen.queryByText(`${window.location.origin}/mcp`)).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /copy/i }))
  expect(writeText).toHaveBeenCalledWith('https://money.example.test/mcp')
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
})

test.each([
  ['an app that opens inside Econumo', [embedded[0]], 'connected-app-client-app1'],
  ['an assistant', [apps[0]], 'connected-app-g1'],
])('the MCP address stays above the list with %s connected', async (_, connected, row) => {
  vi.mocked(getConnectedApps).mockResolvedValue(connected)
  renderPage()
  const entry = await screen.findByTestId(row)
  const address = screen.getByText('https://money.example.test/mcp')
  expect(address.compareDocumentPosition(entry) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Copy' })).toBeInTheDocument()
  expect(screen.queryByText('No apps are connected yet.')).not.toBeInTheDocument()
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
  expect(screen.getByText(/with no path/)).toBeInTheDocument()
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

test('an embeddable app shows one card with Uninstall and no Revoke', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], embedded[0], apps[1], embedded[1]])
  renderPage()
  const card = await screen.findByTestId('connected-app-client-app1')
  expect(screen.getAllByText('Planner')).toHaveLength(1)
  expect(card).toHaveTextContent('Official')
  expect(card).toHaveTextContent('Opens inside Econumo')
  expect(within(card).getAllByText(/Last used/)).toHaveLength(1)
  expect(within(card).getByText(/Last used/)).toHaveTextContent('Connected 2026-10-04')
  expect(within(card).getByRole('button', { name: 'Uninstall' })).toBeInTheDocument()
  expect(within(card).queryByRole('button', { name: 'Revoke' })).not.toBeInTheDocument()
  expect(screen.queryByTestId('connected-app-g3')).not.toBeInTheDocument()
  expect(screen.getAllByRole('button', { name: 'Uninstall' })).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Revoke' })).toHaveLength(2)
})

test('Uninstall of an app that deletes data says it is asked to delete it, from the connected app alone', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], embedded[0], { ...embedded[1], deletesData: true }])
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
  expect(await screen.findByText('Planner will lose access to your Econumo data and leave the menu. Planner will also be asked to delete the data it keeps about you.')).toBeInTheDocument()
  expect(getAppList).not.toHaveBeenCalled()
})

test('Uninstall of an app that keeps no data promises no deletion, whatever the apps list says', async () => {
  window.econumoConfig = { MCP_URL: window.location.origin + '/mcp', APPS: true }
  localStorage.setItem('token', 't1')
  vi.mocked(getAppList).mockResolvedValue([{ ...plannerApp, deletesData: true }])
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], ...embedded])
  const user = userEvent.setup()
  renderPage()
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
  expect(await screen.findByText('Planner will lose access to your Econumo data and leave the menu.')).toBeInTheDocument()
})

test('Uninstall confirms and calls uninstall-app with the client id, not a grant id', async () => {
  window.econumoConfig = { MCP_URL: window.location.origin + '/mcp', APPS: true }
  localStorage.setItem('token', 't1')
  vi.mocked(getAppList).mockResolvedValue([plannerApp])
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], ...embedded])
  const user = userEvent.setup()
  renderPage()
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(1))
  await user.click(await screen.findByRole('button', { name: 'Uninstall' }))

  expect(await screen.findByText('Planner will lose access to your Econumo data and leave the menu.')).toBeInTheDocument()
  expect(uninstallApp).not.toHaveBeenCalled()

  vi.mocked(getConnectedApps).mockResolvedValue([apps[0]])
  const confirm = await screen.findAllByRole('button', { name: 'Uninstall' })
  await user.click(confirm[confirm.length - 1])

  await waitFor(() => expect(uninstallApp).toHaveBeenCalledWith('app1'))
  expect(uninstallApp).toHaveBeenCalledTimes(1)
  expect(revokeConnectedApp).not.toHaveBeenCalled()
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, { app: 'custom', global: true, permissions: 'read write import' }))
  await waitFor(() => expect(screen.queryByTestId('connected-app-client-app1')).not.toBeInTheDocument())
  expect(getConnectedApps).toHaveBeenCalledTimes(2)
  expect(getAppList).toHaveBeenCalledTimes(2)
})

test('an app missing from the apps list still uninstalls, without an access property', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([{ ...embedded[0], isGlobal: false }])
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
  const confirm = await screen.findAllByRole('button', { name: 'Uninstall' })
  await user.click(confirm[confirm.length - 1])
  await waitFor(() => expect(uninstallApp).toHaveBeenCalledWith('app1'))
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, { global: false }))
})

test('ordinary apps keep Revoke with the grant id', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue([embedded[0], apps[1]])
  const user = userEvent.setup()
  renderPage()
  const row = await screen.findByTestId('connected-app-g2')
  await user.click(within(row).getByRole('button', { name: 'Revoke' }))
  const confirm = await screen.findAllByRole('button', { name: 'Revoke' })
  await user.click(confirm[confirm.length - 1])
  await waitFor(() => expect(revokeConnectedApp).toHaveBeenCalledWith('g2'))
  expect(uninstallApp).not.toHaveBeenCalled()
})

test('Uninstall is disabled offline', async () => {
  vi.mocked(getConnectedApps).mockResolvedValue(embedded)
  renderPage()
  const button = await screen.findByRole('button', { name: 'Uninstall' })
  expect(button).toBeEnabled()
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Uninstall' })).toBeDisabled())
})

test('rows carry no Activity link: the log is reached from Profile only', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  vi.mocked(getConnectedApps).mockResolvedValue([apps[0], embedded[0]])
  renderPage()
  await screen.findByTestId('connected-app-g1')
  expect(screen.queryByRole('link', { name: 'Activity' })).toBeNull()
  expect(screen.queryByText('Activity')).toBeNull()
})
