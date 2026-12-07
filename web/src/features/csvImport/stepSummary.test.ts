import i18n from '@/app/i18n'
import { parseCsvText } from './parse'
import { INITIAL_AI, prepareRows, type WizardAnswers } from './prepare'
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
  stepSummary('payee', { answers, rows: prepareRows(FILE, answers, new Map()), ai, account: () => null, currencyCode: () => null, t: i18n.t, language: 'en' })

describe('the Payee step summary', () => {
  it('a payee column matched with AI reads as matched, never the bank’s raw text', () => {
    expect(summary({ ...INITIAL_AI, payees: true })).toBe('Matched with AI')
  })

  it('a payee column read as names, or the AI not used, shows the column’s names', () => {
    expect(summary({ ...INITIAL_AI, payees: false })).toBe('STARBUCKS NYC')
    expect(summary(undefined)).toBe('STARBUCKS NYC')
  })
})
