import i18n from '@/app/i18n'
import { parseCsvText } from './parse'
import { INITIAL_AI, prepareRows, type WizardAnswers } from './prepare'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe } from '@/test/fixtures'
import { stepSummary } from './stepSummary'

const FILE = parseCsvText('Date,Amount,Details,Shop\n2026-01-02,-5.50,CARD 1,STARBUCKS NYC\n')
const answers: WizardAnswers = {
  account: { kind: 'existing', accountId: 'a1' },
  date: { column: 0, order: 'ymd' },
  amount: { mode: 'single', column: 1, inColumn: null, outColumn: null, flip: false, sep: '.' },
  description: 2,
  extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' },
  ai: { ...INITIAL_AI },
}

const summary = (ai: WizardAnswers['ai'] | undefined) =>
  stepSummary('payee', { answers, rows: prepareRows(FILE, answers, new Map()), ai, account: () => null, currencyCode: () => null, t: i18n.t, language: 'en', recipe: EN_US_RECIPE })

describe('the Payee step summary', () => {
  it('a payee column matched with AI reads as matched, never the bank’s raw text', () => {
    expect(summary({ ...INITIAL_AI, payees: true })).toBe('Matched with AI')
  })

  it('a payee column read as names, or the AI not used, shows the column’s names', () => {
    expect(summary({ ...INITIAL_AI, payees: false })).toBe('STARBUCKS NYC')
    expect(summary(undefined)).toBe('STARBUCKS NYC')
  })
})

describe('the Amount step summary', () => {
  const amounts = (csv: string) => {
    const file = parseCsvText(csv)
    return stepSummary('amount', { answers, rows: prepareRows(file, answers, new Map()), account: () => null, currencyCode: () => null, t: i18n.t, language: 'en', recipe: fixtureDeRecipe })
  }

  it('writes signed amounts in the number format with at least two decimals', () => {
    expect(amounts('Date,Amount,Details,Shop\n2026-01-02,-1234.5,a,b\n2026-01-03,1.2,a,b\n')).toBe('\u22121.234,50 · +1,20')
  })

  it('keeps every digit of a long amount', () => {
    expect(amounts('Date,Amount,Details,Shop\n2026-01-02,0.12345678901234567891,a,b\n')).toBe('+0,12345678901234567891')
  })
})
