import { loadDraft, type AccountRow } from './draft'
import { mergeImportedAccounts, type ImportedAccount } from './mergeImported'

const usdCash: ImportedAccount = { id: 'acc-cash', name: 'Cash', balance: '80', currencyId: 'cur-usd', icon: 'wallet' }
const row = (patch: Partial<AccountRow> = {}): AccountRow => ({
  key: 'k1',
  name: 'Cash',
  balance: '',
  currencyId: 'cur-usd',
  icon: 'payments',
  edited: {},
  ...patch,
})

it('a prefilled currency with no flag is no conflict, and the row merges away', () => {
  const out = mergeImportedAccounts([row({ currencyId: 'cur-eur' })], [usdCash])
  expect(out.rows).toEqual([])
  expect(out.merged).toEqual(['acc-cash'])
  expect(out.conflicts).toEqual([])
  expect(out.balanceEdits).toEqual({})
  expect(out.iconEdits).toEqual({})
})

it('matches the trimmed name case-insensitively', () => {
  const out = mergeImportedAccounts([row({ name: '  cASH ' })], [usdCash])
  expect(out.merged).toEqual(['acc-cash'])
})

it('matches names whatever the runtime locale folds case to', () => {
  const native = String.prototype.toLocaleLowerCase
  const turkish = vi.spyOn(String.prototype, 'toLocaleLowerCase').mockImplementation(function (this: string) {
    return native.call(this, 'tr')
  })
  try {
    const out = mergeImportedAccounts([row({ name: 'income' })], [{ ...usdCash, name: 'INCOME' }])
    expect(out.merged).toEqual(['acc-cash'])
  } finally {
    turkish.mockRestore()
  }
})

it('a typed balance of 100 against 80 becomes the edit, with the imported balance noted', () => {
  const out = mergeImportedAccounts([row({ balance: '100', edited: { balance: true } })], [usdCash])
  expect(out.balanceEdits).toEqual({ 'acc-cash': '100' })
  expect(out.notes).toEqual({ 'acc-cash': '80' })
  expect(out.conflicts).toEqual([])
})

it('a typed balance equal to the imported one needs neither an edit nor a note', () => {
  const out = mergeImportedAccounts([row({ balance: '80.00', edited: { balance: true } })], [usdCash])
  expect(out.balanceEdits).toEqual({})
  expect(out.notes).toEqual({})
})

it('a typed balance cleared again leaves the imported one', () => {
  const out = mergeImportedAccounts([row({ balance: ' ', edited: { balance: true } })], [usdCash])
  expect(out.balanceEdits).toEqual({})
})

it('reads the typed balance with the given parser', () => {
  const parse = (raw: string) => raw.replace(',', '.')
  const out = mergeImportedAccounts([row({ balance: '80,00', edited: { balance: true } })], [usdCash], parse)
  expect(out.balanceEdits).toEqual({})
})

it('a picked EUR against an imported USD is a conflict with no pick', () => {
  const out = mergeImportedAccounts([row({ currencyId: 'cur-eur', edited: { currency: true } })], [usdCash])
  expect(out.conflicts).toEqual([{ accountId: 'acc-cash', field: 'currency', typed: 'cur-eur', imported: 'cur-usd' }])
  expect(out.rows).toEqual([])
})

it('a picked currency equal to the imported one is no conflict', () => {
  const out = mergeImportedAccounts([row({ edited: { currency: true } })], [usdCash])
  expect(out.conflicts).toEqual([])
})

it('a picked icon goes into iconEdits', () => {
  const out = mergeImportedAccounts([row({ icon: 'savings', iconPicked: true, edited: { icon: true } })], [usdCash])
  expect(out.iconEdits).toEqual({ 'acc-cash': 'savings' })
})

it('an icon nobody picked stays the imported one', () => {
  const out = mergeImportedAccounts([row({ icon: 'savings' })], [usdCash])
  expect(out.iconEdits).toEqual({})
})

it('an account not in the imported list never merges', () => {
  const out = mergeImportedAccounts([row({ balance: '100', edited: { balance: true } })], [])
  expect(out.rows).toHaveLength(1)
  expect(out.merged).toEqual([])
})

it('a row standing for an existing account never merges', () => {
  const saved = row({ accountId: 'acc-old', balance: '100', edited: { balance: true } })
  const out = mergeImportedAccounts([saved], [usdCash])
  expect(out.rows).toEqual([saved])
})

it('two rows against one account: the first merges, the second stays a row', () => {
  const first = row({ key: 'k1', balance: '100', edited: { balance: true } })
  const second = row({ key: 'k2', name: 'cash', balance: '5', edited: { balance: true } })
  const out = mergeImportedAccounts([first, second], [usdCash])
  expect(out.rows).toEqual([second])
  expect(out.balanceEdits).toEqual({ 'acc-cash': '100' })
})

it('a row merges into the first of two accounts with its name', () => {
  const out = mergeImportedAccounts([row()], [usdCash, { ...usdCash, id: 'acc-cash-2' }])
  expect(out.merged).toEqual(['acc-cash'])
})

describe('a draft written before the flags', () => {
  const legacy = (r: Omit<AccountRow, 'edited'>) => {
    localStorage.setItem('econumo-day0:u-legacy', JSON.stringify({ keys: {}, rows: [r] }))
    return loadDraft('u-legacy')!.rows
  }
  afterEach(() => localStorage.clear())

  it('keeps a non-zero balance and a picked icon', () => {
    const rows = legacy({ key: 'k1', name: 'Cash', balance: '100', currencyId: 'cur-usd', icon: 'savings', iconPicked: true })
    const out = mergeImportedAccounts(rows, [usdCash])
    expect(out.balanceEdits).toEqual({ 'acc-cash': '100' })
    expect(out.notes).toEqual({ 'acc-cash': '80' })
    expect(out.iconEdits).toEqual({ 'acc-cash': 'savings' })
    expect(out.conflicts).toEqual([])
  })

  it('a "0" against an imported 80 asks which balance, submitting neither', () => {
    const rows = legacy({ key: 'k1', name: 'Cash', balance: '0', currencyId: 'cur-usd', icon: 'payments' })
    const out = mergeImportedAccounts(rows, [usdCash])
    expect(out.conflicts).toEqual([{ accountId: 'acc-cash', field: 'balance', typed: '0', imported: '80' }])
    expect(out.balanceEdits).toEqual({})
  })

  it('a EUR row against an imported USD asks which currency', () => {
    const rows = legacy({ key: 'k1', name: 'Cash', balance: '100', currencyId: 'cur-eur', icon: 'payments' })
    const out = mergeImportedAccounts(rows, [usdCash])
    expect(out.conflicts).toEqual([{ accountId: 'acc-cash', field: 'currency', typed: 'cur-eur', imported: 'cur-usd' }])
  })

  it('an icon that was not picked is not carried', () => {
    const rows = legacy({ key: 'k1', name: 'Cash', balance: '80', currencyId: 'cur-usd', icon: 'savings' })
    const out = mergeImportedAccounts(rows, [usdCash])
    expect(out.iconEdits).toEqual({})
    expect(out.conflicts).toEqual([])
  })
})
