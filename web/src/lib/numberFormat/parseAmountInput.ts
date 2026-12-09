import { currencyLabel, type NumberRecipe } from './recipe'

export type ParsedAmountInput = { kind: 'empty' } | { kind: 'formula'; text: string } | { kind: 'amount'; value: string } | { kind: 'invalid' }

export interface ParseAmountOptions {
  /** the text carries the app's own copy mark: it is the editable form */
  raw?: boolean
  allowFormula?: boolean
  /** currency labels that may be stripped; any other letter rejects the text */
  labels?: string[]
}

/** The private clipboard type the Plan grid's copy writes beside text/plain. */
export const AMOUNT_MIME = 'application/x-econumo-amount'

const EDITABLE = /^-?\d+(\.\d+)?$/
const MINUSES = '-−'
const SIGNS = '+-−'
const SPACE_MARKS = [' ', ' ', ' ']
const APOSTROPHES = ["'", '’']

function plain(negative: boolean, int: string, frac: string): string {
  const i = int.replace(/^0+(?=\d)/, '')
  const f = frac.replace(/0+$/, '')
  const zero = /^0+$/.test(i) && f === ''
  return (negative && !zero ? '-' : '') + i + (f ? '.' + f : '')
}

function fromEditable(text: string): string {
  const negative = text.startsWith('-')
  const [int, frac = ''] = text.replace(/^-/, '').split('.')
  return plain(negative, int, frac)
}

function groupMarks(r: NumberRecipe): string[] {
  if (r.group === '') return []
  if (SPACE_MARKS.includes(r.group)) return SPACE_MARKS
  if (APOSTROPHES.includes(r.group)) return APOSTROPHES
  return [r.group]
}

// Any grouping the recipe's sizes allow, minGrouping aside: "1.234" is ambiguous in a
// "." recipe even where the app itself would write "1234".
function groupedDigits(int: string, r: NumberRecipe): string | null {
  const marks = groupMarks(r)
  if (/^\d+$/.test(int)) return int
  if (marks.length === 0) return null
  const groups = int.split(new RegExp(`[${marks.map((m) => `\\u${m.charCodeAt(0).toString(16).padStart(4, '0')}`).join('')}]`))
  const [first, ...rest] = groups
  const inner = r.groupSizes.length === 2 ? 2 : 3
  if (!/^[1-9]\d{0,2}$/.test(first) || (r.groupSizes.length === 2 && first.length > 2 && rest.length > 1)) return null
  for (let i = 0; i < rest.length; i++) {
    const size = i === rest.length - 1 ? 3 : inner
    if (!new RegExp(`^\\d{${size}}$`).test(rest[i])) return null
  }
  return groups.join('')
}

function isGroupedDisplay(text: string, r: NumberRecipe): boolean {
  const body = text.replace(/^-/, '')
  if (r.decimal === '.') return false
  if (!groupMarks(r).includes('.')) return false
  const [int, frac] = body.split(r.decimal)
  return frac === undefined && int.includes('.') && groupedDigits(int, r) !== null
}

function stripLabel(text: string, labels: string[]): string {
  for (const label of [...labels].filter(Boolean).sort((a, b) => b.length - a.length)) {
    if (text.startsWith(label)) return text.slice(label.length).trim()
    if (text.endsWith(label)) return text.slice(0, -label.length).trim()
  }
  return text
}

function fromDisplay(text: string, r: NumberRecipe, labels: string[]): string | null {
  let t = text
  let negative = false
  let signed = false
  if (SIGNS.includes(t[0])) {
    negative = MINUSES.includes(t[0])
    signed = true
    t = t.slice(1).trim()
  }
  t = stripLabel(t, labels)
  if (!signed && SIGNS.includes(t[0])) {
    negative = MINUSES.includes(t[0])
    t = t.slice(1).trim()
  }
  const parts = t.split(r.decimal)
  if (parts.length > 2) return null
  const [int, frac = ''] = parts
  if (parts.length === 2 && !/^\d+$/.test(frac)) return null
  if (int === '') return null
  const digits = groupedDigits(int, r)
  return digits === null ? null : plain(negative, digits, frac)
}

/** The one reading of pasted text into an amount field (spec "Paste and parsing"). */
export function parseAmountInput(text: string, recipe: NumberRecipe, opts: ParseAmountOptions = {}): ParsedAmountInput {
  const t = text.trim()
  if (t === '') return { kind: 'empty' }
  if (opts.raw) {
    return EDITABLE.test(t) ? { kind: 'amount', value: fromEditable(t) } : { kind: 'invalid' }
  }
  if (opts.allowFormula && /^[0-9+\-*/=.,\s]+$/.test(t) && (t.includes('=') || /[\d.,]\s*[+\-*/]/.test(t))) {
    return { kind: 'formula', text: t }
  }
  if (EDITABLE.test(t)) {
    return isGroupedDisplay(t, recipe) ? { kind: 'invalid' } : { kind: 'amount', value: fromEditable(t) }
  }
  const value = fromDisplay(t, recipe, opts.labels ?? [])
  return value === null ? { kind: 'invalid' } : { kind: 'amount', value }
}

/** The labels a field with this currency may carry in pasted text: what the app shows and the raw values. */
export function currencyLabels(currency: { symbol?: string; code?: string } | null | undefined): string[] {
  if (!currency) return []
  const all = [currencyLabel(currency.symbol, currency.code), currency.symbol ?? '', currency.code ?? ''].map((s) => s.trim())
  return [...new Set(all.filter(Boolean))]
}
