import { canonicalAmountText } from './amountText'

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
  expect(canonicalAmountText(typed)).toBe(canonical)
})

it.each(['', 'abc', '1-5', '5+5', '2,00,0', '1.2.3', '2.'])('reads %s as no amount', (typed) => {
  expect(canonicalAmountText(typed)).toBeNull()
})
