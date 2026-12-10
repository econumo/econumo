import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureOwner, fixtureWireBudget } from '@/test/fixtures'
import { coerceBudgetFixture } from '@/test/coerceBudget'
import { BudgetElementType, UNCATEGORIZED_ID } from '@/api/dto/budget'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { BudgetTransactionsDialog, TRANSFERS_TARGET_ID, type BudgetTransactionsTarget } from './BudgetTransactionsDialog'
import { useBudgetPeriodStore } from './budgetStore'
import { formatDateTime } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

const target: BudgetTransactionsTarget = { id: 'cat-food', type: BudgetElementType.CATEGORY, name: 'Food', icon: 'restaurant', currencyId: null }

const wireItems = [
  {
    // same id as fixtureTransactions t1 -> previewable
    id: 't1', author: fixtureOwner, currencyId: 'cur-usd', amount: '9.99', description: 'coffee beans',
    category: { id: 'cat-food', name: 'Food', icon: 'restaurant' }, payee: null, tag: null,
    spentAt: '2026-07-02 09:30:00',
  },
  {
    // a partner's transaction the user cannot see in the plain list -> read-only row
    id: 'tx-foreign', author: fixtureOwner, currencyId: 'cur-usd', amount: '5', description: 'partner spend',
    category: { id: 'cat-food', name: 'Food', icon: 'restaurant' }, payee: { id: 'payee-1', name: 'Corner Shop' }, tag: null,
    spentAt: '2026-07-02 10:00:00',
  },
]

function renderDialog(element: BudgetTransactionsTarget = target) {
  const budget = coerceBudgetFixture(fixtureWireBudget)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <BudgetTransactionsDialog budget={budget} element={element} onClose={() => {}} />
    </QueryClientProvider>,
  )
  return queryClient
}

// a row is editable only once the plain transaction list (synced after the user and accounts) has it
async function plainListLoaded(queryClient: QueryClient) {
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.transactions)?.status).toBe('success'))
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: {}, foldBudgetId: null })
  useUiStore.setState({ transactionModal: null })
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: wireItems } }),
    ),
    // the analytics auth-method probe fired once the user data lands
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
})

it('offline with nothing cached, it says the list is not on this device instead of loading or claiming it is empty', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  const queryClient = renderDialog()
  await waitFor(() => expect(queryClient.getQueryCache().find({ queryKey: queryKeys.budgetTransactions, exact: false })?.state.fetchStatus).toBe('paused'))
  expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
  expect(screen.queryByLabelText('loading')).not.toBeInTheDocument()
  expect(screen.queryByText('List is empty')).not.toBeInTheDocument()
})

it('every row opens the preview; a foreign transaction shows disabled Edit/Delete', async () => {
  const user = userEvent.setup()
  renderDialog()
  const own = await screen.findByTestId('budget-tx-t1')
  expect(own.tagName).toBe('BUTTON')
  expect(own).toHaveTextContent('coffee beans')
  const foreign = screen.getByTestId('budget-tx-tx-foreign')
  expect(foreign.tagName).toBe('BUTTON')
  expect(foreign).toHaveTextContent('partner spendFood · Corner Shop')
  await user.click(foreign)
  const edit = await screen.findByRole('button', { name: 'Edit' })
  expect(edit).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled()
  // synthesized preview still carries the wire details (list row + preview card)
  expect(screen.getAllByText('partner spend').length).toBeGreaterThan(1)
})

it('a row without a note shows its category and payee on one line', async () => {
  server.use(
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true, message: '',
        data: { items: [{
          id: 'tx-plain', author: fixtureOwner, currencyId: 'cur-usd', amount: '7.48', description: '',
          category: { id: 'cat-food', name: 'Food', icon: 'restaurant' }, payee: { id: 'payee-1', name: 'Corner Shop' },
          tag: null, labelIds: [], spentAt: '2026-07-02 10:00:00',
        }] },
      }),
    ),
  )
  renderDialog()
  const row = await screen.findByTestId('budget-tx-tx-plain')
  expect(row).toHaveTextContent('Food · Corner Shop')
})

it('clicking a transaction opens the preview; Edit hands off to the transaction modal', async () => {
  const user = userEvent.setup()
  await plainListLoaded(renderDialog())
  await user.click(await screen.findByTestId('budget-tx-t1'))
  // preview hero shows the category and the editable footer
  const edit = await screen.findByRole('button', { name: 'Edit' })
  await user.click(edit)
  expect(useUiStore.getState().transactionModal?.transaction?.id).toBe('t1')
})

it('delete flows through the confirm dialog', async () => {
  let deletedId: unknown
  server.use(
    http.post('*/api/v1/transaction/delete-transaction', async ({ request }) => {
      deletedId = ((await request.json()) as { id: string }).id
      return HttpResponse.json({ success: true, message: '', data: { item: wireItems[0], accounts: [] } })
    }),
  )
  const user = userEvent.setup()
  await plainListLoaded(renderDialog())
  await user.click(await screen.findByTestId('budget-tx-t1'))
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  // the confirm dialog takes over
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  await vi.waitFor(() => expect(deletedId).toBe('t1'))
})

// The three cases below intercept the actual outgoing request and assert on its
// query string, rather than a mock's call arguments, so a regression in the
// params-construction spread (not just the on-click parent shape) is caught.
function captureTransactionListUrl() {
  let capturedUrl: string | undefined
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-transaction-list', ({ request }) => {
      capturedUrl = request.url
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  return () => capturedUrl
}

it('a category listed under a tag requests both categoryId and tagId', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: 'cat-food',
    type: BudgetElementType.CATEGORY,
    name: 'Food',
    icon: 'restaurant',
    currencyId: null,
    parent: { id: 'tag-groceries', type: BudgetElementType.TAG },
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('categoryId')).toBe('cat-food')
  expect(params.get('tagId')).toBe('tag-groceries')
})

it('a category listed under an envelope requests categoryId only', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: 'cat-food',
    type: BudgetElementType.CATEGORY,
    name: 'Food',
    icon: 'restaurant',
    currencyId: null,
    parent: { id: 'env-fun', type: BudgetElementType.ENVELOPE },
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('categoryId')).toBe('cat-food')
  expect(params.has('tagId')).toBe(false)
})

it('a top-level tag row requests tagId only, not clobbered by a parent spread', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: 'tag-groceries',
    type: BudgetElementType.TAG,
    name: 'Groceries',
    icon: 'local_grocery_store',
    currencyId: null,
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('tagId')).toBe('tag-groceries')
  expect(params.has('categoryId')).toBe(false)
})

it('the top-level Uncategorized target requests uncategorized=1 and no categoryId', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: UNCATEGORIZED_ID, type: BudgetElementType.CATEGORY, name: 'Uncategorized', icon: 'question_mark', currencyId: null })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('uncategorized')).toBe('1')
  expect(params.has('categoryId')).toBe(false)
})

it('a label target requests labelId only -- never combined with categoryId/tagId/envelopeId/uncategorized', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: 'l1', type: 'label', name: 'Kid A', icon: 'label', currencyId: null })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('labelId')).toBe('l1')
  // the backend 400s on any combination with another filter, so a broken query
  // string here would be a production regression, not just a UI nit
  expect(params.has('categoryId')).toBe(false)
  expect(params.has('tagId')).toBe(false)
  expect(params.has('envelopeId')).toBe(false)
  expect(params.has('uncategorized')).toBe(false)
  expect(Array.from(params.keys()).sort()).toEqual(['budgetId', 'labelId', 'periodStart'])
})

it("a label's category child requests labelId and categoryId together", async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: 'cat-groceries',
    type: BudgetElementType.CATEGORY,
    name: 'Groceries',
    icon: 'local_grocery_store',
    currencyId: null,
    parent: { id: 'label-kid-a', type: 'label' },
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('labelId')).toBe('label-kid-a')
  expect(params.get('categoryId')).toBe('cat-groceries')
  // labelId still 400s alongside tagId/envelopeId, so only the category pairs with it
  expect(params.has('tagId')).toBe(false)
  expect(params.has('envelopeId')).toBe(false)
  expect(params.has('uncategorized')).toBe(false)
})

it("a label's uncategorized child requests labelId and uncategorized=1, and no categoryId", async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: UNCATEGORIZED_ID,
    type: BudgetElementType.CATEGORY,
    name: 'Uncategorized',
    icon: 'question_mark',
    currencyId: null,
    parent: { id: 'label-kid-a', type: 'label' },
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('labelId')).toBe('label-kid-a')
  expect(params.get('uncategorized')).toBe('1')
  expect(params.has('categoryId')).toBe(false)
  expect(params.has('tagId')).toBe(false)
})

it("a tag's Uncategorized child requests uncategorized=1 and tagId, and no categoryId", async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({
    id: UNCATEGORIZED_ID,
    type: BudgetElementType.CATEGORY,
    name: 'Uncategorized',
    icon: 'question_mark',
    currencyId: null,
    parent: { id: 'tag-x', type: BudgetElementType.TAG },
  })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('uncategorized')).toBe('1')
  expect(params.get('tagId')).toBe('tag-x')
  expect(params.has('categoryId')).toBe(false)
})

it("a partner's row previews with its labels", async () => {
  // not in the caller's own transaction list, so the preview is SYNTHESIZED
  // from the budget wire — which now carries labelIds
  server.use(
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true, message: '',
        data: { items: [{
          id: 'tx-foreign', author: fixtureOwner, currencyId: 'cur-usd', amount: '5',
          description: 'partner spend', category: null, payee: null, tag: null,
          labelIds: ['label1'], spentAt: '2026-07-02 10:00:00',
        }] },
      }),
    ),
  )
  const user = userEvent.setup()
  renderDialog()
  await user.click(await screen.findByRole('button', { name: /partner spend/ }))
  // 'health' is the fixture label behind label1
  expect(await screen.findByText('health')).toBeInTheDocument()
})

it('a transfers target requests transfers=1 alone, and periodStart overrides the store period', async () => {
  const getUrl = captureTransactionListUrl()
  const budget = coerceBudgetFixture(fixtureWireBudget)
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <BudgetTransactionsDialog
        budget={budget}
        element={{ id: TRANSFERS_TARGET_ID, type: 'transfers', name: 'Transfers', icon: 'sync_alt', currencyId: null }}
        periodStart="2026-06-01"
        onClose={() => {}}
      />
    </QueryClientProvider>,
  )
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('transfers')).toBe('1')
  expect(params.get('periodStart')).toBe('2026-06-01') // not the store's 2026-07-01
  for (const key of ['categoryId', 'tagId', 'envelopeId', 'labelId', 'uncategorized']) {
    expect(params.has(key)).toBe(false)
  }
})

it('transfer rows are signed by direction: out negative, in positive; a foreign transfer previews as a transfer', async () => {
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: {
          items: [
            {
              id: 'tx-out', author: fixtureOwner, currencyId: 'cur-usd', amount: '150', description: 'to savings',
              category: null, payee: null, tag: null, labelIds: [], spentAt: '2026-06-03 09:00:00', direction: 'out',
            },
            {
              id: 'tx-in', author: fixtureOwner, currencyId: 'cur-usd', amount: '50', description: 'from savings',
              category: null, payee: null, tag: null, labelIds: [], spentAt: '2026-06-02 09:00:00', direction: 'in',
            },
          ],
        },
      }),
    ),
  )
  const user = userEvent.setup()
  renderDialog({ id: TRANSFERS_TARGET_ID, type: 'transfers', name: 'Transfers', icon: 'sync_alt', currencyId: null })
  const out = await screen.findByTestId('budget-tx-tx-out')
  const inn = screen.getByTestId('budget-tx-tx-in')
  expect(out).toHaveTextContent('\u2212$150.00')
  expect(inn).toHaveTextContent('50.00')
  expect(inn).not.toHaveTextContent('\u2212$50.00')

  // neither row is in the user's own list -> the read-only preview is a transfer
  // (sender AND recipient cards), not an expense
  await user.click(out)
  await screen.findByRole('button', { name: 'Edit' })
  expect(screen.getByText('Sender')).toBeInTheDocument()
  expect(screen.getByText('Recipient')).toBeInTheDocument()
})

it('a savings target requests accountId alone', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: 'acc-savings', type: BudgetElementType.SAVINGS, name: 'Emergency fund', icon: 'savings', currencyId: 'cur-usd' })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('accountId')).toBe('acc-savings')
  for (const key of ['categoryId', 'tagId', 'envelopeId', 'labelId', 'uncategorized', 'transfers', 'income']) {
    expect(params.has(key)).toBe(false)
  }
})

it('an income category requests income=1 with categoryId', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: 'cat-salary', type: BudgetElementType.INCOME_CATEGORY, name: 'Salary', icon: 'payments', currencyId: null })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('income')).toBe('1')
  expect(params.get('categoryId')).toBe('cat-salary')
  expect(params.has('envelopeId')).toBe(false)
})

it('the income Uncategorized row requests income=1 with uncategorized', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: UNCATEGORIZED_ID, type: BudgetElementType.INCOME_CATEGORY, name: 'Uncategorized', icon: '', currencyId: null })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('income')).toBe('1')
  expect(params.get('uncategorized')).toBe('1')
  expect(params.has('categoryId')).toBe(false)
  expect(params.has('envelopeId')).toBe(false)
})

it('an income envelope requests income=1 with envelopeId only', async () => {
  const getUrl = captureTransactionListUrl()
  renderDialog({ id: 'env-work', type: BudgetElementType.INCOME_ENVELOPE, name: 'Work', icon: 'work', currencyId: null })
  await vi.waitFor(() => expect(getUrl()).toBeDefined())
  const params = new URL(getUrl()!).searchParams
  expect(params.get('income')).toBe('1')
  expect(params.get('envelopeId')).toBe('env-work')
  expect(params.has('categoryId')).toBe(false)
})

it('savings rows are signed by direction, and a foreign row previews as the kind the wire names', async () => {
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: {
          items: [
            {
              id: 'tx-interest', author: fixtureOwner, currencyId: 'cur-usd', amount: '12', description: 'interest',
              category: null, payee: null, tag: null, labelIds: [], spentAt: '2026-07-03 09:00:00', direction: 'in', type: 'income',
            },
            {
              id: 'tx-fee', author: fixtureOwner, currencyId: 'cur-usd', amount: '5', description: 'fee',
              category: null, payee: null, tag: null, labelIds: [], spentAt: '2026-07-02 09:00:00', direction: 'out', type: 'expense',
            },
          ],
        },
      }),
    ),
  )
  const user = userEvent.setup()
  renderDialog({ id: 'acc-savings', type: BudgetElementType.SAVINGS, name: 'Emergency fund', icon: 'savings', currencyId: 'cur-usd' })
  const interest = await screen.findByTestId('budget-tx-tx-interest')
  expect(interest).toHaveTextContent('12.00')
  expect(interest).not.toHaveTextContent('\u2212$12.00')
  expect(screen.getByTestId('budget-tx-tx-fee')).toHaveTextContent('\u2212$5.00')

  // an income, not a transfer: no Sender/Recipient cards
  await user.click(interest)
  await screen.findByRole('button', { name: 'Edit' })
  expect(screen.queryByText('Sender')).not.toBeInTheDocument()
})

it('opening a list fires the analytics event with its kind', async () => {
  vi.mocked(trackEvent).mockClear()
  renderDialog({ id: 'acc-savings', type: BudgetElementType.SAVINGS, name: 'Emergency fund', icon: 'savings', currencyId: 'cur-usd' })
  await vi.waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.BUDGET_TRANSACTIONS_OPEN, { kind: 'savings' }))
  expect(trackEvent).toHaveBeenCalledTimes(1)
})

it('lists a real transaction dated in the future under Coming up, above Posted, not tappable', async () => {
  const future = formatDateTime(new Date(Date.now() + 10 * 24 * 3600 * 1000))
  server.use(
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [{ ...wireItems[0], spentAt: future }, wireItems[1]], upcoming: [] } }),
    ),
  )
  renderDialog()
  const later = await screen.findByTestId('budget-tx-t1')
  expect(later.tagName).not.toBe('BUTTON')
  expect(screen.getByTestId('budget-tx-coming-up')).toHaveTextContent('Coming up')
  expect(screen.getByTestId('budget-tx-coming-up')).toContainElement(later)
  const posted = screen.getByTestId('budget-tx-posted')
  expect(posted).toHaveTextContent('Posted')
  expect(later.compareDocumentPosition(posted) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(posted.compareDocumentPosition(screen.getByTestId('budget-tx-tx-foreign')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('shows no Coming up heading when nothing is dated in the future', async () => {
  renderDialog()
  expect(await screen.findByTestId('budget-tx-t1')).toBeInTheDocument()
  expect(screen.queryByTestId('budget-tx-coming-up')).not.toBeInTheDocument()
  expect(screen.queryByTestId('budget-tx-posted')).not.toBeInTheDocument()
})

it('lists a recurring payment still due under Coming up, display only', async () => {
  server.use(
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true, message: '',
        data: {
          items: [wireItems[0]],
          upcoming: [{
            id: 'r-gym', author: fixtureOwner, currencyId: 'cur-usd', amount: '10', description: 'gym membership',
            category: { id: 'cat-food', name: 'Food', icon: 'restaurant' }, payee: null, tag: null,
            spentAt: '2026-07-08 09:00:00', templateId: 'r-gym', schedule: 'weekly', accountId: 'a1', accountName: 'Cash',
            labelNames: [], isNext: true, isOverdue: false, canEdit: true,
          }],
        },
      }),
    ),
  )
  renderDialog()
  expect(await screen.findByText('coffee beans')).toBeInTheDocument()
  const gym = screen.getByTestId('budget-upcoming-r-gym')
  expect(gym).toHaveTextContent('gym membership')
  expect(gym.tagName).not.toBe('BUTTON')
  expect(screen.getByTestId('budget-tx-coming-up')).toContainElement(gym)
  expect(gym.compareDocumentPosition(screen.getByTestId('budget-tx-t1')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Post' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Skip' })).not.toBeInTheDocument()
})

it('negates an outgoing amount as a decimal: every digit of one past 2^53 is kept', async () => {
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-transaction-list', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: {
          items: [
            {
              id: 'tx-big', author: fixtureOwner, currencyId: 'cur-usd', amount: '9007199254740993', description: 'to savings',
              category: null, payee: null, tag: null, labelIds: [], spentAt: '2026-06-03 09:00:00', direction: 'out',
            },
          ],
        },
      }),
    ),
  )
  renderDialog({ id: TRANSFERS_TARGET_ID, type: 'transfers', name: 'Transfers', icon: 'sync_alt', currencyId: null })
  // a unary minus on a Number reads 9,007,199,254,740,992
  expect((await screen.findByTestId('budget-tx-tx-big')).textContent).toContain('−$9,007,199,254,740,993.00')
})
