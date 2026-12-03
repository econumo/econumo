import { cellMoney, cutForms } from './cellMoney'

const usd = { id: 'usd', code: 'USD', symbol: '$', name: 'Dollar', fractionDigits: 2 } as never
const irr = { id: 'irr', code: 'IRR', symbol: 'IRR', name: 'Rial', fractionDigits: 0 } as never

it('writes the amount as it is, rounded to the currency', () => {
  expect(cellMoney('1234567.891', usd, 0, 'en')).toBe('1,234,567.89')
  // the noise a float sum can carry past the currency's digits never shows
  expect(cellMoney('5235522205.54000001', usd, 0, 'en')).toBe('5,235,522,205.54')
  expect(cellMoney('20890658014', irr, 0, 'en')).toBe('20,890,658,014')
})

it('in whole units, then short, at the narrower levels', () => {
  expect(cellMoney('1234567.891', usd, 1, 'en')).toBe('1,234,568')
  // two amounts that read the same exactly read the same in whole units
  expect(cellMoney('999.49999999', usd, 1, 'en')).toBe(cellMoney('999.50', usd, 1, 'en'))
  expect(cellMoney('-20890658014', irr, 2, 'en')).toBe('-20.9B')
  expect(cellMoney('20890658014', irr, 2, 'ru')).toBe('20,9 млрд')
})

it('keeps every digit below a thousand, at every level', () => {
  expect(cellMoney('950.4', usd, 2, 'en')).toBe('950.40')
  // a small amount keeps its decimals at every level: whole units would change what it says
  expect(cellMoney('0.05', usd, 1, 'en')).toBe('0.05')
  expect(cellMoney('-0.24', usd, 2, 'en')).toBe('-0.24')
  expect(cutForms('950.4', 'en', (v) => `${v}!`)).toEqual(['950.4!'])
  expect(cutForms('54455094.34', 'en', (v) => v)).toEqual(['54455094.34', '54.5M', '54M'])
  // the short forms come from the figure as shown, so they agree with it
  expect(cutForms('1049.99999999', 'en', () => '1,050')).toEqual(['1,050', '1.1K', '1K'])
  expect(cutForms('20890658014', 'ru', (v) => v)).toEqual(['20890658014', '20,9\u00a0млрд', '21\u00a0млрд'])
})
