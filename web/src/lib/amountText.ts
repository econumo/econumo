import type { NumberRecipe } from './numberFormat/recipe'

const SPACES = /[\s\u00a0\u202f]/g

/** A typed amount with its separators resolved, digits kept as typed ("2,000.00"
    gives "2000.00"), null when it is not one. It reads amounts the way the app
    shows them ("2,000.50") and the usual variants: spaces group thousands
    ("2 000"); "." is the decimal mark, and so is a lone "," ("1,5"), unless
    exactly three digits follow it ("1,200", as shown); with both marks, or
    several of one, the repeated one groups thousands ("2.000,50", "1,000,000").
    Under a recipe whose decimal mark is "," a lone "," is always the decimal mark
    ("1,234" is 1.234). */
export function canonicalAmountText(raw: string, recipe: NumberRecipe): string | null {
  const s = raw.replace(SPACES, '')
  if (recipe.decimal === ',' && /^-?\d+,\d+$/.test(s)) {
    return s.replace(',', '.')
  }
  if (/^-?[1-9]\d{0,2}(,\d{3})+(\.\d+)?$/.test(s)) {
    return s.replace(/,/g, '')
  }
  if (/^-?\d+([.,]\d+)?$/.test(s)) {
    return s.replace(',', '.')
  }
  if (/^-?[1-9]\d{0,2}(\.\d{3})+(,\d+)?$/.test(s)) {
    return s.replace(/\./g, '').replace(',', '.')
  }
  return null
}
