import { EN_US_RECIPE, type NumberRecipe } from './recipe'
import { currencyLabels, parseAmountInput } from './parseAmountInput'

const DE: NumberRecipe = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }
const RU: NumberRecipe = { locale: 'ru-RU', decimal: ',', group: ' ', groupSizes: [3], minGrouping: 2, symbol: 'after', space: true }
const FR: NumberRecipe = { locale: 'fr-FR', decimal: ',', group: ' ', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }
const IN: NumberRecipe = { locale: 'en-IN', decimal: '.', group: ',', groupSizes: [3, 2], minGrouping: 1, symbol: 'before', space: false }
const CH: NumberRecipe = { locale: 'de-CH', decimal: '.', group: '’', groupSizes: [3], minGrouping: 1, symbol: 'before', space: true }

describe('parseAmountInput', () => {
  it('reads empty text as empty', () => {
    expect(parseAmountInput('', DE)).toEqual({ kind: 'empty' })
    expect(parseAmountInput('  ', DE)).toEqual({ kind: 'empty' })
  })

  it('rejects an unmarked editable form that is also a grouped display, reads a longer display', () => {
    expect(parseAmountInput('1.234', DE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('1.234.567', DE)).toEqual({ kind: 'amount', value: '1234567' })
  })

  it('reads the marked editable form as it is', () => {
    expect(parseAmountInput('1.234', DE, { raw: true })).toEqual({ kind: 'amount', value: '1.234' })
    expect(parseAmountInput('-1000000000.00000001', DE, { raw: true })).toEqual({ kind: 'amount', value: '-1000000000.00000001' })
    expect(parseAmountInput('1,234', EN_US_RECIPE, { raw: true })).toEqual({ kind: 'invalid' })
  })

  it('reads an unambiguous editable form', () => {
    expect(parseAmountInput('12.5', DE)).toEqual({ kind: 'amount', value: '12.5' })
    expect(parseAmountInput('0.125', DE)).toEqual({ kind: 'amount', value: '0.125' })
    expect(parseAmountInput('1.234', EN_US_RECIPE)).toEqual({ kind: 'amount', value: '1.234' })
    expect(parseAmountInput(' 150 ', EN_US_RECIPE)).toEqual({ kind: 'amount', value: '150' })
    expect(parseAmountInput('-0.00000001', EN_US_RECIPE)).toEqual({ kind: 'amount', value: '-0.00000001' })
  })

  it('reads the display form under the recipe', () => {
    expect(parseAmountInput('−1.234 ¥', DE, { labels: ['¥', 'JPY'] })).toEqual({ kind: 'amount', value: '-1234' })
    expect(parseAmountInput('1.234,56', DE)).toEqual({ kind: 'amount', value: '1234.56' })
    expect(parseAmountInput('−12,50 €', RU, { labels: ['€', 'EUR'] })).toEqual({ kind: 'amount', value: '-12.5' })
    expect(parseAmountInput('1 234,5', RU)).toEqual({ kind: 'amount', value: '1234.5' })
    expect(parseAmountInput('1 234,5', RU)).toEqual({ kind: 'amount', value: '1234.5' })
    expect(parseAmountInput('1 234,5 EUR', FR, { labels: ['€', 'EUR'] })).toEqual({ kind: 'amount', value: '1234.5' })
    expect(parseAmountInput('$1,234.56', EN_US_RECIPE, { labels: ['$', 'USD'] })).toEqual({ kind: 'amount', value: '1234.56' })
    expect(parseAmountInput('−$1,234', EN_US_RECIPE, { labels: ['$', 'USD'] })).toEqual({ kind: 'amount', value: '-1234' })
    expect(parseAmountInput('12,34,567.50', IN)).toEqual({ kind: 'amount', value: '1234567.5' })
    expect(parseAmountInput("1'234.5", CH)).toEqual({ kind: 'amount', value: '1234.5' })
    expect(parseAmountInput('-0', EN_US_RECIPE)).toEqual({ kind: 'amount', value: '0' })
  })

  it('rejects short forms, foreign letters and labels not listed', () => {
    expect(parseAmountInput('1,2M', DE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('1,2 M', FR)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('1,2 млн', RU)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('12,50 €', RU)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('12,50 $', RU, { labels: ['€', 'EUR'] })).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('hello', EN_US_RECIPE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('12,50', EN_US_RECIPE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('1,2345', IN)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('--5', EN_US_RECIPE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('5.', EN_US_RECIPE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('1,234,56', DE)).toEqual({ kind: 'invalid' })
  })

  it('keeps a formula only where formulas are allowed', () => {
    expect(parseAmountInput('=2+3', DE, { allowFormula: true })).toEqual({ kind: 'formula', text: '=2+3' })
    expect(parseAmountInput('5+5', EN_US_RECIPE, { allowFormula: true })).toEqual({ kind: 'formula', text: '5+5' })
    expect(parseAmountInput('=2+3', DE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('-5', EN_US_RECIPE, { allowFormula: true })).toEqual({ kind: 'amount', value: '-5' })
  })
})

it('a currency offers the label the app shows beside its raw symbol and code', () => {
  expect(currencyLabels({ symbol: '\u200e₪', code: 'ILS' })).toEqual(['₪', '\u200e₪', 'ILS'])
  expect(currencyLabels({ symbol: '', code: 'XYZ' })).toEqual(['XYZ'])
  expect(currencyLabels(undefined)).toEqual([])
})

describe('parseAmountInput signs', () => {
  it('reads a leading plus, before or after the label, as positive; refuses a doubled or lone sign', () => {
    expect(parseAmountInput('+$12.50', EN_US_RECIPE, { labels: ['$'] })).toEqual({ kind: 'amount', value: '12.5' })
    expect(parseAmountInput('$+12.50', EN_US_RECIPE, { labels: ['$'] })).toEqual({ kind: 'amount', value: '12.5' })
    expect(parseAmountInput('+12,50 €', DE, { labels: ['€'] })).toEqual({ kind: 'amount', value: '12.5' })
    expect(parseAmountInput('+−5', DE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('+-5', DE)).toEqual({ kind: 'invalid' })
    expect(parseAmountInput('+', DE)).toEqual({ kind: 'invalid' })
  })
})
