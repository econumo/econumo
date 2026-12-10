import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { coerceBudgetFixture } from '@/test/coerceBudget'
import { setStoredRecipe, userClient, userClientWrapper } from '@/test/moneyFormat'
import { fixtureDeRecipe, fixtureElementDebt, fixtureElementDebtNotSetUp, fixtureWireBudget } from '@/test/fixtures'
import type { BudgetCommentDto, BudgetElementDto, PlanElementDto } from '@/api/dto/budget'
import { makeBudgetExchange } from './budgetMath'
import { ElementSheet } from './ElementSheet'
import type { ElementSheetProps } from './ElementSheet'
import { formatPlanMonth } from './planMath'

const usd = { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }
const eur = { id: 'cur-eur', code: 'EUR', name: 'Euro', symbol: '€', fractionDigits: 2 }
const budget = coerceBudgetFixture(fixtureWireBudget)
const food = budget.structure.elements.find((el) => el.id === 'cat-food')!
const living = budget.structure.elements.find((el) => el.id === 'env-1')!
// the one month-label rule: "July" in the current year, "Jul 2026" in any other
const july = formatPlanMonth('2026-07-01', 'en')

const comment = (id: string, text: string, createdAt: string): BudgetCommentDto => ({
  id, elementId: 'cat-food', period: '2026-07-01', comment: text,
  author: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, createdAt, updatedAt: createdAt,
})
const planElement = (over: Partial<PlanElementDto>): PlanElementDto =>
  ({ id: 'x', type: 1, name: 'X', icon: 'tag', currencyId: 'cur-usd', isArchived: 0, folderId: null, position: 0, ownerUserId: null, cells: [], children: [], ...over }) as PlanElementDto

function renderSheet(overrides: Partial<ElementSheetProps> = {}, client = userClient()) {
  const props: ElementSheetProps = {
    target: { kind: 'expense', element: food },
    month: '2026-07-01',
    startDay: 1,
    baseCurrencyId: 'cur-usd',
    currencies: [usd, eur],
    exchange: makeBudgetExchange(budget, [usd, eur]),
    comments: [],
    commentsReadOnly: false,
    canSetAmount: true,
    onClose: vi.fn(),
    onSetAmount: vi.fn(),
    onOpenComments: vi.fn(),
    onShowTransactions: vi.fn(),
    ...overrides,
  }
  render(<ElementSheet {...props} />, { wrapper: userClientWrapper(client) })
  return props
}

beforeEach(() => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('titles the sheet with the item and month and shows Budget, Spent and Available', () => {
  renderSheet()
  expect(screen.getByText(`Food · ${july}`)).toBeInTheDocument()
  expect(screen.getByTestId('sheet-figure-budget')).toHaveTextContent('Budget200.00')
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('Spent45.50')
  expect(screen.getByTestId('sheet-figure-available')).toHaveTextContent('Available354.50')
  expect(screen.queryByTestId('sheet-state')).toBeNull()
  expect(screen.queryByTestId('sheet-rate')).toBeNull()
})

it('explains a month over budget that carry-over still covers', () => {
  const over: BudgetElementDto = { ...food, budgeted: '700', spent: '801.37', budgetSpent: '801.37', available: '-50.68' }
  renderSheet({ target: { kind: 'expense', element: over } })
  expect(screen.getByTestId('sheet-state')).toHaveTextContent('Over by 101.37 — covered by 750.69 left from earlier months')
})

it('adds no sentence for an overspend: the red Available already says it', () => {
  const over: BudgetElementDto = { ...food, budgeted: '100', spent: '150', budgetSpent: '150', available: '-120' }
  renderSheet({ target: { kind: 'expense', element: over } })
  expect(screen.queryByTestId('sheet-state')).toBeNull()
  expect(screen.getByTestId('sheet-figure-available')).toHaveTextContent('\u221220.00')
})

it('centres each figure in its column', () => {
  renderSheet()
  expect(screen.getByTestId('sheet-figure-budget').className).toContain('text-center')
})

it('shows a dash for Spent and no state sentence in a future month', () => {
  const over: BudgetElementDto = { ...food, budgeted: '100', spent: '150', budgetSpent: '150', available: '-120' }
  renderSheet({ target: { kind: 'expense', element: over }, month: '2099-01-01' })
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('Spent—')
  expect(screen.queryByTestId('sheet-state')).toBeNull()
})

it('tags every amount of a foreign-currency item and adds the converted line and rate note', () => {
  const spending: BudgetElementDto = { ...living, spent: '10', budgetSpent: '11.11' }
  renderSheet({ target: { kind: 'expense', element: spending } })
  expect(screen.getByTestId('sheet-figure-budget')).toHaveTextContent('EUR 90.00')
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('EUR 10.00')
  expect(screen.getByTestId('sheet-converted')).toHaveTextContent('≈ USD 11.11')
  expect(screen.getByTestId('sheet-rate')).toHaveTextContent(new RegExp(`^Average rate for ${july}: USD 1 = EUR [\\d.,]+$`))
})

it('writes the converted line and both sides of the rate in the number format, labelled by code', () => {
  const spending: BudgetElementDto = { ...living, spent: '10', budgetSpent: '1234.5' }
  renderSheet(
    { target: { kind: 'expense', element: spending }, exchange: (from, to, amount) => (from === 'cur-usd' && to === 'cur-eur' ? '0.9' : amount) },
    userClient(fixtureDeRecipe),
  )
  // the rate keeps its own digits (0,9, not 0,90): it is no amount of the currency
  expect(screen.getByTestId('sheet-converted').textContent).toBe('≈ 1.234,50\u00a0USD')
  expect(screen.getByTestId('sheet-rate').textContent).toBe(`Average rate for ${july}: 1\u00a0USD = 0,9\u00a0EUR`)
})

it('measures the figures again when the number format changes at the same width', async () => {
  let overflowing = true
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => (overflowing ? 200 : 50))
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => 100)
  const client = userClient()
  renderSheet({}, client)
  const figures = () => screen.getByTestId('sheet-figure-budget').parentElement!
  expect(figures().className).toContain('flex-col')
  overflowing = false
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(figures().className).not.toContain('flex-col'))
  vi.restoreAllMocks()
})

it('takes the rate note from the exchange it is given (a Plan column month)', () => {
  const eurRow = planElement({ id: 'env-eur', type: 0, name: 'Euro Stash', currencyId: 'cur-eur' })
  renderSheet({
    target: { kind: 'plan', cell: { element: eurRow, planned: '100', actual: '35' } },
    month: '2026-05-01',
    exchange: (from, to, amount) => (from === 'cur-usd' && to === 'cur-eur' ? '0.5' : amount),
  })
  expect(screen.getByTestId('sheet-rate')).toHaveTextContent(`Average rate for ${formatPlanMonth('2026-05-01', 'en')}: USD 1 = EUR 0.5`)
})

it('names both currencies of a rate by code: two dollars share a symbol', () => {
  const cad = { id: 'cur-cad', code: 'CAD', name: 'Canadian Dollar', symbol: '$', fractionDigits: 2 }
  const cadRow = planElement({ id: 'env-cad', type: 0, name: 'Canada trip', currencyId: 'cur-cad' })
  renderSheet({
    target: { kind: 'plan', cell: { element: cadRow, planned: '100', actual: '35' } },
    month: '2026-05-01',
    currencies: [usd, eur, cad],
    exchange: (from, to, amount) => (from === 'cur-usd' && to === 'cur-cad' ? '1.37' : amount),
  })
  expect(screen.getByTestId('sheet-rate').textContent).toBe(`Average rate for ${formatPlanMonth('2026-05-01', 'en')}: USD\u00a01 = CAD\u00a01.37`)
  expect(screen.getByTestId('sheet-figure-budget').textContent).toContain('CAD\u00a0100.00')
})

it('previews the two latest comments, oldest first, and links to the thread', async () => {
  const props = renderSheet({
    comments: [
      comment('c3', 'Back to 700 next month', '2026-07-20 09:00:00'),
      comment('c1', 'First', '2026-07-01 09:00:00'),
      comment('c2', 'Second', '2026-07-10 09:00:00'),
    ],
  })
  const shown = screen.getAllByTestId('sheet-comment')
  expect(shown).toHaveLength(2)
  expect(shown[0]).toHaveTextContent('Ada Second')
  expect(shown[1]).toHaveTextContent('Ada Back to 700 next month')
  await userEvent.click(screen.getByRole('button', { name: 'Comments (3)' }))
  expect(props.onOpenComments).toHaveBeenCalled()
})

it('says there are no comments yet, in gray, and offers "Add comment" on a writable thread', () => {
  renderSheet()
  const empty = screen.getByTestId('sheet-no-comments')
  expect(empty).toHaveTextContent('No comments yet.')
  expect(empty.className).toContain('text-muted-foreground')
  expect(screen.getByRole('button', { name: 'Add comment' })).toBeInTheDocument()
})

it('a read-only empty thread says so but offers no link', () => {
  renderSheet({ commentsReadOnly: true })
  expect(screen.getByTestId('sheet-no-comments')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Add comment' })).toBeNull()
})

it('routes Set budget and Transactions', async () => {
  const props = renderSheet()
  await userEvent.click(screen.getByRole('button', { name: 'Set budget' }))
  expect(props.onSetAmount).toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Transactions' }))
  expect(props.onShowTransactions).toHaveBeenCalled()
})

it('has no Set budget when the amount cannot be set here', () => {
  renderSheet({ canSetAmount: false })
  expect(screen.queryByRole('button', { name: 'Set budget' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Transactions' })).toBeInTheDocument()
})

it('shows the uncategorized row as Spent only, with no comments link', () => {
  const uncategorized: BudgetElementDto = { ...food, id: 'uncategorized', name: 'Uncategorized', budgeted: '0', available: '0', spent: '12', budgetSpent: '12' }
  renderSheet({ target: { kind: 'expense', element: uncategorized }, canSetAmount: false })
  expect(screen.queryByTestId('sheet-figure-budget')).toBeNull()
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('12.00')
  expect(screen.queryByRole('button', { name: /comment/i })).toBeNull()
})

it('an income plan cell shows Planned and Received and offers Set plan', () => {
  const salaries = planElement({ id: 'ie1', type: 4, name: 'Salaries' })
  renderSheet({ target: { kind: 'plan', cell: { element: salaries, planned: '2000', actual: '400' } }, onShowTransactions: undefined })
  expect(screen.getByTestId('sheet-figure-planned')).toHaveTextContent('Planned2,000.00')
  expect(screen.getByTestId('sheet-figure-received')).toHaveTextContent('Received400.00')
  expect(screen.getByRole('button', { name: 'Set plan' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Transactions' })).toBeNull()
})

it('an expense plan cell shows Budget and Spent, without Available or a state sentence', () => {
  const pe1 = planElement({ id: 'pe1', type: 0, name: 'Living' })
  renderSheet({ target: { kind: 'plan', cell: { element: pe1, planned: '100', actual: '150' } } })
  expect(screen.getByTestId('sheet-figure-budget')).toHaveTextContent('100.00')
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('150.00')
  expect(screen.queryByTestId('sheet-figure-available')).toBeNull()
  expect(screen.queryByTestId('sheet-state')).toBeNull()
  expect(screen.getByRole('button', { name: 'Set budget' })).toBeInTheDocument()
})

it('a savings row (monthly or plan cell) shows Planned, Saved and the month-end Balance', () => {
  const saving = { id: 'acc-s1', type: 5 as const, name: 'Rainy day', icon: 'savings', currencyId: 'cur-usd', ownerUserId: 'u1', isArchived: 0 as const, position: 0, budgeted: '100', spent: '40', available: '60', closingBalance: '1040' }
  renderSheet({ target: { kind: 'savings', row: saving }, onShowTransactions: undefined })
  expect(screen.getByTestId('sheet-figure-planned')).toHaveTextContent('100.00')
  expect(screen.getByTestId('sheet-figure-saved')).toHaveTextContent('40.00')
  expect(screen.getByTestId('sheet-figure-balance')).toHaveTextContent('Balance1,040.00')
  expect(screen.getByRole('button', { name: 'Set plan' })).toBeInTheDocument()
})

it('a savings plan cell shows its closing balance too', () => {
  const s = planElement({ id: 'acc-s1', type: 5, name: 'Rainy day' })
  renderSheet({ target: { kind: 'plan', cell: { element: s, planned: '100', actual: '40', closingBalance: '1040' } }, onShowTransactions: undefined })
  expect(screen.getByTestId('sheet-figure-saved')).toHaveTextContent('40.00')
  expect(screen.getByTestId('sheet-figure-balance')).toHaveTextContent('1,040.00')
  expect(screen.getByRole('button', { name: 'Set plan' })).toBeInTheDocument()
})

it('renders nothing without a target', () => {
  renderSheet({ target: null })
  expect(screen.queryByTestId('element-sheet')).toBeNull()
})

it('shows the item icon beside the title', () => {
  renderSheet()
  const dialog = screen.getByRole('dialog', { name: `Food · ${july}` })
  expect(within(dialog).getByText('restaurant')).toHaveAttribute('aria-hidden', 'true')
})

it('offers an active Edit button when the item can be edited', async () => {
  const onEdit = vi.fn()
  renderSheet({ onEdit, canEdit: true })
  await userEvent.click(screen.getByRole('button', { name: 'Edit' }))
  expect(onEdit).toHaveBeenCalled()
})

it('keeps the Edit button visible but inactive without the right to edit', () => {
  renderSheet({ onEdit: vi.fn(), canEdit: false })
  expect(screen.getByRole('button', { name: 'Edit' })).toBeDisabled()
})

it('has no Edit button when there is nothing to edit', () => {
  renderSheet()
  expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
})

it('puts the primary action on the right of Transactions', () => {
  renderSheet()
  const buttons = screen.getAllByRole('button').map((b) => b.textContent)
  expect(buttons.indexOf('Transactions')).toBeLessThan(buttons.indexOf('Set budget'))
})

const kidA = { id: 'label-kid-a', name: 'kid-A', icon: 'child_care', isArchived: 0 as const, spent: '50', ownerUserId: 'u1', children: [] }

it('a label shows Spent only, with Transactions and Edit but no comments or Set budget', async () => {
  const props = renderSheet({ target: { kind: 'label', label: kidA }, canSetAmount: false, onEdit: vi.fn(), canEdit: true })
  expect(screen.getByText(`kid-A · ${july}`)).toBeInTheDocument()
  expect(screen.getAllByTestId(/^sheet-figure-/)).toHaveLength(1)
  expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('Spent50.00')
  // a label is not a budget cell, so it has no comment thread
  expect(screen.queryByTestId('sheet-no-comments')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add comment' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Set budget' })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Transactions' }))
  expect(props.onShowTransactions).toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Edit' }))
  expect(props.onEdit).toHaveBeenCalled()
})

it('keeps an empty Budget figure empty with money still due', () => {
  const unplanned: BudgetElementDto = { ...food, budgeted: '0', spent: '300', budgetSpent: '300', available: '-300', upcoming: '250' }
  renderSheet({ target: { kind: 'expense', element: unplanned } })
  const figure = screen.getByTestId('sheet-figure-budget')
  expect(within(figure).getByText('0.00')).not.toHaveClass('italic')
  expect(figure).not.toHaveTextContent('550')
})

it('shows a Budget figure below what the month needs in red', () => {
  const short: BudgetElementDto = { ...food, budgeted: '500', spent: '300', budgetSpent: '300', available: '200', upcoming: '250' }
  renderSheet({ target: { kind: 'expense', element: short } })
  expect(within(screen.getByTestId('sheet-figure-budget')).getByText('500.00')).toHaveClass('text-expense')
})

it('an income plan cell with no plan keeps its Planned figure empty', () => {
  const salaries = planElement({ id: 'ie1', type: 4, name: 'Salaries' })
  renderSheet({ target: { kind: 'plan', cell: { element: salaries, planned: '0', actual: '0', upcoming: '1500' } }, onShowTransactions: undefined })
  expect(screen.getByTestId('sheet-figure-planned')).not.toHaveTextContent('1,500')
})

describe('the Debt section', () => {
  it('a category carrying a debt keeps its own figures and adds the debt, with Details', async () => {
    const onDebtDetails = vi.fn()
    const element = { ...food, debt: fixtureElementDebt({ payoffDate: '2027-08-05', overpaymentLeft: '1500' }) }
    renderSheet({ target: { kind: 'expense', element }, onDebtDetails, canPlanDebt: true })
    expect(screen.getByTestId('sheet-figure-budget')).toHaveTextContent('Budget200.00')
    expect(screen.getByTestId('sheet-figure-spent')).toHaveTextContent('Spent45.50')
    const debt = screen.getByTestId('sheet-debt')
    expect(debt).toHaveTextContent('24 payments leftPaid off by Aug 2027')
    // only the summary line: no month-end balance, no extra-payment effect
    expect(debt).not.toHaveTextContent('23,000.00')
    expect(within(debt).queryByTestId('debt-extra-effect')).toBeNull()
    await userEvent.click(within(debt).getByRole('button', { name: 'Debt details' }))
    expect(onDebtDetails).toHaveBeenCalledWith('debt-1', 'overview')
  })

  it('a Plan cell shows the debt in force in its own month', () => {
    const food = planElement({ id: 'cat-food', name: 'Food' })
    renderSheet({
      target: { kind: 'plan', cell: { element: food, planned: '', actual: '0', debt: fixtureElementDebt({ paymentsLeft: 3 }) } },
      onDebtDetails: vi.fn(),
    })
    expect(screen.getByTestId('sheet-debt')).toHaveTextContent('3 payments left')
  })

  it('no debt, no section', () => {
    renderSheet({ onDebtDetails: vi.fn() })
    expect(screen.queryByTestId('sheet-debt')).toBeNull()
  })

  it('a debt not set up offers whoever plans Finish setup, on Settings', async () => {
    const onDebtDetails = vi.fn()
    renderSheet({ target: { kind: 'expense', element: { ...food, debt: fixtureElementDebtNotSetUp() } }, onDebtDetails, canPlanDebt: true })
    const debt = screen.getByTestId('sheet-debt')
    expect(debt).not.toHaveTextContent('payments left')
    await userEvent.click(within(debt).getByRole('button', { name: 'Finish setup' }))
    expect(onDebtDetails).toHaveBeenCalledWith('debt-1', 'settings')
  })

  it('a guest gets Details on a debt not set up, not Finish setup', () => {
    renderSheet({ target: { kind: 'expense', element: { ...food, debt: fixtureElementDebtNotSetUp() } }, onDebtDetails: vi.fn(), canPlanDebt: false })
    const debt = screen.getByTestId('sheet-debt')
    expect(within(debt).queryByRole('button', { name: 'Finish setup' })).toBeNull()
    expect(within(debt).getByRole('button', { name: 'Debt details' })).toBeInTheDocument()
  })

  it('the plan hint follows the scheduled amount', () => {
    const element = { ...food, budgeted: '500', spent: '0', upcoming: '900', debt: fixtureElementDebt({ scheduledTotal: '400' }) }
    renderSheet({ target: { kind: 'expense', element }, month: '2999-01-01' })
    expect(within(screen.getByTestId('sheet-figure-budget')).getByText('500.00')).not.toHaveClass('text-expense')
  })
})
