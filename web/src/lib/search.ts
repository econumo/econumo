import { fuzzyMatch } from './fuzzy'
import { exact, type MoneyCurrency } from './money'
import type { NumberRecipe } from './numberFormat/recipe'

export type ClassificationType = 'category' | 'payee' | 'tag' | 'label'

export function matchRank(text: string, query: string): number | null {
  const q = query.trim().toLowerCase()
  if (q === '') {
    return 0
  }
  const s = text.toLowerCase()
  if (s === q) {
    return 0
  }
  if (s.startsWith(q)) {
    return 1
  }
  if (s.includes(q)) {
    return 2
  }
  return fuzzyMatch(s, q) ? 3 : null
}

function bestRank(names: string | string[], query: string): number | null {
  let best: number | null = null
  for (const name of typeof names === 'string' ? [names] : names) {
    const rank = matchRank(name, query)
    if (rank !== null && (best === null || rank < best)) {
      best = rank
    }
  }
  return best
}

export function rankByName<T>(items: T[], getName: (item: T) => string | string[], query: string): T[] {
  if (query.trim() === '') {
    return items
  }
  return items
    .map((item, index) => ({ item, index, rank: bestRank(getName(item), query) }))
    .filter((entry): entry is { item: T; index: number; rank: number } => entry.rank !== null)
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map((entry) => entry.item)
}

export interface TermFields {
  /** names and free text: a term may skip characters, but only within one word */
  text: string[]
  /** amounts, dates, signs: substring only */
  exact: string[]
}

// A typed space never matches a no-break one, and either minus may be typed.
function plainText(text: string): string {
  return text.replace(/\u2212/g, '-').replace(/[\u00a0\u202f]/g, ' ')
}

/** the wire value, the display without its label, and that display ungrouped, so whatever the
 *  user reads off a row (or the stored value) finds it; never a display with its marks stripped,
 *  which would make 12,50 match 1250 */
export function amountSearchKeys(amount: string, currency: MoneyCurrency | null | undefined, recipe: NumberRecipe): string[] {
  const ctx = { recipe, lang: '' }
  const shown = exact(ctx, amount, currency, { label: false, extraDigits: true })
  const ungrouped = exact({ ...ctx, recipe: { ...recipe, group: '' } }, amount, currency, { label: false, extraDigits: true })
  return [...new Set([amount, shown, ungrouped].map(plainText))]
}

/** lowercased terms; with a format that groups by a space, "1 250,00" stays one term */
export function searchTerms(query: string, recipe?: NumberRecipe): string[] {
  let q = plainText(query.toLowerCase())
  const joiner = '\u0000'
  if (recipe && /^\s$/.test(recipe.group)) {
    const group = recipe.groupSizes.length === 2 ? '\\d{2,3}' : '\\d{3}'
    q = q.replace(new RegExp(`(\\d)\\s(?=${group}(?!\\d))`, 'g'), `$1${joiner}`)
  }
  return q.split(/\s+/).filter(Boolean).map((term) => term.replaceAll(joiner, ' '))
}

// Subsequence matching is confined to single words: across one joined
// haystack a short term like "cofe" would match "come for elections".
export function matchesTerms(fields: TermFields, query: string, recipe?: NumberRecipe): boolean {
  const terms = searchTerms(query, recipe)
  if (terms.length === 0) {
    return true
  }
  const text = fields.text.map((f) => f.toLowerCase())
  const exactKeys = fields.exact.map((f) => plainText(f.toLowerCase()))
  const words = text.flatMap((f) => f.split(/\s+/).filter(Boolean))
  return terms.every(
    (term) =>
      text.some((f) => f.includes(term)) ||
      exactKeys.some((f) => f.includes(term)) ||
      words.some((w) => fuzzyMatch(w, term)),
  )
}
