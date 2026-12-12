import i18n from '@/app/i18n'
import type { AppActivityItemDto } from '@/api/dto/apps'
import { activityEntryText, activityItemText, activitySummaryText } from './activityText'

type WriteItem = Extract<AppActivityItemDto, { type: 'write' }>
type ReadsItem = Extract<AppActivityItemDto, { type: 'reads' }>

const write = (subject: string, verb: string): WriteItem => ({
  type: 'write', clientId: 'e1000000-0000-0000-0000-000000000003', appName: 'Notes', source: 'app', subject, verb,
  day: '2026-12-08', at: '2026-12-08 10:00:00', outcome: 'ok', count: 1, counts: null, link: null,
})

const reads = (subject: string, verb: string, count: number): ReadsItem => ({
  type: 'reads', clientId: 'e1000000-0000-0000-0000-000000000003', appName: 'Notes', source: 'app', subject, verb,
  day: '2026-12-08', at: '2026-12-08 10:00:00', outcome: null, count, counts: { ok: count, refused: 0, failed: 0 }, link: null,
})

const en = i18n.getFixedT('en')
const ru = i18n.getFixedT('ru')

it('composes an entry as "Subject: verb"', () => {
  expect(activityEntryText(en, write('transaction', 'added'))).toBe('Transaction: added')
  expect(activityEntryText(en, write('debt', 'paid_off'))).toBe('Debt: paid off')
})

it('composes a summary with the collective subject and a plural count', () => {
  expect(activitySummaryText(en, reads('transaction', 'read', 14), 'en')).toBe('Transactions: read 14 times')
  expect(activitySummaryText(en, reads('transaction', 'read', 1), 'en')).toBe('Transactions: read 1 time')
  expect(activitySummaryText(ru, reads('transaction', 'read', 1), 'ru')).toBe('Транзакции: прочитано 1 раз')
  expect(activitySummaryText(ru, reads('transaction', 'read', 3), 'ru')).toBe('Транзакции: прочитано 3 раза')
  expect(activitySummaryText(ru, reads('request', 'denied', 12), 'ru')).toBe('Запросы: отказано 12 раз')
})

it('falls back by item type for unknown codes: a request subject, read on a summary, changed otherwise', () => {
  expect(activityEntryText(en, write('future_thing', 'added'))).toBe('Request: added')
  expect(activityEntryText(en, write('transaction', 'future_verb'))).toBe('Transaction: changed')
  expect(activitySummaryText(en, reads('future_thing', 'read', 2), 'en')).toBe('Requests: read 2 times')
  expect(activitySummaryText(en, reads('transaction', 'future_verb', 2), 'en')).toBe('Transactions: read 2 times')
  for (const code of ['', 'constructor', '__proto__', 'toString', 'transaction.x', '../subject', 'Transaction', 'apps.activity.subject.account']) {
    expect(activityEntryText(en, write(code, code))).toBe('Request: changed')
    expect(activitySummaryText(en, reads(code, code, 2), 'en')).toBe('Requests: read 2 times')
  }
})

it('renders an entry that stands for repeats with their number', () => {
  expect(activityItemText(en, { ...write('request', 'denied'), count: 3 }, 'en')).toBe('Requests: denied 3 times')
  expect(activityItemText(en, { ...write('category', 'added'), count: 2 }, 'en')).toBe('Categories: added 2 times')
  expect(activityItemText(ru, { ...write('request', 'sent'), count: 2 }, 'ru')).toMatch(/2 раза$/)
  expect(activityItemText(en, { ...write('transaction', 'future_verb'), count: 2 }, 'en')).toBe('Transactions: changed 2 times')
})

it('renders a reads item as a summary and anything else as an entry', () => {
  expect(activityItemText(en, reads('transaction', 'read', 14), 'en')).toBe('Transactions: read 14 times')
  expect(activityItemText(en, write('account', 'changed'), 'en')).toBe('Account: changed')
  const future = { ...write('account', 'changed'), type: 'bulk' } as unknown as AppActivityItemDto
  expect(activityItemText(en, future, 'en')).toBe('Account: changed')
  const futureVerb = { ...write('account', 'future_verb'), type: 'bulk' } as unknown as AppActivityItemDto
  expect(activityItemText(en, futureVerb, 'en')).toBe('Account: changed')
})
