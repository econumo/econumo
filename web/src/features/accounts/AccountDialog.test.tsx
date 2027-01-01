import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { clipboardData, coreHandlers, fixtureAccounts, fixtureConnections, fixtureDeRecipe, fixtureOwner, userWithRecipe } from '@/test/fixtures'
import { appRow } from '@/test/sidebarRows'
import { setToken } from '@/lib/storage'
import { AMOUNT_MIME } from '@/lib/numberFormat/parseAmountInput'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { AccountDialog } from './AccountDialog'
import type { AccountDto } from '@/api/dto/account'
import * as accountApi from '@/api/account'
import * as metrics from '@/lib/metrics'
import { toast } from 'sonner'
import type { CurrentUserDto } from '@/api/dto/user'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { EN_US_RECIPE, recipeJson } from '@/lib/numberFormat/recipe'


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

// a capture answer landing while the form is being edited: the user object changes, nothing else
async function landCapture(queryClient: QueryClient) {
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!
  await act(async () => {
    writeUser(queryClient, { ...user, options: [...user.options, { name: 'number_format', value: recipeJson(EN_US_RECIPE) }] }, { format: beginUserWrite() })
    // the query observers notify on a timer
    await new Promise((r) => setTimeout(r, 20))
  })
}

it('a capture answer landing while a new account is typed keeps the typed fields', async () => {
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.user)).toBeDefined())
  act(() => useUiStore.getState().openAccountModal({ folderId: 'f1' }))
  await screen.findByText('New account')
  await user.type(screen.getByLabelText('Name'), 'New Wallet')
  await user.type(screen.getByLabelText('Balance'), '25')
  await landCapture(queryClient)
  expect(screen.getByLabelText('Name')).toHaveValue('New Wallet')
  expect(screen.getByLabelText('Balance')).toHaveValue('25')
})

it('creates an account with no body id and a numeric balance; correction lands in the transactions cache', async () => {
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
  expect(body).not.toHaveProperty('id')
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

describe('the folder of an account whose caller has none in mind', () => {
  const appsFolder = { id: 'f-apps', name: 'Apps', position: 0, isVisible: 1 }
  const app = appRow({ folderId: 'f-apps' })

  async function createdIn(folders: unknown[], accounts: unknown[], apps: unknown[]) {
    let body: Record<string, unknown> | undefined
    let release = () => {}
    const listed = new Promise<void>((resolve) => { release = resolve })
    const createAccountSpy = vi.spyOn(accountApi, 'createAccount')
    onTestFinished(() => createAccountSpy.mockRestore())
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    server.use(
      ...coreHandlers({ accounts: accounts as never, folders: folders as never }),
      http.get('*/api/v1/apps/get-app-list', async () => {
        await listed
        return HttpResponse.json({ success: true, message: '', data: apps })
      }),
      http.post('*/api/v1/account/create-account', async ({ request }) => {
        body = (await request.json()) as Record<string, unknown>
        return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: 'a-created' }, transaction: null } })
      }),
    )
    const user = userEvent.setup()
    const queryClient = renderDialog(accounts)
    queryClient.setQueryData(queryKeys.folders, folders)
    expect(queryClient.getQueryState(queryKeys.apps)?.data).toBeUndefined()
    act(() => useUiStore.getState().openAccountModal({}))
    await user.type(await screen.findByLabelText('Name'), 'New Wallet')
    // which folder holds only apps is not known yet: Enter must not send the wrong one either
    expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
    fireEvent.submit(document.getElementById('account-dialog-form')!)
    expect(createAccountSpy).not.toHaveBeenCalled()
    release()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(body).toBeDefined())
    return body!.folderId
  }

  it('is not the one that holds only apps', async () => {
    expect(await createdIn([appsFolder, { id: 'f1', name: 'General', position: 1, isVisible: 1 }], [{ ...fixtureAccounts[0], folderId: 'f1' }], [app])).toBe('f1')
  })

  it('is the one that holds only apps when no other is visible', async () => {
    expect(await createdIn([{ id: 'f-hidden', name: 'Hidden', position: 0, isVisible: 0 }, { ...appsFolder, position: 1 }], [], [app])).toBe('f-apps')
  })

  it('is the first folder where the server would refuse a blank one', async () => {
    expect(await createdIn([{ id: 'f-hidden', name: 'Hidden', position: 0, isVisible: 0 }], [{ ...fixtureAccounts[0], folderId: 'f-hidden' }], [])).toBe('f-hidden')
  })

  it('a caller that named the folder does not wait for the app list', async () => {
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    server.use(http.get('*/api/v1/apps/get-app-list', () => delay('infinite')))
    renderDialog(fixtureAccounts)
    act(() => useUiStore.getState().openAccountModal({ folderId: 'f1' }))
    expect(await screen.findByRole('button', { name: 'Add' })).toBeEnabled()
  })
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

it('a refusal with no field on the form is shown as a toast and keeps the dialog open', async () => {
  const toastError = vi.spyOn(toast, 'error')
  server.use(
    http.post('*/api/v1/account/update-account', () =>
      HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { currencyId: ['Currency is not available'] } }, { status: 400 }),
    ),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openAccountModal({ account: fixtureAccounts[0] as unknown as AccountDto })
  await screen.findByText('Edit account')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(toastError).toHaveBeenCalledWith('Currency is not available'))
  expect(screen.getByText('Edit account')).toBeInTheDocument()
  toastError.mockRestore()
})

it('untouched seeded balance saves unchanged', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/update-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: fixtureAccounts[0], transaction: null } })
    }),
  )
  const user = userEvent.setup()
  const account = { ...fixtureAccounts[0], balance: '-1000000000.00000001' } as unknown as AccountDto
  renderDialog([account])
  useUiStore.getState().openAccountModal({ account })

  await screen.findByText('Edit account')
  expect(screen.getByLabelText('Balance')).toHaveValue('-1000000000.00000001')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.balance).toBe('-1000000000.00000001')
})

it('a balance of -0.00000001 passes validation and is sent as typed', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureAccounts[0], id: 'a-new' }, transaction: null } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderDialog([])
  queryClient.setQueryData(queryKeys.folders, [{ id: 'f1', name: 'General', position: 0, isVisible: 1 }])
  useUiStore.getState().openAccountModal({ folderId: 'f1' })
  await screen.findByText('New account')
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.user)?.status).toBe('success'))
  await user.type(screen.getByLabelText('Name'), 'Wallet')
  await user.type(screen.getByLabelText('Balance'), '-0.00000001')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.balance).toBe('-0.00000001')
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
  expect(screen.getByLabelText('Balance')).toHaveValue('1234.5')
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
  expect(screen.getByLabelText('Balance')).toHaveValue('100.5')

  act(() => queryClient.setQueryData(queryKeys.accounts, [{ ...fixtureAccounts[0], balance: '90.5' }]))
  expect(screen.getByLabelText('Balance')).toHaveValue('90.5')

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
  expect(screen.getByLabelText('Balance')).toHaveValue('100.5')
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

describe('account type and limit', () => {
  type Body = Record<string, unknown>
  let bodies: Body[]
  let respond: (body: Body) => Response | undefined
  let track: ReturnType<typeof vi.spyOn>

  const base = { ...fixtureAccounts[0], kind: 'none', negativeLimit: null as string | null }
  const card = (negativeLimit: string | null) => ({ ...base, id: 'a-card', name: 'Visa', kind: 'credit_card', negativeLimit }) as unknown as AccountDto

  const echoItem = (body: Body) => {
    const item: Body = { ...base, id: body.id, name: body.name }
    if ('kind' in body) item.kind = body.kind
    if ('negativeLimit' in body) item.negativeLimit = body.negativeLimit
    return item
  }

  beforeEach(() => {
    bodies = []
    respond = () => undefined
    track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    const handler = async ({ request }: { request: Request }) => {
      const body = (await request.json()) as Body
      bodies.push(body)
      return respond(body) ?? HttpResponse.json({ success: true, message: '', data: { item: echoItem(body), transaction: null } })
    }
    server.use(http.post('*/api/v1/account/create-account', handler), http.post('*/api/v1/account/update-account', handler))
  })

  afterEach(() => vi.restoreAllMocks())

  const kindEvents = () => track.mock.calls.filter((c: unknown[]) => c[0] === metrics.METRICS.ACCOUNT_KIND_SET)

  async function pickKind(user: ReturnType<typeof userEvent.setup>, label: string) {
    await user.click(await screen.findByRole('combobox', { name: 'Type' }))
    await user.click(await screen.findByRole('option', { name: label }))
  }

  // the user arriving re-seeds the form, which would undo what a test typed
  async function renderReady(accounts: unknown[]) {
    const queryClient = renderDialog(accounts)
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.user)?.status).toBe('success'))
  }

  async function openNew() {
    useUiStore.getState().openAccountModal({ folderId: 'f1' })
    await screen.findByText('New account')
  }

  async function openEdit(account: AccountDto) {
    useUiStore.getState().openAccountModal({ account })
    await screen.findByText('Edit account')
  }

  async function createCard(user: ReturnType<typeof userEvent.setup>, limit: string) {
    await renderReady([base])
    await openNew()
    await user.type(screen.getByLabelText('Name'), 'Visa')
    await pickKind(user, 'Credit card')
    await user.type(screen.getByLabelText('Credit limit'), limit)
    await user.click(screen.getByRole('button', { name: 'Add' }))
  }

  it('shows the limit field only for kinds that take one, in the currency of the account', async () => {
    const user = userEvent.setup()
    await renderReady([base])
    await openNew()
    expect(await screen.findByRole('combobox', { name: 'Type' })).toHaveTextContent('Not set')
    expect(screen.queryByLabelText('Credit limit')).toBeNull()
    expect(screen.queryByLabelText('Overdraft limit')).toBeNull()
    const noneHint = screen.getByText("You're warned when upcoming payments would leave the balance below 0.")
    expect(screen.getByRole('combobox', { name: 'Type' })).toHaveAttribute('aria-describedby', noneHint.id)

    await pickKind(user, 'Savings')
    expect(screen.queryByLabelText('Credit limit')).toBeNull()
    expect(screen.queryByLabelText('Overdraft limit')).toBeNull()
    expect(screen.getByText("You're warned when upcoming payments would leave the balance below 0.")).toBeInTheDocument()

    await pickKind(user, 'Credit card')
    expect(screen.queryByText("You're warned when upcoming payments would leave the balance below 0.")).toBeNull()
    const creditLimit = screen.getByLabelText('Credit limit')
    expect(creditLimit).toHaveAttribute('inputmode', 'decimal')
    expect(creditLimit).toHaveAttribute('placeholder', 'Optional')
    // no note under the field: its currency describes it
    const currency = screen.getByText('USD')
    expect(creditLimit).toHaveAttribute('aria-describedby', currency.id)
    await user.type(creditLimit, '2000')

    await pickKind(user, 'Checking')
    expect(screen.getByLabelText('Overdraft limit')).toHaveAttribute('aria-describedby', currency.id)
    expect(screen.queryByLabelText('Credit limit')).toBeNull()
  })

  it('a click anywhere on the Type card opens the picker', async () => {
    const user = userEvent.setup()
    await renderReady([base])
    await openNew()
    const trigger = await screen.findByRole('combobox', { name: 'Type' })
    const card = trigger.closest('.cursor-pointer') as HTMLElement
    await user.click(card)
    await user.click(await screen.findByRole('option', { name: 'Checking' }))
    expect(screen.getByLabelText('Overdraft limit')).toBeInTheDocument()
    // a mouse click on the trigger once must not stop the card from opening it later
    await pickKind(user, 'Savings')
    await user.click(screen.getByText('Type'))
    expect(await screen.findByRole('option', { name: 'Credit card' })).toBeInTheDocument()
  })

  it('a stored limit the check would refuse is neither checked nor sent on a rename', async () => {
    const user = userEvent.setup()
    const big = card('100000000000')
    await renderReady([big])
    await openEdit(big)
    const name = screen.getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Visa Gold')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ name: 'Visa Gold' })
    expect(bodies[0]).not.toHaveProperty('negativeLimit')
    expect(bodies[0]).not.toHaveProperty('kind')
    expect(screen.queryByText('Enter an amount below 100,000,000,000.')).toBeNull()
  })

  it('a stored limit carries over to another kind that takes one, unchecked and unsent', async () => {
    const user = userEvent.setup()
    const big = card('100000000000')
    await renderReady([big])
    await openEdit(big)
    await pickKind(user, 'Checking')
    expect(screen.getByLabelText('Overdraft limit')).toHaveValue('100000000000')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ kind: 'checking' })
    expect(bodies[0]).not.toHaveProperty('negativeLimit')
    expect(screen.queryByText('Enter an amount below 100,000,000,000.')).toBeNull()
  })

  it('on a phone a click-only pick in the sheet selects and leaves the sheet closed', async () => {
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
    }))
    const user = userEvent.setup()
    await renderReady([base])
    await openNew()
    await user.click(await screen.findByRole('button', { name: 'Type, Not set' }))
    const sheet = await screen.findByRole('dialog', { name: 'Type' })
    // assistive tech may activate a row with a click alone, no pointer-down first
    fireEvent.click(within(sheet).getByRole('option', { name: 'Checking' }))
    expect(await screen.findByRole('button', { name: 'Type, Checking' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Type' })).toBeNull())
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(screen.queryByRole('dialog', { name: 'Type' })).toBeNull()
  })

  it('on a phone the Type button is named with its choice', async () => {
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
    }))
    await renderReady([base])
    await openNew()
    expect(await screen.findByRole('button', { name: 'Type, Not set' })).toHaveTextContent('Not set')
  })

  it('creates a credit card with its limit', async () => {
    const user = userEvent.setup()
    await createCard(user, '2000')
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ kind: 'credit_card', negativeLimit: '2000' })
    await waitFor(() => expect(kindEvents()).toEqual([[metrics.METRICS.ACCOUNT_KIND_SET, { kind: 'credit_card' }]]))
  })

  it('a new Not set account sends neither field', async () => {
    const user = userEvent.setup()
    await renderReady([base])
    await openNew()
    await user.type(screen.getByLabelText('Name'), 'Wallet')
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).not.toHaveProperty('kind')
    expect(bodies[0]).not.toHaveProperty('negativeLimit')
    expect(kindEvents()).toHaveLength(0)
  })

  it('turning a card into savings clears its limit; reopened, it shows no limit field', async () => {
    const user = userEvent.setup()
    await renderReady([card('2000')])
    await openEdit(card('2000'))
    expect(screen.getByLabelText('Credit limit')).toHaveValue('2000')
    await pickKind(user, 'Savings')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ kind: 'savings', negativeLimit: null })

    await openEdit({ ...card(null), kind: 'savings' } as AccountDto)
    expect(screen.getByRole('combobox', { name: 'Type' })).toHaveTextContent('Savings')
    expect(screen.queryByLabelText('Credit limit')).toBeNull()
    expect(screen.queryByLabelText('Overdraft limit')).toBeNull()
  })

  it('a rename sends neither field, and the same limit written differently is no change', async () => {
    const user = userEvent.setup()
    await renderReady([card('2000')])
    await openEdit(card('2000'))
    await user.type(screen.getByLabelText('Name'), ' Gold')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).not.toHaveProperty('kind')
    expect(bodies[0]).not.toHaveProperty('negativeLimit')

    await openEdit(card('2000'))
    await user.clear(screen.getByLabelText('Credit limit'))
    await user.type(screen.getByLabelText('Credit limit'), '2000.00')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(2))
    expect(bodies[1]).not.toHaveProperty('kind')
    expect(bodies[1]).not.toHaveProperty('negativeLimit')
    expect(kindEvents()).toHaveLength(0)
  })

  it.each([
    ['-5', 'Enter a number of zero or more, like 2000.'],
    ['1-5', 'Enter a number of zero or more, like 2000.'],
    ['abc', 'Enter a number of zero or more, like 2000.'],
    ['0.000000009', 'Use at most 8 decimal places.'],
    ['100000000000', 'Enter an amount below 100,000,000,000.'],
  ])('refuses the limit %s with "%s" and posts nothing', async (limit, message) => {
    const user = userEvent.setup()
    await createCard(user, limit)
    const error = await screen.findByText(message)
    const field = screen.getByLabelText('Credit limit')
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect(field).toHaveAttribute('aria-describedby', `${error.id} ${screen.getByText('USD').id}`)
    // the rejected submit hands focus to the field, so its error is read out
    await waitFor(() => expect(document.activeElement).toBe(document.getElementById('account-limit')))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(bodies).toHaveLength(0)
  })

  it.each([
    ['1000.125', '1000.125'],
    ['0.00000001', '0.00000001'],
    ['99999999999.12345678', '99999999999.12345678'],
    ['99999999999.99999999', '99999999999.99999999'],
    ['1,5', '1.5'],
    ['2,000', '2000'],
    ['2,000.00', '2000.00'],
  ])('posts the limit %s as %s', async (limit, sent) => {
    const user = userEvent.setup()
    await createCard(user, limit)
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0].negativeLimit).toBe(sent)
  })

  describe('under a "," decimal format', () => {
    beforeEach(() => server.use(...coreHandlers({ user: userWithRecipe(fixtureDeRecipe) })))

    it('a typed lone comma is the decimal mark', async () => {
      const user = userEvent.setup()
      await createCard(user, '1,234')
      await waitFor(() => expect(bodies).toHaveLength(1))
      expect(bodies[0].negativeLimit).toBe('1.234')
    })

    it('an unmarked ambiguous paste is refused; the Plan grid\'s marked copy lands as it is', async () => {
      const user = userEvent.setup()
      await renderReady([base])
      await openNew()
      await user.type(screen.getByLabelText('Name'), 'Visa')
      await pickKind(user, 'Credit card')
      const field = screen.getByLabelText('Credit limit')
      expect(fireEvent.paste(field, { clipboardData: clipboardData({ 'text/plain': '1.234' }) })).toBe(false)
      expect(field).toHaveValue('')
      fireEvent.paste(field, { clipboardData: clipboardData({ 'text/plain': '1.234', [AMOUNT_MIME]: '1.234' }) })
      expect(field).toHaveValue('1.234')
      await user.click(screen.getByRole('button', { name: 'Add' }))
      await waitFor(() => expect(bodies).toHaveLength(1))
      expect(bodies[0].negativeLimit).toBe('1.234')
    })
  })

  it('a card limit of 0 differs from no limit, both ways', async () => {
    const user = userEvent.setup()
    await renderReady([card(null)])
    await openEdit(card(null))
    await user.type(screen.getByLabelText('Credit limit'), '0')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ negativeLimit: '0' })
    expect(bodies[0]).not.toHaveProperty('kind')
    await waitFor(() => expect(kindEvents()).toHaveLength(1))

    await openEdit(card('0'))
    await user.clear(screen.getByLabelText('Credit limit'))
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(2))
    expect(bodies[1]).toHaveProperty('negativeLimit', null)
    await waitFor(() => expect(kindEvents()).toHaveLength(2))
  })

  it('shows the server message for the limit under its field', async () => {
    respond = () => HttpResponse.json(
      { success: false, message: 'Validation failed', code: 400, errors: { negativeLimit: ['Limit refused by the server'] } },
      { status: 400 },
    )
    const user = userEvent.setup()
    await createCard(user, '2000')
    expect(await screen.findByText('Limit refused by the server')).toBeInTheDocument()
    expect(kindEvents()).toHaveLength(0)
  })

  it('shows the server message for the type under the Type select', async () => {
    respond = () => HttpResponse.json(
      { success: false, message: 'Validation failed', code: 400, errors: { kind: ['Type refused by the server'] } },
      { status: 400 },
    )
    const user = userEvent.setup()
    await createCard(user, '2000')
    const message = await screen.findByText('Type refused by the server')
    expect(message.parentElement).toContainElement(screen.getByRole('combobox', { name: 'Type' }))
    expect(kindEvents()).toHaveLength(0)
  })

  it('Enter while offline posts nothing, also once back online', async () => {
    const user = userEvent.setup()
    await renderReady([card('500')])
    await openEdit(card('500'))
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    await user.type(screen.getByLabelText('Name'), ' 2')
    // the submit button sits outside the form, so Enter is the form's own submit
    fireEvent.submit(document.getElementById('account-dialog-form')!)
    act(() => onlineManager.setOnline(true))
    await new Promise((resolve) => setTimeout(resolve, 100))
    expect(bodies).toHaveLength(0)
  })

  it('a limit-only edit the server confirms fires one event; a failed one fires none', async () => {
    const user = userEvent.setup()
    respond = (body) => HttpResponse.json({ success: true, message: '', data: { item: { ...echoItem(body), kind: 'credit_card', negativeLimit: '2000' }, transaction: null } })
    await renderReady([card('500')])
    await openEdit(card('500'))
    await user.clear(screen.getByLabelText('Credit limit'))
    await user.type(screen.getByLabelText('Credit limit'), '2000.00')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toMatchObject({ negativeLimit: '2000.00' })
    await waitFor(() => expect(kindEvents()).toEqual([[metrics.METRICS.ACCOUNT_KIND_SET, { kind: 'credit_card' }]]))

    respond = () => HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })
    await openEdit(card('500'))
    await user.clear(screen.getByLabelText('Credit limit'))
    await user.type(screen.getByLabelText('Credit limit'), '700')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(2))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(kindEvents()).toHaveLength(1)
  })

  it('an older backend without account types shows no Type select', async () => {
    const legacy = { ...fixtureAccounts[0] } as Record<string, unknown>
    delete legacy.kind
    delete legacy.negativeLimit
    await renderReady([legacy])
    await openEdit(legacy as unknown as AccountDto)
    await screen.findByRole('combobox', { name: 'Currency' })
    expect(screen.queryByRole('combobox', { name: 'Type' })).toBeNull()

    await openNew()
    await screen.findByRole('combobox', { name: 'Currency' })
    expect(screen.queryByRole('combobox', { name: 'Type' })).toBeNull()
  })

  it('a new user with no accounts yet, on the serving backend, gets the Type select', async () => {
    await renderReady([])
    await openNew()
    expect(await screen.findByRole('combobox', { name: 'Type' })).toBeInTheDocument()
  })

  it('a stored kind the server no longer offers stays selected under its key, with its limit', async () => {
    const regional = { ...card('300'), kind: 'regional_card' } as AccountDto
    const user = userEvent.setup()
    await renderReady([regional])
    await openEdit(regional)
    expect(screen.getByRole('combobox', { name: 'Type' })).toHaveTextContent('regional_card')
    expect(screen.getByLabelText('Overdraft limit')).toHaveValue('300')
    await user.type(screen.getByLabelText('Name'), ' 2')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).not.toHaveProperty('kind')
    expect(bodies[0]).not.toHaveProperty('negativeLimit')
  })
})

it('editing on a phone focuses no field, so no keyboard covers the form; a new account still starts on the name', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  const account = fixtureAccounts[0] as unknown as AccountDto
  renderDialog([account])
  act(() => useUiStore.getState().openAccountModal({ account }))
  await screen.findByText('Edit account')
  await waitFor(() => expect(screen.getByRole('dialog')).toHaveFocus())
  expect(screen.getByLabelText('Name')).not.toHaveFocus()

  act(() => useUiStore.setState({ accountModal: null }))
  act(() => useUiStore.getState().openAccountModal({}))
  await screen.findByText('New account')
  await waitFor(() => expect(screen.getByLabelText('Name')).toHaveFocus())
})

it('editing on a desktop still starts in Name', async () => {
  const account = fixtureAccounts[0] as unknown as AccountDto
  renderDialog([account])
  act(() => useUiStore.getState().openAccountModal({ account }))
  await screen.findByText('Edit account')
  await waitFor(() => expect(screen.getByLabelText('Name')).toHaveFocus())
})
