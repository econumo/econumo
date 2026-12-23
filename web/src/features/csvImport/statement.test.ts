import { afterEach, describe, expect, it, vi } from 'vitest'
import { INITIAL_AI, prepareRows, type WizardAnswers } from './prepare'
import { prepareStatementUpload, readsAsTable, routeFile, statementAnswers, statementCurrencyId, statementKind, statementToParsed, type StatementInfo } from './statement'
import type { CurrencyListItemDto } from '@/api/dto/currency'
import { MAX_FILE_SIZE, parseCsvText } from './parse'

const file = (name: string, type = '') => new File(['x'], name, { type })

const start: WizardAnswers = {
  account: { kind: 'new', name: 'Card', currencyId: 'c-eur' },
  date: { column: null, order: 'dmy' },
  amount: { mode: 'dual', column: null, inColumn: 1, outColumn: 2, flip: true, sep: ',' },
  description: null,
  extras: { payee: null, category: null, tag: null, labels: null, labelsSeparator: ';' },
  ai: { ...INITIAL_AI },
}
const info: StatementInfo = { kind: 'pdf', currency: 'USD', complete: true, rows: 2 }
const cur = (over: Partial<CurrencyListItemDto>): CurrencyListItemDto => ({
  id: 'x', code: 'USD', name: 'Currency', symbol: '$', fractionDigits: 2, scope: 'global', isHidden: 0, isDeleted: 0, ...over,
})
const currencies = [cur({ id: 'c-eur', code: 'EUR' }), cur({ id: 'c-usd', code: 'USD' })]
const headers = { date: 'Date', description: 'Description', amount: 'Amount' }

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('routeFile', () => {
  it.each([
    [file('a.CSV'), 'csv'],
    [file('b', 'text/csv'), 'csv'],
    [file('a.pdf'), 'statement'],
    [file('a.txt'), 'statement'],
    [file('IMG.HEIC'), 'statement'],
    [file('p', 'image/png'), 'statement'],
    [file('a.zip'), 'other'],
    [file('bank.csv', 'text/plain'), 'csv'],
    [file('photo.txt', 'image/png'), 'statement'],
    [file('a.pdf', 'application/octet-stream'), 'statement'],
    [file('Bank.XLSX'), 'xlsx'],
    [file('export', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'), 'xlsx'],
    [file('bank.xlsx', 'application/zip'), 'xlsx'],
    [file('bank.xlsx', 'application/octet-stream'), 'xlsx'],
    [file('scan.xlsx', 'application/pdf'), 'statement'],
    [file('photo.xlsx', 'image/jpeg'), 'statement'],
    [file('notes.xlsx', 'text/plain'), 'statement'],
    [file('bank.xlsx', 'application/vnd.ms-excel'), 'xlsx'],
    [file('old.xls'), 'other'],
    [file('old.xls', 'application/vnd.ms-excel'), 'other'],
  ])('%#', (f, route) => {
    expect(routeFile(f)).toBe(route)
  })
})

describe('statementKind', () => {
  it('reads the type in any case', () => {
    expect(statementKind(file('scan', 'Application/PDF'))).toBe('pdf')
    expect(statementKind(file('notes', 'TEXT/PLAIN'))).toBe('text')
    expect(statementKind(file('photo', 'image/png'))).toBe('image')
  })

  it('prefers a known type to the extension, and uses the extension for an empty or generic type', () => {
    expect(statementKind(file('photo.txt', 'image/png'))).toBe('image')
    expect(statementKind(file('scan.txt', 'application/pdf'))).toBe('pdf')
    expect(statementKind(file('notes.txt'))).toBe('text')
    expect(statementKind(file('scan.pdf', 'application/octet-stream'))).toBe('pdf')
  })
})

describe('readsAsTable', () => {
  it('takes a table whose rows follow the header', () => {
    expect(readsAsTable(parseCsvText('Date,Amount,Details\n2026-01-02,-5.50,Coffee\n2026-01-03,100.00,Salary\n'))).toBe(true)
  })

  it('refuses prose whose first line only happens to hold a comma', () => {
    expect(readsAsTable(parseCsvText('ACME Bank, N.A.\nStatement for March\n02.01 Coffee 5.50\n03.01 Salary 100.00\n'))).toBe(false)
  })

  it('refuses a single column or a single row', () => {
    expect(readsAsTable(parseCsvText('Statement\nCoffee\nSalary\n'))).toBe(false)
    expect(readsAsTable(parseCsvText('Date,Amount\n2026-01-02,-5.50\n'))).toBe(false)
  })
})

describe('statementToParsed', () => {
  const dto = { rows: [['2026-01-05', 'Coffee', '-3.50'], ['2026-01-06', 'Line\none', 'oops']] as [string, string, string][], currency: 'USD', complete: 1 as const }

  it('feeds prepareRows with signed amounts and ISO dates', () => {
    const parsed = statementToParsed(dto, headers)
    expect(parsed.rowLines).toEqual([2, 3])
    const rows = prepareRows(parsed, statementAnswers(start, info, currencies), new Map())
    expect(rows[0]).toMatchObject({ status: 'ok', date: '2026-01-05', amount: '-3.50', description: 'Coffee' })
  })

  it('shows a bad row its own raw record, newline kept', () => {
    const parsed = statementToParsed(dto, headers)
    const rows = prepareRows(parsed, statementAnswers(start, info, currencies), new Map())
    expect(rows[1].status).toBe('skipped')
    expect(rows[1].raw).toBe('2026-01-06,"Line\none",oops')
  })
})

describe('statementCurrencyId', () => {
  it('prefers a hidden global currency over the own one with the same code', () => {
    const list = [cur({ id: 'z-custom', code: 'EUR', scope: 'own' }), cur({ id: 'a-global', code: 'EUR', isHidden: 1 })]
    expect(statementCurrencyId({ ...info, currency: 'EUR' }, list)).toBe('a-global')
  })
})

describe('statementAnswers', () => {
  it('preselects the statement currency for a new account', () => {
    const a = statementAnswers(start, info, currencies)
    expect(a.account).toMatchObject({ kind: 'new', currencyId: 'c-usd' })
    expect(a.amount).toEqual({ mode: 'single', column: 2, inColumn: null, outColumn: null, flip: false, sep: '.' })
  })

  it('does not preselect a deleted or shared currency the server would refuse', () => {
    for (const over of [{ isDeleted: 1 as const }, { scope: 'shared' as const }]) {
      const list = [cur({ id: 'c-eur', code: 'EUR' }), cur({ id: 'c-usd', code: 'USD', ...over })]
      expect(statementAnswers(start, info, list).account).toMatchObject({ currencyId: 'c-eur' })
    }
  })

  it('keeps the currency when unknown or null', () => {
    expect(statementAnswers(start, { ...info, currency: 'XXX' }, currencies).account).toMatchObject({ currencyId: 'c-eur' })
    expect(statementAnswers(start, { ...info, currency: null }, currencies).account).toMatchObject({ currencyId: 'c-eur' })
  })

  it('leaves an existing account alone', () => {
    const existing = { ...start, account: { kind: 'existing' as const, accountId: 'a1' } }
    expect(statementAnswers(existing, info, currencies).account).toEqual(existing.account)
  })
})

describe('prepareStatementUpload', () => {
  it('passes a PDF through', async () => {
    const pdf = file('a.pdf', 'application/pdf')
    expect(await prepareStatementUpload(pdf)).toBe(pdf)
  })

  it('refuses a file over the size limit', async () => {
    const big = new File([new Uint8Array(MAX_FILE_SIZE + 1)], 'a.pdf', { type: 'application/pdf' })
    expect(await prepareStatementUpload(big)).toEqual({ error: 'too_big' })
  })

  it('refuses an image over four times the limit before decoding it', async () => {
    const decode = vi.fn()
    vi.stubGlobal('createImageBitmap', decode)
    const big = new File([new Uint8Array(4 * MAX_FILE_SIZE + 1)], 'a.png', { type: 'image/png' })
    expect(await prepareStatementUpload(big)).toEqual({ error: 'too_big' })
    expect(decode).not.toHaveBeenCalled()
  })

  it('sends a legacy-encoded text file as the UTF-8 text it shows', async () => {
    // "Кофе -5.50\nЗарплата 100.00" in Windows-1251
    const bytes = new Uint8Array([0xca, 0xee, 0xf4, 0xe5, 0x20, 0x2d, 0x35, 0x2e, 0x35, 0x30, 0x0a, 0xc7, 0xe0, 0xf0, 0xef, 0xeb, 0xe0, 0xf2, 0xe0, 0x20, 0x31, 0x30, 0x30, 0x2e, 0x30, 0x30])
    const out = await prepareStatementUpload(new File([bytes], 'march.txt', { type: 'text/plain' }))
    expect(out).toBeInstanceOf(File)
    expect((out as File).name).toBe('march.txt')
    expect((out as File).type).toBe('text/plain')
    const sent = new Uint8Array(await (out as File).arrayBuffer())
    expect(new TextDecoder('utf-8', { fatal: true }).decode(sent)).toBe('Кофе -5.50\nЗарплата 100.00')
  })

  it('refuses an image the browser cannot decode', async () => {
    vi.stubGlobal('createImageBitmap', vi.fn().mockRejectedValue(new Error('bad')))
    expect(await prepareStatementUpload(file('a.heic'))).toEqual({ error: 'unsupported' })
  })

  it('converts a decodable image to a scaled JPEG file', async () => {
    const close = vi.fn()
    const decode = vi.fn().mockResolvedValue({ width: 4800, height: 2400, close })
    vi.stubGlobal('createImageBitmap', decode)
    const painted: string[] = []
    const ctx = {
      fillStyle: '',
      fillRect: vi.fn(() => painted.push(`fill ${ctx.fillStyle}`)),
      drawImage: vi.fn(() => painted.push('image')),
    }
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => ctx,
      toBlob: (cb: (b: Blob) => void, type: string) => cb(new Blob(['jpg'], { type })),
    }
    const real = document.createElement.bind(document)
    vi.spyOn(document, 'createElement').mockImplementation((tag: string) => (tag === 'canvas' ? (canvas as unknown as HTMLCanvasElement) : real(tag)))
    const out = await prepareStatementUpload(file('Scan.png', 'image/png'))
    expect(out).toBeInstanceOf(File)
    expect((out as File).name).toBe('Scan.jpg')
    expect((out as File).type).toBe('image/jpeg')
    expect([canvas.width, canvas.height]).toEqual([2400, 1200])
    expect(decode).toHaveBeenCalledWith(expect.any(File), { imageOrientation: 'from-image' })
    // a transparent PNG lands on white, not on JPEG's black
    expect(painted).toEqual(['fill #fff', 'image'])
    expect(ctx.fillRect).toHaveBeenCalledWith(0, 0, 2400, 1200)
    expect(close).toHaveBeenCalled()
  })
})
