import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { getAppList } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { useSidebarStore } from '@/app/uiStore'
import { removeToken, setToken } from '@/lib/storage'
import { resetLauncherOverrides, setLauncherOverride } from './launcherStore'
import { SidebarApps } from './SidebarApps'

vi.mock('@/api/apps')

const PNG = 'data:image/png;base64,QUJD'

function makeApp(over: Partial<AppDto>): AppDto {
  return {
    id: 'a1', name: 'Splitter', description: '', logo: PNG, icon: 'note', origin: 'https://app.test', page: '/',
    settings: '', website: '', access: 'read', notifications: false, launcherText: '', isGlobal: false,
    isInstalled: true, isApproved: true, notificationSettings: { send: true, dot: true }, hasNotifications: false, ...over,
  }
}

let compact = false

function renderSidebar(opts: { url?: string; collapsed?: boolean } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter([{ path: '*', element: <SidebarApps collapsed={opts.collapsed ?? false} /> }], {
    initialEntries: [opts.url ?? '/'],
  })
  const view = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { router, ...view }
}

beforeEach(() => {
  localStorage.clear()
  compact = false
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: compact, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  useSidebarStore.setState({ appsOpen: true })
  resetLauncherOverrides()
  vi.mocked(getAppList).mockReset()
})

afterEach(() => {
  removeToken()
  window.econumoConfig = {}
})

test('renders nothing without installed apps or when apps are unavailable', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ isInstalled: false })])
  const none = renderSidebar()
  await vi.waitFor(() => expect(getAppList).toHaveBeenCalled())
  await act(async () => {})
  expect(none.container).toBeEmptyDOMElement()
  none.unmount()

  vi.mocked(getAppList).mockReset().mockResolvedValue([])
  const empty = renderSidebar()
  await vi.waitFor(() => expect(getAppList).toHaveBeenCalled())
  await act(async () => {})
  expect(empty.container).toBeEmptyDOMElement()
  empty.unmount()

  window.econumoConfig = {}
  vi.mocked(getAppList).mockReset().mockResolvedValue([makeApp({})])
  const unavailable = renderSidebar()
  await act(async () => {})
  expect(unavailable.container).toBeEmptyDOMElement()
  expect(getAppList).not.toHaveBeenCalled()
})

test('renders nothing when the page is opened at an address other than the issuer', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: 'https://econumo.example.test/mcp' }
  vi.mocked(getAppList).mockResolvedValue([makeApp({})])
  const view = renderSidebar()
  await act(async () => {})
  expect(view.container).toBeEmptyDOMElement()
  expect(getAppList).not.toHaveBeenCalled()
})

test('desktop: a row per installed app in list order with logo, name and launcher text', async () => {
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'b2', name: 'Meals', launcherText: 'Soup tonight' }),
    makeApp({ id: 'a1', name: 'Splitter', launcherText: '2 bills open' }),
  ])
  const { router } = renderSidebar()
  expect(await screen.findByText('Apps')).toBeInTheDocument()
  const rows = screen.getAllByRole('button').filter((b) => b.getAttribute('aria-expanded') === null)
  expect(rows.map((r) => within(r).getByTitle(/./).textContent)).toEqual(['Meals', 'Splitter'])
  expect(rows[0]).toHaveTextContent('Soup tonight')
  expect(rows[1]).toHaveTextContent('2 bills open')
  expect(rows[0].querySelector('img')).toHaveAttribute('src', PNG)
  expect(rows[0].querySelector('.size-9 > span')).toHaveClass('size-6')
  expect(rows[0]).toHaveClass('flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left')

  await userEvent.click(rows[1])
  expect(router.state.location.pathname).toBe('/apps/a1')
})

test('a row without launcher text is one line', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: '' })])
  renderSidebar()
  const name = await screen.findByText('Splitter')
  expect(name.parentElement!.children).toHaveLength(1)
})

test("the open app's row has the selected look and aria-current", async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ id: 'a1', name: 'Splitter' }), makeApp({ id: 'b2', name: 'Meals' })])
  renderSidebar({ url: '/apps/a1' })
  const selected = (await screen.findByText('Splitter')).closest('button')!
  expect(selected).toHaveAttribute('aria-current', 'page')
  expect(selected.className).toContain('from-econumo-magenta')
  const other = screen.getByText('Meals').closest('button')!
  expect(other).not.toHaveAttribute('aria-current')
  expect(other.className).not.toContain('from-econumo-magenta')
})

test('another route with the same id selects nothing', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ id: 'a1', name: 'Splitter' })])
  renderSidebar({ url: '/settings/apps/a1' })
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).not.toHaveAttribute('aria-current')
})

test('an unapproved app shows no launcher text even with an override', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ isApproved: false, launcherText: 'Stored' })])
  setLauncherOverride('a1', 'Live')
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).not.toHaveTextContent('Stored')
  expect(row).not.toHaveTextContent('Live')
  expect(row).toHaveAttribute('title', 'Splitter')
})

test('a frame override replaces the stored text in this tab', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Stored' })])
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row).toHaveTextContent('Stored')
  act(() => setLauncherOverride('a1', 'Soup'))
  expect(row).toHaveTextContent('Soup')
  expect(row).not.toHaveTextContent('Stored')
  act(() => setLauncherOverride('a1', ''))
  expect(row).not.toHaveTextContent('Stored')
  expect(screen.getByText('Splitter').parentElement!.children).toHaveLength(1)
})

test('the group collapses and the state is remembered', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({})])
  renderSidebar()
  await screen.findByText('Splitter')
  await userEvent.click(screen.getByRole('button', { name: /Apps/ }))
  expect(screen.queryByText('Splitter')).toBeNull()
  expect(useSidebarStore.getState().appsOpen).toBe(false)
  expect(JSON.parse(localStorage.getItem('sidebarFolders')!).state.appsOpen).toBe(false)
})

test('phone: tiles in the account tile grid', async () => {
  compact = true
  vi.mocked(getAppList).mockResolvedValue([makeApp({ launcherText: 'Soup' })])
  renderSidebar()
  const tile = (await screen.findByText('Splitter')).closest('button')!
  expect(tile.closest('ul')).toHaveClass('grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3')
  expect(tile).toHaveClass('relative flex w-full flex-col items-start overflow-hidden rounded-2xl p-3 pb-2 text-left')
  // As tall as an account tile: a 24 px logo like the account icon, and a text
  // line that keeps its height when the app set no text.
  expect(tile.querySelector('img')!.parentElement).toHaveClass('size-6')
  expect(tile).toHaveTextContent('Soup')
  expect(tile.lastElementChild).toHaveClass('min-h-5')
  expect(screen.getByText('Apps')).toHaveClass('text-lg')
})

test('rail: logo buttons after a separator with name and text in the title, even when the group is collapsed', async () => {
  useSidebarStore.setState({ appsOpen: false })
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'a1', name: 'Splitter', launcherText: '2 bills open' }),
    makeApp({ id: 'b2', name: 'Meals' }),
  ])
  const { container, router } = renderSidebar({ collapsed: true, url: '/apps/b2' })
  const first = await screen.findByRole('button', { name: 'Splitter' })
  expect(first).toHaveAttribute('title', 'Splitter — 2 bills open')
  expect(first).toHaveClass('size-10')
  const second = screen.getByRole('button', { name: 'Meals' })
  expect(second).toHaveAttribute('title', 'Meals')
  expect(second).toHaveAttribute('aria-current', 'page')
  expect(second.className).toContain('from-econumo-magenta')
  const separator = container.querySelector('.h-px')!
  expect(separator).toHaveClass('mx-auto my-1 h-px w-8 bg-border')
  expect(separator.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByText('Apps')).toBeNull()

  await userEvent.click(first)
  expect(router.state.location.pathname).toBe('/apps/a1')
})

test('an unsafe logo falls back to the app icon', async () => {
  vi.mocked(getAppList).mockResolvedValue([makeApp({ logo: 'https://app.test/logo.png', icon: 'restaurant' })])
  renderSidebar()
  const row = (await screen.findByText('Splitter')).closest('button')!
  expect(row.querySelector('img')).toBeNull()
  expect(row).toHaveTextContent('restaurant')
})

test('uninstalled official apps have no launcher', async () => {
  vi.mocked(getAppList).mockResolvedValue([
    makeApp({ id: 'g1', name: 'Official one', isGlobal: true, isInstalled: false, isApproved: false }),
    makeApp({ id: 'a1', name: 'Splitter' }),
  ])
  renderSidebar()
  await screen.findByText('Splitter')
  expect(screen.queryByText('Official one')).toBeNull()
})
