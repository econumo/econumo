import type { DailyListEntry, ViewTransaction } from '@/features/transactions/useAccountTransactions'
import { dayTotals } from './dayTotals'

const sep = (day: string): DailyListEntry => ({ kind: 'separator', day, label: 'date' })
const row = (type: string, amount: string, extra: Partial<ViewTransaction> = {}): DailyListEntry => ({
  kind: 'transaction',
  transaction: { type, amount, isInFuture: false, ...extra } as ViewTransaction,
})

it('sums spending and income of a day apart, without float noise', () => {
  const totals = dayTotals([sep('2026-07-02'), row('expense', '0.1'), row('expense', '0.2'), row('income', '500')])
  expect(totals.get('2026-07-02')).toEqual({ spent: '0.3', received: '500' })
})

it('keeps the days apart', () => {
  const totals = dayTotals([sep('2026-07-02'), row('expense', '1'), row('expense', '2'), sep('2026-07-01'), row('income', '5'), row('income', '6')])
  expect(totals.get('2026-07-02')).toEqual({ spent: '3', received: '0' })
  expect(totals.get('2026-07-01')).toEqual({ spent: '0', received: '11' })
})

it('counts neither transfers nor the dimmed rows: unposted and future ones', () => {
  const totals = dayTotals([
    sep('2026-07-02'),
    row('expense', '10'),
    row('transfer', '300'),
    row('expense', '20', { recurring: {} as ViewTransaction['recurring'] }),
  ])
  expect(totals.get('2026-07-02')).toEqual({ spent: '10', received: '0' })
  expect(dayTotals([sep('2999-07-02'), row('income', '40', { isInFuture: true })]).size).toBe(0)
})

// a dropped row keeps its old flag until the server answers
it('goes by the day a row is listed under, not by its own flag', () => {
  const totals = dayTotals([sep('2999-07-02'), row('expense', '10'), sep('2026-07-02'), row('expense', '20', { isInFuture: true })])
  expect([...totals]).toEqual([['2026-07-02', { spent: '20', received: '0' }]])
})

it('totals a day with a single row too', () => {
  expect(dayTotals([sep('2026-07-02'), row('expense', '10')]).get('2026-07-02')).toEqual({ spent: '10', received: '0' })
})

it('gives no total to a day with nothing to count', () => {
  expect(dayTotals([sep('2026-07-02'), row('transfer', '10'), row('transfer', '20')]).has('2026-07-02')).toBe(false)
})
