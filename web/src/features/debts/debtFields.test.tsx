import { render, screen } from '@testing-library/react'
import { userClientWrapper } from '@/test/moneyFormat'
import { AmountField, PaymentField } from './debtFields'

beforeEach(() => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
})

it('an amount field labels a currency without a usable symbol by its code', () => {
  render(<AmountField id="a" label="Balance" value="" symbol={'‎'} code="XYZ" onChange={() => {}} />, { wrapper: userClientWrapper() })
  expect(screen.getByText('XYZ')).toBeInTheDocument()
})

it('the payment field does the same', () => {
  render(<PaymentField id="p" value="" symbol="" code="XYZ" schedule="monthly" onChange={() => {}} onScheduleChange={() => {}} />, { wrapper: userClientWrapper() })
  expect(screen.getByText('XYZ')).toBeInTheDocument()
})

it('a currency with a symbol keeps its symbol', () => {
  render(<AmountField id="a" label="Balance" value="" symbol="$" code="USD" onChange={() => {}} />, { wrapper: userClientWrapper() })
  expect(screen.getByText('$')).toBeInTheDocument()
  expect(screen.queryByText('USD')).toBeNull()
})
