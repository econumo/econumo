import { EN_US_RECIPE, type NumberRecipe } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe } from '@/test/fixtures'
import { amountSearchKeys, matchRank, matchesTerms, rankByName, searchTerms } from './search'

const usd = { symbol: '$', code: 'USD', fractionDigits: 2 }
const jpy = { symbol: '¥', code: 'JPY', fractionDigits: 0 }
const frRecipe: NumberRecipe = { locale: 'fr-FR', decimal: ',', group: '\u202f', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }

describe('amountSearchKeys', () => {
  it('writes the wire value, the grouped display and the ungrouped display', () => {
    expect(amountSearchKeys('1250', usd, EN_US_RECIPE)).toEqual(['1250', '1,250.00', '1250.00'])
    expect(amountSearchKeys('1250', usd, fixtureDeRecipe)).toEqual(['1250', '1.250,00', '1250,00'])
  })

  it('pads to the currency decimals: USD 7 reads 7.00, JPY 7 reads 7', () => {
    expect(amountSearchKeys('7', usd, EN_US_RECIPE)).toContain('7.00')
    expect(amountSearchKeys('7', jpy, EN_US_RECIPE)).toEqual(['7'])
  })

  it('keeps a negative amount signed with a plain minus', () => {
    expect(amountSearchKeys('-12.5', usd, fixtureDeRecipe)).toEqual(['-12.5', '-12,50'])
  })

  it('writes a space group mark as a plain space', () => {
    expect(amountSearchKeys('1250', usd, frRecipe)).toEqual(['1250', '1 250,00', '1250,00'])
  })

  it('still gives the wire value without a currency', () => {
    expect(amountSearchKeys('12.5', undefined, EN_US_RECIPE)).toEqual(['12.5'])
    expect(amountSearchKeys('1250', null, EN_US_RECIPE)).toEqual(['1250', '1,250'])
  })
})

describe('searchTerms', () => {
  it('splits on spaces', () => {
    expect(searchTerms('Coffee  beans', EN_US_RECIPE)).toEqual(['coffee', 'beans'])
  })

  it('keeps a number grouped with spaces as one term when the format groups with a space', () => {
    expect(searchTerms('1 250,00', frRecipe)).toEqual(['1 250,00'])
    expect(searchTerms('1\u00a0250,00 rent', frRecipe)).toEqual(['1 250,00', 'rent'])
    expect(searchTerms('1 250,00', fixtureDeRecipe)).toEqual(['1', '250,00'])
    expect(searchTerms('1 234 567,89', frRecipe)).toEqual(['1 234 567,89'])
  })

  it('reads a typographic minus as a plain one', () => {
    expect(searchTerms('\u221212,50', fixtureDeRecipe)).toEqual(['-12,50'])
  })
})

describe('matchesTerms with a number format', () => {
  const fields = (amount: string) => ({ text: [], exact: amountSearchKeys(amount, usd, fixtureDeRecipe) })

  it('finds a de amount by its display, with either minus', () => {
    expect(matchesTerms(fields('-12.5'), '\u221212,50', fixtureDeRecipe)).toBe(true)
    expect(matchesTerms(fields('-12.5'), '-12,50', fixtureDeRecipe)).toBe(true)
  })

  it('1250 does not find an amount shown as 12,50', () => {
    expect(matchesTerms(fields('12.5'), '1250', fixtureDeRecipe)).toBe(false)
  })

  it('a space-grouped query is one term', () => {
    const fr = { text: ['rent'], exact: amountSearchKeys('1250', usd, frRecipe) }
    expect(matchesTerms(fr, '1 250,00', frRecipe)).toBe(true)
    expect(matchesTerms(fr, '1\u00a0250,00', frRecipe)).toBe(true)
  })
})

describe('matchRank', () => {
  it('ranks exact < prefix < substring < subsequence and rejects non-matches', () => {
    expect(matchRank('Food', 'food')).toBe(0)
    expect(matchRank('Groceries', 'gro')).toBe(1)
    expect(matchRank('Groceries', 'cer')).toBe(2)
    expect(matchRank('Groceries', 'grcries')).toBe(3)
    expect(matchRank('Groceries', 'xyz')).toBeNull()
  })
  it('matches everything on an empty or blank query', () => {
    expect(matchRank('Anything', '')).toBe(0)
    expect(matchRank('Anything', '   ')).toBe(0)
  })
})

describe('rankByName', () => {
  const items = [
    { name: 'Tagged groceries' }, // substring "gro"
    { name: 'Gym' },              // no match for "gro"
    { name: 'Groceries' },        // prefix
    { name: 'gRo' },              // exact (case-insensitive)
    { name: 'Garage repairs o' }, // subsequence g..r..o
  ]
  it('filters and orders by rank, keeping input order on ties', () => {
    expect(rankByName(items, (i) => i.name, 'gro').map((i) => i.name)).toEqual([
      'gRo', 'Groceries', 'Tagged groceries', 'Garage repairs o',
    ])
  })
  it('returns the input unchanged for an empty query', () => {
    expect(rankByName(items, (i) => i.name, '')).toEqual(items)
  })
})

describe('rankByName with several names per item', () => {
  const currencies = [
    { name: 'Euro', code: 'EUR', symbol: '€' },
    { name: 'US Dollar', code: 'USD', symbol: '$' },
    { name: 'Australian Dollar', code: 'AUD', symbol: 'A$' },
  ]
  const names = (c: (typeof currencies)[number]) => [c.name, c.code, c.symbol]
  it('ranks by the best-matching name', () => {
    // "Australian Dollar" holds u..s..d too, so it trails as a loose match
    expect(rankByName(currencies, names, 'usd').map((c) => c.code)).toEqual(['USD', 'AUD'])
    expect(rankByName(currencies, names, 'dolar').map((c) => c.code)).toEqual(['USD', 'AUD'])
    expect(rankByName(currencies, names, '$').map((c) => c.code)).toEqual(['USD', 'AUD'])
  })
})

describe('matchesTerms', () => {
  const fields = { text: ['Morning latte at Starbucks', 'Visa Gold', 'Coffee'], exact: ['12.50', '2026-10-01 08:00:00', '-'] }
  it('requires every term (AND)', () => {
    expect(matchesTerms(fields, 'visa coffee')).toBe(true)
    expect(matchesTerms(fields, 'visa rent')).toBe(false)
  })
  it('lets a term skip characters within one word', () => {
    expect(matchesTerms(fields, 'stbcks')).toBe(true)
    expect(matchesTerms(fields, 'cofee')).toBe(true)
  })
  it('never matches a subsequence that spans words', () => {
    expect(matchesTerms({ text: ['come for elections'], exact: [] }, 'cofe')).toBe(false)
  })
  it('matches exact fields by substring only', () => {
    expect(matchesTerms(fields, '12.5')).toBe(true)
    expect(matchesTerms({ text: [], exact: ['1250'] }, '12.50')).toBe(false)
    expect(matchesTerms({ text: [], exact: ['12.50'] }, '1250')).toBe(false)
  })
  it('matches everything for an empty query', () => {
    expect(matchesTerms(fields, '  ')).toBe(true)
  })
})
