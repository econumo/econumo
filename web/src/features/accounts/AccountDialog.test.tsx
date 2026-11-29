import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureConnections, fixtureOwner } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { AccountDialog } from './AccountDialog'
import type { AccountDto } from '@/api/dto/account'
import * as metrics from '@/lib/metrics'

const UUID_V7 = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

// accounts: already cached when the dialog mounts, so no fetch of them can land over a test's values
function renderDialog(accounts?: unknown[]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  if (accounts) {
    queryClient.setQueryData(queryKeys.accounts, accounts)
  }
  render(
    <QueryClientProvider client={queryClient}>
      <AccountDialog />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockMatchMedia()
  useUiStore.setState({ accountModal: null })
})

it('creates an account with a UUIDv7 op id and numeric balance; correction lands in the transactions cache', async () => {
  let body: Record<string, unknown> | undefined
  const createdAccount = { ...fixtureAccounts[0], id: 'a-created', name: 'New Wallet', balance: '25' }
  const correction = {
    id: 't-corr', author: { id: 'u1', avatar: '', name: 'Ada' }, type: 'income', accountId: 'a-created',
    accountRecipientId: null, amount: '25', amountRecipient: '25', categoryId: null, description: '',
    payeeId: null, tagId: null, date: '2026-07-03 10:00:00',
  }
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: createdAccount, transaction: correction } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.transactions, [])
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])
  useUiStore.getState().openAccountModal({ folderId: 'f1' })

  await screen.findByText('New account')
  await user.type(screen.getByLabelText('Name'), 'New Wallet')
  const balanceField = screen.getByLabelText('Balance')
  await user.clear(balanceField)
  await user.type(balanceField, '20+5=')
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.id).toMatch(UUID_V7)
  expect(body!.balance).toBe('25')
  expect(body!.folderId).toBe('f1')
  expect(body!.name).toBe('New Wallet')
  await waitFor(() =>
    expect(queryClient.getQueryData<{ id: string }[]>(queryKeys.transactions)!.map((t) => t.id)).toEqual(['t-corr']),
  )
})

it('a caller with no folder in mind (the budget page) puts the account in the first folder', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: 'a-created' }, transaction: null } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.folders, [
    { id: 'f2', name: 'Savings', position: 1, isVisible: 1 },
    { id: 'f1', name: 'General', position: 0, isVisible: 1 },
  ])
  useUiStore.getState().openAccountModal({})

  await screen.findByText('New account')
  await user.type(screen.getByLabelText('Name'), 'New Wallet')
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.folderId).toBe('f1')
})

it('a caller that asked to hear about the new account gets it once it is created', async () => {
  const createdAccount = { ...fixtureAccounts[0], id: 'a-created', name: 'Rainy day', balance: '0' }
  server.use(
    http.post('*/api/v1/account/create-account', () => HttpResponse.json({ success: true, message: '', data: { item: createdAccount, transaction: null } })),
  )
  const onCreated = vi.fn()
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ folderId: null, onCreated })
  await screen.findByText('New account')
  await user.type(screen.getByLabelText('Name'), 'Rainy day')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith(expect.objectContaining({ id: 'a-created' })))
})

it('a new account shows 0 as a placeholder, so typing starts clean, and an untouched balance posts 0', async () => {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: 'a-created' }, transaction: null } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ folderId: 'f1' })
  await screen.findByText('New account')
  const balanceField = screen.getByLabelText('Balance')
  expect(balanceField).toHaveValue('')
  expect(balanceField).toHaveAttribute('placeholder', '0')
  await user.type(screen.getByLabelText('Name'), 'Rainy day')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0].balance).toBe('0')

  useUiStore.getState().openAccountModal({ folderId: 'f1' })
  await screen.findByText('New account')
  await user.type(screen.getByLabelText('Name'), 'Wallet')
  await user.type(screen.getByLabelText('Balance'), '123')
  expect(screen.getByLabelText('Balance')).toHaveValue('123')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1].balance).toBe('123')
})

it('shows the exact validation messages', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ folderId: null })
  await screen.findByText('New account')
  const balanceField = screen.getByLabelText('Balance')
  await user.clear(balanceField)
  await user.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByText('Required field')).toBeInTheDocument()
  await user.type(screen.getByLabelText('Name'), 'ab')
  await user.type(balanceField, '10')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByText('Account name must be 3-64 characters')).toBeInTheDocument()
})

it('the currency field searches and picks like a category; the picked currency is posted', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/update-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ account: fixtureAccounts[0] as unknown as AccountDto })

  await screen.findByText('Edit account')
  const currency = await screen.findByRole('combobox', { name: 'Currency' })
  await waitFor(() => expect(currency).toHaveValue('USD, $, US Dollar'))
  await user.click(currency)
  await user.keyboard('eur')
  await user.click(await screen.findByRole('option', { name: 'EUR, €, Euro' }))
  expect(currency).toHaveValue('EUR, €, Euro')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.currencyId).toBe('cur-eur')
})

it('edit mode seeds the raw balance and posts updatedAt in Y-m-d H:i:s', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/update-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
    }),
  )
  const user = userEvent.setup()
  const account = { ...fixtureAccounts[0], balance: 1234.5 } as unknown as AccountDto
  renderDialog([account])
  useUiStore.getState().openAccountModal({ account })

  await screen.findByText('Edit account')
  expect(screen.getByLabelText('Balance')).toHaveValue('1234.50')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.id).toBe(account.id)
  expect(body!.updatedAt).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
  expect(body!.currencyId).toBe('cur-usd')
})

it('edit mode shows the access row for the owner; the share flow posts the grant', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    ...coreHandlers({ connections: fixtureConnections }),
    http.post('*/api/v1/account/grant-access', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ account: fixtureAccounts[0] as unknown as AccountDto })

  await screen.findByText('Edit account')
  await user.click(await screen.findByRole('button', { name: /Access control/ }))
  // ShareAccessDialog: the connection appears with its current (no) access
  await user.click(await screen.findByRole('button', { name: /Partner/ }))
  // AccessLevelDialog: grant admin
  await user.click(await screen.findByRole('button', { name: 'Full control' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body).toMatchObject({ accountId: 'a1', userId: 'u2', role: 'admin' })
})

it('create mode has no access row', async () => {
  renderDialog()
  useUiStore.getState().openAccountModal({ folderId: 'f1' })
  await screen.findByText('New account')
  await screen.findByRole('combobox', { name: 'Currency' })
  expect(screen.queryByRole('button', { name: /Access control/ })).toBeNull()
})

it('edit mode hides the access row from a non-admin member', async () => {
  const foreign = {
    ...fixtureAccounts[0],
    id: 'a-foreign',
    owner: { id: 'u2', avatar: 'pets:sky', name: 'Partner' },
    sharedAccess: [{ user: fixtureOwner, role: 'user', isAccepted: 1 }],
  }
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, foreign], connections: fixtureConnections }))
  renderDialog()
  useUiStore.getState().openAccountModal({ account: foreign as unknown as AccountDto })
  await screen.findByText('Edit account')
  await screen.findByRole('combobox', { name: 'Currency' })
  expect(screen.queryByRole('button', { name: /Access control/ })).toBeNull()
})

// Savings is a per-budget membership role now, set in the budget settings: the
// account dialog has no savings switch and account payloads carry no type.
it('has no savings switch and sends no type on create or update', async () => {
  const bodies: Record<string, unknown>[] = []
  const echo = async ({ request }: { request: Request }) => {
    const body = (await request.json()) as Record<string, unknown>
    bodies.push(body)
    return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: body.id }, transaction: null } })
  }
  server.use(http.post('*/api/v1/account/create-account', echo), http.post('*/api/v1/account/update-account', echo))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ folderId: 'f1' })
  await screen.findByText('New account')
  expect(screen.queryByRole('switch')).toBeNull()
  await user.type(screen.getByLabelText('Name'), 'Wallet')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).not.toHaveProperty('type')

  useUiStore.getState().openAccountModal({ account: fixtureAccounts[0] as unknown as AccountDto })
  await screen.findByText('Edit account')
  expect(screen.queryByRole('switch')).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).not.toHaveProperty('type')
})

it('follows the stored balance when a waiting change is confirmed while the dialog is open', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/update-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderDialog([{ ...fixtureAccounts[0], balance: '100.5' }])
  useUiStore.getState().openAccountModal({ account: { ...fixtureAccounts[0], balance: '90.5' } as unknown as AccountDto })
  await screen.findByText('Edit account')
  expect(screen.getByLabelText('Balance')).toHaveValue('100.50')

  act(() => queryClient.setQueryData(queryKeys.accounts, [{ ...fixtureAccounts[0], balance: '90.5' }]))
  expect(screen.getByLabelText('Balance')).toHaveValue('90.50')

  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(Number(body!.balance)).toBe(90.5)
})

it('keeps a balance the user typed when the stored one moves', async () => {
  const user = userEvent.setup()
  const queryClient = renderDialog([{ ...fixtureAccounts[0], balance: '100.5' }])
  // the user arriving re-seeds the form, which is not what this is about
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.user)?.status).toBe('success'))
  useUiStore.getState().openAccountModal({ account: { ...fixtureAccounts[0], balance: '90.5' } as unknown as AccountDto })
  await screen.findByText('Edit account')
  const balanceField = screen.getByLabelText('Balance')
  await user.clear(balanceField)
  await user.type(balanceField, '42')

  act(() => queryClient.setQueryData(queryKeys.accounts, [{ ...fixtureAccounts[0], balance: '90.5' }]))
  expect(balanceField).toHaveValue('42')
})

it('renaming an account with a waiting change sends the stored balance, not the overlaid one', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/update-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
    }),
  )
  const user = userEvent.setup()
  // the cache holds what the server stores; the list handed to the dialog also counts a waiting expense of 10
  renderDialog([{ ...fixtureAccounts[0], balance: '100.5' }])
  useUiStore.getState().openAccountModal({ account: { ...fixtureAccounts[0], balance: '90.5' } as unknown as AccountDto })

  await screen.findByText('Edit account')
  expect(screen.getByLabelText('Balance')).toHaveValue('100.50')
  await user.type(screen.getByLabelText('Name'), ' 2')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(Number(body!.balance)).toBe(100.5)
})

describe('icon suggestion', () => {
  let asked: URLSearchParams[]
  let posted: Record<string, unknown> | undefined

  beforeEach(() => {
    window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
    asked = []
    posted = undefined
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const params = new URL(request.url).searchParams
        asked.push(params)
        return HttpResponse.json({ success: true, message: '', data: { icon: 'savings' } })
      }),
      ...(['create', 'update'] as const).map((verb) =>
        http.post(`*/api/v1/account/${verb}-account`, async ({ request }) => {
          posted = (await request.json()) as Record<string, unknown>
          return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
        }),
      ),
    )
  })

  afterEach(() => vi.restoreAllMocks())

  it('a new account takes the icon suggested for its name and currency', async () => {
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openAccountModal({})
    await screen.findByText('New account')
    await user.type(screen.getByLabelText('Name'), 'Tagesgeld')
    await waitFor(() => expect(track).toHaveBeenCalledWith(metrics.METRICS.ICON_SUGGESTION_APPLIED, { kind: 'account', source: 'dialog' }), { timeout: 3000 })
    expect(Object.fromEntries(asked[0])).toEqual({ kind: 'account', name: 'Tagesgeld', currency: 'USD' })
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(posted).toBeDefined())
    expect(posted!.icon).toBe('savings')
  })

  it('an icon the user picked stays', async () => {
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openAccountModal({})
    await screen.findByText('New account')
    await user.click(screen.getByRole('option', { name: 'wallet' }))
    await user.type(screen.getByLabelText('Name'), 'Tagesgeld')
    await new Promise((resolve) => setTimeout(resolve, 900))
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(posted).toBeDefined())
    expect(posted!.icon).toBe('wallet')
    expect(asked).toHaveLength(0)
  })

  it('editing an account never asks', async () => {
    const user = userEvent.setup()
    renderDialog([fixtureAccounts[0]])
    useUiStore.getState().openAccountModal({ account: fixtureAccounts[0] as unknown as AccountDto })
    await screen.findByText('Edit account')
    await user.clear(screen.getByLabelText('Name'))
    await user.type(screen.getByLabelText('Name'), 'Tagesgeld')
    await new Promise((resolve) => setTimeout(resolve, 900))
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(posted).toBeDefined())
    expect(posted!.icon).toBe(fixtureAccounts[0].icon)
    expect(asked).toHaveLength(0)
  })
})
