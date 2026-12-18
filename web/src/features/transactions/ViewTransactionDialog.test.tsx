import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { addChange } from '@/features/pendingWrites/queue'
import type { CreateTransactionDto } from '@/api/dto/transaction'
import { coreHandlers, fixtureOwner } from '@/test/fixtures'
import type { ViewTransaction } from './useAccountTransactions'
import { ViewTransactionDialog } from './ViewTransactionDialog'

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

const fixtureTransaction = {
  id: 't1',
  type: 'expense',
  accountId: 'a1',
  accountRecipientId: null,
  amount: '50.5',
  amountRecipient: '50.5',
  categoryId: 'cat1',
  description: 'test transaction',
  payeeId: null,
  tagId: null,
  date: '2026-07-15 10:00:00',
  account: { id: 'a1', name: 'Checking', icon: 'account', currency: { code: 'USD', fraction: 2 }, ownerUserId: 'u1', folder: null, folderName: '', sharedAccess: [], isArchived: 0 },
  accountRecipient: undefined,
  category: { id: 'cat1', name: 'Food', icon: 'fastfood', ownerUserId: 'u1', type: 'expense', isArchived: 0, position: 0, description: '' },
  payee: undefined,
  tag: undefined,
  author: undefined,
  recurring: undefined,
  isInFuture: false,
} as unknown as ViewTransaction

const categorylessAccount = { id: 'a1', owner: fixtureOwner, folderId: null, name: 'Cash', position: 0, currency: { id: 'usd', code: 'USD', symbol: '$', fractionDigits: 2 }, balance: '0', type: 1, icon: 'wallet', sharedAccess: [] } as unknown as ViewTransaction['account']

const categorylessTx = {
  id: 't1',
  author: fixtureOwner,
  type: 'expense',
  accountId: 'a1',
  accountRecipientId: null,
  amount: '9.99',
  amountRecipient: null,
  categoryId: null,
  description: '',
  payeeId: null,
  tagId: null,
  date: '2026-07-01 10:00:00',
  account: categorylessAccount,
  isInFuture: false,
} as unknown as ViewTransaction

type ViewOverrides = {
  transaction?: ViewTransaction
  onMakeRecurring?: () => void
  canChange?: boolean
  recurringSchedule?: 'monthly' | 'weekly'
  onOpenRecurring?: () => void
}

function renderView(overrides: ViewOverrides = {}) {
  server.use(...coreHandlers())
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const onClose = vi.fn()
  const onEdit = vi.fn()
  const onDelete = vi.fn()
  const onMakeRecurring = overrides.onMakeRecurring
  const tree = (props: ViewOverrides) => (
    <QueryClientProvider client={queryClient}>
      <ViewTransactionDialog
        transaction={props.transaction ?? fixtureTransaction}
        onClose={onClose}
        onEdit={onEdit}
        onDelete={onDelete}
        onMakeRecurring={props.onMakeRecurring}
        recurringSchedule={props.recurringSchedule}
        onOpenRecurring={props.onOpenRecurring}
        canChange={props.canChange ?? true}
        isShared={false}
      />
    </QueryClientProvider>
  )
  let current = overrides
  const result = render(tree(current))
  const rerenderWith = (next: ViewOverrides) => {
    current = { ...current, ...next }
    result.rerender(tree(current))
  }
  return { ...result, rerenderWith, onClose, onEdit, onDelete, onMakeRecurring }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  mockMatchMedia()
})

it('renders Make recurring button when onMakeRecurring is provided', async () => {
  renderView({ onMakeRecurring: vi.fn() })
  expect(await screen.findByRole('button', { name: /Make recurring/i })).toBeInTheDocument()
})

it('fires onMakeRecurring callback when button is clicked', async () => {
  const onMakeRecurring = vi.fn()
  renderView({ onMakeRecurring })
  await userEvent.setup().click(await screen.findByRole('button', { name: /Make recurring/i }))
  expect(onMakeRecurring).toHaveBeenCalled()
})

it('does not render Make recurring button when onMakeRecurring is not provided', async () => {
  renderView({ onMakeRecurring: undefined })
  expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Make recurring/i })).toBeNull()
})

it('disables Make recurring button when canChange is false', async () => {
  const onMakeRecurring = vi.fn()
  renderView({ onMakeRecurring, canChange: false })
  const button = await screen.findByRole('button', { name: /Make recurring/i })
  expect(button).toBeDisabled()
})

it('hides Make recurring for a transaction posted from a recurring template', async () => {
  // a posted instance already has a schedule behind it, so offering the action
  // again would invite duplicate templates
  renderView({
    onMakeRecurring: vi.fn(),
    transaction: { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction,
  })
  expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Make recurring/i })).toBeNull()
})

it('shows Make recurring for a hand-entered transaction (recurringId null)', async () => {
  renderView({
    onMakeRecurring: vi.fn(),
    transaction: { ...fixtureTransaction, recurringId: null } as ViewTransaction,
  })
  expect(await screen.findByRole('button', { name: /Make recurring/i })).toBeInTheDocument()
})

it('shows the schedule row for a posted transaction and opens the template on click', async () => {
  const onOpenRecurring = vi.fn()
  renderView({
    transaction: { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction,
    recurringSchedule: 'monthly',
    onOpenRecurring,
  })
  const row = await screen.findByRole('button', { name: /Recurring transaction/i })
  expect(row).toHaveTextContent('Monthly')
  await userEvent.setup().click(row)
  expect(onOpenRecurring).toHaveBeenCalled()
})

it('marks a posted transaction with a non-interactive recurring indicator', async () => {
  renderView({
    transaction: { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction,
    recurringSchedule: 'monthly',
    onOpenRecurring: vi.fn(),
  })
  // present as a labelled graphic...
  const indicators = await screen.findAllByLabelText('Recurring transaction')
  expect(indicators.length).toBeGreaterThan(0)
  // ...but never as a pressable control, unlike the hand-entered case
  expect(screen.queryByRole('button', { name: /Make recurring/i })).toBeNull()
  const heroIndicator = indicators.find((el) => el.closest('button') === null)
  expect(heroIndicator).toBeDefined()
})

it('shows the hero indicator even when the template is gone', async () => {
  // the transaction still came from a schedule, so the glyph stays; only the
  // clickable schedule row (which needs a resolvable template) disappears
  renderView({
    transaction: { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction,
    recurringSchedule: undefined,
    onOpenRecurring: undefined,
  })
  const indicators = await screen.findAllByLabelText('Recurring transaction')
  expect(indicators.some((el) => el.closest('button') === null)).toBe(true)
})

it('shows no recurring indicator on a hand-entered transaction', async () => {
  renderView({ transaction: { ...fixtureTransaction, recurringId: null } as ViewTransaction })
  expect(screen.queryByLabelText('Recurring transaction')).toBeNull()
})

it('shows no schedule row when the template could not be resolved', async () => {
  // deleted template, or one on an account the caller cannot see: the row would
  // be a dead end, so it is omitted entirely
  renderView({
    transaction: { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction,
    recurringSchedule: undefined,
    onOpenRecurring: undefined,
  })
  expect(await screen.findByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Recurring transaction/i })).toBeNull()
})

it('a categoryless non-transfer transaction shows Uncategorized as the hero name', async () => {
  renderView({ transaction: categorylessTx })
  expect(await screen.findByText('Uncategorized')).toBeInTheDocument()
})

it('shows labels under one Tag & labels card, with the stored icon', async () => {
  renderView({ transaction: { ...fixtureTransaction, labelIds: ['label1'] } as ViewTransaction })
  expect(await screen.findByText('health')).toBeInTheDocument()
  expect(screen.getByText('Tag & labels')).toBeInTheDocument()
  // neither kind gets its own heading any more
  expect(screen.queryByText('Label')).toBeNull()
  // the fixture's icon differs from DEFAULT_ICON.label on purpose, so this goes red
  // if the card ever renders the kind default instead of the row's stored icon
  expect(screen.getByText('sell')).toBeInTheDocument()
})

it('puts a tag and labels on the same line', async () => {
  renderView({
    // the dialog reads the resolved tag object, not tagId
    transaction: {
      ...fixtureTransaction,
      tagId: 'tag1',
      tag: { id: 'tag1', name: 'vacation', icon: 'tag' },
      labelIds: ['label1'],
    } as unknown as ViewTransaction,
  })
  await screen.findByText('Tag & labels')
  // one shared heading, both kinds under it, and no per-kind headings left.
  // labels resolve from an async query, so await that one.
  expect(screen.getByText('vacation')).toBeInTheDocument()
  expect(await screen.findByText('health')).toBeInTheDocument()
  expect(screen.queryByText('Tag')).toBeNull()
  expect(screen.queryByText('Label')).toBeNull()
})

it('renders no labels card when the transaction has no labels', async () => {
  renderView({ transaction: { ...fixtureTransaction, labelIds: [] } as ViewTransaction })
  await screen.findByRole('button', { name: 'Edit' })
  expect(screen.queryByText('health')).toBeNull()
  expect(screen.queryByText('Label')).toBeNull()
})

it('lists the import provenance for an imported transaction', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  server.use(http.get('*/api/v1/import/get-transaction-import-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [{
      id: 'l1', sourceId: 's1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'Apple Card',
      externalTransactionId: 'evt-1', externalPayee: 'Blue Bottle', externalAmount: '12.5', externalCurrency: 'USD',
      externalPostedAt: '2026-08-20 10:42:03', status: 'imported', importedAt: '2026-08-20 10:42:05',
    }] } })))
  renderView({ transaction: { ...fixtureTransaction, isImported: 1 } as ViewTransaction })
  expect(await screen.findByText('Imported from')).toBeInTheDocument()
  expect(screen.getByText(/Apple Card/)).toBeInTheDocument()
  expect(screen.getByText(/Blue Bottle/)).toBeInTheDocument()
})

it('fetches no provenance for a hand-entered transaction', () => {
  renderView({ transaction: { ...fixtureTransaction, isImported: 0 } as ViewTransaction })
  expect(screen.queryByText('Imported from')).toBeNull()
})

const aiPayee = { id: 'p1', name: 'Blue Bottle', ownerUserId: 'u1', isArchived: 0, position: 0 }

it('puts the AI sparkle in front of the category and the payee when the AI set them', () => {
  renderView({ transaction: { ...fixtureTransaction, payeeId: 'p1', payee: aiPayee, isAiAssigned: 1 } as unknown as ViewTransaction })
  const marks = screen.getAllByRole('img', { name: 'Set by AI' })
  expect(marks).toHaveLength(2)
  const [categoryMark, payeeMark] = marks
  expect(categoryMark.closest('span[title="Set by AI"]')!.nextElementSibling).toHaveTextContent('Food')
  expect(payeeMark.closest('span[title="Set by AI"]')!.nextElementSibling).toHaveTextContent('Blue Bottle')
  // the mark is an icon, not a line of its own
  expect(screen.queryByText('Set by AI')).toBeNull()
})

it('marks only the category when the AI set no payee', () => {
  renderView({ transaction: { ...fixtureTransaction, isAiAssigned: 1 } as ViewTransaction })
  const marks = screen.getAllByRole('img', { name: 'Set by AI' })
  expect(marks).toHaveLength(1)
  expect(marks[0].closest('span[title="Set by AI"]')!.nextElementSibling).toHaveTextContent('Food')
})

it('shows no AI sparkle when the AI did not set the transaction', () => {
  renderView({ transaction: { ...fixtureTransaction, payeeId: 'p1', payee: aiPayee, isAiAssigned: 0 } as unknown as ViewTransaction })
  expect(screen.queryByRole('img', { name: 'Set by AI' })).toBeNull()
  expect(screen.getByText('Blue Bottle')).toBeInTheDocument()
})

describe('waiting change', () => {
  const payload: CreateTransactionDto = {
    id: 't1', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '50.5', amountRecipient: null,
    categoryId: 'cat1', description: 'test transaction', payeeId: null, tagId: null, labelIds: [], date: '2026-07-15 10:00:00',
  }
  const queue = async (extra: { status?: 'failed'; error?: string } = {}) => {
    await loadPendingWrites('u1')
    await mutate((ops) => addChange(ops, { kind: 'tx-update', txId: 't1', payload }, { key: 'k1', seq: 1 }, false))
    if (extra.status) {
      await mutate((ops) => ops.map((o) => ({ ...o, ...extra })))
    }
  }

  it('shows Not saved on the preview of a waiting row', async () => {
    await queue()
    renderView({ onMakeRecurring: vi.fn() })
    expect(await screen.findByText('Not saved')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Make recurring' })).toBeNull()
  })

  it('shows the server reason on a failed one', async () => {
    await queue({ status: 'failed', error: 'Account is archived' })
    renderView()
    expect(await screen.findByText('Account is archived')).toBeInTheDocument()
    expect(screen.queryByText('Not saved')).toBeNull()
  })

  it('shows neither on a server row', async () => {
    await loadPendingWrites('u1')
    renderView({ onMakeRecurring: vi.fn() })
    await screen.findByRole('button', { name: 'Edit' })
    expect(screen.queryByText('Not saved')).toBeNull()
    expect(screen.getByRole('button', { name: 'Make recurring' })).toBeInTheDocument()
  })
})

describe('hero amount fit', () => {
  // jsdom has no layout: only the amount is modelled. The row is the 288 px body
  // of a 320 px sheet; beside it the button takes 104 px (44 + spacer 44 + two
  // 8 px gaps) and the template glyph 64 px (24 + 24 + 16). Stacked, the amount
  // has the whole row.
  let wide = 0
  let mid = 0
  let small = 0
  const originals = {
    clientWidth: Object.getOwnPropertyDescriptor(Element.prototype, 'clientWidth')!,
    scrollWidth: Object.getOwnPropertyDescriptor(Element.prototype, 'scrollWidth')!,
  }

  function amountBox(el: Element) {
    const row = el.closest('[data-testid="tx-hero-amount-row"]')
    const fit = row?.getAttribute('data-fit')
    if (!row || fit == null) throw new Error('the amount is not inside a fit row')
    let available = 288
    if (Number(fit) < 2) {
      if (row.querySelector('button[aria-label="Make recurring"]')) available -= 104
      else if (row.querySelector('[aria-label="Recurring transaction"]')) available -= 64
    }
    const intrinsic = el.classList.contains('text-2xl') ? wide : el.classList.contains('text-xl') ? mid : small
    return { available, intrinsic }
  }

  beforeEach(() => {
    wide = 0
    mid = 0
    small = 0
    Object.defineProperty(Element.prototype, 'clientWidth', {
      configurable: true,
      get: function (this: Element) {
        if (this.getAttribute('data-testid') !== 'tx-hero-amount') return originals.clientWidth.get!.call(this)
        return amountBox(this).available
      },
    })
    Object.defineProperty(Element.prototype, 'scrollWidth', {
      configurable: true,
      get: function (this: Element) {
        if (this.getAttribute('data-testid') !== 'tx-hero-amount') return originals.scrollWidth.get!.call(this)
        const { available, intrinsic } = amountBox(this)
        return Math.max(available, intrinsic)
      },
    })
  })

  afterEach(() => {
    Object.defineProperty(Element.prototype, 'clientWidth', originals.clientWidth)
    Object.defineProperty(Element.prototype, 'scrollWidth', originals.scrollWidth)
  })

  const posted = { ...fixtureTransaction, recurringId: 'r1' } as ViewTransaction
  const row = () => screen.getByTestId('tx-hero-amount-row')
  const amount = () => screen.getByTestId('tx-hero-amount')
  const spacers = () => screen.queryAllByTestId('tx-hero-spacer')

  it('keeps the row at text-2xl while the amount fits', async () => {
    wide = 150
    renderView({ onMakeRecurring: vi.fn() })
    const button = await screen.findByRole('button', { name: 'Make recurring' })
    expect(row()).toHaveAttribute('data-fit', '0')
    expect(row()).toHaveClass('w-full', 'justify-center', 'gap-2')
    expect(row()).not.toHaveClass('flex-col')
    expect(amount()).toHaveClass('text-2xl', 'min-w-0', 'max-w-full', 'whitespace-nowrap')
    expect(spacers()).toHaveLength(1)
    expect(amount().compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('steps the font down before stacking', async () => {
    wide = 250
    mid = 170
    renderView({ onMakeRecurring: vi.fn() })
    await screen.findByRole('button', { name: 'Make recurring' })
    expect(row()).toHaveAttribute('data-fit', '1')
    expect(amount()).toHaveClass('text-xl', 'whitespace-nowrap')
    expect(spacers()).toHaveLength(1)
    expect(row()).not.toHaveClass('flex-col')
  })

  it('stacks Make recurring under an amount that does not fit in the row', async () => {
    wide = 250
    mid = 220
    const onMakeRecurring = vi.fn()
    renderView({ onMakeRecurring })
    const button = await screen.findByRole('button', { name: 'Make recurring' })
    expect(row()).toHaveAttribute('data-fit', '2')
    expect(spacers()).toHaveLength(0)
    expect(row()).toHaveClass('flex-col', 'gap-1', 'items-center')
    expect(row()).not.toHaveClass('gap-2')
    expect(amount()).toHaveClass('text-xl', 'whitespace-nowrap')
    await userEvent.setup().click(button)
    expect(onMakeRecurring).toHaveBeenCalled()
  })

  it('keeps a disabled Make recurring when stacked', async () => {
    wide = 250
    mid = 220
    renderView({ onMakeRecurring: vi.fn(), canChange: false })
    const button = await screen.findByRole('button', { name: 'Make recurring' })
    expect(row()).toHaveAttribute('data-fit', '2')
    expect(button).toBeDisabled()
  })

  it('keeps the template glyph in the row where the button would stack', async () => {
    wide = 250
    mid = 210
    renderView({ transaction: posted })
    await screen.findByRole('button', { name: 'Edit' })
    expect(row()).toHaveAttribute('data-fit', '1')
    expect(spacers()).toHaveLength(1)
  })

  it('stacks the template glyph when it does not fit beside it', async () => {
    wide = 260
    mid = 240
    renderView({ transaction: posted })
    await screen.findByRole('button', { name: 'Edit' })
    expect(row()).toHaveAttribute('data-fit', '2')
    expect(spacers()).toHaveLength(0)
    const glyph = row().querySelector('[aria-label="Recurring transaction"]')
    expect(glyph).not.toBeNull()
    expect(glyph!.closest('button')).toBeNull()
  })

  it('ends at the break-anywhere level when the stacked amount is still too wide', async () => {
    wide = 400
    mid = 400
    renderView({ onMakeRecurring: vi.fn() })
    await screen.findByRole('button', { name: 'Make recurring' })
    expect(row()).toHaveAttribute('data-fit', '3')
    expect(amount()).toHaveClass('text-lg', 'max-w-full', 'whitespace-normal', '[overflow-wrap:anywhere]')
    expect(amount()).not.toHaveClass('whitespace-nowrap')
  })

  it('restarts the fit when Make recurring appears or goes', async () => {
    wide = 300
    mid = 220
    const { rerenderWith } = renderView()
    await screen.findByRole('button', { name: 'Edit' })
    expect(row()).toHaveAttribute('data-fit', '1')
    act(() => rerenderWith({ onMakeRecurring: vi.fn() }))
    expect(screen.getByRole('button', { name: 'Make recurring' })).toBeInTheDocument()
    expect(row()).toHaveAttribute('data-fit', '2')
    act(() => rerenderWith({ onMakeRecurring: undefined }))
    expect(screen.queryByRole('button', { name: 'Make recurring' })).toBeNull()
    expect(row()).toHaveAttribute('data-fit', '1')
  })

  it('steps a figure without a control down to the last size without a spacer', async () => {
    wide = 400
    mid = 400
    renderView()
    await screen.findByRole('button', { name: 'Edit' })
    expect(row()).toHaveAttribute('data-fit', '3')
    expect(spacers()).toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'Make recurring' })).toBeNull()
  })
})
