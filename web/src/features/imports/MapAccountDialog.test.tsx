import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import type { ImportCardDto, ImportProvider } from '@/api/dto/imports'
import { MapAccountDialog } from './MapAccountDialog'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const neverSynced: ImportCardDto = { externalAccountId: 'ACT-1', externalName: 'Checking', externalCurrency: 'USD', state: 'unmapped', accountId: '', queuedCount: 0, tapCount: 0, lastSeenAt: '' }
const warning = /This bank account is in USD\. Its amounts will be converted to EUR/

function renderDialog(card: ImportCardDto, provider: ImportProvider = 'bridge:example') {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <MapAccountDialog sourceId="s1" provider={provider} card={card} onClose={() => {}} />
    </QueryClientProvider>,
  )
}

async function pick(name: string) {
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: new RegExp(`${name}$`) }))
  return user
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(...coreHandlers())
})

it.each(['bridge:example', 'simplefin'] as const)('%s: a never-synced bank account mapped onto another currency warns and still maps', async (provider) => {
  let body: unknown
  server.use(http.post('*/api/v1/import/link-account', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { id: 's1', cards: [] }, run: null } })
  }))
  renderDialog(neverSynced, provider)
  const user = await pick('Euro Stash')
  expect(screen.getByRole('status')).toHaveTextContent(warning)
  await user.click(screen.getByRole('button', { name: 'Map' }))
  await waitFor(() => expect(body).toEqual({ sourceId: 's1', externalAccountId: 'ACT-1', accountId: 'a3', externalName: 'Checking' }))
})

it('the same currency shows nothing', async () => {
  renderDialog(neverSynced)
  await pick('Cash')
  expect(screen.queryByText(warning)).not.toBeInTheDocument()
})

it('a bank account with no currency shows nothing', async () => {
  renderDialog({ ...neverSynced, externalCurrency: '' })
  await pick('Euro Stash')
  expect(screen.queryByText(/will be converted/)).not.toBeInTheDocument()
})

it('a bank account that has synced shows nothing (the server checks it)', async () => {
  renderDialog({ ...neverSynced, tapCount: 4 })
  await pick('Euro Stash')
  expect(screen.queryByText(warning)).not.toBeInTheDocument()
})

it('an Apple Wallet card, whose taps carry the merchant currency, shows nothing', async () => {
  renderDialog(neverSynced, 'apple-wallet')
  await pick('Euro Stash')
  expect(screen.queryByText(warning)).not.toBeInTheDocument()
})
