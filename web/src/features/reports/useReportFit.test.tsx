import { act, render, renderHook, screen, waitFor } from '@testing-library/react'
import { queryKeys } from '@/app/queryKeys'
import { fixtureDeRecipe, fixtureUsd } from '@/test/fixtures'
import { setStoredRecipe, userClient, userClientWrapper } from '@/test/moneyFormat'
import { spendingRow, spendingSide, setViewport } from './reportsTestUtils'
import { Breakdown } from './SpendingCharts'
import { useReportMoney } from './reportFormat'
import { useReportFit } from './useReportFit'

let overflowing = true
beforeEach(() => {
  setViewport(false)
  overflowing = true
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => (overflowing ? 200 : 50))
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => 100)
})
afterEach(() => vi.restoreAllMocks())

function clientWith(currencies: unknown[]) {
  const client = userClient()
  client.setQueryData(queryKeys.currencies, currencies)
  return client
}

function Table() {
  const fit = useReportFit('cur-usd', 'content')
  return <div ref={fit.ref} data-testid="table" data-level={fit.fit}>{fit.money('1234.5')}</div>
}

const level = () => screen.getByTestId('table').dataset.level

it('a report table fits again when the number format changes at the same width', async () => {
  const client = clientWith([fixtureUsd])
  render(<Table />, { wrapper: userClientWrapper(client) })
  await waitFor(() => expect(level()).toBe('2'))

  overflowing = false
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(level()).toBe('0'))
})

it('a report table fits again when its currency arrives', async () => {
  const client = clientWith([])
  render(<Table />, { wrapper: userClientWrapper(client) })
  await waitFor(() => expect(level()).toBe('2'))

  overflowing = false
  act(() => client.setQueryData(queryKeys.currencies, [fixtureUsd]))
  await waitFor(() => expect(level()).toBe('0'))
})

function SpendingBreakdown() {
  const money = useReportMoney('cur-usd')
  const side = spendingSide('1500', [spendingRow('cat-food', 'Groceries', '1500', { share: 100 })])
  return <Breakdown side={side} colors={{}} money={money} nameOf={(r) => r.name} comparable={false} direction="expense" onSelect={() => {}} />
}

it('the Spending breakdown fits again when the number format changes at the same width', async () => {
  const client = clientWith([fixtureUsd])
  render(<SpendingBreakdown />, { wrapper: userClientWrapper(client) })
  const list = () => screen.getByRole('list', { name: 'Breakdown' })
  // the short form, after the whole one did not fit
  await waitFor(() => expect(list()).toHaveTextContent('$1.5K'))

  overflowing = false
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(list().textContent).toContain('1.500 $'))
})

it('the axis reads 0 as 0, short forms above one unit, and no currency', () => {
  const { result } = renderHook(() => useReportMoney('cur-usd'), { wrapper: userClientWrapper(clientWith([fixtureUsd])) })
  expect(result.current.axis(0)).toBe('0')
  expect(result.current.axis(0.5)).toBe('0.5')
  expect(result.current.axis(1500)).toBe('1.5K')
  expect(result.current.axis(-2000)).toBe('−2K')
})

it('the axis writes a huge tick in digits, not in exponent form', () => {
  const { result } = renderHook(() => useReportMoney('cur-usd'), { wrapper: userClientWrapper(clientWith([fixtureUsd])) })
  expect(result.current.axis(1e21)).toBe('1,000,000,000T')
  expect(result.current.axis(-2.5e22)).toBe('−25,000,000,000T')
})

it('without its currency an amount keeps two decimals and no label', () => {
  const { result } = renderHook(() => useReportMoney('cur-gone'), { wrapper: userClientWrapper(clientWith([fixtureUsd])) })
  expect(result.current.exact('0.004')).toBe('0.00')
  expect(result.current.compact('0.5')).toBe('0.50')
  expect(result.current.compact('2500')).toBe('2.5K')
})

it("a report table fits again when its currency's decimals change under the same label", async () => {
  const client = clientWith([fixtureUsd])
  render(<Table />, { wrapper: userClientWrapper(client) })
  await waitFor(() => expect(level()).toBe('2'))

  overflowing = false
  act(() => client.setQueryData(queryKeys.currencies, [{ ...fixtureUsd, fractionDigits: 0 }]))
  await waitFor(() => expect(level()).toBe('0'))
})
