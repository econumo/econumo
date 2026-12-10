import { fixtureElementDebt } from '@/test/fixtures'
import { render, screen } from '@testing-library/react'
import { userClientWrapper } from '@/test/moneyFormat'
import type { BudgetMetaDto, PlanElementDto } from '@/api/dto/budget'
import { isEditableCell, SumCell } from './PlanRows'

const sel = '2026-07-01'
const usd = { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }

function sumCell(sum: { actual: string; planned: string } | null, month = sel) {
  render(<SumCell index={0} sum={sum} month={month} ctx={{ selected: sel }} currency={usd} />, { wrapper: userClientWrapper() })
  return screen.getByTestId('plan-sum-0')
}

describe('SumCell', () => {
  it("reads actual and plan as two figures at the cell's two ends: a small truncating actual, a plan that never shrinks", () => {
    const cell = sumCell({ actual: '12445', planned: '6500' })
    expect(cell.textContent).toBe('12,445.006,500.00')
    expect(cell).toHaveClass('justify-between')
    // the figure sits in its own span, so it can switch to a short form before being cut
    const actual = screen.getByText('12,445.00').parentElement!
    expect(actual).toHaveClass('text-xs', 'min-w-0', 'truncate')
    expect(actual).toHaveAttribute('title', '12,445.00')
    expect(screen.getByText('6,500.00')).toHaveClass('text-sm', 'shrink-0', 'whitespace-nowrap')
  })

  it('a zero actual next to a plan is a dash: "— … plan"', () => {
    expect(sumCell({ actual: '0', planned: '55' }).textContent).toBe('—55.00')
  })

  it('a zero actual with no plan is blank', () => {
    expect(sumCell({ actual: '0', planned: '0' }).textContent).toBe('')
  })

  it('a lone actual has no dot', () => {
    expect(sumCell({ actual: '20', planned: '0' }).textContent).toBe('20.00')
  })

  it('after the selected month the plan stands alone', () => {
    expect(sumCell({ actual: '0', planned: '55' }, '2026-08-01').textContent).toBe('55.00')
  })

  it('a month with no data is empty', () => {
    expect(sumCell(null).textContent).toBe('')
  })

  it('a sum the user asked for reads as a dash when there is nothing to sum', () => {
    render(<SumCell index={0} sum={null} month={sel} ctx={{ selected: sel }} currency={usd} emptyDash />, { wrapper: userClientWrapper() })
    expect(screen.getByTestId('plan-sum-0').textContent).toBe('—')
  })
})

describe('isEditableCell', () => {
  const meta = {
    id: 'b1', ownerUserId: 'u1', name: 'B', startedAt: '2026-01-01 00:00:00', endedAt: '', currencyId: 'cur-usd', isArchived: 0,
    access: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'owner', isAccepted: 1 }],
  } as BudgetMetaDto
  const row = (type: number, isArchived: 0 | 1) => ({ id: 'x', type, isArchived }) as PlanElementDto

  it('keeps an archived category or tag editable, but never a deleted savings account', () => {
    expect(isEditableCell(row(1, 1), sel, 0, meta, 'u1')).toBe(true)
    expect(isEditableCell(row(2, 1), sel, 0, meta, 'u1')).toBe(true)
    expect(isEditableCell(row(5, 0), sel, 0, meta, 'u1')).toBe(true)
    expect(isEditableCell(row(5, 1), sel, 0, meta, 'u1')).toBe(false)
  })

  it('a row carrying a debt plans like any other', () => {
    const food = { ...row(1, 0), cells: [{ actual: '0', planned: '', debt: fixtureElementDebt() }] } as PlanElementDto
    expect(isEditableCell(food, sel, 0, meta, 'u1')).toBe(true)
  })
})
