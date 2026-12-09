import { moneyFormatter } from '@/lib/money'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe } from '@/test/fixtures'
import { cellMoney, cutForms, sumMoney } from './cellMoney'

const usd = { id: 'usd', code: 'USD', symbol: '$', name: 'Dollar', fractionDigits: 2 } as never
const irr = { id: 'irr', code: 'IRR', symbol: 'IRR', name: 'Rial', fractionDigits: 0 } as never
const en = moneyFormatter({ recipe: EN_US_RECIPE, lang: 'en' })
const ruOnUs = moneyFormatter({ recipe: EN_US_RECIPE, lang: 'ru' })
const ruOnDe = moneyFormatter({ recipe: fixtureDeRecipe, lang: 'ru' })

it('writes the amount as it is, rounded to the currency', () => {
  expect(cellMoney('1234567.891', usd, 0, en)).toBe('1,234,567.89')
  // the noise a float sum can carry past the currency's digits never shows
  expect(cellMoney('5235522205.54000001', usd, 0, en)).toBe('5,235,522,205.54')
  expect(cellMoney('20890658014', irr, 0, en)).toBe('20,890,658,014')
  expect(cellMoney('1234567.891', usd, 0, ruOnDe)).toBe('1.234.567,89')
})

it('in whole units, then short, at the narrower levels', () => {
  expect(cellMoney('1234567.891', usd, 1, en)).toBe('1,234,568')
  // two amounts that read the same exactly read the same in whole units
  expect(cellMoney('999.49999999', usd, 1, en)).toBe(cellMoney('999.50', usd, 1, en))
  expect(cellMoney('-20890658014', irr, 2, en)).toBe('−20.9B')
  expect(cellMoney('20890658014', irr, 2, ruOnUs)).toBe('20.9 млрд')
  expect(cellMoney('20890658014', irr, 2, ruOnDe)).toBe('20,9 млрд')
  // shortened from the figure as shown (1,050.00), not from the raw amount (which reads 1K)
  expect(cellMoney('1049.99999999', usd, 2, en)).toBe('1.1K')
})

it('keeps every digit below a thousand, at every level', () => {
  expect(cellMoney('950.4', usd, 2, en)).toBe('950.40')
  // a small amount keeps its decimals at every level: whole units would change what it says
  expect(cellMoney('0.05', usd, 1, en)).toBe('0.05')
  expect(cellMoney('-0.24', usd, 2, en)).toBe('−0.24')
  // the threshold is the whole-rounded amount: 999.5 reads 1,000 in whole units
  expect(cellMoney('999.49', usd, 1, en)).toBe('999.49')
  expect(cellMoney('999.5', usd, 1, en)).toBe('1,000')
})

it('a sum is rounded to its currency, its own digits kept up to there', () => {
  expect(sumMoney(en, '1049.99999999', usd)).toBe('1,050.00')
  expect(sumMoney(en, '12.5', undefined)).toBe('12.5')
  expect(sumMoney(en, '12.345', undefined)).toBe('12.35')
  expect(sumMoney(ruOnDe, '-1234.5', usd)).toBe('−1.234,50')
})

it('cuts a sum to its short forms only from a thousand up', () => {
  expect(cutForms('950.4', usd, en)).toEqual(['950.40'])
  expect(cutForms('54455094.34', usd, en)).toEqual(['54,455,094.34', '54.5M', '54M'])
  // the short forms come from the figure as shown, so they agree with it
  expect(cutForms('1049.99999999', usd, en)).toEqual(['1,050.00', '1.1K', '1K'])
  expect(cutForms('20890658014', irr, ruOnDe)).toEqual(['20.890.658.014', '20,9 млрд', '21 млрд'])
})
