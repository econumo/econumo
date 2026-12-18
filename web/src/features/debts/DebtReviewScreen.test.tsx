import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { clipboardData, coreHandlers, fixtureUsd } from '@/test/fixtures'
import { useUiStore } from '@/app/uiStore'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { DebtDetailsDto } from '@/api/dto/debt'
import { DebtReviewScreen } from './DebtReviewScreen'
import { wireDebt, wireDebtNotSetUp } from './testDebt'
import { DEBT_FIT_LEVELS } from './useDebtTableFit'

// jsdom has no layout: the debt tables' level is set by the test
const fit = vi.hoisted(() => ({ level: 0, spy: vi.fn() }))
vi.mock('@/hooks/useFitLevel', () => ({
  useFitLevel: (count: number, floor: number, contentKey: string) => {
    fit.spy(count, floor, contentKey)
    return [count === DEBT_FIT_LEVELS ? fit.level : 0, () => {}]
  },
}))

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

function mockMatchMedia(phone = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: phone, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderScreenWithClient() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter([{ path: '/', element: <DebtReviewScreen /> }], { initialEntries: ['/'] })
  const view = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { ...view, queryClient }
}

function renderScreen() {
  return renderScreenWithClient()
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

const details: DebtDetailsDto = {
  item: {
    ...wireDebt,
    startDate: '2026-10-01',
    currentBalance: '1090',
    paymentsLeft: 283,
    periodsPaid: 77,
    moneyLeft: '1100',
    overpaymentLeft: '10',
    overpaidSoFar: '15.5',
    extraPaid: '40',
    payoffDate: '2050-07-05',
    lastPaymentDate: '2050-07-05',
    nextDueDate: '2026-12-05',
  },
  snapshots: [{ id: 's0', isOrigin: 1, computedBalance: '', asOf: '2026-10-01', balance: '1200', payment: '100', schedule: 'monthly', lastPaymentDate: '2027-11-05' }],
  rateChanges: [],
  payments: [
    { transactionId: 't1', date: '2026-11-05 00:00:00', amount: '100', interest: '10', principal: '90', balance: '1090' },
    { transactionId: 't2', date: '2026-10-05 00:00:00', amount: '100', interest: '5.5', principal: '94.5', balance: '1180' },
  ],
}

const notSetUp: DebtDetailsDto = {
  item: wireDebtNotSetUp,
  snapshots: [],
  rateChanges: [],
  payments: [
    { transactionId: 't1', date: '2026-11-05 00:00:00', amount: '100', interest: '0', principal: '100', balance: '' },
    { transactionId: 't2', date: '2026-10-05 00:00:00', amount: '50.5', interest: '0', principal: '50.5', balance: '' },
  ],
}

function captureUpdate(answer: (body: Record<string, unknown>) => unknown = () => wireDebt) {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/debt/update-debt', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      bodies.push(body)
      return ok(answer(body))
    }),
  )
  return bodies
}

// the projection starts after the caller's day: pin it before the stored next due
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 10, 8, 12))
})
afterEach(() => {
  vi.useRealTimers()
})

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  // no forecast summary by default: the Overview falls back to the debt's own figures
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/debt/get-debt', () => ok(details)),
    http.get('*/api/v1/debt/get-debt-forecast', () => HttpResponse.json({ success: false, message: 'Debt not found', code: 0, errors: {} }, { status: 400 })),
  )
  mockMatchMedia()
  vi.mocked(trackEvent).mockClear()
  fit.level = 0
  fit.spy.mockClear()
  useUiStore.setState({ debtDetailsId: null, debtDetailsTab: 'overview', debtModal: null })
})

async function openScreen(tab?: 'overview' | 'settings') {
  useUiStore.getState().openDebtDetails('d1', tab)
  // the file's first render pays for the screen's first load: room for a busy host
  await screen.findByRole('heading', { name: 'Car loan' }, { timeout: 5000 })
  if (tab !== 'settings') {
    await screen.findByTestId('debt-review-top')
  }
}

async function openSettings(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('tab', { name: 'Settings' }))
  await screen.findByLabelText('Amount borrowed')
}

async function openDanger(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('tab', { name: 'Danger zone' }))
  return screen.getByRole('tabpanel', { name: 'Danger zone' })
}

it('opens on the Overview tab, with Balance, Settings and Danger zone tabs beside it and no actions menu', async () => {
  renderScreen()
  await openScreen()

  const tabs = screen.getAllByRole('tab').map((tab) => tab.textContent)
  expect(tabs).toEqual(['Overview', 'Balance', 'Settings', 'Danger zone'])
  expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByRole('tab', { name: 'Settings' })).toHaveAttribute('aria-selected', 'false')
  expect(screen.getByRole('tab', { name: 'Danger zone' })).toHaveAttribute('aria-selected', 'false')
  expect(screen.queryByRole('button', { name: 'Debt actions' })).toBeNull()
  expect(screen.queryByRole('menu')).toBeNull()
  expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
})

it('set-up debt shows payments left first with an X of Y progress', async () => {
  renderScreen()
  await openScreen()

  const top = screen.getByTestId('debt-review-top')
  expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('283 payments left')
  // the payments, then the principal repaid of the amount borrowed (1,200 less the 1,090 owed)
  expect(top).toHaveTextContent('77 of 360 paid ($110.00 of $1,200.00)')
  expect(top).not.toHaveTextContent('Owed now')
  expect(top).not.toHaveTextContent('Paid off by')
  // the count leads the screen, before the loan's details
  const loan = screen.getByRole('region', { name: 'Loan' })
  expect(top.compareDocumentPosition(loan) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('the progress bar shows the whole loan as its track and the paid part filled', async () => {
  renderScreen()
  await openScreen()

  const bar = within(screen.getByTestId('debt-review-top')).getByRole('progressbar', { name: '77 of 360 paid' })
  // a visible track on the card: the full width is every payment
  expect(bar.className).toContain('bg-foreground/15')
  // 77 of 360 filled
  // jsdom serializes the percentage to six significant digits, like browsers
  const shift = bar.querySelector<HTMLElement>('[data-slot="progress-indicator"]')?.style.transform.match(/^translateX\((.+)%\)$/)?.[1]
  expect(Number(shift)).toBeCloseTo(-(100 - (77 / 360) * 100), 3)
})

it('hides the progress bar while nothing is paid or left', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, periodsPaid: 0, paymentsLeft: 0 } })))
  renderScreen()
  await openScreen()

  expect(screen.queryByRole('progressbar')).toBeNull()
  expect(screen.getByTestId('debt-review-top')).not.toHaveTextContent('of 0 paid')
})

it('a paid-off debt says so instead of counting payments', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, isPaidOff: 1, paymentsLeft: 0, currentBalance: '0' } })))
  renderScreen()
  await openScreen()

  expect(screen.getByTestId('debt-review-payments-left')).toHaveTextContent('Paid off')
  const top = screen.getByTestId('debt-review-top')
  expect(top).not.toHaveTextContent('Paid off by')
  // unchanged once paid off: the count alone, and what is owed
  expect(top).toHaveTextContent('77 of 77 paid')
  expect(top).not.toHaveTextContent('(')
  expect(top).toHaveTextContent('Owed now $0.00')
})

it('the Loan card shows the payment in force, not the contract\'s', async () => {
  server.use(
    http.get('*/api/v1/debt/get-debt', () =>
      ok({
        ...details,
        rateChanges: [
          { id: 'rc0', date: '2026-10-01', annualRate: '3.4412', payment: '100' },
          { id: 'rc1', date: '2026-11-01', annualRate: '3.6912', payment: '120' },
          { id: 'rc2', date: '2026-12-01', annualRate: '3.9', payment: '140' },
        ],
      }),
    ),
  )
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  expect(within(loan).getByText('Payment').nextElementSibling).toHaveTextContent('$120.00 · Monthly')
})

it('the principal repaid never reads below zero', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, currentBalance: '1300' } })))
  renderScreen()
  await openScreen()

  expect(screen.getByTestId('debt-review-top')).toHaveTextContent('77 of 360 paid ($0.00 of $1,200.00)')
})

it('the Loan card holds the loan\'s figures and nothing to edit', async () => {
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  const figure = (label: string) => within(loan).getByText(label).nextElementSibling
  // the forecast fails here: Planned extra waits for it rather than show a plan-free number
  expect(within(loan).getAllByRole('term').map((dt) => dt.textContent)).toEqual([
    'Balance today', 'Borrowed', 'Payment', 'Next payment', 'Last payment', 'Total paid', 'Interest paid', 'Principal paid', 'Paid extra',
  ])
  // the balance today first, with the rate in force
  expect(figure('Balance today')).toHaveTextContent('$1,090.00 · 0.00%')
  expect(figure('Borrowed')).toHaveTextContent('$1,200.00 · Oct 1, 2026')
  expect(figure('Payment')).toHaveTextContent('$100.00 · Monthly')
  expect(figure('Next payment')).toHaveTextContent('Dec 5, 2026')
  // without the forecast it is the contract's last payment date, with nothing beside it
  expect(figure('Last payment')).toHaveTextContent(/^Jul 5, 2050$/)
  // the payments' sums: 200 = 15.50 + 184.50
  expect(figure('Total paid')).toHaveTextContent('$200.00')
  expect(figure('Interest paid')).toHaveTextContent('$15.50')
  expect(figure('Principal paid')).toHaveTextContent('$184.50')
  expect(figure('Paid extra')).toHaveTextContent('$40.00')
  // the currency shows on every amount
  for (const gone of ['Owed now', 'Left to pay', 'Currency', 'Start date', 'Overpaid', 'Planned overpayment', 'Planned extra']) {
    expect(within(loan).queryByText(gone)).toBeNull()
  }
  expect(within(loan).queryByRole('button')).toBeNull()
})

it('Loan figures break at the separator', async () => {
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  const figure = (label: string) => within(loan).getByText(label).nextElementSibling as HTMLElement
  const parts = (label: string) => [...figure(label).querySelectorAll('span[data-part]')].map((s) => s.textContent)
  // a part's own spaces do not break: the line breaks at " · " first
  expect(parts('Borrowed')).toEqual(['$1,200.00', 'Oct\u00a01,\u00a02026'])
  expect(figure('Borrowed')).toHaveTextContent('$1,200.00 · Oct 1, 2026')
  expect(parts('Balance today')).toEqual(['$1,090.00', '0.00%'])
  expect(parts('Payment')).toEqual(['$100.00', 'Monthly'])
  // a part wider than the card breaks rather than paint past it: nowrap would stop that
  expect(figure('Borrowed').className).toContain('[overflow-wrap:anywhere]')
  expect(figure('Borrowed').querySelector('.whitespace-nowrap')).toBeNull()
  // the line breaks before "·", never after it
  expect(figure('Borrowed').textContent).toBe('$1,200.00 ·\u00a0Oct\u00a01,\u00a02026')
  expect(figure('Borrowed').className).toContain('min-w-0')
})

it('the headline steps its size down to fit', async () => {
  renderScreen()
  await openScreen()

  const headline = screen.getByTestId('debt-review-payments-left')
  expect(headline.tagName).toBe('P')
  expect(headline).toHaveAttribute('data-fit', '0')
  expect(headline.className).toContain('text-3xl')
  expect(headline.className).toContain('leading-tight')
  // a sentence wraps at its words: only a word wider than the card steps the size down
  expect(headline.className).not.toContain('whitespace-nowrap')
  expect(fit.spy).toHaveBeenCalledWith(3, 0, '283 payments left')
})

it('the paid totals count payments up to today, like the other Loan figures; the table keeps the future one', async () => {
  const withFuture: DebtDetailsDto = {
    ...details,
    payments: [{ transactionId: 't3', date: '2026-11-20 00:00:00', amount: '100', interest: '9.45', principal: '90.55', balance: '999.45' }, ...details.payments],
  }
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(withFuture)))
  renderScreen()
  await openScreen()

  // today is pinned to 2026-11-08: the Nov 20 payment has not happened yet
  const loan = screen.getByRole('region', { name: 'Loan' })
  const figure = (label: string) => within(loan).getByText(label).nextElementSibling
  expect(figure('Total paid')).toHaveTextContent('$200.00')
  expect(figure('Interest paid')).toHaveTextContent('$15.50')
  expect(figure('Principal paid')).toHaveTextContent('$184.50')
  expect(screen.getAllByTestId('debt-payment')).toHaveLength(3)
})

it('the paid totals read 0 before the first payment', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, payments: [] })))
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  for (const label of ['Total paid', 'Interest paid', 'Principal paid']) {
    expect(within(loan).getByText(label).nextElementSibling).toHaveTextContent('$0.00')
  }
})

it('Paid extra shows 0 rather than hiding', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, extraPaid: '0' } })))
  renderScreen()
  await openScreen()

  expect(within(screen.getByRole('region', { name: 'Loan' })).getByText('Paid extra').nextElementSibling).toHaveTextContent('$0.00')
})

it('a debt not set up keeps its Loan card: payment, start and currency', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  expect(within(loan).getAllByRole('term').map((dt) => dt.textContent)).toEqual(['Payment', 'Start date', 'Currency'])
  expect(within(loan).getByText('Currency').nextElementSibling).toHaveTextContent('USD')
})

describe('the Overview follows the budget\'s plans', () => {
  const summary = { items: [], budgetId: 'b1', budgetName: 'Family', paymentsLeft: 200, payoffDate: '2043-02-05', overpaymentLeft: '4.25', extraPlanned: '3000' }

  function captureSummary(answer: unknown = summary) {
    const asked: URLSearchParams[] = []
    server.use(
      http.get('*/api/v1/debt/get-debt-forecast', ({ request }) => {
        asked.push(new URL(request.url).searchParams)
        return ok(answer)
      }),
    )
    return asked
  }

  it('payments left, the progress, the payoff and the planned extra come from the forecast of the debt\'s budget', async () => {
    const asked = captureSummary()
    renderScreen()
    useUiStore.getState().openDebtDetails('d1', 'overview')
    const top = await screen.findByTestId('debt-review-top', {}, { timeout: 5000 })

    await waitFor(() => expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('200 payments left'))
    expect(asked).toHaveLength(1)
    expect([...asked[0].keys()]).toEqual(['id'])
    // the principal repaid does not depend on plans
    expect(top).toHaveTextContent('77 of 277 paid ($110.00 of $1,200.00)')
    expect(top).not.toHaveTextContent('Paid off by')
    const loan = screen.getByRole('region', { name: 'Loan' })
    expect(within(loan).getAllByRole('term').map((dt) => dt.textContent)).toEqual([
      'Balance today', 'Borrowed', 'Payment', 'Next payment', 'Last payment', 'Total paid', 'Interest paid', 'Principal paid', 'Paid extra', 'Planned extra',
    ])
    expect(within(loan).getByText('Planned extra').nextElementSibling).toHaveTextContent('$3,000.00')
    // the plans pay the loan off before the contract's date, which stays beside it
    expect(within(loan).getByText('Last payment').nextElementSibling).toHaveTextContent('Feb 5, 2043contract: Jul 5, 2050')
    expect(within(loan).queryByText('Planned overpayment')).toBeNull()
    // loading the figures is no view of the future payments
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.DEBT_FORECAST_VIEW)
  })

  it('Show future payments uses the forecast already loaded, and counts the view', async () => {
    const asked = captureSummary({ ...summary, items: [{ date: '2026-12-05', payment: '400', interest: '9.08', principal: '390.92', balance: '699.08' }] })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    await waitFor(() => expect(screen.getByTestId('debt-review-payments-left')).toHaveTextContent('200 payments left'))

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))
    expect(await screen.findAllByTestId('debt-forecast-payment')).toHaveLength(1)
    expect(asked).toHaveLength(1)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_FORECAST_VIEW)
  })

  it('a forecast that fails leaves the debt\'s own figures', async () => {
    renderScreen()
    await openScreen()

    const top = screen.getByTestId('debt-review-top')
    await waitFor(() => expect(top).toHaveTextContent('77 of 360 paid ($110.00 of $1,200.00)'))
    expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('283 payments left')
    expect(within(screen.getByRole('region', { name: 'Loan' })).queryByText('Planned extra')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  // TanStack keeps the last answer when a refetch fails: those figures may predate a plan change
  it('a refetch that fails drops the forecast loaded earlier for the debt\'s own figures', async () => {
    captureSummary()
    const { queryClient } = renderScreenWithClient()
    await openScreen()
    const top = screen.getByTestId('debt-review-top')
    await waitFor(() => expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('200 payments left'))

    server.use(http.get('*/api/v1/debt/get-debt-forecast', () => HttpResponse.json({ success: false, message: 'Boom', code: 0, errors: {} }, { status: 400 })))
    await queryClient.invalidateQueries({ queryKey: queryKeys.debtForecast('d1') })

    await waitFor(() => expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('283 payments left'))
    expect(within(screen.getByRole('region', { name: 'Loan' })).queryByText('Planned extra')).toBeNull()
  })

  it('Planned extra waits for the forecast to answer', async () => {
    let answer: () => void = () => {}
    const answered = new Promise<void>((resolve) => {
      answer = resolve
    })
    server.use(
      http.get('*/api/v1/debt/get-debt-forecast', async () => {
        await answered
        return ok({ ...summary, extraPlanned: '0' })
      }),
    )
    renderScreen()
    await openScreen()

    const loan = screen.getByRole('region', { name: 'Loan' })
    expect(within(loan).getByText('Paid extra')).toBeInTheDocument()
    expect(within(loan).queryByText('Planned extra')).toBeNull()
    answer()
    // with no plans it is 0, shown like Paid extra
    await waitFor(() => expect(within(loan).getByText('Planned extra').nextElementSibling).toHaveTextContent('$0.00'))
  })

  it('a paid-off debt or one not set up asks for no forecast', async () => {
    const asked = captureSummary()
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, isPaidOff: 1 } })))
    const { unmount } = renderScreen()
    await openScreen()
    unmount()
    useUiStore.setState({ debtDetailsId: null })
    server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
    renderScreen()
    await openScreen()

    expect(asked).toHaveLength(0)
  })
})

it('a debt not set up shows its start date in the Loan card, or that it counts from the first payment', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...notSetUp, item: { ...notSetUp.item, startDate: '2026-03-01' } })))
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  expect(within(loan).getByText('Start date').nextElementSibling).toHaveTextContent('Mar 1, 2026')
  expect(within(loan).queryByText('Borrowed')).toBeNull()
})

it('a debt not set up without a start date counts from the first payment', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  renderScreen()
  await openScreen()

  const loan = screen.getByRole('region', { name: 'Loan' })
  expect(within(loan).getByText('Start date').nextElementSibling).toHaveTextContent('From the first payment')
})

describe('a guest reads the debt without changing it', () => {
  const guestView: DebtDetailsDto = {
    ...details,
    item: { ...details.item, canEdit: 0 },
    snapshots: [...details.snapshots, { id: 's1', isOrigin: 0, computedBalance: '1100', asOf: '2026-11-06', balance: '1090', payment: '100', schedule: 'monthly', lastPaymentDate: '2027-11-05' }],
  }

  beforeEach(() => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok(guestView)))
  })

  it('has no Settings or Danger zone tab', async () => {
    renderScreen()
    await openScreen()

    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview', 'Balance'])
  })

  it('the Balance tab shows the history with no reconcile form and nothing to delete', async () => {
    const user = userEvent.setup()
    renderScreen()
    await openScreen()

    await user.click(screen.getByRole('tab', { name: 'Balance' }))
    expect(await screen.findAllByTestId('debt-reconciliation')).toHaveLength(2)
    expect(screen.queryByLabelText('Statement balance')).toBeNull()
    expect(screen.queryByRole('button', { name: /^Delete/ })).toBeNull()
  })

  it('opened on Settings, it shows the Overview and loads no form', async () => {
    let loads = 0
    server.use(http.get('*/api/v1/debt/get-debt', () => {
      loads++
      return ok(guestView)
    }))
    renderScreen()
    useUiStore.getState().openDebtDetails('d1', 'settings')
    expect(await screen.findByTestId('debt-review-top', {}, { timeout: 5000 })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true')
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(loads).toBe(1)
  })

  it('a debt not set up offers a guest no Finish setup', async () => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...notSetUp, item: { ...notSetUp.item, canEdit: 0 } })))
    renderScreen()
    await openScreen()

    expect(screen.getByText('Paid so far')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Finish setup' })).toBeNull()
  })
})

it('the Overview does not list which payments count', async () => {
  renderScreen()
  await openScreen()

  expect(screen.queryByRole('group', { name: 'Which payments count' })).toBeNull()
})

it('shows interest, principal and the balance left after each payment, newest first', async () => {
  renderScreen()
  await openScreen()

  expect(screen.getByRole('columnheader', { name: 'Interest' })).toBeInTheDocument()
  expect(screen.getByRole('columnheader', { name: 'Principal' })).toBeInTheDocument()
  expect(screen.getByRole('columnheader', { name: 'Balance' })).toBeInTheDocument()
  const rows = screen.getAllByTestId('debt-payment')
  expect(rows).toHaveLength(2)
  expect(within(rows[0]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Nov 5, 2026', '100.00', '10.00', '90.00', '1,090.00'])
  expect(within(rows[1]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Oct 5, 2026', '100.00', '5.50', '94.50', '1,180.00'])
})

it('not-set-up debt shows Finish setup and no balance', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  renderScreen()
  await openScreen()

  const top = screen.getByTestId('debt-review-top')
  expect(top).toHaveTextContent('Paid so far')
  expect(top).toHaveTextContent('$150.50')
  const paidSoFar = within(top).getByText('$150.50')
  expect(paidSoFar).toHaveAttribute('data-fit', '0')
  expect(paidSoFar.className).toContain('text-3xl')
  expect(paidSoFar.className).toContain('whitespace-nowrap')
  expect(within(top).getByRole('button', { name: 'Finish setup' })).toBeInTheDocument()
  expect(top).toHaveTextContent("Add the amount borrowed and the loan's dates to see payments left")
  expect(screen.queryByText(/\d+ payments? left/)).toBeNull()
  expect(screen.queryByText(/Owed now/)).toBeNull()
  expect(screen.queryByRole('progressbar')).toBeNull()
  // the payments carry no split before the terms exist
  expect(screen.queryByRole('columnheader', { name: 'Interest' })).toBeNull()
  expect(screen.queryByRole('columnheader', { name: 'Balance' })).toBeNull()
  expect(within(screen.getAllByTestId('debt-payment')[0]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Nov 5, 2026', '100.00'])
  // no terms, no projection
  expect(screen.queryByRole('button', { name: 'Show future payments' })).toBeNull()
})

describe('the payments table fits a phone', () => {
  const paymentsTable = () => within(screen.getByRole('region', { name: /^Payments/ })).getByRole('table')

  it('names the currency once in the Payments heading', async () => {
    renderScreen()
    await openScreen()

    expect(screen.getByRole('heading', { name: /Payments\s*·\s*\$/ })).toBeInTheDocument()
    for (const row of screen.getAllByTestId('debt-payment')) {
      expect(row.textContent).not.toContain('$')
    }
  })

  it('a currency with no symbol is named by its code', async () => {
    server.use(http.get('*/api/v1/currency/get-currency-list', () => ok({ items: [{ ...fixtureUsd, symbol: '' }] })))
    renderScreen()
    await openScreen()

    expect(await screen.findByRole('heading', { name: /Payments\s*·\s*USD/ })).toBeInTheDocument()
  })

  it('stacks dates over amounts when the table is narrow', async () => {
    fit.level = 2
    renderScreen()
    await openScreen()

    const table = paymentsTable()
    expect(table.parentElement).toHaveAttribute('data-fit', '2')
    expect(table.parentElement?.className).toContain('overflow-x-auto')
    expect(within(table).queryByRole('columnheader', { name: 'Date' })).toBeNull()
    expect(within(table).getAllByRole('columnheader').map((c) => c.textContent)).toEqual(['Payment', 'Interest', 'Principal', 'Balance'])
    const rows = screen.getAllByTestId('debt-payment')
    expect(rows).toHaveLength(2)
    for (const row of rows) {
      // the date heads its entry, not the Payment column
      expect(within(row).queryByRole('cell')).toBeNull()
      const date = within(row).getByRole('rowheader')
      expect(date).toHaveAttribute('scope', 'row')
      expect(date).toHaveAttribute('colSpan', '4')
      expect(date.className).toContain('font-normal')
      expect(date.className).toContain('text-left')
      const amounts = row.nextElementSibling as HTMLElement
      expect(amounts).toHaveAttribute('data-testid', 'debt-payment-amounts')
      expect(within(amounts).getAllByRole('cell')).toHaveLength(4)
      expect(amounts.className).not.toContain('border-t')
    }
    expect(within(rows[0]).getByRole('rowheader')).toHaveTextContent(/^Nov 5, 2026$/)
    // level 2 writes whole units: an amount under a thousand stays exact
    expect(within(rows[0].nextElementSibling as HTMLElement).getAllByRole('cell').map((c) => c.textContent)).toEqual(['100.00', '10.00', '90.00', '1,090'])
    expect(within(rows[0].nextElementSibling as HTMLElement).getAllByRole('cell')[3]).toHaveAttribute('title', '1,090.00')
    expect(within(rows[0].nextElementSibling as HTMLElement).getAllByRole('cell')[0]).not.toHaveAttribute('title')
  })

  it('stacked, a debt not set up spans one column', async () => {
    fit.level = 2
    server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
    renderScreen()
    await openScreen()

    expect(within(paymentsTable()).queryByRole('columnheader', { name: 'Date' })).toBeNull()
    for (const row of screen.getAllByTestId('debt-payment')) {
      expect(within(row).getByRole('rowheader')).toHaveAttribute('colSpan', '1')
      expect(within(row.nextElementSibling as HTMLElement).getAllByRole('cell')).toHaveLength(1)
    }
    expect(within(screen.getAllByTestId('debt-payment-amounts')[1]).getByRole('cell')).toHaveTextContent(/^50\.50$/)
  })

  it('level 3 shortens and keeps the exact amount in a title', async () => {
    fit.level = 3
    server.use(
      http.get('*/api/v1/debt/get-debt', () =>
        ok({ ...details, payments: [{ ...details.payments[0], balance: '4321098765.43' }, details.payments[1]] }),
      ),
    )
    renderScreen()
    await openScreen()

    const cells = within(screen.getAllByTestId('debt-payment-amounts')[0]).getAllByRole('cell')
    expect(cells[3]).toHaveTextContent(/^4\.3B$/)
    expect(cells[3]).toHaveAttribute('title', '4,321,098,765.43')
    expect(cells[0]).toHaveTextContent(/^100\.00$/)
    expect(cells[0]).not.toHaveAttribute('title')
  })
})

it('Paid so far counts only payments dated up to today; the list keeps the future one', async () => {
  const withFuture: DebtDetailsDto = {
    ...notSetUp,
    payments: [{ transactionId: 't3', date: '2026-11-20 00:00:00', amount: '70', interest: '0', principal: '70', balance: '' }, ...notSetUp.payments],
  }
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(withFuture)))
  renderScreen()
  await openScreen()

  // today is pinned to 2026-11-08: the Nov 20 payment has not happened yet
  expect(screen.getByTestId('debt-review-top')).toHaveTextContent('$150.50')
  expect(screen.getAllByTestId('debt-payment')).toHaveLength(3)
})

it('Finish setup switches to Settings with the amount borrowed focused', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()

  await user.click(within(screen.getByTestId('debt-review-top')).getByRole('button', { name: 'Finish setup' }))

  expect(screen.getByRole('tab', { name: 'Settings' })).toHaveAttribute('aria-selected', 'true')
  await waitFor(() => expect(screen.getByLabelText('Amount borrowed')).toHaveFocus())
})

it('Finish setup after a visit to Settings focuses the amount borrowed of the reloaded form', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)
  await user.click(screen.getByRole('tab', { name: 'Overview' }))

  await user.click(within(screen.getByTestId('debt-review-top')).getByRole('button', { name: 'Finish setup' }))

  await waitFor(() => expect(screen.getByLabelText('Amount borrowed')).toHaveFocus())
  // still there once the reload has landed
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(screen.getByLabelText('Amount borrowed')).toHaveFocus()
})

it('opened for Finish setup, the screen starts on Settings', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  renderScreen()
  await openScreen('settings')

  expect(screen.getByRole('tab', { name: 'Settings' })).toHaveAttribute('aria-selected', 'true')
  await waitFor(() => expect(screen.getByLabelText('Amount borrowed')).toHaveFocus())
})

it('saving the terms of a debt not set up finishes its setup and goes back to the Overview', async () => {
  let setUp = false
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(setUp ? { ...details, item: { ...details.item, paymentsLeft: 12, periodsPaid: 0 } } : notSetUp)))
  const bodies = captureUpdate(() => {
    setUp = true
    return { ...wireDebt, balance: '600' }
  })
  const user = userEvent.setup()
  renderScreen()
  await openScreen()

  await user.click(within(screen.getByTestId('debt-review-top')).getByRole('button', { name: 'Finish setup' }))
  await user.type(await screen.findByLabelText('Amount borrowed'), '1200')
  await user.click(screen.getByRole('button', { name: 'Start date' }))
  await user.click(await screen.findByRole('button', { name: /November 1st, 2026/ }))
  await user.click(screen.getByRole('button', { name: 'Last payment date' }))
  await user.click(await screen.findByRole('button', { name: /November 15th, 2026/ }))
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).toMatchObject({
    id: 'd1', amountBorrowed: '1200', startDate: '2026-11-01', payment: '100', schedule: 'monthly', lastPaymentDate: '2026-11-15',
  })
  expect(vi.mocked(trackEvent).mock.calls.filter(([event]) => event === METRICS.DEBT_FINISH_SETUP)).toHaveLength(1)
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.DEBT_UPDATE)
  expect(await screen.findByText('12 payments left')).toBeInTheDocument()
  expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true')
})

it('Settings loads the debt afresh: a fact corrected on another device shows', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  // corrected elsewhere since the screen loaded
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, amountBorrowed: '1500' } })))

  await openSettings(user)

  expect(await screen.findByLabelText('Amount borrowed')).toHaveValue('1500')
})

it('a save after an earlier one starts from the debt as saved, so the earlier terms are not sent again', async () => {
  let current = details.item
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: current })))
  const bodies = captureUpdate((body) => {
    current = body.amountBorrowed ? { ...current, amountBorrowed: '1500' } : { ...current, payment: body.payment as string }
    return current
  })
  const user = userEvent.setup()
  renderScreen()
  await openScreen()

  await openSettings(user)
  const borrowed = screen.getByLabelText('Amount borrowed')
  await user.clear(borrowed)
  await user.type(borrowed, '1500')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(bodies).toHaveLength(1))
  await waitFor(() => expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true'))

  await openSettings(user)
  await waitFor(() => expect(screen.getByLabelText('Amount borrowed')).toHaveValue('1500'))
  const payment = screen.getByLabelText('Payment')
  await user.clear(payment)
  await user.type(payment, '120')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toMatchObject({ amountBorrowed: '1500', payment: '120' })
  expect(bodies[1]).not.toHaveProperty('balance')
})

it('edits survive a look at the Overview and back', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)

  const payment = screen.getByLabelText('Payment')
  await user.clear(payment)
  await user.type(payment, '120')
  await user.click(screen.getByRole('tab', { name: 'Overview' }))
  await user.click(screen.getByRole('tab', { name: 'Settings' }))

  expect(screen.getByLabelText('Payment')).toHaveValue('120')
})

it('the Danger zone tab holds Mark as paid off and Delete, each with what it does; Settings ends at Save', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)

  const settings = screen.getByRole('tabpanel', { name: 'Settings' })
  expect(within(settings).getByRole('button', { name: 'Save' })).toBeInTheDocument()
  expect(within(settings).queryByRole('button', { name: 'Delete' })).toBeNull()
  expect(within(settings).queryByRole('button', { name: 'Mark as paid off' })).toBeNull()
  expect(within(settings).queryByText('Danger zone')).toBeNull()

  const zone = await openDanger(user)
  const paidOff = within(zone).getByRole('button', { name: 'Mark as paid off' })
  const del = within(zone).getByRole('button', { name: 'Delete' })
  expect(paidOff.compareDocumentPosition(del) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(zone).toHaveTextContent("Sets what's owed to 0 and stops counting down the payments.")
  expect(zone).toHaveTextContent('Removes the debt and its history. Your transactions are not changed.')
})

it('Danger zone hides Mark as paid off while not set up', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const zone = await openDanger(user)

  expect(within(zone).queryByRole('button', { name: 'Mark as paid off' })).toBeNull()
  expect(within(zone).queryByText("Sets what's owed to 0 and stops counting down the payments.")).toBeNull()
  expect(within(zone).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
})

it('Danger zone hides Mark as paid off once the debt is paid off', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, isPaidOff: 1, status: 'paid_off', endedAt: '2026-11-07', canEdit: 1 } })))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const zone = await openDanger(user)

  expect(within(zone).queryByRole('button', { name: 'Mark as paid off' })).toBeNull()
})

it('marking a debt paid off asks first, then posts', async () => {
  let called = 0
  server.use(http.post('*/api/v1/debt/mark-debt-paid-off', () => { called++; return ok(wireDebt) }))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const zone = await openDanger(user)

  await user.click(within(zone).getByRole('button', { name: 'Mark as paid off' }))
  expect(called).toBe(0)
  const dialog = await screen.findByRole('dialog', { name: 'Mark as paid off?' })
  await user.click(within(dialog).getByRole('button', { name: 'Mark as paid off' }))

  await waitFor(() => expect(called).toBe(1))
})

it('after Mark as paid off, Settings starts from the paid-off debt, so a later edit sends no balance', async () => {
  let current = details.item
  server.use(
    http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: current })),
    http.post('*/api/v1/debt/mark-debt-paid-off', () => {
      current = { ...current, currentBalance: '0', isPaidOff: 1, paymentsLeft: 0 }
      return ok(current)
    }),
  )
  const bodies = captureUpdate(() => current)
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)

  await user.click(within(await openDanger(user)).getByRole('button', { name: 'Mark as paid off' }))
  await user.click(within(await screen.findByRole('dialog', { name: 'Mark as paid off?' })).getByRole('button', { name: 'Mark as paid off' }))
  // back on the Overview, like a save
  await waitFor(() => expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute('aria-selected', 'true'))

  await openSettings(user)
  await waitFor(() => expect(screen.getByLabelText('Payment')).toHaveValue('100'))
  const payment = screen.getByLabelText('Payment')
  await user.clear(payment)
  await user.type(payment, '120')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).toMatchObject({ amountBorrowed: '1200', payment: '120' })
  expect(bodies[0]).not.toHaveProperty('balance')
})

it('Settings shows a loader, not just its buttons, while the debt loads', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  let release: () => void = () => {}
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  server.use(
    http.get('*/api/v1/debt/get-debt', async () => {
      await gate
      return ok(details)
    }),
  )

  await user.click(screen.getByRole('tab', { name: 'Settings' }))

  const panel = screen.getByRole('tabpanel', { name: 'Settings' })
  expect(within(panel).getByRole('status')).toBeInTheDocument()
  expect(within(panel).queryByRole('button', { name: 'Save' })).toBeNull()
  release()
  expect(await within(panel).findByLabelText('Amount borrowed')).toBeInTheDocument()
  expect(within(panel).queryByRole('status')).toBeNull()
  expect(within(panel).getByRole('button', { name: 'Save' })).toBeInTheDocument()
})

// the form of the previous visit is not editable while its replacement loads: an edit made then
// would mark it dirty, drop the fresh debt and send the old loan facts back
it('a second visit to Settings shows the loader, not the previous form, while the debt reloads', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)
  await user.click(screen.getByRole('tab', { name: 'Overview' }))
  let release: () => void = () => {}
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  server.use(
    http.get('*/api/v1/debt/get-debt', async () => {
      await gate
      return ok({ ...details, item: { ...details.item, amountBorrowed: '1500' } })
    }),
  )

  await user.click(screen.getByRole('tab', { name: 'Settings' }))

  const panel = screen.getByRole('tabpanel', { name: 'Settings' })
  expect(within(panel).getByRole('status')).toBeInTheDocument()
  expect(within(panel).queryByLabelText('Amount borrowed')).toBeNull()
  release()
  expect(await within(panel).findByLabelText('Amount borrowed')).toHaveValue('1500')
})

it('a reload of Settings that fails hides the form it would replace, so stale facts cannot be saved', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await openSettings(user)
  await user.click(screen.getByRole('tab', { name: 'Overview' }))
  server.use(
    http.get('*/api/v1/debt/get-debt', () =>
      HttpResponse.json({ success: false, message: 'Something went wrong', code: 0, errors: {} }, { status: 400 }),
    ),
  )

  await user.click(screen.getByRole('tab', { name: 'Settings' }))

  expect(await screen.findByText('Something went wrong')).toBeInTheDocument()
  const panel = screen.getByRole('tabpanel', { name: 'Settings' })
  expect(within(panel).queryByLabelText('Amount borrowed')).toBeNull()
})

it('a delete the server accepts closes the screen without a second question', async () => {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/debt/delete-debt', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  await user.click(within(await openDanger(user)).getByRole('button', { name: 'Delete' }))
  const confirm = await screen.findByRole('dialog', { name: 'Delete this debt?' })
  // a debt has one budget, and the payments, a partner's included, stay as they are
  expect(confirm).toHaveTextContent('The debt and its history are deleted. The plans and transactions of its category or envelope are not changed.')
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

  await waitFor(() => expect(useUiStore.getState().debtDetailsId).toBeNull())
  expect(bodies).toEqual([{ id: 'd1' }])
})

it('a debt that fails to load says why instead of showing an empty screen', async () => {
  server.use(
    http.get('*/api/v1/debt/get-debt', () =>
      HttpResponse.json({ success: false, message: 'Debt not found', code: 0, errors: {} }, { status: 404 }),
    ),
  )
  renderScreen()
  useUiStore.getState().openDebtDetails('d1')
  expect(await screen.findByRole('alert')).toHaveTextContent('Debt not found')
})

it('the review screen is full screen on a phone', async () => {
  mockMatchMedia(true)
  const { baseElement } = renderScreen()
  await openScreen()

  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('h-dvh')
  expect(content?.className).toContain('w-screen')
  expect(baseElement.querySelector('[data-slot="drawer-content"]')).toBeNull()
})

it('the review screen is a large centred dialog on a desktop, not a full page', async () => {
  const { baseElement } = renderScreen()
  await openScreen()

  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  // as wide as its content column, not most of the screen
  expect(content?.className).toContain('sm:max-w-[min(90vw,52rem)]')
  expect(content?.className).toContain('h-[90vh]')
  expect(content?.className).toContain('overflow-hidden')
  expect(content?.className).not.toContain('h-dvh')
})

describe('the header and the tabs are one block above the scrolling content', () => {
  it.each([
    ['desktop', false],
    ['phone', true],
  ])('on a %s the tab bar sits in the opaque, bordered header block, outside the scrolling body', async (_, phone) => {
    mockMatchMedia(phone)
    const { baseElement } = renderScreen()
    await openScreen()

    const tablist = screen.getByRole('tablist')
    const block = baseElement.querySelector('[data-slot="dialog-sticky-header"]')
    const body = baseElement.querySelector('[data-slot="dialog-body"]')
    expect(block).not.toBeNull()
    expect(block).toContainElement(screen.getByRole('heading', { name: 'Car loan' }))
    expect(block).toContainElement(tablist)
    expect(body).not.toContainElement(tablist)
    expect(block?.className).toContain('border-b')
    expect(block?.className).toContain('bg-popover')
    expect(block?.className).toContain('shrink-0')
  })

  it('every tab carries its own underline on the block border, as wide as its label', async () => {
    renderScreen()
    await openScreen()

    // the list hugs its triggers and lines them up at the bottom: no fixed
    // height for a taller trigger to overflow
    const tablist = screen.getByRole('tablist')
    expect(tablist.className).toContain('items-end')
    expect(tablist.className).toContain('h-auto')
    expect(tablist.className).not.toMatch(/(^|\s)border-b(\s|$)/)
    for (const tab of screen.getAllByRole('tab')) {
      // the 2px rule overlaps the block's 1px border; no side padding widens it
      expect(tab.className).toContain('-mb-px')
      expect(tab.className).toContain('border-b-2')
      expect(tab.className).toContain('px-0')
      expect(tab.className).toContain('h-auto')
      expect(tab.className).toContain('after:hidden')
    }
  })
})

describe('future payments', () => {
  const forecast = {
    items: [
      { date: '2026-12-05', payment: '400', interest: '9.08', principal: '390.92', balance: '699.08' },
      { date: '2027-01-05', payment: '100', interest: '5.83', principal: '94.17', balance: '604.91' },
    ],
    budgetId: 'b1',
    budgetName: 'Family',
    paymentsLeft: 283,
    payoffDate: '2050-07-05',
    overpaymentLeft: '10',
    extraPlanned: '0',
  }

  function captureForecast(answer: unknown = forecast) {
    const asked: URLSearchParams[] = []
    server.use(
      http.get('*/api/v1/debt/get-debt-forecast', ({ request }) => {
        asked.push(new URL(request.url).searchParams)
        return ok(answer)
      }),
    )
    return asked
  }

  it('Show future payments loads the forecast into the top of the payments table, with its plan named', async () => {
    const asked = captureForecast()
    const user = userEvent.setup()
    renderScreen()
    useUiStore.getState().openDebtDetails('d1', 'overview')
    await screen.findByTestId('debt-review-top', {}, { timeout: 5000 })
    // the Overview's figures load it on open; the list stays closed
    await waitFor(() => expect(asked).toHaveLength(1))
    expect(screen.queryByTestId('debt-forecast-payment')).toBeNull()

    const show = screen.getByRole('button', { name: 'Show future payments' })
    expect(show).toHaveAttribute('aria-expanded', 'false')
    await user.click(show)

    const rows = await screen.findAllByTestId('debt-forecast-payment')
    expect(asked).toHaveLength(1)
    expect(asked[0].get('id')).toBe('d1')
    // one table, newest first: the latest projected payment on top, down to
    // the next due, a Recorded line, then the booked payments
    expect(screen.getAllByRole('table')).toHaveLength(1)
    expect(screen.queryByRole('heading', { name: 'Future payments' })).toBeNull()
    expect(within(rows[0]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Jan 5, 2027', '100.00', '5.83', '94.17', '604.91'])
    expect(within(rows[1]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Dec 5, 2026', '400.00', '9.08', '390.92', '699.08'])
    const today = screen.getByTestId('debt-payments-recorded')
    expect(today).toHaveTextContent('Recorded')
    const booked = screen.getAllByTestId('debt-payment')
    expect(rows[1].compareDocumentPosition(today) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(today.compareDocumentPosition(booked[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    // projected rows read apart from the booked ones
    expect(rows[0].className).toContain('italic')
    expect(rows[0].className).toContain('text-muted-foreground')
    expect(booked[0].className).not.toContain('italic')
    // the toggle and the note sit above the table, next to the heading
    const note = screen.getByText('Includes extra payments planned in Family')
    const table = screen.getByRole('table')
    expect(note.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Hide future payments' }).compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_FORECAST_VIEW)

    const hide = screen.getByRole('button', { name: 'Hide future payments' })
    expect(hide).toHaveAttribute('aria-expanded', 'true')
    await user.click(hide)
    expect(screen.queryByTestId('debt-forecast-payment')).toBeNull()
    expect(screen.queryByTestId('debt-payments-recorded')).toBeNull()
    expect(screen.queryByText('Includes extra payments planned in Family')).toBeNull()
    expect(screen.getByRole('button', { name: 'Show future payments' })).toBeInTheDocument()
  })

  it('a long forecast shows its payoff end and the payments nearest today, the middle behind "Show N more payments"', async () => {
    const items = Array.from({ length: 30 }, (_, i) => {
      const d = new Date(Date.UTC(2026, 11 + i, 5)).toISOString().slice(0, 10)
      return { date: d, payment: '100', interest: '1', principal: '99', balance: String(3000 - 99 * (i + 1)) }
    })
    captureForecast({ ...forecast, items, budgetId: '', budgetName: '' })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))

    const rows = await screen.findAllByTestId('debt-forecast-payment')
    // 3 at the payoff end, then the 12 nearest today
    expect(rows).toHaveLength(15)
    expect(rows[0]).toHaveTextContent('May 5, 2029')
    expect(rows[2]).toHaveTextContent('Mar 5, 2029')
    expect(rows[3]).toHaveTextContent('Nov 5, 2027')
    expect(rows[14]).toHaveTextContent('Dec 5, 2026')
    const more = screen.getByRole('button', { name: 'Show 15 more payments' })
    expect(rows[2].compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    await user.click(more)
    expect(screen.getAllByTestId('debt-forecast-payment')).toHaveLength(30)
    expect(screen.queryByRole('button', { name: /more payments/ })).toBeNull()
  })

  it('stacked, the Recorded and Show more rows span the amount columns; unfolding changes the fit key', async () => {
    fit.level = 2
    const items = Array.from({ length: 30 }, (_, i) => {
      const d = new Date(Date.UTC(2026, 11 + i, 5)).toISOString().slice(0, 10)
      // a folded-away row with a wider amount than the rest
      return { date: d, payment: i === 20 ? '123456.78' : '100', interest: '1', principal: '99', balance: String(3000 - 99 * (i + 1)) }
    })
    captureForecast({ ...forecast, items, budgetId: '', budgetName: '' })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))
    await screen.findAllByTestId('debt-forecast-payment')
    expect(within(screen.getByTestId('debt-payments-recorded')).getByRole('cell')).toHaveAttribute('colSpan', '4')
    const more = screen.getByRole('button', { name: 'Show 15 more payments' })
    expect(more.closest('td')).toHaveAttribute('colSpan', '4')
    const projected = screen.getAllByTestId('debt-forecast-payment')[0]
    expect(projected.className).toContain('italic')
    expect(projected.nextElementSibling?.className).toContain('italic')
    expect(projected.nextElementSibling?.className).toContain('text-muted-foreground')

    const keys = () => fit.spy.mock.calls.filter(([count, , key]) => count === DEBT_FIT_LEVELS && String(key).includes('Dec 5, 2026')).map(([, , key]) => String(key))
    const before = keys().at(-1)
    expect(before).not.toContain('123,456.78')
    await user.click(more)
    const after = keys().at(-1)
    expect(after).not.toBe(before)
    expect(after).toContain('123,456.78')
  })

  it('each opening counts once; the list shares the Overview\'s forecast, refetched when a plan changes', async () => {
    const asked = captureForecast()
    const user = userEvent.setup()
    const { queryClient } = renderScreenWithClient()
    await openScreen()
    await waitFor(() => expect(asked).toHaveLength(1))

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))
    await screen.findAllByTestId('debt-forecast-payment')
    expect(asked).toHaveLength(1)
    expect(vi.mocked(trackEvent).mock.calls.filter(([m]) => m === METRICS.DEBT_FORECAST_VIEW)).toHaveLength(1)

    // a plan saved elsewhere invalidates it: refetched, not counted again
    await queryClient.invalidateQueries({ queryKey: queryKeys.debtForecast('d1') })
    await waitFor(() => expect(asked).toHaveLength(2))
    expect(vi.mocked(trackEvent).mock.calls.filter(([m]) => m === METRICS.DEBT_FORECAST_VIEW)).toHaveLength(1)

    // hidden and shown again: a new view of the same, current forecast
    await user.click(screen.getByRole('button', { name: 'Hide future payments' }))
    await user.click(screen.getByRole('button', { name: 'Show future payments' }))
    await screen.findAllByTestId('debt-forecast-payment')
    expect(asked).toHaveLength(2)
    expect(vi.mocked(trackEvent).mock.calls.filter(([m]) => m === METRICS.DEBT_FORECAST_VIEW)).toHaveLength(2)
  })

  it('a projected payment dated before today is marked overdue', async () => {
    captureForecast({
      ...forecast,
      items: [{ date: '2026-11-05', payment: '100', interest: '9.08', principal: '90.92', balance: '999.08' }, ...forecast.items],
    })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))

    const rows = await screen.findAllByTestId('debt-forecast-payment')
    // today is pinned to 2026-11-08; the overdue due is the one nearest the Recorded line
    expect(within(rows[2]).getAllByRole('cell')[0]).toHaveTextContent('Nov 5, 2026overdue')
    expect(within(rows[1]).getAllByRole('cell')[0]).toHaveTextContent(/^Dec 5, 2026$/)
  })

  it('says when only the regular payments count', async () => {
    captureForecast({ ...forecast, budgetId: '', budgetName: '' })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()

    await user.click(screen.getByRole('button', { name: 'Show future payments' }))

    await screen.findAllByTestId('debt-forecast-payment')
    expect(screen.getByText('Regular payments only')).toBeInTheDocument()
  })

  it('a paid-off debt offers no future payments', async () => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, isPaidOff: 1 } })))
    renderScreen()
    await openScreen()

    expect(screen.queryByRole('button', { name: 'Show future payments' })).toBeNull()
  })
})

const withStatement: DebtDetailsDto = {
  ...details,
  item: { ...details.item, balance: '1000', currentBalance: '990' },
  snapshots: [
    details.snapshots[0],
    { id: 's1', isOrigin: 0, computedBalance: '1120', asOf: '2026-10-31', balance: '1000', payment: '100', schedule: 'monthly', lastPaymentDate: '2050-07-05' },
  ],
}

async function openBalance(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('tab', { name: 'Balance' }))
  return screen.getByRole('tabpanel', { name: 'Balance' })
}

it('a debt not set up has no Balance tab', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(notSetUp)))
  renderScreen()
  await openScreen()
  expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Overview', 'Settings', 'Danger zone'])
})

it('the Balance tab is one card: balance today, a hint with the button, and the table with the origin first', async () => {
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(withStatement)))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)

  const card = within(panel).getByTestId('debt-balance-card')
  expect(within(card).getByTestId('debt-balance-summary')).toHaveTextContent('$990.00')
  expect(within(card).getByTestId('debt-balance-hint')).toHaveTextContent('Compare it with your bank statement.')
  expect(within(card).getByRole('button', { name: 'Add a statement' })).toBeInTheDocument()
  expect(within(card).getByTestId('debt-balance-hint')).not.toContainElement(within(card).getByRole('button', { name: 'Add a statement' }))
  expect(within(card).getAllByTestId('debt-reconciliation')).toHaveLength(2)
  const rows = within(panel).getAllByTestId('debt-reconciliation')
  expect(rows[0]).toHaveTextContent('Oct 1, 2026')
  expect(rows[0]).toHaveTextContent('Amount borrowed')
  expect(within(rows[0]).queryByRole('button')).toBeNull()
  expect(within(rows[1]).getAllByRole('cell').map((c) => c.textContent)).toEqual(['Oct 31, 2026', '1,000.00', '1,120.00', '\u2212120.00', ''])
})

it('the statements table values, dashes included, align like their headers', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)
  const headers = within(panel).getAllByRole('columnheader')
  const rows = within(panel).getAllByTestId('debt-reconciliation')
  const origin = within(rows[0]).getAllByRole('cell')
  for (const i of [1, 2, 3]) {
    expect(origin[i].className).toContain('text-right')
    expect(headers[i].className).toContain('text-right')
    expect(origin[i].className).toContain('pl-2')
    expect(headers[i].className).toContain('pl-2')
  }
})

it('a return-by-a-date debt has its own short hint', async () => {
  const user = userEvent.setup()
  server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...withStatement, item: { ...withStatement.item, schedule: 'none' } })))
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)
  expect(within(panel).getByTestId('debt-balance-hint')).toHaveTextContent('Compare it with what you agreed.')
})

it('the form opens inside the card and Cancel collapses it', async () => {
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)
  expect(within(panel).queryByLabelText('Statement balance')).toBeNull()
  await user.click(within(panel).getByRole('button', { name: 'Add a statement' }))
  expect(within(within(panel).getByTestId('debt-balance-card')).getByLabelText('Statement balance')).toBeInTheDocument()
  await user.click(within(panel).getByRole('button', { name: 'Cancel' }))
  expect(within(panel).queryByLabelText('Statement balance')).toBeNull()
})

it('reconciling sends the statement balance and date and fires DEBT_RECONCILE', async () => {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/debt/reconcile-debt', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      return ok({ ...details.item, currentBalance: '950' })
    }),
  )
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)

  await user.click(within(panel).getByRole('button', { name: 'Add a statement' }))
  await user.type(within(panel).getByLabelText('Statement balance'), '1 050')
  await user.click(within(panel).getByRole('button', { name: 'Statement date' }))
  await user.click(await screen.findByRole('button', { name: /November 2nd, 2026/ }))
  await user.click(within(panel).getByRole('button', { name: 'Reconcile' }))

  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).toEqual({ id: 'd1', balance: '1050', balanceDate: '2026-11-02' })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_RECONCILE)
  await waitFor(() => expect(within(panel).queryByLabelText('Statement balance')).toBeNull())
  expect(within(panel).getByRole('button', { name: 'Add a statement' })).toBeInTheDocument()
})

it('the statement date defaults to today and the calendar offers nothing up to the start date or after today', async () => {
  let called = false
  server.use(
    http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, startDate: '2026-11-05' } })),
    http.post('*/api/v1/debt/reconcile-debt', () => { called = true; return ok(details.item) }),
  )
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)

  await user.click(within(panel).getByRole('button', { name: 'Add a statement' }))
  expect(within(panel).getByRole('button', { name: 'Statement date' })).toHaveTextContent('Nov 8, 2026')
  await user.click(within(panel).getByRole('button', { name: 'Reconcile' }))
  expect(await within(panel).findByText('Required field')).toBeInTheDocument()
  await user.click(within(panel).getByRole('button', { name: 'Statement date' }))
  expect(await screen.findByRole('button', { name: /November 5th, 2026/ })).toBeDisabled()
  expect(screen.getByRole('button', { name: /November 6th, 2026/ })).toBeEnabled()
  expect(screen.getByRole('button', { name: /November 9th, 2026/ })).toBeDisabled()
  expect(called).toBe(false)
})

it('deleting a statement asks first, then sends its id and fires DEBT_RECONCILIATION_DELETE', async () => {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.get('*/api/v1/debt/get-debt', () => ok(withStatement)),
    http.post('*/api/v1/debt/delete-debt-reconciliation', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      return ok(details.item)
    }),
  )
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)

  await user.click(within(panel).getByRole('button', { name: 'Delete the statement of Oct 31, 2026' }))
  const dialog = await screen.findByRole('dialog', { name: 'Delete this statement?' })
  await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).toEqual({ id: 'd1', reconciliationId: 's1' })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_RECONCILIATION_DELETE)
})

it('a statement of 0 reads "Marked paid off", shows no difference, and deleting it says the debt reopens', async () => {
  const paidOff: DebtDetailsDto = {
    ...withStatement,
    item: { ...withStatement.item, balance: '0', currentBalance: '0', isPaidOff: 1 },
    snapshots: [withStatement.snapshots[0], { ...withStatement.snapshots[1], balance: '0', computedBalance: '120' }],
  }
  server.use(http.get('*/api/v1/debt/get-debt', () => ok(paidOff)))
  const user = userEvent.setup()
  renderScreen()
  await openScreen()
  const panel = await openBalance(user)

    const row = within(panel).getAllByTestId('debt-reconciliation')[1]
  expect(row).toHaveTextContent('Marked paid off')
  expect(within(row).getAllByRole('cell')[3]).toHaveTextContent('—')
  await user.click(within(row).getByRole('button', { name: 'Delete the statement of Oct 31, 2026' }))
  const dialog = await screen.findByRole('dialog', { name: 'Delete the paid-off mark?' })
  expect(dialog).toHaveTextContent('The debt will be open again')
})

it('the Overview has no history of terms: the Balance tab holds the history', async () => {
  renderScreen()
  await openScreen()
  expect(screen.queryByRole('button', { name: /History of terms/ })).toBeNull()
})

describe('Rate changes on the Balance tab', () => {
  const rated: DebtDetailsDto = { ...details, item: { ...details.item, annualRate: '3.6912', impliedAnnualRate: '3.4412' } }
  const stored: DebtDetailsDto = {
    ...rated,
    rateChanges: [
      { id: 'rc0', date: '2026-10-01', annualRate: '3.4412', payment: '100' },
      { id: 'rc1', date: '2026-11-01', annualRate: '3.6912', payment: '120' },
    ],
  }
  const useDetails = (d: DebtDetailsDto) => server.use(http.get('*/api/v1/debt/get-debt', () => ok(d)))

  it('with no stored rows lists the derived start row, with no delete', async () => {
    useDetails(rated)
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    const rows = within(panel).getAllByTestId('debt-rate-change')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('From the start')
    expect(rows[0]).toHaveTextContent('3.44%')
    expect(rows[0]).toHaveTextContent('100.00')
    expect(rows[0]).not.toHaveTextContent('$')
    expect(rows[0]).toHaveTextContent("from your loan's terms")
    expect(within(rows[0]).queryByRole('button')).toBeNull()
  })

  it('prefills the form with the rate and payment in force, adds a typed change and fires DEBT_RATE_CHANGE_ADD', async () => {
    useDetails({ ...stored })
    const bodies: Record<string, unknown>[] = []
    server.use(
      http.post('*/api/v1/debt/add-debt-rate-change', async ({ request }) => {
        bodies.push((await request.json()) as Record<string, unknown>)
        return ok(details.item)
      }),
    )
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    expect(within(panel).getByTestId('debt-rate-summary')).toHaveTextContent('3.69%')
    expect(within(panel).getByTestId('debt-rate-summary')).toHaveTextContent('$120.00 a month')
    await user.click(within(panel).getByRole('button', { name: 'Add a rate change' }))
    const rate = within(panel).getByLabelText('Rate, % a year')
    const payment = within(panel).getByLabelText('Payment')
    expect(rate).toHaveValue('3.6912')
    expect(payment).toHaveValue('120')
    expect(within(panel).getByRole('button', { name: 'Date' })).toHaveTextContent('Nov 8, 2026')
    await user.clear(rate)
    await user.type(rate, '4,5')
    await user.clear(payment)
    await user.type(payment, '130')
    await user.click(within(panel).getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(within(panel).queryByLabelText('Rate, % a year')).toBeNull()
    expect(bodies[0]).toEqual({ id: 'd1', date: '2026-11-08', annualRate: '4.5', payment: '130' })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_RATE_CHANGE_ADD)
  })

  it('a payment pasted with the currency code lands as the plain amount', async () => {
    useDetails(rated)
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)
    await user.click(within(panel).getByRole('button', { name: 'Add a rate change' }))
    const payment = within(panel).getByLabelText('Payment')
    await user.clear(payment)
    fireEvent.paste(payment, { clipboardData: clipboardData({ 'text/plain': 'USD 1,130.00' }) })
    expect(payment).toHaveValue('1130')
  })

  it('prefills the payment from the origin when no change is in force yet', async () => {
    useDetails(rated)
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)
    await user.click(within(panel).getByRole('button', { name: 'Add a rate change' }))
    expect(within(panel).getByLabelText('Payment')).toHaveValue('100')
  })

  it('every stored row has a delete behind a confirm, which sends its id and fires DEBT_RATE_CHANGE_DELETE', async () => {
    useDetails(stored)
    const bodies: Record<string, unknown>[] = []
    server.use(
      http.post('*/api/v1/debt/delete-debt-rate-change', async ({ request }) => {
        bodies.push((await request.json()) as Record<string, unknown>)
        return ok(details.item)
      }),
    )
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    const rows = within(panel).getAllByTestId('debt-rate-change')
    expect(rows).toHaveLength(2)
    expect(rows[0]).not.toHaveTextContent("from your loan's terms")
    expect(rows[0]).toHaveTextContent('Oct 1, 2026')
    await user.click(within(rows[1]).getByRole('button', { name: 'Delete the rate change of Nov 1, 2026' }))
    const dialog = await screen.findByRole('dialog', { name: 'Delete this rate change?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toEqual({ id: 'd1', rateChangeId: 'rc1' })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_RATE_CHANGE_DELETE)
  })

  it('shows a refusal under the field it names', async () => {
    useDetails(rated)
    server.use(
      http.post('*/api/v1/debt/add-debt-rate-change', () =>
        HttpResponse.json({ success: false, message: 'Invalid', code: 0, errors: { annualRate: ['Rate is out of range'] } }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    await user.click(within(panel).getByRole('button', { name: 'Add a rate change' }))
    await user.click(within(panel).getByRole('button', { name: 'Add' }))
    expect(await within(panel).findByText('Rate is out of range')).toBeInTheDocument()
  })

  it('read-only shows the table with no add link and no delete', async () => {
    useDetails({ ...stored, item: { ...stored.item, canEdit: 0 } })
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    expect(within(panel).getAllByTestId('debt-rate-change')).toHaveLength(2)
    expect(within(panel).queryByRole('button', { name: 'Add a rate change' })).toBeNull()
    expect(within(panel).queryByRole('button', { name: /Delete the rate change/ })).toBeNull()
  })

  it('offline, Add and delete are disabled', async () => {
    useDetails(stored)
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    expect(await within(panel).findByRole('button', { name: 'Add a rate change' })).toBeDisabled()
    expect(within(panel).getByRole('button', { name: 'Delete the rate change of Nov 1, 2026' })).toBeDisabled()
  })
})

describe('the Balance tab fits a phone', () => {
  const balanceView: DebtDetailsDto = {
    ...details,
    item: { ...details.item, startDate: '2026-04-01', currentBalance: '432109.87', annualRate: '4.25', impliedAnnualRate: '3.9' },
    snapshots: [
      { id: 's0', isOrigin: 1, computedBalance: '', asOf: '2026-04-01', balance: '600000', payment: '3100', schedule: 'monthly', lastPaymentDate: '2050-07-05' },
      { id: 's1', isOrigin: 0, computedBalance: '432100', asOf: '2026-10-31', balance: '432109.87', payment: '3100', schedule: 'monthly', lastPaymentDate: '2050-07-05' },
    ],
    // none on the start date: the derived "From the start" row leads
    rateChanges: [{ id: 'rc1', date: '2026-07-01', annualRate: '4.25', payment: '3250.5' }],
  }
  let served = balanceView
  beforeEach(() => {
    served = balanceView
    server.use(http.get('*/api/v1/debt/get-debt', () => ok(served)))
  })

  const statements = (panel: HTMLElement) => within(panel).getAllByTestId('debt-reconciliation')
  const rates = (panel: HTMLElement) => within(panel).getAllByTestId('debt-rate-change')
  const fitKeys = (date: string) =>
    fit.spy.mock.calls.filter(([count, , key]) => count === DEBT_FIT_LEVELS && String(key).includes(date)).map(([, , key]) => String(key))

  it('statement cells carry no symbol; the summary still names it', async () => {
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    const summary = within(panel).getByTestId('debt-balance-summary')
    expect(summary).toHaveTextContent('$432,109.87')
    const figure = within(summary).getByText('$432,109.87')
    expect(figure.tagName).toBe('SPAN')
    expect(figure).toHaveAttribute('data-fit', '0')
    expect(figure.className).toContain('max-w-full')
    expect(figure.className).not.toContain('shrink-0')
    expect(summary.className).toContain('flex-wrap')
    const row = statements(panel)[1]
    expect(within(row).getAllByRole('cell')[1]).toHaveTextContent(/^432,109\.87$/)
    for (const r of statements(panel)) {
      expect(r.textContent).not.toContain('$')
    }
  })

  it('the origin note sits under the date', async () => {
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    const dateCell = within(statements(panel)[0]).getAllByRole('cell')[0]
    expect(within(dateCell).getByText('Apr 1, 2026').className).toContain('whitespace-nowrap')
    const note = within(dateCell).getByText('Amount borrowed')
    expect(note.className).toContain('block')
    expect(note.className).toContain('whitespace-normal')
    expect(within(statements(panel)[0]).getAllByRole('cell').slice(1, 4).map((c) => c.textContent)).toEqual(['600,000.00', '—', '—'])
  })

  it('stacked, each date sits on a row above its amounts, the delete button on the amounts row', async () => {
    fit.level = 2
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    const card = within(panel).getByTestId('debt-balance-card')
    const table = within(card).getByRole('table')
    expect(table.parentElement).toHaveAttribute('data-fit', '2')
    expect(table.parentElement?.className).toContain('overflow-x-auto')
    expect(within(table).queryByRole('columnheader', { name: 'Date' })).toBeNull()
    for (const row of statements(panel)) {
      const cells = within(row).getAllByRole('cell')
      expect(cells).toHaveLength(1)
      expect(cells[0]).toHaveAttribute('colSpan', '3')
      expect(within(row).queryByRole('button')).toBeNull()
    }
    const amounts = statements(panel)[1].nextElementSibling as HTMLElement
    expect(amounts).toHaveAttribute('data-testid', 'debt-reconciliation-amounts')
    expect(within(amounts).getByRole('button', { name: 'Delete the statement of Oct 31, 2026' })).toBeInTheDocument()
    const cells = within(amounts).getAllByRole('cell')
    expect(cells).toHaveLength(4)
    expect(cells[0]).toHaveTextContent(/^432,110$/)
    expect(cells[0]).toHaveAttribute('title', '432,109.87')

    const rateRows = rates(panel)
    expect(rateRows).toHaveLength(2)
    for (const row of rateRows) {
      expect(within(row).getAllByRole('cell')).toHaveLength(1)
      expect(within(row).getByRole('cell')).toHaveAttribute('colSpan', '2')
    }
    const rateAmounts = rateRows[1].nextElementSibling as HTMLElement
    expect(within(rateAmounts).getAllByRole('cell')).toHaveLength(3)
    expect(within(rateAmounts).getByRole('button', { name: 'Delete the rate change of Jul 1, 2026' })).toBeInTheDocument()
  })

  it('stacked, read-only: no delete column, the date spans the amount columns only', async () => {
    fit.level = 2
    served = { ...balanceView, item: { ...balanceView.item, canEdit: 0 } }
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    for (const row of statements(panel)) {
      expect(within(row).getByRole('cell')).toHaveAttribute('colSpan', '3')
      expect(within(row.nextElementSibling as HTMLElement).getAllByRole('cell')).toHaveLength(3)
    }
    for (const row of rates(panel)) {
      expect(within(row).getByRole('cell')).toHaveAttribute('colSpan', '2')
      expect(within(row.nextElementSibling as HTMLElement).getAllByRole('cell')).toHaveLength(2)
    }
    expect(within(panel).queryByRole('button', { name: /^Delete/ })).toBeNull()
    expect(fitKeys('Oct 31, 2026').at(-1)).toContain('readOnly')
  })

  it('rate changes: the from-the-start note under the label, cells without symbol, Rate today keeps its "a month"', async () => {
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)

    expect(within(panel).getByTestId('debt-rate-summary')).toHaveTextContent('$3,250.50 a month')
    expect(within(panel).getByTestId('debt-rate-summary').className).toContain('flex-wrap')
    const [start, stored] = rates(panel)
    const label = within(start).getAllByRole('cell')[0]
    expect(label).toHaveTextContent('From the start')
    expect(label.className).not.toContain('whitespace-nowrap')
    const note = within(label).getByText("from your loan's terms")
    expect(note.className).toContain('block')
    expect(within(start).getAllByRole('cell').slice(1, 3).map((c) => c.textContent)).toEqual(['3.90%', '3,100.00'])
    expect(within(stored).getAllByRole('cell').slice(0, 3).map((c) => c.textContent)).toEqual(['Jul 1, 2026', '4.25%', '3,250.50'])
    for (const row of rates(panel)) {
      expect(row.textContent).not.toContain('$')
    }
  })

  it('a statement replaced on the same date, or a rate changed, restarts the fit', async () => {
    const user = userEvent.setup()
    const { queryClient } = renderScreenWithClient()
    await openScreen()
    const panel = await openBalance(user)

    const statementKey = fitKeys('Oct 31, 2026').at(-1)
    const rateKey = fitKeys('Jul 1, 2026').at(-1)
    expect(statementKey).toContain('432,109.87')
    expect(rateKey).toContain('4.25%')

    served = { ...balanceView, snapshots: [balanceView.snapshots[0], { ...balanceView.snapshots[1], balance: '1432109.87' }] }
    await act(() => queryClient.invalidateQueries())
    await waitFor(() => expect(within(statements(panel)[1]).getAllByRole('cell')[1]).toHaveTextContent('1,432,109.87'))
    expect(statements(panel)).toHaveLength(2)
    expect(fitKeys('Oct 31, 2026').at(-1)).not.toBe(statementKey)
    expect(fitKeys('Oct 31, 2026').at(-1)).toContain('1,432,109.87')

    served = { ...served, rateChanges: [{ ...balanceView.rateChanges[0], annualRate: '12.5' }] }
    await act(() => queryClient.invalidateQueries())
    await waitFor(() => expect(rates(panel)[1]).toHaveTextContent('12.50%'))
    expect(fitKeys('Jul 1, 2026').at(-1)).not.toBe(rateKey)
    expect(fitKeys('Jul 1, 2026').at(-1)).toContain('12.50%')
  })
})

describe('a debt on an element', () => {
  it('the header is the element\'s icon and name', async () => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, item: { ...details.item, name: 'Living', icon: 'home', elementId: 'env-1', elementType: 'envelope' } })))
    renderScreen()
    useUiStore.getState().openDebtDetails('d1')
    const heading = await screen.findByRole('heading', { name: 'Living' })
    expect(heading).toHaveTextContent('home')
  })

  it('Settings asks the loan\'s facts only: no name, icon, rules or currency', async () => {
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    await openSettings(user)

    const panel = screen.getByRole('tabpanel', { name: 'Settings' })
    expect(within(panel).queryByLabelText('Name')).toBeNull()
    expect(within(panel).queryByRole('button', { name: 'Icon' })).toBeNull()
    expect(within(panel).queryByRole('button', { name: /^Category/ })).toBeNull()
    expect(within(panel).queryByRole('button', { name: /^Currency/ })).toBeNull()
    expect(within(panel).queryByText('Which payments count')).toBeNull()
    expect(within(panel).getByLabelText('Amount borrowed')).toBeInTheDocument()
  })

  it('Mark as paid off asks for a date, today by default, and sends it', async () => {
    const bodies: Record<string, unknown>[] = []
    server.use(
      http.post('*/api/v1/debt/mark-debt-paid-off', async ({ request }) => {
        bodies.push((await request.json()) as Record<string, unknown>)
        return ok({ ...wireDebt, status: 'paid_off', endedAt: '2026-11-08', isPaidOff: 1, canEdit: 1 })
      }),
    )
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    await user.click(within(await openDanger(user)).getByRole('button', { name: 'Mark as paid off' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mark as paid off?' })
    expect(within(dialog).getByRole('button', { name: 'Paid off on' })).toHaveTextContent('Nov 8, 2026')
    await user.click(within(dialog).getByRole('button', { name: 'Mark as paid off' }))

    await waitFor(() => expect(bodies).toEqual([{ id: 'd1', date: '2026-11-08' }]))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_MARK_PAID_OFF)
  })

  it('the paid-off calendar offers no day before the start, after the latest statement\'s limit or after today', async () => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...details, snapshots: [...details.snapshots, { id: 's1', isOrigin: 0, computedBalance: '1150', asOf: '2026-11-03', balance: '1100', payment: '100', schedule: 'monthly', lastPaymentDate: '2027-11-05' }] })))
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    await user.click(within(await openDanger(user)).getByRole('button', { name: 'Mark as paid off' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mark as paid off?' })
    await user.click(within(dialog).getByRole('button', { name: 'Paid off on' }))

    await waitFor(() => expect(screen.getByRole('button', { name: /November 9th, 2026/ })).toBeDisabled())
    expect(screen.getByRole('button', { name: /November 8th, 2026/ })).toBeEnabled()
    expect(screen.getByRole('button', { name: /November 3rd, 2026/ })).toBeEnabled()
    expect(screen.getByRole('button', { name: /November 2nd, 2026/ })).toBeDisabled()
  })

  it('a refused date shows under the date field and keeps the dialog open', async () => {
    server.use(
      http.post('*/api/v1/debt/mark-debt-paid-off', () =>
        HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { date: ['This value is out of range.'] } }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    await user.click(within(await openDanger(user)).getByRole('button', { name: 'Mark as paid off' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mark as paid off?' })
    await user.click(within(dialog).getByRole('button', { name: 'Mark as paid off' }))

    expect(await within(dialog).findByText('This value is out of range.')).toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: 'Mark as paid off?' })).toBeInTheDocument()
  })

  describe('a paid-off debt', () => {
    const paidOff: DebtDetailsDto = { ...details, item: { ...details.item, status: 'paid_off', endedAt: '2026-11-07', isPaidOff: 1, canEdit: 1, currentBalance: '0', paymentsLeft: 0 } }

    beforeEach(() => {
      server.use(http.get('*/api/v1/debt/get-debt', () => ok(paidOff)))
    })

    it('opens read-only: no Settings, no Mark as paid off, Reopen and Delete in the Danger zone', async () => {
      const user = userEvent.setup()
      renderScreen()
      await openScreen()

      expect(screen.queryByRole('tab', { name: 'Settings' })).toBeNull()
      expect(screen.getByTestId('debt-review-ended')).toHaveTextContent('Paid off on Nov 7, 2026')
      const zone = await openDanger(user)
      expect(within(zone).queryByRole('button', { name: 'Mark as paid off' })).toBeNull()
      expect(within(zone).getByRole('button', { name: 'Reopen debt' })).toBeInTheDocument()
      expect(within(zone).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
    })

    it('an editor gets no Settings and no write forms on the Balance tab', async () => {
      const user = userEvent.setup()
      renderScreen()
      await openScreen()

      expect(screen.queryByRole('tab', { name: 'Settings' })).toBeNull()
      await user.click(screen.getByRole('tab', { name: 'Balance' }))
      expect(screen.queryByRole('button', { name: 'Add a statement' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Finish setup' })).toBeNull()
    })

    it('a guest (canEdit 0) sees no Danger zone tab, no Reopen and no Delete', async () => {
      server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...paidOff, item: { ...paidOff.item, canEdit: 0 } })))
      renderScreen()
      await openScreen()

      expect(screen.queryByRole('tab', { name: 'Danger zone' })).toBeNull()
      expect(screen.queryByRole('tab', { name: 'Settings' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Reopen debt' })).toBeNull()
      expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
      expect(screen.getByTestId('debt-review-ended')).toBeInTheDocument()
    })

    it('Reopen sends the id and fires DEBT_REOPEN', async () => {
      const bodies: Record<string, unknown>[] = []
      server.use(
        http.post('*/api/v1/debt/reopen-debt', async ({ request }) => {
          bodies.push((await request.json()) as Record<string, unknown>)
          return ok(wireDebt)
        }),
      )
      const user = userEvent.setup()
      renderScreen()
      await openScreen()
      await user.click(within(await openDanger(user)).getByRole('button', { name: 'Reopen debt' }))

      await waitFor(() => expect(bodies).toEqual([{ id: 'd1' }]))
      expect(trackEvent).toHaveBeenCalledWith(METRICS.DEBT_REOPEN)
    })

    it('a refused reopen shows the server\'s message', async () => {
      const message = 'This debt cannot be reopened: its category or envelope tracks another debt that is active or started later.'
      server.use(
        http.post('*/api/v1/debt/reopen-debt', () =>
          HttpResponse.json({ success: false, message, code: 400, errors: {} }, { status: 400 }),
        ),
      )
      const user = userEvent.setup()
      renderScreen()
      await openScreen()
      await user.click(within(await openDanger(user)).getByRole('button', { name: 'Reopen debt' }))

      expect(await screen.findByRole('alert')).toHaveTextContent(message)
      expect(trackEvent).not.toHaveBeenCalledWith(METRICS.DEBT_REOPEN)
    })

    it('Delete still asks and sends the id', async () => {
      const bodies: Record<string, unknown>[] = []
      server.use(
        http.post('*/api/v1/debt/delete-debt', async ({ request }) => {
          bodies.push((await request.json()) as Record<string, unknown>)
          return ok({})
        }),
      )
      const user = userEvent.setup()
      renderScreen()
      await openScreen()
      await user.click(within(await openDanger(user)).getByRole('button', { name: 'Delete' }))
      await user.click(within(await screen.findByRole('dialog', { name: 'Delete this debt?' })).getByRole('button', { name: 'Delete' }))

      await waitFor(() => expect(bodies).toEqual([{ id: 'd1' }]))
    })
  })
})

describe('a loan with no fixed payments', () => {
  const none: DebtDetailsDto = {
    ...details,
    item: {
      ...details.item,
      schedule: 'none', payment: '0', currentBalance: '3000', paymentsLeft: 0, periodsPaid: 0, extraPaid: '0',
      lastPaymentDate: '2027-12-05', payoffDate: '', nextDueDate: '', monthlyToFinish: '250',
    },
  }
  const useNone = () => server.use(http.get('*/api/v1/debt/get-debt', () => ok(none)))

  it('shows what is left and the return-by date, and the monthly amount, not payments left', async () => {
    useNone()
    renderScreen()
    await openScreen()

    const top = screen.getByTestId('debt-review-top')
    expect(within(top).getByTestId('debt-review-payments-left')).toHaveTextContent('$3,000.00 left · return by Dec 2027')
    expect(within(top).getByTestId('debt-review-monthly')).toHaveTextContent('≈ $250.00 a month to finish on time')
    expect(top).not.toHaveTextContent('payments left')
    expect(screen.queryByRole('progressbar')).toBeNull()
    const loan = screen.getByRole('region', { name: 'Loan' })
    expect(loan).toHaveTextContent('Return by')
    expect(loan).not.toHaveTextContent('Paid extra')
    // no interest to split: the total alone
    expect(within(loan).getByText('Total paid').nextElementSibling).toHaveTextContent('$200.00')
    expect(loan).not.toHaveTextContent('Interest paid')
    expect(loan).not.toHaveTextContent('Principal paid')
  })

  it('has no monthly hint when the server sends none', async () => {
    server.use(http.get('*/api/v1/debt/get-debt', () => ok({ ...none, item: { ...none.item, monthlyToFinish: '' } })))
    renderScreen()
    await openScreen()
    expect(screen.queryByTestId('debt-review-monthly')).toBeNull()
  })

  it('has no Rate changes card on the Balance tab', async () => {
    useNone()
    const user = userEvent.setup()
    renderScreen()
    await openScreen()
    const panel = await openBalance(user)
    expect(within(panel).queryByText('Rate changes')).toBeNull()
  })
})
