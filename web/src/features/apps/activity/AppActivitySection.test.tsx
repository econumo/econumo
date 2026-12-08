import { render, screen, waitFor, within } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getAppActivityList, getAppList, issueAppCode } from '@/api/apps'
import type { AppActivityListDto, AppDto } from '@/api/dto/apps'
import { resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppSettingsPage } from '../AppSettingsPage'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('next-themes', () => ({ useTheme: () => ({ resolvedTheme: 'light' }) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'

const app: AppDto = {
  id: ID, name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
  settings: '/settings', website: '', access: 'read', notifications: false, launcherText: '', isGlobal: true,
  isInstalled: true, isApproved: true, notificationSettings: { send: true, dot: true }, hasNotifications: false,
}

const history: AppActivityListDto = {
  items: [{
    type: 'write', clientId: ID, appName: 'Splitter', subject: 'transaction', verb: 'added', day: '2026-12-08',
    at: '2026-12-08 10:05:00', outcome: 'ok', count: 1, counts: null, link: null,
  }],
  apps: [{ id: ID, name: 'Splitter' }],
  timezone: 'UTC',
  nextCursor: null,
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  client.setQueryData(['user'], { id: 'u1', options: [{ name: 'onboarding', value: 'completed' }] })
  const router = createMemoryRouter(
    [
      { path: '/settings/apps/:appId', element: <AppSettingsPage /> },
      { path: '/settings/apps/activity', element: <div>ACTIVITY PAGE</div> },
    ],
    { initialEntries: [`/settings/apps/${ID}`] },
  )
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

async function activityCard(): Promise<HTMLElement> {
  return screen.findByRole('region', { name: 'Activity' })
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  resetNavTracking()
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  vi.mocked(getAppActivityList).mockReset().mockResolvedValue(history)
  vi.mocked(issueAppCode).mockReset().mockImplementation(() => new Promise(() => {}))
})

afterEach(() => {
  removeToken()
  vi.restoreAllMocks()
})

it.each([
  ['approval', { ...app, isApproved: false }, () => screen.getByRole('button', { name: 'Allow' })],
  ['missing', null, () => screen.getByText("This app isn't installed.")],
  ['uninstalled', { ...app, isInstalled: false, isApproved: false }, () => screen.getByText('You uninstalled this app. Install it again to open it.')],
  ['frame', app, () => document.querySelector('iframe')],
] as const)('renders on the settings page in the approval, missing and frame states: %s', async (_name, listed, state) => {
  vi.mocked(getAppList).mockResolvedValue(listed ? [listed] : [])
  renderPage()
  await waitFor(() => expect(state()).not.toBeNull())
  const card = await activityCard()
  expect(within(card).getByRole('heading', { level: 2, name: 'Activity' })).toBeInTheDocument()
  expect(await within(card).findByText('Transaction: added')).toBeInTheDocument()
  expect(getAppActivityList).toHaveBeenCalledWith({ appId: ID, cursor: undefined })
})

it('links to the combined page filtered by the app', async () => {
  renderPage()
  const card = await activityCard()
  expect(within(card).getByRole('link', { name: 'See all activity' })).toHaveAttribute('href', `/settings/apps/activity?app=${ID}`)
})

it('shows at most five entries', async () => {
  vi.mocked(getAppActivityList).mockResolvedValue({ ...history, items: Array.from({ length: 8 }, () => history.items[0]), nextCursor: 'c1' })
  renderPage()
  const card = await activityCard()
  await within(card).findAllByText('Transaction: added')
  expect(within(card).getAllByRole('listitem')).toHaveLength(5)
  expect(within(card).queryByRole('button', { name: 'Show more' })).toBeNull()
})

it('offline shows that activity is unavailable, never the cached entries', async () => {
  renderPage()
  const card = await activityCard()
  await within(card).findByText('Transaction: added')
  onlineManager.setOnline(false)
  await waitFor(() => expect(within(card).getByTestId('offline-unavailable')).toBeInTheDocument())
  expect(within(card).queryByText('Transaction: added')).toBeNull()
})
