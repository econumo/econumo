import { canonicalAmountText } from './amountText'
import { EN_US_RECIPE, type NumberRecipe } from './numberFormat/recipe'

const DE: NumberRecipe = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }

it.each([
  ['2000', '2000'],
  ['2 000', '2000'],
  ['2,000', '2000'],
  ['2,000.00', '2000.00'],
  ['2 000,50', '2000.50'],
  ['2.000,50', '2000.50'],
  ['1,5', '1.5'],
  ['1,200', '1200'],
  ['0.00000001', '0.00000001'],
  ['-5', '-5'],
])('resolves the separators of %s to %s without normalizing', (typed, canonical) => {
  expect(canonicalAmountText(typed, EN_US_RECIPE)).toBe(canonical)
})

it.each(['', 'abc', '1-5', '5+5', '2,00,0', '1.2.3', '2.'])('reads %s as no amount', (typed) => {
  expect(canonicalAmountText(typed, EN_US_RECIPE)).toBeNull()
})

it('reads a lone comma as the decimal mark when the recipe writes one', () => {
  expect(canonicalAmountText('1,234', DE)).toBe('1.234')
  expect(canonicalAmountText('1,234', EN_US_RECIPE)).toBe('1234')
  expect(canonicalAmountText('1.000.000', DE)).toBe('1000000')
  expect(canonicalAmountText('1.234,5', DE)).toBe('1234.5')
})
