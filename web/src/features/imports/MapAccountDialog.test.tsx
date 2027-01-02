import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureEur } from '@/test/fixtures'
import { AccountDialog } from '@/features/accounts/AccountDialog'
import { useUiStore } from '@/app/uiStore'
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
      <AccountDialog />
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
  useUiStore.setState({ accountModal: null })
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

describe('creating the account from the dialog', () => {
  const openPicker = async (typed = '') => {
    const user = userEvent.setup()
    await user.click(await screen.findByRole('combobox', { name: 'Account' }))
    if (typed) await user.keyboard(typed)
    return user
  }
  const form = async () => within(await screen.findByRole('dialog', { name: /new account|add account|create account/i }))

  it('offers the bank account by its name, opens the form with its name and currency, and maps what was created', async () => {
    const sent: { create?: Record<string, unknown>; link?: Record<string, unknown> } = {}
    server.use(
      http.post('*/api/v1/account/create-account', async ({ request }) => {
        sent.create = await request.json() as Record<string, unknown>
        return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: 'a-new', name: 'Travel Euro', currency: fixtureEur } } })
      }),
      http.post('*/api/v1/import/link-account', async ({ request }) => {
        sent.link = await request.json() as Record<string, unknown>
        return HttpResponse.json({ success: true, message: '', data: { item: { id: 's1', cards: [] }, run: null } })
      }),
    )
    renderDialog({ ...neverSynced, externalName: 'Travel Euro', externalCurrency: 'eur' })
    const user = await openPicker()
    await user.click(await screen.findByRole('option', { name: /«Travel Euro»/ }))
    const dialog = await form()
    expect(dialog.getByLabelText('Name')).toHaveValue('Travel Euro')
    await user.click(dialog.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(sent.create).toMatchObject({ name: 'Travel Euro', currencyId: fixtureEur.id }))
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Account' })).toHaveValue('Travel Euro'))
    expect(screen.queryByText(/will be converted/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Map' }))
    await waitFor(() => expect(sent.link).toMatchObject({ externalAccountId: 'ACT-1', accountId: 'a-new' }))
  })

  it('opens the form with a typed name; cancelling it returns to the mapping with nothing picked', async () => {
    renderDialog(neverSynced)
    const user = await openPicker('Rainy day')
    await user.click(await screen.findByRole('option', { name: /«Rainy day»/ }))
    const dialog = await form()
    expect(dialog.getByLabelText('Name')).toHaveValue('Rainy day')
    await user.click(dialog.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByRole('button', { name: 'Map' })).toBeDisabled()
  })

  it('leaves the currency of an Apple Wallet card, which is the merchant\'s, out of the form', async () => {
    renderDialog({ ...neverSynced, externalName: 'Blue Card', externalCurrency: 'EUR' }, 'apple-wallet')
    const user = await openPicker()
    await user.click(await screen.findByRole('option', { name: /«Blue Card»/ }))
    await form()
    expect(useUiStore.getState().accountModal).toMatchObject({ name: 'Blue Card', currencyId: undefined })
  })

  it('offers nothing to create offline', async () => {
    onlineManager.setOnline(false)
    try {
      renderDialog({ ...neverSynced, externalName: 'Travel Euro' })
      await openPicker()
      expect(screen.queryByText(/«Travel Euro»/)).not.toBeInTheDocument()
    } finally {
      onlineManager.setOnline(true)
    }
  })
})

it('suggests no name for a bank account that the bank did not name', async () => {
  renderDialog({ ...neverSynced, externalName: 'ACT-1' })
  await userEvent.setup().click(await screen.findByRole('combobox', { name: 'Account' }))
  await screen.findAllByRole('option')
  expect(screen.queryByText(/«/)).not.toBeInTheDocument()
  expect(screen.getByText('Type a name to create it')).toBeInTheDocument()
})
