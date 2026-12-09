import { abs, cmp, div, isNegative, isZero, normalize, round, toFixedString } from '@/lib/decimal'
import { applyRecipe, groupDigits, numberParts, placeLabel } from '@/lib/numberFormat/apply'
import { currencyLabel, type NumberRecipe } from '@/lib/numberFormat/recipe'

export interface CurrencyLike {
  symbol: string
  fractionDigits: number
}

export function normalizeNumber(amount: number | string | null | undefined): string {
  return normalize(amount)
}

export function formatNumber(amount: number | string | null | undefined, digits: number, useFixedPrecision: boolean): string {
  const normalized = normalize(amount)
  if (digits === 0) {
    return round(normalized, 0)
  }
  if (useFixedPrecision) {
    return toFixedString(normalized, digits)
  }
  const actualDecimals = normalized.split('.')[1]?.length ?? 0
  const useDigits = Math.max(digits, Math.min(actualDecimals, 8))
  return toFixedString(normalized, useDigits)
}

export function addThousandSeparators(formatted: string): string[] {
  const parts = formatted.split('.')
  parts[0] = parts[0].replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  return parts
}

export interface MoneyFormatOptions {
  showCurrency?: boolean
  useNativePrecision?: boolean
  useThousandSeparator?: boolean
  /** round to at most this many decimals */
  maxPrecision?: number
}

export function moneyFormat(
  amount: number | string,
  currency?: CurrencyLike | null,
  opts: MoneyFormatOptions = {},
): string {
  const { showCurrency = true, useNativePrecision = true, useThousandSeparator = true, maxPrecision } = opts
  let normalizedAmount = normalize(amount)
  if (maxPrecision !== undefined) {
    normalizedAmount = normalize(round(normalizedAmount, maxPrecision))
  }
  const digits = useNativePrecision
    ? (currency?.fractionDigits ?? 8)
    : !normalizedAmount.includes('.')
      ? (currency?.fractionDigits ?? 0)
      : Math.max(currency?.fractionDigits ?? 0, Math.min((normalizedAmount.split('.')[1] || '').length, 8))
  const formattedNumber = formatNumber(normalizedAmount, digits, useNativePrecision)
  const parts = useThousandSeparator ? addThousandSeparators(formattedNumber) : formattedNumber.split('.')

  let result = parts[0]
  if (parts.length > 1) {
    result += '.' + parts[1]
  }
  if (showCurrency && currency) {
    result += ' ' + currency.symbol
  }
  return result
}

const compactFormats = new Map<string, Intl.NumberFormat>()

/** "371.4B": an amount shortened for a column too narrow for it, in the reader's language;
 *  `digits` 0 for the shortest form ("371B") */
export function compactAmount(amount: number | string, lang: string, digits = 1): string {
  const key = `${lang}|${digits}`
  let format = compactFormats.get(key)
  if (!format) {
    format = new Intl.NumberFormat(lang, { notation: 'compact', maximumFractionDigits: digits })
    compactFormats.set(key, format)
  }
  // a decimal string is formatted as it is: a float could round it across a boundary
  return format.format(typeof amount === 'string' ? (amount as `${number}`) : amount)
}

// Kept apart from CurrencyLike while moneyFormat's callers, which carry no code, still use it:
// `code` is required so every label has its fallback.
export interface MoneyCurrency {
  symbol: string
  code: string
  fractionDigits: number
}

/** a currency known only by its code (an external one): the code is its label, and no decimals are
 *  forced, so with `extraDigits` an amount keeps the digits it came with */
export function codeCurrency(code: string): MoneyCurrency {
  return { symbol: '', code, fractionDigits: 0 }
}

export interface MoneyCtx {
  recipe: NumberRecipe
  lang: string
}

export interface ExactOptions {
  label?: boolean
  extraDigits?: boolean
  decimals?: number
}

const MINUS = '\u2212'

const labelOf = (currency: MoneyCurrency | null | undefined, label = true) =>
  label && currency ? currencyLabel(currency.symbol, currency.code) : ''

// moneyFormat's useNativePrecision:false rule; without a currency its native mode wrote 8 digits.
function exactDecimals(amount: string, currency: MoneyCurrency | null | undefined, opts: ExactOptions): number {
  if (opts.decimals !== undefined) return opts.decimals
  if (!opts.extraDigits) return currency?.fractionDigits ?? 8
  const frac = normalize(amount).split('.')[1] ?? ''
  return Math.max(currency?.fractionDigits ?? 0, Math.min(frac.length, 8))
}

export function exact(ctx: MoneyCtx, amount: string, currency?: MoneyCurrency | null, opts: ExactOptions = {}): string {
  return applyRecipe(amount, ctx.recipe, labelOf(currency, opts.label), exactDecimals(amount, currency, opts))
}

export function whole(ctx: MoneyCtx, amount: string, currency?: MoneyCurrency | null, opts: { label?: boolean } = {}): string {
  return applyRecipe(amount, ctx.recipe, labelOf(currency, opts.label), 0)
}

export function parts(
  ctx: MoneyCtx,
  amount: string,
  currency?: MoneyCurrency | null,
  opts: ExactOptions & { signed?: boolean } = {},
): ReturnType<typeof numberParts> {
  return numberParts(amount, ctx.recipe, labelOf(currency, opts.label), exactDecimals(amount, currency, opts), opts.signed)
}

const intlCache = new Map<string, Intl.NumberFormat>()

function intl(lang: string, options: Intl.NumberFormatOptions): Intl.NumberFormat {
  const key = lang + JSON.stringify(options)
  let format = intlCache.get(key)
  if (!format) {
    format = new Intl.NumberFormat(lang, { numberingSystem: 'latn', ...options })
    intlCache.set(key, format)
  }
  return format
}

// Intl's words and signs stay, its digits are regrouped and its decimal mark replaced, so a
// figure reads with the same marks as every exact amount beside it.
function throughRecipe(pieces: Intl.NumberFormatPart[], r: NumberRecipe): { text: string; digits: string } {
  const int = pieces
    .filter((p) => p.type === 'integer')
    .map((p) => p.value)
    .join('')
  let text = ''
  let digits = ''
  let intWritten = false
  for (const p of pieces) {
    if (p.type === 'integer' || p.type === 'group') {
      if (!intWritten) text += groupDigits(int, r)
      intWritten = true
    } else if (p.type === 'decimal') text += r.decimal
    else if (p.type === 'minusSign') text += MINUS
    else text += p.value
    if (p.type === 'integer' || p.type === 'fraction') digits += p.value
  }
  return { text, digits }
}

export function short(
  ctx: MoneyCtx,
  amount: string,
  currency?: MoneyCurrency | null,
  opts: { label?: boolean; digits?: 0 | 1 } = {},
): string {
  const v = normalize(amount)
  // below one unit a short form only rounds, and could make a nonzero amount (and its sign) read 0
  if (cmp(abs(v), '1') < 0) return exact(ctx, amount, currency, { label: opts.label })
  // Intl reads a numeric string at full precision; a Number could round across a boundary
  const pieces = intl(ctx.lang, { notation: 'compact', maximumFractionDigits: opts.digits ?? 1 }).formatToParts(abs(v) as `${number}`)
  const { text, digits } = throughRecipe(pieces, ctx.recipe)
  if (/^0*$/.test(digits)) return exact(ctx, amount, currency, { label: opts.label })
  return placeLabel(isNegative(v) ? MINUS : '', text, ctx.recipe, labelOf(currency, opts.label))
}

export function signed(amount: string, format: (a: string) => string): string {
  const zero = format('0')
  if (isZero(amount) || format(abs(amount)) === zero) return zero
  return `${isNegative(amount) ? MINUS : '+'}${format(abs(amount))}`
}

export type PercentMode = 'whole' | 'change' | 'rate2' | 'sale'

// Each mode is one caller's precision today: `change` reports' percent(), `rate2` debt rates,
// `sale` the subscription banner, whose catalogue string carries the % itself.
export function percent(
  ctx: MoneyCtx,
  value: string | number,
  mode: PercentMode,
  opts: { signed?: boolean; numberOnly?: boolean } = {},
): string {
  const v = normalize(value)
  const precision: Intl.NumberFormatOptions =
    mode === 'rate2'
      ? { minimumFractionDigits: 2, maximumFractionDigits: 2 }
      : mode === 'sale'
        ? { maximumFractionDigits: 2 }
        : mode === 'change' && !isZero(v) && cmp(abs(v), '1') < 0
          ? { maximumSignificantDigits: 1 }
          : { maximumFractionDigits: 0 }
  const numberOnly = opts.numberOnly || mode === 'sale'
  const format = intl(ctx.lang, {
    style: numberOnly ? 'decimal' : 'percent',
    signDisplay: opts.signed ? 'exceptZero' : 'negative',
    ...precision,
  })
  const input = (numberOnly ? v : div(v, '100')) as `${number}`
  return throughRecipe(format.formatToParts(input), ctx.recipe).text
}

// What an input is seeded with: plain digits its parser reads back as the same value.
export function editable(amount: string): string {
  return normalize(amount)
}

export function moneyFormatter(ctx: MoneyCtx) {
  return {
    recipe: ctx.recipe,
    lang: ctx.lang,
    exact: (amount: string, currency?: MoneyCurrency | null, opts?: ExactOptions) => exact(ctx, amount, currency, opts),
    whole: (amount: string, currency?: MoneyCurrency | null, opts?: { label?: boolean }) => whole(ctx, amount, currency, opts),
    short: (amount: string, currency?: MoneyCurrency | null, opts?: { label?: boolean; digits?: 0 | 1 }) => short(ctx, amount, currency, opts),
    signed,
    parts: (amount: string, currency?: MoneyCurrency | null, opts?: ExactOptions & { signed?: boolean }) => parts(ctx, amount, currency, opts),
    percent: (value: string | number, mode: PercentMode, opts?: { signed?: boolean; numberOnly?: boolean }) => percent(ctx, value, mode, opts),
    editable,
  }
}

export type MoneyFormatter = ReturnType<typeof moneyFormatter>
