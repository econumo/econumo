import { serializeCell } from '@/lib/csv'
import type { ReadStatementDto } from '@/api/transaction'
import type { CurrencyListItemDto } from '@/api/dto/currency'
import { usableCurrencies } from '@/features/currencies/selectable'
import type { WizardAnswers } from './prepare'
import { decodeBytes, MAX_FILE_SIZE, type ParsedFile } from './parse'
import { XLSX_TYPE } from './xlsx'

export const TABLE_ACCEPT = `.csv,text/csv,.xlsx,${XLSX_TYPE}`
export const STATEMENT_ACCEPT = `${TABLE_ACCEPT},.pdf,application/pdf,.txt,text/plain,image/*`

export type FileRoute = 'csv' | 'xlsx' | 'statement' | 'other'

const IMAGE_EXT = /\.(heic|heif|jpe?g|png|webp)$/i
const MAX_LONG_SIDE = 2400
const MAX_IMAGE_SIZE = 4 * MAX_FILE_SIZE

// A browser's own MIME type beats the file name: an image named .txt is an image. The name
// decides only when the type is empty or generic.
const GENERIC_TYPES = new Set(['', 'application/octet-stream'])

export function routeFile(file: File): FileRoute {
  const name = file.name.toLowerCase()
  const type = file.type.toLowerCase()
  // some systems report a CSV as text/plain: its name wins
  if (name.endsWith('.csv') || type === 'text/csv') return 'csv'
  if (type === XLSX_TYPE) return 'xlsx'
  if (type === 'application/pdf' || type === 'text/plain' || type.startsWith('image/')) return 'statement'
  // some systems report a workbook as a zip, the old Excel type or a generic file: then its name decides
  if (name.endsWith('.xlsx') && (type === 'application/zip' || type === 'application/vnd.ms-excel' || GENERIC_TYPES.has(type))) return 'xlsx'
  if (GENERIC_TYPES.has(type)) {
    if (name.endsWith('.pdf') || name.endsWith('.txt') || IMAGE_EXT.test(name)) return 'statement'
    return 'other'
  }
  return 'other'
}

export interface StatementInfo {
  kind: 'pdf' | 'image' | 'text'
  currency: string | null
  complete: boolean
  rows: number
}

export function statementKind(file: File): StatementInfo['kind'] {
  const name = file.name.toLowerCase()
  const type = file.type.toLowerCase()
  if (type === 'application/pdf') return 'pdf'
  if (type === 'text/plain') return 'text'
  if (type.startsWith('image/')) return 'image'
  if (name.endsWith('.pdf')) return 'pdf'
  if (name.endsWith('.txt')) return 'text'
  return 'image'
}

// A text file goes the CSV way only when it reads as a real table: a statement's prose
// ("ACME Bank, N.A.") splits its first line too, but its other lines do not follow it.
export function readsAsTable(file: ParsedFile): boolean {
  const width = file.header.length
  if (width < 2 || file.rows.length < 2) return false
  const even = file.rows.filter((row) => row.length === width).length
  return even >= 0.8 * file.rows.length
}

async function toJpeg(file: File): Promise<File | null> {
  let bitmap: ImageBitmap
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: 'from-image' })
  } catch {
    return null
  }
  try {
    const scale = Math.min(1, MAX_LONG_SIDE / Math.max(bitmap.width, bitmap.height))
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(bitmap.width * scale))
    canvas.height = Math.max(1, Math.round(bitmap.height * scale))
    const ctx = canvas.getContext('2d')
    if (!ctx) return null
    // JPEG has no transparency: a transparent PNG's background would turn black
    ctx.fillStyle = '#fff'
    ctx.fillRect(0, 0, canvas.width, canvas.height)
    ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.85))
    if (!blob) return null
    const base = file.name.replace(/\.[^.]*$/, '') || 'statement'
    return new File([blob], `${base}.jpg`, { type: 'image/jpeg' })
  } finally {
    bitmap.close?.()
  }
}

export async function prepareStatementUpload(file: File): Promise<File | { error: 'too_big' | 'unsupported' }> {
  let result = file
  const kind = statementKind(file)
  if (kind === 'image') {
    // decoding a huge photo can hang the tab
    if (file.size > MAX_IMAGE_SIZE) return { error: 'too_big' }
    const jpeg = await toJpeg(file)
    if (!jpeg) return { error: 'unsupported' }
    result = jpeg
  } else if (kind === 'text') {
    if (file.size > MAX_FILE_SIZE) return { error: 'too_big' }
    // the server reads only UTF-8: a Windows-1251 or -1252 file is sent as the text it shows
    result = new File([decodeBytes(new Uint8Array(await file.arrayBuffer()))], file.name, { type: 'text/plain' })
  }
  if (result.size > MAX_FILE_SIZE) return { error: 'too_big' }
  return result
}

export function statementToParsed(dto: ReadStatementDto, headers: { date: string; description: string; amount: string }): ParsedFile {
  return {
    header: [headers.date, headers.description, headers.amount],
    rows: dto.rows.map((row) => [...row]),
    delimiter: ',',
    rawLines: dto.rows.map((row) => row.map(serializeCell).join(',')),
    rowLines: dto.rows.map((_, i) => i + 2),
  }
}

export function statementCurrencyId(info: StatementInfo | undefined, currencies: ReadonlyArray<CurrencyListItemDto>): string | null {
  if (!info?.currency) return null
  const code = info.currency.toUpperCase()
  const same = usableCurrencies([...currencies]).filter((c) => c.code.toUpperCase() === code)
  return (same.find((c) => c.scope === 'own') ?? same[0])?.id ?? null
}

export function statementAnswers(start: WizardAnswers, info: StatementInfo, currencies: ReadonlyArray<CurrencyListItemDto>): WizardAnswers {
  const account =
    start.account?.kind === 'new'
      ? { ...start.account, currencyId: statementCurrencyId(info, currencies) ?? start.account.currencyId }
      : start.account
  return {
    ...start,
    account,
    date: { column: 0, order: 'ymd' },
    description: 1,
    amount: { mode: 'single', column: 2, inColumn: null, outColumn: null, flip: false, sep: '.' },
  }
}
