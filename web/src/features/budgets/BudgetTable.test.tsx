import type { ReactNode } from 'react'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { server } from '@/test/msw'
import { coreHandlers, fixtureWireBudget } from '@/test/fixtures'
import { coerceBudgetFixture } from '@/test/coerceBudget'
import type { BudgetElementDto } from '@/api/dto/budget'
import { BudgetTable } from './BudgetTable'
import type { ElementRowExtras } from './BudgetTable'
import type { FolderBucket } from './budgetMath'
import { bucketElements, makeBudgetExchange } from './budgetMath'
import { useBudgetPeriodStore } from './budgetStore'
import { addChange } from '@/features/pendingWrites/queue'
import { loadPendingWrites, mutate, resetPendingWritesForTests } from '@/features/pendingWrites/store'
import type { BudgetDto } from '@/api/dto/budget'
import { UNCATEGORIZED_ID } from '@/api/dto/budget'

const usd = { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }
const eur = { id: 'cur-eur', code: 'EUR', name: 'Euro', symbol: '€', fractionDigits: 2 }

type TableExtras = ElementRowExtras & {
  dataPeriod?: string
  future?: boolean
  collapsedElementId?: string | null
  showEmptyNoFolder?: boolean
  sectionWrapper?: (bucket: FolderBucket, sectionKey: string, node: ReactNode) => ReactNode
  renderFolderActions?: (bucket: FolderBucket, index: number, total: number) => ReactNode
}

function renderTable(mutate?: (budget: BudgetDto) => void, extras: TableExtras = {}) {
  const budget = coerceBudgetFixture(fixtureWireBudget)
  mutate?.(budget)
  const buckets = bucketElements(budget, makeBudgetExchange(budget, [usd, eur]))
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BudgetTable budget={budget} buckets={buckets} dataPeriod="2026-07-01" {...extras} />
    </QueryClientProvider>,
  )
  return budget
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: {}, foldBudgetId: null, planFolds: {}, budgetFolds: {}, planUnfoldedElements: {} })
})

it('marks a waiting limit by the month the figures belong to, not the month selected', async () => {
  resetPendingWritesForTests()
  await loadPendingWrites('u1')
  await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: coerceBudgetFixture(fixtureWireBudget).meta.id, elementId: 'cat-food', period: '2026-07-01', amount: '9' }, { key: 'k', seq: 1 }))
  // the selected month is not cached yet, so July's figures stay on screen
  useBudgetPeriodStore.setState({ selectedDate: '2026-08-01' })
  renderTable(undefined, { dataPeriod: '2026-07-01' })
  expect(await screen.findAllByRole('img', { name: 'Not saved' })).toHaveLength(1)
  resetPendingWritesForTests()
})

it('renders column headers, folder, default and archived sections with aligned stat cells', async () => {
  renderTable()
  const headers = screen.getByTestId('column-headers')
  expect(headers).toHaveTextContent('Budget')
  expect(headers).toHaveTextContent('Spent')
  expect(headers).toHaveTextContent('Available')
  const essentials = await screen.findByTestId('budget-folder-Essentials')
  expect(within(essentials).getByText('Food')).toBeInTheDocument()
  await waitFor(() => expect(within(essentials).getByTestId('stat-line')).toHaveTextContent('200.00'))
  expect(within(essentials).getByTestId('stat-line')).toHaveTextContent('45.50')
  expect(within(essentials).getByTestId('stat-line')).not.toHaveTextContent('\u221245.50')
  expect(within(essentials).getByTestId('stat-line')).toHaveTextContent('354.50')
  const noFolder = screen.getByTestId('budget-folder-No folder')
  expect(within(noFolder).getByText('Living')).toBeInTheDocument()
  // the only archived element is all-zero, so the whole Archived section hides
  expect(screen.queryByTestId('budget-folder-Archived')).not.toBeInTheDocument()
})

it('archived elements with a nonzero number stay listed; all-zero ones hide', async () => {
  renderTable((budget) => {
    budget.structure.elements.push({ ...budget.structure.elements[2], id: 'tag-carry', name: 'aaa-carry', available: '7' })
  })
  const archive = await screen.findByTestId('budget-folder-Archived')
  expect(within(archive).getByText('aaa-carry')).toBeInTheDocument()
  expect(within(archive).queryByText('zzz-archived')).not.toBeInTheDocument()
})

it('an empty No folder hides outside edit mode', async () => {
  renderTable((budget) => {
    budget.structure.elements[1].folderId = 'bf1'
  })
  await screen.findByTestId('budget-folder-Essentials')
  expect(screen.queryByTestId('budget-folder-No folder')).not.toBeInTheDocument()
})

it('edit mode keeps the empty No folder as a drop target', async () => {
  renderTable(
    (budget) => {
      budget.structure.elements[1].folderId = 'bf1'
    },
    { renderFolderActions: () => null } as never,
  )
  await screen.findByTestId('budget-folder-Essentials')
  expect(screen.getByTestId('budget-folder-No folder')).toBeInTheDocument()
})

it('shows spent as-is and available+budgeted as a green pill while money is left', async () => {
  renderTable()
  const food = await screen.findByTestId('element-cat-food')
  // exact match: the wire value is positive and must NOT be rendered negated
  await waitFor(() => expect(within(food).getByTestId('cell-spent')).toHaveTextContent(/^45\.50$/))
  expect(within(food).getByTestId('cell-available')).toHaveTextContent(/^354\.50$/)
  expect(within(food).getByTestId('available-pill').className).toMatch(/rounded-full.*text-income/)
  expect(within(food).getByTestId('cell-spent').firstElementChild!.className).not.toContain('text-expense')
  // the currency is named once at the top of the page, never per row
  expect(food).not.toHaveTextContent('$')
})

it('a folder shows its sums as plain figures, lined up with the pills in the rows', async () => {
  renderTable()
  const folder = await screen.findByTestId('budget-folder-Essentials')
  expect(within(folder).getByTestId('stat-line').querySelectorAll('.rounded-full')).toHaveLength(0)
})

it('a row with nothing budgeted, spent or left reads "—" under Available, muted; one with something left keeps the figure', async () => {
  renderTable((budget) => {
    const food = budget.structure.elements.find((el) => el.id === 'cat-food')!
    Object.assign(food, { budgeted: '0', spent: '0', available: '0', budgetSpent: '0' })
  })
  const food = await screen.findByTestId('element-cat-food')
  await waitFor(() => expect(within(food).getByTestId('cell-available')).toHaveTextContent(/^—$/))
  expect(within(within(food).getByTestId('cell-available')).getByText('—')).toHaveClass('text-muted-foreground/50')
  // the planned amount stays a figure: it is the cell you edit
  expect(within(food).getByTestId('cell-budgeted')).toHaveTextContent('0.00')
})

it('nothing budgeted or spent but money left from earlier months keeps Available as a figure', async () => {
  renderTable((budget) => {
    const food = budget.structure.elements.find((el) => el.id === 'cat-food')!
    Object.assign(food, { budgeted: '0', spent: '0', available: '30', budgetSpent: '0' })
  })
  const food = await screen.findByTestId('element-cat-food')
  await waitFor(() => expect(within(food).getByTestId('cell-available')).toHaveTextContent(/^30\.00$/))
})

it('an overspent row turns Spent red and Available a red pill, and nothing else', async () => {
  renderTable((budget) => {
    const food = budget.structure.elements.find((el) => el.id === 'cat-food')!
    // 400 spent against 200 with nothing left from earlier months: Available -200
    food.spent = '400'
    food.budgeted = '200'
    food.available = '-400'
  })
  const food = await screen.findByTestId('element-cat-food')
  await waitFor(() => expect(within(food).getByTestId('cell-available')).toHaveTextContent('\u2212200.00'))
  expect(within(food).getByTestId('available-pill').className).toMatch(/rounded-full.*text-expense/)
  expect(within(food).getByTestId('cell-spent').firstElementChild!.className).toContain('text-expense')
  expect(within(screen.getByTestId('element-env-1')).getByTestId('available-pill').className).toContain('text-income')
})

it('rounds float noise in cells to the currency precision', async () => {
  renderTable((budget) => {
    const food = budget.structure.elements[0]
    food.spent = '45.4999999934'
    food.budgetSpent = '45.4999999934'
  })
  const food = await screen.findByTestId('element-cat-food')
  await waitFor(() => expect(within(food).getByTestId('cell-spent')).toHaveTextContent('45.50'))
  expect(within(food).getByTestId('cell-spent')).not.toHaveTextContent('45.4999')
})

it('fold toggle expands children and persists in the store', async () => {
  const user = userEvent.setup()
  renderTable()
  const living = await screen.findByTestId('element-env-1')
  expect(screen.queryByTestId('child-cat-rent')).not.toBeInTheDocument()
  await user.click(within(living).getByText('Living'))
  expect(await screen.findByTestId('child-cat-rent')).toBeInTheDocument()
  expect(useBudgetPeriodStore.getState().unfoldedElements['env-1']).toBe(true)
  // the Plan grid keeps its own fold state
  expect(useBudgetPeriodStore.getState().planUnfoldedElements['env-1']).toBeUndefined()
})

it('ignores lines unfolded in the Plan grid', async () => {
  useBudgetPeriodStore.setState({ planUnfoldedElements: { 'env-1': true }, planFolds: { bf1: true } })
  renderTable()
  await screen.findByTestId('element-env-1')
  expect(screen.queryByTestId('child-cat-rent')).not.toBeInTheDocument()
  expect(within(screen.getByTestId('budget-folder-Essentials')).getByTestId('element-cat-food')).toBeInTheDocument()
})

it('hideContents renders sections header-only (folder drag in progress)', async () => {
  renderTable(undefined, { hideContents: true } as never)
  const essentials = await screen.findByTestId('budget-folder-Essentials')
  expect(within(essentials).queryByText('Food')).not.toBeInTheDocument()
  expect(within(essentials).getByText('Essentials')).toBeInTheDocument()
})

it('the element being dragged renders collapsed; other unfolded envelopes stay open as drop targets', async () => {
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: { 'env-1': true }, foldBudgetId: null })
  renderTable(undefined, { collapsedElementId: 'env-1' })
  await screen.findByTestId('element-env-1')
  expect(screen.queryByTestId('child-cat-rent')).not.toBeInTheDocument()
})

it('an unfolded envelope keeps its categories open while another row is dragged, wrapped as a drop target', async () => {
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: { 'env-1': true }, foldBudgetId: null })
  const wrapChild = vi.fn((_child, _parent, node) => node)
  renderTable(undefined, {
    collapsedElementId: 'cat-food',
    wrapChild,
    wrapChildren: (parent, node) => <div data-testid={`drop-${parent.id}`}>{node}</div>,
  })
  const drop = await screen.findByTestId('drop-env-1')
  expect(within(drop).getByTestId('child-cat-rent')).toBeInTheDocument()
  expect(wrapChild).toHaveBeenCalledWith(expect.objectContaining({ id: 'cat-rent' }), expect.objectContaining({ id: 'env-1' }), expect.anything())
})

it('an empty No folder shows only while a drag is in progress, as a drop target', async () => {
  const intoFolder = (budget: BudgetDto) => {
    budget.structure.elements = budget.structure.elements.map((el) => (el.isArchived === 0 ? { ...el, folderId: 'bf1' } : el))
  }
  renderTable(intoFolder)
  await screen.findByTestId('budget-folder-Essentials')
  expect(screen.queryByTestId('budget-folder-No folder')).toBeNull()
  cleanup()
  renderTable(intoFolder, { showEmptyNoFolder: true })
  expect(await screen.findByTestId('budget-folder-No folder')).toHaveTextContent('This folder is empty')
})

it('an empty envelope still unfolds, to a note that says how to fill it', async () => {
  const user = userEvent.setup()
  renderTable((budget) => {
    budget.structure.elements = budget.structure.elements.map((el) => (el.id === 'env-1' ? { ...el, children: [] } : el))
  })
  const envelope = await screen.findByTestId('element-env-1')
  await user.click(within(envelope).getByRole('button', { expanded: false }))
  expect(within(envelope).getByText('This envelope is empty. Drag a category here, or choose categories with Edit.')).toBeInTheDocument()
})

it('clicking the name of a childless element does nothing', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(undefined, { onSpentClick })
  const food = await screen.findByTestId('element-cat-food')
  await user.click(within(food).getByText('Food'))
  expect(onSpentClick).not.toHaveBeenCalled()
  expect(useBudgetPeriodStore.getState().unfoldedElements['cat-food']).toBeUndefined()
})

it('clicking the spent amount reports the element as a transactions target', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(undefined, { onSpentClick })
  const food = await screen.findByTestId('element-cat-food')
  await user.click(within(food).getByRole('button', { name: 'transactions Food' }))
  expect(onSpentClick).toHaveBeenCalledWith({ id: 'cat-food', type: 1, name: 'Food', icon: 'restaurant', currencyId: null })
})

it('future month spent is real only', async () => {
  renderTable(
    (b) => {
      Object.assign(b.structure.elements.find((e) => e.id === 'cat-food')!, { spent: '0', upcoming: '650', budgetUpcoming: '650' })
    },
    { onSpentClick: vi.fn(), future: true },
  )
  const food = await screen.findByTestId('element-cat-food')
  expect(within(food).getByTestId('cell-spent')).not.toHaveTextContent('650')
  expect(within(food).getByTestId('cell-spent')).toHaveTextContent('—')
})

it('clicking a child spent amount reports the child category with the parent currency', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(undefined, { onSpentClick })
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByText('Living'))
  await user.click(await screen.findByRole('button', { name: 'transactions Rent' }))
  expect(onSpentClick).toHaveBeenCalledWith({
    id: 'cat-rent', type: 1, name: 'Rent', icon: 'house', currencyId: 'cur-eur',
    parent: { id: 'env-1', type: 0 },
  })
})

it('clicking a tag child spent amount reports the parent tag', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable((budget) => {
    budget.structure.elements.push({
      id: 'tag-travel', type: 2, name: 'Travel', icon: 'flight', currencyId: null, isArchived: 0,
      folderId: null, position: 3, budgeted: '0', available: '-30', spent: '30', budgetSpent: '30',
      ownerUserId: 'u1',
      children: [{ id: 'cat-hotel', type: 1, name: 'Hotel', icon: 'hotel', isArchived: 0, spent: '30', budgetSpent: '30', ownerUserId: 'u1' }],
    })
  }, { onSpentClick })
  const travel = await screen.findByTestId('element-tag-travel')
  await user.click(within(travel).getByText('Travel'))
  await user.click(await screen.findByRole('button', { name: 'transactions Hotel' }))
  // Without the parent the dialog sends categoryId alone, and the backend
  // returns the untagged complement of what this row displays.
  expect(onSpentClick).toHaveBeenCalledWith({
    id: 'cat-hotel', type: 1, name: 'Hotel', icon: 'hotel', currencyId: null,
    parent: { id: 'tag-travel', type: 2 },
  })
})

it('children show spent and the owner badge only in a multi-user budget', async () => {
  const user = userEvent.setup()
  renderTable((budget) => {
    budget.meta.access.push({ user: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, role: 'user', isAccepted: 1 })
    budget.structure.elements[1].children[0].spent = '12.5'
    budget.structure.elements[1].children[0].ownerUserId = 'u2'
  })
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByText('Living'))
  const child = await screen.findByTestId('child-cat-rent')
  await waitFor(() => expect(within(child).getByTestId('child-spent')).toHaveTextContent(/^12\.50$/))
  // the owner name is rendered (revealed on row hover via CSS)
  expect(within(child).getByText('Partner')).toBeInTheDocument()
})

it('children hide the owner badge in a single-user budget', async () => {
  const user = userEvent.setup()
  renderTable()
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByText('Living'))
  const child = await screen.findByTestId('child-cat-rent')
  expect(within(child).queryByText('Ada')).not.toBeInTheDocument()
})

it('onBudgetCellDetails turns the budgeted amount into the item-sheet button, Archive rows included', async () => {
  const onDetails = vi.fn()
  renderTable((b) => {
    const old = b.structure.elements.find((el) => el.id === 'tag-old')!
    Object.assign(old, { budgeted: '50', available: '50' })
  }, { onBudgetCellDetails: onDetails, renderBudgetCell: () => 'editor', onBudgetCellComments: vi.fn() })
  await userEvent.click(within(screen.getByTestId('element-cat-food')).getByRole('button', { name: 'details Food' }))
  expect(onDetails).toHaveBeenCalledWith(expect.objectContaining({ id: 'cat-food' }))
  await userEvent.click(within(screen.getByTestId('element-tag-old')).getByRole('button', { name: 'details zzz-archived' }))
  expect(onDetails).toHaveBeenCalledWith(expect.objectContaining({ id: 'tag-old' }))
  expect(screen.queryByText('editor')).toBeNull()
})

it('the available pill is never a button', async () => {
  renderTable(undefined, { onBudgetCellDetails: vi.fn(), onBudgetCellComments: vi.fn() })
  const food = await screen.findByTestId('element-cat-food')
  expect(within(food).getByTestId('cell-available').closest('button')).toBeNull()
})

it('edit mode reserves the actions column on headers, children, archive rows and totals', async () => {
  const user = userEvent.setup()
  // seed a nonzero archived element so the Archived section is visible (all-zero archive hides)
  renderTable(
    (budget) => {
      budget.structure.elements.push({ ...budget.structure.elements[2], id: 'tag-carry', name: 'aaa-carry', available: '7' })
    },
    {
      renderActions: (element) => <button type="button" aria-label={`element actions ${element.name}`} className="size-8" />,
    },
  )
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByText('Living'))
  const child = await screen.findByTestId('child-cat-rent')
  expect(within(child).getByTestId('actions-spacer')).toBeInTheDocument()
  expect(within(screen.getByTestId('column-headers')).getByTestId('actions-spacer')).toBeInTheDocument()
  expect(within(screen.getByTestId('budget-totals')).getByTestId('actions-spacer')).toBeInTheDocument()
  // archive rows carry no per-element actions menu — they pad the slot instead
  const archive = screen.getByTestId('budget-folder-Archived')
  expect(within(archive).getAllByTestId('actions-spacer').length).toBeGreaterThan(0)
})

it('without renderActions no actions-column spacers render', async () => {
  const user = userEvent.setup()
  renderTable()
  const living = await screen.findByTestId('element-env-1')
  await user.click(within(living).getByText('Living'))
  await screen.findByTestId('child-cat-rent')
  expect(screen.queryAllByTestId('actions-spacer')).toHaveLength(0)
})

it('totals row sums all buckets in the budget currency', async () => {
  renderTable()
  const totals = await screen.findByTestId('budget-totals')
  expect(totals).toHaveTextContent('Total')
  await waitFor(() => expect(totals).toHaveTextContent('300.00'))
  expect(totals).toHaveTextContent('45.50')
  expect(totals).not.toHaveTextContent('\u221245.50')
  expect(totals).toHaveTextContent('554.50')
  // what earlier months left leads the total budget: 200 (Food) + 90 EUR (Living) = 300.00
  await waitFor(() => expect(within(totals).getByTestId('totals-carry')).toHaveTextContent('300.00 +'))
  expect(within(totals).getByTestId('totals-carry')).toHaveAttribute('title', 'Left from earlier months')
})

it('totals row shows no carry-over when earlier months left nothing', async () => {
  renderTable((b) => {
    Object.assign(b.structure.elements.find((el) => el.id === 'cat-food')!, { available: '-45.5' })
    Object.assign(b.structure.elements.find((el) => el.id === 'env-1')!, { available: '0' })
  })
  const totals = await screen.findByTestId('budget-totals')
  expect(within(totals).queryByTestId('totals-carry')).toBeNull()
})

it('phone totals unfold into labeled budget/spent/available lines', async () => {
  renderTable()
  const totals = await screen.findByTestId('budget-totals-mobile')
  expect(totals).toHaveTextContent('Total')
  await waitFor(() => expect(totals).toHaveTextContent('300.00'))
  expect(totals).toHaveTextContent('Budget')
  expect(totals).toHaveTextContent('Spent')
  expect(totals).toHaveTextContent('Available')
  expect(totals).toHaveTextContent('45.50')
  expect(totals).toHaveTextContent('554.50')
})

function pushUncategorized(budget: BudgetDto) {
  budget.structure.elements.push({
    id: UNCATEGORIZED_ID,
    type: 1,
    // deliberately mismatched with the translation, to prove the row
    // ignores the wire's raw name
    name: 'zzz-wire-name-should-not-render',
    icon: 'question_mark',
    currencyId: null,
    isArchived: 0,
    folderId: null,
    position: 999,
    budgeted: '0',
    available: '-30',
    spent: '30',
    budgetSpent: '30',
    ownerUserId: null,
    children: [],
  })
}

it('the Uncategorized row is read-only, mirroring an archive row', async () => {
  renderTable(pushUncategorized, {
    renderBudgetCell: () => <span data-testid="editor-marker">edit</span>,
    renderActions: (element) => <button type="button" aria-label={`element actions ${element.name}`} />,
    onBudgetCellDetails: vi.fn(),
  })
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  expect(within(row).queryByTestId('editor-marker')).not.toBeInTheDocument()
  expect(within(row).queryByRole('button', { name: /^element actions /i })).not.toBeInTheDocument()
  expect(within(row).queryByRole('button', { name: /^details /i })).not.toBeInTheDocument()
})

it('the Uncategorized row spent amount is still clickable', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(pushUncategorized, { onSpentClick })
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  await user.click(within(row).getByRole('button', { name: /^transactions /i }))
  expect(onSpentClick).toHaveBeenCalledWith({ id: UNCATEGORIZED_ID, type: 1, name: 'Uncategorized', icon: 'question_mark', currencyId: null })
})

it('the Uncategorized row displays the translated name, not the wire literal', async () => {
  renderTable(pushUncategorized)
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  expect(within(row).getByText('Uncategorized')).toBeInTheDocument()
  expect(within(row).queryByText('zzz-wire-name-should-not-render')).not.toBeInTheDocument()
})

it('a no-folder row alongside Uncategorized still gets its budget cell and actions', async () => {
  renderTable(pushUncategorized, {
    renderBudgetCell: () => <span data-testid="editor-marker">edit</span>,
    renderActions: (element) => <button type="button" aria-label={`element actions ${element.name}`} />,
  })
  const living = await screen.findByTestId('element-env-1')
  expect(within(living).getByTestId('editor-marker')).toBeInTheDocument()
  expect(within(living).getByRole('button', { name: 'element actions Living' })).toBeInTheDocument()
})

it('Uncategorized lives in its own section, not the no-folder one', async () => {
  renderTable(pushUncategorized)
  const section = await screen.findByTestId('budget-folder-Uncategorized')
  expect(within(section).getByTestId(`element-${UNCATEGORIZED_ID}`)).toBeInTheDocument()
  // the no-folder section keeps its own rows and does NOT hold Uncategorized
  const noFolder = screen.getByTestId('budget-folder-No folder')
  expect(within(noFolder).queryByTestId(`element-${UNCATEGORIZED_ID}`)).not.toBeInTheDocument()
  expect(within(noFolder).getByTestId('element-env-1')).toBeInTheDocument()
})

it('Uncategorized carries no icon: its label alone names the one fixed row', async () => {
  renderTable(pushUncategorized)
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  expect(row.querySelector('.material-icon')).toBeNull()
  // a normal row keeps its icon
  expect(screen.getByTestId('element-env-1').querySelector('.material-icon')).not.toBeNull()
})

it('Uncategorized renders as ONE level: a bare row, with no section header above it', async () => {
  renderTable(pushUncategorized)
  const section = await screen.findByTestId('budget-folder-Uncategorized')
  // no header/stat-line wrapper — the row itself is the whole section
  expect(within(section).queryByTestId('stat-line')).not.toBeInTheDocument()
  expect(section.querySelector('header')).toBeNull()
  // and the label appears exactly once, on the row
  expect(within(section).getAllByText('Uncategorized')).toHaveLength(1)
})

it('Uncategorized shows a dash for budget and available, and keeps its spent amount', async () => {
  renderTable(pushUncategorized)
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  expect(within(row).getByTestId('cell-budgeted')).toHaveTextContent('—')
  expect(within(row).getByTestId('cell-available')).toHaveTextContent('—')
  // the dash replaces the value, so no stray zero/negative amount survives
  expect(within(row).getByTestId('cell-available')).not.toHaveTextContent('30')
  expect(within(row).getByTestId('cell-spent')).toHaveTextContent('30')
})

const kidA = {
  id: 'label-kid-a',
  name: 'kid-A',
  icon: 'label',
  isArchived: 0 as const,
  spent: '50.00',
  ownerUserId: 'u1',
  children: [
    { id: 'cat-groceries', type: 1 as const, name: 'Groceries', icon: 'local_grocery_store', isArchived: 0 as const, spent: '30.00', budgetSpent: '30.00', ownerUserId: 'u1' },
    { id: UNCATEGORIZED_ID, type: 1 as const, name: 'wire-name-ignored', icon: 'question_mark', isArchived: 0 as const, spent: '20.00', budgetSpent: '20.00', ownerUserId: 'u1' },
  ],
}

function withLabels(budget: BudgetDto) {
  budget.structure.labels = [kidA]
}

async function openFolder(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByTestId('budget-labels-heading'))
}

it('renders the labels folder collapsed by default, hiding the tags', async () => {
  renderTable(withLabels)
  const section = await screen.findByTestId('budget-labels-section')
  expect(within(section).getByTestId('budget-labels-heading')).toBeInTheDocument()
  expect(screen.queryByText('kid-A')).not.toBeInTheDocument()
})

it('expanding the folder reveals the tags, tags still collapsed', async () => {
  const user = userEvent.setup()
  renderTable(withLabels)
  await openFolder(user)
  const section = await screen.findByTestId('budget-labels-section')
  expect(within(section).getByText('kid-A')).toBeInTheDocument()
  await waitFor(() => expect(within(section).getByTestId('budget-label-label-kid-a')).toHaveTextContent('50.00'))
  expect(screen.queryByText('Groceries')).not.toBeInTheDocument()
})

it('explains labels behind an info button, without toggling the fold', async () => {
  const user = userEvent.setup()
  renderTable(withLabels)
  const info = await screen.findByRole('button', { name: 'About' })
  // the description is on demand, not a standing caveat above the numbers
  expect(screen.queryByTestId('budget-labels-info-note')).not.toBeInTheDocument()
  await user.click(info)
  expect(await screen.findByTestId('budget-labels-info-note')).toBeInTheDocument()
  // the info button sits outside the collapsible trigger, so the fold stays shut
  expect(screen.queryByText('kid-A')).not.toBeInTheDocument()
})

it("expanding a tag reveals that tag's category breakdown", async () => {
  const user = userEvent.setup()
  renderTable(withLabels)
  await openFolder(user)
  await user.click(screen.getByText('kid-A'))
  expect(await screen.findByTestId('label-child-cat-groceries')).toBeInTheDocument()
  expect(screen.getByText('Groceries')).toBeInTheDocument()
  // the uncategorized bucket renders under its translated name, like elsewhere
  expect(within(screen.getByTestId(`label-child-${UNCATEGORIZED_ID}`)).getByText('Uncategorized')).toBeInTheDocument()
  expect(screen.queryByText('wire-name-ignored')).not.toBeInTheDocument()
})

it('both fold levels persist in the budget period store', async () => {
  const user = userEvent.setup()
  renderTable(withLabels)
  await openFolder(user)
  await user.click(screen.getByText('kid-A'))
  const unfolded = useBudgetPeriodStore.getState().unfoldedElements
  expect(unfolded['__reporting_tags__']).toBe(true)
  expect(unfolded['label-kid-a']).toBe(true)
})

it('a label with no children renders but is not expandable', async () => {
  const user = userEvent.setup()
  renderTable((budget) => {
    budget.structure.labels = [{ ...kidA, children: [] }]
  })
  await openFolder(user)
  const row = await screen.findByTestId('budget-label-label-kid-a')
  expect(within(row).getByText('kid-A')).toBeInTheDocument()
  // the only button on the row is the spend drill-down, never a fold toggle
  expect(within(row).queryByRole('button', { name: /collapse|expand/i })).not.toBeInTheDocument()
})

it('the labels folder is never part of the edit-structure surface', async () => {
  const user = userEvent.setup()
  const sectionWrapper = vi.fn((_bucket, _key, node) => node)
  renderTable(withLabels, {
    sectionWrapper,
    renderFolderActions: () => <button type="button" aria-label="folder actions" />,
    renderActions: (element: BudgetElementDto) => <button type="button" aria-label={`element actions ${element.name}`} />,
    renderRowWrapper: (element: BudgetElementDto, _bucket: FolderBucket, row: ReactNode) => (
      <div key={element.id} data-testid={`wrapped-${element.id}`}>
        {row}
      </div>
    ),
  })
  await openFolder(user)
  const section = await screen.findByTestId('budget-labels-section')
  // an ephemeral folder: not renameable/movable/deletable, never a drop target
  expect(sectionWrapper.mock.calls.map((c) => c[1])).not.toContain('__reporting_tags__')
  expect(within(section).queryByRole('button', { name: 'folder actions' })).not.toBeInTheDocument()
  expect(within(section).queryByRole('button', { name: /^element actions /i })).not.toBeInTheDocument()
  expect(screen.queryByTestId('wrapped-label-kid-a')).not.toBeInTheDocument()
})

it('keeps the labels folder line in a month with no labelled spending and says so when unfolded', async () => {
  const user = userEvent.setup()
  renderTable((budget) => {
    budget.structure.labels = []
  })
  const section = await screen.findByTestId('budget-labels-section')
  expect(within(section).getByTestId('budget-labels-heading')).toBeInTheDocument()
  expect(screen.queryByTestId('budget-labels-empty')).not.toBeInTheDocument()
  await user.click(within(section).getByRole('button', { name: 'Labels' }))
  expect(within(section).getByTestId('budget-labels-empty')).toBeInTheDocument()
})

it('the labels block sits after Uncategorized and Archive, last before Total', async () => {
  renderTable((budget) => {
    pushUncategorized(budget)
    // a nonzero archived element, so Archive is visible
    budget.structure.elements.push({ ...budget.structure.elements[2], id: 'tag-carry', name: 'aaa-carry', available: '7' })
    withLabels(budget)
  })
  const uncategorized = await screen.findByTestId('budget-folder-Uncategorized')
  const archive = await screen.findByTestId('budget-folder-Archived')
  const labels = await screen.findByTestId('budget-labels-section')
  const totals = screen.getByTestId('budget-totals')
  const isBefore = (a: Element, b: Element) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING)
  expect(isBefore(uncategorized, archive)).toBe(true)
  expect(isBefore(archive, labels)).toBe(true)
  expect(isBefore(labels, totals)).toBe(true)
})

it('the labels block still shows when Uncategorized and Archive are both empty', async () => {
  renderTable(withLabels)
  expect(screen.queryByTestId('budget-folder-Uncategorized')).not.toBeInTheDocument()
  expect(screen.queryByTestId('budget-folder-Archived')).not.toBeInTheDocument()
  expect(await screen.findByTestId('budget-labels-section')).toBeInTheDocument()
})

it('clicking a label spend reports it as a transactions target with the label discriminant', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(withLabels, { onSpentClick })
  await openFolder(user)
  const section = await screen.findByTestId('budget-labels-section')
  await user.click(within(section).getByRole('button', { name: 'transactions kid-A' }))
  expect(onSpentClick).toHaveBeenCalledWith({ id: 'label-kid-a', type: 'label', name: 'kid-A', icon: 'label', currencyId: null })
})

it('clicking a category child under a tag reports tag and category together', async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(withLabels, { onSpentClick })
  await openFolder(user)
  await user.click(screen.getByText('kid-A'))
  await user.click(await screen.findByRole('button', { name: 'transactions Groceries' }))
  // without the parent the dialog would send categoryId alone, which is the
  // whole category rather than its slice under this label
  expect(onSpentClick).toHaveBeenCalledWith({
    id: 'cat-groceries', type: 1, name: 'Groceries', icon: 'local_grocery_store', currencyId: null,
    parent: { id: 'label-kid-a', type: 'label' },
  })
})

it("clicking a tag's uncategorized child reports the label parent too", async () => {
  const user = userEvent.setup()
  const onSpentClick = vi.fn()
  renderTable(withLabels, { onSpentClick })
  await openFolder(user)
  await user.click(screen.getByText('kid-A'))
  await user.click(await screen.findByRole('button', { name: 'transactions Uncategorized' }))
  expect(onSpentClick).toHaveBeenCalledWith(
    expect.objectContaining({ id: UNCATEGORIZED_ID, parent: { id: 'label-kid-a', type: 'label' } }),
  )
})

it('the Uncategorized section is never a drag container and its row has no handle', async () => {
  const sectionWrapper = vi.fn((_bucket, _key, node) => node)
  renderTable(pushUncategorized, {
    renderRowWrapper: (element, _bucket, row) => (
      <div key={element.id} data-testid={`wrapped-${element.id}`}>
        {row}
      </div>
    ),
    sectionWrapper,
  })
  await screen.findByTestId('budget-folder-Uncategorized')
  // the row is rendered plain — renderRowWrapper (the drag handle in edit mode)
  // never wraps it, while a normal row still gets wrapped
  expect(screen.queryByTestId(`wrapped-${UNCATEGORIZED_ID}`)).not.toBeInTheDocument()
  expect(screen.getByTestId('wrapped-env-1')).toBeInTheDocument()
  expect(sectionWrapper.mock.calls.map((c) => c[1])).not.toContain('__uncategorized__')
})

it('explains the uncategorized bucket behind its own info button', async () => {
  const user = userEvent.setup()
  renderTable(pushUncategorized)
  const row = await screen.findByTestId(`element-${UNCATEGORIZED_ID}`)
  expect(screen.queryByTestId('budget-uncategorized-info-note')).not.toBeInTheDocument()
  await user.click(within(row).getByRole('button', { name: 'About' }))
  expect(await screen.findByTestId('budget-uncategorized-info-note')).toBeInTheDocument()
})

it('shows what earlier months left, read-only, before the budgeted amount', async () => {
  // Food: wire available 154.50 + spent 45.50 = 200.00 left from earlier months
  renderTable(undefined, { renderBudgetCell: () => 'editor' })
  const food = await screen.findByTestId('element-cat-food')
  const carry = within(food).getByTestId('cell-carry')
  // amounts reformat once the currency list has loaded
  await waitFor(() => expect(carry).toHaveTextContent('200.00 +'))
  expect(carry).toHaveAttribute('title', 'Left from earlier months')
  expect(carry.closest('button')).toBeNull()
  // the carry leads the amount inside the budgeted cell, right next to the editor
  const cell = within(food).getByTestId('cell-budgeted')
  expect(cell.firstElementChild).toBe(carry)
  expect(carry.nextElementSibling).toHaveTextContent('editor')
})

it('a carry-over next to no plan has no +: there is no plan to add it to', async () => {
  renderTable((b) => {
    Object.assign(b.structure.elements.find((el) => el.id === 'cat-food')!, { budgeted: '' })
  })
  const carry = within(await screen.findByTestId('element-cat-food')).getByTestId('cell-carry')
  await waitFor(() => expect(carry).toHaveTextContent(/^200\.00$/))
})

it('shows no carry-over when earlier months left nothing, and a negative one in red', async () => {
  renderTable((b) => {
    Object.assign(b.structure.elements.find((el) => el.id === 'cat-food')!, { available: '-45.5' })
    Object.assign(b.structure.elements.find((el) => el.id === 'env-1')!, { available: '-30' })
  })
  expect(within(await screen.findByTestId('element-cat-food')).queryByTestId('cell-carry')).toBeNull()
  const debt = within(screen.getByTestId('element-env-1')).getByTestId('cell-carry')
  await waitFor(() => expect(debt).toHaveTextContent('\u221230.00 +'))
  expect(debt.className).toContain('text-expense')
})

it('a click anywhere on a folder line folds it, but the line\'s own controls keep their click', async () => {
  const user = userEvent.setup()
  const onAction = vi.fn()
  renderTable(undefined, {
    renderFolderActions: () => (
      <button type="button" aria-label="folder actions" onClick={onAction}>
        ⋮
      </button>
    ),
  })
  const essentials = await screen.findByTestId('budget-folder-Essentials')
  // the folder's own control: acts, does not fold
  await user.click(within(essentials).getByRole('button', { name: 'folder actions' }))
  expect(onAction).toHaveBeenCalledTimes(1)
  expect(useBudgetPeriodStore.getState().budgetFolds.bf1).toBeUndefined()
  // the sums, away from the name: folds
  await user.click(within(essentials).getByTestId('stat-line').firstElementChild as HTMLElement)
  expect(useBudgetPeriodStore.getState().budgetFolds.bf1).toBe(true)
  expect(useBudgetPeriodStore.getState().planFolds.bf1).toBeUndefined()
  expect(within(screen.getByTestId('budget-folder-Essentials')).queryByTestId('element-cat-food')).toBeNull()
})

it('same-name tags show under one line with their sums, each tag with its owner', async () => {
  const user = userEvent.setup()
  renderTable((budget) => {
    budget.meta.access.push({ user: { id: 'u2', avatar: 'pets:sky', name: 'Partner' }, role: 'admin', isAccepted: 1 })
    const tag = { type: 2 as const, icon: 'tag', currencyId: null, isArchived: 0 as const, folderId: null, children: [] }
    budget.structure.elements.push(
      { ...tag, id: 'tag-a', name: 'Travel', position: 3, budgeted: '100', available: '-20', spent: '30', budgetSpent: '30', ownerUserId: 'u1' },
      { ...tag, id: 'tag-b', name: 'travel ', position: 4, budgeted: '50', available: '-10', spent: '15', budgetSpent: '15', ownerUserId: 'u2' },
    )
  })
  const group = await screen.findByTestId('tag-group-taggroup::travel')
  expect(within(group).getByText('Travel')).toBeInTheDocument()
  expect(within(group).getByText('2 tags')).toBeInTheDocument()
  // what earlier months left, (−20 + 30) + (−10 + 15), leads the budget in
  await waitFor(() => expect(within(group).getByTestId('tag-group-budgeted')).toHaveTextContent('15.00 +150.00'))
  expect(within(group).getByTestId('tag-group-spent')).toHaveTextContent('45.00')
  // available = what is left this month: (−20 + 100) + (−10 + 50)
  expect(within(group).getByTestId('tag-group-available')).toHaveTextContent('120.00')
  // folded until opened: the tags themselves are not listed yet
  expect(screen.queryByTestId('element-tag-a')).not.toBeInTheDocument()
  await user.click(within(group).getByRole('button', { name: /Travel/ }))
  expect(within(screen.getByTestId('element-tag-a')).getByText('Ada')).toBeInTheDocument()
  expect(within(screen.getByTestId('element-tag-b')).getByText('Partner')).toBeInTheDocument()
})

describe('upcoming recurring as a plan hint', () => {
  const budgetedFigure = (row: HTMLElement) => within(within(row).getByTestId('cell-budgeted')).getByTestId('plan-figure')

  it('a cell with no plan stays empty with money due', async () => {
    renderTable(
      (budget) => {
        Object.assign(budget.structure.elements.find((el) => el.id === 'cat-food')!, { budgeted: '0', spent: '0', available: '0', budgetSpent: '0', upcoming: '650' })
      },
      { future: true },
    )
    const row = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(budgetedFigure(row)).toHaveTextContent(/^0\.00$/))
    expect(row.querySelector('.italic')).toBeNull()
    expect(row).not.toHaveTextContent('650')
  })

  it('plan below upcoming is red', async () => {
    renderTable(
      (budget) => {
        Object.assign(budget.structure.elements.find((el) => el.id === 'cat-food')!, { budgeted: '500', spent: '0', budgetSpent: '0', upcoming: '650' })
      },
      { future: true },
    )
    const row = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(budgetedFigure(row)).toHaveTextContent(/^500\.00$/))
    const figure = budgetedFigure(row)
    expect(figure).toHaveClass('text-expense')
    expect(figure).not.toHaveClass('italic')
  })

  it('money due reaches no total', async () => {
    renderTable(
      (budget) => {
        for (const el of budget.structure.elements) {
          Object.assign(el, { budgeted: '0', spent: '0', available: '0', budgetSpent: '0' })
        }
        Object.assign(budget.structure.elements.find((el) => el.id === 'cat-food')!, { upcoming: '650', budgetUpcoming: '650' })
      },
      { future: true },
    )
    await waitFor(() => expect(budgetedFigure(screen.getByTestId('element-cat-food'))).toHaveTextContent('0.00'))
    const totals = screen.getByTestId('budget-totals')
    expect(totals).toHaveTextContent('0.00')
    expect(totals).not.toHaveTextContent('650')
    expect(within(screen.getByTestId('budget-folder-Essentials')).getByTestId('stat-line')).not.toHaveTextContent('650')
    expect(screen.getByTestId('column-headers')).not.toHaveTextContent('650')
  })

  it('foreign-currency row compares in its own currency', async () => {
    renderTable(
      (budget) => {
        budget.meta.currencyId = 'cur-eur'
        Object.assign(budget.structure.elements.find((el) => el.id === 'cat-food')!, {
          currencyId: 'cur-usd',
          budgeted: '500',
          spent: '0',
          budgetSpent: '0',
          upcoming: '400',
          budgetUpcoming: '9999',
        })
      },
      { future: true },
    )
    const row = await screen.findByTestId('element-cat-food')
    await waitFor(() => expect(budgetedFigure(row)).toHaveTextContent(/^500\.00$/))
    const figure = budgetedFigure(row)
    expect(figure).not.toHaveClass('text-expense')
  })

  it('envelope child shows no hint', async () => {
    const user = userEvent.setup()
    renderTable(
      (budget) => {
        const living = budget.structure.elements.find((el) => el.id === 'env-1')!
        living.children[0].upcoming = '75'
      },
      { future: true },
    )
    await user.click(within(await screen.findByTestId('element-env-1')).getByText('Living'))
    const child = await screen.findByTestId('child-cat-rent')
    expect(child).not.toHaveTextContent('75')
    expect(child.querySelector('.italic')).toBeNull()
  })

  it('the hint reaches the inline editor and the details button', async () => {
    const mutate = (budget: BudgetDto) => {
      Object.assign(budget.structure.elements.find((el) => el.id === 'cat-food')!, { budgeted: '500', spent: '0', available: '500', budgetSpent: '0', upcoming: '650' })
    }
    const renderBudgetCell = vi.fn(() => <span>editor</span>)
    renderTable(mutate, { future: true, renderBudgetCell })
    await screen.findByTestId('element-cat-food')
    expect(renderBudgetCell).toHaveBeenCalledWith(expect.objectContaining({ id: 'cat-food' }), { kind: 'short' })
    cleanup()
    renderTable(mutate, { future: true, onBudgetCellDetails: vi.fn() })
    const details = within(await screen.findByTestId('element-cat-food')).getByRole('button', { name: 'details Food' })
    await waitFor(() => expect(details).toHaveTextContent(/^500\.00$/))
    expect(details).toHaveClass('text-expense')
  })
})
