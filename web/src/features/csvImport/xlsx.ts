import { serializeCell } from '@/lib/csv'
import { MAX_FILE_SIZE, parsedFromRecords, type ParsedFile, type RawRecord } from './parse'
import { readZipDirectory, readZipEntry, ZipTooBig, ZipUnreadable, type ZipEntry } from './zip'

export const XLSX_TYPE = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'

export interface XlsxLimits {
  maxInflated: number
  maxCells: number
}

const LIMITS: XlsxLimits = { maxInflated: 64 * 1024 * 1024, maxCells: 1_000_000 }
// XFD, the last column Excel has
const MAX_COLUMNS = 16384
const DAY_MS = 86400000
// 1899-12-30: Excel's 1900 system counts from here once past its phantom 1900-02-29
const EPOCH_1900 = Date.UTC(1899, 11, 30)
const DAYS_1904 = 1462

class TooBig extends Error {}
class Unreadable extends Error {}

export async function readXlsxFile(
  file: File,
  limits: Partial<XlsxLimits> = {},
): Promise<ParsedFile | { error: 'too_big' | 'empty' | 'unreadable' }> {
  if (file.size > MAX_FILE_SIZE) return { error: 'too_big' }
  let records: RawRecord[]
  try {
    records = await readFirstSheet(new Uint8Array(await file.arrayBuffer()), { ...LIMITS, ...limits })
  } catch (e) {
    if (e instanceof TooBig || e instanceof ZipTooBig) return { error: 'too_big' }
    return { error: 'unreadable' }
  }
  const parsed = parsedFromRecords(records, ',')
  if (parsed.header.length === 0 || parsed.rows.length === 0) return { error: 'empty' }
  return parsed
}

async function readFirstSheet(bytes: Uint8Array<ArrayBuffer>, limits: XlsxLimits): Promise<RawRecord[]> {
  let entries: Map<string, ZipEntry>
  try {
    entries = readZipDirectory(bytes)
  } catch (e) {
    if (e instanceof ZipUnreadable) throw new Unreadable()
    throw e
  }
  const budget = { left: limits.maxInflated }
  const utf8 = new TextDecoder()
  const xml = async (name: string): Promise<Document | null> => {
    const entry = entries.get(name)
    if (!entry) return null
    const doc = new DOMParser().parseFromString(utf8.decode(await readZipEntry(bytes, entry, budget)), 'application/xml')
    if (doc.getElementsByTagName('parsererror').length > 0) throw new Unreadable()
    return doc
  }

  const workbook = await xml('xl/workbook.xml')
  const workbookPr = workbook ? first(workbook, 'workbookPr') : null
  const date1904 = ['1', 'true'].includes(workbookPr?.getAttribute('date1904') ?? '')
  const sheetPath = (await sheetPart(workbook, xml)) ?? 'xl/worksheets/sheet1.xml'
  const sheet = await xml(sheetPath)
  if (!sheet) throw new Unreadable()
  const shared = sharedStrings(await xml('xl/sharedStrings.xml'))
  const formats = numberFormats(await xml('xl/styles.xml'))
  return sheetRecords(sheet, { shared, formats, date1904, maxCells: limits.maxCells })
}

function byName(node: Document | Element, name: string): Element[] {
  return Array.from(node.getElementsByTagNameNS('*', name))
}

function first(node: Document | Element, name: string): Element | null {
  return node.getElementsByTagNameNS('*', name)[0] ?? null
}

function children(node: Element, name: string): Element[] {
  return Array.from(node.children).filter((c) => c.localName === name)
}

async function sheetPart(workbook: Document | null, xml: (name: string) => Promise<Document | null>): Promise<string | null> {
  const sheet = workbook ? first(workbook, 'sheet') : null
  // the r:id attribute, whichever prefix and relationships namespace (transitional or strict) it uses
  const id = sheet ? Array.from(sheet.attributes).find((a) => a.localName === 'id' && a.namespaceURI)?.value : undefined
  if (!id) return null
  const rels = await xml('xl/_rels/workbook.xml.rels')
  const target = rels ? byName(rels, 'Relationship').find((r) => r.getAttribute('Id') === id)?.getAttribute('Target') : null
  if (!target) return null
  return resolvePart(target)
}

function resolvePart(target: string): string {
  const path = target.startsWith('/') ? target.slice(1) : `xl/${target}`
  const parts: string[] = []
  for (const part of path.split('/')) {
    if (part === '..') parts.pop()
    else if (part !== '.' && part !== '') parts.push(part)
  }
  return parts.join('/')
}

// OOXML writes characters XML cannot hold as _xHHHH_ (a literal "_x" as _x005F_x)
const decodeEscapes = (s: string) => s.replace(/_x([0-9A-Fa-f]{4})_/g, (_, hex: string) => String.fromCharCode(parseInt(hex, 16)))

// rich-text runs joined; phonetic guides (<rPh>, furigana) are not part of the value
function stringItem(item: Element): string {
  let text = ''
  for (const t of byName(item, 't')) {
    if (t.parentElement?.localName === 'rPh') continue
    text += t.textContent ?? ''
  }
  return decodeEscapes(text)
}

function sharedStrings(doc: Document | null): string[] {
  if (!doc) return []
  const root = doc.documentElement
  return children(root, 'si').map(stringItem)
}

const BUILTIN_DATES = new Set([14, 15, 16, 17, 22])
const BUILTIN_TIMES = new Map([
  [18, { seconds: false, elapsed: false }],
  [19, { seconds: true, elapsed: false }],
  [20, { seconds: false, elapsed: false }],
  [21, { seconds: true, elapsed: false }],
  [45, { seconds: true, elapsed: false }],
  [46, { seconds: true, elapsed: true }],
  [47, { seconds: true, elapsed: false }],
])

export type NumberFormat = { kind: 'date' } | { kind: 'time'; seconds: boolean; elapsed: boolean }

export function numberFormat(id: number, code: string | undefined): NumberFormat | null {
  if (BUILTIN_DATES.has(id)) return { kind: 'date' }
  const builtinTime = BUILTIN_TIMES.get(id)
  if (builtinTime) return { kind: 'time', ...builtinTime }
  if (!code) return null
  const section = code.split(';')[0]
  // quoted text, [colour]/[$currency-locale]/[h] sections, and the character after \ (literal),
  // _ (a space as wide as it) or * (fill) are not tokens: `_-* #,##0.00\ _D_M_-` is an amount
  const tokens = section
    .replace(/"[^"]*"/g, '')
    .replace(/\[[^\]]*\]/g, '')
    .replace(/[\\_*]./g, '')
    .toLowerCase()
  if (/[dy]/.test(tokens)) return { kind: 'date' }
  const elapsed = /\[(h+|m+|s+)\]/i.test(section)
  // with an hour or a second beside it, m is minutes (h:mm, mm:ss); alone it is a month
  if (/[hs]/.test(tokens) || elapsed) return { kind: 'time', seconds: /s/.test(tokens) || /\[s+\]/i.test(section), elapsed }
  return tokens.includes('m') ? { kind: 'date' } : null
}

function numberFormats(doc: Document | null): Map<number, NumberFormat> {
  const formats = new Map<number, NumberFormat>()
  if (!doc) return formats
  const codes = new Map<number, string>()
  for (const fmt of byName(doc, 'numFmt')) codes.set(Number(fmt.getAttribute('numFmtId')), fmt.getAttribute('formatCode') ?? '')
  const cellXfs = first(doc, 'cellXfs')
  if (!cellXfs) return formats
  children(cellXfs, 'xf').forEach((xf, index) => {
    const id = Number(xf.getAttribute('numFmtId') ?? '0')
    const format = numberFormat(id, codes.get(id))
    if (format) formats.set(index, format)
  })
  return formats
}

// The value Excel shows: it keeps 15 significant digits, so the float noise of a computed
// amount (59.970000000000006) is gone, as in the sheet. Written as a plain decimal, never
// with an exponent.
export function excelNumber(stored: string): string {
  const n = Number(stored)
  if (stored.trim() === '' || !Number.isFinite(n)) return stored.trim()
  return plainNumber(String(Number(n.toPrecision(15))))
}

function plainNumber(s: string): string {
  const m = /^([+-]?)(\d*)(?:\.(\d*))?[eE]([+-]?\d+)$/.exec(s)
  if (!m) return s === '-0' ? '0' : s
  const [, sign, int, frac = '', exp] = m
  let digits = int + frac
  let point = int.length + Number(exp)
  if (point <= 0) {
    digits = '0'.repeat(1 - point) + digits
    point = 1
  } else if (point > digits.length) {
    digits += '0'.repeat(point - digits.length)
  }
  const whole = digits.slice(0, point).replace(/^0+(?=\d)/, '')
  const rest = digits.slice(point).replace(/0+$/, '')
  const value = rest ? `${whole}.${rest}` : whole
  return sign === '-' && /[1-9]/.test(value) ? `-${value}` : value
}

const pad = (n: number, w = 2) => String(n).padStart(w, '0')

// a negative or absurd serial is not a date or time Excel can show: the number is kept
const isSerial = (serial: number) => Number.isFinite(serial) && serial >= 0 && serial <= 2958465

function serialToDate(stored: string, date1904: boolean): string {
  const serial = Number(stored)
  if (!isSerial(serial)) return excelNumber(stored)
  // half a millisecond: a time stored as 0.99999999999 of a day is the next midnight
  let days = Math.floor(serial + 0.5 / DAY_MS)
  if (date1904) days += DAYS_1904
  // the 1900 system has a 1900-02-29 that never was: days before it sit one later
  else if (days < 60) days += 1
  const date = new Date(EPOCH_1900 + days * DAY_MS)
  return `${pad(date.getUTCFullYear(), 4)}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())}`
}

// A time of day reads as text (HH:MM or HH:MM:SS), so the column is never taken for dates;
// an elapsed format ([h]:mm:ss) counts its hours past 24.
function serialToTime(stored: string, format: { seconds: boolean; elapsed: boolean }): string {
  const serial = Number(stored)
  if (!isSerial(serial)) return excelNumber(stored)
  let total = Math.round(serial * 86400)
  if (!format.elapsed) total %= 86400
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const time = `${pad(hours)}:${pad(minutes)}`
  return format.seconds ? `${time}:${pad(total % 60)}` : time
}

function columnIndex(ref: string): number | null {
  const m = /^([A-Za-z]{1,3})\d*$/.exec(ref)
  if (!m) return null
  let n = 0
  for (const ch of m[1].toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n - 1
}

interface SheetContext {
  shared: string[]
  formats: Map<number, NumberFormat>
  date1904: boolean
  maxCells: number
}

function cellValue(c: Element, ctx: SheetContext): string {
  const type = c.getAttribute('t') ?? 'n'
  const v = children(c, 'v')[0]?.textContent ?? ''
  switch (type) {
    case 's':
      return ctx.shared[Number(v)] ?? ''
    case 'inlineStr': {
      const is = children(c, 'is')[0]
      return is ? stringItem(is) : ''
    }
    case 'str':
      return decodeEscapes(v)
    case 'b':
      return v === '1' || v.toLowerCase() === 'true' ? 'TRUE' : 'FALSE'
    case 'e':
      return ''
    case 'd':
      return /^\d{4}-\d{2}-\d{2}/.test(v) ? v.slice(0, 10) : v
    default: {
      if (v.trim() === '') return ''
      const format = ctx.formats.get(Number(c.getAttribute('s') ?? '0'))
      if (format?.kind === 'date') return serialToDate(v, ctx.date1904)
      if (format?.kind === 'time') return serialToTime(v, format)
      return excelNumber(v)
    }
  }
}

function sheetRecords(sheet: Document, ctx: SheetContext): RawRecord[] {
  const sheetData = first(sheet, 'sheetData')
  if (!sheetData) return []
  const kept: { line: number; cells: [number, string][] }[] = []
  let width = 0
  let line = 0
  let cellCount = 0
  for (const row of children(sheetData, 'row')) {
    const r = Number(row.getAttribute('r'))
    line = Number.isInteger(r) && r > line ? r : line + 1
    const cells: [number, string][] = []
    let filled = false
    let col = -1
    for (const c of children(row, 'c')) {
      const ref = c.getAttribute('r')
      const at = ref ? columnIndex(ref) : null
      if (ref && at === null) throw new Unreadable()
      col = at ?? col + 1
      if (col >= MAX_COLUMNS) throw new Unreadable()
      if (++cellCount > ctx.maxCells) throw new TooBig()
      const value = cellValue(c, ctx)
      if (value === '') continue
      cells.push([col, value])
      if (value.trim() !== '') {
        width = Math.max(width, col + 1)
        filled = true
      }
    }
    if (filled) kept.push({ line, cells })
    // the grid the gaps open, not only the cells written, is what the steps hold
    if (kept.length * width > ctx.maxCells) throw new TooBig()
  }
  return kept.map(({ line, cells }) => {
    const row = new Array<string>(width).fill('')
    for (const [col, value] of cells) if (col < width) row[col] = value
    return { cells: row, raw: row.map(serializeCell).join(','), line }
  })
}
