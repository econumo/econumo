import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import type { SpendingDto } from '@/api/dto/report'
import { server } from '@/test/msw'
import { coreHandlers, fixtureTransactions } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { defaultParams, useReportTabs } from './reportTabs'
import type { ReportParams } from './reportTabs'
import { rowKey } from './reportRows'
import { flowReport, renderReports, setViewport, spendingRow, spendingSide } from './reportsTestUtils'

vi.mock('recharts', async (importOriginal) =>
  (await import('./rechartsTestMock')).fixedSizeRecharts(await importOriginal<object>()))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn(),
}))

const from = '2026-01-01'
const to = '2026-10-01'
const groceries = spendingRow('cat-food', 'Groceries', '1500', {
  previous: '1000', change: '500', pct: 50, share: 75, monthlyAvg: '150',
  buckets: [{ first: from, last: to, total: '1500', previous: '1000', projected: '1800', planned: null }],
})
const tag = spendingRow('t1', 'Vacation', '220', {
  kind: 'tag', children: [spendingRow('cat-food', 'Groceries', '22.15')],
})
const sample = (over: Partial<SpendingDto> = {}): SpendingDto => ({
  from, to, estimateMonths: 9, previousFrom: '2025-01-01', previousTo: '2025-10-01', comparable: true,
  expense: { ...spendingSide('2000', [groceries, tag, ...['Rent', 'Transport', 'Gifts', 'Pets'].map((name) => spendingRow(name, name, '70'))]),
    summary: { ...groceries, total: '2000', monthlyAvg: '200', pct: -0.052, change: '-1.04' } },
  income: spendingSide('0', []), ...over,
})

let requests: URLSearchParams[]
function openSpending(patch: Partial<ReportParams> = {}, spending = sample()) {
  useReportTabs.setState({ userId: 'u1', tabs: [{ id: 't1', kind: 'spending', title: null, params: { ...defaultParams(null), ...patch } }], activeId: 't1' })
  server.use(...coreHandlers(), http.get('*/api/v1/report/get-flow-report', ({ request }) => {
    const query = new URL(request.url).searchParams
    requests.push(query)
    return HttpResponse.json({ success: true, message: '', data: { item: { ...flowReport, spending, labelIds: query.get('labelIds')?.split(',') } } })
  }), http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  return renderReports()
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 9, 15, 12))
  localStorage.clear()
  vi.mocked(trackEvent).mockClear()
  requests = []
  setViewport(false)
})
afterEach(() => vi.useRealTimers())

const params = () => useReportTabs.getState().tabs[0].params
const headline = () => screen.findByRole('region', { name: 'Summary' })

it('opens on ranked groups with shares and the same periods in the headline and details', async () => {
  openSpending()
  const breakdown = await screen.findByRole('list', { name: 'Breakdown' })
  expect(within(breakdown).queryByRole('button', { name: /Pets/ })).toBeNull()
  fireEvent.click(within(breakdown).getByRole('button', { name: /Everything else/ }))
  expect(within(breakdown).getByRole('button', { name: /Pets/ })).toBeInTheDocument()
  const rankedRow = within(breakdown).getByRole('button', { name: /Groceries/ })
  expect(rankedRow).toHaveTextContent('75%')
  expect(rankedRow).toHaveTextContent('+$500')
  expect(rankedRow).not.toHaveTextContent('.00')
  const summary = await headline()
  // the headline gives the exact figure, as every report's does
  expect(within(summary).getByText('$2,000.00')).toBeInTheDocument()
  expect(within(summary).getByText('−$1.04')).toBeInTheDocument()
  expect(within(summary).getByText('(\u22120.05%)')).toBeInTheDocument()
  const table = screen.getByRole('table')
  expect(within(table).getByRole('columnheader', { name: /Jan.*Oct 2026/ })).toBeInTheDocument()
  expect(within(table).getByRole('columnheader', { name: /Jan.*Oct 2025/ })).toBeInTheDocument()
  expect(within(table).getByText('$1,500.00')).toBeInTheDocument()
  expect(requests[0].get('step')).toBe('year')
})

it.each(['last3y', 'all'] as const)('shows the history note throughout an incomplete %s comparison', async (period) => {
  openSpending({ period }, sample({ comparable: false, previousFrom: '', previousTo: '' }))
  expect(await screen.findByText(/enough earlier history/)).toBeInTheDocument()
  expect(within(screen.getByRole('table')).getAllByText('—').length).toBeGreaterThan(0)
  expect(await headline()).not.toHaveTextContent('\u22120.05%')
})

it('switches to top-five Trend, labels projections and narrows from the legend', async () => {
  openSpending()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('radio', { name: 'Trend' }))
  expect(params().spendingView).toBe('trend')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_SPENDING_VIEW, { view: 'trend' })
  const legend = await screen.findByRole('list', { name: 'Legend' })
  expect(within(legend).getAllByRole('listitem')).toHaveLength(6)
  expect(within(legend).getByText('Everything else')).toBeInTheDocument()
  expect(screen.getByText(/dashed outline/)).toBeInTheDocument()
  await user.click(within(legend).getByRole('button', { name: 'Groceries' }))
  expect(params().selectedId).toBe(rowKey(groceries))
  expect(await screen.findByRole('tab', { name: 'Groceries' })).toBeInTheDocument()
  expect(within(await headline()).getByText('$1,500.00')).toBeInTheDocument()
})

it('a ranked bar opens its trend and clearing it returns to Breakdown', async () => {
  openSpending()
  const user = userEvent.setup()
  await user.click(within(await screen.findByRole('list', { name: 'Breakdown' })).getByRole('button', { name: /Groceries/ }))
  expect(screen.getByRole('radio', { name: 'Trend' })).toHaveAttribute('aria-checked', 'true')
  await user.click(screen.getByRole('button', { name: 'Show all rows' }))
  expect(screen.getByRole('list', { name: 'Breakdown' })).toBeInTheDocument()
})

it('the category under a budget tag narrows and drills into the intersection', async () => {
  openSpending({ budgetId: 'b1' })
  const asked: URLSearchParams[] = []
  server.use(http.get('*/api/v1/budget/get-transaction-list', ({ request }) => {
    asked.push(new URL(request.url).searchParams)
    return HttpResponse.json({ success: true, message: '', data: { items: [] } })
  }))
  const table = await screen.findByRole('table')
  const user = userEvent.setup()
  await user.click(within(table).getByRole('button', { name: 'Show what Vacation is made of' }))
  await user.click(within(table).getAllByRole('button', { name: 'Groceries' })[1])
  expect(params().selectedId).toBe(rowKey(tag.children[0], tag))
  expect(within(await headline()).getAllByText('$22.15')[0]).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Show transactions' }))
  expect(await screen.findByRole('dialog')).toBeInTheDocument()
  await waitFor(() => expect(asked.length).toBeGreaterThan(0))
  expect(asked.every((q) => q.get('tagId') === tag.id && q.get('categoryId') === groceries.id)).toBe(true)
})

it('compares matching months and opens the corresponding earlier month', async () => {
  const row = { ...groceries, buckets: [{ first: '2026-07-01', last: '2026-07-01', total: '1500', previous: '1000', planned: null, projected: null }] }
  openSpending({ mode: 'compare', selectedId: groceries.id }, sample({ expense: spendingSide('1500', [row]) }))
  expect(await screen.findByRole('combobox', { name: 'Earlier year' })).toHaveTextContent('2025')
  expect(requests[0].get('to')).toBe('2026-10-01')
  expect(requests[0].get('compareYear')).toBe('2025')
  await waitFor(() => expect(document.querySelector('.recharts-bar .recharts-rectangle')).not.toBeNull())
  fireEvent.click(document.querySelector('.recharts-bar .recharts-rectangle')!)
  expect(await screen.findByRole('dialog', { name: /Groceries.*Jul 2025/ })).toBeInTheDocument()
})

it('preserves old comparison years in the pickers and reports view changes', async () => {
  openSpending({ compare: [2000, 2026] })
  await userEvent.click(await screen.findByRole('radio', { name: 'Compare years' }))
  expect(await screen.findByRole('combobox', { name: 'Earlier year' })).toHaveTextContent('2000')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_SPENDING_MODE, { mode: 'compare' })
})

it.each([
  ['b1', 'month', true], [null, 'month', false], ['b1', 'year', false],
] as const)('a monthly plan is drawn only for its selected budget row (%s, %s)', async (budgetId, step, planned) => {
  const row = { ...groceries, buckets: [{ ...groceries.buckets[0], planned: '200' }] }
  openSpending({ budgetId, step, selectedId: groceries.id }, sample({ expense: spendingSide('1500', [row]) }))
  await screen.findByRole('list', { name: 'Legend' })
  expect(Boolean(within(screen.getByRole('list', { name: 'Legend' })).queryByText('Planned'))).toBe(planned)
  expect(Boolean(document.querySelector('.recharts-line'))).toBe(planned)
})

it('a transaction edit from the keyboard-accessible drill refetches Spending', async () => {
  openSpending({ selectedId: rowKey(groceries) })
  server.use(http.post('*/api/v1/transaction/delete-transaction', () => HttpResponse.json({
    success: true, message: '', data: { item: fixtureTransactions[0], accounts: [] },
  })))
  const user = userEvent.setup()
  const show = await screen.findByRole('button', { name: 'Show transactions' })
  show.focus()
  await user.keyboard('{Enter}')
  await user.click(await screen.findByText('coffee beans'))
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  const before = requests.length
  await user.click(await screen.findByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(requests.length).toBeGreaterThan(before))
})

it('opens an earlier comparison bucket by keyboard and returns focus to the period menu', async () => {
  const row = { ...groceries, buckets: [
    { first: '2026-07-01', last: '2026-07-01', total: '1500', previous: '1000', planned: null, projected: null },
  ] }
  openSpending({ budgetId: 'b1', mode: 'compare', selectedId: rowKey(row) }, sample({ expense: spendingSide('1500', [row]) }))
  const asked: URLSearchParams[] = []
  server.use(http.get('*/api/v1/budget/get-transaction-list', ({ request }) => {
    asked.push(new URL(request.url).searchParams)
    return HttpResponse.json({ success: true, message: '', data: { items: [] } })
  }))
  const user = userEvent.setup()
  const periods = await screen.findByRole('button', { name: 'Choose transaction period' })
  periods.focus()
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('menuitem', { name: 'Jul 2026' })).toBeInTheDocument()
  await user.keyboard('{End}{Enter}')
  expect(await screen.findByRole('dialog', { name: /Groceries.*Jul 2025/ })).toBeInTheDocument()
  await waitFor(() => expect(asked.map((q) => q.get('periodStart'))).toEqual(['2025-07-01']))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_DRILL_DOWN, { scope: 'budget', mode: 'compare' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(periods).toHaveFocus())
})

it.each([true, false])('orders expanded siblings using the same comparison rule as top-level rows (%s)', async (comparable) => {
  const first = spendingRow('small', 'Smaller change', '80', { change: '10' })
  const second = spendingRow('large', 'Larger change', '25', { change: '-60' })
  const parent = { ...tag, children: [first, second] }
  openSpending({ budgetId: 'b1' }, sample({ comparable, expense: spendingSide('220', [parent]) }))
  const table = await screen.findByRole('table')
  await userEvent.click(within(table).getByRole('button', { name: 'Show what Vacation is made of' }))
  expect(within(table).getAllByRole('button', { name: /change/ }).map((button) => button.textContent))
    .toEqual(comparable ? [second.name, first.name] : [first.name, second.name])
})

it('sorts detail rows and replaces them with the selected periods and their annual changes', async () => {
  const row = { ...groceries, buckets: [{ first: from, last: from, total: '90', previous: '75', yearChange: '15', yearPct: 20, planned: '85', projected: null }] }
  openSpending({ budgetId: 'b1', step: 'month' }, sample({ expense: spendingSide('310', [row, tag]) }))
  const user = userEvent.setup()
  const table = await screen.findByRole('table')
  const nameSort = within(table).getByRole('button', { name: 'Name' })
  expect(within(table).getByRole('columnheader', { name: 'Change' })).toHaveAttribute('aria-sort', 'descending')
  nameSort.focus()
  await user.keyboard('{Enter}')
  expect(table.querySelectorAll('[aria-sort]')).toHaveLength(1)
  expect(within(table).getByRole('columnheader', { name: 'Name' })).toHaveAttribute('aria-sort', 'ascending')
  await user.click(within(table).getByRole('button', { name: 'Name' }))
  expect(within(table).getAllByRole('row')[1]).toHaveTextContent(tag.name)
  await user.click(within(table).getByRole('button', { name: groceries.name }))
  const periods = await screen.findByRole('table', { name: groceries.name })
  expect(periods).toHaveTextContent('$85.00')
  expect(periods).toHaveTextContent('+$15.00')
  expect(periods).toHaveTextContent('+20%')
  expect(periods).not.toHaveTextContent(tag.name)
  await user.click(within(periods).getByRole('button', { name: 'Jan 2026' }))
  expect(await screen.findByRole('dialog', { name: /Groceries.*Jan 2026/ })).toBeInTheDocument()
})

it.each(['compare', 'overTime'] as const)('shows only actuals for the open month, including cached projections (%s)', async (mode) => {
  const complete = { first: '2026-09-01', last: '2026-09-01', total: '80', previous: '70', planned: null, projected: null }
  const partial = { ...complete, first: to, last: to, total: '50', previous: '40', projected: '100' }
  const side = spendingSide('130', [{ ...groceries, buckets: [complete, partial] }])
  side.summary.buckets = [complete, partial]
  openSpending({ mode, step: 'month', spendingView: 'trend' }, sample({ through: '2026-10-15', previousThrough: '2025-10-15', expense: side }))
  const summary = await headline()
  expect(summary).toHaveTextContent(/vs Jan 1.*Oct 15, 2025/)
  expect(summary).not.toHaveTextContent('Oct 15, 2026')
  expect(document.querySelector('.recharts-bar [name="projected"]')).toBeNull()
  expect(screen.getByText('* To date')).toBeInTheDocument()
  await waitFor(() => expect(document.querySelectorAll('.recharts-bar path[stroke-dasharray="3 2"]')).toHaveLength(mode === 'compare' ? 2 : 1))
})

it('uses actuals for cached quarterly data without a completed-month estimate', async () => {
  openSpending({ step: 'quarter', spendingView: 'trend' }, sample({ through: '2026-10-15', estimateMonths: undefined }))
  expect(await screen.findByText('* To date')).toBeInTheDocument()
  expect(screen.queryByText(/dashed outline/)).toBeNull()
})

it('the step chips show the step the server picked for an automatic period', async () => {
  openSpending({ step: 'month', autoStep: true, spendingView: 'trend' }, sample({ step: 'quarter' }))
  await waitFor(() => expect(screen.getByRole('radio', { name: 'Quarter' })).toHaveAttribute('aria-checked', 'true'))
  expect(screen.getByRole('radio', { name: 'Month' })).toHaveAttribute('aria-checked', 'false')
})

it('names a shared category in the breakdown, legend, tab and details', async () => {
  const partner = { ...groceries, id: 'partner-food', ownerUserId: 'sam' }
  openSpending({ budgetId: 'b1' }, sample({ expense: spendingSide('3000', [groceries, partner]) }))
  server.use(http.get('*/api/v1/budget/get-budget-list', () => HttpResponse.json({
    success: true, data: { items: [{ id: 'b1', ownerUserId: 'u1', name: 'Family', isArchived: 0, access: [
      { user: { id: 'sam', name: 'Sam' }, isAccepted: 1 },
    ] }] },
  })))
  const user = userEvent.setup()
  const name = /Groceries.*Sam/
  expect(await within(await screen.findByRole('list', { name: 'Breakdown' })).findByRole('button', { name })).toBeInTheDocument()
  expect(within(screen.getByRole('table')).getByRole('button', { name })).toBeInTheDocument()
  await user.click(screen.getByRole('radio', { name: 'Trend' }))
  await user.click(within(screen.getByRole('list', { name: 'Legend' })).getByRole('button', { name }))
  expect(await screen.findByRole('tab', { name })).toBeInTheDocument()
  expect(screen.getByRole('table', { name })).toBeInTheDocument()
})

it('distinguishes unchanged, new and sub-unit baselines in the ranked list', async () => {
  const flat = spendingRow('flat', 'Fixed cost', '20', { previous: '20', change: '0', pct: 0 })
  const fresh = spendingRow('fresh', 'First purchase', '2400', { previous: '0', change: '2400', pct: null })
  const small = spendingRow('small', 'Small baseline', '20', { previous: '0.01', change: '19.99', pct: 199900 })
  openSpending({}, sample({ expense: spendingSide('2440', [flat, fresh, small]) }))
  const list = within(await screen.findByRole('list', { name: 'Breakdown' }))
  expect(within(list.getByRole('button', { name: /Fixed cost/ })).getByText('—')).toHaveClass('text-muted-foreground')
  expect(list.getByRole('button', { name: /First purchase/ })).toHaveTextContent('+$2,400New')
  expect(list.getByRole('button', { name: /Small baseline/ })).toHaveTextContent(/\+\$20$/)
})

it('keeps the range total in the headline and compares the two full years in Details', async () => {
  const row = { ...groceries, previous: '400', comparisonTotal: '600', change: '200', pct: 50 }
  openSpending({}, sample({
    comparisonKind: 'inRangeYears', from: '2024-01-01', to: '2026-10-01',
    previousFrom: '2024-01-01', previousTo: '2024-12-01', laterFrom: '2025-01-01', laterTo: '2025-12-01',
    expense: { ...spendingSide('1500', [row]), summary: row },
  }))
  const summary = await headline()
  expect(summary).toHaveTextContent('$1,500.00')
  expect(summary).toHaveTextContent('2025 vs 2024')
  expect(summary).toHaveTextContent('+$200.00')
  const table = within(screen.getByRole('table'))
  expect(table.getByRole('columnheader', { name: '2025' })).toBeInTheDocument()
  expect(table.getByRole('columnheader', { name: '2024' })).toBeInTheDocument()
  expect(table.getByText('$600.00')).toBeInTheDocument()
  expect(table.getByText('$400.00')).toBeInTheDocument()
})

it('restores visible labels, searches archived ones and keeps the selection across views', async () => {
  const work = '30000000-0000-0000-0000-000000000001'
  const trip = '30000000-0000-0000-0000-000000000002'
  const deleted = '30000000-0000-0000-0000-000000000003'
  openSpending({ budgetId: 'b1', labelIds: [work, deleted] })
  server.use(http.get('*/api/v1/label/get-label-list', () => HttpResponse.json({ data: { items: [
    { id: work, name: 'Business', isArchived: 0, position: 0 },
    { id: trip, name: 'Reimbursable', isArchived: 1, position: 1 },
  ] } })))
  await waitFor(() => expect(params().labelIds).toEqual([work]))
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: /Labels.*Business/ }))
  const sheet = within(screen.getByRole('dialog', { name: 'Labels' }))
  expect(sheet.queryByRole('option', { name: 'Reimbursable' })).toBeNull()
  await user.type(sheet.getByRole('combobox'), 'reimb')
  await user.click(sheet.getByRole('option', { name: 'Reimbursable' }))
  await user.click(sheet.getByRole('button', { name: 'OK' }))
  expect(await screen.findByRole('tab', { name: 'Business +1' })).toBeInTheDocument()
  expect(screen.getByText('Plans apply to the whole budget row.')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_CHANGE_LABELS, { count: 2 })
  await user.click(screen.getByRole('radio', { name: 'Compare years' }))
  await waitFor(() => expect(requests.at(-1)?.get('compareYear')).toBeTruthy())
  expect(requests.at(-1)?.get('labelIds')).toBe(work + ',' + trip)
})

it('offline uses the saved label combination and hides totals for an uncached one', async () => {
  const { act } = await import('react')
  const { onlineManager } = await import('@tanstack/react-query')
  openSpending()
  const user = userEvent.setup()
  await headline()
  const chooseHealth = async () => {
    await user.click(screen.getByRole('button', { name: /^Labels/ }))
    const sheet = within(screen.getByRole('dialog', { name: 'Labels' }))
    await user.click(sheet.getByRole('option', { name: 'health' }))
    await user.click(sheet.getByRole('button', { name: 'OK' }))
  }
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => onlineManager.setOnline(true))
  await chooseHealth()
  expect(await screen.findByText("This data isn't available without an internet connection.")).toBeInTheDocument()
  expect(screen.queryByRole('region', { name: 'Summary' })).toBeNull()
  act(() => onlineManager.setOnline(true))
  await headline()
  await waitFor(() => expect(requests.at(-1)?.get('labelIds')).toBe('label1'))
  act(() => onlineManager.setOnline(false))
  await chooseHealth()
  await headline()
  await chooseHealth()
  expect(await headline()).toBeInTheDocument()
  expect(screen.queryByText("This data isn't available without an internet connection.")).toBeNull()
})

it("the trend's tooltip formats the amounts as the report sent them", async () => {
  const big = spendingRow('cat-food', 'Groceries', '12345678901.00499999', {
    buckets: [{ first: from, last: to, total: '12345678901.00499999', previous: '0', projected: '12345678902.00499999', planned: null }],
  })
  openSpending({ spendingView: 'trend', selectedId: rowKey(big) }, sample({ expense: spendingSide('12345678901.00499999', [big]) }))
  await screen.findByRole('list', { name: 'Legend' })
  const surface = document.querySelector('.recharts-wrapper') as HTMLElement
  fireEvent.mouseMove(surface, { clientX: 200, clientY: 100 })
  const tooltip = await waitFor(() => {
    const box = document.querySelector('.recharts-tooltip-wrapper')
    expect(box?.textContent).toContain('Estimate')
    return box!
  })
  const text = (tooltip.textContent ?? '').replace(/ /g, ' ')
  expect(text.match(/12,345,678,90\d\.\d\d/g)).toEqual(['12,345,678,901.00', '12,345,678,902.00'])
})
