import { serializeCell } from '@/lib/csv'
import type { ReadStatementDto } from '@/api/transaction'
import type { WizardAnswers } from './prepare'
import { MAX_FILE_SIZE, type ParsedFile } from './parse'

export const STATEMENT_ACCEPT = '.csv,text/csv,.pdf,application/pdf,.txt,text/plain,image/*'

export type FileRoute = 'csv' | 'statement' | 'other'

const IMAGE_EXT = /\.(heic|heif|jpe?g|png|webp)$/i
const MAX_LONG_SIDE = 2400

export function routeFile(file: File): FileRoute {
  const name = file.name.toLowerCase()
  const type = file.type.toLowerCase()
  if (name.endsWith('.csv') || type === 'text/csv') return 'csv'
  if (name.endsWith('.pdf') || type === 'application/pdf') return 'statement'
  if (name.endsWith('.txt') || type === 'text/plain') return 'statement'
  if (type.startsWith('image/') || IMAGE_EXT.test(name)) return 'statement'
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
  if (name.endsWith('.pdf') || file.type === 'application/pdf') return 'pdf'
  if (name.endsWith('.txt') || file.type === 'text/plain') return 'text'
  return 'image'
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
  if (statementKind(file) === 'image') {
    const jpeg = await toJpeg(file)
    if (!jpeg) return { error: 'unsupported' }
    result = jpeg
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

export function statementCurrencyId(info: StatementInfo | undefined, currencies: ReadonlyArray<{ id: string; code: string }>): string | null {
  if (!info?.currency) return null
  const code = info.currency.toUpperCase()
  return currencies.find((c) => c.code.toUpperCase() === code)?.id ?? null
}

export function statementAnswers(start: WizardAnswers, info: StatementInfo, currencies: ReadonlyArray<{ id: string; code: string }>): WizardAnswers {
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
