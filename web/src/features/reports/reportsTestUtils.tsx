import type { SpendingRowDto, SpendingSideDto } from '@/api/dto/report'
import { render } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createAppQueryClient } from '@/lib/appQueryClient'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { ReportsPage } from './ReportsPage'

const envelope = (item: unknown) => HttpResponse.json({ success: true, message: '', data: { item } })

const thisYear = new Date().getFullYear()
export const months = [`${thisYear}-01-01`, `${thisYear}-02-01`, `${thisYear}-03-01`]

const row = (id: string, name: string, kind: string, amounts: string[]) => ({
  id, kind, name, icon: '', isArchived: 0, ownerUserId: null, amounts, planned: [], children: [],
})

export function spendingRow(id: string, name: string, total: string, overrides: Partial<SpendingRowDto> = {}): SpendingRowDto {
  return { id, name, kind: 'category', icon: '', total, previous: '0', change: '0', pct: null, share: 0,
    monthlyAvg: total, children: [], buckets: [{ first: months[0], last: months[2], total, previous: '0', planned: null, projected: null }], ...overrides }
}

export function spendingSide(total: string, rows: SpendingRowDto[]): SpendingSideDto {
  return { rows, summary: spendingRow('summary', '', total), other: spendingRow('other', '', '0') }
}

export const flowReport = {
  currencyId: 'cur-usd',
  months,
  expense: [row('cat-food', 'Groceries', 'category', ['100', '150', '250']), row('cat-fun', 'Fun', 'category', ['50', '0', '0'])],
  income: [row('cat-salary', 'Salary', 'income_category', ['1000', '1000', '1000'])],
  spending: {
    from: months[0], to: months[2], previousFrom: '', previousTo: '', comparable: false,
    expense: spendingSide('550', [spendingRow('cat-food', 'Groceries', '500', { share: 91 }), spendingRow('cat-fun', 'Fun', '50', { share: 9 })]),
    income: spendingSide('3000', [spendingRow('cat-salary', 'Salary', '3000', { share: 100 })]),
  },
  transfersIn: ['0', '0', '0'],
  transfersOut: ['0', '0', '0'],
  savings: [],
}

export const netWorthReport = {
  currencyId: 'cur-usd',
  months,
  accounts: [{ id: 'a1', name: 'Cash', icon: 'wallet', currencyId: 'cur-usd', ownerUserId: 'u1', balances: ['1000', '1800', '2500'] }],
}

export function reportHandlers(flow: unknown = flowReport, netWorth: unknown = netWorthReport) {
  return [
    http.get('*/api/v1/report/get-flow-report', () => envelope(flow)),
    http.get('*/api/v1/report/get-net-worth-report', () => envelope(netWorth)),
    // get-user-data's best-effort analytics probe
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  ]
}

export function setViewport(phone: boolean) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: phone && q.includes('max-width'), media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

export function renderReports() {
  window.econumoConfig = { FEEDBACK: true, ...window.econumoConfig }
  // the app's client, so the report invalidation on writes is exercised
  const queryClient = createAppQueryClient()
  queryClient.setDefaultOptions({ queries: { ...queryClient.getDefaultOptions().queries, retry: false }, mutations: { retry: false } })
  const router = createMemoryRouter([{ path: '/reports', element: <ReportsPage /> }], { initialEntries: ['/reports'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { queryClient, router }
}
