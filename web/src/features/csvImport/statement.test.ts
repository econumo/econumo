import { afterEach, describe, expect, it, vi } from 'vitest'
import { prepareRows, type WizardAnswers } from './prepare'
import { prepareStatementUpload, routeFile, statementAnswers, statementToParsed, type StatementInfo } from './statement'
import { MAX_FILE_SIZE } from './parse'

const file = (name: string, type = '') => new File(['x'], name, { type })

const start: WizardAnswers = {
  account: { kind: 'new', name: 'Card', currencyId: 'c-eur' },
  date: { column: null, order: 'dmy' },
  amount: { mode: 'dual', column: null, inColumn: 1, outColumn: 2, flip: true, sep: ',' },
  description: null,
  extras: { payee: null, category: null, tag: null, labels: null, labelsSeparator: ';' },
}
const info: StatementInfo = { kind: 'pdf', currency: 'USD', complete: true, rows: 2 }
const currencies = [
  { id: 'c-eur', code: 'EUR' },
  { id: 'c-usd', code: 'USD' },
]
const headers = { date: 'Date', description: 'Description', amount: 'Amount' }

afterEach(() => vi.unstubAllGlobals())

describe('routeFile', () => {
  it.each([
    [file('a.CSV'), 'csv'],
    [file('b', 'text/csv'), 'csv'],
    [file('a.pdf'), 'statement'],
    [file('a.txt'), 'statement'],
    [file('IMG.HEIC'), 'statement'],
    [file('p', 'image/png'), 'statement'],
    [file('a.zip'), 'other'],
  ])('%#', (f, route) => {
    expect(routeFile(f)).toBe(route)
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

describe('statementAnswers', () => {
  it('preselects the statement currency for a new account', () => {
    const a = statementAnswers(start, info, currencies)
    expect(a.account).toMatchObject({ kind: 'new', currencyId: 'c-usd' })
    expect(a.amount).toEqual({ mode: 'single', column: 2, inColumn: null, outColumn: null, flip: false, sep: '.' })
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

  it('refuses an image the browser cannot decode', async () => {
    vi.stubGlobal('createImageBitmap', vi.fn().mockRejectedValue(new Error('bad')))
    expect(await prepareStatementUpload(file('a.heic'))).toEqual({ error: 'unsupported' })
  })

  it('converts a decodable image to a scaled JPEG file', async () => {
    const close = vi.fn()
    vi.stubGlobal('createImageBitmap', vi.fn().mockResolvedValue({ width: 4800, height: 2400, close }))
    const drawImage = vi.fn()
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => ({ drawImage }),
      toBlob: (cb: (b: Blob) => void, type: string) => cb(new Blob(['jpg'], { type })),
    }
    const real = document.createElement.bind(document)
    vi.spyOn(document, 'createElement').mockImplementation((tag: string) => (tag === 'canvas' ? (canvas as unknown as HTMLCanvasElement) : real(tag)))
    const out = await prepareStatementUpload(file('Scan.png', 'image/png'))
    expect(out).toBeInstanceOf(File)
    expect((out as File).name).toBe('Scan.jpg')
    expect((out as File).type).toBe('image/jpeg')
    expect([canvas.width, canvas.height]).toEqual([2400, 1200])
    expect(close).toHaveBeenCalled()
    vi.restoreAllMocks()
  })
})
