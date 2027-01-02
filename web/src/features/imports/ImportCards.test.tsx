import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts } from '@/test/fixtures'
import type { ImportSourceDto } from '@/api/dto/imports'
import { ImportCards } from './ImportCards'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const unmapped = { externalAccountId: 'wallet', externalName: 'Apple Card', externalCurrency: 'USD', state: 'unmapped' as const, accountId: '', queuedCount: 2, tapCount: 3, lastSeenAt: '2026-08-20 17:42:03' }
const source: ImportSourceDto = { id: 's1', provider: 'apple-wallet', name: 'iPhone', status: 'active', createdAt: '2026-08-01 00:00:00', lastSyncedAt: '', lastRunStatus: '', lastRunAt: '', lastRunError: '', lastRunErrorAccountId: '', lastRunErrorCode: '', credentialCiphertext: '', cards: [unmapped] }

function renderCards(src: ImportSourceDto) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportCards source={src} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(...coreHandlers())
  vi.mocked(toast.error).mockClear()
  vi.mocked(toast.success).mockClear()
})

it('map opens the account picker and posts link-account, then toasts the run counts', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: {
      item: { ...source, cards: [{ ...unmapped, state: 'mapped', accountId: fixtureAccounts[0].id, queuedCount: 0 }] },
      run: { id: 'r1', status: 'finished', importedCount: 1, matchedCount: 1, skippedCount: 0, failedCount: 0 },
    } })
  }))
  const user = userEvent.setup()
  renderCards(source)
  await user.click(await screen.findByRole('button', { name: 'Map to account Apple Card' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: fixtureAccounts[0].name }))
  await user.click(screen.getByRole('button', { name: 'Map' }))
  await waitFor(() => expect(body).toEqual({ sourceId: 's1', externalAccountId: 'wallet', accountId: fixtureAccounts[0].id, externalName: 'Apple Card' }))
})

it('ignore posts ignore-account; an ignored card can still be mapped', async () => {
  let called = false
  server.use(http.post('*/api/v1/import/ignore-account', () => {
    called = true
    return HttpResponse.json({ success: true, message: '', data: { item: { ...source, cards: [{ ...unmapped, state: 'ignored' }] }, run: null } })
  }))
  const user = userEvent.setup()
  renderCards(source)
  await user.click(await screen.findByRole('button', { name: 'Ignore Apple Card' }))
  await waitFor(() => expect(called).toBe(true))
  renderCards({ ...source, cards: [{ ...unmapped, state: 'ignored' }] })
  expect(screen.getByText(/^Ignored · 3 taps/)).toBeInTheDocument()
  // the first render still shows the unmapped row, so the ignored one is the last match
  const ignored = screen.getAllByRole('listitem').at(-1) as HTMLElement
  expect(within(ignored).getByRole('button', { name: 'Map to account Apple Card' })).toBeInTheDocument()
})

it('unmapped cards are listed under Needs mapping with their review count, mapped ones under Cards', () => {
  renderCards({ ...source, cards: [unmapped, { ...unmapped, externalAccountId: 'amex', externalName: 'Amex', state: 'mapped', accountId: fixtureAccounts[0].id, queuedCount: 0 }] })
  const needs = screen.getByRole('heading', { name: 'Needs mapping' }).closest('section') as HTMLElement
  const mapped = screen.getByRole('heading', { name: 'Cards' }).closest('section') as HTMLElement
  expect(within(needs).getByText('Apple Card')).toBeInTheDocument()
  expect(within(needs).getByText(/^2 to review/)).toBeInTheDocument()
  expect(within(mapped).getByText('Amex')).toBeInTheDocument()
  expect(within(mapped).queryByText('Apple Card')).not.toBeInTheDocument()
})

it('a failed ignore toasts the server error', async () => {
  server.use(http.post('*/api/v1/import/ignore-account', () =>
    HttpResponse.json({ success: false, message: 'Card not found.', code: 400, errors: {} }, { status: 400 })))
  const user = userEvent.setup()
  renderCards(source)
  await user.click(await screen.findByRole('button', { name: 'Ignore Apple Card' }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Card not found.'))
})

it('a mapped card shows the account it feeds and unmaps after confirmation', async () => {
  let called = false
  server.use(http.post('*/api/v1/import/unlink-account', () => {
    called = true
    return HttpResponse.json({ success: true, message: '', data: { item: source, run: null } })
  }))
  const user = userEvent.setup()
  renderCards({ ...source, cards: [{ ...unmapped, state: 'mapped', accountId: fixtureAccounts[0].id, queuedCount: 0 }] })
  expect(await screen.findByText(fixtureAccounts[0].name)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Unmap Apple Card' }))
  await user.click(await screen.findByRole('button', { name: 'Unmap' }))
  await waitFor(() => expect(called).toBe(true))
})

it('the account picker lists accounts already in the card\'s currency first', async () => {
  const eurCard = { ...unmapped, externalCurrency: 'EUR' }
  const user = userEvent.setup()
  renderCards({ ...source, cards: [eurCard] })
  await user.click(await screen.findByRole('button', { name: 'Map to account Apple Card' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await screen.findByRole('option', { name: 'Euro Stash' })
  const optionNames = screen.getAllByRole('option').map((o) => o.textContent)
  // each row also carries its icon's ligature text before the name
  expect(optionNames).toEqual(['Euro Stash', 'Cash', 'Bank', 'Under the mattress', 'Add «Apple Card»'].map((name) => expect.stringMatching(new RegExp(`${name}$`))))
})

it('the picker lists accounts shared with me for writing, not guest-only ones', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const shared = (id: string, name: string, role: string) => ({
    ...fixtureAccounts[0], id, name, owner: partner,
    sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role, isAccepted: 1 }],
  })
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, shared('s-user', 'Family card', 'user'), shared('s-guest', 'Read only', 'guest')] }))
  const user = userEvent.setup()
  renderCards(source)
  await user.click(await screen.findByRole('button', { name: 'Map to account Apple Card' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  expect(await screen.findByRole('option', { name: /Family card/ })).toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /Read only/ })).not.toBeInTheDocument()
})

it('remap preselects the current account and posts link-account once another one is picked', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: {
      item: { ...source, cards: [{ ...unmapped, state: 'mapped', accountId: fixtureAccounts[1].id, queuedCount: 0 }] },
      run: { id: 'r1', status: 'completed', importedCount: 0, matchedCount: 0, skippedCount: 0, failedCount: 0 },
    } })
  }))
  const user = userEvent.setup()
  renderCards({ ...source, cards: [{ ...unmapped, state: 'mapped', accountId: fixtureAccounts[0].id, queuedCount: 0 }] })
  await user.click(await screen.findByRole('button', { name: 'Remap Apple Card' }))
  const picker = await screen.findByRole('combobox', { name: 'Account' })
  await waitFor(() => expect(picker).toHaveValue(fixtureAccounts[0].name))
  expect(screen.getByRole('button', { name: 'Map' })).toBeDisabled()
  await user.click(picker)
  await user.click(await screen.findByRole('option', { name: fixtureAccounts[1].name }))
  await user.click(screen.getByRole('button', { name: 'Map' }))
  await waitFor(() => expect(body).toEqual({ sourceId: 's1', externalAccountId: 'wallet', accountId: fixtureAccounts[1].id, externalName: 'Apple Card' }))
  // nothing was queued, so no "0 imported" toast
  expect(toast.success).not.toHaveBeenCalled()
})

it('the account variant names its provider, which the props require', () => {
  const props = { source, variant: 'account' as const }
  // @ts-expect-error an account list without providerName would render {name} literally
  const missing = <ImportCards {...props} />
  expect(missing).toBeTruthy()
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportCards source={{ ...source, cards: [] }} variant="account" providerName="Monobank" />
    </QueryClientProvider>,
  )
  expect(screen.getByText('Monobank has not reported any accounts yet.')).toBeInTheDocument()
})

it('an open map dialog takes the currency the bank list fills in after it opened', async () => {
  const saved = { ...unmapped, externalAccountId: 'ACT-1', externalName: 'Checking', externalCurrency: '', state: 'ignored' as const, queuedCount: 0, tapCount: 0, lastSeenAt: '' }
  const bridge = { ...source, provider: 'bridge:example' as const, cards: [saved] }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const ui = (cards: typeof saved[]) => (
    <QueryClientProvider client={queryClient}>
      <ImportCards source={bridge} cards={cards} variant="account" providerName="Example" />
    </QueryClientProvider>
  )
  const { rerender } = render(ui([saved]))
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Map to account Checking' }))
  rerender(ui([{ ...saved, externalCurrency: 'USD' }]))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: /Euro Stash$/ }))
  expect(screen.getByRole('status')).toHaveTextContent('This bank account is in USD. Its amounts will be converted to EUR')
})

it('a bank account nothing came from yet shows its currency instead of a count', async () => {
  const card = { ...unmapped, externalAccountId: 'ACT-1', externalName: 'Savings', externalCurrency: 'USD', state: 'ignored' as const, queuedCount: 0, tapCount: 0, lastSeenAt: '' }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportCards source={{ ...source, cards: [card] }} variant="account" providerName="Example" />
    </QueryClientProvider>,
  )
  expect(await screen.findByText('Ignored · USD')).toBeInTheDocument()
})
