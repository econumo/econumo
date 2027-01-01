import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ReportFilters, StepPicker } from './ReportFilters'
import { defaultParams, useReportTabs } from './reportTabs'
import type { ReportParams } from './reportTabs'
import { setViewport } from './reportsTestUtils'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const params = () => useReportTabs.getState().tabs[0].params

function renderFilters(patch: Partial<ReportParams> = {}, props: { showGroupBy?: boolean } = { showGroupBy: true }) {
  useReportTabs.setState({
    userId: 'u1',
    tabs: [{ id: 't1', kind: 'spending', title: null, params: { ...defaultParams(), ...patch } }],
    activeId: 't1',
  })
  // the controls every report shares: the filter row and the step
  const Wrapper = () => {
    const tab = useReportTabs((s) => s.tabs[0])
    return (
      <>
        <ReportFilters tab={tab} {...props} />
        <StepPicker tab={tab} />
      </>
    )
  }
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Wrapper />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  vi.mocked(trackEvent).mockClear()
  setViewport(false)
  server.use(...coreHandlers())
})

it('group-by offers category, payee and tag', async () => {
  renderFilters()
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Group by' }))
  expect(screen.getByRole('option', { name: 'Payee' })).toBeInTheDocument()
  await user.click(screen.getByRole('option', { name: 'Payee' }))
  expect(params().groupBy).toBe('payee')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_CHANGE_GROUP_BY, { groupBy: 'payee' })
})

it('period presets and a custom month range', async () => {
  renderFilters()
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Period' }))
  await user.click(screen.getByRole('option', { name: 'Custom' }))
  expect(params().period).toBe('custom')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_CHANGE_PERIOD, { period: 'custom' })
  const from = screen.getByLabelText('From')
  // relative to today: the picker refuses a range longer than 240 months
  const year = new Date().getFullYear() - 2
  fireEvent.change(from, { target: { value: `${year}-02` } })
  expect(params().from).toBe(`${year}-02-01`)
})

it('step is a segmented control', async () => {
  renderFilters()
  const user = userEvent.setup()
  await user.click(screen.getByRole('radio', { name: 'Quarter' }))
  // a chosen step outlasts the one a period would pick
  expect(params()).toMatchObject({ step: 'quarter', autoStep: false })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.REPORTS_CHANGE_STEP, { step: 'quarter' })
})

