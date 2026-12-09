export interface NumberRecipe {
  locale: string
  decimal: '.' | ','
  group: string
  groupSizes: [3] | [3, 2]
  minGrouping: 1 | 2
  symbol: 'before' | 'after'
  space: boolean
}

const KEYS = ['locale', 'decimal', 'group', 'groupSizes', 'minGrouping', 'symbol', 'space'] as const
const GROUP_MARKS = [',', '.', ' ', ' ', ' ', "'", '’', '']
const LOCALE_PATTERN = /^[a-z]{2,3}(-[A-Z][a-z]{3})?-([A-Z]{2}|\d{3})$/

export const EN_US_RECIPE: NumberRecipe = {
  locale: 'en-US',
  decimal: '.',
  group: ',',
  groupSizes: [3],
  minGrouping: 1,
  symbol: 'before',
  space: false,
}

function isValid(r: NumberRecipe): boolean {
  if (r.locale.length > 35 || !LOCALE_PATTERN.test(r.locale)) return false
  if (r.decimal !== '.' && r.decimal !== ',') return false
  if (!GROUP_MARKS.includes(r.group) || r.decimal === r.group) return false
  const sizes = r.groupSizes
  const sizesOk = Array.isArray(sizes) && ((sizes.length === 1 && sizes[0] === 3) || (sizes.length === 2 && sizes[0] === 3 && sizes[1] === 2))
  if (!sizesOk) return false
  if (r.minGrouping !== 1 && r.minGrouping !== 2) return false
  if (r.symbol !== 'before' && r.symbol !== 'after') return false
  return typeof r.space === 'boolean'
}

// Exactly the seven keys in exact spelling, like the Go Parse: a missing or
// differently-cased key must not silently default.
export function parseRecipe(raw: string | null | undefined): NumberRecipe | null {
  if (!raw) return null
  let v: unknown
  try {
    v = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return null
  const obj = v as Record<string, unknown>
  const keys = Object.keys(obj)
  if (keys.length !== KEYS.length || !KEYS.every((k) => k in obj)) return null
  if (
    typeof obj.locale !== 'string' ||
    typeof obj.decimal !== 'string' ||
    typeof obj.group !== 'string' ||
    typeof obj.symbol !== 'string' ||
    typeof obj.space !== 'boolean' ||
    typeof obj.minGrouping !== 'number' ||
    !Array.isArray(obj.groupSizes) ||
    !obj.groupSizes.every((n) => typeof n === 'number')
  ) {
    return null
  }
  const r = obj as unknown as NumberRecipe
  if (!isValid(r)) return null
  return {
    locale: r.locale,
    decimal: r.decimal,
    group: r.group,
    groupSizes: r.groupSizes.length === 2 ? [3, 2] : [3],
    minGrouping: r.minGrouping,
    symbol: r.symbol,
    space: r.space,
  }
}

export function recipeJson(r: NumberRecipe): string {
  return JSON.stringify({
    locale: r.locale,
    decimal: r.decimal,
    group: r.group,
    groupSizes: r.groupSizes,
    minGrouping: r.minGrouping,
    symbol: r.symbol,
    space: r.space,
  })
}

export const recipeKey = recipeJson

// Mirrors moneyfmt.Label: control and format characters could reorder or hide
// surrounding text.
export function currencyLabel(symbol: string | undefined, code: string | undefined): string {
  const cleaned = (symbol ?? '').replace(/[\p{Cc}\p{Cf}\p{Cs}�]/gu, '').trim()
  return cleaned === '' ? (code ?? '') : cleaned
}

export function canonicalLocale(tag: string): string {
  try {
    const loc = new Intl.Locale(Intl.getCanonicalLocales(tag)[0])
    const region = loc.region ?? loc.maximize().region
    if (!region) return EN_US_RECIPE.locale
    const out = [loc.language, loc.script, region].filter(Boolean).join('-')
    return out.length <= 35 && LOCALE_PATTERN.test(out) ? out : EN_US_RECIPE.locale
  } catch {
    return EN_US_RECIPE.locale
  }
}

function probe(locale: string, value: number): Intl.NumberFormatPart[] {
  return new Intl.NumberFormat(locale, {
    numberingSystem: 'latn',
    style: 'currency',
    currency: 'USD',
    currencyDisplay: 'narrowSymbol',
  }).formatToParts(value)
}

export function deriveRecipe(locale: string): NumberRecipe {
  const tag = canonicalLocale(locale)
  try {
    const neg = probe(tag, -1234567.5)
    const pos = probe(tag, 1234567.5)
    const small = probe(tag, 1234.5)

    const decimal = neg.find((p) => p.type === 'decimal')?.value
    const group = neg.find((p) => p.type === 'group')?.value ?? ''
    const ints = neg.filter((p) => p.type === 'integer')
    const sizes: [3] | [3, 2] = ints.length >= 3 && ints[ints.length - 2].value.length === 2 ? [3, 2] : [3]
    const currencyAt = neg.findIndex((p) => p.type === 'currency')
    const firstInt = neg.findIndex((p) => p.type === 'integer')

    const pc = pos.findIndex((p) => p.type === 'currency')
    const adjacent = pos[pc + (currencyAt < firstInt ? 1 : -1)]
    const space = adjacent?.type === 'literal' && adjacent.value !== ''

    const recipe: NumberRecipe = {
      locale: tag,
      decimal: decimal as '.' | ',',
      group,
      groupSizes: sizes,
      minGrouping: group !== '' && !small.some((p) => p.type === 'group') ? 2 : 1,
      symbol: currencyAt < firstInt ? 'before' : 'after',
      space,
    }
    if (isValid(recipe)) return recipe
  } catch {
    // fall through to en-US
  }
  return tag === EN_US_RECIPE.locale ? EN_US_RECIPE : deriveRecipe('en-US')
}
