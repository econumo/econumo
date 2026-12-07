import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useBudgetPeriodStore } from './budgetStore'
import * as metrics from '@/lib/metrics'

beforeEach(() => {
  localStorage.clear()
})

it('opens the Plan until a view was opened', () => {
  expect(useBudgetPeriodStore.getInitialState().lastMode).toBe('plan')
})

it('splits the fold state both views shared before into one per view', async () => {
  localStorage.setItem(
    'budgetPeriod',
    JSON.stringify({ state: { unfoldedElements: { e1: true }, planFolds: { income: true } }, version: 0 }),
  )
  await useBudgetPeriodStore.persist.rehydrate()
  const s = useBudgetPeriodStore.getState()
  expect(s.unfoldedElements).toEqual({ e1: true })
  expect(s.planUnfoldedElements).toEqual({ e1: true })
  expect(s.planFolds).toEqual({ income: true })
  expect(s.budgetFolds).toEqual({ income: true })

  s.toggleBudgetFold('income')
  s.togglePlanElement('e1')
  const next = useBudgetPeriodStore.getState()
  expect(next.budgetFolds).toEqual({})
  expect(next.planFolds).toEqual({ income: true })
  expect(next.planUnfoldedElements).toEqual({})
  expect(next.unfoldedElements).toEqual({ e1: true })
})

it('a budget switch resets both views’ element folds', () => {
  useBudgetPeriodStore.setState({ foldBudgetId: 'b1', unfoldedElements: { e1: true }, planUnfoldedElements: { e2: true } })
  useBudgetPeriodStore.getState().resetFoldsFor('b2')
  expect(useBudgetPeriodStore.getState().unfoldedElements).toEqual({})
  expect(useBudgetPeriodStore.getState().planUnfoldedElements).toEqual({})
})

describe('the default period follows the budget', () => {
  const now = new Date(2026, 9, 5, 12)
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(now)
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('a fresh store on 5 October opens a day-28 budget on September, without a date-change event', () => {
    const track = vi.spyOn(metrics, 'trackEvent')
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
    expect(track).not.toHaveBeenCalled()
  })

  it('a budget that has not started yet opens on its first month', () => {
    // key October switched to day 28 on 5 October: today is in September's period
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28, '2026-10-01 00:00:00')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 28, '2026-01-01 00:00:00')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
  })

  it('a calendar-month budget stays on October', () => {
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('a month the user picked is never overridden', () => {
    const track = vi.spyOn(metrics, 'trackEvent')
    useBudgetPeriodStore.getState().setPeriod('2026-10-01')
    expect(track).toHaveBeenCalledWith(metrics.METRICS.BUDGET_CHANGE_DATE)
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('a stored month other than the calendar one is kept', () => {
    useBudgetPeriodStore.setState({ selectedDate: '2026-08-01' })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-08-01')
  })

  it('a default it moved follows the next budget opened', () => {
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('the session flag is not persisted; a pick clears the adopted default and is remembered', () => {
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    useBudgetPeriodStore.getState().setPeriod('2026-08-01')
    const stored = JSON.parse(localStorage.getItem('budgetPeriod') ?? '{}') as { state: Record<string, unknown> }
    expect(stored.state.selectedDate).toBe('2026-08-01')
    expect(stored.state).not.toHaveProperty('periodChosen')
    expect(stored.state).not.toHaveProperty('periodFollowedFor')
    expect(stored.state.adoptedPeriod).toBeNull()
    expect(stored.state.chosenPeriod).toBe('2026-08-01')
  })

  it('marks the default as followed even when it does not move', () => {
    useBudgetPeriodStore.setState({ periodFollowedFor: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().periodFollowedFor).toBe('b1')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('stepping the plan window clears the adopted default too', () => {
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    useBudgetPeriodStore.getState().stepPeriod(1)
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBeNull()
  })
})

describe('the adopted default survives a reload', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  async function reload(state: Record<string, unknown>, now: Date) {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(now)
    // a fresh session: nothing chosen yet (set before writing storage, which every set overwrites)
    useBudgetPeriodStore.setState({ periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    localStorage.setItem('budgetPeriod', JSON.stringify({ state, version: 1 }))
    await useBudgetPeriodStore.persist.rehydrate()
  }

  it('a day-5 budget adopted September on 1-4 October and moves to October once its period starts', async () => {
    await reload({ selectedDate: '2026-09-01', adoptedPeriod: '2026-09-01' }, new Date(2026, 9, 5, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 5)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('a default adopted from a day-16 budget follows a day-1 budget opened after a reload', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 9, 10, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 16)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 9, 10, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
  })

  it('a month the user picked survives a reload unchanged', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 9, 20, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: '2026-11-01', chosenPeriod: null })
    useBudgetPeriodStore.getState().setPeriod('2026-11-01')
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 9, 20, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('a picked calendar month survives a reload in a shifted budget', async () => {
    const tenNov = new Date(2026, 10, 10, 12)
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(tenNov)
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    // a day-28 budget opens on October (28 Oct - 27 Nov); the user picks November
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
    useBudgetPeriodStore.getState().setPeriod('2026-11-01')
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, tenNov)
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('a month stepped to in the plan survives a reload too', async () => {
    const tenNov = new Date(2026, 10, 10, 12)
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(tenNov)
    useBudgetPeriodStore.setState({ selectedDate: '2026-10-01', periodChosen: false, adoptedPeriod: '2026-10-01', chosenPeriod: null })
    useBudgetPeriodStore.getState().stepPeriod(1)
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, tenNov)
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('an adopted default clears the picked month, so it keeps following', async () => {
    const fiveOct = new Date(2026, 9, 5, 12)
    await reload({ selectedDate: '2026-10-01', adoptedPeriod: null, chosenPeriod: '2026-08-01' }, fiveOct)
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
    expect(useBudgetPeriodStore.getState().chosenPeriod).toBeNull()
  })

  it('a shifted default equal to the calendar month still follows after its period rolls over', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 10, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 5)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 11, 6, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 5)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-12-01')
  })

  it('a day-1 budget keeps a persisted previous month as before', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 10, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBeNull()
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 11, 6, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('a day-1 budget reached from an adopted shifted month keeps it after a reload', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 10, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-10-01')
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBeNull()
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 11, 6, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('a day-1 budget clears a mark a shifted budget left on the same month', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 30, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 28)
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBe('2026-11-01')
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1)
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBeNull()
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 11, 6, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('a day-1 budget with a future start does not keep every budget on its first month', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 10, 12))
    useBudgetPeriodStore.setState({ selectedDate: '2026-11-01', periodChosen: false, adoptedPeriod: null, chosenPeriod: null })
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 1, '2027-01-01 00:00:00')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2027-01-01')
    const persisted = localStorage.getItem('budgetPeriod') ?? '{}'
    await reload((JSON.parse(persisted) as { state: Record<string, unknown> }).state, new Date(2026, 10, 11, 12))
    useBudgetPeriodStore.getState().followCurrentPeriod('b2', 1, '2026-01-01 00:00:00')
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-11-01')
  })

  it('state stored before the field existed rehydrates as no adopted default', async () => {
    await reload({ selectedDate: '2026-09-01' }, new Date(2026, 9, 5, 12))
    expect(useBudgetPeriodStore.getState().adoptedPeriod).toBeNull()
    expect(useBudgetPeriodStore.getState().chosenPeriod).toBeNull()
    useBudgetPeriodStore.getState().followCurrentPeriod('b1', 5)
    expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-09-01')
  })
})
