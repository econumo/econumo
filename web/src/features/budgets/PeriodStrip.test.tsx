import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PeriodStrip } from './PeriodStrip'
import { useBudgetPeriodStore } from './budgetStore'

beforeEach(() => {
  // The strip labels months of any other year with that year. Only Date is faked: userEvent needs real timers.
  vi.useFakeTimers({ toFake: ['Date'] })

afterEach(() => {
  vi.useRealTimers()
})
  vi.setSystemTime(new Date('2026-07-15T12:00:00Z'))
  localStorage.clear()
  window.econumoConfig = {}
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: {}, foldBudgetId: null })
})

it('strip offers months before the start (read-only history), marks active; click sets the period', async () => {
  const user = userEvent.setup()
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" />)
  // pre-start months stay browsable so past spending can be reviewed
  expect(screen.getByRole('tab', { name: 'Dec 2025' })).toBeInTheDocument()
  expect(screen.getByRole('tab', { selected: true })).toHaveTextContent('July')
  await user.click(screen.getByRole('tab', { name: 'March' }))
  expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-03-01')
})

it('navigating to a pre-start month works and keeps it selectable', async () => {
  const user = userEvent.setup()
  render(<PeriodStrip startedAt="2026-06-01 00:00:00" />)
  const past = screen.getByRole('tab', { name: 'March' })
  expect(past).toBeInTheDocument()
  await user.click(past)
  expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-03-01')
})

it('desktop arrows scroll the strip without changing the selected month', async () => {
  const user = userEvent.setup()
  useBudgetPeriodStore.setState({ selectedDate: '2026-06-01' })
  render(<PeriodStrip startedAt="2026-06-01 00:00:00" />)
  const strip = screen.getByRole('tablist')
  strip.scrollLeft = 1000

  await user.click(screen.getByRole('button', { name: 'Scroll to later months' }))
  expect(strip.scrollLeft).toBe(1320)
  await user.click(screen.getByRole('button', { name: 'Scroll to earlier months' }))
  expect(strip.scrollLeft).toBe(1000)
  // panning must not move the selection — the table below stays put
  expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-06-01')
  expect(screen.getByRole('tab', { selected: true })).toHaveTextContent('June')
})

it('both arrows stay enabled, including at an ended budget\'s end month', () => {
  useBudgetPeriodStore.setState({ selectedDate: '2026-08-01' })
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" endedAt="2026-08-01 00:00:00" />)
  expect(screen.getByRole('button', { name: 'Scroll to later months' })).toBeEnabled()
  expect(screen.getByRole('button', { name: 'Scroll to earlier months' })).toBeEnabled()
})

it('strip clamps at the end month for an ended budget but keeps the active tab', () => {
  useBudgetPeriodStore.setState({ selectedDate: '2026-09-01' })
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" endedAt="2026-08-01 00:00:00" />)
  // Sep is only shown because it is the (stale) selection; Oct+ are gone
  expect(screen.getByRole('tab', { selected: true })).toHaveTextContent('September')
  expect(screen.queryByRole('tab', { name: 'October' })).not.toBeInTheDocument()
  // pre-start months remain browsable; only the end boundary truncates
  expect(screen.getByRole('tab', { name: 'Dec 2025' })).toBeInTheDocument()
  const tabs = screen.getAllByRole('tab')
  expect(tabs[tabs.length - 1]).toHaveTextContent('September')
})

it('strip extends both directions but never past the end month', () => {
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" />)
  const strip = screen.getByRole('tablist')
  Object.defineProperty(strip, 'clientWidth', { value: 800, configurable: true })
  Object.defineProperty(strip, 'scrollWidth', { value: 4000, configurable: true })
  const initial = screen.getAllByRole('tab').length

  // the left edge keeps extending into the past (read-only history)
  strip.scrollLeft = 100
  fireEvent.scroll(strip)
  expect(screen.getAllByRole('tab')).toHaveLength(initial + 12)

  // open-ended budgets keep extending forward
  strip.scrollLeft = 3500
  fireEvent.scroll(strip)
  expect(screen.getAllByRole('tab')).toHaveLength(initial + 24)
  // the selected month is unchanged — only the rendered window grew
  expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-07-01')
})

it('mouse wheel scrolls the strip horizontally (the scrollbar is hidden)', () => {
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" />)
  const strip = screen.getByRole('tablist')
  Object.defineProperty(strip, 'clientWidth', { value: 800, configurable: true })
  Object.defineProperty(strip, 'scrollWidth', { value: 4000, configurable: true })
  strip.scrollLeft = 1000
  fireEvent.wheel(strip, { deltaY: 240 })
  expect(strip.scrollLeft).toBe(1240)
  fireEvent.wheel(strip, { deltaX: -100, deltaY: 0 })
  expect(strip.scrollLeft).toBe(1140)
})

it('a shifted budget shows the selected month\'s dates under its name; every tab names its dates', async () => {
  const user = userEvent.setup()
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" startDay={28} />)
  const selected = screen.getByRole('tab', { selected: true })
  expect(selected).toHaveAccessibleName('July, Jul 28 – Aug 27')
  expect(within(selected).getByTestId('period-strip-dates')).toHaveTextContent('Jul 28 – Aug 27')
  const march = screen.getByRole('tab', { name: 'March, Mar 28 – Apr 27' })
  expect(within(march).queryByTestId('period-strip-dates')).toBeNull()
  expect(screen.getAllByTestId('period-strip-dates')).toHaveLength(1)
  // nothing trails the strip
  expect(screen.getByRole('tablist').nextElementSibling).toBeNull()
  await user.click(march)
  expect(useBudgetPeriodStore.getState().selectedDate).toBe('2026-03-01')
  expect(within(screen.getByRole('tab', { selected: true })).getByTestId('period-strip-dates')).toHaveTextContent('Mar 28 – Apr 27')
  expect(screen.getAllByTestId('period-strip-dates')).toHaveLength(1)
})

it('a calendar-month budget shows month names only', () => {
  render(<PeriodStrip startedAt="2026-01-01 00:00:00" startDay={1} />)
  expect(screen.queryAllByTestId('period-strip-dates')).toHaveLength(0)
  expect(screen.getByRole('tab', { selected: true })).toHaveAccessibleName('July')
})
