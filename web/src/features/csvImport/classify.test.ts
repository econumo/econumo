import { describe, expect, it } from 'vitest'
import type { ClassifyRowsResultDto } from '@/api/dto/imports'
import { CLASSIFY_MAX_BYTES, classifyChunks, countBucket, effectiveAi, filledCounts, mergeClassifications, type ClassifyOffered } from './classify'
import { parseCsvText } from './parse'
import { INITIAL_AI, type PreparedRow, type RowFix, type WizardAnswers } from './prepare'

function answers(overrides: Partial<WizardAnswers> = {}): WizardAnswers {
  return {
    account: { kind: 'existing', accountId: 'acc-1' },
    date: { column: 0, order: 'ymd' },
    amount: { mode: 'single', column: 1, inColumn: null, outColumn: null, flip: false, sep: '.' },
    description: 2,
    extras: { payee: null, category: null, tag: null, labels: null, labelsSeparator: ';' },
    ai: { ...INITIAL_AI },
    ...overrides,
  }
}

const all: ClassifyOffered = { rules: true, ai: true, payees: true, create: true }
const noFixes = new Map<number, RowFix>()

describe('classifyChunks', () => {
  it('sends each readable row by its index among the file rows, its type and texts, never its amount or date', () => {
    const file = parseCsvText(
      'Date,Amount,Details,Shop\n2026-01-02,-5.50,Coffee 12.50 card,Cafe\n,,,\nsomeday,1.00,Broken,X\n2026-01-04,100.00,Salary,Acme\n',
    )
    const [chunk, ...rest] = classifyChunks(file, answers(), noFixes, all)
    expect(rest).toEqual([])
    expect(chunk).toEqual({
      accountId: 'acc-1',
      runId: '',
      options: { aiCategories: false, newCategories: false, aiPayees: true, newPayees: false },
      rows: [
        { key: '0', type: 'expense', text: 'Coffee 12.50 card', payee: null },
        { key: '2', type: 'income', text: 'Salary', payee: null },
      ],
    })
    expect(JSON.stringify(chunk)).not.toMatch(/2026|5\.50|100\.00/)
  })

  it('asks the same of an edited row as of the file: an edit never reaches the server here', () => {
    const file = parseCsvText('Date,Amount,Details,Shop\n2026-01-02,-5.50,Coffee,Cafe\n2026-01-04,100.00,Salary,Acme\n')
    const withShop = answers({ extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' } })
    const edited = new Map<number, RowFix>([
      [2, { edit: { description: 'my distinctive memo', type: 'income', amount: '9', category: { newName: 'Treats', kind: 'income' }, payee: { newName: 'Mine' } } }],
    ])
    const chunks = classifyChunks(file, withShop, edited, all)
    expect(chunks).toEqual(classifyChunks(file, withShop, noFixes, all))
    expect(JSON.stringify(chunks)).not.toMatch(/distinctive|Treats|Mine/)
  })

  it('keeps the file-row index across a blank row', () => {
    const file = {
      ...parseCsvText('Date,Amount,Details\n2026-01-02,-1.00,A\n'),
      rows: [['2026-01-02', '-1.00', 'A'], ['', ' ', ''], ['2026-01-03', '-2.00', 'B']],
      rawLines: ['2026-01-02,-1.00,A', ', ,', '2026-01-03,-2.00,B'],
      rowLines: [2, 3, 4],
    }
    expect(classifyChunks(file, answers(), noFixes, all)[0].rows.map((r) => r.key)).toEqual(['0', '2'])
  })

  it('sends a typed fix as readable, and a new account as no account', () => {
    const file = parseCsvText('Date,Amount,Details\nsomeday,1.00,Broken\n')
    expect(classifyChunks(file, answers(), noFixes, all)).toEqual([])
    const [chunk] = classifyChunks(file, answers({ account: { kind: 'new', name: 'X', currencyId: 'c' } }), new Map([[2, { date: '2026-01-01' }]]), all)
    expect(chunk.accountId).toBeNull()
    expect(chunk.rows).toEqual([{ key: '0', type: 'income', text: 'Broken', payee: null }])
  })

  it('sends a chosen payee cell for the rules, Match or not, cut to what the server takes', () => {
    const file = parseCsvText(`Date,Amount,Details,Shop\n2026-01-02,-5.50,${'d'.repeat(600)},${'p'.repeat(300)}\n`)
    const withPayee = answers({ extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' } })
    const [row] = classifyChunks(file, withPayee, noFixes, all)[0].rows
    expect(row.text).toHaveLength(500)
    expect(row.payee).toHaveLength(200)
    // Match unticked, or the AI not offered: the rules still match the payee field
    expect(classifyChunks(file, { ...withPayee, ai: { ...INITIAL_AI, payees: false } }, noFixes, all)[0].rows[0].payee).toBe('p'.repeat(200))
    expect(classifyChunks(file, withPayee, noFixes, { ...all, ai: false })[0].rows[0].payee).toBe('p'.repeat(200))
    expect(classifyChunks(file, answers(), noFixes, all)[0].rows[0].payee).toBeNull()
  })

  it('masks the options by what is offered', () => {
    const file = parseCsvText('Date,Amount,Details,Cat\n2026-01-02,-5.50,Coffee,Food\n')
    const asked = answers({ ai: { categories: true, newCategories: true, payees: true, newPayees: true } })
    const options = (a: WizardAnswers, offered: ClassifyOffered) => classifyChunks(file, a, noFixes, offered)[0].options
    expect(options(asked, all)).toEqual({ aiCategories: true, newCategories: true, aiPayees: true, newPayees: true })
    expect(options(asked, { ...all, create: false })).toEqual({ aiCategories: true, newCategories: false, aiPayees: true, newPayees: false })
    expect(options(asked, { ...all, ai: false })).toEqual({ aiCategories: false, newCategories: false, aiPayees: false, newPayees: false })
    // a payee column without a description is merchant text only while the payees are matched
    const payeeOnly = answers({ description: null, extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' }, ai: { categories: true, newCategories: false, payees: false, newPayees: false } })
    expect(effectiveAi(payeeOnly, all).categories).toBe(false)
    expect(effectiveAi({ ...payeeOnly, ai: { ...payeeOnly.ai, payees: true } }, all).categories).toBe(true)
    expect(effectiveAi({ ...payeeOnly, ai: { ...payeeOnly.ai, payees: true } }, { ...all, payees: false }).categories).toBe(false)
    // no decision model: the payees are not matched, the categories still are
    expect(options(asked, { ...all, payees: false })).toEqual({ aiCategories: true, newCategories: true, aiPayees: false, newPayees: false })
    // a category column is used as it is: nothing to ask about categories
    const withCategory = { ...asked, extras: { ...asked.extras, category: 3 } }
    expect(options(withCategory, all)).toEqual({ aiCategories: false, newCategories: false, aiPayees: true, newPayees: true })
    expect(effectiveAi({ ...asked, ai: { ...asked.ai, payees: false } }, all).newPayees).toBe(false)
  })

  it('asks the AI nothing without a merchant text: no description and no payee column', () => {
    const asked = answers({ ai: { categories: true, newCategories: true, payees: true, newPayees: true } })
    const none = { categories: false, newCategories: false, payees: false, newPayees: false }
    expect(effectiveAi({ ...asked, description: null }, all)).toEqual(none)
    expect(effectiveAi({ ...asked, description: null, extras: { ...asked.extras, payee: 3 } }, all)).toEqual({ categories: true, newCategories: true, payees: true, newPayees: true })
  })

  it('asks nothing for accounts from a column, nor without an account', () => {
    const file = parseCsvText('Date,Amount,Details,Acc\n2026-01-02,-5.50,Coffee,Cash\n')
    const column = answers({ account: { kind: 'column', column: 3, currencyColumn: null, currencyId: 'c', overrides: {}, currencies: {} } })
    expect(classifyChunks(file, column, noFixes, { rules: false, ai: true, payees: true, create: true })).toEqual([])
    expect(classifyChunks(file, answers({ account: null }), noFixes, all)).toEqual([])
  })

  it('answers [] when no readable row has text', () => {
    const file = parseCsvText('Date,Amount,Details\n2026-01-02,-5.50,\n')
    expect(classifyChunks(file, answers(), noFixes, all)).toEqual([])
    expect(classifyChunks(file, answers({ description: null }), noFixes, all)).toEqual([])
  })

  it('cuts at 500 rows', () => {
    const lines = Array.from({ length: 1001 }, (_, i) => `2026-01-02,-1.00,Shop ${i}`).join('\n')
    const chunks = classifyChunks(parseCsvText(`Date,Amount,Details\n${lines}\n`), answers(), noFixes, all)
    expect(chunks.map((c) => c.rows.length)).toEqual([500, 500, 1])
    expect(chunks[2].rows[0].key).toBe('1000')
  })

  it('cuts at 512 KiB of encoded request, counting multi-byte text in bytes', () => {
    // 400 runes of a 3-byte character: 500 rows are 200k characters but 600 KB
    const text = '€'.repeat(400)
    const lines = Array.from({ length: 700 }, () => `2026-01-02,-1.00,${text}`).join('\n')
    const chunks = classifyChunks(parseCsvText(`Date,Amount,Details\n${lines}\n`), answers(), noFixes, all)
    expect(chunks.length).toBeGreaterThan(1)
    for (const chunk of chunks) {
      const size = new TextEncoder().encode(JSON.stringify({ ...chunk, runId: crypto.randomUUID() })).length
      expect(size).toBeLessThanOrEqual(CLASSIFY_MAX_BYTES)
      expect(chunk.rows.length).toBeLessThan(500)
    }
    // the first chunk is filled up to the limit
    const first = chunks[0]
    const grown = { ...first, runId: crypto.randomUUID(), rows: [...first.rows, chunks[1].rows[0]] }
    expect(new TextEncoder().encode(JSON.stringify(grown)).length).toBeGreaterThan(CLASSIFY_MAX_BYTES)
    expect(chunks.reduce((n, c) => n + c.rows.length, 0)).toBe(700)
  })
})

describe('mergeClassifications', () => {
  const result = (over: Partial<ClassifyRowsResultDto>): ClassifyRowsResultDto => ({ rows: [], aiSkipped: '', aiCapped: 0, canCreate: true, ...over })

  it('merges the chunks by key, sums the capped rows and takes the worst AI reason', () => {
    const row = (key: string) => ({ key, skip: false, skipRuleId: null, category: null, payee: null, tag: null, labels: [] })
    const merged = mergeClassifications([
      result({ rows: [row('0')], aiCapped: 2, aiSkipped: 'limited' }),
      result({ rows: [{ ...row('1'), labels: null as never }], aiCapped: 3, aiSkipped: 'failed', canCreate: false }),
    ])
    expect([...merged.byKey.keys()]).toEqual(['0', '1'])
    expect(merged.byKey.get('1')?.labels).toEqual([])
    expect(merged).toMatchObject({ aiCapped: 5, aiSkipped: 'failed', canCreate: false })
    // "off" holds for the file only when every answer says so
    expect(mergeClassifications([result({ aiSkipped: 'off' }), result({ aiSkipped: 'off' })]).aiSkipped).toBe('off')
    expect(mergeClassifications([result({}), result({ aiSkipped: 'off' })]).aiSkipped).toBe('')
    expect(mergeClassifications([result({})]).aiSkipped).toBe('')
  })

  it('a re-ask answered "off" keeps the run’s earlier AI answers in play', () => {
    const earlier = mergeClassifications([result({})])
    expect(mergeClassifications([result({ aiSkipped: 'off' })], earlier).aiSkipped).toBe('')
    const allOff = mergeClassifications([result({ aiSkipped: 'off' })])
    expect(mergeClassifications([result({ aiSkipped: 'off' })], allOff).aiSkipped).toBe('off')
  })
})

describe('metric counts', () => {
  it('buckets a count', () => {
    expect([0, 1, 9, 10, 49, 50, 199, 200, 5000].map(countBucket)).toEqual(['0', '1-9', '1-9', '10-49', '10-49', '50-199', '50-199', '200+', '200+'])
  })

  it('counts the rows that will be imported a rule or the AI filled something in on', () => {
    const row = (over: Partial<PreparedRow>): PreparedRow => ({
      fileRow: 2, raw: '', status: 'ok', reason: null, date: '2026-01-02', time: null, amount: '-1', account: null,
      description: '', payee: '', category: '', tag: '', labels: '', ...over,
    })
    const rows = [
      row({ filledBy: { category: 'rule', payee: 'ai' } }),
      row({ filledBy: { labels: 'rule' } }),
      row({ filledBy: { payee: 'ai' } }),
      row({ status: 'skipped', reason: 'rule_skipped', filledBy: { category: 'rule' } }),
      row({}),
    ]
    expect(filledCounts(rows)).toEqual({ rules: 2, ai: 2 })
  })
})
