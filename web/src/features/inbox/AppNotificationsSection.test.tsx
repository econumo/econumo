import type { ReactElement } from 'react'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider, useLocation } from 'react-router'
import { http, HttpResponse } from 'msw'
import type { AppNotificationDto, AppNotificationListDto } from '@/api/dto/notification'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
import { AppNotificationsSection } from './AppNotificationsSection'
import { useInbox } from './useInbox'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const APP_ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
const OTHER_APP_ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abd'
const PNG = 'data:image/png;base64,QUJD'
// The app's name is bidi-isolated inside the label.
const OPEN_NOTES = { name: 'Open \u2068Notes\u2069' }

const notice = (over: Partial<AppNotificationDto> = {}): AppNotificationDto => ({
  id: '0193a1b2-0000-7000-8000-0000000000a1', appId: APP_ID, text: 'Rent is due', path: '/bills/7', expiresAt: '2099-12-20 10:00:00', ...over,
})

const list = (items: AppNotificationDto[], apps: AppNotificationListDto['apps'] = {
  [APP_ID]: { name: 'Notes', logo: PNG, icon: 'note' },
  [OTHER_APP_ID]: { name: 'Meals', logo: '', icon: 'restaurant' },
}): AppNotificationListDto => ({ items, apps })

function AppProbe() {
  const location = useLocation()
  return <div data-testid="app-page">{location.pathname + location.search}</div>
}

function renderWith(element: ReactElement) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/inbox', element }, { path: '/apps/:id', element: <AppProbe /> }],
    { initialEntries: ['/inbox'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

function InboxApps() {
  const inbox = useInbox()
  return <AppNotificationsSection list={inbox.appNotifications} />
}

let dismissed: string[] = []

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  dismissed = []
  vi.mocked(trackEvent).mockClear()
  server.use(http.post('*/api/v1/notification/dismiss-notification', async ({ request }) => {
    dismissed.push(((await request.json()) as { id: string }).id)
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
  window.econumoConfig = {}
})

test('renders the app logo, name and text for each item, newest first as given', () => {
  renderWith(<AppNotificationsSection list={list([
    notice({ id: 'n2', text: 'Groceries' }),
    notice({ id: 'n1', appId: OTHER_APP_ID, text: 'Dinner tonight' }),
  ])} />)
  expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent('Apps')
  const rows = screen.getAllByTestId(/^app-notification-/)
  expect(rows.map((r) => r.dataset.testid)).toEqual(['app-notification-n2', 'app-notification-n1'])
  expect(rows[0]).toHaveTextContent('Notes')
  expect(rows[0]).toHaveTextContent('Groceries')
  expect(rows[0].querySelector('img')).toHaveAttribute('src', PNG)
  expect(rows[1]).toHaveTextContent('Meals')
  expect(rows[1]).toHaveTextContent('Dinner tonight')
  expect(within(rows[0]).getByRole('button', OPEN_NOTES)).toHaveAccessibleDescription('Groceries')
})

test('a row whose app is missing from the list is not rendered', () => {
  renderWith(<AppNotificationsSection list={list([notice({ id: 'n1' }), notice({ id: 'n9', appId: 'gone' })])} />)
  expect(screen.getAllByTestId(/^app-notification-/).map((r) => r.dataset.testid)).toEqual(['app-notification-n1'])
})

test('a tap opens the app at the path and does not dismiss', async () => {
  renderWith(<AppNotificationsSection list={list([notice()])} />)
  await userEvent.click(screen.getByRole('button', OPEN_NOTES))
  expect(await screen.findByTestId('app-page')).toHaveTextContent(`/apps/${APP_ID}?p=%2Fbills%2F7`)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_OPEN, {})
  expect(dismissed).toEqual([])
})

test.each([
  ['https://checklists.econumo.com', 'checklists'],
  ['https://notes.example.test', 'custom'],
])('a tap on a notice of the app at %s says it is %s', async (origin, app) => {
  const queryClient = renderWith(<AppNotificationsSection list={list([notice()])} />)
  queryClient.setQueryData(['apps'], [{ id: APP_ID, origin }])
  await userEvent.click(screen.getByRole('button', OPEN_NOTES))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_OPEN, { app })
})

test('an item without a path opens the app page', async () => {
  renderWith(<AppNotificationsSection list={list([notice({ path: '' })])} />)
  await userEvent.click(screen.getByRole('button', OPEN_NOTES))
  expect((await screen.findByTestId('app-page')).textContent).toBe(`/apps/${APP_ID}`)
})

test('an unusable stored path opens the app page without p', async () => {
  renderWith(<AppNotificationsSection list={list([notice({ path: '//evil.test' })])} />)
  await userEvent.click(screen.getByRole('button', OPEN_NOTES))
  expect((await screen.findByTestId('app-page')).textContent).toBe(`/apps/${APP_ID}`)
})

test('Dismiss calls dismiss-notification with the item id and the row leaves', async () => {
  server.use(...coreHandlers())
  let served = list([notice({ id: 'n1' }), notice({ id: 'n2', text: 'Groceries' })])
  server.use(http.get('*/api/v1/apps/get-app-notification-list', () => HttpResponse.json({ success: true, message: '', data: served })))
  renderWith(<InboxApps />)
  await screen.findByTestId('app-notification-n1')
  served = list([notice({ id: 'n2', text: 'Groceries' })])
  await userEvent.click(within(screen.getByTestId('app-notification-n1')).getByRole('button', { name: 'Dismiss' }))
  await waitFor(() => expect(screen.queryByTestId('app-notification-n1')).toBeNull())
  expect(dismissed).toEqual(['n1'])
  expect(screen.getByTestId('app-notification-n2')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_DISMISS, {})
  expect(vi.mocked(trackEvent).mock.calls.filter(([event]) => event === METRICS.APP_NOTIFICATION_DISMISS)).toHaveLength(1)
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_OPEN, expect.anything())
})

test.each(['/\\evil', '/../x'])('a stored path %s the shared app path check refuses opens the app page without p', async (path) => {
  renderWith(<AppNotificationsSection list={list([notice({ path })])} />)
  await userEvent.click(screen.getByRole('button', OPEN_NOTES))
  expect((await screen.findByTestId('app-page')).textContent).toBe(`/apps/${APP_ID}`)
})

test('dismissing a second row keeps the first row\'s Dismiss disabled while its own call is in flight', async () => {
  const held: (() => void)[] = []
  server.use(http.post('*/api/v1/notification/dismiss-notification', async ({ request }) => {
    dismissed.push(((await request.json()) as { id: string }).id)
    await new Promise<void>((resolve) => { held.push(resolve) })
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  renderWith(<AppNotificationsSection list={list([notice({ id: 'a' }), notice({ id: 'b', text: 'Groceries' })])} />)
  const dismissOf = (id: string) => within(screen.getByTestId(`app-notification-${id}`)).getByRole('button', { name: 'Dismiss' })
  await userEvent.click(dismissOf('a'))
  await waitFor(() => expect(dismissed).toEqual(['a']))
  expect(dismissOf('a')).toBeDisabled()
  await userEvent.click(dismissOf('b'))
  await waitFor(() => expect(dismissed).toEqual(['a', 'b']))
  expect(dismissOf('b')).toBeDisabled()
  expect(dismissOf('a')).toBeDisabled()
  act(() => held.forEach((release) => release()))
})

test('Dismiss is disabled offline', () => {
  renderWith(<AppNotificationsSection list={list([notice()])} />)
  expect(screen.getByRole('button', { name: 'Dismiss' })).toBeEnabled()
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Dismiss' })).toBeDisabled()
})

test('a text that looks like markup or a link is shown as plain text', () => {
  const text = '<b>x</b> https://evil.test'
  renderWith(<AppNotificationsSection list={list([notice({ text })], { [APP_ID]: { name: '<i>N</i> & co', logo: '', icon: 'note' } })} />)
  const row = screen.getByTestId('app-notification-0193a1b2-0000-7000-8000-0000000000a1')
  expect(row.querySelector('b')).toBeNull()
  expect(row.querySelector('i')).toBeNull()
  expect(row.querySelector('a')).toBeNull()
  expect(row).toHaveTextContent(text)
  expect(row).toHaveTextContent('<i>N</i> & co')
  expect(within(row).getByRole('button', { name: 'Open \u2068<i>N</i> & co\u2069' })).toHaveAccessibleDescription(text)
})

test('name and text sit in bdi elements', () => {
  renderWith(<AppNotificationsSection list={list([notice({ text: 'Rent is due' })])} />)
  const isolated = [...document.querySelectorAll('bdi')].map((b) => b.textContent)
  expect(isolated).toEqual(['Notes', 'Rent is due'])
})

test('renders nothing with no item', () => {
  renderWith(<div data-testid="host"><AppNotificationsSection list={list([])} /></div>)
  expect(screen.getByTestId('host')).toBeEmptyDOMElement()
})
