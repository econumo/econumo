import { describe, expect, it } from 'vitest'
import { parseCsvText } from './parse'
import type { ClassifyRowResultDto } from '@/api/dto/imports'
import type { Classification } from './classify'
import { buildUpload, compactFix, countsAsFailed, INITIAL_AI, prepareRows, pruneFixes, summarize, withoutEdits } from './prepare'
import type { ClassifyOverlay, PreparedRow, RowEdit, RowFix, WizardAnswers } from './prepare'

function answers(overrides: Partial<WizardAnswers> = {}): WizardAnswers {
  return {
    account: { kind: 'existing', accountId: 'acc-1' },
    date: { column: 0, order: 'dmy' },
    amount: { mode: 'single', column: 1, inColumn: null, outColumn: null, flip: false, sep: ',' },
    description: 2,
    extras: { payee: null, category: null, tag: null, labels: null, labelsSeparator: ';' },
    ai: { ...INITIAL_AI },
    ...overrides,
  }
}

const noFixes = new Map<number, RowFix>()

const STATEMENT = 'Datum;Betrag;Text\n04.03.2026;-4,50;Kaffee\nirgendwann;12,00;Miete\n'

describe('prepareRows', () => {
  it('leaves out a row with more distinct labels than a transaction holds, as the server would refuse it', () => {
    const many = Array.from({ length: 51 }, (_, i) => `t${i}`).join('|')
    // 50 distinct names once letter case and blanks are folded, like the server counts them
    const fifty = [...Array.from({ length: 50 }, (_, i) => `t${i}`), 'T0', ' ', 't1'].join('|')
    const file = parseCsvText(`Datum;Betrag;Text;Tags\n04.03.2026;-4,50;a;${many}\n05.03.2026;-1,00;b;${fifty}\n`)
    const rows = prepareRows(file, answers({ extras: { payee: null, category: null, tag: null, labels: 3, labelsSeparator: '|' } }), noFixes)
    expect(rows.map((r) => [r.status, r.reason])).toEqual([
      ['skipped', 'too_many_labels'],
      ['ok', null],
    ])
    expect(summarize(rows).byReason).toEqual({ too_many_labels: 1 })
  })

  it('turns readable rows into transactions numbered as file lines (header = 1) with the raw line', () => {
    const [row] = prepareRows(parseCsvText(STATEMENT), answers(), noFixes)
    expect(row).toEqual({
      fileRow: 2,
      raw: '04.03.2026;-4,50;Kaffee',
      status: 'ok',
      reason: null,
      date: '2026-03-04',
      time: null,
      amount: '-4.50',
      account: null,
      description: 'Kaffee',
      payee: '',
      category: '',
      tag: '',
      labels: '',
    })
  })

  it('skips a row whose date cannot be read, and a date fix makes it a transaction', () => {
    const file = parseCsvText(STATEMENT)
    expect(prepareRows(file, answers(), noFixes)[1]).toMatchObject({
      fileRow: 3,
      status: 'skipped',
      reason: 'no_date',
      date: null,
      amount: '12.00',
    })
    const fixed = prepareRows(file, answers(), new Map([[3, { date: '2026-03-04' }]]))[1]
    expect(fixed).toMatchObject({ status: 'ok', reason: null, date: '2026-03-04', time: null })
  })

  it('ignores a fix for a row that reads on its own', () => {
    const rows = prepareRows(parseCsvText(STATEMENT), answers(), new Map([[2, { date: '2026-01-01', amount: '9' }]]))
    expect(rows[0]).toMatchObject({ date: '2026-03-04', amount: '-4.50' })
  })

  it('takes an amount fix as a plain signed decimal, unflipped', () => {
    const file = parseCsvText('Datum;Betrag;Text\n04.03.2026;n/a;Kaffee\n')
    const a = answers({ amount: { ...answers().amount, flip: true } })
    expect(prepareRows(file, a, noFixes)[0]).toMatchObject({ status: 'skipped', reason: 'no_amount' })
    expect(prepareRows(file, a, new Map([[2, { amount: '-4.50' }]]))[0]).toMatchObject({ status: 'ok', amount: '-4.50' })
    expect(prepareRows(file, a, new Map([[2, { amount: '4,50' }]]))[0]).toMatchObject({ reason: 'no_amount' })
  })

  it('marks a row the user skipped', () => {
    const rows = prepareRows(parseCsvText(STATEMENT), answers(), new Map([[3, 'skip' as const]]))
    expect(rows[1]).toMatchObject({ status: 'skipped', reason: 'user_skipped' })
  })

  it('drops a skip once the row reads on its own', () => {
    const rows = prepareRows(parseCsvText(STATEMENT), answers(), new Map([[2, 'skip' as const]]))
    expect(rows[0]).toMatchObject({ status: 'ok', reason: null })
  })

  it('skips a footer line that has no date', () => {
    const rows = prepareRows(parseCsvText(`${STATEMENT}Closing balance;1.234,56\n`), answers(), noFixes)
    expect(rows[2]).toMatchObject({ fileRow: 4, status: 'skipped', reason: 'no_date', amount: '1234.56' })
  })

  it('leaves fully blank rows out entirely', () => {
    const rows = prepareRows(parseCsvText(`${STATEMENT};;\n\n`), answers(), noFixes)
    expect(rows).toHaveLength(2)
  })

  it('needs at least one of the two amount cells in two-column mode', () => {
    const file = parseCsvText('Date,In,Out\n2026-03-04,,\n2026-03-05,,4.50\n2026-03-06,10,\n')
    const a = answers({
      date: { column: 0, order: 'ymd' },
      amount: { mode: 'dual', column: null, inColumn: 1, outColumn: 2, flip: false, sep: '.' },
      description: null,
    })
    const rows = prepareRows(file, a, noFixes)
    expect(rows.map((r) => [r.reason, r.amount])).toEqual([
      ['no_amount', null],
      [null, '-4.50'],
      [null, '10'],
    ])
  })

  it('reads the account per row and skips rows without one', () => {
    const file = parseCsvText('d,a,acc\n2026-03-04,1, Cash \n2026-03-05,2,\n')
    const a = answers({
      account: { kind: 'column', column: 2, currencyColumn: null, currencyId: '', overrides: {}, currencies: {} },
      date: { column: 0, order: 'ymd' },
      amount: { ...answers().amount, sep: '.' },
      description: null,
    })
    const rows = prepareRows(file, a, noFixes)
    expect(rows.map((r) => [r.account, r.reason])).toEqual([
      ['Cash', null],
      [null, 'no_account'],
    ])
  })

  it('skips every row when no date or amount column is chosen', () => {
    const file = parseCsvText(STATEMENT)
    expect(prepareRows(file, answers({ date: { column: null, order: 'dmy' } }), noFixes)[0].reason).toBe('no_date')
    const noAmount = answers({ amount: { ...answers().amount, column: null } })
    expect(prepareRows(file, noAmount, noFixes)[0].reason).toBe('no_amount')
  })
})

function row(overrides: Partial<PreparedRow>): PreparedRow {
  return {
    fileRow: 1,
    raw: '',
    status: 'ok',
    reason: null,
    date: '2026-03-04',
    time: null,
    amount: '1',
    account: null,
    description: '',
    payee: '',
    category: '',
    tag: '',
    labels: '',
    ...overrides,
  }
}

describe('row numbers', () => {
  const FILE = 'Datum;Betrag;Text\n\n04.03.2026;-4,50;"zwei\nZeilen"\nirgendwann;12,00;Miete\n'

  it('name the line the row starts on, past blank lines and multi-line cells', () => {
    const rows = prepareRows(parseCsvText(FILE), answers(), noFixes)
    expect(rows.map((r) => r.fileRow)).toEqual([3, 5])
  })

  it('key fixes, and pruning finds the row by its line', () => {
    const file = parseCsvText(FILE)
    expect(prepareRows(file, answers(), new Map([[5, { date: '2026-03-05' }]]))[1]).toMatchObject({ status: 'ok', date: '2026-03-05' })
    const fixes = new Map<number, RowFix>([[5, { date: '2026-03-05' }], [3, { date: '2026-01-01' }]])
    const pruned = pruneFixes(file, answers(), fixes)
    expect([...pruned.entries()]).toEqual([[5, { date: '2026-03-05' }]])
  })
})

describe('pruneFixes', () => {
  // Betrag2 holds a readable amount where Betrag has none
  const file = parseCsvText('Datum;Betrag;Text;Betrag2;Konto\n04.03.2026;n/a;Kaffee;-5,00;\nirgendwann;n/a;Miete;-7,00;Bar\n')
  const onAmount2 = answers({ amount: { ...answers().amount, column: 3 } })

  it('drops a typed amount once the row reads its own, so going back does not revive it', () => {
    const fixes = new Map<number, RowFix>([[2, { amount: '-10' }]])
    const pruned = pruneFixes(file, onAmount2, fixes)
    expect(pruned.has(2)).toBe(false)
    expect(prepareRows(file, answers(), pruned)[0]).toMatchObject({ status: 'skipped', reason: 'no_amount' })
  })

  it('keeps the part of a fix the row still needs', () => {
    const pruned = pruneFixes(file, onAmount2, new Map<number, RowFix>([[3, { date: '2026-03-05', amount: '-10' }]]))
    expect(pruned.get(3)).toEqual({ date: '2026-03-05' })
  })

  it('drops a skip once the row is readable, and keeps it while it is not', () => {
    const fixes = new Map<number, RowFix>([
      [2, 'skip'],
      [3, 'skip'],
    ])
    const pruned = pruneFixes(file, onAmount2, fixes)
    expect([...pruned]).toEqual([[3, 'skip']])
    const byColumn = answers({ ...onAmount2, date: { column: 0, order: 'dmy' }, account: { kind: 'column', column: 4, currencyColumn: null, currencyId: '', overrides: {}, currencies: {} } })
    expect(pruneFixes(file, byColumn, new Map<number, RowFix>([[2, 'skip']])).get(2)).toBe('skip')
  })

  it('returns the same map when nothing is stale', () => {
    const fixes = new Map<number, RowFix>([[2, { amount: '-10' }]])
    expect(pruneFixes(file, answers(), fixes)).toBe(fixes)
  })
})

describe('summarize', () => {
  it('counts and spans the dates of the transactions', () => {
    const s = summarize([
      row({ amount: '0.10', date: '2026-03-05' }),
      row({ amount: '0.20', date: '2026-03-01' }),
      row({ amount: '-0.10', date: '2026-03-09' }),
      row({ amount: '-0.20' }),
      row({ status: 'skipped', reason: 'no_date', date: null, amount: '100' }),
      row({ status: 'skipped', reason: 'no_date', date: '2027-01-01', amount: null }),
      row({ status: 'skipped', reason: 'user_skipped' }),
    ])
    expect(s).toEqual({
      total: 7,
      skipped: 3,
      byReason: { no_date: 2, user_skipped: 1 },
      firstDate: '2026-03-01',
      lastDate: '2026-03-09',
    })
  })

  it('reports no dates for nothing to import', () => {
    expect(summarize([])).toEqual({
      total: 0,
      skipped: 0,
      byReason: {},
      firstDate: null,
      lastDate: null,
    })
  })
})

describe('buildUpload', () => {
  it('uploads only transactions, keeps their file rows aligned and writes the time of day', () => {
    const rows = [
      row({ fileRow: 2, date: '2026-03-04', time: '14:05:09', amount: '-4.5', description: 'Lunch' }),
      row({ fileRow: 3, status: 'skipped', reason: 'no_date', date: null }),
      row({ fileRow: 4, date: '2026-03-05', amount: '10', description: 'Pay' }),
    ]
    const upload = buildUpload(rows, answers())
    expect(upload.header).toEqual(['date', 'amount', 'description'])
    expect(upload.rows).toEqual([
      ['2026-03-04 14:05:09', '-4.5', 'Lunch'],
      ['2026-03-05', '10', 'Pay'],
    ])
    expect(upload.fileRows).toEqual([2, 4])
    expect(upload.mapping).toEqual({
      account: null,
      date: 'date',
      amount: 'amount',
      amountInflow: null,
      amountOutflow: null,
      category: null,
      description: 'description',
      payee: null,
      tag: null,
      labels: null,
    })
    expect(upload.fields).toEqual({ accountId: 'acc-1', labelsSeparator: ';' })
  })

  it('sends the account per row and every mapped extra', () => {
    const a = answers({
      account: { kind: 'column', column: 5, currencyColumn: null, currencyId: '', overrides: {}, currencies: {} },
      description: null,
      extras: { payee: 3, category: 4, tag: 6, labels: 7, labelsSeparator: '|' },
    })
    const upload = buildUpload(
      [row({ account: 'Cash', payee: 'Cafe', category: 'Food', tag: 'Trip', labels: 'a|b' })],
      a,
    )
    expect(upload.header).toEqual(['date', 'amount', 'account', 'payee', 'category', 'tag', 'labels'])
    expect(upload.rows).toEqual([['2026-03-04', '1', 'Cash', 'Cafe', 'Food', 'Trip', 'a|b']])
    expect(upload.mapping).toMatchObject({ account: 'account', payee: 'payee', category: 'category', tag: 'tag', labels: 'labels', description: null })
    expect(upload.fields).toEqual({ labelsSeparator: '|' })
  })

  it('leaves the account id of a new account to the caller', () => {
    const a = answers({ account: { kind: 'new', name: 'Bank', currencyId: 'cur' } })
    expect(buildUpload([row({})], a).fields).toEqual({ labelsSeparator: ';' })
  })
})

const classified = (key: string, over: Partial<ClassifyRowResultDto> = {}): ClassifyRowResultDto => ({
  key,
  skip: false,
  skipRuleId: null,
  category: null,
  payee: null,
  tag: null,
  labels: [],
  ...over,
})

function overlay(rows: ClassifyRowResultDto[] | null, ai: Partial<WizardAnswers['ai']> = {}): ClassifyOverlay {
  const result: Classification | undefined =
    rows === null ? undefined : { byKey: new Map(rows.map((r) => [r.key, r])), aiSkipped: '', aiCapped: 0, canCreate: true }
  return { ai: { ...INITIAL_AI, ...ai }, result }
}

// rows keyed by their index among the file's rows
const SHOPS = 'Datum;Betrag;Text;Shop;Kat\n04.03.2026;-4,50;KAFFEE 123;Starbucks NYC;Food\n05.03.2026;-9,00;Rewe 77;Rewe Markt;\n06.03.2026;1,00;Old export;Export;\n'
const withShop = answers({ extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' } })

describe('prepareRows with a classification', () => {
  it('leaves out a row a skip rule matched unless it is imported anyway', () => {
    const file = parseCsvText(SHOPS)
    const o = overlay([classified('2', { skip: true, skipRuleId: 'r1' })])
    expect(prepareRows(file, answers(), noFixes, o)[2]).toMatchObject({ status: 'skipped', reason: 'rule_skipped' })
    expect(prepareRows(file, answers(), new Map([[4, { importAnyway: true }]]), o)[2]).toMatchObject({ status: 'ok', reason: null })
    expect(countsAsFailed(prepareRows(file, answers(), noFixes, o)[2])).toBe(false)
    // without a classification, today's rows
    expect(prepareRows(file, answers(), noFixes)[2]).toMatchObject({ status: 'ok' })
  })

  it('a row imported anyway keeps the category and payee its classification gave', () => {
    const file = parseCsvText(SHOPS)
    const o = overlay(
      [classified('0', { skip: true, skipRuleId: 'r1', category: { id: 'c1', name: 'Coffee', by: 'rule', isNew: false }, payee: { id: 'p1', name: 'Starbucks', by: 'ai', isNew: false } })],
      { payees: true },
    )
    const row = prepareRows(file, withShop, new Map([[2, { importAnyway: true }]]), o)[0]
    expect(row).toMatchObject({ status: 'ok', category: 'Coffee', categoryId: 'c1', payee: 'Starbucks', payeeId: 'p1' })
  })

  it('fills the roles the file has no column for, by id, marked by who filled them', () => {
    const rows = prepareRows(
      parseCsvText(SHOPS),
      answers(),
      noFixes,
      overlay([
        classified('0', {
          category: { id: 'c1', name: 'Coffee', by: 'ai', isNew: false },
          payee: { id: 'p1', name: 'Starbucks', by: 'rule', isNew: false },
          tag: { id: 't1', name: 'Trip' },
          labels: [{ id: 'l1', name: 'Home;Office' }],
        }),
        classified('1', { category: { id: null, name: 'Groceries', by: 'ai', isNew: true } }),
      ]),
    )
    expect(rows[0]).toMatchObject({
      category: 'Coffee',
      categoryId: 'c1',
      payee: 'Starbucks',
      payeeId: 'p1',
      tag: 'Trip',
      tagId: 't1',
      labels: '',
      labelRefs: [{ id: 'l1', name: 'Home;Office' }],
      filledBy: { category: 'ai', payee: 'rule', tag: 'rule', labels: 'rule' },
    })
    expect(rows[1]).toMatchObject({ category: 'Groceries', filledBy: { category: 'ai' } })
    expect(rows[1].categoryId).toBeUndefined()
    expect(rows[2].filledBy).toBeUndefined()
  })

  it('drops new names when the server says the caller may not create', () => {
    const o = overlay([
      classified('0', { category: { id: null, name: 'Groceries', by: 'ai', isNew: true }, payee: { id: null, name: 'Starbucks', by: 'ai', isNew: true } }),
      classified('1', { category: { id: 'c1', name: 'Food', by: 'rule', isNew: false } }),
    ])
    o.result!.canCreate = false
    const rows = prepareRows(parseCsvText(SHOPS), answers(), noFixes, o)
    expect(rows[0]).toMatchObject({ category: '', payee: '' })
    expect(rows[0].filledBy).toBeUndefined()
    expect(rows[1]).toMatchObject({ category: 'Food', categoryId: 'c1' })
    expect(buildUpload(rows, answers()).header).toEqual(['date', 'amount', 'description', 'categoryId'])
  })

  it('a rule category fills an empty category cell only; the AI never touches a category column', () => {
    const a = answers({ extras: { payee: null, category: 4, tag: null, labels: null, labelsSeparator: ';' } })
    const rows = prepareRows(
      parseCsvText(SHOPS),
      a,
      noFixes,
      overlay([
        classified('0', { category: { id: 'c1', name: 'Coffee', by: 'rule', isNew: false } }),
        classified('1', { category: { id: 'c2', name: 'Groceries', by: 'rule', isNew: false } }),
        classified('2', { category: { id: 'c3', name: 'Gifts', by: 'ai', isNew: false } }),
      ]),
    )
    expect(rows[0]).toMatchObject({ category: 'Food' })
    expect(rows[0].categoryId).toBeUndefined()
    expect(rows[1]).toMatchObject({ category: 'Groceries', categoryId: 'c2', filledBy: { category: 'rule' } })
    expect(rows[2].category).toBe('')
    const upload = buildUpload(rows, a)
    expect(upload.header).toEqual(['date', 'amount', 'description', 'category', 'categoryId'])
    expect(upload.rows.map((r) => [r[3], r[4]])).toEqual([['Food', ''], ['', 'c2'], ['', '']])
  })

  it('a rule payee wins over a payee column read as names', () => {
    const file = parseCsvText(SHOPS)
    const o = overlay(
      [
        classified('0', { payee: { id: 'p1', name: 'Starbucks', by: 'rule', isNew: false } }),
        classified('1', { payee: { id: 'p2', name: 'Rewe', by: 'ai', isNew: false } }),
      ],
      { payees: false },
    )
    const rows = prepareRows(file, withShop, noFixes, o)
    expect(rows[0]).toMatchObject({ payee: 'Starbucks', payeeId: 'p1', filledBy: { payee: 'rule' } })
    expect(rows[1]).toMatchObject({ payee: 'Rewe Markt' })
    expect(rows[1].payeeId).toBeUndefined()
    const upload = buildUpload(rows, withShop)
    expect(upload.rows.map((r) => [r[upload.header.indexOf('payee')], r[upload.header.indexOf('payeeId')]])).toEqual([
      ['', 'p1'],
      ['Rewe Markt', ''],
      ['Export', ''],
    ])
  })

  it('reads a payee column as merchant text with Match on: an unmatched row has no payee, never the raw cell', () => {
    const file = parseCsvText(SHOPS)
    const matched = overlay([classified('0', { payee: { id: 'p1', name: 'Starbucks', by: 'ai', isNew: false } })], { payees: true })
    const rows = prepareRows(file, withShop, noFixes, matched)
    expect(rows.map((r) => r.payee)).toEqual(['Starbucks', '', ''])
    // pending or failed: rules unknown, and still no raw cell
    expect(prepareRows(file, withShop, noFixes, overlay(null, { payees: true })).map((r) => r.payee)).toEqual(['', '', ''])
    // Match off, or the AI not offered (masked off): the column's names, as today
    expect(prepareRows(file, withShop, noFixes, overlay(null, { payees: false })).map((r) => r.payee)).toEqual(['Starbucks NYC', 'Rewe Markt', 'Export'])
    expect(prepareRows(file, withShop, noFixes).map((r) => r.payee)).toEqual(['Starbucks NYC', 'Rewe Markt', 'Export'])
  })
})

describe('pruneFixes and Import anyway', () => {
  it('keeps Import anyway on a row that reads on its own', () => {
    const file = parseCsvText(SHOPS)
    const fixes = new Map<number, RowFix>([[4, { importAnyway: true }], [3, { amount: '-1', importAnyway: true }]])
    expect([...pruneFixes(file, answers(), fixes)]).toEqual([
      [4, { importAnyway: true }],
      [3, { importAnyway: true }],
    ])
  })
})

describe('buildUpload with a classification', () => {
  const file = parseCsvText(SHOPS)

  it('sends existing entities by id and only new names by name', () => {
    const rows = prepareRows(
      file,
      answers(),
      noFixes,
      overlay([
        classified('0', {
          category: { id: 'c1', name: 'Coffee', by: 'ai', isNew: false },
          payee: { id: null, name: 'Starbucks', by: 'ai', isNew: true },
          tag: { id: 't1', name: 'Trip' },
          labels: [
            { id: 'l1', name: 'Home;Office' },
            { id: 'l2', name: 'Work' },
          ],
        }),
        classified('1', { category: { id: null, name: 'Groceries', by: 'ai', isNew: true }, payee: { id: 'p2', name: 'Rewe', by: 'rule', isNew: false } }),
      ]),
    )
    const upload = buildUpload(rows, answers())
    expect(upload.header).toEqual(['date', 'amount', 'description', 'payee', 'category', 'categoryId', 'payeeId', 'tagId', 'labelIds'])
    expect(upload.rows).toEqual([
      ['2026-03-04', '-4.50', 'KAFFEE 123', 'Starbucks', '', 'c1', '', 't1', 'l1,l2'],
      ['2026-03-05', '-9.00', 'Rewe 77', '', 'Groceries', '', 'p2', '', ''],
      ['2026-03-06', '1.00', 'Old export', '', '', '', '', '', ''],
    ])
    expect(upload.mapping).toMatchObject({ category: 'category', payee: 'payee', tag: null, labels: null, categoryId: 'categoryId', payeeId: 'payeeId', tagId: 'tagId', labelIds: 'labelIds' })
  })

  it('sends a name a classification never made, and no id columns without ids', () => {
    const rows = prepareRows(file, answers(), noFixes, overlay([classified('0', { category: { id: null, name: 'Ghost', by: 'ai', isNew: false } })]))
    const upload = buildUpload(rows, answers())
    expect(upload.header).toEqual(['date', 'amount', 'description'])
    expect(upload.mapping).not.toHaveProperty('categoryId')
  })

  it('leaves out rows a skip rule matched, and they are not failures', () => {
    const o = overlay([classified('1', { skip: true, skipRuleId: 'r1' })])
    const rows = prepareRows(file, answers(), noFixes, o)
    expect(buildUpload(rows, answers()).fileRows).toEqual([2, 4])
    expect(rows.filter(countsAsFailed)).toEqual([])
    expect(buildUpload(prepareRows(file, answers(), new Map([[3, { importAnyway: true }]]), o), answers()).fileRows).toEqual([2, 3, 4])
  })

  it('with Match on and the classification failed, uploads an empty payee column, not the raw text', () => {
    const upload = buildUpload(prepareRows(file, withShop, noFixes, overlay(null, { payees: true })), withShop)
    expect(upload.header).toContain('payee')
    expect(upload.rows.map((r) => r[upload.header.indexOf('payee')])).toEqual(['', '', ''])
  })
})

describe('row edits', () => {
  // SHOPS: rows 2 (KAFFEE, -4,50), 3 (Rewe, -9,00), 4 (Old export, 1,00)
  const file = parseCsvText(SHOPS)
  const rules = overlay([
    classified('0', {
      category: { id: 'c1', name: 'Coffee', by: 'ai', isNew: false },
      payee: { id: 'p1', name: 'Starbucks', by: 'rule', isNew: false },
      tag: { id: 't1', name: 'Trip' },
      labels: [{ id: 'l1', name: 'Home' }],
    }),
  ])
  const editOf = (edit: RowEdit, more: Exclude<RowFix, 'skip'> = {}) => new Map<number, RowFix>([[2, { ...more, edit }]])

  it('prepareRows applies an edit over the AI and rule values, keeping a rule tag the user did not change', () => {
    const edit: RowEdit = {
      description: 'Flat white',
      category: { newName: 'Treats', kind: 'expense' },
      payee: { id: 'p9', name: 'Cafe Nero' },
    }
    const [row] = prepareRows(file, answers(), editOf(edit), rules)
    expect(row).toMatchObject({
      description: 'Flat white',
      category: 'Treats',
      payee: 'Cafe Nero',
      payeeId: 'p9',
      tag: 'Trip',
      tagId: 't1',
      labelRefs: [{ id: 'l1', name: 'Home' }],
      filledBy: { tag: 'rule', labels: 'rule' },
      edited: true,
    })
    expect(row.categoryId).toBeUndefined()
  })

  it('edited fields survive a re-classification', () => {
    const edit: RowEdit = { category: { id: 'c7', name: 'Snacks', kind: 'expense' }, payee: null }
    const again = overlay([
      classified('0', { category: { id: 'c2', name: 'Restaurants', by: 'ai', isNew: false }, payee: { id: 'p2', name: 'Costa', by: 'ai', isNew: false } }),
    ])
    for (const o of [rules, again]) {
      const [row] = prepareRows(file, answers(), editOf(edit), o)
      expect(row).toMatchObject({ category: 'Snacks', categoryId: 'c7', payee: '' })
      expect(row.payeeId).toBeUndefined()
    }
  })

  it('undo edit restores the row', () => {
    const typed = { importAnyway: true }
    const edited = prepareRows(file, answers(), editOf({ amount: '3', type: 'income', tag: null, labels: [] }, typed), rules)[0]
    expect(edited).toMatchObject({ amount: '3', tag: '', edited: true })
    // what Undo edit does to the row's fix: only the edit goes
    const undone = new Map<number, RowFix>([[2, compactFix({ ...typed, edit: undefined }) as RowFix]])
    expect(undone.get(2)).toEqual({ importAnyway: true })
    expect(prepareRows(file, answers(), undone, rules)[0]).toEqual(prepareRows(file, answers(), noFixes, rules)[0])
  })

  it('a row of 0 stays income whatever type its edit holds, with an income category only', () => {
    const zero = parseCsvText('Datum;Betrag;Text\n04.03.2026;0;Fee\n')
    const [row] = prepareRows(zero, answers(), editOf({ type: 'expense', category: { id: 'c7', name: 'Fees', kind: 'expense' } }))
    expect(row).toMatchObject({ amount: '0', category: '', edited: true })
  })

  it('reads the signed amount from the type and the magnitude, and a new day keeps the row time', () => {
    const timed = parseCsvText('Datum;Betrag;Text\n04.03.2026 14:05;-4,50;Kaffee\n')
    const at = (edit: RowEdit) => prepareRows(timed, answers(), editOf(edit))[0]
    expect(at({ type: 'income' }).amount).toBe('4.5')
    expect(at({ amount: '12.5' }).amount).toBe('-12.5')
    expect(at({ type: 'income', amount: '2' }).amount).toBe('2')
    expect(at({ date: '2026-03-01' })).toMatchObject({ date: '2026-03-01', time: '14:05:00' })
  })

  it('drops an edited category once the amount turns the row to the other type, on Check and in the upload', () => {
    const edit: RowEdit = { category: { id: 'c7', name: 'Snacks', kind: 'expense' } }
    expect(prepareRows(file, answers(), editOf(edit))[0]).toMatchObject({ category: 'Snacks', categoryId: 'c7' })
    const flipped = answers({ amount: { ...answers().amount, flip: true } })
    const rows = prepareRows(file, flipped, editOf(edit))
    expect(rows[0]).toMatchObject({ amount: '4.50', category: '' })
    expect(rows[0].categoryId).toBeUndefined()
    expect(buildUpload(rows, flipped).header).not.toContain('categoryId')
    // a classified category goes with a type the user changed, a proposed name too
    expect(prepareRows(file, answers(), editOf({ type: 'income' }), rules)[0]).toMatchObject({ category: '', amount: '4.5' })
    expect(prepareRows(file, flipped, editOf({ category: { newName: 'Treats', kind: 'expense' } }))[0].category).toBe('')
  })

  it('a row moved to another owner shows none of the import account rules, on Check and in the upload', () => {
    const moved: RowEdit = { accountId: 'acc-9', category: null, payee: null, tag: null, labels: [] }
    const rows = prepareRows(file, answers(), editOf(moved), rules)
    expect(rows[0]).toMatchObject({ accountId: 'acc-9', category: '', payee: '', tag: '', labels: '', edited: true })
    for (const key of ['categoryId', 'payeeId', 'tagId', 'labelRefs', 'filledBy'] as const) expect(rows[0][key]).toBeUndefined()
    const upload = buildUpload(rows, answers())
    expect(upload.header).toEqual(['date', 'amount', 'description', 'accountId'])
  })

  it('leaves a row that is left out to the inline fixes', () => {
    const broken = parseCsvText('Datum;Betrag;Text\nirgendwann;-4,50;Kaffee\n')
    const [row] = prepareRows(broken, answers(), editOf({ description: 'Mine' }))
    expect(row).toMatchObject({ status: 'skipped', reason: 'no_date', description: 'Kaffee' })
    expect(row.edited).toBeUndefined()
  })

  it('Skip this row on an edited row keeps the edit; once the row reads again, the skip goes and the edit applies', () => {
    const broken = parseCsvText('Datum;Betrag;Text;Datum2\nirgendwann;-4,50;Kaffee;05.03.2026\n')
    const fixes = new Map<number, RowFix>([[2, { skip: true, edit: { description: 'Mine' } }]])
    expect(prepareRows(broken, answers(), fixes)[0]).toMatchObject({ status: 'skipped', reason: 'user_skipped' })
    expect(pruneFixes(broken, answers(), fixes)).toBe(fixes)
    const readable = answers({ date: { column: 3, order: 'dmy' } })
    const pruned = pruneFixes(broken, readable, fixes)
    expect(pruned.get(2)).toEqual({ edit: { description: 'Mine' } })
    expect(prepareRows(broken, readable, pruned)[0]).toMatchObject({ status: 'ok', description: 'Mine', edited: true })
  })

  it('withoutEdits keeps the typed fixes and drops only the edits', () => {
    const fixes = new Map<number, RowFix>([
      [2, { edit: { description: 'x' } }],
      [3, { date: '2026-03-05', edit: { amount: '1' } }],
      [4, 'skip'],
    ])
    expect([...withoutEdits(fixes)]).toEqual([
      [3, { date: '2026-03-05' }],
      [4, 'skip'],
    ])
    expect(withoutEdits(noFixes)).toBe(noFixes)
  })

  it('pruneFixes keeps an edit, also on a row that first needed a typed date', () => {
    const late = parseCsvText('Datum;Betrag;Text;Datum2\nirgendwann;-4,50;Kaffee;05.03.2026\n')
    const fixes = new Map<number, RowFix>([[2, { date: '2026-03-09', edit: { description: 'Mine' } }]])
    const pruned = pruneFixes(late, answers({ date: { column: 3, order: 'dmy' } }), fixes)
    expect(pruned.get(2)).toEqual({ edit: { description: 'Mine' } })
    expect(prepareRows(late, answers({ date: { column: 3, order: 'dmy' } }), pruned)[0]).toMatchObject({ date: '2026-03-05', description: 'Mine' })
  })
})

describe('buildUpload with row edits', () => {
  const file = parseCsvText(SHOPS)
  const noDescription = answers({ description: null })

  it('names the account only on rows the user moved; the others keep the import account', () => {
    const fixes = new Map<number, RowFix>([[3, { edit: { accountId: 'acc-2' } }]])
    const rows = prepareRows(file, answers(), fixes)
    expect(rows[1].accountId).toBe('acc-2')
    const upload = buildUpload(rows, answers())
    expect(upload.header).toContain('accountId')
    expect(upload.rows.map((r) => r[upload.header.indexOf('accountId')])).toEqual(['', 'acc-2', ''])
    expect(upload.mapping.accountId).toBe('accountId')
    expect(upload.fields.accountId).toBe('acc-1')
    expect(buildUpload(prepareRows(file, answers(), noFixes), answers()).mapping).not.toHaveProperty('accountId')
  })

  it('uploads an edited description of a file without a description column', () => {
    const fixes = new Map<number, RowFix>([[2, { edit: { description: 'Flat white' } }]])
    const upload = buildUpload(prepareRows(file, noDescription, fixes), noDescription)
    expect(upload.mapping.description).toBe('description')
    expect(upload.rows.map((r) => r[upload.header.indexOf('description')])).toEqual(['Flat white', '', ''])
  })

  it('sends edited existing names by id and new ones by name, labels in both columns', () => {
    const fixes = new Map<number, RowFix>([
      [
        2,
        {
          edit: {
            category: { newName: 'Treats', kind: 'expense' },
            payee: { id: 'p9', name: 'Cafe Nero' },
            tag: { newName: 'Trip' },
            labels: [{ id: 'l1', name: 'Home' }, { newName: 'Work' }],
          },
        },
      ],
    ])
    const upload = buildUpload(prepareRows(file, answers(), fixes), answers())
    const cell = (column: string) => upload.rows[0][upload.header.indexOf(column)]
    expect(upload.mapping).toMatchObject({ category: 'category', tag: 'tag', labels: 'labels', payeeId: 'payeeId', labelIds: 'labelIds' })
    expect([cell('category'), cell('payeeId'), cell('tag'), cell('labels'), cell('labelIds')]).toEqual(['Treats', 'p9', 'Trip', 'Work', 'l1'])
    expect(cell('payee')).toBeUndefined()
  })

  it('clearing every label clears both cells', () => {
    const o = overlay([classified('0', { labels: [{ id: 'l1', name: 'Home' }] })])
    const fixes = new Map<number, RowFix>([[2, { edit: { labels: [] } }]])
    const upload = buildUpload(prepareRows(file, answers(), fixes, o), answers())
    expect(upload.header).not.toContain('labelIds')
    expect(upload.header).not.toContain('labels')
  })
})
