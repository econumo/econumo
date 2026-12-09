import { describe, expect, it } from 'vitest'
import {
  EN_US_RECIPE,
  canonicalLocale,
  currencyLabel,
  deriveRecipe,
  parseRecipe,
  recipeJson,
} from './recipe'
import { applyDecimalText } from './apply'

const canonical =
  '{"locale":"en-US","decimal":".","group":",","groupSizes":[3],"minGrouping":1,"symbol":"before","space":false}'

describe('parseRecipe', () => {
  it('round-trips the canonical form', () => {
    const r = parseRecipe(canonical)
    expect(r).toEqual(EN_US_RECIPE)
    expect(recipeJson(r!)).toBe(canonical)
  })

  it('accepts a script locale and every group mark', () => {
    expect(
      parseRecipe('{"locale":"sr-Latn-RS","decimal":",","group":".","groupSizes":[3,2],"minGrouping":2,"symbol":"after","space":true}'),
    ).not.toBeNull()
    for (const g of [',', '.', ' ', ' ', ' ', "'", '’', '']) {
      const d = g === '.' ? ',' : '.'
      expect(parseRecipe(JSON.stringify({ ...EN_US_RECIPE, decimal: d, group: g }))).not.toBeNull()
    }
  })

  const bad: Record<string, string | null | undefined> = {
    'upper-case key': canonical.replace('"space"', '"SPACE"'),
    'null space': canonical.replace('"space":false', '"space":null'),
    'null group': canonical.replace('"group":","', '"group":null'),
    'extra key': canonical.replace('"space":false', '"space":false,"x":1'),
    'missing space': canonical.replace(',"space":false', ''),
    'decimal == group': canonical.replace('"group":","', '"group":"."'),
    'groupSizes [2]': canonical.replace('[3]', '[2]'),
    'long locale': canonical.replace('en-US', 'en-Latn-' + 'A'.repeat(28)),
    'bad group': canonical.replace('"group":","', '"group":"x"'),
    'bad minGrouping': canonical.replace('"minGrouping":1', '"minGrouping":3'),
    'bad symbol': canonical.replace('"before"', '"middle"'),
    'space as string': canonical.replace('"space":false', '"space":"no"'),
    garbage: 'nope',
    empty: '',
    'json null': 'null',
    array: '[]',
    'lowercase region': canonical.replace('en-US', 'en-us'),
    'locale no region': canonical.replace('en-US', 'en'),
    'groupSizes [3,2,2]': canonical.replace('[3]', '[3,2,2]'),
    'null input': null,
    'undefined input': undefined,
  }
  it.each(Object.entries(bad))('rejects %s', (_name, raw) => {
    expect(parseRecipe(raw)).toBeNull()
  })
})

describe('currencyLabel', () => {
  it('cleans control and bidi characters and falls back to the code', () => {
    expect(currencyLabel(' $ ', 'USD')).toBe('$')
    expect(currencyLabel('', 'USD')).toBe('USD')
    expect(currencyLabel(undefined, 'USD')).toBe('USD')
    expect(currencyLabel('​', 'XYZ')).toBe('XYZ')
    expect(currencyLabel('‮X', 'XYZ')).toBe('X')
  })
})

describe('applyDecimalText', () => {
  it('keeps all 20 digits', () => {
    expect(applyDecimalText('0.12345678901234567891', EN_US_RECIPE, '', 2, 20)).toBe('0.12345678901234567891')
  })
  it('pads to the minimum and strips extra zeros', () => {
    expect(applyDecimalText('1234.5', EN_US_RECIPE, '', 2, 20)).toBe('1,234.50')
    expect(applyDecimalText('-1234.500', EN_US_RECIPE, '$', 2, 20)).toBe('−$1,234.50')
  })
  it('carries a rounding into a new integer digit', () => {
    expect(applyDecimalText('999.995', EN_US_RECIPE, '', 2, 2)).toBe('1,000.00')
    expect(applyDecimalText('-9.996', EN_US_RECIPE, '$', 0, 2)).toBe('−$10')
  })
  it('a value that rounds to zero carries no sign', () => {
    expect(applyDecimalText('-0.004', EN_US_RECIPE, '', 2, 2)).toBe('0.00')
    expect(applyDecimalText('-0', EN_US_RECIPE, '$', 2, 20)).toBe('$0.00')
  })
})

describe('canonicalLocale', () => {
  it.each([
    ['en', 'en-US'],
    ['ru', 'ru-RU'],
    ['de-DE-u-nu-arab', 'de-DE'],
    ['sr-Latn-RS', 'sr-Latn-RS'],
    ['xx-invalid!!', 'en-US'],
    ['', 'en-US'],
  ])('%s -> %s', (tag, want) => {
    expect(canonicalLocale(tag)).toBe(want)
  })
})

describe('deriveRecipe', () => {
  it('en-US', () => {
    expect(deriveRecipe('en-US')).toEqual({
      locale: 'en-US', decimal: '.', group: ',', groupSizes: [3], minGrouping: 1, symbol: 'before', space: false,
    })
  })
  it('de-DE', () => {
    const r = deriveRecipe('de-DE')
    expect(r).toMatchObject({ decimal: ',', group: '.', symbol: 'after', space: true })
  })
  it('en-IN groups 3,2', () => {
    expect(deriveRecipe('en-IN').groupSizes).toEqual([3, 2])
  })
  it('pl-PL needs two digits before grouping', () => {
    expect(deriveRecipe('pl-PL').minGrouping).toBe(2)
  })
  it('de-AT uses the monetary group mark', () => {
    expect(deriveRecipe('de-AT').group).toBe('.')
  })
  it('de-CH spacing follows the positive probe', () => {
    const parts = new Intl.NumberFormat('de-CH', {
      numberingSystem: 'latn', style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol',
    }).formatToParts(1234567.5)
    const ci = parts.findIndex((p) => p.type === 'currency')
    const hasLiteral = parts[ci - 1]?.type === 'literal' || parts[ci + 1]?.type === 'literal'
    expect(deriveRecipe('de-CH').space).toBe(hasLiteral)
  })
  it('ar-EG decimal is a valid mark', () => {
    expect(['.', ',']).toContain(deriveRecipe('ar-EG').decimal)
  })
  it.each(['en-US', 'de-DE', 'de-AT', 'de-CH', 'fr-CH', 'fr-FR', 'ru-RU', 'en-IN', 'es-ES', 'es-MX', 'pl-PL', 'ja-JP', 'ar-EG'])(
    '%s derives a valid recipe',
    (loc) => {
      const r = deriveRecipe(loc)
      expect(parseRecipe(recipeJson(r))).toEqual(r)
    },
  )
})
