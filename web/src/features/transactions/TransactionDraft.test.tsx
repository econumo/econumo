import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureLabels, fixturePayees, fixtureTags } from '@/test/fixtures'
import { getOps } from '@/features/pendingWrites/store'
import { getSessionUserId } from '@/lib/storage'
import { trackEvent } from '@/lib/metrics'
import type { AccountDto } from '@/api/dto/account'
import type { CategoryDto } from '@/api/dto/category'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { LabelDto } from '@/api/dto/label'
import { TransactionForm, type DraftOptions, type DraftValues } from './TransactionDialog'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

const otherOwner = { id: 'u2', avatar: 'face:amber', name: 'Bo' }
const sharedAccount = (role: 'admin' | 'user') => ({
  id: 'a-shared', owner: otherOwner, folderId: 'f1', name: 'Shared', position: 9,
  currency: fixtureAccounts[0].currency, balance: '10', type: 1, icon: 'wallet',
  sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role, isAccepted: 1 }], transactionsRevision: 1,
})
const rentCategory = { ...fixtureCategories[0], id: 'cat-rent', ownerUserId: 'u2', name: 'Rent' }

const initial: DraftValues = {
  type: 'expense',
  accountId: 'a1',
  date: '2026-07-03 10:00:00',
  amount: '12.50',
  description: 'Coffee',
  category: { id: 'cat-food' },
  payee: { id: 'p1' },
  tag: { id: 'tag1' },
  labels: [{ id: 'label1' }],
}

function renderDraft(over: Partial<DraftOptions> = {}, extraAccounts: unknown[] = []) {
  const onSave = vi.fn<(values: DraftValues) => void>()
  const onDone = vi.fn()
  const draft: DraftOptions = {
    initial,
    accounts: [...fixtureAccounts.slice(0, 2), ...extraAccounts] as AccountDto[],
    lists: {
      categories: [...fixtureCategories, rentCategory] as CategoryDto[],
      payees: fixturePayees as PayeeDto[],
      tags: fixtureTags as TagDto[],
      labels: fixtureLabels as LabelDto[],
    },
    proposed: {
      categories: [{ name: 'Snacks', income: false }, { name: 'Bonus', income: true }],
      payees: ['Corner Shop'],
      tags: ['trip'],
      labels: ['work'],
    },
    onSave,
    ...over,
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false, networkMode: 'always' } } })
  const router = createMemoryRouter(
    [{ path: '/', element: <TransactionForm params={{}} onDone={onDone} draft={draft} /> }],
    { initialEntries: ['/'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { onSave, onDone }
}

// every request the dialog makes: a draft brings its own accounts and lists, so
// only the signed-in user's data (and the probe its load fires) may be read
let requests: { method: string; path: string }[] = []

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(
    ...coreHandlers(),
    // the user data load probes the linked sign-ins
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
  mockMatchMedia()
  vi.mocked(trackEvent).mockClear()
  requests = []
  server.events.on('request:start', ({ request }) => {
    requests.push({ method: request.method, path: new URL(request.url).pathname })
  })
})

afterEach(() => {
  server.events.removeAllListeners()
})

// the folder list too: hidden-folder accounts are offered only to a search
const USER_DATA_READS = ['/api/v1/user/get-user-data', '/api/v1/oauth/get-identity-list', '/api/v1/account/get-folder-list']
const expectNoWrites = () => {
  expect(requests.filter((r) => r.method !== 'GET')).toEqual([])
  expect(requests.filter((r) => !USER_DATA_READS.includes(r.path))).toEqual([])
}

const chipOf = (name: string, kind: 'tag' | 'label') =>
  screen.getAllByRole('checkbox', { name: new RegExp('^' + name) }).find((el) => el.getAttribute('data-kind') === kind)

const openHeading = () => screen.findByRole('heading', { name: 'Edit row' })
// the user's create right on the account loads with the user data
const waitForCreateRight = () => screen.findByRole('button', { name: 'Add tag or label' })

it('draft save returns values without a request', async () => {
  const user = userEvent.setup()
  const { onSave, onDone } = renderDraft()
  await openHeading()
  await user.click(screen.getByRole('button', { name: 'date' }))
  await user.click(screen.getByRole('button', { name: /July 15th, 2026/ }))
  const notes = screen.getByLabelText('Notes')
  await user.clear(notes)
  await user.type(notes, 'Latte')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  expect(onSave).toHaveBeenCalledTimes(1)
  expect(onSave.mock.calls[0][0]).toEqual({ ...initial, date: '2026-07-15 00:00:00', description: 'Latte' })
  expect(onDone).toHaveBeenCalledTimes(1)
  expect(trackEvent).not.toHaveBeenCalled()
  expectNoWrites()
})

it('an untouched save returns the initial values exactly, keep account and pending names included', async () => {
  const user = userEvent.setup()
  const start: DraftValues = {
    ...initial,
    accountId: null,
    amount: '7.10',
    category: { newName: 'Snacks' },
    payee: { newName: 'Corner Shop' },
    tag: { newName: 'trip' },
    labels: [{ newName: 'work' }, { id: 'label1' }],
  }
  const { onSave } = renderDraft({ initial: start, keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: true } })
  await openHeading()
  expect(screen.getByRole('combobox', { name: 'account' })).toHaveValue('This row’s account')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0]).toEqual(start)
})

it('draft offers expense and income only', async () => {
  renderDraft()
  await openHeading()
  const types = within(screen.getByRole('radiogroup', { name: 'type' })).getAllByRole('radio')
  expect(types.map((r) => r.textContent)).toEqual(['Income', 'Expense'])
})

it('draft lists proposed names with New', async () => {
  const user = userEvent.setup()
  renderDraft()
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  expect(await screen.findByRole('option', { name: /^Snacks.*New$/ })).toBeInTheDocument()
  expect(screen.getByRole('option', { name: 'Food' })).toBeInTheDocument()
  // another owner's category and the other type's proposal stay out
  expect(screen.queryByRole('option', { name: /Rent/ })).not.toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /Bonus/ })).not.toBeInTheDocument()
  await user.keyboard('{Escape}')

  await user.click(screen.getByRole('combobox', { name: 'Recipient' }))
  expect(await screen.findByRole('option', { name: /^Corner Shop.*New$/ })).toBeInTheDocument()
})

it('inline create hidden without canCreate', async () => {
  const user = userEvent.setup()
  renderDraft({ initial: { ...initial, accountId: null }, keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: false } })
  await openHeading()
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.keyboard('Pets')
  await waitFor(() => expect(screen.queryByRole('option', { name: /Pets/ })).not.toBeInTheDocument())
  // without the right to create, proposed names are not offered either
  await user.clear(screen.getByRole('combobox', { name: 'Category' }))
  expect(screen.queryByRole('option', { name: /Snacks/ })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Add tag or label' })).not.toBeInTheDocument()
})

it('inline create adds a proposed name with canCreate', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft()
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.keyboard('Pets')
  await user.click(await screen.findByRole('option', { name: 'Add «Pets»' }))
  await user.click(screen.getByRole('combobox', { name: 'Recipient' }))
  await user.keyboard('Vet')
  await user.click(await screen.findByRole('option', { name: 'Add «Vet»' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))

  expect(onSave.mock.calls[0][0]).toMatchObject({ category: { newName: 'Pets' }, payee: { newName: 'Vet' } })
  expectNoWrites()
})

it('draft type switch clears a category of the other type', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft()
  await openHeading()
  await user.click(screen.getByRole('radio', { name: 'Income' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0]).toMatchObject({ type: 'income', category: null, payee: { id: 'p1' } })
})

it('all four creators add pending names without a request, also on income; Cancel saves nothing', async () => {
  const user = userEvent.setup()
  const { onSave, onDone } = renderDraft({ initial: { ...initial, type: 'income', category: null, payee: null, tag: null, labels: [] } })
  await openHeading()
  await user.click(await waitForCreateRight())
  await user.type(await screen.findByLabelText('Name'), 'Roadtrip')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() => expect(screen.getByRole('checkbox', { name: /^Roadtrip/ })).toHaveAttribute('aria-checked', 'true'))
  await user.click(screen.getByRole('button', { name: 'Add tag or label' }))
  await user.click(screen.getByRole('radio', { name: 'Label' }))
  await user.type(await screen.findByLabelText('Name'), 'Freelance')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() => expect(chipOf('Freelance', 'label')).toHaveAttribute('aria-checked', 'true'))
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.keyboard('Gigs')
  await user.click(await screen.findByRole('option', { name: 'Add «Gigs»' }))
  await user.click(screen.getByRole('combobox', { name: 'Sender' }))
  await user.keyboard('Acme')
  await user.click(await screen.findByRole('option', { name: 'Add «Acme»' }))
  expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue('Gigs')
  expect(screen.getByRole('combobox', { name: 'Sender' })).toHaveValue('Acme')

  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onDone).toHaveBeenCalledTimes(1)
  expect(onSave).not.toHaveBeenCalled()
  expectNoWrites()
})

it('a pending tag and label round-trip through Save', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft({ initial: { ...initial, tag: null, labels: [] } })
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('checkbox', { name: /^trip/ }))
  await user.click(screen.getByRole('checkbox', { name: /^work/ }))
  // a typed name that already exists selects the existing one
  await user.click(screen.getByRole('button', { name: 'Add tag or label' }))
  await user.click(screen.getByRole('radio', { name: 'Label' }))
  await user.type(await screen.findByLabelText('Name'), 'HEALTH')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))

  expect(onSave.mock.calls[0][0]).toMatchObject({ tag: { newName: 'trip' }, labels: [{ newName: 'work' }, { id: 'label1' }] })
  expectNoWrites()
})

it.each([
  ['zero', '0'],
  ['a negative result', '5-10'],
])('rejects %s as the amount', async (_name, amount) => {
  const user = userEvent.setup()
  const { onSave } = renderDraft()
  await openHeading()
  const field = screen.getByLabelText('Amount')
  await user.clear(field)
  await user.type(field, amount)
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Enter a valid number')).toBeInTheDocument()
  expect(onSave).not.toHaveBeenCalled()
})

it('an evaluated amount comes back as its positive result', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft()
  await openHeading()
  const field = screen.getByLabelText('Amount')
  await user.clear(field)
  await user.type(field, '10+2.5')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0].amount).toBe('12.5')
})

it('choosing keep returns no account', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft({ keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: true } })
  await openHeading()
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: 'This row’s account' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  // the same owner keeps the picks
  expect(onSave.mock.calls[0][0]).toMatchObject({ accountId: null, category: { id: 'cat-food' }, labels: [{ id: 'label1' }] })
})

it('moving to another owner’s account clears category, payee, tag and labels', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft({}, [sharedAccount('admin')])
  await openHeading()
  // the account picker can tell what the user may write to once the user data is in
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: /^Shared/ }))
  await user.click(await screen.findByRole('combobox', { name: 'Category' }))
  expect(await screen.findByRole('option', { name: 'Rent' })).toBeInTheDocument()
  expect(screen.queryByRole('option', { name: 'Food' })).not.toBeInTheDocument()
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0]).toMatchObject({ accountId: 'a-shared', category: null, payee: null, tag: null, labels: [] })
})

it('opening and cancelling leaves the recovery draft, pending writes and metrics alone', async () => {
  const user = userEvent.setup()
  const stored = JSON.stringify({
    savedAt: Date.now(),
    userId: getSessionUserId(),
    form: {
      id: 'draft-1', isNew: true, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '42', amountRecipient: '',
      categoryId: null, payeeId: null, tagId: null, labelIds: [], description: 'left', date: '2026-07-03 10:00:00',
    },
  })
  localStorage.setItem('econumo.transaction-draft', stored)
  const opsBefore = getOps().length
  const { onDone } = renderDraft()
  await openHeading()
  expect(screen.queryByRole('button', { name: 'Restore' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'previous day' }))
  // picking a day fires a metric in the live dialog
  await user.click(screen.getByRole('button', { name: 'date' }))
  await user.click(screen.getByRole('button', { name: /July 15th, 2026/ }))
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent('2026-07-15')
  await user.type(screen.getByLabelText('Notes'), ' more')
  await user.click(screen.getByRole('button', { name: 'Cancel' }))

  expect(onDone).toHaveBeenCalledTimes(1)
  expect(localStorage.getItem('econumo.transaction-draft')).toBe(stored)
  expect(getOps().length).toBe(opsBefore)
  expect(trackEvent).not.toHaveBeenCalled()
  expectNoWrites()
})

it('Undo edit hands the undo back and closes', async () => {
  const user = userEvent.setup()
  const onUndo = vi.fn()
  const { onSave, onDone } = renderDraft({ onUndo })
  await openHeading()
  await user.click(screen.getByRole('button', { name: 'Undo edit' }))
  expect(onUndo).toHaveBeenCalledTimes(1)
  expect(onDone).toHaveBeenCalledTimes(1)
  expect(onSave).not.toHaveBeenCalled()
})

it('Undo edit is not offered for a row without an edit', async () => {
  renderDraft()
  await openHeading()
  expect(screen.queryByRole('button', { name: 'Undo edit' })).not.toBeInTheDocument()
})

it('a row of 0 saves when its amount is left as it is', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft({ initial: { ...initial, amount: '0' } })
  await openHeading()
  await user.clear(screen.getByLabelText('Notes'))
  await user.type(screen.getByLabelText('Notes'), 'Fee waived')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave).toHaveBeenCalledTimes(1)
  expect(onSave.mock.calls[0][0]).toMatchObject({ amount: '0', description: 'Fee waived' })
  expectNoWrites()
})

it('offers a hidden-folder account only to a search of three characters', async () => {
  const user = userEvent.setup()
  renderDraft({ accounts: fixtureAccounts as AccountDto[] })
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await screen.findByRole('option', { name: /Bank/ })
  // the folder list arrives on its own request
  await waitFor(() => expect(screen.queryByRole('option', { name: /Under the mattress/ })).not.toBeInTheDocument())
  await user.keyboard('und')
  expect(await screen.findByRole('option', { name: /Under the mattress.*Hidden folder/ })).toBeInTheDocument()
  expectNoWrites()
})

it('an archived entry the row names stays shown, and a proposed name equal to one is not new', async () => {
  const user = userEvent.setup()
  renderDraft({
    initial: { ...initial, category: { id: 'cat-archived' } },
    proposed: { categories: [{ name: 'old', income: false }], payees: [], tags: [], labels: [] },
  })
  await openHeading()
  await waitForCreateRight()
  const picker = screen.getByRole('combobox', { name: 'Category' })
  await waitFor(() => expect((picker as HTMLInputElement).value).toBe('Old'))
  await user.click(picker)
  await user.clear(picker)
  expect(await screen.findByRole('option', { name: 'Food' })).toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /old.*New/i })).not.toBeInTheDocument()
})

it('a row of 0 cannot change its type: a type needs an amount above 0', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft({ initial: { ...initial, type: 'income', category: null, amount: '0' } })
  await openHeading()
  await user.click(screen.getByRole('radio', { name: 'Expense' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave).not.toHaveBeenCalled()
  expect(await screen.findByText('Enter a valid number')).toBeInTheDocument()
})

it('a name typed while moved goes back home with the row where the user may create it', async () => {
  const user = userEvent.setup()
  const { onSave } = renderDraft(
    { initial: { ...initial, accountId: null }, keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: true } },
    [sharedAccount('admin')],
  )
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: /^Shared/ }))
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.keyboard('Treats')
  await user.click(await screen.findByRole('option', { name: 'Add «Treats»' }))
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: 'This row’s account' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0]).toMatchObject({ accountId: null, category: { newName: 'Treats' } })
  expectNoWrites()
})

it('a trip to another owner’s account and back before saving changes nothing the user did not touch', async () => {
  const user = userEvent.setup()
  const start: DraftValues = { ...initial, accountId: null }
  const { onSave } = renderDraft({ initial: start, keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: true } }, [sharedAccount('admin')])
  await openHeading()
  await waitForCreateRight()
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: /^Shared/ }))
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: 'This row’s account' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(onSave.mock.calls[0][0]).toEqual(start)
  expectNoWrites()
})

it('after a trip to another owner and back, a pick the user cleared before it or set while away stays as the user left it', async () => {
  const user = userEvent.setup()
  const start: DraftValues = { ...initial, accountId: null }
  const { onSave } = renderDraft(
    { initial: start, keepAccount: { label: 'This row’s account', ownerUserId: 'u1', canCreate: true } },
    [sharedAccount('admin')],
  )
  await openHeading()
  await waitForCreateRight()
  // the label cleared before the trip
  await user.click(chipOf('health', 'label') as HTMLElement)
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: /^Shared/ }))
  // a new category typed while away
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.keyboard('Treats')
  await user.click(await screen.findByRole('option', { name: 'Add «Treats»' }))
  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await user.click(await screen.findByRole('option', { name: 'This row’s account' }))
  await user.click(screen.getByRole('button', { name: 'Save' }))
  // untouched fields come back; the user's own changes stay
  expect(onSave.mock.calls[0][0]).toEqual({ ...start, category: { newName: 'Treats' }, labels: [] })
  expectNoWrites()
})
