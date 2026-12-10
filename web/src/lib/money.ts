import { abs, cmp, div, isNegative, isZero, normalize } from '@/lib/decimal'
import { applyRecipe, groupDigits, numberParts, placeLabel } from '@/lib/numberFormat/apply'
import { currencyLabel, type NumberRecipe } from '@/lib/numberFormat/recipe'

export interface CurrencyLike {
  symbol: string
  code: string
  fractionDigits: number
}

/** a currency known only by its code (an external one): the code is its label, and no decimals are
 *  forced, so with `extraDigits` an amount keeps the digits it came with */
export function codeCurrency(code: string): CurrencyLike {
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

const labelOf = (currency: CurrencyLike | null | undefined, label = true) =>
  label && currency ? currencyLabel(currency.symbol, currency.code) : ''

// With extraDigits an amount keeps its stored digits up to 8; without a currency the fixed form writes 8.
function exactDecimals(amount: string, currency: CurrencyLike | null | undefined, opts: ExactOptions): number {
  if (opts.decimals !== undefined) return opts.decimals
  if (!opts.extraDigits) return currency?.fractionDigits ?? 8
  const frac = normalize(amount).split('.')[1] ?? ''
  return Math.max(currency?.fractionDigits ?? 0, Math.min(frac.length, 8))
}

export function exact(ctx: MoneyCtx, amount: string, currency?: CurrencyLike | null, opts: ExactOptions = {}): string {
  return applyRecipe(amount, ctx.recipe, labelOf(currency, opts.label), exactDecimals(amount, currency, opts))
}

export function whole(ctx: MoneyCtx, amount: string, currency?: CurrencyLike | null, opts: { label?: boolean } = {}): string {
  return applyRecipe(amount, ctx.recipe, labelOf(currency, opts.label), 0)
}

export function parts(
  ctx: MoneyCtx,
  amount: string,
  currency?: CurrencyLike | null,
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
  currency?: CurrencyLike | null,
  opts: { label?: boolean; digits?: 0 | 1 } = {},
): string {
  const v = normalize(amount)
  // below one unit a short form only rounds, and could make a nonzero amount (and its sign) read 0
  if (cmp(abs(v), '1') < 0) return exact(ctx, amount, currency, { label: opts.label, extraDigits: true })
  // Intl reads a numeric string at full precision; a Number could round across a boundary
  const pieces = intl(ctx.lang, { notation: 'compact', maximumFractionDigits: opts.digits ?? 1 }).formatToParts(abs(v) as `${number}`)
  const { text, digits } = throughRecipe(pieces, ctx.recipe)
  if (/^0*$/.test(digits)) return exact(ctx, amount, currency, { label: opts.label, extraDigits: true })
  return placeLabel(isNegative(v) ? MINUS : '', text, ctx.recipe, labelOf(currency, opts.label))
}

/** the short form only when it loses nothing ("13K" for 13000; null for 12750 or 13000.5) */
export function shortIfExact(ctx: MoneyCtx, amount: string, currency?: CurrencyLike | null, opts: { label?: boolean } = {}): string | null {
  const v = normalize(amount)
  if (cmp(abs(v), '1') < 0) return null
  // the compact figure at full precision shows what one decimal would round away
  const full = intl(ctx.lang, { notation: 'compact', maximumFractionDigits: 20 }).format(abs(v) as `${number}`)
  const rounded = intl(ctx.lang, { notation: 'compact', maximumFractionDigits: 1 }).format(abs(v) as `${number}`)
  if (full !== rounded || !/\p{L}/u.test(full)) return null
  return short(ctx, amount, currency, opts)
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
    exact: (amount: string, currency?: CurrencyLike | null, opts?: ExactOptions) => exact(ctx, amount, currency, opts),
    whole: (amount: string, currency?: CurrencyLike | null, opts?: { label?: boolean }) => whole(ctx, amount, currency, opts),
    short: (amount: string, currency?: CurrencyLike | null, opts?: { label?: boolean; digits?: 0 | 1 }) => short(ctx, amount, currency, opts),
    shortIfExact: (amount: string, currency?: CurrencyLike | null, opts?: { label?: boolean }) => shortIfExact(ctx, amount, currency, opts),
    signed,
    parts: (amount: string, currency?: CurrencyLike | null, opts?: ExactOptions & { signed?: boolean }) => parts(ctx, amount, currency, opts),
    percent: (value: string | number, mode: PercentMode, opts?: { signed?: boolean; numberOnly?: boolean }) => percent(ctx, value, mode, opts),
    editable,
  }
}

export type MoneyFormatter = ReturnType<typeof moneyFormatter>
