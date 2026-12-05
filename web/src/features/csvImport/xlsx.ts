import { serializeCell } from '@/lib/csv'
import { MAX_FILE_SIZE, parsedFromRecords, type ParsedFile, type RawRecord } from './parse'
import { readZipDirectory, readZipEntry, ZipTooBig, ZipUnreadable, type ZipEntry } from './zip'

export const XLSX_TYPE = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'

export type XlsxError = 'too_big' | 'too_many_cells' | 'empty' | 'unreadable'

export interface XlsxLimits {
  maxInflated: number
  maxCells: number
  maxChars: number
}

const LIMITS: XlsxLimits = { maxInflated: 64 * 1024 * 1024, maxCells: 1_000_000, maxChars: 32 * 1024 * 1024 }
// XFD, the last column Excel has
const MAX_COLUMNS = 16384
const DAY_MS = 86400000
// 1899-12-30: Excel's 1900 system counts from here once past its phantom 1900-02-29
const EPOCH_1900 = Date.UTC(1899, 11, 30)
const DAYS_1904 = 1462

const REL_TYPE = {
  worksheet: '/worksheet',
  sharedStrings: '/sharedStrings',
  styles: '/styles',
}

class TooMany extends Error {}
class Unreadable extends Error {}

export async function readXlsxFile(file: File, limits: Partial<XlsxLimits> = {}): Promise<ParsedFile | { error: XlsxError }> {
  if (file.size > MAX_FILE_SIZE) return { error: 'too_big' }
  let records: RawRecord[]
  try {
    records = await readFirstSheet(new Uint8Array(await file.arrayBuffer()), { ...LIMITS, ...limits })
  } catch (e) {
    if (e instanceof TooMany || e instanceof ZipTooBig) return { error: 'too_many_cells' }
    return { error: 'unreadable' }
  }
  const parsed = parsedFromRecords(records, ',')
  if (parsed.header.length === 0 || parsed.rows.length === 0) return { error: 'empty' }
  return parsed
}

interface Relationship {
  type: string
  target: string
}

async function readFirstSheet(bytes: Uint8Array<ArrayBuffer>, limits: XlsxLimits): Promise<RawRecord[]> {
  let entries: Map<string, ZipEntry>
  try {
    entries = readZipDirectory(bytes)
  } catch (e) {
    if (e instanceof ZipUnreadable) throw new Unreadable()
    throw e
  }
  // part names are case-insensitive in a package (OPC), whatever case a writer used
  const byLowerName = new Map<string, ZipEntry>()
  for (const [name, entry] of entries) byLowerName.set(name.toLowerCase(), entry)
  const budget = { left: limits.maxInflated }
  const utf8 = new TextDecoder()
  const xml = async (name: string): Promise<Document | null> => {
    const entry = byLowerName.get(name.toLowerCase())
    if (!entry) return null
    const doc = new DOMParser().parseFromString(utf8.decode(await readZipEntry(bytes, entry, budget)), 'application/xml')
    if (doc.getElementsByTagName('parsererror').length > 0) throw new Unreadable()
    return doc
  }

  const workbook = await xml('xl/workbook.xml')
  const workbookPr = workbook ? first(workbook, 'workbookPr') : null
  const date1904 = ['1', 'true'].includes(workbookPr?.getAttribute('date1904') ?? '')
  const rels = relationships(await xml('xl/_rels/workbook.xml.rels'))
  const sheet = await xml(firstWorksheet(workbook, rels) ?? 'xl/worksheets/sheet1.xml')
  if (!sheet) throw new Unreadable()
  const partOf = (type: string, fallback: string) => {
    for (const rel of rels.values()) if (rel.type.endsWith(type)) return resolvePart(rel.target)
    return fallback
  }
  const sharedDoc = await xml(partOf(REL_TYPE.sharedStrings, 'xl/sharedStrings.xml'))
  const formats = numberFormats(await xml(partOf(REL_TYPE.styles, 'xl/styles.xml')))
  return sheetRecords(sheet, { shared: sharedDoc ? sharedStrings(sharedDoc) : null, formats, date1904, limits })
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

function relationships(doc: Document | null): Map<string, Relationship> {
  const rels = new Map<string, Relationship>()
  if (!doc) return rels
  for (const r of byName(doc, 'Relationship')) {
    const id = r.getAttribute('Id')
    const target = r.getAttribute('Target')
    if (id && target) rels.set(id, { type: r.getAttribute('Type') ?? '', target })
  }
  return rels
}

// The first <sheet> in workbook order that is a worksheet: a chart sheet or a dialog sheet
// listed before it holds no table.
function firstWorksheet(workbook: Document | null, rels: Map<string, Relationship>): string | null {
  if (!workbook) return null
  for (const sheet of byName(workbook, 'sheet')) {
    // the r:id attribute, whichever prefix and relationships namespace (transitional or strict) it uses
    const id = Array.from(sheet.attributes).find((a) => a.localName === 'id' && a.namespaceURI)?.value
    const rel = id ? rels.get(id) : undefined
    if (rel?.type.endsWith(REL_TYPE.worksheet)) return resolvePart(rel.target)
  }
  return null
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

function sharedStrings(doc: Document): string[] {
  return children(doc.documentElement, 'si').map(stringItem)
}

interface TimePart {
  seconds: boolean
  elapsed: boolean
}

export type NumberFormat = { kind: 'date'; time: TimePart | null } | ({ kind: 'time' } & TimePart)

const date = (time: TimePart | null = null): NumberFormat => ({ kind: 'date', time })
const time = (seconds: boolean, elapsed = false): NumberFormat => ({ kind: 'time', seconds, elapsed })

// Built-in ids have no <numFmt> in the file. 27-36 and 50-58 are the East Asian locale formats.
const BUILTIN_FORMATS = new Map<number, NumberFormat>([
  [14, date()],
  [15, date()],
  [16, date()],
  [17, date()],
  [22, date({ seconds: false, elapsed: false })],
  [18, time(false)],
  [19, time(true)],
  [20, time(false)],
  [21, time(true)],
  [45, time(true)],
  [46, time(true, true)],
  [47, time(true)],
  ...[27, 28, 29, 30, 31, 36, 50, 51, 52, 53, 54, 57, 58].map((id): [number, NumberFormat] => [id, date()]),
  [32, time(false)],
  [33, time(true)],
  [34, time(false)],
  [35, time(true)],
  [55, time(false)],
  [56, time(true)],
])

export function numberFormat(id: number, code: string | undefined): NumberFormat | null {
  const builtin = BUILTIN_FORMATS.get(id)
  if (builtin) return builtin
  if (!code) return null
  const section = code.split(';')[0]
  // quoted text, [colour]/[$currency-locale]/[h] sections, and the character after \ (literal),
  // _ (a space as wide as it) or * (fill) are not tokens: `_-* #,##0.00\ _D_M_-` is an amount
  const literalFree = section.replace(/"[^"]*"/g, '').replace(/[\\_*]./g, '')
  const tokens = literalFree.replace(/\[[^\]]*\]/g, '').toLowerCase()
  const elapsed = /\[(h+|m+|s+)\]/i.test(literalFree)
  const hasTime = /[hs]/.test(tokens) || elapsed
  const seconds = /s/.test(tokens) || /\[s+\]/i.test(literalFree)
  if (/[dy]/.test(tokens)) return date(hasTime ? { seconds, elapsed: false } : null)
  // with an hour or a second beside it, m is minutes (h:mm, mm:ss); alone it is a month
  if (hasTime) return time(seconds, elapsed)
  return tokens.includes('m') ? date() : null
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

function clock(seconds: number, part: TimePart): string {
  const hhmm = `${pad(Math.floor(seconds / 3600))}:${pad(Math.floor((seconds % 3600) / 60))}`
  return part.seconds ? `${hhmm}:${pad(seconds % 60)}` : hhmm
}

function dayToIso(days: number, date1904: boolean): string {
  if (date1904) days += DAYS_1904
  // the 1900 system has a 1900-02-29 that never was: days before it sit one later
  else if (days < 60) days += 1
  const d = new Date(EPOCH_1900 + days * DAY_MS)
  return `${pad(d.getUTCFullYear(), 4)}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`
}

// A date with a time keeps it (`YYYY-MM-DD HH:MM`), as a CSV export carries it; the time is
// rounded to the second first, so 23:59:59.6 is the next day's midnight.
function serialToDate(stored: string, part: TimePart | null, date1904: boolean): string {
  const serial = Number(stored)
  if (!isSerial(serial)) return excelNumber(stored)
  if (!part) {
    // half a millisecond: a time stored as 0.99999999999 of a day is the next midnight
    return dayToIso(Math.floor(serial + 0.5 / DAY_MS), date1904)
  }
  const total = Math.round(serial * 86400)
  return `${dayToIso(Math.floor(total / 86400), date1904)} ${clock(total % 86400, part)}`
}

// A time of day reads as text (HH:MM or HH:MM:SS), so the column is never taken for dates;
// an elapsed format ([h]:mm:ss) counts its hours past 24.
function serialToTime(stored: string, part: TimePart): string {
  const serial = Number(stored)
  if (!isSerial(serial)) return excelNumber(stored)
  let total = Math.round(serial * 86400)
  if (!part.elapsed) total %= 86400
  return clock(total, part)
}

function columnIndex(ref: string): number | null {
  const m = /^([A-Za-z]{1,3})\d*$/.exec(ref)
  if (!m) return null
  let n = 0
  for (const ch of m[1].toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n - 1
}

interface SheetContext {
  shared: string[] | null
  formats: Map<number, NumberFormat>
  date1904: boolean
  limits: XlsxLimits
}

function cellValue(c: Element, style: number, ctx: SheetContext): string {
  const type = c.getAttribute('t') ?? 'n'
  if (type === 'inlineStr') {
    const is = children(c, 'is')[0]
    return is ? stringItem(is) : ''
  }
  const v = children(c, 'v')[0]?.textContent ?? ''
  // a cell with no value is empty whatever its type: an empty index is not shared string 0
  if (v.trim() === '') return ''
  if (type === 's' && ctx.shared === null) throw new Unreadable()
  switch (type) {
    case 's':
      return ctx.shared?.[Number(v)] ?? ''
    case 'str':
      return decodeEscapes(v)
    case 'b':
      return v === '1' || v.toLowerCase() === 'true' ? 'TRUE' : 'FALSE'
    case 'e':
      return ''
    case 'd':
      return isoDateCell(v)
    default: {
      const format = ctx.formats.get(style)
      if (format?.kind === 'date') return serialToDate(v, format.time, ctx.date1904)
      if (format?.kind === 'time') return serialToTime(v, format)
      return excelNumber(v)
    }
  }
}

// A date-and-time cell keeps its time; midnight is how a writer stores a plain date.
function isoDateCell(v: string): string {
  const m = /^(\d{4}-\d{2}-\d{2})(?:T(\d{2}):(\d{2})(?::(\d{2}))?)?/.exec(v)
  if (!m) return v
  const [, day, hh, mm, ss] = m
  if (hh === undefined || (hh === '00' && mm === '00' && (ss ?? '00') === '00')) return day
  return ss === undefined ? `${day} ${hh}:${mm}` : `${day} ${hh}:${mm}:${ss}`
}

// A cell with no style of its own takes its row's (when the row says customFormat) or its
// column's, as Excel shows it.
function columnStyles(sheet: Document): { min: number; max: number; style: number }[] {
  const cols = first(sheet, 'cols')
  if (!cols) return []
  return children(cols, 'col')
    .filter((c) => c.hasAttribute('style'))
    .map((c) => ({ min: Number(c.getAttribute('min')) - 1, max: Number(c.getAttribute('max')) - 1, style: Number(c.getAttribute('style')) }))
}

function sheetRecords(sheet: Document, ctx: SheetContext): RawRecord[] {
  const { maxCells, maxChars } = ctx.limits
  const sheetData = first(sheet, 'sheetData')
  if (!sheetData) return []
  const kept: { line: number; width: number; cells: [number, string][] }[] = []
  let line = 0
  let chars = 0
  // each row is as wide as its last filled cell, so one stray cell far to the right widens
  // only its own row; that is the grid the steps hold
  let gridCells = 0
  const colStyles = columnStyles(sheet)
  for (const row of children(sheetData, 'row')) {
    const customFormat = ['1', 'true'].includes(row.getAttribute('customFormat') ?? '')
    const rowStyle = customFormat && row.hasAttribute('s') ? Number(row.getAttribute('s')) : null
    const r = Number(row.getAttribute('r'))
    line = Number.isInteger(r) && r > line ? r : line + 1
    const cells: [number, string][] = []
    let width = 0
    let col = -1
    for (const c of children(row, 'c')) {
      const ref = c.getAttribute('r')
      const at = ref ? columnIndex(ref) : null
      if (ref && at === null) throw new Unreadable()
      col = at ?? col + 1
      if (col >= MAX_COLUMNS) throw new Unreadable()
      const own = c.getAttribute('s')
      const style = own !== null ? Number(own) : (rowStyle ?? colStyles.find((cs) => col >= cs.min && col <= cs.max)?.style ?? 0)
      const value = cellValue(c, style, ctx)
      if (value === '') continue
      chars += value.length
      if (chars > maxChars) throw new TooMany()
      cells.push([col, value])
      if (value.trim() !== '') width = Math.max(width, col + 1)
    }
    if (width === 0) continue
    kept.push({ line, width, cells })
    gridCells += width
    if (gridCells > maxCells) throw new TooMany()
  }
  if (kept.length === 0) return []
  const width = tableWidth(kept)
  // the rectangle the steps profile, header included
  if (width * kept.length > maxCells) throw new TooMany()
  const records: RawRecord[] = []
  kept.forEach(({ line, width: own, cells }, i) => {
    const row = new Array<string>(i === 0 ? width : Math.min(own, width)).fill('')
    for (const [col, value] of cells) if (col < row.length) row[col] = value
    // a row that held only a dropped stray value is an empty row now
    if (row.some((cell) => cell.trim() !== '')) records.push({ cells: row, raw: row.map(serializeCell).join(','), line })
  })
  return records
}

// The table reaches the last column the first row fills or at least two rows fill: a value
// alone in its column outside the first row is a stray, dropped instead of opening thousands
// of columns. A sheet with fewer than two data rows keeps every cell.
function tableWidth(kept: { width: number; cells: [number, string][] }[]): number {
  if (kept.length < 3) return Math.max(...kept.map((k) => k.width))
  const filled = new Map<number, number>()
  for (const row of kept.slice(1)) {
    for (const [col, value] of row.cells) if (value.trim() !== '') filled.set(col, (filled.get(col) ?? 0) + 1)
  }
  let width = kept[0].width
  for (const [col, count] of filled) if (count >= 2) width = Math.max(width, col + 1)
  return width
}
