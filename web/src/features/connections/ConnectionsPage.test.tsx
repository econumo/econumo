import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureConnections } from '@/test/fixtures'
import { ConnectionsPage } from './ConnectionsPage'
import { useBillingPortalStore } from '@/features/access/billingPortalStore'

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/settings/connections', element: <ConnectionsPage /> },
      { path: '/settings', element: <div>SETTINGS HUB</div> },
    ],
    { initialEntries: ['/settings/connections'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('lists connections; empty override shows the empty state', async () => {
  server.use(...coreHandlers({ connections: fixtureConnections }))
  renderPage()
  expect(await screen.findByText('Partner')).toBeInTheDocument()
  expect(screen.getByTestId('user-avatar')).toHaveAttribute('data-avatar', fixtureConnections[0].user.avatar)
})

it('shows the empty state without connections', async () => {
  server.use(...coreHandlers())
  renderPage()
  expect(await screen.findByText('List is empty')).toBeInTheDocument()
})

it('leaves the phone header to the title: both labelled buttons sit in the page body', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q === '(max-width: 1023px)', media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(...coreHandlers())
  renderPage()
  const header = (await screen.findByRole('heading', { name: 'Shared access' })).closest('header')!
  expect(within(header).getAllByRole('button')).toEqual([within(header).getByRole('button', { name: 'back' })])
  expect(screen.getByText('Create invitation')).not.toHaveClass('hidden')
  expect(screen.getByRole('button', { name: 'Create invitation' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Accept invitation' })).toBeInTheDocument()
})

it('generate invite posts an empty body and shows the code dialog', async () => {
  let body: unknown
  server.use(
    ...coreHandlers(),
    http.post('*/api/v1/connection/generate-invite', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { item: { code: 'aB3f9', expiredAt: '2026-07-03 12:05:00' } } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Create invitation' }))
  expect(await screen.findByTestId('invite-code')).toHaveTextContent('aB3f9')
  expect(screen.getByText(/The code is valid for 5 minutes\./)).toBeInTheDocument()
  expect(body).toEqual({})
})

it('accept invite posts the code and renders the refreshed list', async () => {
  let body: unknown
  server.use(
    ...coreHandlers(),
    http.post('*/api/v1/connection/accept-invite', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { items: fixtureConnections } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Accept invitation' }))
  await user.type(await screen.findByLabelText('Invitation code'), 'aB3f9')
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  expect(await screen.findByText('Partner')).toBeInTheDocument()
  expect(body).toEqual({ code: 'aB3f9' })
  await waitFor(() => expect(screen.queryByLabelText('Invitation code')).not.toBeInTheDocument())
})

it('accept invite failure keeps the dialog open with the server message', async () => {
  server.use(
    ...coreHandlers(),
    http.post('*/api/v1/connection/accept-invite', () =>
      HttpResponse.json({ success: false, message: 'ConnectionCode is incorrect', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Accept invitation' }))
  await user.type(await screen.findByLabelText('Invitation code'), 'zzzzz')
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('ConnectionCode is incorrect')
  expect(screen.getByLabelText('Invitation code')).toBeInTheDocument()
})

function utcIn(days: number): string {
  return new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 19).replace('T', ' ')
}

const partner = (over: Partial<(typeof fixtureConnections)[0]>) => [{ ...fixtureConnections[0], ...over }]

it('shows no status or pay button for a full-access connection', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: fixtureConnections }))
  renderPage()
  expect(await screen.findByText('Partner')).toBeInTheDocument()
  expect(screen.queryByText(/Read-only|Subscription ends/)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Pay for Partner' })).not.toBeInTheDocument()
})

it('shows an ends-in status without a pay button for a far-off trial connection', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: partner({ accessUntil: utcIn(30) }) }))
  renderPage()
  expect(await screen.findByText('Subscription ends in 30 days')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Pay for Partner' })).not.toBeInTheDocument()
})

it('shows no ending status or pay button for a partner billing reports as renewing', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      connections: partner({ accessUntil: utcIn(2) }),
      billingAccess: { available: true, user: null, connections: [{ id: 'u2', paid: true, renewing: true }] },
    }),
  )
  renderPage()
  expect(await screen.findByText('Partner')).toBeInTheDocument()
  await waitFor(() => expect(screen.queryByText(/Subscription ends/)).not.toBeInTheDocument())
  expect(screen.queryByRole('button', { name: 'Pay for Partner' })).not.toBeInTheDocument()
})

it('shows no ending status or pay button until billing access has answered', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  let release = () => {}
  const answered = new Promise<void>((resolve) => (release = resolve))
  server.use(...coreHandlers({ connections: partner({ accessUntil: utcIn(2) }) }))
  server.use(
    http.get('*/api/v1/user/get-billing-access', async () => {
      await answered
      return HttpResponse.json({ success: true, message: '', data: { available: false, user: null, connections: [] } })
    }),
  )
  renderPage()
  expect(await screen.findByText('Partner')).toBeInTheDocument()
  expect(screen.queryByText(/Subscription ends/)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Pay for Partner' })).not.toBeInTheDocument()
  release()
  // unavailable: today's status
  expect(await screen.findByText('Subscription ends in 2 days')).toBeInTheDocument()
})

// the widths themselves need a real browser; jsdom lays nothing out
it('never cuts the name, the read-only note or the pay button, and lets the button move below the person', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: partner({ accessLevel: 'readonly' }) }))
  renderPage()
  const pay = await screen.findByRole('button', { name: 'Pay for Partner' })
  for (const text of [screen.getByText('Partner'), screen.getByText('Read-only')]) {
    expect(text).not.toHaveClass('truncate')
  }
  expect(pay).toHaveClass('whitespace-normal', 'h-auto', 'shrink')
  expect(pay).not.toHaveClass('whitespace-nowrap')
  expect(pay).not.toHaveClass('shrink-0')
  expect(pay.parentElement).toHaveClass('flex-wrap')
  // the ⋮ stays on the first line: it is outside the part that wraps
  expect(pay.parentElement).not.toContainElement(screen.getByRole('button', { name: 'connection actions Partner' }))
})

it('shows the pay button for a readonly connection and mints a link with the for hint', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  let body: unknown
  server.use(
    ...coreHandlers({ connections: partner({ accessLevel: 'readonly' }) }),
    http.post('*/api/v1/user/create-billing-link', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { url: 'https://pay.example.test/?t=x&for=u2' } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Read-only')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Pay for Partner' }))
  await waitFor(() =>
    expect(useBillingPortalStore.getState().url?.split('#')[0]).toBe('https://pay.example.test/?t=x&for=u2'),
  )
  expect(body).toEqual({ for: 'u2' })
})

it('shows the status but no pay button when billing is disabled', async () => {
  server.use(...coreHandlers({ connections: partner({ accessLevel: 'readonly' }) }))
  renderPage()
  expect(await screen.findByText('Read-only')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Pay for Partner' })).not.toBeInTheDocument()
})

it('delete connection confirms with the name and posts the user id', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ connections: fixtureConnections }),
    http.post('*/api/v1/connection/delete-connection', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'connection actions Partner' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText(/Are you sure you want to remove the connection with Partner\?/)).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(body).toEqual({ id: 'u2' }))
})
