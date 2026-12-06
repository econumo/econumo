import { render, screen } from '@testing-library/react'
import { Change } from './SpendingChange'

const whole = (amount: string) => `${Math.round(Number(amount))} $`

it('a change below the shown precision is no change, not a coloured zero', () => {
  render(<Change row={{ change: '0.40', pct: 1, total: '40.40', previous: '40' }} side="expense" money={whole} />)
  expect(screen.getByText('—')).toBeInTheDocument()
  expect(screen.queryByText(/0 \$/)).toBeNull()
})

it('a change that shows is signed and coloured', () => {
  render(<Change row={{ change: '12', pct: 10, total: '132', previous: '120' }} side="expense" money={whole} />)
  expect(screen.getByText(/12 \$/).closest('.text-expense')).not.toBeNull()
})
