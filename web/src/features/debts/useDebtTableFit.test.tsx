import { act, render, screen } from '@testing-library/react'
import type { CurrencyDto } from '@/api/dto/currency'
import { moneyFormatter } from '@/lib/money'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { userClient, userClientWrapper } from '@/test/moneyFormat'
import { type DebtFitLevel, debtCell, useDebtTableFit } from './useDebtTableFit'

const usd = { id: 'usd', name: 'Dollar', fractionDigits: 2, symbol: '$', code: 'USD' } as CurrencyDto
const idr = { id: 'idr', name: 'Rupiah', fractionDigits: 2, symbol: 'Rp', code: 'IDR' } as CurrencyDto
const cad = { id: 'cad', name: 'Canadian dollar', fractionDigits: 2, symbol: 'CA$', code: 'CAD' } as CurrencyDto
const jpy = { id: 'jpy', name: 'Yen', fractionDigits: 0, symbol: '¥', code: 'JPY' } as CurrencyDto
const en = moneyFormatter({ recipe: EN_US_RECIPE, lang: 'en' })
const levels: DebtFitLevel[] = [0, 1, 2, 3]

it('debtCell writes each level', () => {
  expect(levels.map((l) => debtCell('4321098765.43', idr, l, en))).toEqual(['4,321,098,765.43', '4,321,098,765', '4,321,098,765', '4.3B'])
})

it("debtCell keeps cellMoney's threshold", () => {
  expect(debtCell('999.49', usd, 1, en)).toBe('999.49')
  expect(debtCell('999.50', usd, 1, en)).toBe('1,000')
  expect(debtCell('999.99', usd, 1, en)).toBe('1,000')
  expect(debtCell('-999.49', usd, 1, en)).toBe('−999.49')
  expect(debtCell('-999.50', usd, 1, en)).toBe('−1,000')
  expect(debtCell('-1234.56', usd, 1, en)).toBe('−1,235')
  expect(debtCell('1234.56', cad, 1, en)).toBe('1,235')
})

it('debtCell keeps a zero-decimal currency whole and rounds to two decimals without a currency', () => {
  expect(debtCell('1234', jpy, 0, en)).toBe('1,234')
  expect(debtCell('1234', jpy, 1, en)).toBe('1,234')
  expect(debtCell('12.345', undefined, 0, en)).toBe('12.35')
  expect(debtCell('100', undefined, 0, en)).toBe('100.00')
  expect(debtCell('12.5', undefined, 0, en)).toBe('12.50')
})

it('debtCell never carries the symbol', () => {
  for (const l of levels) expect(debtCell('3456.78', usd, l, en)).not.toContain('$')
})

let needs = [500, 400, 300, 200]
let width = 1000

function Probe({ contentKey = 'k', amounts = [] }: { contentKey?: string; amounts?: string[] }) {
  const fit = useDebtTableFit(usd, contentKey)
  return (
    <div
      ref={(el) => {
        if (el) {
          Object.defineProperty(el, 'clientWidth', { configurable: true, get: () => width })
          Object.defineProperty(el, 'scrollWidth', { configurable: true, get: () => Math.max(width, needs[Number(el.dataset.fit)]) })
        }
        fit.ref(el)
      }}
      data-fit={fit.level}
    >
      <span>level {fit.level}</span>
      <span>stacked {String(fit.stacked)}</span>
      {amounts.map((a) => (
        <span key={a} data-testid={`title-${a}`}>
          {fit.title(a) ?? 'none'}
        </span>
      ))}
    </div>
  )
}

const renderProbe = (props: Parameters<typeof Probe>[0] = {}) =>
  render(<Probe {...props} />, { wrapper: userClientWrapper(userClient(EN_US_RECIPE)) })

beforeEach(() => {
  needs = [500, 400, 300, 200]
  width = 1000
})

it('useDebtTableFit steps to a stacked level', () => {
  width = 350
  renderProbe()
  expect(screen.getByText('level 2')).toBeInTheDocument()
  expect(screen.getByText('stacked true')).toBeInTheDocument()
})

it('title only when shortened', () => {
  const { unmount } = renderProbe({ amounts: ['3456.78'] })
  expect(screen.getByText('level 0')).toBeInTheDocument()
  expect(screen.getByTestId('title-3456.78')).toHaveTextContent('none')
  unmount()

  width = 450
  renderProbe({ amounts: ['3456.78', '12.50'] })
  expect(screen.getByText('level 1')).toBeInTheDocument()
  expect(screen.getByTestId('title-3456.78')).toHaveTextContent('3,456.78')
  expect(screen.getByTestId('title-12.50')).toHaveTextContent('none')
})

it('restarts on a content key change', () => {
  width = 450
  const wrapper = userClientWrapper(userClient(EN_US_RECIPE))
  const { rerender } = render(<Probe contentKey="a" />, { wrapper })
  expect(screen.getByText('level 1')).toBeInTheDocument()
  needs = [420, 400, 300, 200]
  width = 430
  act(() => rerender(<Probe contentKey="b" />))
  expect(screen.getByText('level 0')).toBeInTheDocument()
})
