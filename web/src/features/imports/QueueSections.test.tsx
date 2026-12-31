import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureDeRecipe, userWithRecipe } from '@/test/fixtures'
import { useUiStore } from '@/app/uiStore'
import { useImportQueue } from './queries'
import { FailedImportsSection, SkippedSection, ToReviewSection } from './QueueSections'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const queued = (over: Record<string, unknown> = {}) => ({
  linkId: 'l1', sourceId: 's1', externalAccountId: 'Apple Card', accountId: '', payee: 'Blue Bottle', amount: '12.5',
  currency: 'USD', type: 'expense', postedAt: '2026-08-20 10:42:03', reason: 'unmapped', ...over,
})
const failed = { eventId: 'e9', sourceId: 's1', receivedAt: '2026-08-21 08:00:00', error: 'amount: This value should not be blank.', payload: '{"account":"Apple Card","amount":""}' }
const source = { id: 's1', provider: 'apple-wallet', name: 'iPhone', status: 'active', createdAt: '2026-08-01 00:00:00', cards: [
  { externalAccountId: 'Apple Card', externalName: 'Apple Card', externalCurrency: 'USD', state: 'unmapped', accountId: '', queuedCount: 1, tapCount: 1, lastSeenAt: '2026-08-20 10:42:03' },
] }

function Sections() {
  const { data } = useImportQueue()
  return <>{data ? <><ToReviewSection queued={data.queued} /><SkippedSection skipped={data.skipped} /><FailedImportsSection failed={data.failed} /></> : null}</>
}

function renderSections(importQueue: unknown, importSources: unknown[] = [source], user?: unknown) {
  server.use(...coreHandlers({ importSources, importQueue, importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }], ...(user ? { user } : {}) }))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/', element: <Sections /> }, { path: '/settings/apple-wallet', element: <div>WALLET PAGE</div> }],
    { initialEntries: ['/'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  useUiStore.setState({ transactionModal: null })
  vi.mocked(toast.error).mockClear()
  vi.mocked(toast.success).mockClear()
})

it('shows a queued amount in a known currency like any other amount, placed by the number format', async () => {
  renderSections({ queued: [queued({ amount: '1234.5' }), queued({ linkId: 'l2', type: 'income', amount: '7' })], skipped: [], failed: [] }, [source], userWithRecipe(fixtureDeRecipe))
  expect(await screen.findByText('\u22121.234,50 $')).toBeInTheDocument()
  expect(screen.getByText('+7,00 $')).toBeInTheDocument()
})

it('labels a queued amount in a currency Econumo does not know with its code', async () => {
  renderSections({ queued: [queued({ amount: '1234.5', currency: 'XYZ' })], skipped: [], failed: [] }, [source], userWithRecipe(fixtureDeRecipe))
  expect(await screen.findByText('\u22121.234,5 XYZ')).toBeInTheDocument()
})

it('groups queued rows by card, formats amounts with the money helper, and opens the prefilled transaction dialog on tap', async () => {
  renderSections({ queued: [queued(), queued({ linkId: 'l2', payee: 'Whole Foods', amount: '1234.5' })], skipped: [], failed: [] })
  const user = userEvent.setup()
  expect(await screen.findByText('Apple Card')).toBeInTheDocument()
  expect(screen.getAllByText(/Card not mapped/)).toHaveLength(2)
  // thousand separator only shows up once amounts route through the money helper
  expect(await screen.findByText('\u2212$1,234.50')).toBeInTheDocument()
  await user.click(screen.getByText('Blue Bottle'))
  const params = useUiStore.getState().transactionModal
  expect(params?.importQueued).toEqual({ linkId: 'l1', type: 'expense', accountId: '', amount: '12.5', currency: 'USD', payee: 'Blue Bottle', date: '2026-08-20 10:42:03', pull: false })
})

it('an unmapped card header opens the map dialog in place and links the card', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { ...source, cards: [{ ...source.cards[0], state: 'mapped', accountId: 'acc-1' }] }, run: null } })
  }))
  renderSections({ queued: [queued()], skipped: [], failed: [] })
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Map to account' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: fixtureAccounts[0].name }))
  await user.click(screen.getByRole('button', { name: 'Map' }))
  await waitFor(() => expect(body).toEqual({ sourceId: 's1', externalAccountId: 'Apple Card', accountId: fixtureAccounts[0].id, externalName: 'Apple Card' }))
  expect(screen.queryByText('WALLET PAGE')).not.toBeInTheDocument()
})

it('skip posts skip-queued-event; a skipped row offers Restore, labelled with the card', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/skip-queued-event', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { queued: [], skipped: [queued()], failed: [] } })
  }))
  renderSections({ queued: [queued()], skipped: [], failed: [] })
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Skip Blue Bottle' }))
  await waitFor(() => expect(body).toEqual({ linkId: 'l1' }))
  expect(await screen.findByRole('button', { name: 'Restore Blue Bottle' })).toBeInTheDocument()
  // the skipped section has no group header, so the card name rides in the row itself
  expect(screen.getByText(/Apple Card ·/)).toBeInTheDocument()
})

it('a failed skip toasts the server error', async () => {
  server.use(http.post('*/api/v1/import/skip-queued-event', () =>
    HttpResponse.json({ success: false, message: 'Row already handled.', code: 400, errors: {} }, { status: 400 })))
  renderSections({ queued: [queued()], skipped: [], failed: [] })
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Skip Blue Bottle' }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Row already handled.'))
})

it('needs-attention rows show the error and payload; retry toasts the outcome; discard removes', async () => {
  let retried: unknown
  let discarded: unknown
  server.use(
    http.post('*/api/v1/import/retry-event', async ({ request }) => {
      retried = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { status: 'failed', eventId: 'e9' } })
    }),
    http.post('*/api/v1/import/discard-event', async ({ request }) => {
      discarded = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { queued: [], skipped: [], failed: [] } })
    }),
  )
  renderSections({ queued: [], skipped: [], failed: [failed] })
  const user = userEvent.setup()
  expect(await screen.findByText('amount: This value should not be blank.')).toBeInTheDocument()
  expect(screen.getByText(/"account":"Apple Card"/)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /^Retry/ }))
  await waitFor(() => expect(retried).toEqual({ eventId: 'e9' }))
  await user.click(screen.getByRole('button', { name: /^Discard/ }))
  await waitFor(() => expect(discarded).toEqual({ eventId: 'e9' }))
})

const bridgeSource = { id: 'sm', provider: 'bridge:monobank', name: 'Monobank', status: 'active', createdAt: '2026-08-01 00:00:00', cards: [
  { externalAccountId: 'ACT-1', externalName: 'Checking', externalCurrency: 'USD', state: 'unmapped', accountId: '', queuedCount: 1, tapCount: 0, lastSeenAt: '2026-08-20 10:42:03' },
] }

it('a pull source\'s unmapped row reads "Account not mapped" and a wallet row "Card not mapped"', async () => {
  renderSections(
    { queued: [queued(), queued({ linkId: 'l2', sourceId: 'sm', externalAccountId: 'ACT-1', payee: 'Payroll' })], skipped: [queued({ linkId: 'l3', sourceId: 'sm', externalAccountId: 'ACT-1', payee: 'Rent' })], failed: [] },
    [source, bridgeSource],
  )
  expect(await screen.findByText('Payroll')).toBeInTheDocument()
  // the wording follows the source, known once the source list is in
  await waitFor(() => expect(screen.getAllByText(/Account not mapped/)).toHaveLength(2))
  expect(screen.getAllByText(/Card not mapped/)).toHaveLength(1)
  const user = userEvent.setup()
  await user.click(screen.getByText('Payroll'))
  expect(useUiStore.getState().transactionModal?.importQueued?.pull).toBe(true)
  await user.click(screen.getByText('Blue Bottle'))
  expect(useUiStore.getState().transactionModal?.importQueued?.pull).toBe(false)
})

it('a pull source\'s row opens the map dialog for that source', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { ...bridgeSource, cards: [{ ...bridgeSource.cards[0], state: 'mapped', accountId: fixtureAccounts[0].id }] }, run: null } })
  }))
  renderSections({ queued: [queued({ sourceId: 'sm', externalAccountId: 'ACT-1' })], skipped: [], failed: [] }, [source, bridgeSource])
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Map to account' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: fixtureAccounts[0].name }))
  await user.click(screen.getByRole('button', { name: 'Map' }))
  await waitFor(() => expect(body).toEqual({ sourceId: 'sm', externalAccountId: 'ACT-1', accountId: fixtureAccounts[0].id, externalName: 'Checking' }))
})

it('mapping from the Inbox saves the name this device got from the bank', async () => {
  let body: unknown
  const card = { ...bridgeSource.cards[0], externalAccountId: '01S0qJK', externalName: '01S0qJK' }
  server.use(
    ...coreHandlers({ importSources: [{ ...bridgeSource, cards: [card] }], importQueue: { queued: [queued({ sourceId: 'sm', externalAccountId: '01S0qJK' })], skipped: [], failed: [] } }),
    http.post('*/api/v1/import/ignore-account', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { item: card } })
    }),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  queryClient.setQueryData(['importExternalAccounts', 'sm', 'any'], [{ externalAccountId: '01S0qJK', externalName: 'Savings' }])
  const router = createMemoryRouter([{ path: '/', element: <Sections /> }], { initialEntries: ['/'] })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  await userEvent.click(await screen.findByRole('button', { name: /Ignore/ }))
  await waitFor(() => expect(body).toMatchObject({ externalAccountId: '01S0qJK', externalName: 'Savings' }))
})

it('a pull source\'s group is headed by the account and the source, so two bridges\' groups differ', async () => {
  const citySource = { ...bridgeSource, id: 'sc', provider: 'bridge:citybank', name: 'Citybank', cards: [
    { ...bridgeSource.cards[0], externalAccountId: 'savings', externalName: 'savings' },
  ] }
  const monoSource = { ...bridgeSource, cards: [...bridgeSource.cards, { ...bridgeSource.cards[0], externalAccountId: 'savings', externalName: 'savings' }] }
  server.use(...coreHandlers({
    importSources: [source, monoSource, citySource],
    importQueue: { queued: [
      queued(),
      queued({ linkId: 'l2', sourceId: 'sm', externalAccountId: 'ACT-1', payee: 'Payroll' }),
      queued({ linkId: 'l3', sourceId: 'sm', externalAccountId: 'savings', payee: 'Interest' }),
      queued({ linkId: 'l4', sourceId: 'sc', externalAccountId: 'savings', payee: 'Deposit' }),
    ], skipped: [], failed: [] },
    importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }, { provider: 'bridge:citybank', name: 'Citybank' }],
  }))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // this device has synced Monobank, not Citybank
  queryClient.setQueryData(['importExternalAccounts', 'sm', 'any'], [{ externalAccountId: 'savings', externalName: 'Savings' }])
  const router = createMemoryRouter([{ path: '/', element: <Sections /> }], { initialEntries: ['/'] })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  expect(await screen.findByText('Checking · Monobank')).toBeInTheDocument()
  expect(screen.getByText('Savings · Monobank')).toBeInTheDocument()
  expect(screen.getByText('Unnamed account ings · Citybank')).toBeInTheDocument()
  // on a phone a long heading wraps, account first: truncated, it would lose the source's name
  const heading = screen.getByText('Unnamed account ings · Citybank')
  expect(heading).toHaveClass('break-words')
  for (let el: HTMLElement | null = heading; el; el = el.parentElement) {
    expect(el.className).not.toMatch(/\btruncate\b|whitespace-nowrap/)
  }
  for (const map of screen.getAllByRole('button', { name: 'Map to account' })) {
    expect(map.parentElement).toHaveClass('shrink-0')
  }
  // Apple Wallet's cards keep their wording
  expect(screen.getByText('Apple Card')).toBeInTheDocument()
  const user = userEvent.setup()
  await user.click(screen.getByText('Deposit'))
  expect(useUiStore.getState().transactionModal?.importQueued?.origin).toBe('Citybank · Unnamed account ings')
  await user.click(screen.getByText('Payroll'))
  expect(useUiStore.getState().transactionModal?.importQueued?.origin).toBe('Monobank · Checking')
  await user.click(screen.getByText('Blue Bottle'))
  expect(useUiStore.getState().transactionModal?.importQueued?.origin).toBeUndefined()
})
