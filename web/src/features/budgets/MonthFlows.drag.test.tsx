import type { ReactElement, ReactNode } from 'react'
import { act, render as rtlRender, screen, within } from '@testing-library/react'
import { userClientWrapper } from '@/test/moneyFormat'
import { coerceBudgetFixture } from '@/test/coerceBudget'
import { fixtureWireBudget, fixtureWirePlan } from '@/test/fixtures'
import type { BudgetPlanDto } from '@/api/dto/budget'
import { useBudgetPeriodStore } from './budgetStore'
import { MonthFlows } from './MonthFlows'
import { planMonthFigures } from './phoneMonth'
import { addChange } from '@/features/pendingWrites/queue'
import { loadPendingWrites, mutate, resetPendingWritesForTests } from '@/features/pendingWrites/store'

// the month's figures follow the stored number format: the user is in the query cache
const render = (ui: ReactElement) => rtlRender(ui, { wrapper: userClientWrapper() })

// dnd-kit stand-in: each section's onDragStart/onDragEnd is captured and fired
// directly, in render order (income first, then savings)
let captured: { onDragStart?: (e: never) => void; onDragOver?: (e: never) => void; onDragEnd: (e: never) => void }[] = []
vi.mock('@dnd-kit/core', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@dnd-kit/core')>()
  return {
    ...actual,
    DndContext: ({
      onDragStart,
      onDragOver,
      onDragEnd,
      children,
    }: {
      onDragStart?: (e: never) => void
      onDragOver?: (e: never) => void
      onDragEnd: (e: never) => void
      children: ReactNode
    }) => {
      captured.push({ onDragStart, onDragOver, onDragEnd })
      return children
    },
  }
})

const usd = { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }
const eur = { id: 'cur-eur', code: 'EUR', name: 'Euro', symbol: '€', fractionDigits: 2 }

// Freelance in a "Side gigs" income folder; Salaries folder-less
function plan(): BudgetPlanDto {
  const p = JSON.parse(JSON.stringify(fixtureWirePlan)) as BudgetPlanDto
  p.structure.folders = [...p.structure.folders, { id: 'bf-inc', name: 'Side gigs', position: 1 }]
  p.structure.elements = p.structure.elements.map((el) => (el.id === 'cat-freelance' ? { ...el, folderId: 'bf-inc' } : el))
  return p
}

function renderFlows(adjust?: (p: BudgetPlanDto) => void) {
  const budget = coerceBudgetFixture(fixtureWireBudget)
  budget.structure.savings = [
    { id: 'acc-s1', type: 5, name: 'Rainy day', icon: 'savings', currencyId: 'cur-usd', ownerUserId: 'u1', isArchived: 0, position: 0, budgeted: '100', spent: '20', available: '80' },
    { id: 'acc-s2', type: 5, name: 'Holiday', icon: 'beach_access', currencyId: 'cur-usd', ownerUserId: 'u1', isArchived: 0, position: 1, budgeted: '50', spent: '0', available: '50' },
  ] as never
  const drag = { onMoveIncome: vi.fn(), onMoveIncomeIntoEnvelope: vi.fn(), onMoveIncomeFolder: vi.fn(), onMoveSavings: vi.fn() }
  render(
    <MonthFlows
      budget={budget}
      dataPeriod="2026-07-01"
      currencies={[usd, eur]}
      planMonth={planMonthFigures(
        (() => {
          const p = plan()
          adjust?.(p)
          return p
        })(),
        [usd, eur],
        '2026-07-01',
        new Date(2026, 11, 1),
      )}
      future={false}
      actionsColumn={false}
      renderPlanned={(_t, text) => text}
      drag={drag}
    />,
  )
  return drag
}

beforeEach(() => {
  captured = []
  useBudgetPeriodStore.setState({ unfoldedElements: {}, planFolds: {}, budgetFolds: {}, planUnfoldedElements: {} })
})

it('marks a waiting limit by the month the figures belong to, not the month selected', async () => {
  resetPendingWritesForTests()
  await loadPendingWrites('u1')
  await mutate((ops) => addChange(ops, { kind: 'limit', budgetId: coerceBudgetFixture(fixtureWireBudget).meta.id, elementId: 'acc-s1', period: '2026-07-01', amount: '9' }, { key: 'k', seq: 1 }))
  useBudgetPeriodStore.setState({ selectedDate: '2026-08-01' })
  renderFlows()
  expect(await screen.findAllByRole('img', { name: 'Not saved' })).toHaveLength(1)
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01' })
  resetPendingWritesForTests()
})

it('income rows and folders carry hover grips; Uncategorized and savings history do not move', () => {
  renderFlows()
  const salaries = screen.getByRole('button', { name: 'move ie1' })
  expect(salaries.className).toContain('opacity-0')
  expect(salaries.className).toContain('group-hover/drag:opacity-100')
  expect(screen.getByRole('button', { name: 'move folder Side gigs' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'move acc-s1' })).toBeInTheDocument()
})

it('dropping an income row on another folder\'s row moves it there, after nothing', () => {
  const drag = renderFlows()
  const income = captured[captured.length - 2]
  act(() => income.onDragEnd({ active: { id: 'ie1' }, over: { id: 'cat-freelance' } } as never))
  expect(drag.onMoveIncome).toHaveBeenCalledWith({ id: 'ie1', folderId: 'bf-inc', position: 0, afterId: null })
  // the dropped order shows at once: Salaries now sits in the folder
  expect(within(screen.getByTestId('month-income-folder-bf-inc')).getByTestId('month-income-row-ie1')).toBeInTheDocument()
})

it('dropping an income row on a folder appends it to that folder', () => {
  const drag = renderFlows()
  const income = captured[captured.length - 2]
  act(() => income.onDragEnd({ active: { id: 'ie1' }, over: { id: 'bfolder:bf-inc' } } as never))
  expect(drag.onMoveIncome).toHaveBeenCalledWith({ id: 'ie1', folderId: 'bf-inc', position: 1, afterId: 'cat-freelance' })
})

it('savings rows reorder among themselves only', () => {
  const drag = renderFlows()
  const savings = captured[captured.length - 1]
  act(() => savings.onDragEnd({ active: { id: 'acc-s2' }, over: { id: 'acc-s1' } } as never))
  expect(drag.onMoveSavings).toHaveBeenCalledWith('acc-s2', null)
  // not a savings row: nothing happens
  act(() => savings.onDragEnd({ active: { id: 'acc-s1' }, over: { id: 'bfolder:bf-inc' } } as never))
  expect(drag.onMoveSavings).toHaveBeenCalledTimes(1)
})

describe('income categories and envelopes', () => {
  beforeEach(() => {
    useBudgetPeriodStore.setState({ unfoldedElements: { ie1: true }, planFolds: {}, budgetFolds: {}, planUnfoldedElements: {} })
  })

  it('an unfolded income envelope lists its categories with grips, as a drop zone', () => {
    renderFlows()
    const drop = screen.getByTestId('envelope-drop-ie1')
    expect(within(drop).getByTestId('month-income-child-cat-salary')).toBeInTheDocument()
    expect(within(drop).getByRole('button', { name: 'move cat-salary' })).toBeInTheDocument()
  })

  it('a category dragged out of its envelope goes where it is dropped, and hides until the refetch', () => {
    const drag = renderFlows()
    const income = captured[captured.length - 2]
    act(() => income.onDragEnd({ active: { id: 'cat-salary' }, over: { id: 'bfolder:bf-inc' } } as never))
    expect(drag.onMoveIncome).toHaveBeenCalledWith({ id: 'cat-salary', folderId: 'bf-inc', position: 1, afterId: 'cat-freelance' }, expect.any(Function))
    expect(screen.queryByTestId('month-income-child-cat-salary')).toBeNull()
  })

  it('a category dropped on an envelope\'s list joins it, and hides until the refetch', () => {
    const drag = renderFlows()
    const income = captured[captured.length - 2]
    act(() => income.onDragEnd({ active: { id: 'cat-freelance' }, over: { id: 'benv:ie1' } } as never))
    expect(drag.onMoveIncomeIntoEnvelope).toHaveBeenCalledWith('cat-freelance', 'ie1', expect.any(Function))
    expect(screen.queryByTestId('month-income-row-cat-freelance')).toBeNull()
  })

  it('dropped back on its own envelope, or an envelope dropped on a list: nothing moves', () => {
    const drag = renderFlows()
    const income = captured[captured.length - 2]
    act(() => income.onDragEnd({ active: { id: 'cat-salary' }, over: { id: 'benv:ie1' } } as never))
    act(() => income.onDragEnd({ active: { id: 'cat-salary' }, over: { id: 'ie1' } } as never))
    act(() => income.onDragEnd({ active: { id: 'ie1' }, over: { id: 'benv:ie1' } } as never))
    expect(drag.onMoveIncome).not.toHaveBeenCalled()
    expect(drag.onMoveIncomeIntoEnvelope).not.toHaveBeenCalled()
    expect(screen.getByTestId('month-income-child-cat-salary')).toBeInTheDocument()
  })
})

it('dragging shows one insertion line: row-level after the row it lands behind, none on its own spot', () => {
  renderFlows()
  const income = () => captured[captured.length - 2]
  act(() => income().onDragOver!({ active: { id: 'ie1' }, over: { id: 'bfolder:bf-inc' } } as never))
  const freelance = screen.getByTestId('month-income-row-cat-freelance').closest('.group\\/drag') as HTMLElement
  expect(within(freelance).getByTestId('drop-line-row')).toBeInTheDocument()
  expect(screen.getAllByTestId('drop-line-row')).toHaveLength(1)
  act(() => income().onDragOver!({ active: { id: 'ie1' }, over: { id: 'ie1' } } as never))
  expect(screen.queryByTestId('drop-line-row')).toBeNull()
})

it('with every income row in a folder, an empty No folder shows while dragging, and a category from an envelope drops there', () => {
  useBudgetPeriodStore.setState({ unfoldedElements: { ie1: true }, planFolds: {}, budgetFolds: {}, planUnfoldedElements: {} })
  const drag = renderFlows((p) => {
    p.structure.elements = p.structure.elements.map((el) => (el.id === 'ie1' ? { ...el, folderId: 'bf-inc' } : el))
  })
  expect(screen.queryByTestId('month-income-folder-__no_folder__')).toBeNull()
  const income = () => captured[captured.length - 2]
  act(() => income().onDragStart!({ active: { id: 'cat-salary' } } as never))
  expect(screen.getByTestId('month-income-folder-__no_folder__')).toHaveTextContent('No folder')
  act(() => income().onDragEnd({ active: { id: 'cat-salary' }, over: { id: 'bfolder:null' } } as never))
  expect(drag.onMoveIncome).toHaveBeenCalledWith({ id: 'cat-salary', folderId: null, position: 0, afterId: null }, expect.any(Function))
})

it('a folded income envelope takes a category dropped on the middle of its row', () => {
  const drag = renderFlows()
  expect(screen.getByTestId('envelope-head-drop-ie1')).toBeInTheDocument()
  const income = captured[captured.length - 2]
  act(() => income.onDragEnd({ active: { id: 'cat-freelance' }, over: { id: 'benvh:ie1' } } as never))
  expect(drag.onMoveIncomeIntoEnvelope).toHaveBeenCalledWith('cat-freelance', 'ie1', expect.any(Function))
})

it('an empty income folder reads as dashes, not zeros', () => {
  renderFlows((p) => {
    p.structure.folders = p.structure.folders.map((f) => (f.id === 'bf-inc' ? { ...f, side: 'income' as const } : f))
    p.structure.elements = p.structure.elements.map((el) => (el.id === 'cat-freelance' ? { ...el, folderId: null } : el))
  })
  const folder = screen.getByTestId('month-income-folder-bf-inc')
  expect(within(folder).getByTestId('empty-folder-sums').textContent).toBe('———')
})
