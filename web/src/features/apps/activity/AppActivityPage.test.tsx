import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getAppActivityList } from '@/api/apps'
import type { AppActivityListDto } from '@/api/dto/apps'
import { recordPathname, resetNavTracking } from '@/lib/navigation'
import { removeToken, setToken } from '@/lib/storage'
import { AppActivityPage } from './AppActivityPage'

vi.mock('@/api/apps', () => ({ getAppActivityList: vi.fn() }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const NOTES = 'e1000000-0000-0000-0000-000000000003'
const TWIN = 'e1000000-0000-0000-0000-000000000004'
const OTHER = 'e1000000-0000-0000-0000-000000000005'

const apps: AppActivityListDto['apps'] = [
  { id: NOTES, name: 'Notes', source: 'app' },
  { id: TWIN, name: 'Notes', source: 'app' },
  { id: OTHER, name: 'Planner', source: 'app' },
]

function listFor(appId: string | undefined): AppActivityListDto {
  const known = appId === undefined || apps.some((a) => a.id === appId)
  return {
    items: known
      ? [{
          type: 'write', clientId: appId ?? NOTES, appName: appId === OTHER ? 'Planner' : 'Notes', source: 'app', subject: 'transaction',
          verb: appId === OTHER ? 'deleted' : 'added', day: '2026-12-08', at: '2026-12-08 10:05:00', outcome: 'ok', count: 1, counts: null, link: null,
        }]
      : [],
    apps,
    timezone: 'UTC',
    nextCursor: null,
  }
}

function renderPage(url: string, from?: string) {
  if (from !== undefined) {
    recordPathname(from)
    recordPathname(url.split('?')[0])
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter([{ path: '/settings/profile/activity', element: <AppActivityPage /> }], { initialEntries: ['/settings', url] })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

const list = vi.mocked(getAppActivityList)

beforeEach(() => {
  localStorage.clear()
  resetNavTracking()
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  list.mockReset().mockImplementation(({ appId }) => Promise.resolve(listFor(appId)))
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
})

it('filters by the app in the URL and offers All apps plus the apps with history', async () => {
  renderPage(`/settings/profile/activity?app=${OTHER}`)
  expect(await screen.findByText('Transaction: deleted')).toBeInTheDocument()
  expect(list).toHaveBeenCalledWith({ appId: OTHER, cursor: undefined })
  const select = screen.getByRole('combobox', { name: 'App or API token' })
  expect(select).toHaveTextContent('Planner')
  await userEvent.click(select)
  const options = await screen.findAllByRole('option')
  expect(options.map((o) => o.textContent)).toEqual(['All apps and API tokens', 'Notes', 'Notes', 'Planner'])
})

it('an app id in capitals selects the same app', async () => {
  renderPage(`/settings/profile/activity?app=${OTHER.toUpperCase()}`)
  expect(await screen.findByText('Transaction: deleted')).toBeInTheDocument()
  expect(list).toHaveBeenCalledWith({ appId: OTHER, cursor: undefined })
  expect(screen.getByRole('combobox', { name: 'App or API token' })).toHaveTextContent('Planner')
})

it('asks without a filter when the URL has none', async () => {
  renderPage('/settings/profile/activity')
  expect(await screen.findByText('Transaction: added')).toBeInTheDocument()
  expect(list).toHaveBeenCalledWith({ appId: undefined, cursor: undefined })
  expect(screen.getByRole('combobox', { name: 'App or API token' })).toHaveTextContent('All apps and API tokens')
})

it('changing the filter replaces ?app=', async () => {
  const router = renderPage('/settings/profile/activity')
  await screen.findByText('Transaction: added')
  await userEvent.click(screen.getByRole('combobox', { name: 'App or API token' }))
  // the second of two apps with the same name is its own option
  await userEvent.click((await screen.findAllByRole('option', { name: 'Notes' }))[1])
  await waitFor(() => expect(router.state.location.search).toBe(`?app=${TWIN}`))
  expect(router.state.historyAction).toBe('REPLACE')
  await waitFor(() => expect(list).toHaveBeenCalledWith({ appId: TWIN, cursor: undefined }))

  await userEvent.click(screen.getByRole('combobox', { name: 'App or API token' }))
  await userEvent.click(await screen.findByRole('option', { name: 'All apps and API tokens' }))
  await waitFor(() => expect(router.state.location.search).toBe(''))
})

it('an app id with no history shows the empty list, never echoes the id, and All apps clears it', async () => {
  const router = renderPage('/settings/profile/activity?app=%3Cscript%3Enot-an-id')
  expect(await screen.findByText('No activity yet.')).toBeInTheDocument()
  expect(list).toHaveBeenCalledWith({ appId: '<script>not-an-id', cursor: undefined })
  const select = screen.getByRole('combobox', { name: 'App or API token' })
  expect(select).toHaveTextContent('All apps and API tokens')
  expect(document.body).not.toHaveTextContent('not-an-id')
  await userEvent.click(select)
  await userEvent.click(await screen.findByRole('option', { name: 'All apps and API tokens' }))
  await waitFor(() => expect(router.state.location.search).toBe(''))
})

it('offline shows neither the filter nor cached entries', async () => {
  renderPage('/settings/profile/activity')
  await screen.findByText('Transaction: added')
  onlineManager.setOnline(false)
  await waitFor(() => expect(screen.getByTestId('offline-unavailable')).toBeInTheDocument())
  expect(screen.queryByText('Transaction: added')).toBeNull()
  expect(screen.queryByRole('combobox')).toBeNull()
})

it('another tab signing in as someone else replaces the list and the select, open options included', async () => {
  renderPage('/settings/profile/activity')
  expect(await screen.findByText('Transaction: added')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('combobox', { name: 'App or API token' }))
  expect(await screen.findByRole('option', { name: 'Planner' })).toBeInTheDocument()

  localStorage.setItem('token', 't2')
  localStorage.setItem('sessionUserId', 'u2')
  act(() => window.dispatchEvent(new StorageEvent('storage', { key: 'token', storageArea: localStorage })))

  expect(screen.getByText('You signed in or out in another tab.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
  expect(screen.queryByRole('combobox')).toBeNull()
  expect(screen.queryByRole('option')).toBeNull()
  for (const text of ['Transaction', 'Notes', 'Planner', 'All apps']) {
    expect(document.body).not.toHaveTextContent(text)
  }
})

it('a valid ?app= shows no app in the select until the options arrive', async () => {
  let resolve: (dto: AppActivityListDto) => void = () => {}
  list.mockImplementation(() => new Promise((r) => { resolve = r }))
  renderPage(`/settings/profile/activity?app=${OTHER}`)
  const select = await screen.findByRole('combobox', { name: 'App or API token' })
  expect(select).toBeDisabled()
  expect(select).not.toHaveTextContent('All apps and API tokens')
  expect(select).toHaveTextContent('')

  act(() => resolve(listFor(OTHER)))
  await screen.findByText('Transaction: deleted')
  expect(select).toBeEnabled()
  expect(select).toHaveTextContent('Planner')
})

it('a ?app= whose first page failed settles on All apps so the filter can be cleared', async () => {
  list.mockImplementation(() => Promise.reject(new Error('down')))
  renderPage(`/settings/profile/activity?app=${OTHER}`)
  expect(await screen.findByText("Activity couldn't be loaded.")).toBeInTheDocument()
  const select = screen.getByRole('combobox', { name: 'App or API token' })
  expect(select).toBeEnabled()
  expect(select).toHaveTextContent('All apps and API tokens')
})

it.each([
  ['without an OAuth server', { APPS: false }],
  ['in desktop mode', { APP_MODE: 'desktop' as const }],
  ['in a tab at another address than the issuer', { APPS: true, MCP_URL: 'https://elsewhere.example.test/mcp' }],
])('lists the activity %s: personal tokens work everywhere', async (_label, config) => {
  window.econumoConfig = config
  renderPage('/settings/profile/activity')
  expect(await screen.findByText('Transaction: added')).toBeInTheDocument()
  expect(screen.getByText('What apps and API tokens did with your data.')).toBeInTheDocument()
})

it('names a personal token with the API token mark, in the list and in the filter', async () => {
  const TOKEN = '0190d9f0-0000-7000-8000-00000000f001'
  list.mockReset().mockResolvedValue({
    items: [
      { type: 'write', clientId: TOKEN, appName: 'Backup script', source: 'token', subject: 'request', verb: 'sent', day: '2026-12-08',
        at: '2026-12-08 10:05:00', outcome: 'ok', count: 1, counts: null, link: null },
      { type: 'write', clientId: TOKEN, appName: '', source: 'token', subject: 'import_event', verb: 'received', day: '2026-12-08',
        at: '2026-12-08 10:04:00', outcome: 'ok', count: 1, counts: null, link: null },
    ],
    apps: [{ id: TOKEN, name: 'Backup script', source: 'token' }, { id: NOTES, name: 'Notes', source: 'app' }],
    timezone: 'UTC',
    nextCursor: null,
  })
  renderPage('/settings/profile/activity')
  expect(await screen.findByText('Request: sent')).toBeInTheDocument()
  expect(screen.getByText('Bank transaction: received')).toBeInTheDocument()
  expect(screen.getAllByText('API token')).toHaveLength(2)
  await userEvent.click(screen.getByRole('combobox', { name: 'App or API token' }))
  const options = await screen.findAllByRole('option')
  expect(options.map((o) => o.textContent)).toEqual(['All apps and API tokens', 'Backup scriptAPI token', 'Notes'])
})

function crumbHrefs(): (string | null)[] {
  return screen.getAllByRole('link').map((l) => l.getAttribute('href'))
}

it('sits under Profile: its crumbs lead to Settings and Profile', async () => {
  renderPage('/settings/profile/activity', '/settings/profile')
  await screen.findByText('Transaction: added')
  expect(crumbHrefs()).toEqual(['/settings', '/settings/profile'])
})

it('opened from Settings > Apps, its crumbs lead back to Apps', async () => {
  renderPage('/settings/profile/activity', '/settings/apps')
  await screen.findByText('Transaction: added')
  expect(crumbHrefs()).toEqual(['/settings', '/settings/apps'])
})

it('opened from Settings > Apps while apps are off, it falls back to Profile', async () => {
  window.econumoConfig = { APPS: false }
  renderPage('/settings/profile/activity', '/settings/apps')
  await screen.findByText('Transaction: added')
  expect(crumbHrefs()).toEqual(['/settings', '/settings/profile'])
})

it('opened from Connected apps, its crumbs lead back through Profile to Connected apps', async () => {
  renderPage(`/settings/profile/activity?app=${NOTES}`, '/settings/profile/connected-apps')
  await screen.findByText('Transaction: added')
  expect(crumbHrefs()).toEqual(['/settings', '/settings/profile', '/settings/profile/connected-apps'])
})
