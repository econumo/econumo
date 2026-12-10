import { round } from './decimal'
import { codeCurrency, exact, whole, short, shortIfExact, signed, parts, percent, editable } from './money'
import type { NumberRecipe } from './numberFormat/recipe'

describe('money helper over the number format', () => {
  const EN_US = { locale: 'en-US', decimal: '.', group: ',', groupSizes: [3], minGrouping: 1, symbol: 'before', space: false } as const satisfies NumberRecipe
  const DE = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true } as const satisfies NumberRecipe
  const RU = { locale: 'ru-RU', decimal: ',', group: ' ', groupSizes: [3], minGrouping: 2, symbol: 'after', space: true } as const satisfies NumberRecipe
  const EN_IN = { locale: 'en-IN', decimal: '.', group: ',', groupSizes: [3, 2], minGrouping: 1, symbol: 'before', space: false } as const satisfies NumberRecipe
  const NB = ' '
  const M = '−'
  const USD = { symbol: '$', code: 'USD', fractionDigits: 2 }
  const EUR = { symbol: '€', code: 'EUR', fractionDigits: 2 }
  const RUB = { symbol: '₽', code: 'RUB', fractionDigits: 2 }
  const INR = { symbol: '₹', code: 'INR', fractionDigits: 2 }
  const ctx = (recipe: NumberRecipe, lang = 'en') => ({ recipe: { ...recipe, groupSizes: [...recipe.groupSizes] } as NumberRecipe, lang })
  const en = ctx(EN_US)
  const de = ctx(DE, 'de')
  const ru = ctx(RU, 'ru')

  describe('exact', () => {
    it('writes the currency decimals through the recipe', () => {
      expect(exact(de, '1234.5', EUR)).toBe(`1.234,50${NB}€`)
      expect(exact(en, '1234.5', USD)).toBe('$1,234.50')
      expect(exact(ctx(EN_IN), '1234567.5', INR)).toBe('₹12,34,567.50')
      expect(exact(ru, '1234.5', RUB)).toBe(`1234,50${NB}₽`)
      expect(exact(ru, '12345.5', RUB)).toBe(`12${NB}345,50${NB}₽`)
    })

    it('leaves the label out on request and falls back to the code', () => {
      expect(exact(en, '1234.5', USD, { label: false })).toBe('1,234.50')
      expect(exact(en, '1234.5', { symbol: '', code: 'XYZ', fractionDigits: 2 })).toBe(`XYZ${NB}1,234.50`)
    })

    it('a negative takes U+2212, one that rounds to zero takes no sign', () => {
      expect(exact(en, '-5', USD)).toBe(`${M}$5.00`)
      expect(exact(en, '-0.001', USD)).toBe('$0.00')
    })

    it('extraDigits keeps the stored digits beyond the currency decimals, up to eight', () => {
      expect(exact(en, '0.123456', USD, { extraDigits: true })).toBe('$0.123456')
      expect(exact(en, '0.1', USD, { extraDigits: true })).toBe('$0.10')
      expect(exact(en, '5', null, { extraDigits: true })).toBe('5')
      expect(exact(en, '1.123456789', null, { extraDigits: true })).toBe('1.12345678')
      expect(exact(en, '5', USD, { extraDigits: true, label: false })).toBe('5.00')
      expect(exact(en, '1234.5', USD, { extraDigits: true, label: false })).toBe('1,234.50')
      expect(exact(en, '-12.000000015', USD, { extraDigits: true, label: false })).toBe(`${M}12.00000001`)
    })

    it('decimals override the currency', () => {
      expect(exact(en, '1.5', USD, { decimals: 3 })).toBe('$1.500')
      expect(exact(en, '1.23456', USD, { decimals: 0, extraDigits: true })).toBe('$1')
    })

    it('without a currency writes eight digits', () => {
      expect(exact(en, '1234')).toBe('1,234.00000000')
    })

    it('a rounded sum loses its float noise', () => {
      expect(exact(en, round('354.4999999934', 2), USD, { extraDigits: true, label: false })).toBe('354.50')
      expect(exact(en, round('-45.0000000001', 2), USD, { extraDigits: true, label: false })).toBe(`${M}45.00`)
    })

    it('keeps every digit of a large amount', () => {
      expect(exact(en, '12345678901234567.89', USD, { label: false })).toBe('12,345,678,901,234,567.89')
    })
  })

  it('whole writes whole units', () => {
    expect(whole(de, '765.43', EUR)).toBe(`765${NB}€`)
    expect(whole(en, '-1234.5', USD)).toBe(`${M}$1,235`)
    expect(whole(en, '1234.5', USD, { label: false })).toBe('1,235')
  })

  describe('shortIfExact', () => {
    it('shortens only when nothing is rounded away', () => {
      expect(shortIfExact(en, '13000', USD, { label: false })).toBe('13K')
      expect(shortIfExact(en, '12500', USD, { label: false })).toBe('12.5K')
      expect(shortIfExact(en, '2000000', USD)).toBe('$2M')
      expect(shortIfExact(en, '12750', USD)).toBeNull()
      expect(shortIfExact(en, '13000.5', USD)).toBeNull()
      expect(shortIfExact(en, '500', USD)).toBeNull()
      expect(shortIfExact(ru, '13000', RUB, { label: false })).toBe(`13${NB}тыс.`)
      expect(shortIfExact(ctx(DE, 'ja'), '13000', null)).toBe('1,3万')
      expect(shortIfExact(ctx(DE, 'ja'), '12750', null)).toBeNull()
    })
  })

  describe('short', () => {
    it('uses the language’s words and the recipe’s marks', () => {
      expect(short(ctx(DE, 'en'), '1234567', EUR)).toBe(`1,2M${NB}€`)
      expect(short(ru, '1234567', RUB)).toContain('млн')
      expect(short(ru, '1234567', RUB)).toBe(`1,2${NB}млн${NB}₽`)
      expect(short(en, '1234567', USD)).toBe('$1.2M')
      expect(short(en, '1234567', USD, { label: false })).toBe('1.2M')
      expect(short(ctx(DE, 'en'), '0.5', null)).toBe('0,5')
      expect(short(en, '1234567', USD, { digits: 0 })).toBe('$1M')
    })

    it('regroups the integer part through the recipe', () => {
      expect(short(en, '1234567890123456', USD)).toBe('$1,234.6T')
      expect(short(ctx(DE, 'en'), '1234567890123456', EUR)).toBe(`1.234,6T${NB}€`)
    })

    it('rounding may promote the unit', () => {
      expect(short(en, '999950', USD)).toBe('$1M')
    })

    it('a nonzero amount that would read 0 keeps its exact form', () => {
      expect(short(en, '0.04', USD)).toBe(exact(en, '0.04', USD))
      expect(short(en, '-0.04', USD)).toBe(`${M}$0.04`)
      expect(short(en, '0', USD)).toBe(exact(en, '0', USD))
    })

    it('a negative keeps its sign', () => {
      expect(short(en, '-1234567', USD)).toBe(`${M}$1.2M`)
    })

    it('takes the amount as the caller shows it', () => {
      expect(short(en, '1050', USD)).toBe('$1.1K')
    })

    it('never goes through a float', () => {
      expect(short(en, '1049999999.99999999', USD)).toBe('$1B')
      expect(short(de, '1049999999.99999999', EUR)).toBe(`1${NB}Mrd.${NB}€`)
    })
  })

  it('signed: + or U+2212, none for zero or an amount that shows as zero', () => {
    const f = (a: string) => exact(en, a, USD)
    expect(signed('0', f)).toBe('$0.00')
    expect(signed('-0.001', f)).toBe('$0.00')
    expect(signed('5', f)).toBe('+$5.00')
    expect(signed('-5', f)).toBe(`${M}$5.00`)
  })

  it('parts returns the pieces in recipe order', () => {
    expect(parts(de, '-1234.5', EUR)).toEqual({ sign: M, number: '1.234,50', label: '€', separator: NB, labelFirst: false })
    expect(parts(en, '5', USD, { signed: true })).toEqual({ sign: '+', number: '5.00', label: '$', separator: '', labelFirst: true })
    expect(parts(en, '0.123456', USD, { extraDigits: true, label: false })).toMatchObject({ number: '0.123456', label: '' })
  })

  describe('percent', () => {
    it('change: today’s precision, one significant digit below 1', () => {
      expect(percent(en, 12.4, 'change')).toBe('12%')
      expect(percent(en, 0.42, 'change')).toBe('0.4%')
      expect(percent(en, '-3', 'change', { signed: true })).toBe(`${M}3%`)
      expect(percent(en, 3, 'change', { signed: true })).toBe('+3%')
      expect(percent(en, 0, 'change', { signed: true })).toBe('0%')
      expect(percent(en, -0.0001, 'change')).toBe(`${M}0.0001%`)
      expect(percent(de, 12.4, 'change')).toBe(`12${NB}%`)
      expect(percent(en, 42.4, 'change', { numberOnly: true })).toBe('42')
    })

    it('whole rounds to whole percent', () => {
      expect(percent(en, 12.6, 'whole')).toBe('13%')
      expect(percent(en, -0.4, 'whole')).toBe('0%')
      expect(percent(ctx(DE, 'en'), 12345.6, 'whole')).toBe('12.346%')
    })

    it('rate2: two decimals, marks from the recipe', () => {
      expect(percent(en, '3.69', 'rate2')).toBe('3.69%')
      expect(percent(en, '5', 'rate2')).toBe('5.00%')
      expect(percent(de, '3.69', 'rate2')).toBe(`3,69${NB}%`)
      expect(percent(ctx(DE, 'en'), '3.69', 'rate2')).toBe('3,69%')
    })

    it('sale: the number only, up to two decimals', () => {
      expect(percent(en, 15, 'sale')).toBe('15')
      expect(percent(de, 12.5, 'sale')).toBe('12,5')
    })
  })

  it('codeCurrency labels by the code and forces no decimals', () => {
    expect(codeCurrency('XYZ')).toEqual({ symbol: '', code: 'XYZ', fractionDigits: 0 })
    expect(exact(en, '1234.5', codeCurrency('XYZ'), { extraDigits: true })).toBe(`XYZ${NB}1,234.5`)
    expect(exact(de, '1234', codeCurrency('GBP'), { extraDigits: true })).toBe(`1.234${NB}GBP`)
  })

  describe('editable', () => {
    it('keeps every stored digit, plain ASCII', () => {
      expect(editable('-1000000000.00000001')).toBe('-1000000000.00000001')
      expect(editable('-0.00000001')).toBe('-0.00000001')
      expect(editable('1e-8')).toBe('0.00000001')
      expect(editable('1234.5')).toBe('1234.5')
      expect(editable('-0')).toBe('0')
    })
  })
})
