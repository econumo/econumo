import { beforeEach, expect, it } from 'vitest'
import { MAX_REPORT_TABS, defaultParams, tabTitle, useReportTabs } from './reportTabs'
import type { ReportTab } from './reportTabs'

const store = () => useReportTabs.getState()

beforeEach(() => {
  localStorage.clear()
  useReportTabs.setState({ userId: null, tabs: [], activeId: '' })
})

it('first visit has one list tab, active', () => {
  store().ensureFor('u1')
  const { tabs, activeId, userId } = store()
  expect(userId).toBe('u1')
  expect(tabs).toHaveLength(1)
  expect(tabs[0].kind).toBe('list')
  expect(tabs[0].title).toBeNull()
  expect(tabs[0].params).toEqual(defaultParams(null))
  expect(activeId).toBe(tabs[0].id)
})

it('defaultParams: last 3 years by year, over time, expenses by category, ranked breakdown', () => {
  expect(defaultParams('b1')).toEqual({
    budgetId: 'b1', labelIds: [], period: 'last3y', step: 'year', mode: 'overTime', side: 'expense', groupBy: 'category',
    selectedId: null, compare: null, spendingView: 'breakdown', view: 'bars',
  })
})

it('a new first tab starts in the given scope', () => {
  store().ensureFor('u1', 'b1')
  expect(store().tabs[0].params.budgetId).toBe('b1')
})

it('openNew adds a list tab, activates it and inherits the active tab scope', () => {
  store().ensureFor('u1', 'b1')
  const id = store().openNew()
  const { tabs, activeId } = store()
  expect(tabs).toHaveLength(2)
  expect(tabs[1].id).toBe(id)
  expect(tabs[1].kind).toBe('list')
  expect(tabs[1].params.budgetId).toBe('b1')
  expect(activeId).toBe(id)
})

it('choose turns a tab into a report', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().choose(id, 'spending')
  expect(store().tabs[0]).toMatchObject({ kind: 'spending', params: { period: 'thisYear', step: 'month', autoStep: true } })
})

it('choosing Cash flow opens on this year, month by month, as its card quotes', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().choose(id, 'cashflow')
  expect(store().tabs[0].params).toMatchObject({ period: 'thisYear', step: 'month' })
})

it('choosing Net worth opens on this year too, as its card quotes', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().choose(id, 'networth')
  expect(store().tabs[0].params).toMatchObject({ period: 'thisYear' })
})

it('rename sets a title; a blank title goes back to the generated one', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().rename(id, '  Groceries 3y ')
  expect(store().tabs[0].title).toBe('Groceries 3y')
  store().rename(id, '   ')
  expect(store().tabs[0].title).toBeNull()
})

it('closing the last tab leaves one list tab', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().choose(id, 'networth')
  store().close(id)
  const { tabs, activeId } = store()
  expect(tabs).toHaveLength(1)
  expect(tabs[0].kind).toBe('list')
  expect(tabs[0].id).not.toBe(id)
  expect(activeId).toBe(tabs[0].id)
})

it('closing the active tab activates its neighbour', () => {
  store().ensureFor('u1')
  const first = store().tabs[0].id
  const second = store().openNew()!
  const third = store().openNew()!
  store().activate(second)
  store().close(second)
  expect(store().tabs.map((t) => t.id)).toEqual([first, third])
  expect(store().activeId).toBe(third)
  store().close(third)
  expect(store().activeId).toBe(first)
})

it('duplicate copies the tab right after it and activates the copy', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().choose(id, 'spending')
  store().setParams(id, { selectedId: 'cat-food' })
  store().rename(id, 'Food')
  store().openNew()
  const copy = store().duplicate(id)
  const { tabs, activeId } = store()
  expect(tabs).toHaveLength(3)
  expect(tabs[1].id).toBe(copy)
  expect(tabs[1]).toMatchObject({ kind: 'spending', title: 'Food', params: { selectedId: 'cat-food' } })
  expect(activeId).toBe(copy)
})

it('move reorders tabs', () => {
  store().ensureFor('u1')
  const a = store().tabs[0].id
  const b = store().openNew()!
  const c = store().openNew()!
  store().move(c, 0)
  expect(store().tabs.map((t) => t.id)).toEqual([c, a, b])
  store().move(c, 5)
  expect(store().tabs.map((t) => t.id)).toEqual([a, b, c])
})

it('setParams merges a patch into one tab', () => {
  store().ensureFor('u1')
  const id = store().tabs[0].id
  store().setParams(id, { step: 'month', budgetId: 'b2' })
  expect(store().tabs[0].params).toMatchObject({ step: 'month', budgetId: 'b2', mode: 'overTime' })
})

it('a different user resets the tabs', () => {
  store().ensureFor('u1')
  store().openNew()
  store().ensureFor('u1')
  expect(store().tabs).toHaveLength(2)
  store().ensureFor('u2')
  expect(store().userId).toBe('u2')
  expect(store().tabs).toHaveLength(1)
  expect(store().tabs[0].kind).toBe('list')
})

it('repairs a tab whose budget is gone', () => {
  store().ensureFor('u1', 'b-gone')
  const id = store().tabs[0].id
  store().setParams(id, { selectedId: 'el-1' })
  store().repair(id, ['b1', 'b2'])
  expect(store().tabs[0].params.budgetId).toBeNull()
  expect(store().tabs[0].params.selectedId).toBeNull()
  store().setParams(id, { budgetId: 'b1' })
  store().repair(id, ['b1', 'b2'])
  expect(store().tabs[0].params.budgetId).toBe('b1')
})

it('tolerates a malformed stored state', async () => {
  localStorage.setItem('econumo.reportTabs', JSON.stringify({ state: { userId: 'u1', tabs: 'nope', activeId: 7 }, version: 0 }))
  await useReportTabs.persist.rehydrate()
  // readable before the page's effect runs: its first render maps over the tabs
  expect(store().tabs).toEqual([])
  store().ensureFor('u1')
  expect(store().tabs).toHaveLength(1)
  expect(store().activeId).toBe(store().tabs[0].id)
})

it('fills params a stored tab is missing', async () => {
  localStorage.setItem('econumo.reportTabs', JSON.stringify({
    state: { userId: 'u1', tabs: [{ id: 't1', kind: 'spending', title: null, params: { budgetId: 'b1' } }], activeId: 't1' },
    version: 0,
  }))
  await useReportTabs.persist.rehydrate()
  store().ensureFor('u1')
  expect(store().tabs[0].params).toEqual({ ...defaultParams('b1') })
})

const storedParams = async (params: unknown) => {
  localStorage.setItem('econumo.reportTabs', JSON.stringify({
    state: { userId: 'u1', tabs: [{ id: 't1', kind: 'spending', title: null, params }], activeId: 't1' },
    version: 0,
  }))
  await useReportTabs.persist.rehydrate()
  store().ensureFor('u1')
  return store().tabs[0].params
}

it('sanitises persisted label ids independently of the label catalogue', async () => {
  const id = 'abcdef00-0000-0000-0000-000000000001'
  expect((await storedParams({ labelIds: [null, 1, id.toUpperCase(), 'deleted', id] })).labelIds).toEqual([id])
  expect((await storedParams({ labelIds: id })).labelIds).toEqual([])
})

it('replaces unknown enum values with the defaults', async () => {
  const params = await storedParams({
    budgetId: 'b1', period: 'forever', step: 'week', mode: 'pie', side: 'both', groupBy: 'account', view: 3,
    selectedId: 42, from: 7, to: null,
  })
  expect(params).toEqual(defaultParams('b1'))
})

it('keeps valid stored values', async () => {
  const kept = {
    budgetId: null, labelIds: ['30000000-0000-0000-0000-000000000001'], period: 'custom', from: '2024-03-01', to: '2025-02-01', step: 'quarter', mode: 'compare',
    side: 'income', groupBy: 'payee', spendingView: 'trend', selectedId: 'cat-1', compare: [2024, 2026], view: 'flow',
  }
  expect(await storedParams(kept)).toEqual(kept)
})

it.each([
  ['a string', '2025,2026'],
  ['one year', [2025]],
  ['three years', [2024, 2025, 2026]],
  ['non-integers', [2025.5, 2026]],
  ['strings', ['2025', '2026']],
  ['in the wrong order', [2026, 2025]],
  ['one year twice', [2025, 2025]],
  ['out of range', [-1, 2025]],
  ['in the future', [2025, 9999]],
])('compare that is %s falls back to none', async (_, compare) => {
  expect((await storedParams({ compare })).compare).toBeNull()
})

it(`caps tabs at ${MAX_REPORT_TABS}`, () => {
  store().ensureFor('u1')
  for (let i = 0; i < 20; i++) store().openNew()
  expect(store().tabs).toHaveLength(MAX_REPORT_TABS)
  expect(store().openNew()).toBeNull()
  expect(store().duplicate(store().tabs[0].id)).toBeNull()
  expect(store().tabs).toHaveLength(MAX_REPORT_TABS)
})

const names = {
  report: { list: 'New tab', spending: 'Spending', cashflow: 'Cash flow', networth: 'Net worth' },
  rows: { 'cat-food': 'Groceries' } as Record<string, string>,
  versus: (later: number, earlier: number) => `${later} vs ${earlier}`,
}
const tab = (over: Partial<ReportTab> = {}, params: Partial<ReportTab['params']> = {}): ReportTab => ({
  id: 't', kind: 'spending', title: null, ...over, params: { ...defaultParams(null), ...params },
})

it('tabTitle: user title wins, else generated from the report and its main parameter', () => {
  expect(tabTitle(tab({ title: 'Mine' }), names)).toBe('Mine')
  expect(tabTitle(tab({ kind: 'list' }), names)).toBe('New tab')
  expect(tabTitle(tab({ kind: 'networth' }), names)).toBe('Net worth')
  expect(tabTitle(tab(), names)).toBe('Spending')
  expect(tabTitle(tab({}, { selectedId: 'cat-food' }), names)).toBe('Groceries')
  expect(tabTitle(tab({}, { selectedId: 'gone' }), names)).toBe('Spending')
  expect(tabTitle(tab({}, { mode: 'compare', compare: [2025, 2026] }), names)).toBe('2026 vs 2025')
  expect(tabTitle(tab({}, { mode: 'compare', compare: [2025, 2026], selectedId: 'cat-food' }), names)).toBe('Groceries · 2026 vs 2025')
  expect(tabTitle(tab({}, { mode: 'overTime', compare: [2025, 2026] }), names)).toBe('Spending')
})
